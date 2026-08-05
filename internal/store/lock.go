package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	sqlite "modernc.org/sqlite"
	sqlitelib "modernc.org/sqlite/lib"
)

// isPrimaryKeyViolation reports whether err is specifically a primary key conflict, as opposed to
// any other SQLite constraint failure. AcquireLock needs this distinction, not the broader
// isConstraintViolation engagement.go uses for DeleteClient: finding_lock.user_id is also a
// foreign key, so a bad or deleted userID fails the same INSERT with a different SQLite error
// (SQLITE_CONSTRAINT_FOREIGNKEY), and treating that as "a lock row already exists" would send
// AcquireLock off to read a row that was never written, reporting a confusing "not found" instead
// of the real problem.
func isPrimaryKeyViolation(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	return sqliteErr.Code() == sqlitelib.SQLITE_CONSTRAINT_PRIMARYKEY
}

// FindingLock is one row of finding_lock: who is currently editing a finding's working copy, and
// until when their claim to it is honoured without contest.
type FindingLock struct {
	FindingID  string
	UserID     string
	AcquiredAt string
	ExpiresAt  string
}

// ErrLockHeld means AcquireLock found a live lock already held by someone else. HolderUserID and
// AcquiredAt are what docs/ux-flows.md section 5 asks the interface to show while another
// pentester edits: "quem e desde quando."
type ErrLockHeld struct {
	HolderUserID string
	AcquiredAt   string
}

func (e *ErrLockHeld) Error() string {
	return fmt.Sprintf("store: finding lock held by %s since %s", e.HolderUserID, e.AcquiredAt)
}

// ErrLockNotHeld means RenewLock or ReleaseLock was asked to act on a lock the calling user does
// not currently, live, hold: either no lock exists, it belongs to someone else, or it expired.
// Renewing and releasing are not ways to acquire; AcquireLock is, and treats exactly this
// situation as the lock being free.
var ErrLockNotHeld = errors.New("store: finding lock is not held by this user")

