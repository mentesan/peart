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
// inserção, alteração ou exclusão de reteste" -- there being no UpdateRetest in this package (the
// task asks only for record and delete), "alteração" here has nothing to apply to yet.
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
