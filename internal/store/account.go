// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
)

// ErrEmailAlreadyExists means CreateInternalAccount was asked to create an account with an email
// idx_user_email already holds. Reported as a named sentinel rather than the raw constraint
// violation, per docs/security.md invariant 18: an error returned to a caller never reveals an
// internal detail like a SQLite constraint name.
var ErrEmailAlreadyExists = errors.New("store: an account with this email already exists")

// ErrLastActiveAdmin is DeactivateAccount and DeleteAccount's own shared refusal: removing the
// installation's only remaining active administrator, either way, would leave nobody able to reach
// any AdminOnly() route, including every invite route, with no way back in short of direct
// database surgery.
var ErrLastActiveAdmin = errors.New("store: cannot remove the last active administrator")

// ErrAccountHasHistory is DeleteAccount's own refusal: userID is still referenced by at least one
// ON DELETE RESTRICT foreign key (lead_user_id, created_by, performed_by, and the rest in
// migrations/0001_init.sql) -- the ordinary state for any account that has done real work.
// DeactivateAccount (is_active: false) is what handles that case; DeleteAccount only ever succeeds
// for an account that never touched a real engagement at all.
var ErrAccountHasHistory = errors.New("store: account still has history and cannot be deleted")

// ErrClientNotFound means CreatePortalAccount was refused because clientID names no client. It is
// separate from ErrEmailAlreadyExists because the two send an operator to look in different places,
// and a single error sent them to the wrong one: user_account.client_id is a foreign key, so an id
// naming nothing was reported as a duplicate email for an email that was free.
var ErrClientNotFound = errors.New("store: no such client")

// CreateInternalAccount implements auth.AccountStore. It inserts a new internal account, inactive,
// and its first enrollment token, in one transaction, and records an audit event. It never touches
// totp_secret_enc itself -- there is no secret yet at this stage; see CompleteEnrollment.
func (s *Store) CreateInternalAccount(
	ctx context.Context, actor domain.AuditActor, email, displayName string, role domain.UserRole,
	placeholderPasswordHash, tokenHash string, expiresAt time.Time,
) (userID string, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()
		userID = s.ids.NewULID(now)

		_, err := tx.ExecContext(ctx, `
			INSERT INTO user_account (
				id, kind, role, email, display_name, password_hash,
				totp_enabled, is_active, failed_attempts, created_at, updated_at
			) VALUES (?, 'internal', ?, ?, ?, ?, 0, 0, 0, ?, ?)`,
			userID, string(role), email, displayName, placeholderPasswordHash, formatTime(now), formatTime(now),
		)
		if err != nil {
			if isConstraintViolation(err) {
				return ErrEmailAlreadyExists
			}
			return fmt.Errorf("insert user_account: %w", err)
		}

		if err := insertEnrollmentToken(ctx, tx, s, userID, tokenHash, expiresAt, now); err != nil {
			return err
		}

		_, err = recordAuditEvent(ctx, tx, s, applyActor(actor, AuditEventInput{
			Action:      "account.created",
			SubjectType: "user_account",
			SubjectID:   userID,
			Detail:      map[string]any{"role": string(role)},
		}))
		return err
	})
	if err != nil {
		return "", fmt.Errorf("store: create internal account: %w", err)
	}
	return userID, nil
}

func insertEnrollmentToken(ctx context.Context, tx *sql.Tx, s *Store, userID, tokenHash string, expiresAt, now time.Time) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO account_enrollment_token (id, user_id, token_hash, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?)`,
		s.ids.NewULID(now), userID, tokenHash, formatTime(expiresAt), formatTime(now),
	)
	if err != nil {
		return fmt.Errorf("insert account_enrollment_token: %w", err)
	}
	return nil
}

// retireUnredeemedEnrollmentTokens invalidates every enrollment token of userID that can still be
// redeemed. It is the other half of issuing one: an account has at most one live link, the one most
// recently issued. handbook/guide/users.md states that as the promise a person relies on, with the
// reason -- somebody re-issues a link precisely when they no longer know who is holding the
// previous one -- so leaving the old one alive is the one thing re-issuing exists to prevent.
//
// used_at IS NULL is part of the contract rather than an optimisation: a token already redeemed
// keeps the used_at it has, because that column is when somebody came in and not when a later link
// was issued. No requireRowsAffected: an account with nothing pending is the ordinary case, and
// zero rows here is success.
//
// Callers run this before inserting the replacement. The other order erases the issuance itself,
// which is the worse failure of the two: the account ends up with no redeemable link at all, and
// the refusal its holder meets says nothing about why.
func retireUnredeemedEnrollmentTokens(ctx context.Context, tx *sql.Tx, userID string, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE account_enrollment_token SET used_at = ? WHERE user_id = ? AND used_at IS NULL`,
		formatTime(now), userID,
	); err != nil {
		return fmt.Errorf("retire unredeemed enrollment tokens: %w", err)
	}
	return nil
}

// LookupEnrollmentToken implements auth.AccountStore and auth.PortalAccountStore. isActive is what
// task 9.22's own redemption route uses to tell apart the two shapes account_enrollment_token now
// serves for an internal account: an inactive account (a brand new invite, task 4.6, or a
// lost-TOTP reset, ResetSecondFactor, task 9.17) needs the full ConfirmAccountEnrollment cycle --
// password and a fresh TOTP enrolment together -- while an account ResetPassword (task 9.17) issued
// a token for stays active and TOTP-enabled throughout, so redeeming that one is
// CompletePasswordReset's job below, never CompleteEnrollment's: that method unconditionally
// overwrites totp_secret_enc and mints a new recovery-code batch, which would force a person who
// never lost their authenticator app to set one up again just to change a password.
//
// kind is task 11.5's own addition: the same table now also holds portal (kind = 'client') invite
// tokens, and each surface's own BeginAccountEnrollment/BeginPortalEnrollment uses kind to refuse a
// token that belongs to the other surface's account, before ever reaching a redemption path whose
// own kind = 'internal'/kind = 'client' WHERE clause would otherwise be the only thing catching the
// mismatch -- a confusing internal error instead of the same generic "invalid or expired" every
// other failure of this lookup already answers with.
func (s *Store) LookupEnrollmentToken(
	ctx context.Context, tokenHash string,
) (userID, email string, expiresAt time.Time, used, isActive bool, kind string, err error) {
	var expiresAtStr string
	var usedAt sql.NullString
	err = s.db.QueryRowContext(ctx, `
		SELECT aet.user_id, ua.email, aet.expires_at, aet.used_at, ua.is_active, ua.kind
		FROM account_enrollment_token aet
		JOIN user_account ua ON ua.id = aet.user_id
		WHERE aet.token_hash = ?`, tokenHash,
	).Scan(&userID, &email, &expiresAtStr, &usedAt, &isActive, &kind)
	if err != nil {
		return "", "", time.Time{}, false, false, "", fmt.Errorf("store: lookup enrollment token: %w", wrapNotFound(err))
	}

	expiresAt, err = time.Parse(time.RFC3339, expiresAtStr)
	if err != nil {
		return "", "", time.Time{}, false, false, "", fmt.Errorf("store: lookup enrollment token: parse expires_at: %w", err)
	}
	return userID, email, expiresAt, usedAt.Valid, isActive, kind, nil
}

