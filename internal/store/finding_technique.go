// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// ErrAlreadyLinked means the finding already satisfies that technique under that methodology step.
// Linking it again is the same statement made twice, not a second fact, so it is refused by name
// rather than silently duplicated or silently ignored: a caller that meant to reorder or to link a
// different step should hear about it.
var ErrAlreadyLinked = errors.New("store: finding is already linked to that technique under that step")

// FindingTechnique is one link between a finding and a technique it satisfies, under the methodology
// step that technique was run from. Position 0 is the primary link, whose technique leads in the
// editor; the rest are references, in the order the pentester put them.
type FindingTechnique struct {
	ID                string
	FindingID         string
	TechniqueID       string
	MethodologyStepID string
	Position          int
	CreatedAt         string

	// TechniqueExternalID and TechniqueTitle are the technique's own identity, joined for a caller
	// rendering the list; StepTitle and StepPosition likewise for the step. None is stored on the
	// link: the link records which technique, not what that technique said, which is the whole
	// difference between this and the technique_snapshot it replaced.
	TechniqueExternalID string
	TechniqueTitle      string
	StepTitle           string
	StepPosition        int
}

// LinkTechnique records that findingID satisfies techniqueID under methodologyStepID, appending it
// after whatever links the finding already has -- or as the primary link when it has none.
//
// It never touches the finding's own content. The content is authored once and lives on finding;
// this only adds a row saying which technique that content also answers to.
//
// Linking lights the coverage cell the link names: an engagement that has a finding for (asset,
// step, technique) has, by definition, tested it and found something. The asset comes from the
// finding itself, which is what makes the cell unambiguous without the caller naming it.
func (s *Store) LinkTechnique(
	ctx context.Context, findingID, techniqueID, methodologyStepID string,
) (FindingTechnique, error) {
	var link FindingTechnique
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		engagementID, assetID, err := findingScope(ctx, tx, findingID)
		if err != nil {
			return err
		}

		var exists int
		if err := tx.QueryRowContext(ctx, `
			SELECT count(*) FROM finding_technique
			WHERE finding_id = ? AND technique_id = ? AND methodology_step_id = ?`,
			findingID, techniqueID, methodologyStepID,
		).Scan(&exists); err != nil {
			return fmt.Errorf("look up existing link: %w", err)
		}
		if exists > 0 {
			return ErrAlreadyLinked
		}

		var next sql.NullInt64
		if err := tx.QueryRowContext(ctx,
			`SELECT max(position) FROM finding_technique WHERE finding_id = ?`, findingID,
		).Scan(&next); err != nil {
			return fmt.Errorf("read link order: %w", err)
		}
		position := 0
		if next.Valid {
			position = int(next.Int64) + 1
		}

		now := formatTime(time.Now().UTC())
		id := s.ids.NewULID(time.Now().UTC())
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO finding_technique (id, finding_id, technique_id, methodology_step_id, position, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			id, findingID, techniqueID, methodologyStepID, position, now,
		); err != nil {
			return fmt.Errorf("insert link: %w", err)
		}
		// The linked techniques are half of the published union: a new link can add codes to it.
		if err := markPendingChanges(ctx, tx, findingID); err != nil {
			return err
		}

		if _, err := upsertExecutionCoverage(ctx, tx, s, engagementID, assetID, methodologyStepID, techniqueID,
			ExecutionCoverageInput{Status: domain.CoverageTestedWithFinding}, nil,
		); err != nil {
			return fmt.Errorf("mark execution coverage tested_with_finding: %w", err)
		}

		link = FindingTechnique{
			ID: id, FindingID: findingID, TechniqueID: techniqueID,
			MethodologyStepID: methodologyStepID, Position: position, CreatedAt: now,
		}
		return nil
	})
	if err != nil {
		return FindingTechnique{}, fmt.Errorf("store: link technique %s to finding %s: %w", techniqueID, findingID, err)
	}
	return link, nil
}

