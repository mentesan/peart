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

// CoverageOrigin says why a coverage row has the status it has. It is not a domain enum: the
// context for this task is migrations/0001_init.sql, not internal/domain, and origin has no
// derivation logic of its own the way, say, VerificationStatus does -- it is just a label this
// package uses to decide what a later bulk action may overwrite.
type CoverageOrigin string

const (
	// CoverageOriginDefault is the schema's own DEFAULT, for a row nobody has touched yet.
	CoverageOriginDefault CoverageOrigin = "default"
	// CoverageOriginBulk marks a row written by BulkSetCoverage.
	CoverageOriginBulk CoverageOrigin = "bulk"
	// CoverageOriginManual marks a row written by SetCoverage, an individual, deliberate choice.
	// A later BulkSetCoverage over the same category leaves a manual row untouched.
	CoverageOriginManual CoverageOrigin = "manual"
)

// Coverage is one row of the master coverage matrix: what happened when one Test Case was checked
// against one Asset. TestCaseCode and CategoryID are denormalised from test_case, read alongside
// every Coverage row via a join: api/openapi.yaml's Coverage schema carries both, since the
// interface lists coverage by category and needs the catalogue's own stable code, not just an
// opaque test_case_id, without a second round trip per row.
type Coverage struct {
	ID           string
	EngagementID string
	AssetID      string
	TestCaseID   string
	TestCaseCode string
	CategoryID   string
	Status       domain.CoverageStatus
	Reason       string
	Origin       CoverageOrigin
	UpdatedBy    *string
	UpdatedAt    string
}

// CoverageInput is the status and reason a caller supplies, individually or as part of a bulk
// action.
type CoverageInput struct {
	Status domain.CoverageStatus
	Reason string
}

// ErrCoverageReasonRequired means Status is not_tested or not_applicable without a Reason. The
// schema's own CHECK on coverage already refuses this for any non-default origin, but this package
// checks it itself first, before opening a transaction at all, so that a bulk action over a whole
// category fails on the first bad input instead of partway through writing rows -- "recusado antes
// de qualquer escrita", the task's own words.
var ErrCoverageReasonRequired = errors.New("store: this status requires a reason")

func requireReasonForStatus(status domain.CoverageStatus, reason string) error {
	if (status == domain.CoverageNotTested || status == domain.CoverageNotApplicable) && reason == "" {
		return ErrCoverageReasonRequired
	}
	return nil
}

// SetCoverage writes a single Coverage row for (assetID, testCaseID), scoped to engagementID, with
// origin CoverageOriginManual: an individual, deliberate choice that a later BulkSetCoverage over
// the same category will not overwrite. Unlike a bulk action, SetCoverage always wins over
// whatever origin the row had before, including a previous manual choice -- the caller editing this
// one item right now is the most specific instruction there is.
func (s *Store) SetCoverage(ctx context.Context, engagementID, assetID, testCaseID string, in CoverageInput, updatedBy *string) (Coverage, error) {
	if err := requireReasonForStatus(in.Status, in.Reason); err != nil {
		return Coverage{}, fmt.Errorf("store: set coverage of asset %s, test case %s: %w", assetID, testCaseID, err)
	}

	var result Coverage
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireAssetInEngagement(ctx, tx, engagementID, assetID); err != nil {
			return err
		}
		var err error
		result, err = upsertCoverage(ctx, tx, s, engagementID, assetID, testCaseID, in, CoverageOriginManual, updatedBy)
		return err
	})
	if err != nil {
		return Coverage{}, fmt.Errorf("store: set coverage of asset %s, test case %s: %w", assetID, testCaseID, err)
	}
	return result, nil
}

// BulkCoverageResult is what BulkSetCoverage reports back: how many rows it actually wrote, and how
// many it left alone because they were CoverageOriginManual. docs/prd.md section 7.2 exists because
// a bulk action over a hundred-item category with no such report leaves a pentester unable to tell
// "changed" from "already had a manual answer" apart.
type BulkCoverageResult struct {
	Written   int
	Preserved int
}