// CompletePasswordReset implements auth.AccountStore: redeems a ResetPassword-issued token, marking
// it used and overwriting password_hash, together -- the password-only counterpart to
// CompleteEnrollment, touching neither totp_secret_enc, totp_enabled nor is_active, all three of
// which a plain password reset has no business changing. Sessions are already revoked by the time
// this runs (ResetPassword revokes them the moment the token is issued, docs/security.md section
// 3.3's "toda sessão... invalidada em troca de senha" applying from issuance, not only redemption),
// so this does not revoke them a second time.
func (s *Store) CompletePasswordReset(ctx context.Context, userID, tokenHash, passwordHash string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()

		res, err := tx.ExecContext(ctx, `
			UPDATE account_enrollment_token SET used_at = ?
			WHERE token_hash = ? AND used_at IS NULL`,
			formatTime(now), tokenHash,
		)
		if err != nil {
			return fmt.Errorf("mark enrollment token used: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		res, err = tx.ExecContext(ctx, `
			UPDATE user_account SET password_hash = ?, updated_at = ? WHERE id = ? AND kind = 'internal'`,
			passwordHash, formatTime(now), userID,
		)
		if err != nil {
			return fmt.Errorf("update password_hash: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		_, err = recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface: AuditSurfaceInternal, ActorUserID: &userID, ActorKind: AuditActorInternal,
			Action: "account.password_reset_completed", SubjectType: "user_account", SubjectID: userID,
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("store: complete password reset for account %s: %w", userID, err)
	}
	return nil
}

// CreatePortalAccount implements auth.AccountStore, task 11.5's portal counterpart to
// CreateInternalAccount: inserts a new client-kind account, inactive, role NULL, clientID as its
// client_id (the schema's own CHECK enforces exactly one of role/client_id, never both), and its
// first enrollment token, in one transaction. Reuses insertEnrollmentToken, the same helper
// CreateInternalAccount already shares -- account_enrollment_token itself does not distinguish
// which kind of account a row belongs to, only LookupEnrollmentToken's own kind column does.
func (s *Store) CreatePortalAccount(
	ctx context.Context, actor domain.AuditActor,
	email, displayName, clientID, placeholderPasswordHash, tokenHash string, expiresAt time.Time,
) (userID string, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()
		userID = s.ids.NewULID(now)

		// The client is looked up rather than inferred from the insert failing. Two constraints can
		// refuse this row -- the unique index on email and the foreign key on client_id -- and the
		// driver reports the class of the violation, never which one it was. Mapping both to "that
		// email already exists" sent an operator to check an email that was correct, for a client
		// that did not exist (task CREATING-A-PORTAL-ACCOUNT-SAYS-WHAT-FAILED-AND-WHO-TRIED, the
		// same shape THE-REFUSAL-NAMES-WHAT-IS-HOLDING-THE-CLIENT fixed in DeleteClient).
		//
		// In the same transaction as the insert, so nothing can remove the client between the two.
		var clientExists int
		if err := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM client WHERE id = ?`, clientID,
		).Scan(&clientExists); err != nil {
			return fmt.Errorf("check client exists: %w", err)
		}
		if clientExists == 0 {
			return ErrClientNotFound
		}

		_, err := tx.ExecContext(ctx, `
			INSERT INTO user_account (
				id, kind, client_id, email, display_name, password_hash,
				totp_enabled, is_active, failed_attempts, created_at, updated_at
			) VALUES (?, 'client', ?, ?, ?, ?, 0, 0, 0, ?, ?)`,
			userID, clientID, email, displayName, placeholderPasswordHash, formatTime(now), formatTime(now),
		)
		if err != nil {
			if isConstraintViolation(err) {
				return ErrEmailAlreadyExists
			}
			return fmt.Errorf("insert user_account: %w", err)
		}

		if err := insertEnrollmentToken(ctx, tx, s, userID, tokenHash, expiresAt, now); err != nil {
			return err
		}

		_, err = recordAuditEvent(ctx, tx, s, applyActor(actor, AuditEventInput{
			Action: "account.portal_created", SubjectType: "user_account", SubjectID: userID,
			Detail: map[string]any{"client_id": clientID},
		}))
		return err
	})
	if err != nil {
		for _, sentinel := range []error{ErrClientNotFound, ErrEmailAlreadyExists} {
			if errors.Is(err, sentinel) {
				return "", sentinel
			}
		}
		return "", fmt.Errorf("store: create portal account: %w", err)
	}
	return userID, nil
}

