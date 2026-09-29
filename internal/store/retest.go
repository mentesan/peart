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

// Retest is one verification cycle recorded against a finding.
type Retest struct {
	ID          string
	FindingID   string
	PerformedOn string
	Result      domain.RetestResult
	Notes       string
	PerformedBy *string
	CreatedAt   string
}

// RetestInput is the subset of Retest a caller supplies on create.
type RetestInput struct {
	PerformedOn string
	Result      domain.RetestResult
	Notes       string
	PerformedBy *string
}

// CreateRetest records a new Retest against findingID, scoped to engagementID, and recomputes
// finding.verification_status in the same transaction: see recomputeVerificationStatus, the only
// function in this package (or anywhere else) that writes that column.
func (s *Store) CreateRetest(ctx context.Context, engagementID, findingID string, in RetestInput) (Retest, error) {
	var result Retest
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}

		now := time.Now().UTC()
		r := Retest{
			ID:          s.ids.NewULID(now),
			FindingID:   findingID,
			PerformedOn: in.PerformedOn,
			Result:      in.Result,
			Notes:       in.Notes,
			PerformedBy: in.PerformedBy,
			CreatedAt:   formatTime(now),
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO retest (id, finding_id, performed_on, result, notes, performed_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			r.ID, r.FindingID, r.PerformedOn, r.Result, r.Notes, r.PerformedBy, r.CreatedAt,
		); err != nil {
			return fmt.Errorf("insert retest: %w", err)
		}

		if err := recomputeVerificationStatus(ctx, tx, findingID); err != nil {
			return err
		}

		result = r
		return nil
	})
	if err != nil {
		return Retest{}, fmt.Errorf("store: create retest of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return result, nil
}

// UpdateRetest corrects the Retest identified by retestID, within findingID's history, scoped to
// engagementID, and recomputes finding.verification_status in the same transaction: a corrected
// result is exactly as much a change to the history as a new or deleted cycle is, per docs/adr/0013.
//
// performed_by is deliberately not part of RetestInput's HTTP schema and this method never touches
// the column: api/openapi.yaml's own description frames this route as "fixing a typo," not
// reassigning who performed the retest, and RetestInput carries nothing that could express that
// distinction anyway.
func (s *Store) UpdateRetest(ctx context.Context, engagementID, findingID, retestID string, in RetestInput) (Retest, error) {
	var result Retest
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}

		res, err := tx.ExecContext(ctx, `
			UPDATE retest SET performed_on = ?, result = ?, notes = ? WHERE id = ? AND finding_id = ?`,
			in.PerformedOn, in.Result, in.Notes, retestID, findingID,
		)
		if err != nil {
			return fmt.Errorf("update retest: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		if err := recomputeVerificationStatus(ctx, tx, findingID); err != nil {
			return err
		}

		result, err = scanRetestByID(ctx, tx, findingID, retestID)
		return err
	})
	if err != nil {
		return Retest{}, fmt.Errorf(
			"store: update retest %s of finding %s in engagement %s: %w", retestID, findingID, engagementID, err)
	}
	return result, nil
}

func scanRetestByID(ctx context.Context, q querier, findingID, retestID string) (Retest, error) {
	var r Retest
	err := q.QueryRowContext(ctx, `
		SELECT id, finding_id, performed_on, result, notes, performed_by, created_at
		FROM retest WHERE id = ? AND finding_id = ?`, retestID, findingID,
	).Scan(&r.ID, &r.FindingID, &r.PerformedOn, &r.Result, &r.Notes, &r.PerformedBy, &r.CreatedAt)
	if err != nil {
		return Retest{}, wrapNotFound(err)
	}
	return r, nil
}