// UnlinkTechnique removes one link and closes the gap it left, so the remaining links keep an
// unambiguous order and whatever was second becomes primary.
//
// Nothing moves but the order. There is no per-technique content to carry over when the primary link
// changes: the finding's content is one set of fields on the finding itself, composed by the
// pentester, and it stays exactly as it was -- which is what "the next link inherits the current
// content" means in a model where the content was never per-technique to begin with.
//
// Coverage is reverted only when this was the last finding on that cell, and only from
// tested_with_finding: a cell someone marked not_tested or not_applicable, with the reason those
// statuses require, is a deliberate judgement about testing, and unlinking a finding is not a reason
// to erase it. The reverted cell is an ordinary tested_no_finding afterward, editable like any other.
func (s *Store) UnlinkTechnique(ctx context.Context, findingID, techniqueID, methodologyStepID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		engagementID, assetID, err := findingScope(ctx, tx, findingID)
		if err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			DELETE FROM finding_technique
			WHERE finding_id = ? AND technique_id = ? AND methodology_step_id = ?`,
			findingID, techniqueID, methodologyStepID,
		)
		if err != nil {
			return fmt.Errorf("delete link: %w", err)
		}
		if err := requireRowsAffected(result); err != nil {
			return err
		}
		if err := renumberFindingTechniques(ctx, tx, findingID); err != nil {
			return err
		}
		if err := markPendingChanges(ctx, tx, findingID); err != nil {
			return err
		}
		return revertCoverageIfLastFinding(ctx, tx, s, engagementID, assetID, methodologyStepID, techniqueID)
	})
	if err != nil {
		return fmt.Errorf("store: unlink technique %s from finding %s: %w", techniqueID, findingID, err)
	}
	return nil
}

// ListFindingTechniques returns findingID's own links in position order, each carrying the technique
// and step it names.
func (s *Store) ListFindingTechniques(ctx context.Context, findingID string) ([]FindingTechnique, error) {
	links, err := listFindingTechniques(ctx, s.db, findingID)
	if err != nil {
		return nil, fmt.Errorf("store: list techniques of finding %s: %w", findingID, err)
	}
	return links, nil
}

// TechniqueCountsByFinding returns, for each id in findingIDs, its total linked-technique count --
// zero for a finding with none. Restricted to findingIDs, the same "one aggregated query over the
// page's own ids, never the table at large" shape store.engagementCountsByClient and
// findingTalliesByEngagement already establish for their own per-row counts (task FINDINGS-REDESIGN).
func (s *Store) TechniqueCountsByFinding(ctx context.Context, findingIDs []string) (map[string]int, error) {
	counts, err := techniqueCountsByFinding(ctx, s.db, findingIDs)
	if err != nil {
		return nil, fmt.Errorf("store: technique counts by finding: %w", err)
	}
	return counts, nil
}

func techniqueCountsByFinding(ctx context.Context, q querier, findingIDs []string) (counts map[string]int, err error) {
	counts = make(map[string]int, len(findingIDs))
	if len(findingIDs) == 0 {
		return counts, nil
	}

	placeholders := make([]string, len(findingIDs))
	args := make([]any, len(findingIDs))
	for i, id := range findingIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := fmt.Sprintf(`
		SELECT finding_id, COUNT(*)
		FROM finding_technique
		WHERE finding_id IN (%s)
		GROUP BY finding_id`, strings.Join(placeholders, ","))

	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	for rows.Next() {
		var findingID string
		var count int
		if err := rows.Scan(&findingID, &count); err != nil {
			return nil, err
		}
		counts[findingID] = count
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return counts, nil
}

func listFindingTechniques(ctx context.Context, q querier, findingID string) (links []FindingTechnique, err error) {
	rows, err := q.QueryContext(ctx, `
		SELECT ft.id, ft.finding_id, ft.technique_id, ft.methodology_step_id, ft.position, ft.created_at,
		       t.external_id, t.title, ms.title, ms.position
		FROM finding_technique ft
		JOIN technique t ON t.id = ft.technique_id
		JOIN methodology_step ms ON ms.id = ft.methodology_step_id
		WHERE ft.finding_id = ?
		ORDER BY ft.position`, findingID)
	if err != nil {
		return nil, fmt.Errorf("query links: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var l FindingTechnique
		if err := rows.Scan(
			&l.ID, &l.FindingID, &l.TechniqueID, &l.MethodologyStepID, &l.Position, &l.CreatedAt,
			&l.TechniqueExternalID, &l.TechniqueTitle, &l.StepTitle, &l.StepPosition,
		); err != nil {
			return nil, fmt.Errorf("scan link: %w", err)
		}
		links = append(links, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query links: %w", err)
	}
	return links, nil
}

// findingScope reads the engagement and asset a finding belongs to, which is what turns a (step,
// technique) pair into the one coverage cell a link is about.
func findingScope(ctx context.Context, q querier, findingID string) (engagementID, assetID string, err error) {
	err = q.QueryRowContext(ctx,
		`SELECT engagement_id, asset_id FROM finding WHERE id = ?`, findingID,
	).Scan(&engagementID, &assetID)
	if err != nil {
		return "", "", fmt.Errorf("look up finding %s: %w", findingID, wrapNotFound(err))
	}
	return engagementID, assetID, nil
}

// renumberFindingTechniques closes gaps left by a removal, keeping positions contiguous from zero so
// "the primary link" is always position 0 and never a hole.
//
// Two passes through negative positions, the same shift ReorderSteps already uses on
// methodology_step: idx_finding_technique_position is unique, so writing the final numbers directly
// would collide with the rows not yet moved.
func renumberFindingTechniques(ctx context.Context, tx *sql.Tx, findingID string) (err error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id FROM finding_technique WHERE finding_id = ? ORDER BY position`, findingID)
	if err != nil {
		return fmt.Errorf("list links to renumber: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return errors.Join(fmt.Errorf("scan link id: %w", err), rows.Close())
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("list links to renumber: %w", err)
	}

	for i, id := range ids {
		if _, err := tx.ExecContext(ctx,
			`UPDATE finding_technique SET position = ? WHERE id = ?`, -(i + 1), id,
		); err != nil {
			return fmt.Errorf("shift link %s: %w", id, err)
		}
	}
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx,
			`UPDATE finding_technique SET position = ? WHERE id = ?`, i, id,
		); err != nil {
			return fmt.Errorf("renumber link %s: %w", id, err)
		}
	}
	return nil
}