// CompletePortalEnrollment implements auth.PortalAccountStore: redeems a portal invite token,
// marking it used and setting password_hash and is_active = 1 together -- the portal counterpart to
// CompleteEnrollment, except it never touches totp_secret_enc or totp_enabled at all.
// docs/security.md section 3.1's own "TOTP é obrigatório para contas internas e opcional para
// contas de cliente" is why: a client account activates on a password alone, with no second-factor
// step to skip or complete.
func (s *Store) CompletePortalEnrollment(ctx context.Context, userID, tokenHash, passwordHash string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()

		res, err := tx.ExecContext(ctx, `
			UPDATE account_enrollment_token SET used_at = ?
			WHERE token_hash = ? AND used_at IS NULL`,
			formatTime(now), tokenHash,
		)
		if err != nil {
			return fmt.Errorf("mark enrollment token used: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		// Clearing deactivated_at here is what makes reactivation exist: there is no separate
		// reactivate verb, and enrolling again is the only way back in, so the column that says an
		// administrator withdrew access has to stop saying it at exactly this write.
		res, err = tx.ExecContext(ctx, `
			UPDATE user_account SET password_hash = ?, is_active = 1, deactivated_at = NULL, updated_at = ?
			WHERE id = ? AND kind = 'client'`,
			passwordHash, formatTime(now), userID,
		)
		if err != nil {
			return fmt.Errorf("update password_hash: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		_, err = recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface: AuditSurfacePortal, ActorUserID: &userID, ActorKind: AuditActorClient,
			Action: "portal.enrollment_completed", SubjectType: "user_account", SubjectID: userID,
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("store: complete portal enrollment for account %s: %w", userID, err)
	}
	return nil
}

// CompleteEnrollment implements auth.AccountStore. totpSecret is stored exactly as given, never
// encrypted or decrypted here: the caller (auth.ConfirmAccountEnrollment, task C-02) already
// encrypted it against the installation master identity before this method ever sees it, and this
// package stays agnostic on purpose -- it is shared with the portal, which must never gain the
// ability to decrypt an internal account's own secret.
func (s *Store) CompleteEnrollment(ctx context.Context, userID, tokenHash, passwordHash string, totpSecret []byte, recoveryCodeHashes []string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()

		res, err := tx.ExecContext(ctx, `
			UPDATE account_enrollment_token SET used_at = ?
			WHERE token_hash = ? AND used_at IS NULL`,
			formatTime(now), tokenHash,
		)
		if err != nil {
			return fmt.Errorf("mark enrollment token used: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		// Clearing deactivated_at here is what makes reactivation exist: there is no separate
		// reactivate verb, and enrolling again is the only way back in, so the column that says an
		// administrator withdrew access has to stop saying it at exactly this write.
		res, err = tx.ExecContext(ctx, `
			UPDATE user_account
			SET password_hash = ?, totp_secret_enc = ?, totp_enabled = 1, is_active = 1,
			    deactivated_at = NULL, updated_at = ?
			WHERE id = ? AND kind = 'internal'`,
			passwordHash, totpSecret, formatTime(now), userID,
		)
		if err != nil {
			return fmt.Errorf("activate user_account: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		for _, hash := range recoveryCodeHashes {
			_, err := tx.ExecContext(ctx, `
				INSERT INTO recovery_code (id, user_id, code_hash, created_at) VALUES (?, ?, ?, ?)`,
				s.ids.NewULID(now), userID, hash, formatTime(now),
			)
			if err != nil {
				return fmt.Errorf("insert recovery_code: %w", err)
			}
		}

		_, err = recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface:     AuditSurfaceInternal,
			ActorUserID: &userID,
			ActorKind:   AuditActorInternal,
			Action:      "account.enrolled",
			SubjectType: "user_account",
			SubjectID:   userID,
			Detail:      map[string]any{"recovery_code_count": len(recoveryCodeHashes)},
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("store: complete enrollment for account %s: %w", userID, err)
	}
	return nil
}

// ConsumeRecoveryCode looks up userID's own recovery codes and marks the first unused one that
// matches presented as used -- docs/security.md section 3.2's own "invalidados no uso," task C-05.
// The matching itself is auth.ConsumeRecoveryCode's own job (constant-time comparison against every
// unused code, never skipped early once a match is found): this method only loads the rows, calls
// it, and performs the single write the match decided on. It needs no master identity -- a recovery
// code is hashed, independent of the TOTP secret's own encryption (task C-02).
//
// The write is a conditional UPDATE, `WHERE id = ? AND used_at IS NULL`, checked for exactly one row
// affected, not a blind write of what auth.ConsumeRecoveryCode already decided in memory: two
// concurrent requests presenting the identical code both pass that in-memory match, but only the
// UPDATE that actually runs first still finds used_at NULL at execution time -- internal/store/db.go's
// own _txlock=immediate plus busy_timeout serialises the two writers, so the second one's UPDATE sees
// the row the first already claimed and affects zero rows. This method reports that the same way it
// reports a wrong code: false, no error, nothing written. That is what makes a recovery code
// single-use under real concurrency, not merely under the ordinary case of one request at a time.
//
// A false return means no code was consumed -- wrong code, already-used code, or lost the race above
// -- and the caller (internal/httpapi's own CompleteTOTP) folds all three into the same generic
// "invalid code" outcome a wrong TOTP code already produces, so a caller probing this path learns
// nothing about which of the three happened.
func (s *Store) ConsumeRecoveryCode(ctx context.Context, userID, presented string, now time.Time) (consumed bool, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, code_hash, used_at FROM recovery_code WHERE user_id = ?`, userID)
		if err != nil {
			return fmt.Errorf("list recovery_code: %w", err)
		}
		var codes []auth.RecoveryCode
		for rows.Next() {
			var c auth.RecoveryCode
			var usedAt sql.NullString
			if err := rows.Scan(&c.ID, &c.CodeHash, &usedAt); err != nil {
				_ = rows.Close()
				return fmt.Errorf("scan recovery_code: %w", err)
			}
			if usedAt.Valid {
				t, err := time.Parse(time.RFC3339, usedAt.String)
				if err != nil {
					_ = rows.Close()
					return fmt.Errorf("parse recovery_code.used_at: %w", err)
				}
				c.UsedAt = &t
			}
			codes = append(codes, c)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("list recovery_code: %w", err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("list recovery_code: %w", err)
		}

		updated, ok := auth.ConsumeRecoveryCode(codes, presented, now)
		if !ok {
			return nil
		}

		// The matched entry is whichever index flipped from unused to used just now -- not simply
		// "the first entry with UsedAt set" in updated, which would find an already-used code from a
		// previous login instead of the one auth.ConsumeRecoveryCode just matched, the moment more
		// than one code in the batch has ever been redeemed.
		var matchedID string
		for i := range codes {
			if codes[i].UsedAt == nil && updated[i].UsedAt != nil {
				matchedID = codes[i].ID
				break
			}
		}

		res, err := tx.ExecContext(ctx, `UPDATE recovery_code SET used_at = ? WHERE id = ? AND used_at IS NULL`,
			formatTime(now), matchedID,
		)
		if err != nil {
			return fmt.Errorf("mark recovery_code used: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("mark recovery_code used: %w", err)
		}
		consumed = n == 1
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("store: consume recovery code for account %s: %w", userID, err)
	}
	return consumed, nil
}

// parseNullableTime turns a nullable RFC3339 column into the *time.Time the account shape uses,
// nil for SQL NULL. Shared by the two account reads because they scan the same two such columns
// and a second hand-rolled copy is where the two would drift.
func parseNullableTime(v sql.NullString) (*time.Time, error) {
	if !v.Valid {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, v.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ListAccounts implements auth.AccountStore.
func (s *Store) ListAccounts(ctx context.Context) (accounts []auth.Account, err error) {
	// created_at has only second precision (formatTime uses time.RFC3339), so two accounts created
	// within the same second tie on it; id DESC breaks the tie correctly because a ULID encodes its
	// own creation instant as a sortable prefix, at finer resolution than created_at ever stores.
	// See TestListAccountsReturnsOnlyInternalAccountsMostRecentFirst, which failed without this the
	// first time it ran.
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, email, display_name, role, locale, is_active, deactivated_at, totp_enabled,
		       avatar_path, avatar_mime, created_at, last_login_at
		FROM user_account
		WHERE kind = 'internal'
		ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("store: list accounts: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var (
			a             auth.Account
			role          string
			createdAt     string
			lastLoginAt   sql.NullString
			deactivatedAt sql.NullString
		)
		err := rows.Scan(
			&a.ID, &a.Email, &a.DisplayName, &role, &a.Locale, &a.IsActive, &deactivatedAt,
			&a.TOTPEnabled, &a.AvatarPath, &a.AvatarMime, &createdAt, &lastLoginAt,
		)
		if err != nil {
			return nil, fmt.Errorf("store: list accounts: %w", err)
		}
		a.Kind = "internal"
		a.Role = domain.UserRole(role)
		a.CreatedAt, err = time.Parse(time.RFC3339, createdAt)
		if err != nil {
			return nil, fmt.Errorf("store: list accounts: parse created_at: %w", err)
		}
		if a.LastLoginAt, err = parseNullableTime(lastLoginAt); err != nil {
			return nil, fmt.Errorf("store: list accounts: parse last_login_at: %w", err)
		}
		if a.DeactivatedAt, err = parseNullableTime(deactivatedAt); err != nil {
			return nil, fmt.Errorf("store: list accounts: parse deactivated_at: %w", err)
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list accounts: %w", err)
	}
	return accounts, nil
}

// GetAccount returns the internal account identified by userID, or ErrNotFound. It is ListAccounts'
// single-row counterpart, needed for GET /users/{userId} to return one account and for a PATCH
// handler to answer with the row it just changed, without either scanning the full roster. It stays
// internal-only, the same as ListAccounts: a portal (client) account created by CreatePortalAccount
// has no deactivation or listing path yet (DeactivateAccount's own UPDATE is also kind = 'internal'
// only) -- createUserHandler answers its own POST /users response for a client account without a
// round trip through here, rather than this method growing a capability nothing else in this task
// is ready to support.
func (s *Store) GetAccount(ctx context.Context, userID string) (auth.Account, error) {
	var (
		a             auth.Account
		role          string
		createdAt     string
		lastLoginAt   sql.NullString
		deactivatedAt sql.NullString
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id, email, display_name, role, locale, is_active, deactivated_at, totp_enabled,
		       avatar_path, avatar_mime, created_at, last_login_at
		FROM user_account WHERE id = ? AND kind = 'internal'`, userID,
	).Scan(
		&a.ID, &a.Email, &a.DisplayName, &role, &a.Locale, &a.IsActive, &deactivatedAt,
		&a.TOTPEnabled, &a.AvatarPath, &a.AvatarMime, &createdAt, &lastLoginAt,
	)
	if err != nil {
		return auth.Account{}, fmt.Errorf("store: get account %s: %w", userID, wrapNotFound(err))
	}
	a.Kind = "internal"
	a.Role = domain.UserRole(role)
	a.CreatedAt, err = time.Parse(time.RFC3339, createdAt)
	if err != nil {
		return auth.Account{}, fmt.Errorf("store: get account %s: parse created_at: %w", userID, err)
	}
	if a.LastLoginAt, err = parseNullableTime(lastLoginAt); err != nil {
		return auth.Account{}, fmt.Errorf("store: get account %s: parse last_login_at: %w", userID, err)
	}
	if a.DeactivatedAt, err = parseNullableTime(deactivatedAt); err != nil {
		return auth.Account{}, fmt.Errorf("store: get account %s: parse deactivated_at: %w", userID, err)
	}
	return a, nil
}

// AccountKind reports whether userID names an "internal" or "client" account, or ErrNotFound if no
// account with that id exists at all. resetTOTPHandler (task TOTP-PORTAL-2) needs this: DELETE
// /users/{userId}/totp behaves differently per kind, and neither GetAccount (internal-only) nor
// DowngradePortalSecondFactor (client-only) can tell "wrong kind" apart from "no such account" on
// its own.
func (s *Store) AccountKind(ctx context.Context, userID string) (string, error) {
	var kind string
	err := s.db.QueryRowContext(ctx, `SELECT kind FROM user_account WHERE id = ?`, userID).Scan(&kind)
	if err != nil {
		return "", fmt.Errorf("store: account kind for %s: %w", userID, wrapNotFound(err))
	}
	return kind, nil
}

// SetAccountLocale sets userID's own interface language. Self-service only (the caller is always
// the session's own actor, never a path parameter naming someone else) -- there is no admin route
// that sets another account's locale, the same "an administrator manages accounts, not their
// personal preferences" boundary PATCH /users/{id} already draws by refusing every profile field
// except is_active. locale is not validated against i18n.AvailableLocales here: this package does
// not import internal/i18n (store stays free of presentation concerns), so the caller -- the HTTP
// handler -- validates before ever reaching this method.
func (s *Store) SetAccountLocale(ctx context.Context, userID, locale string) error {
	result, err := s.db.ExecContext(ctx,
		`UPDATE user_account SET locale = ?, updated_at = ? WHERE id = ? AND kind = 'internal'`,
		locale, formatTime(time.Now().UTC()), userID,
	)
	if err != nil {
		return fmt.Errorf("store: set locale of account %s: %w", userID, err)
	}
	if err := requireRowsAffected(result); err != nil {
		return fmt.Errorf("store: set locale of account %s: %w", userID, err)
	}
	return nil
}

// accountAvatarFilePath joins root and the storage path SetAccountAvatar assigns: a bare ULID, no
// extension -- the same "random name, no user-derived component" discipline evidence storage and
// clientLogoFilePath both already follow (docs/security.md section 5 step 7).
func accountAvatarFilePath(root, storagePath string) string {
	return filepath.Join(root, storagePath)
}

// SetAccountAvatar replaces the internal account identified by userID's avatar with ingested's
// bytes -- already run through evidence.Ingest by the caller, so classified by magic bytes,
// dimension checked and reencoded exactly as any other uploaded image would be -- and stores them
// unencrypted under root, the same reasoning SetClientLogo's own doc comment gives for a client
// logo: an avatar is not confidential pentest material, and an internal account has no engagement
// data key to encrypt to in the first place. Any previous avatar file is removed only after the new
// one is safely written and the database row updated, so a failed upload never leaves the account
// without the avatar it had before.
func (s *Store) SetAccountAvatar(ctx context.Context, userID string, ingested *evidence.Result, root string) (auth.Account, error) {
	previous, err := s.GetAccount(ctx, userID)
	if err != nil {
		return auth.Account{}, fmt.Errorf("store: set avatar of account %s: %w", userID, err)
	}

	id := s.ids.NewULID(time.Now().UTC())
	fullPath := accountAvatarFilePath(root, id)
	if err := os.MkdirAll(root, privateDirMode); err != nil {
		return auth.Account{}, fmt.Errorf("store: set avatar of account %s: create avatar directory: %w", userID, err)
	}
	if err := os.WriteFile(fullPath, ingested.Data, privateFileMode); err != nil {
		return auth.Account{}, fmt.Errorf("store: set avatar of account %s: write avatar file: %w", userID, err)
	}

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE user_account SET avatar_path = ?, avatar_mime = ?, updated_at = ? WHERE id = ? AND kind = 'internal'`,
		id, ingested.MIME, now, userID,
	); err != nil {
		_ = os.Remove(fullPath)
		return auth.Account{}, fmt.Errorf("store: set avatar of account %s: %w", userID, err)
	}

	if previous.AvatarPath != nil {
		_ = os.Remove(accountAvatarFilePath(root, *previous.AvatarPath))
	}
	return s.GetAccount(ctx, userID)
}

// DeleteAccountAvatar removes the internal account identified by userID's avatar file and clears
// avatar_path and avatar_mime. It is not an error to call this when the account has no avatar;
// there is simply nothing to do.
func (s *Store) DeleteAccountAvatar(ctx context.Context, userID, root string) (auth.Account, error) {
	a, err := s.GetAccount(ctx, userID)
	if err != nil {
		return auth.Account{}, fmt.Errorf("store: delete avatar of account %s: %w", userID, err)
	}
	if a.AvatarPath == nil {
		return a, nil
	}

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE user_account SET avatar_path = NULL, avatar_mime = NULL, updated_at = ? WHERE id = ? AND kind = 'internal'`,
		now, userID,
	); err != nil {
		return auth.Account{}, fmt.Errorf("store: delete avatar of account %s: %w", userID, err)
	}

	if err := os.Remove(accountAvatarFilePath(root, *a.AvatarPath)); err != nil && !os.IsNotExist(err) {
		return auth.Account{}, fmt.Errorf("store: delete avatar of account %s: remove file: %w", userID, err)
	}
	return s.GetAccount(ctx, userID)
}

// ErrNoAccountAvatar means the internal account identified by userID has no avatar stored:
// AvatarPath is nil.
var ErrNoAccountAvatar = errors.New("store: account has no avatar")

// ReadAccountAvatar returns the raw bytes and detected MIME type of the internal account identified
// by userID's stored avatar, or ErrNotFound if userID does not name an existing internal account,
// or ErrNoAccountAvatar if it does but has none. Reading the file lives here, next to
// SetAccountAvatar and DeleteAccountAvatar, rather than in internal/httpapi, the same "no I/O
// outside this package" split ReadClientLogo already establishes for a client logo.
func (s *Store) ReadAccountAvatar(ctx context.Context, userID, root string) (data []byte, mime string, err error) {
	a, err := s.GetAccount(ctx, userID)
	if err != nil {
		return nil, "", fmt.Errorf("store: read avatar of account %s: %w", userID, err)
	}
	if a.AvatarPath == nil {
		return nil, "", fmt.Errorf("store: read avatar of account %s: %w", userID, ErrNoAccountAvatar)
	}

	data, err = os.ReadFile(accountAvatarFilePath(root, *a.AvatarPath))
	if err != nil {
		return nil, "", fmt.Errorf("store: read avatar of account %s: %w", userID, err)
	}
	return data, *a.AvatarMime, nil
}

// refuseIfLastActiveAdmin returns ErrLastActiveAdmin when userID is both an active administrator
// and the only one, shared by DeactivateAccount and DeleteAccount: either operation would leave
// the installation with no account able to reach an AdminOnly() route, including every invite
// route. Always runs inside the caller's own transaction, not a separate query beforehand: two
// concurrent operations against the last two remaining admins must not both read "there are 2,
// this one is safe" and both succeed -- _txlock=immediate (db.go) is what makes that safe.
func refuseIfLastActiveAdmin(ctx context.Context, tx *sql.Tx, userID string) error {
	var role string
	err := tx.QueryRowContext(ctx,
		`SELECT role FROM user_account WHERE id = ? AND kind = 'internal'`, userID,
	).Scan(&role)
	if err != nil {
		return fmt.Errorf("look up account role: %w", wrapNotFound(err))
	}
	if domain.UserRole(role) != domain.UserRoleAdmin {
		return nil
	}
	var activeAdmins int
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*) FROM user_account
		WHERE kind = 'internal' AND role = 'admin' AND is_active = 1`,
	).Scan(&activeAdmins); err != nil {
		return fmt.Errorf("count active administrators: %w", err)
	}
	if activeAdmins <= 1 {
		return ErrLastActiveAdmin
	}
	return nil
}

// DeactivateAccount implements auth.AccountStore: sets is_active = 0 and deactivated_at, revokes
// every session and invalidates every unredeemed enrollment token, together, then records an audit
// event. Refused with ErrLastActiveAdmin
// (refuseIfLastActiveAdmin) when userID is the installation's only active administrator.
//
// deactivated_at travels in the same statement as is_active and that is the point rather than a
// convenience: is_active = 0 is also where CreateInternalAccount leaves an invited account and
// where ResetSecondFactor leaves a lost device, so this column is the only thing that says an
// administrator withdrew the access. Two writers, or two statements, would let the two disagree,
// and a reader cannot tell a missing timestamp from a never-deactivated account.
func (s *Store) DeactivateAccount(ctx context.Context, actor domain.AuditActor, userID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()

		if err := refuseIfLastActiveAdmin(ctx, tx, userID); err != nil {
			return err
		}

		res, err := tx.ExecContext(ctx, `
			UPDATE user_account SET is_active = 0, deactivated_at = ?, updated_at = ?
			WHERE id = ? AND kind = 'internal'`,
			formatTime(now), formatTime(now), userID,
		)
		if err != nil {
			return fmt.Errorf("deactivate user_account: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE session SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`,
			formatTime(now), userID,
		); err != nil {
			return fmt.Errorf("revoke sessions: %w", err)
		}

		// A pending enrolment token is a credential of the same class as a session, and redeeming
		// one writes is_active = 1 and deactivated_at = NULL: left alive, it hands the holder a way
		// to undo the withdrawal with no administrator involved, erasing the record that it ever
		// happened. used_at IS NULL is part of the contract rather than an optimisation -- a token
		// already redeemed keeps the used_at it has, because that date is when somebody came in and
		// not when the access was taken away. No requireRowsAffected: an account with no pending
		// token is the ordinary case, and zero rows here is success.
		if _, err := tx.ExecContext(ctx, `
			UPDATE account_enrollment_token SET used_at = ? WHERE user_id = ? AND used_at IS NULL`,
			formatTime(now), userID,
		); err != nil {
			return fmt.Errorf("invalidate pending enrollment tokens: %w", err)
		}

		_, err = recordAuditEvent(ctx, tx, s, applyActor(actor, AuditEventInput{
			Action:      "account.deactivated",
			SubjectType: "user_account",
			SubjectID:   userID,
		}))
		return err
	})
	if err != nil {
		return fmt.Errorf("store: deactivate account %s: %w", userID, err)
	}
	return nil
}

