// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// insertRawUser writes a minimal internal user_account row: finding_lock.user_id is a foreign key,
// so a lock test needs a real row to reference. is_active = 0 sidesteps ADR 0009's "TOTP mandatory
// for active internal accounts" CHECK, which a disposable test user has no reason to satisfy.
func insertRawUser(t *testing.T, s *Store, id string) {
	t.Helper()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO user_account (id, kind, role, email, display_name, password_hash, totp_enabled, is_active, created_at, updated_at)
		VALUES (?, 'internal', 'pentester', ?, ?, 'x', 0, 0, ?, ?)`,
		id, id+"@example.com", id, now, now,
	)
	if err != nil {
		t.Fatalf("insert raw user %s: %v", id, err)
	}
}

func TestAcquireLockSucceedsWhenFree(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawUser(t, s, "alice")

	lock, err := s.AcquireLock(ctx, e.ID, f.ID, "alice", time.Hour)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	if lock.UserID != "alice" || lock.FindingID != f.ID {
		t.Errorf("lock = %+v, want user alice on finding %s", lock, f.ID)
	}

	got, err := s.GetLock(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetLock: %v", err)
	}
	if got != lock {
		t.Errorf("GetLock = %+v, want %+v", got, lock)
	}
}

func TestAcquireLockRefusedWhenAlreadyHeld(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawUser(t, s, "alice")
	insertRawUser(t, s, "bob")

	if _, err := s.AcquireLock(ctx, e.ID, f.ID, "alice", time.Hour); err != nil {
		t.Fatalf("first AcquireLock: %v", err)
	}

	_, err := s.AcquireLock(ctx, e.ID, f.ID, "bob", time.Hour)
	var lockHeld *ErrLockHeld
	if !errors.As(err, &lockHeld) {
		t.Fatalf("second AcquireLock error = %v, want *ErrLockHeld", err)
	}
	if lockHeld.HolderUserID != "alice" {
		t.Errorf("HolderUserID = %q, want alice", lockHeld.HolderUserID)
	}
}

func TestAcquireLockFindingMustBelongToEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateCompleteFinding(t, s, e1.ID, a.ID)
	insertRawUser(t, s, "alice")

	_, err := s.AcquireLock(ctx, e2.ID, f.ID, "alice", time.Hour)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("AcquireLock across engagements = %v, want ErrNotFound", err)
	}
}

// TestAcquireLockConcurrentOnlyOneWins is the task's first named test: "primeiro editor vence" has
// to hold up when two acquisitions race, not just when they happen to be sequential in a test.
func TestAcquireLockConcurrentOnlyOneWins(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	const n = 20
	userIDs := make([]string, n)
	for i := range userIDs {
		userIDs[i] = fmt.Sprintf("user-%d", i)
		insertRawUser(t, s, userIDs[i])
	}

	var wg sync.WaitGroup
	errs := make([]error, n)
	winners := make([]string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			lock, err := s.AcquireLock(ctx, e.ID, f.ID, userIDs[i], time.Hour)
			errs[i] = err
			if err == nil {
				winners[i] = lock.UserID
			}
		}(i)
	}
	wg.Wait()

	var wins int
	for i, err := range errs {
		if err == nil {
			wins++
			continue
		}
		var lockHeld *ErrLockHeld
		if !errors.As(err, &lockHeld) {
			t.Errorf("goroutine %d: error = %v, want nil or *ErrLockHeld", i, err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d of %d concurrent acquisitions won, want exactly 1", wins, n)
	}

	final, err := s.GetLock(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetLock: %v", err)
	}
	var winner string
	for _, w := range winners {
		if w != "" {
			winner = w
		}
	}
	if final.UserID != winner {
		t.Errorf("stored lock holder = %q, want the winning goroutine's user %q", final.UserID, winner)
	}
}

// TestAcquireLockExpiredLockDoesNotBlock is the task's second named test. The lock is acquired
// with a negative ttl so it is already expired the instant it is written, the same end state a
// closed browser leaves behind, without a real sleep in the test.
func TestAcquireLockExpiredLockDoesNotBlock(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawUser(t, s, "alice")
	insertRawUser(t, s, "bob")

	if _, err := s.AcquireLock(ctx, e.ID, f.ID, "alice", -time.Hour); err != nil {
		t.Fatalf("initial (already expired) AcquireLock: %v", err)
	}

	lock, err := s.AcquireLock(ctx, e.ID, f.ID, "bob", time.Hour)
	if err != nil {
		t.Fatalf("AcquireLock over an expired lock: %v", err)
	}
	if lock.UserID != "bob" {
		t.Errorf("lock.UserID = %q, want bob", lock.UserID)
	}

	if n := countRows(t, s,
		`SELECT count(*) FROM audit_event WHERE action = 'finding_lock.reclaimed' AND subject_id = ?`, f.ID,
	); n != 1 {
		t.Errorf("audit_event rows for the reclaim = %d, want 1", n)
	}
}

func TestGetLockExpiredReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawUser(t, s, "alice")

	if _, err := s.AcquireLock(ctx, e.ID, f.ID, "alice", -time.Hour); err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}

	_, err := s.GetLock(ctx, e.ID, f.ID)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("GetLock on an expired lock = %v, want ErrNotFound", err)
	}
}

func TestGetLockNoneReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	_, err := s.GetLock(ctx, e.ID, f.ID)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("GetLock with no lock at all = %v, want ErrNotFound", err)
	}
}

func TestRenewLockExtendsExpiry(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawUser(t, s, "alice")

	first, err := s.AcquireLock(ctx, e.ID, f.ID, "alice", time.Minute)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}

	renewed, err := s.RenewLock(ctx, e.ID, f.ID, "alice", time.Hour)
	if err != nil {
		t.Fatalf("RenewLock: %v", err)
	}
	if renewed.ExpiresAt <= first.ExpiresAt {
		t.Errorf("renewed ExpiresAt %q is not later than the original %q", renewed.ExpiresAt, first.ExpiresAt)
	}
	if renewed.UserID != "alice" {
		t.Errorf("UserID = %q, want alice", renewed.UserID)
	}
}

func TestRenewLockRefusedForWrongUser(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawUser(t, s, "alice")
	insertRawUser(t, s, "bob")

	if _, err := s.AcquireLock(ctx, e.ID, f.ID, "alice", time.Hour); err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}

	_, err := s.RenewLock(ctx, e.ID, f.ID, "bob", time.Hour)
	if !errors.Is(err, ErrLockNotHeld) {
		t.Errorf("RenewLock by a non-holder = %v, want ErrLockNotHeld", err)
	}
}

func TestRenewLockRefusedOnceExpired(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawUser(t, s, "alice")

	if _, err := s.AcquireLock(ctx, e.ID, f.ID, "alice", -time.Hour); err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}

	_, err := s.RenewLock(ctx, e.ID, f.ID, "alice", time.Hour)
	if !errors.Is(err, ErrLockNotHeld) {
		t.Errorf("RenewLock on an already expired lock = %v, want ErrLockNotHeld: expired means gone, not renewable", err)
	}
}

func TestReleaseLockRemovesIt(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawUser(t, s, "alice")
	insertRawUser(t, s, "bob")

	if _, err := s.AcquireLock(ctx, e.ID, f.ID, "alice", time.Hour); err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	if err := s.ReleaseLock(ctx, e.ID, f.ID, "alice"); err != nil {
		t.Fatalf("ReleaseLock: %v", err)
	}

	if _, err := s.GetLock(ctx, e.ID, f.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetLock after release = %v, want ErrNotFound", err)
	}

	// The finding is now free for anyone, immediately.
	if _, err := s.AcquireLock(ctx, e.ID, f.ID, "bob", time.Hour); err != nil {
		t.Errorf("AcquireLock after release: %v", err)
	}
}

func TestReleaseLockRefusedForWrongUser(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawUser(t, s, "alice")
	insertRawUser(t, s, "bob")

	if _, err := s.AcquireLock(ctx, e.ID, f.ID, "alice", time.Hour); err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}

	err := s.ReleaseLock(ctx, e.ID, f.ID, "bob")
	if !errors.Is(err, ErrLockNotHeld) {
		t.Errorf("ReleaseLock by a non-holder = %v, want ErrLockNotHeld", err)
	}
	if _, err := s.GetLock(ctx, e.ID, f.ID); err != nil {
		t.Errorf("lock was removed despite the refused release: GetLock: %v", err)
	}
}

// TestForceReleaseLockRemovesAnyLockAndAudits is the task's other named requirement: an admin
// override succeeds regardless of who holds the lock, and is recorded.
func TestForceReleaseLockRemovesAnyLockAndAudits(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawUser(t, s, "alice")

	if _, err := s.AcquireLock(ctx, e.ID, f.ID, "alice", time.Hour); err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}

	if err := s.ForceReleaseLock(ctx, e.ID, f.ID, "admin-1"); err != nil {
		t.Fatalf("ForceReleaseLock: %v", err)
	}

	if _, err := s.GetLock(ctx, e.ID, f.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetLock after force release = %v, want ErrNotFound", err)
	}

	if n := countRows(t, s,
		`SELECT count(*) FROM audit_event WHERE action = 'finding_lock.force_released' AND subject_id = ? AND actor_user_id = ?`,
		f.ID, "admin-1",
	); n != 1 {
		t.Errorf("audit_event rows for the force release = %d, want 1", n)
	}
}

func TestForceReleaseLockNoOpWithoutAuditWhenNoLockExists(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if err := s.ForceReleaseLock(ctx, e.ID, f.ID, "admin-1"); err != nil {
		t.Fatalf("ForceReleaseLock: %v", err)
	}

	if n := countRows(t, s, `SELECT count(*) FROM audit_event WHERE subject_id = ?`, f.ID); n != 0 {
		t.Errorf("audit_event rows = %d, want 0: nothing was actually overridden", n)
	}
}