// revertCoverageIfLastFinding turns a cell back to tested_no_finding once nothing links it any more.
//
// Both guards matter. Another finding still linking the cell means it is still tested with a
// finding, so nothing changes. A cell in any status other than tested_with_finding was put there by
// a person -- not_tested and not_applicable both require a written reason -- and unlinking a finding
// says nothing about that judgement, so it is left alone.
func revertCoverageIfLastFinding(
	ctx context.Context, tx *sql.Tx, s *Store, engagementID, assetID, methodologyStepID, techniqueID string,
) error {
	var remaining int
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*) FROM finding_technique ft
		JOIN finding f ON f.id = ft.finding_id
		WHERE ft.technique_id = ? AND ft.methodology_step_id = ?
		  AND f.engagement_id = ? AND f.asset_id = ?`,
		techniqueID, methodologyStepID, engagementID, assetID,
	).Scan(&remaining); err != nil {
		return fmt.Errorf("count remaining findings on the cell: %w", err)
	}
	if remaining > 0 {
		return nil
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE execution_coverage SET status = ?, updated_at = ?
		WHERE engagement_id = ? AND asset_id = ? AND methodology_step_id = ? AND technique_id = ?
		  AND status = ?`,
		domain.CoverageTestedNoFinding, formatTime(time.Now().UTC()),
		engagementID, assetID, methodologyStepID, techniqueID, domain.CoverageTestedWithFinding,
	); err != nil {
		return fmt.Errorf("revert execution coverage to tested_no_finding: %w", err)
	}
	return nil
}

// EngagementStepHasTechnique reports whether (methodologyStepID, techniqueID) is a real pair in the
// methodology engagementID adopted: the step belongs to that methodology, and the technique is one
// the step runs.
//
// A link lights the coverage cell it names, and a cell only means something when the methodology has
// it. Linking a technique to a step it does not belong to would write a coverage row for a cell that
// exists nowhere in the plan -- a number the cockpit could never show and nobody could reconcile --
// so the pair is checked before the link is made, on the server, whatever the interface offered.
func (s *Store) EngagementStepHasTechnique(
	ctx context.Context, engagementID, methodologyStepID, techniqueID string,
) (bool, error) {
	var found int
	err := s.db.QueryRowContext(ctx, `
		SELECT count(*)
		FROM methodology_step_technique mst
		JOIN methodology_step ms ON ms.id = mst.methodology_step_id
		JOIN engagement_methodology em ON em.methodology_id = ms.methodology_id
		WHERE em.engagement_id = ? AND mst.methodology_step_id = ? AND mst.technique_id = ?`,
		engagementID, methodologyStepID, techniqueID,
	).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("store: check step %s runs technique %s: %w", methodologyStepID, techniqueID, err)
	}
	return found > 0, nil
}