// DeleteAccount hard-deletes the internal account identified by userID, task 14.4's own "excluir
// usuário sem histórico". Refused with ErrAccountHasHistory when any RESTRICT foreign key still
// points at it, and with ErrLastActiveAdmin (refuseIfLastActiveAdmin) under the same condition
// DeactivateAccount refuses under -- an admin account can be entirely history-free and still be
// the only one standing.
func (s *Store) DeleteAccount(ctx context.Context, actor domain.AuditActor, userID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := refuseIfLastActiveAdmin(ctx, tx, userID); err != nil {
			return err
		}

		res, err := tx.ExecContext(ctx, `DELETE FROM user_account WHERE id = ? AND kind = 'internal'`, userID)
		if err != nil {
			if isConstraintViolation(err) {
				return ErrAccountHasHistory
			}
			return fmt.Errorf("delete user_account: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		_, err = recordAuditEvent(ctx, tx, s, applyActor(actor, AuditEventInput{
			Action:      "account.deleted",
			SubjectType: "user_account",
			SubjectID:   userID,
		}))
		return err
	})
	if err != nil {
		return fmt.Errorf("store: delete account %s: %w", userID, err)
	}
	return nil
}

// ResetSecondFactor implements auth.AccountStore: deactivates the account, clears its TOTP
// enrolment, revokes every session, retires every enrollment link still redeemable and saves a
// fresh one, together, then records an audit event. docs/adr/0009's lost-device flow. The retiring
// is what makes the new link the only one: see retireUnredeemedEnrollmentTokens.
//
// deactivated_at is deliberately not written here, and that absence is the whole distinction ADR
// 0025 records: nobody withdrew this person's access, they lost a phone and are about to enrol
// again. Writing it would make the roster call them deactivated and the member selector refuse to
// assign them, for an account that is mid-recovery on the ordinary path.
func (s *Store) ResetSecondFactor(
	ctx context.Context, actor domain.AuditActor, userID, newTokenHash string, expiresAt time.Time,
) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()

		res, err := tx.ExecContext(ctx, `
			UPDATE user_account
			SET is_active = 0, totp_enabled = 0, totp_secret_enc = NULL, updated_at = ?
			WHERE id = ? AND kind = 'internal'`,
			formatTime(now), userID,
		)
		if err != nil {
			return fmt.Errorf("reset user_account totp: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE session SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`,
			formatTime(now), userID,
		); err != nil {
			return fmt.Errorf("revoke sessions: %w", err)
		}

		// Before the insert, never after: the replacement link must not be retired by its own
		// issuance. Whoever still holds the link this one replaces loses it, which is the point.
		if err := retireUnredeemedEnrollmentTokens(ctx, tx, userID, now); err != nil {
			return err
		}

		if err := insertEnrollmentToken(ctx, tx, s, userID, newTokenHash, expiresAt, now); err != nil {
			return err
		}

		_, err = recordAuditEvent(ctx, tx, s, applyActor(actor, AuditEventInput{
			Action:      "account.second_factor_reset",
			SubjectType: "user_account",
			SubjectID:   userID,
		}))
		return err
	})
	if err != nil {
		return fmt.Errorf("store: reset second factor for account %s: %w", userID, err)
	}
	return nil
}

