// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// ExecutionCoverage is one row of execution_coverage: what happened when one technique was tested,
// within one methodology step, against one asset -- execution_coverage's own sibling role to
// coverage's Coverage, for the execution plane instead of the checklist one.
type ExecutionCoverage struct {
	ID                string
	EngagementID      string
	AssetID           string
	MethodologyStepID string
	TechniqueID       string
	Status            domain.CoverageStatus
	Reason            string
	Origin            string
	UpdatedBy         *string
	UpdatedAt         string
}

// ExecutionCoverageInput is SetExecutionCoverage's own input: the status and reason a caller
// supplies for one (asset, step, technique) triple.
type ExecutionCoverageInput struct {
	Status domain.CoverageStatus
	Reason string
}

// SetExecutionCoverage writes a single ExecutionCoverage row for (assetID, methodologyStepID,
// techniqueID), scoped to engagementID, upserted by idx_execution_coverage_unique
// (migrations/0017_execution_plane.sql), with origin "manual" -- there is no bulk write path for
// the execution plane the way BulkSetCoverage gives the checklist one, so every write through this
// method is the same kind of individual, deliberate choice SetCoverage's own manual origin already
// means.
//
// Refused with ErrCoverageReasonRequired, the same rule requireReasonForStatus already enforces for
// SetCoverage, when Status is not_tested or not_applicable and Reason is empty: execution_coverage
// carries no schema-level CHECK of its own for this (unlike coverage's, which also exempts its own
// "default" origin -- a row nobody has touched yet -- from the rule), because every row this method
// writes is already a deliberate choice, with no untouched-default state of its own to exempt.
func (s *Store) SetExecutionCoverage(
	ctx context.Context, engagementID, assetID, methodologyStepID, techniqueID string,
	in ExecutionCoverageInput, updatedBy *string,
) (ExecutionCoverage, error) {
	if err := requireReasonForStatus(in.Status, in.Reason); err != nil {
		return ExecutionCoverage{}, fmt.Errorf(
			"store: set execution coverage of asset %s, step %s, technique %s: %w", assetID, methodologyStepID, techniqueID, err)
	}

	var result ExecutionCoverage
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireAssetInEngagement(ctx, tx, engagementID, assetID); err != nil {
			return err
		}
		var err error
		result, err = upsertExecutionCoverage(ctx, tx, s, engagementID, assetID, methodologyStepID, techniqueID, in, updatedBy)
		return err
	})
	if err != nil {
		return ExecutionCoverage{}, fmt.Errorf(
			"store: set execution coverage of asset %s, step %s, technique %s: %w", assetID, methodologyStepID, techniqueID, err)
	}
	return result, nil
}