// AcquireLock attempts to acquire the edit lock on findingID, scoped to engagementID, for userID,
// valid until ttl from now. "Primeiro editor vence" (docs/prd.md section 5.3): it succeeds
// immediately if no lock row exists yet, via finding_lock's primary key on finding_id turning a
// second concurrent INSERT attempt into a constraint failure instead of two callers both believing
// they won. If a row exists but its expires_at has already passed, the lock is treated as if it
// did not exist -- a browser closed without releasing must not lock a finding forever -- and
// reclaiming it is recorded in audit_event, since taking over who may edit is exactly the
// authorization-boundary change docs/security.md section 9's rule asks every such event to record.
// If a row exists and has not expired, AcquireLock returns *ErrLockHeld naming the current holder.
func (s *Store) AcquireLock(ctx context.Context, engagementID, findingID, userID string, ttl time.Duration) (FindingLock, error) {
	var result FindingLock
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}

		now := time.Now().UTC()
		expiresAt := now.Add(ttl)

		_, err := tx.ExecContext(ctx,
			`INSERT INTO finding_lock (finding_id, user_id, acquired_at, expires_at) VALUES (?, ?, ?, ?)`,
			findingID, userID, formatTime(now), formatTime(expiresAt),
		)
		if err == nil {
			result = FindingLock{FindingID: findingID, UserID: userID, AcquiredAt: formatTime(now), ExpiresAt: formatTime(expiresAt)}
			return nil
		}
		if !isPrimaryKeyViolation(err) {
			return fmt.Errorf("insert lock: %w", err)
		}

		existing, err := scanFindingLock(ctx, tx, findingID)
		if err != nil {
			return err
		}
		if existing.ExpiresAt >= formatTime(now) {
			return &ErrLockHeld{HolderUserID: existing.UserID, AcquiredAt: existing.AcquiredAt}
		}

		reclaimResult, err := tx.ExecContext(ctx,
			`UPDATE finding_lock SET user_id = ?, acquired_at = ?, expires_at = ? WHERE finding_id = ? AND expires_at < ?`,
			userID, formatTime(now), formatTime(expiresAt), findingID, formatTime(now),
		)
		if err != nil {
			return fmt.Errorf("reclaim expired lock: %w", err)
		}
		n, err := reclaimResult.RowsAffected()
		if err != nil {
			return fmt.Errorf("reclaim expired lock: %w", err)
		}
		if n == 0 {
			// Lost a race to reclaim the same expired lock; report whoever won it, not a stale
			// snapshot from before this statement ran.
			current, err := scanFindingLock(ctx, tx, findingID)
			if err != nil {
				return err
			}
			return &ErrLockHeld{HolderUserID: current.UserID, AcquiredAt: current.AcquiredAt}
		}

		if err := insertAuditEvent(ctx, tx, s, auditEvent{
			Surface:      "internal",
			ActorUserID:  &userID,
			ActorKind:    "internal",
			Action:       "finding_lock.reclaimed",
			SubjectType:  "finding",
			SubjectID:    findingID,
			EngagementID: &engagementID,
			Detail:       map[string]any{"previous_holder": existing.UserID},
		}); err != nil {
			return err
		}

		result = FindingLock{FindingID: findingID, UserID: userID, AcquiredAt: formatTime(now), ExpiresAt: formatTime(expiresAt)}
		return nil
	})
	if err != nil {
		var lockHeld *ErrLockHeld
		if errors.As(err, &lockHeld) {
			return FindingLock{}, lockHeld
		}
		return FindingLock{}, fmt.Errorf("store: acquire lock on finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return result, nil
}

// RenewLock extends userID's lock on findingID by ttl from now. It returns ErrLockNotHeld unless
// userID currently, live, holds the lock: renewal is not a second way to acquire one.
func (s *Store) RenewLock(ctx context.Context, engagementID, findingID, userID string, ttl time.Duration) (FindingLock, error) {
	var result FindingLock
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}

		now := time.Now().UTC()
		newExpiresAt := now.Add(ttl)
		res, err := tx.ExecContext(ctx,
			`UPDATE finding_lock SET expires_at = ? WHERE finding_id = ? AND user_id = ? AND expires_at >= ?`,
			formatTime(newExpiresAt), findingID, userID, formatTime(now),
		)
		if err != nil {
			return fmt.Errorf("renew lock: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return ErrLockNotHeld
		}

		result, err = scanFindingLock(ctx, tx, findingID)
		return err
	})
	if err != nil {
		return FindingLock{}, fmt.Errorf("store: renew lock on finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return result, nil
}

// ReleaseLock releases userID's lock on findingID. Unlike AcquireLock and RenewLock, it does not
// check expiry: a caller releasing the lock it believes it still holds is cleanup, not a contested
// claim, so the current holder can always let go even if its lease technically ran out first.
// ReleaseLock returns ErrLockNotHeld if userID does not hold the lock at all.
func (s *Store) ReleaseLock(ctx context.Context, engagementID, findingID, userID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM finding_lock WHERE finding_id = ? AND user_id = ?`, findingID, userID)
		if err != nil {
			return fmt.Errorf("release lock: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return ErrLockNotHeld
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: release lock on finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return nil
}

// ForceReleaseLock removes whatever lock exists on findingID, regardless of who holds it or
// whether it has expired, on adminUserID's authority. docs/prd.md section 5.3 requires this to be
// possible and audited; a forced override of who may edit is exactly the authorization-boundary
// change docs/security.md section 9's rule names first. It is a no-op, and writes no audit event,
// if there was no lock to remove: nothing was overridden.
//
// Whether adminUserID is actually permitted to do this is an authorization decision for the HTTP
// layer (a later phase) to make before ever calling this method; this method's job is only to
// perform the override correctly and record who did it, not to decide who is allowed to ask.
func (s *Store) ForceReleaseLock(ctx context.Context, engagementID, findingID, adminUserID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}

		var existing sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT user_id FROM finding_lock WHERE finding_id = ?`, findingID).Scan(&existing); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return fmt.Errorf("check existing lock: %w", err)
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM finding_lock WHERE finding_id = ?`, findingID); err != nil {
			return fmt.Errorf("force release lock: %w", err)
		}

		return insertAuditEvent(ctx, tx, s, auditEvent{
			Surface:      "internal",
			ActorUserID:  &adminUserID,
			ActorKind:    "internal",
			Action:       "finding_lock.force_released",
			SubjectType:  "finding",
			SubjectID:    findingID,
			EngagementID: &engagementID,
			Detail:       map[string]any{"previous_holder": existing.String},
		})
	})
	if err != nil {
		return fmt.Errorf("store: force release lock on finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return nil
}

// GetLock returns the current lock on findingID, or ErrNotFound if there is none or the one on
// record has already expired: an expired lock is not there, in every sense this package treats it.
func (s *Store) GetLock(ctx context.Context, engagementID, findingID string) (FindingLock, error) {
	if err := requireFindingInEngagement(ctx, s.db, engagementID, findingID); err != nil {
		return FindingLock{}, fmt.Errorf("store: get lock on finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	lock, err := scanFindingLock(ctx, s.db, findingID)
	if err != nil {
		return FindingLock{}, fmt.Errorf("store: get lock on finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	if lock.ExpiresAt < formatTime(time.Now().UTC()) {
		return FindingLock{}, fmt.Errorf("store: get lock on finding %s in engagement %s: %w", findingID, engagementID, ErrNotFound)
	}
	return lock, nil
}

func scanFindingLock(ctx context.Context, q querier, findingID string) (FindingLock, error) {
	var lock FindingLock
	err := q.QueryRowContext(ctx,
		`SELECT finding_id, user_id, acquired_at, expires_at FROM finding_lock WHERE finding_id = ?`, findingID,
	).Scan(&lock.FindingID, &lock.UserID, &lock.AcquiredAt, &lock.ExpiresAt)
	if err != nil {
		return FindingLock{}, fmt.Errorf("read lock: %w", wrapNotFound(err))
	}
	return lock, nil
}

// requireFindingInEngagement is requireAssetInEngagement's counterpart for finding: it returns
// ErrNotFound unless findingID names a Finding that belongs to engagementID, the same belonging
// check invariant #11 asks every write in this package to make.
func requireFindingInEngagement(ctx context.Context, q querier, engagementID, findingID string) error {
	var exists int
	err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM finding WHERE id = ? AND engagement_id = ?`, findingID, engagementID,
	).Scan(&exists)
	if err != nil {
		return fmt.Errorf("check finding %s belongs to engagement %s: %w", findingID, engagementID, err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	return nil
}

// auditEvent is the narrow, local shape lock.go needs to write an audit_event row. A general
// audit API belongs to a later task; this is not it, only what acquiring, reclaiming and force
// releasing a lock need, and every field it accepts is an identifier, never content, per
// CLAUDE.md's invariant that the audit trail carries identifiers and counters and nothing else.
type auditEvent struct {
	Surface      string
	ActorUserID  *string
	ActorKind    string
	Action       string
	SubjectType  string
	SubjectID    string
	EngagementID *string
	Detail       map[string]any
}

func insertAuditEvent(ctx context.Context, tx *sql.Tx, s *Store, e auditEvent) error {
	detail, err := json.Marshal(e.Detail)
	if err != nil {
		return fmt.Errorf("encode audit detail: %w", err)
	}
	now := time.Now().UTC()
	_, err = tx.ExecContext(ctx, `
		INSERT INTO audit_event (id, occurred_at, surface, actor_user_id, actor_kind, action, subject_type, subject_id, engagement_id, detail)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ids.NewULID(now), formatTime(now), e.Surface, e.ActorUserID, e.ActorKind, e.Action, e.SubjectType, e.SubjectID, e.EngagementID, string(detail),
	)
	if err != nil {
		return fmt.Errorf("insert audit event: %w", err)
	}
	return nil
}