// BulkSetCoverage applies in to every active Test Case in categoryID, for assetID, scoped to
// engagementID, with origin CoverageOriginBulk -- except a row that is already CoverageOriginManual,
// which is preserved untouched. Each row is written with a single conditional UPSERT
// (ON CONFLICT ... DO UPDATE ... WHERE origin != 'manual'), so the read that decides "is this row
// manual" and the write that would overwrite it never race against a concurrent SetCoverage on the
// same row: either the UPSERT's own snapshot of origin was already 'manual', or it was not and the
// write proceeds atomically within that one statement.
func (s *Store) BulkSetCoverage(ctx context.Context, engagementID, assetID, categoryID string, in CoverageInput, updatedBy *string) (BulkCoverageResult, error) {
	if err := requireReasonForStatus(in.Status, in.Reason); err != nil {
		return BulkCoverageResult{}, fmt.Errorf(
			"store: bulk set coverage of asset %s, category %s: %w", assetID, categoryID, err)
	}

	var result BulkCoverageResult
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireAssetInEngagement(ctx, tx, engagementID, assetID); err != nil {
			return err
		}
		if err := requireCategoryExists(ctx, tx, categoryID); err != nil {
			return err
		}

		testCaseIDs, err := activeTestCaseIDsInCategory(ctx, tx, categoryID)
		if err != nil {
			return err
		}

		for _, testCaseID := range testCaseIDs {
			written, err := bulkUpsertCoverage(ctx, tx, s, engagementID, assetID, testCaseID, in, updatedBy)
			if err != nil {
				return err
			}
			if written {
				result.Written++
			} else {
				result.Preserved++
			}
		}
		return nil
	})
	if err != nil {
		return BulkCoverageResult{}, fmt.Errorf("store: bulk set coverage of asset %s, category %s: %w", assetID, categoryID, err)
	}
	return result, nil
}