// DowngradePortalSecondFactor is task TOTP-PORTAL-2's own administrator-driven lockout recovery for
// a client account whose TOTP is opt-in (ADR 0009), not ResetSecondFactor's own internal-only
// force-reenrollment: TOTP is optional for a client, so losing the device does not need a recovery
// code -- rebasing to password-only, the account's own state before it was ever activated, is
// enough. Clears the secret and the flag, revokes every session (the same reason ResetSecondFactor
// does: whoever still holds the old device must not keep a live session either), and, unlike
// ResetSecondFactor, leaves is_active and account_enrollment_token alone entirely -- the account
// keeps working immediately with its own existing password, no new enrolment link for the client to
// redeem. Then records an audit event.
func (s *Store) DowngradePortalSecondFactor(ctx context.Context, actor domain.AuditActor, userID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()

		res, err := tx.ExecContext(ctx, `
			UPDATE user_account
			SET totp_enabled = 0, totp_secret_enc = NULL, updated_at = ?
			WHERE id = ? AND kind = 'client'`,
			formatTime(now), userID,
		)
		if err != nil {
			return fmt.Errorf("downgrade user_account totp: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE session SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`,
			formatTime(now), userID,
		); err != nil {
			return fmt.Errorf("revoke sessions: %w", err)
		}

		_, err = recordAuditEvent(ctx, tx, s, applyActor(actor, AuditEventInput{
			Action:      "account.second_factor_downgraded",
			SubjectType: "user_account",
			SubjectID:   userID,
		}))
		return err
	})
	if err != nil {
		return fmt.Errorf("store: downgrade portal second factor for account %s: %w", userID, err)
	}
	return nil
}

