// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
)

func mustCreateSession(
	t *testing.T, s *Store, userID string, surface auth.Surface, now time.Time,
) (auth.SessionRecord, string) {
	t.Helper()
	rec, token, err := s.CreateSession(
		context.Background(), userID, surface, "203.0.113.1", "test-agent", now, auth.DefaultTimeouts,
	)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return rec, token
}

func TestCreateSessionThenGetByTokenHashRoundTrips(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID := mustCreateInternalUser(t, s, "session-user@example.com")
	now := time.Now().UTC()

	rec, token := mustCreateSession(t, s, userID, auth.SurfaceInternal, now)
	if rec.ID == "" || rec.UserID != userID || rec.Surface != auth.SurfaceInternal {
		t.Fatalf("created record = %+v", rec)
	}
	if token == "" {
		t.Fatal("token is empty")
	}

	got, err := s.GetSessionByTokenHash(ctx, auth.HashSessionToken(token), auth.SurfaceInternal)
	if err != nil {
		t.Fatalf("GetSessionByTokenHash: %v", err)
	}
	if got.ID != rec.ID || got.UserID != userID || got.TokenHash != rec.TokenHash {
		t.Fatalf("got = %+v, want it to match created record %+v", got, rec)
	}
	if got.RevokedAt != nil {
		t.Error("RevokedAt is set on a freshly created session")
	}
}

// TestGetSessionByTokenHashScopesToSurface proves a session created for one surface cannot be
// found by asking the other surface's table lookup for it, even with the exact same token hash --
// the store-level half of docs/security.md section 3.1's "cookies de sessão usam nomes distintos e
// Path distintos por superfície."
func TestGetSessionByTokenHashScopesToSurface(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID := mustCreateInternalUser(t, s, "surface-scoped@example.com")
	now := time.Now().UTC()

	_, token := mustCreateSession(t, s, userID, auth.SurfaceInternal, now)

	_, err := s.GetSessionByTokenHash(ctx, auth.HashSessionToken(token), auth.SurfacePortal)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetSessionByTokenHash for the wrong surface = %v, want ErrNotFound", err)
	}
}

func TestGetSessionByTokenHashNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if _, err := s.GetSessionByTokenHash(ctx, "no-such-hash", auth.SurfacePortal); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestTouchSessionUpdatesLastSeenAt(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID := mustCreateInternalUser(t, s, "touch@example.com")
	now := time.Now().UTC()
	rec, token := mustCreateSession(t, s, userID, auth.SurfaceInternal, now)

	later := now.Add(10 * time.Minute).Truncate(time.Second)
	if err := s.TouchSession(ctx, rec.ID, later); err != nil {
		t.Fatalf("TouchSession: %v", err)
	}

	got, err := s.GetSessionByTokenHash(ctx, auth.HashSessionToken(token), auth.SurfaceInternal)
	if err != nil {
		t.Fatalf("GetSessionByTokenHash: %v", err)
	}
	if !got.LastSeenAt.Equal(later) {
		t.Errorf("LastSeenAt = %v, want %v", got.LastSeenAt, later)
	}
}

func TestTouchSessionNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if err := s.TouchSession(ctx, "does-not-exist", time.Now().UTC()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestRevokeSessionSetsRevokedAt(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID := mustCreateInternalUser(t, s, "revoke@example.com")
	now := time.Now().UTC()
	rec, token := mustCreateSession(t, s, userID, auth.SurfaceInternal, now)

	revokedAt := now.Add(time.Minute).Truncate(time.Second)
	if err := s.RevokeSession(ctx, rec.ID, revokedAt); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}

	got, err := s.GetSessionByTokenHash(ctx, auth.HashSessionToken(token), auth.SurfaceInternal)
	if err != nil {
		t.Fatalf("GetSessionByTokenHash: %v", err)
	}
	if got.RevokedAt == nil || !got.RevokedAt.Equal(revokedAt) {
		t.Errorf("RevokedAt = %v, want %v", got.RevokedAt, revokedAt)
	}
}

// TestRevokeSessionIsIdempotent is RevokeSession's own documented contract: calling it twice, or
// against an id that never existed, must not be an error.
func TestRevokeSessionIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID := mustCreateInternalUser(t, s, "idempotent@example.com")
	now := time.Now().UTC()
	rec, _ := mustCreateSession(t, s, userID, auth.SurfaceInternal, now)

	if err := s.RevokeSession(ctx, rec.ID, now); err != nil {
		t.Fatalf("first RevokeSession: %v", err)
	}
	if err := s.RevokeSession(ctx, rec.ID, now.Add(time.Minute)); err != nil {
		t.Fatalf("second RevokeSession: %v", err)
	}
	if err := s.RevokeSession(ctx, "never-existed", now); err != nil {
		t.Fatalf("RevokeSession on unknown id: %v", err)
	}
}

// TestRevokeSessionDoesNotOverwriteFirstRevokedAt confirms the WHERE revoked_at IS NULL clause
// actually does something: a second revoke at a later time must not move the original timestamp.
func TestRevokeSessionDoesNotOverwriteFirstRevokedAt(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID := mustCreateInternalUser(t, s, "no-overwrite@example.com")
	now := time.Now().UTC()
	rec, token := mustCreateSession(t, s, userID, auth.SurfaceInternal, now)

	first := now.Add(time.Minute).Truncate(time.Second)
	if err := s.RevokeSession(ctx, rec.ID, first); err != nil {
		t.Fatalf("first RevokeSession: %v", err)
	}
	if err := s.RevokeSession(ctx, rec.ID, first.Add(time.Hour)); err != nil {
		t.Fatalf("second RevokeSession: %v", err)
	}

	got, err := s.GetSessionByTokenHash(ctx, auth.HashSessionToken(token), auth.SurfaceInternal)
	if err != nil {
		t.Fatalf("GetSessionByTokenHash: %v", err)
	}
	if got.RevokedAt == nil || !got.RevokedAt.Equal(first) {
		t.Errorf("RevokedAt = %v, want the first revocation's timestamp %v unchanged", got.RevokedAt, first)
	}
}