// upsertExecutionCoverage writes one ExecutionCoverage row unconditionally, overwriting whatever
// status, reason and updated_by it had before. The generated id is only used for a fresh row: ON
// CONFLICT DO UPDATE never lists id in its SET clause, so an existing row keeps its own id --
// upsertCoverage's own reasoning, applied here.
func upsertExecutionCoverage(
	ctx context.Context, tx *sql.Tx, s *Store, engagementID, assetID, methodologyStepID, techniqueID string,
	in ExecutionCoverageInput, updatedBy *string,
) (ExecutionCoverage, error) {
	id := s.ids.NewULID(time.Now().UTC())
	now := formatTime(time.Now().UTC())

	_, err := tx.ExecContext(ctx, `
		INSERT INTO execution_coverage (
			id, engagement_id, asset_id, methodology_step_id, technique_id, status, reason, origin, updated_by, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, 'manual', ?, ?)
		ON CONFLICT (engagement_id, asset_id, methodology_step_id, technique_id) DO UPDATE SET
			status = excluded.status, reason = excluded.reason, origin = excluded.origin,
			updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		id, engagementID, assetID, methodologyStepID, techniqueID, in.Status, in.Reason, updatedBy, now,
	)
	if err != nil {
		return ExecutionCoverage{}, fmt.Errorf(
			"upsert execution coverage of asset %s, step %s, technique %s: %w", assetID, methodologyStepID, techniqueID, err)
	}
	return scanExecutionCoverage(ctx, tx, engagementID, assetID, methodologyStepID, techniqueID)
}

func scanExecutionCoverage(ctx context.Context, q querier, engagementID, assetID, methodologyStepID, techniqueID string) (ExecutionCoverage, error) {
	var ec ExecutionCoverage
	err := q.QueryRowContext(ctx, `
		SELECT id, engagement_id, asset_id, methodology_step_id, technique_id, status, reason, origin, updated_by, updated_at
		FROM execution_coverage
		WHERE engagement_id = ? AND asset_id = ? AND methodology_step_id = ? AND technique_id = ?`,
		engagementID, assetID, methodologyStepID, techniqueID,
	).Scan(&ec.ID, &ec.EngagementID, &ec.AssetID, &ec.MethodologyStepID, &ec.TechniqueID,
		&ec.Status, &ec.Reason, &ec.Origin, &ec.UpdatedBy, &ec.UpdatedAt)
	if err != nil {
		return ExecutionCoverage{}, fmt.Errorf(
			"read execution coverage of asset %s, step %s, technique %s: %w", assetID, methodologyStepID, techniqueID, wrapNotFound(err))
	}
	return ec, nil
}

// GetExecutionCoverage returns every ExecutionCoverage row of engagementID, optionally narrowed to
// one assetID (empty means every asset), ordered by the owning step's own position
// (methodology_step.position) and then by methodology_step_id and technique_id to break ties
// stably. The join to methodology_step is never optional: methodology_step_id is NOT NULL and its
// own foreign key is ON DELETE RESTRICT, so a step referenced by an execution_coverage row can
// never be deleted out from under it -- position is always resolvable, with no fallback path that
// could actually be exercised.
func (s *Store) GetExecutionCoverage(ctx context.Context, engagementID, assetID string) (rows []ExecutionCoverage, err error) {
	result, err := s.db.QueryContext(ctx, `
		SELECT ec.id, ec.engagement_id, ec.asset_id, ec.methodology_step_id, ec.technique_id,
		       ec.status, ec.reason, ec.origin, ec.updated_by, ec.updated_at
		FROM execution_coverage ec
		JOIN methodology_step ms ON ms.id = ec.methodology_step_id
		WHERE ec.engagement_id = ?
		  AND (? = '' OR ec.asset_id = ?)
		ORDER BY ms.position, ec.methodology_step_id, ec.technique_id`,
		engagementID, assetID, assetID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: get execution coverage of engagement %s: %w", engagementID, err)
	}
	defer func() {
		err = errors.Join(err, result.Close())
	}()

	for result.Next() {
		var ec ExecutionCoverage
		if err := result.Scan(&ec.ID, &ec.EngagementID, &ec.AssetID, &ec.MethodologyStepID, &ec.TechniqueID,
			&ec.Status, &ec.Reason, &ec.Origin, &ec.UpdatedBy, &ec.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: get execution coverage of engagement %s: %w", engagementID, err)
		}
		rows = append(rows, ec)
	}
	if err := result.Err(); err != nil {
		return nil, fmt.Errorf("store: get execution coverage of engagement %s: %w", engagementID, err)
	}
	return rows, nil
}

// ExecutionRollup is one entry of ExecutionFindingRollup's own result: how many findings trace back
// to one methodology step or one technique, broken down by severity.
type ExecutionRollup struct {
	Total      int
	BySeverity map[domain.Severity]int
}

// ExecutionFindingRollup aggregates engagementID's own findings by methodology step and by
// technique, optionally narrowed to one assetID (empty means every asset), each into its own map.
// Severity is resolved the same "SeverityAdjusted when present, Severity otherwise" precedence every
// other severity rollup in this codebase already applies (internal/report/model.go's own
// buildFindingsSummary, the matrix's own row colouring) -- not a new field, the finding's own
// effective one.
//
// It counts links, not origins (task FINAL-1). A finding used to name one technique, the one it was
// born from, so counting origin_technique_id was the same as counting what it covered; a finding now
// links every technique it satisfies, and counting the birth column would leave every technique
// after the first showing zero findings on a cockpit that has them. A finding linked to two
// techniques therefore counts once under each -- and once, not twice, under a single technique it
// happens to link through two different steps, since each of those is its own cell.
//
// A finding with no links contributes to neither map.
func (s *Store) ExecutionFindingRollup(ctx context.Context, engagementID, assetID string) (byStep, byTechnique map[string]ExecutionRollup, err error) {
	byStep, err = rollupFindingsByLink(ctx, s.db, "ft.methodology_step_id", engagementID, assetID)
	if err != nil {
		return nil, nil, fmt.Errorf("store: execution finding rollup of engagement %s: %w", engagementID, err)
	}
	byTechnique, err = rollupFindingsByLink(ctx, s.db, "ft.technique_id", engagementID, assetID)
	if err != nil {
		return nil, nil, fmt.Errorf("store: execution finding rollup of engagement %s: %w", engagementID, err)
	}
	return byStep, byTechnique, nil
}

// rollupFindingsByLink is ExecutionFindingRollup's own shared implementation for both of its maps.
// groupColumn is always exactly "ft.methodology_step_id" or "ft.technique_id", one of two fixed,
// code-authored literals selected by the two call sites in this file, never external input -- the
// same pattern listTestCases' own activeFilter already uses for a column name that has to be part of
// the query text rather than a bound parameter.
//
// DISTINCT on the finding: a finding linked to the same technique through two steps appears twice in
// the join, and counting it twice under that technique would report more findings than the
// engagement has.
func rollupFindingsByLink(
	ctx context.Context, q querier, groupColumn, engagementID, assetID string,
) (result map[string]ExecutionRollup, err error) {
	query := `
		SELECT DISTINCT ` + groupColumn + `, f.id, f.severity, f.severity_adjusted
		FROM finding_technique ft
		JOIN finding f ON f.id = ft.finding_id
		WHERE f.engagement_id = ?
		  AND (? = '' OR f.asset_id = ?)`
	rows, err := q.QueryContext(ctx, query, engagementID, assetID, assetID)
	if err != nil {
		return nil, fmt.Errorf("roll up findings by %s: %w", groupColumn, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	result = make(map[string]ExecutionRollup)
	for rows.Next() {
		var groupID, findingID, severity string
		var severityAdjusted sql.NullString
		if err := rows.Scan(&groupID, &findingID, &severity, &severityAdjusted); err != nil {
			return nil, fmt.Errorf("scan finding rolled up by %s: %w", groupColumn, err)
		}
		effective := domain.Severity(severity)
		if severityAdjusted.Valid && severityAdjusted.String != "" {
			effective = domain.Severity(severityAdjusted.String)
		}

		r := result[groupID]
		if r.BySeverity == nil {
			r.BySeverity = make(map[domain.Severity]int)
		}
		r.Total++
		r.BySeverity[effective]++
		result[groupID] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("roll up findings by %s: %w", groupColumn, err)
	}
	return result, nil
}