func requireCategoryExists(ctx context.Context, tx *sql.Tx, categoryID string) error {
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM test_case_category WHERE id = ?`, categoryID).Scan(&exists); err != nil {
		return fmt.Errorf("check category %s exists: %w", categoryID, err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	return nil
}

func activeTestCaseIDsInCategory(ctx context.Context, tx *sql.Tx, categoryID string) (ids []string, err error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id FROM test_case WHERE category_id = ? AND is_active = 1 ORDER BY position, id`, categoryID)
	if err != nil {
		return nil, fmt.Errorf("list test cases of category %s: %w", categoryID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("list test cases of category %s: %w", categoryID, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list test cases of category %s: %w", categoryID, err)
	}
	return ids, nil
}

// upsertCoverage writes one Coverage row unconditionally, overwriting whatever origin it had
// before. The generated id is only used for a fresh row: ON CONFLICT DO UPDATE never lists id in
// its SET clause, so an existing row keeps its own id regardless of what this INSERT proposed.
func upsertCoverage(ctx context.Context, tx *sql.Tx, s *Store, engagementID, assetID, testCaseID string, in CoverageInput, origin CoverageOrigin, updatedBy *string) (Coverage, error) {
	id := s.ids.NewULID(time.Now().UTC())
	now := formatTime(time.Now().UTC())

	_, err := tx.ExecContext(ctx, `
		INSERT INTO coverage (id, engagement_id, asset_id, test_case_id, status, reason, origin, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (asset_id, test_case_id) DO UPDATE SET
			status = excluded.status, reason = excluded.reason, origin = excluded.origin,
			updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		id, engagementID, assetID, testCaseID, in.Status, in.Reason, origin, updatedBy, now,
	)
	if err != nil {
		return Coverage{}, fmt.Errorf("upsert coverage of asset %s, test case %s: %w", assetID, testCaseID, err)
	}
	return scanCoverageByAssetTestCase(ctx, tx, assetID, testCaseID)
}

// bulkUpsertCoverage writes one Coverage row for a bulk action, skipping it if its current origin
// is CoverageOriginManual, and reports whether it actually wrote. See BulkSetCoverage's doc comment
// for why this is one conditional UPSERT rather than a separate read-then-write.
func bulkUpsertCoverage(ctx context.Context, tx *sql.Tx, s *Store, engagementID, assetID, testCaseID string, in CoverageInput, updatedBy *string) (written bool, err error) {
	id := s.ids.NewULID(time.Now().UTC())
	now := formatTime(time.Now().UTC())

	result, err := tx.ExecContext(ctx, `
		INSERT INTO coverage (id, engagement_id, asset_id, test_case_id, status, reason, origin, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (asset_id, test_case_id) DO UPDATE SET
			status = excluded.status, reason = excluded.reason, origin = excluded.origin,
			updated_by = excluded.updated_by, updated_at = excluded.updated_at
		WHERE coverage.origin != 'manual'`,
		id, engagementID, assetID, testCaseID, in.Status, in.Reason, CoverageOriginBulk, updatedBy, now,
	)
	if err != nil {
		return false, fmt.Errorf("bulk upsert coverage of asset %s, test case %s: %w", assetID, testCaseID, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("bulk upsert coverage of asset %s, test case %s: %w", assetID, testCaseID, err)
	}
	return n > 0, nil
}

func scanCoverageByAssetTestCase(ctx context.Context, q querier, assetID, testCaseID string) (Coverage, error) {
	var c Coverage
	err := q.QueryRowContext(ctx, `
		SELECT c.id, c.engagement_id, c.asset_id, c.test_case_id, tc.code, tc.category_id,
		       c.status, c.reason, c.origin, c.updated_by, c.updated_at
		FROM coverage c JOIN test_case tc ON tc.id = c.test_case_id
		WHERE c.asset_id = ? AND c.test_case_id = ?`, assetID, testCaseID,
	).Scan(&c.ID, &c.EngagementID, &c.AssetID, &c.TestCaseID, &c.TestCaseCode, &c.CategoryID,
		&c.Status, &c.Reason, &c.Origin, &c.UpdatedBy, &c.UpdatedAt)
	if err != nil {
		return Coverage{}, fmt.Errorf("read coverage of asset %s, test case %s: %w", assetID, testCaseID, wrapNotFound(err))
	}
	return c, nil
}

// GetCoverage returns the Coverage row for (assetID, testCaseID), scoped to engagementID.
func (s *Store) GetCoverage(ctx context.Context, engagementID, assetID, testCaseID string) (Coverage, error) {
	if err := requireAssetInEngagement(ctx, s.db, engagementID, assetID); err != nil {
		return Coverage{}, fmt.Errorf("store: get coverage of asset %s, test case %s: %w", assetID, testCaseID, err)
	}
	c, err := scanCoverageByAssetTestCase(ctx, s.db, assetID, testCaseID)
	if err != nil {
		return Coverage{}, fmt.Errorf("store: get coverage of asset %s, test case %s: %w", assetID, testCaseID, err)
	}
	return c, nil
}

// GetCoverageByID returns the Coverage row identified by id, with no engagement scope of its own to
// check against: id is a real primary key, not a client-supplied compound lookup the way
// (assetID, testCaseID) is for GetCoverage, so there is nothing to confirm belongs to anything else.
// PATCH /coverage/{coverageId} (internal/httpapi) is what does the actual scope check, by reading
// EngagementID off the row this returns and confirming the actor may see that engagement, the same
// negation-by-default shape requireFinding uses for /findings/{findingId}.
func (s *Store) GetCoverageByID(ctx context.Context, id string) (Coverage, error) {
	var c Coverage
	err := s.db.QueryRowContext(ctx, `
		SELECT c.id, c.engagement_id, c.asset_id, c.test_case_id, tc.code, tc.category_id,
		       c.status, c.reason, c.origin, c.updated_by, c.updated_at
		FROM coverage c JOIN test_case tc ON tc.id = c.test_case_id
		WHERE c.id = ?`, id,
	).Scan(&c.ID, &c.EngagementID, &c.AssetID, &c.TestCaseID, &c.TestCaseCode, &c.CategoryID,
		&c.Status, &c.Reason, &c.Origin, &c.UpdatedBy, &c.UpdatedAt)
	if err != nil {
		return Coverage{}, fmt.Errorf("store: get coverage %s: %w", id, wrapNotFound(err))
	}
	return c, nil
}

// CoverageFilter narrows ListCoverage. A zero value matches every Coverage row of the engagement.
type CoverageFilter struct {
	AssetID     string
	FrameworkID string
	Status      domain.CoverageStatus
}

// ListCoverage returns Coverage rows of engagementID matching filter, ordered by id -- a ULID, so
// this is also creation order -- starting strictly after the id named by after, up to limit rows.
// after empty means "from the start"; this is the keyset shape internal/httpapi/page.go's Paginate
// expects, including that a caller wanting page detection passes limit one larger than the page
// size it actually wants to show. engagement_id is a real column on coverage, so scoping is a
// direct WHERE clause here, unlike GetCoverage's pair-of-values lookup, which has no such column of
// its own to filter on and instead confirms the asset itself belongs to engagementID.
func (s *Store) ListCoverage(ctx context.Context, engagementID string, filter CoverageFilter, after string, limit int) (coverage []Coverage, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.engagement_id, c.asset_id, c.test_case_id, tc.code, tc.category_id,
		       c.status, c.reason, c.origin, c.updated_by, c.updated_at
		FROM coverage c JOIN test_case tc ON tc.id = c.test_case_id
		WHERE c.engagement_id = ?
		  AND (? = '' OR c.asset_id = ?)
		  AND (? = '' OR tc.framework_id = ?)
		  AND (? = '' OR c.status = ?)
		  AND (? = '' OR c.id > ?)
		ORDER BY c.id
		LIMIT ?`,
		engagementID,
		filter.AssetID, filter.AssetID,
		filter.FrameworkID, filter.FrameworkID,
		string(filter.Status), string(filter.Status),
		after, after,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list coverage of engagement %s: %w", engagementID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var c Coverage
		if err := rows.Scan(&c.ID, &c.EngagementID, &c.AssetID, &c.TestCaseID, &c.TestCaseCode, &c.CategoryID,
			&c.Status, &c.Reason, &c.Origin, &c.UpdatedBy, &c.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: list coverage of engagement %s: %w", engagementID, err)
		}
		coverage = append(coverage, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list coverage of engagement %s: %w", engagementID, err)
	}
	return coverage, nil
}