// RetestScope returns the finding and engagement ids retestID belongs to, or ErrNotFound. It plays
// the same role for /retests/{retestId}'s flat path that finding.go's FindingEngagementID plays for
// /findings/{findingId}: the one deliberate exception in this file that reads by a bare identifier
// with no scope already supplied, existing only so a caller can validate the returned engagement id
// against the current session before trusting anything else this retest names.
func (s *Store) RetestScope(ctx context.Context, retestID string) (findingID, engagementID string, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT r.finding_id, f.engagement_id FROM retest r JOIN finding f ON f.id = r.finding_id WHERE r.id = ?`,
		retestID,
	).Scan(&findingID, &engagementID)
	if err != nil {
		return "", "", fmt.Errorf("store: retest scope of %s: %w", retestID, wrapNotFound(err))
	}
	return findingID, engagementID, nil
}

// SetDisposition declares findingID's disposition, scoped to engagementID with the same belonging
// check GetFinding applies. It is housed here rather than in finding.go because task 5.8 treats
// retest cycles and disposition declaration as one theme: two independent axes a human, or the
// retest service for verification_status, moves outside the working-copy PATCH/publish lifecycle
// FindingInput otherwise owns. Unlike verification_status, disposition is never derived from
// history -- there is nothing to recompute, only whatever the most recent caller declared.
//
// Validating that a non-none disposition carries a reason is the HTTP layer's job, per this task's
// own instruction ("recusada na validação"); finding.disposition's own CHECK constraint, requiring a
// non-empty disposition_reason whenever disposition is not none, is the backstop this method still
// relies on, not the primary defense.
func (s *Store) SetDisposition(ctx context.Context, engagementID, findingID string, disposition domain.Disposition, reason string, setBy *string) (Finding, error) {
	var f Finding
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}

		now := formatTime(time.Now().UTC())
		if _, err := tx.ExecContext(ctx, `
			UPDATE finding SET disposition = ?, disposition_reason = ?, disposition_by = ?, disposition_at = ?
			WHERE id = ?`,
			string(disposition), reason, setBy, now, findingID,
		); err != nil {
			return fmt.Errorf("set disposition of finding %s: %w", findingID, err)
		}

		var err error
		f, err = scanFinding(ctx, tx, engagementID, findingID)
		return err
	})
	if err != nil {
		return Finding{}, fmt.Errorf("store: set disposition of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return f, nil
}

// DeleteRetest removes the Retest identified by retestID from findingID's history, scoped to
// engagementID, and recomputes finding.verification_status from whatever remains -- the case
// docs/adr/0013 and this task call out by name: deleting the most recent retest can move the
// status backward, from fixed to open or to reopened, because recomputeVerificationStatus always
// rederives from the full remaining history rather than patching the old value. There is no
// special case for "was this the most recent one": the same recomputation runs regardless of which
// retest was deleted.
func (s *Store) DeleteRetest(ctx context.Context, engagementID, findingID, retestID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `DELETE FROM retest WHERE id = ? AND finding_id = ?`, retestID, findingID)
		if err != nil {
			return fmt.Errorf("delete retest: %w", err)
		}
		if err := requireRowsAffected(result); err != nil {
			return err
		}

		return recomputeVerificationStatus(ctx, tx, findingID)
	})
	if err != nil {
		return fmt.Errorf("store: delete retest %s of finding %s in engagement %s: %w", retestID, findingID, engagementID, err)
	}
	return nil
}

// ListRetests returns every Retest of findingID, scoped to engagementID, ordered the same way
// domain.DeriveVerificationStatus orders them: by PerformedOn, then by CreatedAt as the tiebreaker.
func (s *Store) ListRetests(ctx context.Context, engagementID, findingID string) ([]Retest, error) {
	if err := requireFindingInEngagement(ctx, s.db, engagementID, findingID); err != nil {
		return nil, fmt.Errorf("store: list retests of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	retests, err := listRetests(ctx, s.db, findingID)
	if err != nil {
		return nil, fmt.Errorf("store: list retests of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return retests, nil
}

func listRetests(ctx context.Context, q querier, findingID string) (retests []Retest, err error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, finding_id, performed_on, result, notes, performed_by, created_at
		FROM retest WHERE finding_id = ? ORDER BY performed_on, created_at`, findingID)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var r Retest
		if err := rows.Scan(&r.ID, &r.FindingID, &r.PerformedOn, &r.Result, &r.Notes, &r.PerformedBy, &r.CreatedAt); err != nil {
			return nil, err
		}
		retests = append(retests, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return retests, nil
}

// recomputeVerificationStatus reads findingID's full retest history and writes the derived status
// to finding.verification_status. This is the only function in the entire codebase that does: no
// other INSERT or UPDATE against the finding table names this column, which
// TestOnlyRetestWritesVerificationStatus in retest_test.go checks mechanically, across every
// source file in this package, not just by inspection of this one.
//
// Every caller in this file runs this inside the same transaction as the retest mutation that
// preceded it, per docs/adr/0013's "recalculada pela aplicação na mesma transação de qualquer
// inserção, alteração ou exclusão de reteste": CreateRetest and DeleteRetest for "inserção" and
// "exclusão", UpdateRetest (task 5.8) for "alteração".
func recomputeVerificationStatus(ctx context.Context, tx *sql.Tx, findingID string) error {
	status, err := deriveVerificationStatusFromHistory(ctx, tx, findingID)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE finding SET verification_status = ? WHERE id = ?`, status, findingID,
	); err != nil {
		return fmt.Errorf("write verification_status of finding %s: %w", findingID, err)
	}
	return nil
}

// deriveVerificationStatusFromHistory reads findingID's full retest history and returns what
// domain.DeriveVerificationStatus computes from it, without writing anything. recomputeVerification
// Status is the only caller that writes the result; internal/store/integrity.go's
// ListVerificationStatusDivergence calls this same function to compare against what is stored,
// specifically so the two can never compute the derivation differently from each other.
func deriveVerificationStatusFromHistory(ctx context.Context, q querier, findingID string) (domain.VerificationStatus, error) {
	retests, err := listRetests(ctx, q, findingID)
	if err != nil {
		return "", fmt.Errorf("read retest history of finding %s: %w", findingID, err)
	}

	outcomes := make([]domain.RetestOutcome, len(retests))
	for i, r := range retests {
		performedOn, err := time.Parse(time.DateOnly, r.PerformedOn)
		if err != nil {
			return "", fmt.Errorf("parse performed_on of retest %s: %w", r.ID, err)
		}
		createdAt, err := time.Parse(time.RFC3339, r.CreatedAt)
		if err != nil {
			return "", fmt.Errorf("parse created_at of retest %s: %w", r.ID, err)
		}
		outcomes[i] = domain.RetestOutcome{PerformedOn: performedOn, CreatedAt: createdAt, Result: r.Result}
	}

	return domain.DeriveVerificationStatus(outcomes), nil
}

// LatestRetestAt is the date of the most recent retest anywhere in engagementID, or nil when the
// engagement has none.
//
// It exists for the retest summary (ADR 0018), which must not claim a retest that never happened:
// with a date it says the states reflect a retest and when; without one it says they reflect the
// initial test. Scoped through finding, like every other read of this table: a retest belongs to a
// finding, and a finding to exactly one engagement.
func (s *Store) LatestRetestAt(ctx context.Context, engagementID string) (*string, error) {
	var performedOn sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT max(r.performed_on)
		FROM retest r
		JOIN finding f ON f.id = r.finding_id
		WHERE f.engagement_id = ?`, engagementID,
	).Scan(&performedOn)
	if err != nil {
		return nil, fmt.Errorf("store: latest retest of engagement %s: %w", engagementID, err)
	}
	if !performedOn.Valid {
		return nil, nil
	}
	return &performedOn.String, nil
}