// SetPassword implements auth.AccountStore: overwrites userID's password_hash with passwordHash,
// already computed by the caller (auth.HashPassword under whatever PasswordParams is current --
// this method never chooses or knows about them, the same division CompleteEnrollment already
// uses), and revokes every existing session of the account, together. docs/security.md section
// 3.3: "toda sessão do usuário é invalidada em troca de senha" -- unconditional, so this method
// takes no option to skip it. actorUserID is recorded on the audit event: for a self-service
// change it is userID itself; a future administrator-driven reset would name the admin instead,
// which is why this parameter exists separately from userID rather than being inferred from it.
func (s *Store) SetPassword(ctx context.Context, userID, passwordHash, actorUserID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()

		res, err := tx.ExecContext(ctx, `
			UPDATE user_account SET password_hash = ?, updated_at = ? WHERE id = ? AND kind = 'internal'`,
			passwordHash, formatTime(now), userID,
		)
		if err != nil {
			return fmt.Errorf("update password_hash: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE session SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`,
			formatTime(now), userID,
		); err != nil {
			return fmt.Errorf("revoke sessions: %w", err)
		}

		_, err = recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface: AuditSurfaceInternal, ActorUserID: &actorUserID, ActorKind: AuditActorInternal,
			Action: "account.password_changed", SubjectType: "user_account", SubjectID: userID,
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("store: set password for account %s: %w", userID, err)
	}
	return nil
}

