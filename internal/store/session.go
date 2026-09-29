// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/mentesan/peart/internal/auth"
)

// CreateSession builds a brand new auth.SessionRecord for userID on surface -- id from this
// Store's own domain.IDGenerator, the same as every other primary key this package assigns -- and
// persists it in one insert. It returns the record and the raw token to send the client; only the
// record's TokenHash is ever written to session.token_hash, matching auth.NewSession's own
// "armazenado no banco apenas como hash."
func (s *Store) CreateSession(
	ctx context.Context, userID string, surface auth.Surface, ip, userAgent string,
	now time.Time, timeouts auth.Timeouts,
) (auth.SessionRecord, string, error) {
	id := s.ids.NewULID(now)
	rec, token, err := auth.NewSession(id, userID, surface, ip, userAgent, now, timeouts)
	if err != nil {
		return auth.SessionRecord{}, "", fmt.Errorf("store: create session: %w", err)
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO session (id, user_id, surface, token_hash, ip, user_agent, created_at, last_seen_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.UserID, string(rec.Surface), rec.TokenHash, rec.IP, rec.UserAgent,
		formatTime(rec.CreatedAt), formatTime(rec.LastSeenAt), formatTime(rec.ExpiresAt),
	)
	if err != nil {
		return auth.SessionRecord{}, "", fmt.Errorf("store: create session: %w", err)
	}
	return rec, token, nil
}

// GetSessionByTokenHash returns the session matching tokenHash on surface, or ErrNotFound. It
// returns whatever the row says, revoked or expired included: deciding whether the record is still
// usable is auth.SessionRecord.IsValid's job, kept a pure function of the record and the caller's
// clock, not this method's.
func (s *Store) GetSessionByTokenHash(
	ctx context.Context, tokenHash string, surface auth.Surface,
) (auth.SessionRecord, error) {
	var (
		rec                              auth.SessionRecord
		surfaceStr                       string
		createdAt, lastSeenAt, expiresAt string
		revokedAt                        sql.NullString
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id, user_id, surface, token_hash, ip, user_agent, created_at, last_seen_at, expires_at, revoked_at
		FROM session WHERE token_hash = ? AND surface = ?`, tokenHash, string(surface),
	).Scan(&rec.ID, &rec.UserID, &surfaceStr, &rec.TokenHash, &rec.IP, &rec.UserAgent,
		&createdAt, &lastSeenAt, &expiresAt, &revokedAt)
	if err != nil {
		return auth.SessionRecord{}, fmt.Errorf("store: get session: %w", wrapNotFound(err))
	}

	rec.Surface = auth.Surface(surfaceStr)
	if rec.CreatedAt, err = time.Parse(time.RFC3339, createdAt); err != nil {
		return auth.SessionRecord{}, fmt.Errorf("store: get session: parse created_at: %w", err)
	}
	if rec.LastSeenAt, err = time.Parse(time.RFC3339, lastSeenAt); err != nil {
		return auth.SessionRecord{}, fmt.Errorf("store: get session: parse last_seen_at: %w", err)
	}
	if rec.ExpiresAt, err = time.Parse(time.RFC3339, expiresAt); err != nil {
		return auth.SessionRecord{}, fmt.Errorf("store: get session: parse expires_at: %w", err)
	}
	if revokedAt.Valid {
		t, err := time.Parse(time.RFC3339, revokedAt.String)
		if err != nil {
			return auth.SessionRecord{}, fmt.Errorf("store: get session: parse revoked_at: %w", err)
		}
		rec.RevokedAt = &t
	}
	return rec, nil
}

// TouchSession sets session.last_seen_at, the sliding half of docs/security.md section 3.3's two
// timeouts. It returns ErrNotFound if id does not name an existing session.
func (s *Store) TouchSession(ctx context.Context, id string, lastSeenAt time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE session SET last_seen_at = ? WHERE id = ?`, formatTime(lastSeenAt), id)
	if err != nil {
		return fmt.Errorf("store: touch session %s: %w", id, err)
	}
	if err := requireRowsAffected(result); err != nil {
		return fmt.Errorf("store: touch session %s: %w", id, err)
	}
	return nil
}

// RevokeSession sets session.revoked_at for id, only if it is not already revoked. Revoking an
// already-revoked or nonexistent session is not an error: logout is idempotent, and a caller
// resolving a session from a stale or already-used cookie should not see a failure for it.
func (s *Store) RevokeSession(ctx context.Context, id string, revokedAt time.Time) error {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE session SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`,
		formatTime(revokedAt), id,
	); err != nil {
		return fmt.Errorf("store: revoke session %s: %w", id, err)
	}
	return nil
}