// ResetPassword implements auth.AccountStore: revokes every existing session of userID, retires
// every enrollment link of the account still redeemable and saves newTokenHash as a fresh,
// single-use password reset token, together, then records an audit event -- the same "revoke,
// retire, then issue" shape ResetSecondFactor already uses for a lost TOTP device, but without
// deactivating the account or touching its TOTP enrolment: a forgotten password does not by itself
// make an otherwise-active account unable to authenticate once a new one is set, unlike a lost
// second factor.
func (s *Store) ResetPassword(
	ctx context.Context, userID, actorUserID, newTokenHash string, expiresAt time.Time,
) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()

		if _, err := tx.ExecContext(ctx, `
			UPDATE session SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`,
			formatTime(now), userID,
		); err != nil {
			return fmt.Errorf("revoke sessions: %w", err)
		}

		// Before the insert, never after: the replacement link must not be retired by its own
		// issuance. Whoever still holds the link this one replaces loses it, which is the point.
		if err := retireUnredeemedEnrollmentTokens(ctx, tx, userID, now); err != nil {
			return err
		}

		if err := insertEnrollmentToken(ctx, tx, s, userID, newTokenHash, expiresAt, now); err != nil {
			return err
		}

		_, err := recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface: AuditSurfaceInternal, ActorUserID: &actorUserID, ActorKind: AuditActorInternal,
			Action: "account.password_reset_issued", SubjectType: "user_account", SubjectID: userID,
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("store: reset password for account %s: %w", userID, err)
	}
	return nil
}

var _ auth.AccountStore = (*Store)(nil)

// HasAdminAccount implements auth.AdminAccountStore: reports whether any internal account already
// exists, active or not -- including an inactive, half-enrolled one left behind by an interrupted
// bootstrap attempt, per that interface's own doc comment.
func (s *Store) HasAdminAccount(ctx context.Context) (bool, error) {
	var exists int
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM user_account WHERE kind = 'internal')`,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("store: has admin account: %w", err)
	}
	return exists == 1, nil
}

// CreateInactiveAdmin implements auth.AdminAccountStore: inserts the very first administrator,
// inactive and without TOTP enabled yet. user_account's own CHECK accepts this shape specifically
// -- an internal account only has to have TOTP enabled while it is active -- the same reasoning
// AdminAccountStore's own doc comment already gives.
func (s *Store) CreateInactiveAdmin(
	ctx context.Context, email, displayName, passwordHash string,
) (id string, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()
		id = s.ids.NewULID(now)

		_, err := tx.ExecContext(ctx, `
			INSERT INTO user_account (
				id, kind, role, email, display_name, password_hash,
				totp_enabled, is_active, failed_attempts, created_at, updated_at
			) VALUES (?, 'internal', 'admin', ?, ?, ?, 0, 0, 0, ?, ?)`,
			id, email, displayName, passwordHash, formatTime(now), formatTime(now),
		)
		if err != nil {
			if isConstraintViolation(err) {
				return ErrEmailAlreadyExists
			}
			return fmt.Errorf("insert user_account: %w", err)
		}

		_, err = recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface: AuditSurfaceInternal, ActorKind: AuditActorSystem, ActorLabel: "bootstrap",
			Action: "account.bootstrap_started", SubjectType: "user_account", SubjectID: id,
		})
		return err
	})
	if err != nil {
		return "", fmt.Errorf("store: create inactive admin: %w", err)
	}
	return id, nil
}

// ActivateAdminWithTOTP implements auth.AdminAccountStore: the single write that finishes
// bootstrap enrollment, mirroring CompleteEnrollment's own "activation is the last, single write"
// shape. secret arrives already encrypted against the installation master identity
// (auth.ConfirmAdminEnrollment, task C-02) and is stored exactly as given -- the same agnostic
// boundary CompleteEnrollment's own doc comment describes.
func (s *Store) ActivateAdminWithTOTP(
	ctx context.Context, id string, secret []byte, recoveryCodeHashes []string,
) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()

		// Clearing deactivated_at here is what makes reactivation exist: there is no separate
		// reactivate verb, and enrolling again is the only way back in, so the column that says an
		// administrator withdrew access has to stop saying it at exactly this write.
		res, err := tx.ExecContext(ctx, `
			UPDATE user_account
			SET totp_secret_enc = ?, totp_enabled = 1, is_active = 1, deactivated_at = NULL, updated_at = ?
			WHERE id = ? AND kind = 'internal'`,
			secret, formatTime(now), id,
		)
		if err != nil {
			return fmt.Errorf("activate admin: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		for _, hash := range recoveryCodeHashes {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO recovery_code (id, user_id, code_hash, created_at) VALUES (?, ?, ?, ?)`,
				s.ids.NewULID(now), id, hash, formatTime(now),
			); err != nil {
				return fmt.Errorf("insert recovery_code: %w", err)
			}
		}

		_, err = recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface: AuditSurfaceInternal, ActorUserID: &id, ActorKind: AuditActorInternal,
			Action: "account.bootstrap_completed", SubjectType: "user_account", SubjectID: id,
			Detail: map[string]any{"recovery_code_count": len(recoveryCodeHashes)},
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("store: activate admin %s: %w", id, err)
	}
	return nil
}

var _ auth.AdminAccountStore = (*Store)(nil)

// InternalCredential is the subset of an internal-kind user_account row login needs: enough to
// verify a password and a TOTP code, and nothing display-oriented beyond what GET /auth/session
// (api/openapi.yaml's Session schema) itself answers with. Mirrors PortalCredential exactly, one
// scan below, for the same reason that one is not merged with GetAccount: login needs a password
// hash and a TOTP secret GetAccount must never expose to a caller listing or displaying accounts.
//
// TOTPEnabled is true for every active internal account without exception --
// migrations/0001_init.sql's own CHECK enforces it (`kind = 'client' OR totp_enabled = 1 OR
// is_active = 0`) -- but AuthService.Login still branches on it explicitly rather than assuming the
// invariant, the same way every other caller in this codebase checks a fact instead of trusting a
// constraint it did not just read.
type InternalCredential struct {
	UserID        string
	Role          domain.UserRole
	PasswordHash  string
	TOTPEnabled   bool
	TOTPSecretEnc []byte
	IsActive      bool
	DisplayName   string
	Locale        string
}

func scanInternalCredential(row *sql.Row) (InternalCredential, error) {
	var c InternalCredential
	var role string
	err := row.Scan(
		&c.UserID, &role, &c.PasswordHash, &c.TOTPEnabled, &c.TOTPSecretEnc, &c.IsActive,
		&c.DisplayName, &c.Locale,
	)
	if err != nil {
		return InternalCredential{}, wrapNotFound(err)
	}
	c.Role = domain.UserRole(role)
	return c, nil
}

// GetInternalCredential returns the credential of the internal-kind account identified by email, or
// ErrNotFound if none exists.
func (s *Store) GetInternalCredential(ctx context.Context, email string) (InternalCredential, error) {
	c, err := scanInternalCredential(s.db.QueryRowContext(ctx, `
		SELECT id, role, password_hash, totp_enabled, totp_secret_enc, is_active, display_name, locale
		FROM user_account WHERE email = ? AND kind = 'internal'`, email))
	if err != nil {
		return InternalCredential{}, fmt.Errorf("store: get internal credential: %w", err)
	}
	return c, nil
}

// GetInternalCredentialByID is GetInternalCredential's counterpart keyed by id: what
// internal/httpapi.AuthService.Authenticate needs to resolve a session's user_id back to a role and
// display name, since a session row itself carries only user_id.
func (s *Store) GetInternalCredentialByID(ctx context.Context, userID string) (InternalCredential, error) {
	c, err := scanInternalCredential(s.db.QueryRowContext(ctx, `
		SELECT id, role, password_hash, totp_enabled, totp_secret_enc, is_active, display_name, locale
		FROM user_account WHERE id = ? AND kind = 'internal'`, userID))
	if err != nil {
		return InternalCredential{}, fmt.Errorf("store: get internal credential %s: %w", userID, err)
	}
	return c, nil
}

// PortalCredential is the subset of a client-kind user_account row task 6.2's login needs: enough
// to verify a password and, if enabled, a TOTP code, and nothing display-oriented -- no locale, no
// last_login_at. ClientID is what every subsequent portal query scopes by, per docs/security.md
// section 3.4's "escopo vem da sessão."
//
// TOTPSecretEnc carries the raw bytes of totp_secret_enc as stored, unencrypted for a portal
// account by design (docs/adr/0009, task C-02): the portal never holds the installation master
// identity (ADR 0007), so it could never decrypt anything encrypted against it, unlike an internal
// account's own secret. internal/portal's login reads this column back exactly as written. See
// TestGetPortalCredentialReturnsSecretAsStored.
//
// DisplayName and Locale were left out of task 6.2's original scope ("nothing display-oriented")
// because login and Authenticate never needed them; task 8.12 added them once GET /auth/session
// needed to answer with more than an account identifier, and both columns already existed on
// user_account for every account kind, so this is an additive read, not a new column.
type PortalCredential struct {
	UserID        string
	ClientID      string
	PasswordHash  string
	TOTPEnabled   bool
	TOTPSecretEnc []byte
	IsActive      bool
	DisplayName   string
	Locale        string
}

func scanPortalCredential(row *sql.Row) (PortalCredential, error) {
	var c PortalCredential
	err := row.Scan(
		&c.UserID, &c.ClientID, &c.PasswordHash, &c.TOTPEnabled, &c.TOTPSecretEnc, &c.IsActive,
		&c.DisplayName, &c.Locale,
	)
	if err != nil {
		return PortalCredential{}, wrapNotFound(err)
	}
	return c, nil
}

// GetPortalCredential returns the credential of the client-kind account identified by email, or
// ErrNotFound if none exists. It is deliberately not merged with GetAccount: that method's own
// comment already excludes portal accounts, and login needs a password hash and a TOTP secret
// GetAccount must never expose to a caller listing or displaying accounts.
func (s *Store) GetPortalCredential(ctx context.Context, email string) (PortalCredential, error) {
	c, err := scanPortalCredential(s.db.QueryRowContext(ctx, `
		SELECT id, client_id, password_hash, totp_enabled, totp_secret_enc, is_active, display_name, locale
		FROM user_account WHERE email = ? AND kind = 'client'`, email))
	if err != nil {
		return PortalCredential{}, fmt.Errorf("store: get portal credential: %w", err)
	}
	return c, nil
}

// GetPortalCredentialByID is GetPortalCredential's counterpart keyed by id: what
// internal/portal.AuthService.Authenticate needs to resolve a session's user_id back to the
// client_id every scoped query after it requires, since a session row itself carries only user_id.
func (s *Store) GetPortalCredentialByID(ctx context.Context, userID string) (PortalCredential, error) {
	c, err := scanPortalCredential(s.db.QueryRowContext(ctx, `
		SELECT id, client_id, password_hash, totp_enabled, totp_secret_enc, is_active, display_name, locale
		FROM user_account WHERE id = ? AND kind = 'client'`, userID))
	if err != nil {
		return PortalCredential{}, fmt.Errorf("store: get portal credential %s: %w", userID, err)
	}
	return c, nil
}

// SetPortalTOTP implements internal/portal.PortalSessionStore: activates a client account's own
// self-service TOTP (ADR 0009's "para contas de portal o segundo fator é opcional e habilitável
// pelo próprio usuário"), writing secret and totp_enabled = 1 together. secret is stored exactly as
// given, in claro -- the same documented asymmetry GetPortalCredential's own doc comment and ADR
// 0009 describe for an internal account's totp_secret_enc, which is always ciphertext. This method
// never verifies a code itself; internal/portal.AuthService.ConfirmTOTPActivation already did,
// against this same secret, before ever calling this.
func (s *Store) SetPortalTOTP(ctx context.Context, userID string, secret []byte) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE user_account SET totp_secret_enc = ?, totp_enabled = 1, updated_at = ?
		WHERE id = ? AND kind = 'client'`,
		secret, formatTime(time.Now().UTC()), userID,
	)
	if err != nil {
		return fmt.Errorf("store: set portal totp for account %s: %w", userID, err)
	}
	return requireRowsAffected(res)
}

// ClearPortalTOTP implements internal/portal.PortalSessionStore: the client's own self-service
// "desativar", while already authenticated -- totp_secret_enc and totp_enabled cleared together,
// is_active left untouched. This is deliberately not DowngradePortalSecondFactor: that one is the
// administrator's own lockout recovery for a client who lost their device (task TOTP-PORTAL-2), and
// additionally revokes every session -- an unreachable client cannot be the one asking to have their
// own current session preserved. A client turning TOTP off for themselves, from a session already
// valid, has revoked nothing to force: no other credential changed, so nothing elsewhere needs to
// re-authenticate because of this.
func (s *Store) ClearPortalTOTP(ctx context.Context, userID string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE user_account SET totp_secret_enc = NULL, totp_enabled = 0, updated_at = ?
		WHERE id = ? AND kind = 'client'`,
		formatTime(time.Now().UTC()), userID,
	)
	if err != nil {
		return fmt.Errorf("store: clear portal totp for account %s: %w", userID, err)
	}
	return requireRowsAffected(res)
}
