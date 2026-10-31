// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/domain"
)

func insertRawSession(t *testing.T, s *Store, id, userID string) {
	t.Helper()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO session (id, user_id, surface, token_hash, created_at, last_seen_at, expires_at)
		VALUES (?, ?, 'internal', ?, ?, ?, ?)`,
		id, userID, id, now, now, now,
	)
	if err != nil {
		t.Fatalf("insert raw session %s: %v", id, err)
	}
}

func sessionRevokedAt(t *testing.T, s *Store, id string) bool {
	t.Helper()
	var revoked bool
	err := s.db.QueryRowContext(context.Background(), `SELECT revoked_at IS NOT NULL FROM session WHERE id = ?`, id).Scan(&revoked)
	if err != nil {
		t.Fatalf("query session %s: %v", id, err)
	}
	return revoked
}

func TestCreateInternalAccountInsertsInactiveAccountAndToken(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(72 * time.Hour)

	id, err := s.CreateInternalAccount(
		ctx, CLIActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, "placeholder-hash", "token-hash-1", expiresAt)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	if id == "" {
		t.Fatal("CreateInternalAccount returned an empty id")
	}

	var kind, role, email, passwordHash string
	var isActive, totpEnabled bool
	err = s.db.QueryRowContext(ctx, `SELECT kind, role, email, password_hash, is_active, totp_enabled FROM user_account WHERE id = ?`, id).
		Scan(&kind, &role, &email, &passwordHash, &isActive, &totpEnabled)
	if err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if kind != "internal" || role != "pentester" || email != "alice@example.com" || passwordHash != "placeholder-hash" {
		t.Errorf("unexpected row: kind=%s role=%s email=%s passwordHash=%s", kind, role, email, passwordHash)
	}
	if isActive {
		t.Error("account is active immediately after CreateInternalAccount")
	}
	if totpEnabled {
		t.Error("totp_enabled is set immediately after CreateInternalAccount")
	}

	userID, gotEmail, gotExpiresAt, used, _, _, err := s.LookupEnrollmentToken(ctx, "token-hash-1")
	if err != nil {
		t.Fatalf("LookupEnrollmentToken: %v", err)
	}
	if userID != id || gotEmail != "alice@example.com" || used {
		t.Errorf("LookupEnrollmentToken = (%q, %q, used=%v), want (%q, alice@example.com, false)", userID, gotEmail, used, id)
	}
	if gotExpiresAt.Unix() != expiresAt.Unix() {
		t.Errorf("expiresAt = %v, want %v", gotExpiresAt, expiresAt)
	}
}

func TestCreateInternalAccountRefusesDuplicateEmail(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)

	if _, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester, "hash1", "token1", expiresAt); err != nil {
		t.Fatalf("first CreateInternalAccount: %v", err)
	}
	_, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice Again", domain.UserRolePentester, "hash2", "token2", expiresAt)
	if !errors.Is(err, ErrEmailAlreadyExists) {
		t.Fatalf("second CreateInternalAccount: err = %v, want ErrEmailAlreadyExists", err)
	}
}

func TestLookupEnrollmentTokenReturnsNotFoundForUnknownHash(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	_, _, _, _, _, _, err := s.LookupEnrollmentToken(ctx, "does-not-exist")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestCompleteEnrollmentActivatesAccountAndInsertsRecoveryCodes(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, "placeholder-hash", "token-hash-1", expiresAt)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}

	secret := []byte("a totp secret")
	hashes := []string{"rc-hash-1", "rc-hash-2", "rc-hash-3"}
	if err := s.CompleteEnrollment(ctx, id, "token-hash-1", "real-password-hash", secret, hashes); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}

	var isActive, totpEnabled bool
	var passwordHash string
	err = s.db.QueryRowContext(ctx, `SELECT is_active, totp_enabled, password_hash FROM user_account WHERE id = ?`, id).
		Scan(&isActive, &totpEnabled, &passwordHash)
	if err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if !isActive || !totpEnabled || passwordHash != "real-password-hash" {
		t.Errorf("isActive=%v totpEnabled=%v passwordHash=%q, want true true real-password-hash", isActive, totpEnabled, passwordHash)
	}

	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM recovery_code WHERE user_id = ?`, id).Scan(&count); err != nil {
		t.Fatalf("count recovery_code: %v", err)
	}
	if count != len(hashes) {
		t.Errorf("recovery_code count = %d, want %d", count, len(hashes))
	}

	// The token cannot be redeemed a second time.
	_, _, _, used, _, _, err := s.LookupEnrollmentToken(ctx, "token-hash-1")
	if err != nil {
		t.Fatalf("LookupEnrollmentToken after completion: %v", err)
	}
	if !used {
		t.Error("token is not marked used after CompleteEnrollment")
	}
}

func TestCompleteEnrollmentRejectsAlreadyUsedToken(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, "placeholder-hash", "token-hash-1", expiresAt)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	if err := s.CompleteEnrollment(ctx, id, "token-hash-1", "hash-a", []byte("secret"), []string{"rc1"}); err != nil {
		t.Fatalf("first CompleteEnrollment: %v", err)
	}

	err = s.CompleteEnrollment(ctx, id, "token-hash-1", "hash-b", []byte("secret2"), []string{"rc2"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("second CompleteEnrollment: err = %v, want ErrNotFound (already used)", err)
	}

	// The account's password from the first, successful completion is untouched.
	var passwordHash string
	if err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM user_account WHERE id = ?`, id).Scan(&passwordHash); err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if passwordHash != "hash-a" {
		t.Errorf("password_hash = %q, want unchanged %q", passwordHash, "hash-a")
	}
}

func TestListAccountsReturnsOnlyInternalAccountsMostRecentFirst(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)

	if _, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRoleAdmin, "h1", "t1", expiresAt); err != nil {
		t.Fatalf("create alice: %v", err)
	}
	if _, err := s.CreateInternalAccount(
		ctx, CLIActor(), "bob@example.com", "Bob", domain.UserRolePentester, "h2", "t2", expiresAt); err != nil {
		t.Fatalf("create bob: %v", err)
	}

	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	if len(accounts) != 2 {
		t.Fatalf("len(accounts) = %d, want 2", len(accounts))
	}
	if accounts[0].Email != "bob@example.com" || accounts[1].Email != "alice@example.com" {
		t.Errorf("order = [%s, %s], want [bob, alice] (most recent first)", accounts[0].Email, accounts[1].Email)
	}
}

func TestDeactivateAccountRevokesSessionsAndPreservesRow(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester, "h1", "t1", expiresAt)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	if err := s.CompleteEnrollment(ctx, id, "t1", "real-hash", []byte("secret"), []string{"rc1"}); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}
	insertRawSession(t, s, "sess1", id)

	if err := s.DeactivateAccount(ctx, CLIActor(), id); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}

	var isActive bool
	if err := s.db.QueryRowContext(ctx, `SELECT is_active FROM user_account WHERE id = ?`, id).Scan(&isActive); err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if isActive {
		t.Error("account is still active after DeactivateAccount")
	}
	if !sessionRevokedAt(t, s, "sess1") {
		t.Error("session was not revoked by DeactivateAccount")
	}

	// The row itself survives: no delete.
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_account WHERE id = ?`, id).Scan(&count); err != nil {
		t.Fatalf("count user_account: %v", err)
	}
	if count != 1 {
		t.Fatalf("user_account row count = %d, want 1: deactivation must not delete the row", count)
	}
}

// deactivatedAtOf reads the column straight out of the row, not through GetAccount: the three
// assertions below are about what each write leaves in the database, and reading them back through
// a mapper that could itself be wrong would make a defect in the mapper look like agreement.
func deactivatedAtOf(t *testing.T, s *Store, userID string) sql.NullString {
	t.Helper()
	var got sql.NullString
	err := s.db.QueryRowContext(context.Background(),
		`SELECT deactivated_at FROM user_account WHERE id = ?`, userID).Scan(&got)
	if err != nil {
		t.Fatalf("read deactivated_at of %s: %v", userID, err)
	}
	return got
}

// TestDeactivatedAtSeparatesWithdrawnAccessFromTheOtherTwoWaysIn is criterion 1 of task
// THE-ROSTER-SAYS-WHO-CANNOT-WORK-ANY-MORE (adendo), and the reason the column exists at all.
//
// is_active = 0 has three producers -- CreateInternalAccount for an invited account,
// ResetSecondFactor for a lost device, DeactivateAccount for withdrawn access -- so reading
// is_active cannot tell a new hire from somebody who was shown the door. The three assertions here
// are the three transitions that column has to get right, and each one has its own: the
// deactivation writes it, the second-factor reset does not, and finishing enrolment clears it.
//
// Not a table test: the three are different verbs with different setups, and forcing them into one
// row shape would make each case carry the other two's fields unused.
func TestDeactivatedAtSeparatesWithdrawnAccessFromTheOtherTwoWaysIn(t *testing.T) {
	ctx := context.Background()
	expiresAt := time.Now().UTC().Add(time.Hour)

	enrolled := func(t *testing.T) (*Store, string) {
		t.Helper()
		s := newTestStoreWithSchema(t)
		id, err := s.CreateInternalAccount(
			ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester, "h1", "t1", expiresAt)
		if err != nil {
			t.Fatalf("CreateInternalAccount: %v", err)
		}
		// An invited account carries no deactivated_at, which is the whole point: it is inactive
		// and nobody withdrew anything. Asserted here so the three cases below start from a state
		// this test has checked rather than assumed.
		if got := deactivatedAtOf(t, s, id); got.Valid {
			t.Fatalf("an invited account has deactivated_at = %q, want NULL: nobody withdrew its"+
				" access, it has not enrolled yet", got.String)
		}
		if err := s.CompleteEnrollment(ctx, id, "t1", "real-hash", []byte("secret"), []string{"rc1"}); err != nil {
			t.Fatalf("CompleteEnrollment: %v", err)
		}
		return s, id
	}

	t.Run("deactivating writes it", func(t *testing.T) {
		s, id := enrolled(t)
		if err := s.DeactivateAccount(ctx, CLIActor(), id); err != nil {
			t.Fatalf("DeactivateAccount: %v", err)
		}
		got := deactivatedAtOf(t, s, id)
		if !got.Valid {
			t.Fatal("deactivated_at is NULL after DeactivateAccount: nothing records that an" +
				" administrator withdrew the access, which is the fact is_active cannot carry")
		}
		if _, err := time.Parse(time.RFC3339, got.String); err != nil {
			t.Errorf("deactivated_at = %q, which does not parse as RFC3339: %v", got.String, err)
		}
	})

	t.Run("resetting the second factor does not write it", func(t *testing.T) {
		s, id := enrolled(t)
		if err := s.ResetSecondFactor(ctx, CLIActor(), id, "t2", expiresAt); err != nil {
			t.Fatalf("ResetSecondFactor: %v", err)
		}
		// The account is inactive now, and that is correct: it cannot sign in until it enrols
		// again. What it must not be is deactivated, because nobody took anything away.
		var isActive bool
		if err := s.db.QueryRowContext(ctx,
			`SELECT is_active FROM user_account WHERE id = ?`, id).Scan(&isActive); err != nil {
			t.Fatalf("query is_active: %v", err)
		}
		if isActive {
			t.Fatal("ResetSecondFactor left the account active: the premise of this case is gone," +
				" and the assertion below would pass for the wrong reason")
		}
		if got := deactivatedAtOf(t, s, id); got.Valid {
			t.Errorf("deactivated_at = %q after ResetSecondFactor, want NULL: losing a device is"+
				" not being deactivated, and a roster that confuses the two labels somebody who is"+
				" mid-recovery as gone", got.String)
		}
	})

	t.Run("finishing enrolment clears it", func(t *testing.T) {
		s, id := enrolled(t)
		if err := s.DeactivateAccount(ctx, CLIActor(), id); err != nil {
			t.Fatalf("DeactivateAccount: %v", err)
		}
		if !deactivatedAtOf(t, s, id).Valid {
			t.Fatal("deactivated_at is NULL before the re-enrolment: there is nothing left to" +
				" clear, so this case would pass against an UPDATE that clears nothing")
		}
		// Reactivation is enrolment: there is no reactivate verb, so the administrator issues a
		// fresh token and the person enrols again. That write is the one that has to clear it.
		if err := s.ResetSecondFactor(ctx, CLIActor(), id, "t3", expiresAt); err != nil {
			t.Fatalf("ResetSecondFactor: %v", err)
		}
		if err := s.CompleteEnrollment(ctx, id, "t3", "new-hash", []byte("secret2"), []string{"rc2"}); err != nil {
			t.Fatalf("CompleteEnrollment: %v", err)
		}
		if got := deactivatedAtOf(t, s, id); got.Valid {
			t.Errorf("deactivated_at = %q after re-enrolment, want NULL: the account is back in,"+
				" and a stale timestamp would keep the roster calling it deactivated forever",
				got.String)
		}
	})
}

// TestDeactivateAccountDoesNotRevokeAnotherAccountsSessions guards the precision of the session
// revocation UPDATE: it must be scoped to the one account being deactivated, never every session in
// the table.
func TestDeactivateAccountDoesNotRevokeAnotherAccountsSessions(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)

	idA, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester, "h1", "t1", expiresAt)
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	idB, err := s.CreateInternalAccount(
		ctx, CLIActor(), "bob@example.com", "Bob", domain.UserRolePentester, "h2", "t2", expiresAt)
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	insertRawSession(t, s, "sess-a", idA)
	insertRawSession(t, s, "sess-b", idB)

	if err := s.DeactivateAccount(ctx, CLIActor(), idA); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}

	if !sessionRevokedAt(t, s, "sess-a") {
		t.Error("alice's session was not revoked")
	}
	if sessionRevokedAt(t, s, "sess-b") {
		t.Error("bob's session was revoked by deactivating alice's account, want it untouched")
	}
}

// mustCreateActiveAccount creates and fully enrolls an internal account, the only path that ever
// sets is_active = 1 -- CreateInternalAccount's own row starts inactive by design (ADR 0009's
// enrolment gate) -- so tests of DeactivateAccount's own last-admin guard, which only counts
// is_active = 1 rows, have a real active account to work with.
func mustCreateActiveAccount(t *testing.T, s *Store, email string, role domain.UserRole) string {
	t.Helper()
	ctx := context.Background()
	token := email + "-token"
	id, err := s.CreateInternalAccount(ctx, CLIActor(), email, email, role, "hash", token, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateInternalAccount(%s): %v", email, err)
	}
	if err := s.CompleteEnrollment(ctx, id, token, "real-hash", []byte("secret"), []string{"rc-" + email}); err != nil {
		t.Fatalf("CompleteEnrollment(%s): %v", email, err)
	}
	return id
}

// TestDeactivateAccountRefusesLastActiveAdmin is task 14.3's own required proof: deactivating the
// installation's only remaining active administrator must be refused, not silently locking the
// installation out of every AdminOnly() route with no way back in. Table test covering both the
// refused case and the two shapes of "safe to deactivate": a pentester (the guard never applies to
// one), and an admin with another active admin still standing.
func TestDeactivateAccountRefusesLastActiveAdmin(t *testing.T) {
	tests := []struct {
		name        string
		setup       func(t *testing.T, s *Store) (targetID string)
		wantErr     error
		wantRefused bool
	}{
		{
			name: "the only active pentester is never blocked",
			setup: func(t *testing.T, s *Store) string {
				return mustCreateActiveAccount(t, s, "solo-pentester@example.com", domain.UserRolePentester)
			},
		},
		{
			name: "an admin with another active admin standing",
			setup: func(t *testing.T, s *Store) string {
				mustCreateActiveAccount(t, s, "admin-a@example.com", domain.UserRoleAdmin)
				return mustCreateActiveAccount(t, s, "admin-b@example.com", domain.UserRoleAdmin)
			},
		},
		{
			name: "the only active admin is refused",
			setup: func(t *testing.T, s *Store) string {
				return mustCreateActiveAccount(t, s, "lone-admin@example.com", domain.UserRoleAdmin)
			},
			wantErr:     ErrLastActiveAdmin,
			wantRefused: true,
		},
		{
			name: "an admin row that was never enrolled does not count as active",
			setup: func(t *testing.T, s *Store) string {
				active := mustCreateActiveAccount(t, s, "active-admin@example.com", domain.UserRoleAdmin)
				// Never enrolled: is_active stays 0, so it must not count toward "another admin is
				// standing" -- the target below is still, in effect, the only active admin.
				if _, err := s.CreateInternalAccount(
					context.Background(), CLIActor(), "pending-admin@example.com", "Pending Admin", domain.UserRoleAdmin,
					"hash", "unused-token", time.Now().UTC().Add(time.Hour),
				); err != nil {
					t.Fatalf("CreateInternalAccount(pending-admin): %v", err)
				}
				return active
			},
			wantErr:     ErrLastActiveAdmin,
			wantRefused: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s := newTestStoreWithSchema(t)
			targetID := tt.setup(t, s)

			err := s.DeactivateAccount(ctx, CLIActor(), targetID)
			if tt.wantRefused {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("DeactivateAccount error = %v, want %v", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("DeactivateAccount: %v", err)
			}

			var isActive bool
			if err := s.db.QueryRowContext(ctx, `SELECT is_active FROM user_account WHERE id = ?`, targetID).Scan(&isActive); err != nil {
				t.Fatalf("query user_account: %v", err)
			}
			if tt.wantRefused && !isActive {
				t.Error("account was deactivated despite DeactivateAccount refusing: the transaction did not roll back")
			}
			if !tt.wantRefused && isActive {
				t.Error("account is still active after a DeactivateAccount call that reported success")
			}
		})
	}
}

// TestDeactivateAccountRevokesSessionsOnlyWhenItSucceeds is the proof behind
// docs/security-verification.md's "Sessão invalidada em desativação de conta", for the half the
// word "transaction" exists to exclude: the revocation lives inside DeactivateAccount's own
// WithTx, so a call that refuses leaves every session exactly as it found it.
//
// The refused case uses the last-active-admin guard as its rollback trigger, the only refusal path
// DeactivateAccount has. If that business rule ever changes, this test reports a failure about
// session revocation for a reason that lives in refuseIfLastActiveAdmin, so read the guard before
// reading the UPDATE.
//
// The successful case is here as the control the refused one needs, not to re-prove revocation:
// TestDeactivateAccountRevokesSessionsAndPreservesRow already proves that half on its own, and a
// test asserting only "still unrevoked after a refusal" would stay green if the revocation were
// deleted outright.
func TestDeactivateAccountRevokesSessionsOnlyWhenItSucceeds(t *testing.T) {
	tests := []struct {
		name        string
		setup       func(t *testing.T, s *Store) (targetID string)
		wantErr     error
		wantRevoked bool
	}{
		{
			name: "a successful deactivation revokes the session",
			setup: func(t *testing.T, s *Store) string {
				return mustCreateActiveAccount(t, s, "pentester@example.com", domain.UserRolePentester)
			},
			wantRevoked: true,
		},
		{
			name: "a refused deactivation leaves the session alone",
			setup: func(t *testing.T, s *Store) string {
				return mustCreateActiveAccount(t, s, "lone-admin@example.com", domain.UserRoleAdmin)
			},
			wantErr: ErrLastActiveAdmin,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s := newTestStoreWithSchema(t)
			targetID := tt.setup(t, s)
			insertRawSession(t, s, "sess-target", targetID)

			err := s.DeactivateAccount(ctx, CLIActor(), targetID)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("DeactivateAccount error = %v, want %v", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("DeactivateAccount: %v", err)
			}

			switch revoked := sessionRevokedAt(t, s, "sess-target"); {
			case tt.wantRevoked && !revoked:
				t.Error("session sess-target survived unrevoked a DeactivateAccount that reported success")
			case !tt.wantRevoked && revoked:
				t.Error("session sess-target was revoked by a DeactivateAccount that refused: the revocation" +
					" escaped the transaction the refusal rolls back")
			}
		})
	}
}

// TestDeleteAccountRemovesAnAccountWithNoHistory is task 14.4's own happy path: an account never
// referenced by anything real is deleted for good, not merely deactivated.
func TestDeleteAccountRemovesAnAccountWithNoHistory(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	id := mustCreateActiveAccount(t, s, "unused@example.com", domain.UserRolePentester)

	if err := s.DeleteAccount(ctx, CLIActor(), id); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}

	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_account WHERE id = ?`, id).Scan(&count); err != nil {
		t.Fatalf("count user_account: %v", err)
	}
	if count != 0 {
		t.Errorf("user_account row count = %d, want 0: the row must actually be gone", count)
	}
}

// TestDeleteAccountRefusesAnAccountWithHistory is the refusal task 14.4 exists for: an account
// still referenced by a RESTRICT foreign key elsewhere in the schema (here, engagement.lead_user_id)
// must be refused with ErrAccountHasHistory, and the row must survive untouched, not partially
// deleted or left in some intermediate state.
func TestDeleteAccountRefusesAnAccountWithHistory(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	id := mustCreateActiveAccount(t, s, "lead@example.com", domain.UserRolePentester)

	client, err := s.CreateClient(ctx, ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	if _, err := s.CreateEngagement(ctx, EngagementInput{
		ClientID: client.ID, Title: "Teste", LeadUserID: &id,
	}); err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}

	err = s.DeleteAccount(ctx, CLIActor(), id)
	if !errors.Is(err, ErrAccountHasHistory) {
		t.Fatalf("DeleteAccount error = %v, want ErrAccountHasHistory", err)
	}

	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_account WHERE id = ?`, id).Scan(&count); err != nil {
		t.Fatalf("count user_account: %v", err)
	}
	if count != 1 {
		t.Errorf("user_account row count = %d, want 1: a refused delete must not remove the row", count)
	}
}

// TestDeleteAccountRefusesLastActiveAdmin mirrors
// TestDeactivateAccountRefusesLastActiveAdmin's own "the only active admin is refused" case: an
// admin with zero history is still the only one standing, and DeleteAccount must refuse for the
// same reason DeactivateAccount does.
func TestDeleteAccountRefusesLastActiveAdmin(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	id := mustCreateActiveAccount(t, s, "lone-admin@example.com", domain.UserRoleAdmin)

	err := s.DeleteAccount(ctx, CLIActor(), id)
	if !errors.Is(err, ErrLastActiveAdmin) {
		t.Fatalf("DeleteAccount error = %v, want ErrLastActiveAdmin", err)
	}

	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_account WHERE id = ?`, id).Scan(&count); err != nil {
		t.Fatalf("count user_account: %v", err)
	}
	if count != 1 {
		t.Errorf("user_account row count = %d, want 1: a refused delete must not remove the row", count)
	}
}

func TestResetSecondFactorDeactivatesClearsAndIssuesNewToken(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester, "h1", "t1", expiresAt)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	if err := s.CompleteEnrollment(ctx, id, "t1", "real-hash", []byte("original secret"), []string{"rc1"}); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}
	insertRawSession(t, s, "sess1", id)

	newExpiresAt := time.Now().UTC().Add(72 * time.Hour)
	if err := s.ResetSecondFactor(ctx, CLIActor(), id, "reset-token-hash", newExpiresAt); err != nil {
		t.Fatalf("ResetSecondFactor: %v", err)
	}

	var isActive, totpEnabled bool
	var totpSecret []byte
	err = s.db.QueryRowContext(ctx, `SELECT is_active, totp_enabled, totp_secret_enc FROM user_account WHERE id = ?`, id).
		Scan(&isActive, &totpEnabled, &totpSecret)
	if err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if isActive {
		t.Error("account is still active after ResetSecondFactor")
	}
	if totpEnabled {
		t.Error("totp_enabled is still set after ResetSecondFactor")
	}
	if totpSecret != nil {
		t.Error("totp_secret_enc still holds a value after ResetSecondFactor")
	}
	if !sessionRevokedAt(t, s, "sess1") {
		t.Error("session was not revoked by ResetSecondFactor")
	}

	userID, _, gotExpiresAt, used, _, _, err := s.LookupEnrollmentToken(ctx, "reset-token-hash")
	if err != nil {
		t.Fatalf("LookupEnrollmentToken for reset token: %v", err)
	}
	if userID != id || used {
		t.Errorf("reset token lookup = (%q, used=%v), want (%q, false)", userID, used, id)
	}
	if gotExpiresAt.Unix() != newExpiresAt.Unix() {
		t.Errorf("expiresAt = %v, want %v", gotExpiresAt, newExpiresAt)
	}
}

func TestSetPasswordUpdatesHashAndRevokesSessions(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester, "h1", "t1", expiresAt)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	if err := s.CompleteEnrollment(ctx, id, "t1", "old-hash", []byte("secret"), []string{"rc1"}); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}
	insertRawSession(t, s, "sess1", id)

	if err := s.SetPassword(ctx, id, "new-hash", id); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}

	var hash string
	row := s.db.QueryRowContext(ctx, `SELECT password_hash FROM user_account WHERE id = ?`, id)
	if err := row.Scan(&hash); err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if hash != "new-hash" {
		t.Errorf("password_hash = %q, want new-hash", hash)
	}
	if !sessionRevokedAt(t, s, "sess1") {
		t.Error("session was not revoked by SetPassword")
	}
}

func TestSetPasswordDoesNotRevokeAnotherAccountsSessions(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	idA, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester, "h1", "t1", expiresAt)
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	idB, err := s.CreateInternalAccount(
		ctx, CLIActor(), "bob@example.com", "Bob", domain.UserRolePentester, "h2", "t2", expiresAt)
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	insertRawSession(t, s, "sess-a", idA)
	insertRawSession(t, s, "sess-b", idB)

	if err := s.SetPassword(ctx, idA, "new-hash", idA); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}

	if !sessionRevokedAt(t, s, "sess-a") {
		t.Error("alice's session was not revoked")
	}
	if sessionRevokedAt(t, s, "sess-b") {
		t.Error("bob's session was revoked by changing alice's password, want it untouched")
	}
}

func TestSetPasswordUnknownAccount(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if err := s.SetPassword(ctx, "does-not-exist", "new-hash", "does-not-exist"); err == nil {
		t.Fatal("err = nil, want an error for an unknown account")
	}
}

func TestResetPasswordRevokesSessionsWithoutDeactivating(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester, "h1", "t1", expiresAt)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	if err := s.CompleteEnrollment(ctx, id, "t1", "real-hash", []byte("secret"), []string{"rc1"}); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}
	insertRawSession(t, s, "sess1", id)

	newExpiresAt := time.Now().UTC().Add(72 * time.Hour)
	if err := s.ResetPassword(ctx, id, "admin-1", "reset-token-hash", newExpiresAt); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}

	var isActive, totpEnabled bool
	if err := s.db.QueryRowContext(ctx,
		`SELECT is_active, totp_enabled FROM user_account WHERE id = ?`, id,
	).Scan(&isActive, &totpEnabled); err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if !isActive {
		t.Error("account was deactivated by ResetPassword, want it left active")
	}
	if !totpEnabled {
		t.Error("totp_enabled was cleared by ResetPassword, want it left untouched")
	}
	if !sessionRevokedAt(t, s, "sess1") {
		t.Error("session was not revoked by ResetPassword")
	}

	userID, _, gotExpiresAt, used, isActiveOnToken, _, err := s.LookupEnrollmentToken(ctx, "reset-token-hash")
	if err != nil {
		t.Fatalf("LookupEnrollmentToken for reset token: %v", err)
	}
	if userID != id || used {
		t.Errorf("reset token lookup = (%q, used=%v), want (%q, false)", userID, used, id)
	}
	if gotExpiresAt.Unix() != newExpiresAt.Unix() {
		t.Errorf("expiresAt = %v, want %v", gotExpiresAt, newExpiresAt)
	}
	// The discriminator task 9.22 relies on: a ResetPassword token's own account is still active,
	// unlike a brand new invite or a ResetSecondFactor token, both left on an inactive account.
	if !isActiveOnToken {
		t.Error("LookupEnrollmentToken reports isActive = false for a ResetPassword token, want true")
	}
}

// TestLookupEnrollmentTokenReportsInactiveForANewInviteOrSecondFactorReset is
// TestResetPasswordRevokesSessionsWithoutDeactivating's own mirror image: the other two token
// shapes account_enrollment_token holds both leave the account inactive, which is exactly what lets
// task 9.22's redemption route tell the two cases apart from isActive alone.
func TestLookupEnrollmentTokenReportsInactiveForANewInviteOrSecondFactorReset(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)

	id, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester, "h1", "invite-token", expiresAt,
	)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	_, _, _, _, isActive, _, err := s.LookupEnrollmentToken(ctx, "invite-token")
	if err != nil {
		t.Fatalf("LookupEnrollmentToken (new invite): %v", err)
	}
	if isActive {
		t.Error("LookupEnrollmentToken reports isActive = true for a brand new invite, want false")
	}

	if err := s.CompleteEnrollment(ctx, id, "invite-token", "real-hash", []byte("secret"), []string{"rc1"}); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}
	if err := s.ResetSecondFactor(ctx, CLIActor(), id, "reset-2fa-token", expiresAt); err != nil {
		t.Fatalf("ResetSecondFactor: %v", err)
	}
	_, _, _, _, isActive, _, err = s.LookupEnrollmentToken(ctx, "reset-2fa-token")
	if err != nil {
		t.Fatalf("LookupEnrollmentToken (second factor reset): %v", err)
	}
	if isActive {
		t.Error("LookupEnrollmentToken reports isActive = true for a ResetSecondFactor token, want false")
	}
}

func TestCompletePasswordResetUpdatesPasswordWithoutTouchingTOTPOrActiveState(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester, "h1", "t1", expiresAt)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	err = s.CompleteEnrollment(ctx, id, "t1", "original-hash", []byte("original-secret"), []string{"rc1"})
	if err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}
	if err := s.ResetPassword(ctx, id, "admin-1", "reset-token-hash", expiresAt); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}

	if err := s.CompletePasswordReset(ctx, id, "reset-token-hash", "new-password-hash"); err != nil {
		t.Fatalf("CompletePasswordReset: %v", err)
	}

	var passwordHash string
	var totpSecret []byte
	var isActive, totpEnabled bool
	err = s.db.QueryRowContext(ctx,
		`SELECT password_hash, totp_secret_enc, is_active, totp_enabled FROM user_account WHERE id = ?`, id,
	).Scan(&passwordHash, &totpSecret, &isActive, &totpEnabled)
	if err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if passwordHash != "new-password-hash" {
		t.Errorf("password_hash = %q, want %q", passwordHash, "new-password-hash")
	}
	if string(totpSecret) != "original-secret" {
		t.Errorf("totp_secret_enc = %q, want it untouched (%q)", totpSecret, "original-secret")
	}
	if !isActive || !totpEnabled {
		t.Errorf("isActive=%v totpEnabled=%v, want both left true", isActive, totpEnabled)
	}

	// The token cannot be redeemed a second time.
	_, _, _, used, _, _, err := s.LookupEnrollmentToken(ctx, "reset-token-hash")
	if err != nil {
		t.Fatalf("LookupEnrollmentToken after completion: %v", err)
	}
	if !used {
		t.Error("token is not marked used after CompletePasswordReset")
	}
}

func TestCompletePasswordResetRejectsAlreadyUsedToken(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester, "h1", "t1", expiresAt)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	if err := s.CompleteEnrollment(ctx, id, "t1", "original-hash", []byte("secret"), []string{"rc1"}); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}
	if err := s.ResetPassword(ctx, id, "admin-1", "reset-token-hash", expiresAt); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if err := s.CompletePasswordReset(ctx, id, "reset-token-hash", "hash-a"); err != nil {
		t.Fatalf("first CompletePasswordReset: %v", err)
	}

	err = s.CompletePasswordReset(ctx, id, "reset-token-hash", "hash-b")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("second CompletePasswordReset: err = %v, want ErrNotFound (already used)", err)
	}

	var passwordHash string
	err = s.db.QueryRowContext(ctx, `SELECT password_hash FROM user_account WHERE id = ?`, id).Scan(&passwordHash)
	if err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if passwordHash != "hash-a" {
		t.Errorf("password_hash = %q, want unchanged %q", passwordHash, "hash-a")
	}
}

func TestGetAccount(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	id, err := s.CreateInternalAccount(ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester,
		"placeholder-hash", "token-hash-1", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}

	got, err := s.GetAccount(ctx, id)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if got.ID != id || got.Email != "alice@example.com" || got.Role != domain.UserRolePentester {
		t.Errorf("GetAccount = %+v, want id=%q email=alice@example.com role=pentester", got, id)
	}
	if got.IsActive {
		t.Error("IsActive = true for a freshly invited account, want false until enrolment completes")
	}
}

func TestGetAccountNotFound(t *testing.T) {
	if _, err := newTestStoreWithSchema(t).GetAccount(context.Background(), "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetAccount(bogus) = %v, want ErrNotFound", err)
	}
}

func TestSetAccountLocaleChangesIt(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	id, err := s.CreateInternalAccount(ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester,
		"placeholder-hash", "token-hash-1", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}

	before, err := s.GetAccount(ctx, id)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if before.Locale != "en" {
		t.Fatalf("test setup broken: Locale = %q before any change, want the column's own DEFAULT en", before.Locale)
	}

	if err := s.SetAccountLocale(ctx, id, "pt-BR"); err != nil {
		t.Fatalf("SetAccountLocale: %v", err)
	}

	after, err := s.GetAccount(ctx, id)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if after.Locale != "pt-BR" {
		t.Errorf("Locale = %q after SetAccountLocale, want pt-BR", after.Locale)
	}
}

func TestSetAccountLocaleNotFound(t *testing.T) {
	if err := newTestStoreWithSchema(t).SetAccountLocale(context.Background(), "does-not-exist", "pt-BR"); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetAccountLocale(bogus) = %v, want ErrNotFound", err)
	}
}

// TestGetAccountExcludesPortalAccounts mirrors ListAccounts' own scope: /users is the internal
// account roster, per this task's own instruction ("reaproveitando o serviço da tarefa 4.6," which
// never touches kind = 'client' at all). A portal account id must read as not found here, not as a
// different kind of account.
func TestGetAccountExcludesPortalAccounts(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	insertRawPortalAccount(t, s, "portal-user-1", c.ID)

	if _, err := s.GetAccount(ctx, "portal-user-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetAccount(portal account) = %v, want ErrNotFound", err)
	}
}

// TestAccountKindReportsBothKinds is AccountKind's own reason to exist (task TOTP-PORTAL-2):
// unlike GetAccount and GetPortalCredentialByID, which each only ever see their own kind, the
// resetTOTPHandler branch needs one lookup that answers for either.
func TestAccountKindReportsBothKinds(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	internalID := mustCreateInternalUser(t, s, "internal-kind@example.com")
	c := mustCreateClient(t, s)
	insertRawPortalAccount(t, s, "portal-kind-1", c.ID)

	if got, err := s.AccountKind(ctx, internalID); err != nil || got != "internal" {
		t.Errorf("AccountKind(internal) = (%q, %v), want (\"internal\", nil)", got, err)
	}
	if got, err := s.AccountKind(ctx, "portal-kind-1"); err != nil || got != "client" {
		t.Errorf("AccountKind(portal) = (%q, %v), want (\"client\", nil)", got, err)
	}
}

func TestAccountKindNotFoundForUnknownAccount(t *testing.T) {
	_, err := newTestStoreWithSchema(t).AccountKind(context.Background(), "does-not-exist")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("AccountKind(bogus) = %v, want ErrNotFound", err)
	}
}

// ---------------------------------------------------------------------------------------------
// PortalCredential
// ---------------------------------------------------------------------------------------------

func insertRawPortalAccountWithCredential(
	t *testing.T, s *Store, id, clientID, email, passwordHash string,
	totpEnabled bool, totpSecret []byte, isActive bool,
) {
	t.Helper()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO user_account (
			id, kind, client_id, email, display_name, password_hash,
			totp_secret_enc, totp_enabled, is_active, created_at, updated_at
		) VALUES (?, 'client', ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, clientID, email, id, passwordHash, totpSecret, totpEnabled, isActive, now, now,
	)
	if err != nil {
		t.Fatalf("insert raw portal account with credential: %v", err)
	}
}

// TestGetPortalCredentialReturnsSecretAsStored is the proof to go with PortalCredential's own doc
// comment: totp_secret_enc round trips byte for byte, neither encrypted on write nor decrypted on
// read. For a portal account this is permanent, by design (docs/adr/0009, task C-02), not a gap
// awaiting closure -- the portal never holds the installation master identity (ADR 0007) an internal
// account's own equivalent secret is encrypted against.
func TestGetPortalCredentialReturnsSecretAsStored(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	secret := []byte{0x01, 0x02, 0x03, 0xff}
	insertRawPortalAccountWithCredential(t, s, "cred-1", c.ID, "cred1@example.com", "argon2id$hash", true, secret, true)

	got, err := s.GetPortalCredential(ctx, "cred1@example.com")
	if err != nil {
		t.Fatalf("GetPortalCredential: %v", err)
	}
	if got.UserID != "cred-1" || got.ClientID != c.ID || got.PasswordHash != "argon2id$hash" {
		t.Fatalf("got = %+v", got)
	}
	if !got.TOTPEnabled {
		t.Error("TOTPEnabled = false, want true")
	}
	if !bytes.Equal(got.TOTPSecretEnc, secret) {
		t.Errorf("TOTPSecretEnc = %v, want %v unchanged", got.TOTPSecretEnc, secret)
	}
	if !got.IsActive {
		t.Error("IsActive = false, want true")
	}
	if got.DisplayName != "cred-1" {
		t.Errorf("DisplayName = %q, want %q (insertRawPortalAccountWithCredential sets it to id)", got.DisplayName, "cred-1")
	}
	if got.Locale != "en" {
		t.Errorf("Locale = %q, want the schema default %q", got.Locale, "en")
	}
}

func TestGetPortalCredentialNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if _, err := s.GetPortalCredential(ctx, "nobody@example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// TestGetPortalCredentialExcludesInternalAccounts mirrors GetAccount's own opposite exclusion: an
// internal account's email must not resolve here, the same "kind" boundary in reverse.
func TestGetPortalCredentialExcludesInternalAccounts(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	mustCreateInternalUser(t, s, "internal-only@example.com")

	if _, err := s.GetPortalCredential(ctx, "internal-only@example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestGetPortalCredentialByIDRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	insertRawPortalAccountWithCredential(t, s, "cred-2", c.ID, "cred2@example.com", "hash", false, nil, true)

	got, err := s.GetPortalCredentialByID(ctx, "cred-2")
	if err != nil {
		t.Fatalf("GetPortalCredentialByID: %v", err)
	}
	if got.ClientID != c.ID || got.PasswordHash != "hash" || got.TOTPEnabled {
		t.Fatalf("got = %+v", got)
	}
}

func TestGetPortalCredentialByIDExcludesInternalAccounts(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	id := mustCreateInternalUser(t, s, "internal-by-id@example.com")

	if _, err := s.GetPortalCredentialByID(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// ---------------------------------------------------------------------------------------------
// SetPortalTOTP, ClearPortalTOTP (task TOTP-PORTAL)
// ---------------------------------------------------------------------------------------------

func TestSetPortalTOTPActivatesAccount(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	insertRawPortalAccountWithCredential(t, s, "cred-totp-1", c.ID, "totp1@example.com", "hash", false, nil, true)

	secret := []byte{0x0a, 0x0b, 0x0c}
	if err := s.SetPortalTOTP(ctx, "cred-totp-1", secret); err != nil {
		t.Fatalf("SetPortalTOTP: %v", err)
	}

	got, err := s.GetPortalCredentialByID(ctx, "cred-totp-1")
	if err != nil {
		t.Fatalf("GetPortalCredentialByID: %v", err)
	}
	if !got.TOTPEnabled {
		t.Error("TOTPEnabled = false, want true after SetPortalTOTP")
	}
	if !bytes.Equal(got.TOTPSecretEnc, secret) {
		t.Errorf("TOTPSecretEnc = %v, want %v (stored in claro, unchanged)", got.TOTPSecretEnc, secret)
	}
}

func TestSetPortalTOTPNotFoundForUnknownAccount(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if err := s.SetPortalTOTP(ctx, "no-such-account", []byte("secret")); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// TestSetPortalTOTPExcludesInternalAccounts mirrors GetPortalCredential's own kind boundary: this
// self-service write must never reach an internal account, even if somehow asked to by id.
func TestSetPortalTOTPExcludesInternalAccounts(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	id := mustCreateInternalUser(t, s, "internal-totp@example.com")

	if err := s.SetPortalTOTP(ctx, id, []byte("secret")); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestClearPortalTOTPDeactivatesAccountKeepingItActive(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	insertRawPortalAccountWithCredential(
		t, s, "cred-totp-2", c.ID, "totp2@example.com", "hash", true, []byte("secret"), true,
	)

	if err := s.ClearPortalTOTP(ctx, "cred-totp-2"); err != nil {
		t.Fatalf("ClearPortalTOTP: %v", err)
	}

	got, err := s.GetPortalCredentialByID(ctx, "cred-totp-2")
	if err != nil {
		t.Fatalf("GetPortalCredentialByID: %v", err)
	}
	if got.TOTPEnabled {
		t.Error("TOTPEnabled = true, want false after ClearPortalTOTP")
	}
	if got.TOTPSecretEnc != nil {
		t.Errorf("TOTPSecretEnc = %v, want nil after ClearPortalTOTP", got.TOTPSecretEnc)
	}
	// The point of task TOTP-PORTAL's own self-service "desativar": rebasing to password-only never
	// touches is_active, unlike ResetSecondFactor's internal-only force-reenrollment.
	if !got.IsActive {
		t.Error("IsActive = false, want true: self-service TOTP deactivation must not deactivate the account")
	}
}

func TestClearPortalTOTPNotFoundForUnknownAccount(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if err := s.ClearPortalTOTP(ctx, "no-such-account"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// ---------------------------------------------------------------------------------------------
// DowngradePortalSecondFactor (task TOTP-PORTAL-2)
// ---------------------------------------------------------------------------------------------

// TestDowngradePortalSecondFactorRebasesToPasswordOnly is DowngradePortalSecondFactor's own contrast
// with TestResetSecondFactorDeactivatesClearsAndIssuesNewToken above: the client's own lockout
// recovery clears the secret and flag and revokes sessions just like the internal path, but never
// touches is_active, because a client's TOTP is opt-in (ADR 0009) and losing the device has no
// recovery-code fallback to force reenrollment toward.
func TestDowngradePortalSecondFactorRebasesToPasswordOnly(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	insertRawPortalAccountWithCredential(
		t, s, "cred-downgrade-1", c.ID, "downgrade1@example.com", "hash", true, []byte("secret"), true,
	)
	insertRawSession(t, s, "sess-downgrade-1", "cred-downgrade-1")

	if err := s.DowngradePortalSecondFactor(ctx, CLIActor(), "cred-downgrade-1"); err != nil {
		t.Fatalf("DowngradePortalSecondFactor: %v", err)
	}

	got, err := s.GetPortalCredentialByID(ctx, "cred-downgrade-1")
	if err != nil {
		t.Fatalf("GetPortalCredentialByID: %v", err)
	}
	if got.TOTPEnabled {
		t.Error("TOTPEnabled = true, want false after DowngradePortalSecondFactor")
	}
	if got.TOTPSecretEnc != nil {
		t.Errorf("TOTPSecretEnc = %v, want nil after DowngradePortalSecondFactor", got.TOTPSecretEnc)
	}
	if !got.IsActive {
		t.Error("IsActive = false, want true: the client keeps using their existing password, no re-enrolment")
	}
	if !sessionRevokedAt(t, s, "sess-downgrade-1") {
		t.Error("session was not revoked by DowngradePortalSecondFactor")
	}
}

func TestDowngradePortalSecondFactorNotFoundForUnknownAccount(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if err := s.DowngradePortalSecondFactor(ctx, CLIActor(), "no-such-account"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// TestDowngradePortalSecondFactorExcludesInternalAccounts proves the two lockout-recovery paths are
// never conflated: an internal account's own mandatory TOTP must go through ResetSecondFactor's
// force-reenrollment, never through this client-only rebase.
func TestDowngradePortalSecondFactorExcludesInternalAccounts(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	id := mustCreateInternalUser(t, s, "internal-downgrade@example.com")

	if err := s.DowngradePortalSecondFactor(ctx, CLIActor(), id); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// TestGetInternalCredentialRoundTrip covers task 9.9's own new read path: an active, fully
// enrolled internal account's credential comes back with the fields AuthService.Login needs, byte
// for byte.
func TestGetInternalCredentialRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRoleAdmin, "placeholder", "t1", expiresAt,
	)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	secret := []byte{0x01, 0x02, 0x03, 0xff}
	if err := s.CompleteEnrollment(ctx, id, "t1", "argon2id$real-hash", secret, nil); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}

	got, err := s.GetInternalCredential(ctx, "alice@example.com")
	if err != nil {
		t.Fatalf("GetInternalCredential: %v", err)
	}
	if got.UserID != id || got.Role != domain.UserRoleAdmin || got.PasswordHash != "argon2id$real-hash" {
		t.Fatalf("got = %+v", got)
	}
	if !got.TOTPEnabled || !got.IsActive || got.DisplayName != "Alice" {
		t.Errorf("got = %+v, want TOTPEnabled=true IsActive=true DisplayName=Alice", got)
	}
	if string(got.TOTPSecretEnc) != string(secret) {
		t.Errorf("TOTPSecretEnc = %v, want %v (stored as-is, per the flagged encryption gap)", got.TOTPSecretEnc, secret)
	}
}

func TestGetInternalCredentialUnknownEmail(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	if _, err := s.GetInternalCredential(ctx, "nobody@example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// TestGetInternalCredentialExcludesPortalAccounts is GetInternalCredential's own belonging check:
// a client-kind account sharing no email with any internal one must never be reachable through this
// method, the same isolation GetPortalCredential's own exclusion test already proves in reverse.
func TestGetInternalCredentialExcludesPortalAccounts(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	insertRawPortalAccountWithCredential(t, s, "portal-1", c.ID, "portal-only@example.com", "hash", false, nil, true)

	if _, err := s.GetInternalCredential(ctx, "portal-only@example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestGetInternalCredentialByIDRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(), "bob@example.com", "Bob", domain.UserRolePentester, "placeholder", "t2", expiresAt,
	)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	if err := s.CompleteEnrollment(ctx, id, "t2", "hash", []byte("secret"), nil); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}

	got, err := s.GetInternalCredentialByID(ctx, id)
	if err != nil {
		t.Fatalf("GetInternalCredentialByID: %v", err)
	}
	if got.UserID != id || got.Role != domain.UserRolePentester || got.DisplayName != "Bob" {
		t.Fatalf("got = %+v", got)
	}
}

func TestGetInternalCredentialByIDExcludesPortalAccounts(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	insertRawPortalAccountWithCredential(t, s, "portal-2", c.ID, "portal2@example.com", "hash", false, nil, true)

	if _, err := s.GetInternalCredentialByID(ctx, "portal-2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestHasAdminAccountFalseOnEmptyDatabase(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	has, err := s.HasAdminAccount(ctx)
	if err != nil {
		t.Fatalf("HasAdminAccount: %v", err)
	}
	if has {
		t.Error("HasAdminAccount = true on a fresh database, want false")
	}
}

// TestHasAdminAccountTrueEvenForAnInactiveHalfEnrolledAdmin is AdminAccountStore's own documented
// guarantee: an interrupted bootstrap attempt still counts, so StartAdminEnrollment can never run a
// second time and either violate email uniqueness or quietly create a second privileged account.
func TestHasAdminAccountTrueEvenForAnInactiveHalfEnrolledAdmin(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	if _, err := s.CreateInactiveAdmin(ctx, "admin@example.com", "Admin", "placeholder-hash"); err != nil {
		t.Fatalf("CreateInactiveAdmin: %v", err)
	}

	has, err := s.HasAdminAccount(ctx)
	if err != nil {
		t.Fatalf("HasAdminAccount: %v", err)
	}
	if !has {
		t.Error("HasAdminAccount = false with an inactive admin row present, want true")
	}
}

func TestCreateInactiveAdminInsertsInactiveAccountWithoutTOTP(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	id, err := s.CreateInactiveAdmin(ctx, "admin@example.com", "Admin", "placeholder-hash")
	if err != nil {
		t.Fatalf("CreateInactiveAdmin: %v", err)
	}
	if id == "" {
		t.Fatal("CreateInactiveAdmin returned an empty id")
	}

	var kind, role, email, passwordHash string
	var isActive, totpEnabled bool
	err = s.db.QueryRowContext(ctx,
		`SELECT kind, role, email, password_hash, is_active, totp_enabled FROM user_account WHERE id = ?`, id,
	).Scan(&kind, &role, &email, &passwordHash, &isActive, &totpEnabled)
	if err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if kind != "internal" || role != "admin" || email != "admin@example.com" || passwordHash != "placeholder-hash" {
		t.Errorf("unexpected row: kind=%s role=%s email=%s passwordHash=%s", kind, role, email, passwordHash)
	}
	if isActive {
		t.Error("account is active immediately after CreateInactiveAdmin")
	}
	if totpEnabled {
		t.Error("totp_enabled is set immediately after CreateInactiveAdmin")
	}
}

func TestCreateInactiveAdminRefusesDuplicateEmail(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	if _, err := s.CreateInactiveAdmin(ctx, "admin@example.com", "Admin", "hash1"); err != nil {
		t.Fatalf("first CreateInactiveAdmin: %v", err)
	}
	_, err := s.CreateInactiveAdmin(ctx, "admin@example.com", "Admin Again", "hash2")
	if !errors.Is(err, ErrEmailAlreadyExists) {
		t.Fatalf("second CreateInactiveAdmin: err = %v, want ErrEmailAlreadyExists", err)
	}
}

func TestActivateAdminWithTOTPActivatesAndInsertsRecoveryCodes(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	id, err := s.CreateInactiveAdmin(ctx, "admin@example.com", "Admin", "placeholder-hash")
	if err != nil {
		t.Fatalf("CreateInactiveAdmin: %v", err)
	}

	secret := []byte("a totp secret")
	hashes := []string{"rc-hash-1", "rc-hash-2", "rc-hash-3"}
	if err := s.ActivateAdminWithTOTP(ctx, id, secret, hashes); err != nil {
		t.Fatalf("ActivateAdminWithTOTP: %v", err)
	}

	var isActive, totpEnabled bool
	var secretEnc []byte
	err = s.db.QueryRowContext(ctx,
		`SELECT is_active, totp_enabled, totp_secret_enc FROM user_account WHERE id = ?`, id,
	).Scan(&isActive, &totpEnabled, &secretEnc)
	if err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if !isActive || !totpEnabled {
		t.Errorf("isActive=%v totpEnabled=%v, want true true", isActive, totpEnabled)
	}
	if !bytes.Equal(secretEnc, secret) {
		t.Errorf("totp_secret_enc = %q, want %q", secretEnc, secret)
	}

	var count int
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM recovery_code WHERE user_id = ?`, id).Scan(&count)
	if err != nil {
		t.Fatalf("count recovery_code: %v", err)
	}
	if count != len(hashes) {
		t.Errorf("recovery_code count = %d, want %d", count, len(hashes))
	}

	has, err := s.HasAdminAccount(ctx)
	if err != nil {
		t.Fatalf("HasAdminAccount: %v", err)
	}
	if !has {
		t.Error("HasAdminAccount = false after activation, want true")
	}
}

func TestActivateAdminWithTOTPUnknownAccount(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	err := s.ActivateAdminWithTOTP(ctx, "no-such-account", []byte("secret"), nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// ---------------------------------------------------------------------------------------------
// Portal account creation and enrollment (task 11.5)
// ---------------------------------------------------------------------------------------------

func TestCreatePortalAccountInsertsInactiveClientAccountAndToken(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	expiresAt := time.Now().UTC().Add(72 * time.Hour)

	id, err := s.CreatePortalAccount(
		ctx, CLIActor(), "carol@example.com", "Carol", c.ID, "placeholder-hash", "portal-token-1", expiresAt)
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}
	if id == "" {
		t.Fatal("CreatePortalAccount returned an empty id")
	}

	var kind, clientID, email, passwordHash string
	var role sql.NullString
	var isActive, totpEnabled bool
	err = s.db.QueryRowContext(ctx, `
		SELECT kind, role, client_id, email, password_hash, is_active, totp_enabled FROM user_account WHERE id = ?`, id,
	).Scan(&kind, &role, &clientID, &email, &passwordHash, &isActive, &totpEnabled)
	if err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if kind != "client" || role.Valid || clientID != c.ID || email != "carol@example.com" || passwordHash != "placeholder-hash" {
		t.Errorf(
			"unexpected row: kind=%s role.Valid=%v clientID=%s email=%s passwordHash=%s",
			kind, role.Valid, clientID, email, passwordHash,
		)
	}
	if isActive {
		t.Error("account is active immediately after CreatePortalAccount")
	}
	if totpEnabled {
		t.Error("totp_enabled is set immediately after CreatePortalAccount")
	}

	userID, gotEmail, gotExpiresAt, used, isActiveOnToken, gotKind, err := s.LookupEnrollmentToken(ctx, "portal-token-1")
	if err != nil {
		t.Fatalf("LookupEnrollmentToken: %v", err)
	}
	if userID != id || gotEmail != "carol@example.com" || used || isActiveOnToken || gotKind != "client" {
		t.Errorf(
			"LookupEnrollmentToken = (%q, %q, used=%v, isActive=%v, kind=%q), want (%q, carol@example.com, false, false, client)",
			userID, gotEmail, used, isActiveOnToken, gotKind, id,
		)
	}
	if gotExpiresAt.Unix() != expiresAt.Unix() {
		t.Errorf("expiresAt = %v, want %v", gotExpiresAt, expiresAt)
	}
}

func TestCreatePortalAccountRefusesDuplicateEmail(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	expiresAt := time.Now().UTC().Add(time.Hour)

	if _, err := s.CreatePortalAccount(
		ctx, CLIActor(), "carol@example.com", "Carol", c.ID, "hash1", "token1", expiresAt,
	); err != nil {
		t.Fatalf("first CreatePortalAccount: %v", err)
	}
	_, err := s.CreatePortalAccount(
		ctx, CLIActor(), "carol@example.com", "Carol Again", c.ID, "hash2", "token2", expiresAt)
	if !errors.Is(err, ErrEmailAlreadyExists) {
		t.Fatalf("second CreatePortalAccount: err = %v, want ErrEmailAlreadyExists", err)
	}
}

func TestCompletePortalEnrollmentActivatesAccountAndSetsPassword(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreatePortalAccount(
		ctx, CLIActor(), "carol@example.com", "Carol", c.ID, "placeholder-hash", "portal-token-1", expiresAt)
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}

	if err := s.CompletePortalEnrollment(ctx, id, "portal-token-1", "real-password-hash"); err != nil {
		t.Fatalf("CompletePortalEnrollment: %v", err)
	}

	var isActive, totpEnabled bool
	var passwordHash string
	err = s.db.QueryRowContext(ctx, `SELECT is_active, totp_enabled, password_hash FROM user_account WHERE id = ?`, id).
		Scan(&isActive, &totpEnabled, &passwordHash)
	if err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if !isActive || totpEnabled || passwordHash != "real-password-hash" {
		t.Errorf("isActive=%v totpEnabled=%v passwordHash=%q, want true false real-password-hash", isActive, totpEnabled, passwordHash)
	}

	// The token cannot be redeemed a second time.
	_, _, _, used, _, _, err := s.LookupEnrollmentToken(ctx, "portal-token-1")
	if err != nil {
		t.Fatalf("LookupEnrollmentToken after completion: %v", err)
	}
	if !used {
		t.Error("token is not marked used after CompletePortalEnrollment")
	}
}

func TestCompletePortalEnrollmentRejectsAlreadyUsedToken(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreatePortalAccount(
		ctx, CLIActor(), "carol@example.com", "Carol", c.ID, "placeholder-hash", "portal-token-1", expiresAt)
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}
	if err := s.CompletePortalEnrollment(ctx, id, "portal-token-1", "hash-a"); err != nil {
		t.Fatalf("first CompletePortalEnrollment: %v", err)
	}

	err = s.CompletePortalEnrollment(ctx, id, "portal-token-1", "hash-b")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("second CompletePortalEnrollment: err = %v, want ErrNotFound (already used)", err)
	}

	var passwordHash string
	if err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM user_account WHERE id = ?`, id).Scan(&passwordHash); err != nil {
		t.Fatalf("query user_account: %v", err)
	}
	if passwordHash != "hash-a" {
		t.Errorf("password_hash = %q, want unchanged %q", passwordHash, "hash-a")
	}
}

// TestCompletePortalEnrollmentExcludesInternalAccounts is CompletePortalEnrollment's own kind =
// 'client' WHERE clause, proven directly: a token issued for an internal account cannot be redeemed
// through this method, the same either/or boundary TestGetAccountExcludesPortalAccounts and
// TestGetPortalCredentialExcludesInternalAccounts already establish for reads.
func TestCompletePortalEnrollmentExcludesInternalAccounts(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(),
		"dave@example.com", "Dave", domain.UserRolePentester, "placeholder-hash", "internal-token-1", expiresAt)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}

	err = s.CompletePortalEnrollment(ctx, id, "internal-token-1", "real-password-hash")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("CompletePortalEnrollment(internal account): err = %v, want ErrNotFound", err)
	}
}

// ---------------------------------------------------------------------------------------------
// Account avatar (task 11.6)
// ---------------------------------------------------------------------------------------------

func mustCreateInternalAccount(t *testing.T, s *Store) string {
	t.Helper()
	id, err := s.CreateInternalAccount(
		context.Background(), CLIActor(), fmt.Sprintf("avatar-%d@example.com", time.Now().UnixNano()), "Avatar Target",
		domain.UserRolePentester, "placeholder-hash", fmt.Sprintf("token-%d", time.Now().UnixNano()),
		time.Now().UTC().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	return id
}

func TestSetAccountAvatarStoresReencodedImageUnencrypted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID := mustCreateInternalAccount(t, s)
	root := t.TempDir()
	ingested := samplePNGForLogo(t, 8, 6)

	updated, err := s.SetAccountAvatar(ctx, userID, ingested, root)
	if err != nil {
		t.Fatalf("SetAccountAvatar: %v", err)
	}
	if updated.AvatarPath == nil || updated.AvatarMime == nil {
		t.Fatalf("AvatarPath/AvatarMime = %v/%v, want both set", updated.AvatarPath, updated.AvatarMime)
	}
	if *updated.AvatarMime != "image/png" {
		t.Errorf("AvatarMime = %q, want image/png", *updated.AvatarMime)
	}

	onDisk, err := os.ReadFile(accountAvatarFilePath(root, *updated.AvatarPath))
	if err != nil {
		t.Fatalf("read stored avatar: %v", err)
	}
	if !bytes.Equal(onDisk, ingested.Data) {
		t.Error("stored avatar bytes differ from the ingested bytes: unlike evidence, an avatar is not encrypted")
	}
}

func TestSetAccountAvatarReplacesPreviousFile(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID := mustCreateInternalAccount(t, s)
	root := t.TempDir()

	first, err := s.SetAccountAvatar(ctx, userID, samplePNGForLogo(t, 4, 4), root)
	if err != nil {
		t.Fatalf("first SetAccountAvatar: %v", err)
	}
	firstPath := accountAvatarFilePath(root, *first.AvatarPath)

	second, err := s.SetAccountAvatar(ctx, userID, samplePNGForLogo(t, 5, 5), root)
	if err != nil {
		t.Fatalf("second SetAccountAvatar: %v", err)
	}
	if *second.AvatarPath == *first.AvatarPath {
		t.Fatal("second avatar reused the first's storage path")
	}
	if _, err := os.Stat(firstPath); !os.IsNotExist(err) {
		t.Errorf("first avatar file still on disk after replacement: %v", err)
	}
	if _, err := os.Stat(accountAvatarFilePath(root, *second.AvatarPath)); err != nil {
		t.Errorf("second avatar file missing: %v", err)
	}
}

func TestDeleteAccountAvatarRemovesFileAndClearsFields(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID := mustCreateInternalAccount(t, s)
	root := t.TempDir()
	set, err := s.SetAccountAvatar(ctx, userID, samplePNGForLogo(t, 4, 4), root)
	if err != nil {
		t.Fatalf("SetAccountAvatar: %v", err)
	}
	fullPath := accountAvatarFilePath(root, *set.AvatarPath)

	updated, err := s.DeleteAccountAvatar(ctx, userID, root)
	if err != nil {
		t.Fatalf("DeleteAccountAvatar: %v", err)
	}
	if updated.AvatarPath != nil || updated.AvatarMime != nil {
		t.Errorf("AvatarPath/AvatarMime = %v/%v after delete, want both nil", updated.AvatarPath, updated.AvatarMime)
	}
	if _, err := os.Stat(fullPath); !os.IsNotExist(err) {
		t.Errorf("avatar file still on disk after DeleteAccountAvatar: %v", err)
	}
}

func TestDeleteAccountAvatarNoOpWithoutOne(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID := mustCreateInternalAccount(t, s)

	updated, err := s.DeleteAccountAvatar(ctx, userID, t.TempDir())
	if err != nil {
		t.Fatalf("DeleteAccountAvatar on an account with no avatar: %v", err)
	}
	if updated.ID != userID {
		t.Errorf("DeleteAccountAvatar returned a different account: %+v", updated)
	}
}

func TestReadAccountAvatarRoundTrips(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID := mustCreateInternalAccount(t, s)
	root := t.TempDir()
	ingested := samplePNGForLogo(t, 6, 6)
	if _, err := s.SetAccountAvatar(ctx, userID, ingested, root); err != nil {
		t.Fatalf("SetAccountAvatar: %v", err)
	}

	data, mime, err := s.ReadAccountAvatar(ctx, userID, root)
	if err != nil {
		t.Fatalf("ReadAccountAvatar: %v", err)
	}
	if mime != "image/png" {
		t.Errorf("mime = %q, want image/png", mime)
	}
	if !bytes.Equal(data, ingested.Data) {
		t.Error("ReadAccountAvatar bytes differ from what SetAccountAvatar stored")
	}
}

func TestReadAccountAvatarNoAvatar(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID := mustCreateInternalAccount(t, s)

	_, _, err := s.ReadAccountAvatar(ctx, userID, t.TempDir())
	if !errors.Is(err, ErrNoAccountAvatar) {
		t.Fatalf("err = %v, want ErrNoAccountAvatar", err)
	}
}

// TestAccountAvatarExcludesPortalAccounts is SetAccountAvatar/GetAccount's own kind = 'internal'
// scoping, proven directly: a client account cannot be given an avatar through this method, the
// same either/or boundary TestGetAccountExcludesPortalAccounts already establishes for a plain read.
func TestAccountAvatarExcludesPortalAccounts(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	insertRawPortalAccount(t, s, "portal-user-1", c.ID)

	_, err := s.SetAccountAvatar(ctx, "portal-user-1", samplePNGForLogo(t, 4, 4), t.TempDir())
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetAccountAvatar(portal account): err = %v, want ErrNotFound", err)
	}
}

// unredeemedTokenCount is how the criteria below ask the question the column answers: how many
// enrollment tokens of this account can still be redeemed. Counted rather than listed because
// several unused tokens can coexist for one account -- an invite and a later password reset both
// insert without clearing what came before -- so the fix has to be by user_id, and a test that
// looked at one token would pass while a sibling stayed alive.
func unredeemedTokenCount(t *testing.T, s *Store, userID string) int {
	t.Helper()
	return countRows(t, s,
		`SELECT count(*) FROM account_enrollment_token WHERE user_id = ? AND used_at IS NULL`, userID)
}

func usedAtOfToken(t *testing.T, s *Store, tokenHash string) sql.NullString {
	t.Helper()
	var got sql.NullString
	err := s.db.QueryRowContext(context.Background(),
		`SELECT used_at FROM account_enrollment_token WHERE token_hash = ?`, tokenHash).Scan(&got)
	if err != nil {
		t.Fatalf("read used_at of token %s: %v", tokenHash, err)
	}
	return got
}

// TestTheTokenIssuedBeforeTheWithdrawalIsRefusedAfterIt is criterion 2 of task
// THE-INVITE-DIES-WITH-THE-WITHDRAWAL, and the one that judges the defect rather than the column.
//
// A session and an enrollment token are credentials of the same class, and deactivation had
// already decided, for the session, that a credential issued before the revocation does not
// survive it. The token did survive, and redeeming one writes is_active = 1 and
// deactivated_at = NULL: the holder undid the withdrawal with no administrator involved, and the
// same UPDATE erased the record that it had ever happened.
//
// Asserted through the error BeginAccountEnrollment returns, never through used_at, so the
// assertion stays true to what the person holding the token experiences even if the mechanism
// changes. The two cases are the two ways a token can be pending when the withdrawal lands.
func TestTheTokenIssuedBeforeTheWithdrawalIsRefusedAfterIt(t *testing.T) {
	ctx := context.Background()
	expiresAt := time.Now().UTC().Add(time.Hour)

	tests := []struct {
		name  string
		token string
		setup func(t *testing.T, s *Store, tokenHash string) string
	}{
		{
			name:  "invite never redeemed",
			token: "invite-token",
			setup: func(t *testing.T, s *Store, tokenHash string) string {
				t.Helper()
				id, err := s.CreateInternalAccount(ctx, CLIActor(), "new@example.com", "New Hire",
					domain.UserRolePentester, "h1", tokenHash, expiresAt)
				if err != nil {
					t.Fatalf("CreateInternalAccount: %v", err)
				}
				return id
			},
		},
		{
			name:  "password reset issued to an enrolled account",
			token: "recovery-token",
			setup: func(t *testing.T, s *Store, tokenHash string) string {
				t.Helper()
				admin := mustCreateActiveAccount(t, s, "admin@example.com", domain.UserRoleAdmin)
				id := mustCreateActiveAccount(t, s, "alice@example.com", domain.UserRolePentester)
				if err := s.ResetPassword(ctx, id, admin, tokenHash, expiresAt); err != nil {
					t.Fatalf("ResetPassword: %v", err)
				}
				return id
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestStoreWithSchema(t)
			id := tt.setup(t, s, auth.HashEnrollmentToken(tt.token))
			now := time.Now().UTC()

			// The premise, checked and not assumed: the token works before the withdrawal. A token
			// that was never redeemable -- expired, hashed with the wrong function, belonging to
			// another account -- is refused for reasons that have nothing to do with this task, and
			// the assertion below would go green against it while proving nothing.
			if _, _, _, _, err := auth.BeginAccountEnrollment(ctx, s, tt.token, now); err != nil {
				t.Fatalf("BeginAccountEnrollment before the deactivation = %v, want nil: the token"+
					" this case is about was not redeemable to begin with", err)
			}

			insertRawSession(t, s, "sess-before", id)
			if err := s.DeactivateAccount(ctx, CLIActor(), id); err != nil {
				t.Fatalf("DeactivateAccount: %v", err)
			}

			_, _, _, _, err := auth.BeginAccountEnrollment(ctx, s, tt.token, now)
			if !errors.Is(err, auth.ErrEnrollmentTokenInvalid) {
				t.Errorf("BeginAccountEnrollment after the deactivation = %v, want %v: the holder of"+
					" a token issued before the withdrawal can still redeem it, and redemption"+
					" writes is_active = 1 and deactivated_at = NULL, so the subject of the"+
					" withdrawal undoes it and erases the record of it", err, auth.ErrEnrollmentTokenInvalid)
			}

			// Criterion 6, asserted here rather than somewhere quieter: the new write shares the
			// transaction with these two, so a mistake in it takes them down with it, and the
			// regression would otherwise surface as a failure about tokens.
			if !sessionRevokedAt(t, s, "sess-before") {
				t.Error("the open session survived the deactivation: the new token write broke the" +
					" revocation that was already there")
			}
			if n := countRows(t, s,
				`SELECT count(*) FROM audit_event WHERE action = 'account.deactivated' AND subject_id = ?`,
				id); n != 1 {
				t.Errorf("account.deactivated entries for %s = %d, want 1", id, n)
			}
		})
	}
}

// TestTheWithdrawalInvalidatesOnlyTheTokensStillRedeemable is criteria 1 and 5 together, because
// they are the two halves of one WHERE clause: every unredeemed token of the account stops being
// redeemable, and a token already redeemed keeps the used_at it has. That date is when somebody
// came in, not when the access was taken away, and overwriting it would make the trail say the
// person enrolled at the moment they were shown the door.
func TestTheWithdrawalInvalidatesOnlyTheTokensStillRedeemable(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	admin := mustCreateActiveAccount(t, s, "admin@example.com", domain.UserRoleAdmin)

	redeemed := auth.HashEnrollmentToken("invite-token")
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(), "alice@example.com", "Alice", domain.UserRolePentester, "h1", redeemed, expiresAt)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	if err := s.CompleteEnrollment(ctx, id, redeemed, "real-hash", []byte("secret"), []string{"rc1"}); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}
	pending := auth.HashEnrollmentToken("recovery-token")
	if err := s.ResetPassword(ctx, id, admin, pending, expiresAt); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}

	// Back-dated on purpose, and the test does not work without it: formatTime writes RFC3339 to
	// the second, so an enrolment and a deactivation that happen in the same test produce the same
	// string, and the comparison below would hold against an UPDATE that rewrote the column. Under
	// the mutation that drops "AND used_at IS NULL" this test went green until the date was moved
	// out of the deactivation's own second. A redeemed token's date is in the past in any real
	// installation, so this is the realistic state, not a contrivance.
	if _, err := s.db.ExecContext(ctx,
		`UPDATE account_enrollment_token SET used_at = ? WHERE token_hash = ?`,
		formatTime(time.Now().UTC().Add(-48*time.Hour)), redeemed); err != nil {
		t.Fatalf("back-date the redeemed token: %v", err)
	}

	redeemedBefore := usedAtOfToken(t, s, redeemed)
	if !redeemedBefore.Valid {
		t.Fatal("the redeemed token has no used_at before the deactivation: there is nothing for" +
			" the preservation assertion to be about")
	}
	if n := unredeemedTokenCount(t, s, id); n != 1 {
		t.Fatalf("unredeemed tokens before the deactivation = %d, want 1: the account this test is"+
			" about does not have the pending token it is about", n)
	}

	if err := s.DeactivateAccount(ctx, CLIActor(), id); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}

	if n := unredeemedTokenCount(t, s, id); n != 0 {
		t.Errorf("unredeemed tokens after the deactivation = %d, want 0: a token left redeemable is"+
			" a way back in that no administrator granted", n)
	}
	if got := usedAtOfToken(t, s, redeemed); got != redeemedBefore {
		t.Errorf("used_at of the already-redeemed token = %v, want the %v it had: that column is"+
			" when the person enrolled, and the withdrawal is not allowed to rewrite it",
			got, redeemedBefore)
	}
}

// TestTheWithdrawalSucceedsWhenNoTokenIsPending is criterion 4: zero rows affected by the new
// UPDATE is the ordinary case, not a failure. An account with no invite outstanding is what most
// deactivations run against, so requireRowsAffected on that write would break the common path to
// protect the rare one.
func TestTheWithdrawalSucceedsWhenNoTokenIsPending(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	mustCreateActiveAccount(t, s, "admin@example.com", domain.UserRoleAdmin)
	id := mustCreateActiveAccount(t, s, "alice@example.com", domain.UserRolePentester)

	if n := unredeemedTokenCount(t, s, id); n != 0 {
		t.Fatalf("unredeemed tokens = %d, want 0: this case is about the account that has none, and"+
			" the setup gave it one", n)
	}
	if err := s.DeactivateAccount(ctx, CLIActor(), id); err != nil {
		t.Fatalf("DeactivateAccount with no pending token: %v", err)
	}
}

// TestTheWayBackInIsATokenIssuedAfterTheWithdrawal is criterion 3, and the reason this change does
// not lock anybody out permanently. ADR 0025 decided that reactivation is enrolment; this task only
// adds that the token which reactivates has to postdate the withdrawal, which makes it necessarily
// a deliberate administrative act rather than something the subject kept in an old email.
func TestTheWayBackInIsATokenIssuedAfterTheWithdrawal(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	admin := mustCreateActiveAccount(t, s, "admin@example.com", domain.UserRoleAdmin)
	id := mustCreateActiveAccount(t, s, "alice@example.com", domain.UserRolePentester)

	if err := s.DeactivateAccount(ctx, CLIActor(), id); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}
	if !deactivatedAtOf(t, s, id).Valid {
		t.Fatal("deactivated_at is NULL after the deactivation: there is nothing for the re-entry" +
			" to clear, and the final assertion would pass against a write that clears nothing")
	}

	fresh := "second-chance-token"
	if err := s.ResetPassword(ctx, id, admin, auth.HashEnrollmentToken(fresh), expiresAt); err != nil {
		t.Fatalf("ResetPassword after the deactivation: %v", err)
	}
	userID, requiresTOTP, _, _, err := auth.BeginAccountEnrollment(ctx, s, fresh, time.Now().UTC())
	if err != nil {
		t.Fatalf("BeginAccountEnrollment with a token issued after the withdrawal = %v, want nil:"+
			" the way back in stopped existing", err)
	}
	if userID != id || !requiresTOTP {
		t.Errorf("BeginAccountEnrollment = (%q, %v), want (%q, true): a deactivated account enrols"+
			" afresh, password and second factor together", userID, requiresTOTP, id)
	}
	if err := s.CompleteEnrollment(ctx, id, auth.HashEnrollmentToken(fresh),
		"new-hash", []byte("secret2"), []string{"rc2"}); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}

	var isActive bool
	if err := s.db.QueryRowContext(ctx, `SELECT is_active FROM user_account WHERE id = ?`, id).Scan(&isActive); err != nil {
		t.Fatalf("query is_active: %v", err)
	}
	if !isActive {
		t.Error("is_active = 0 after the re-enrolment: the account did not come back")
	}
	if got := deactivatedAtOf(t, s, id); got.Valid {
		t.Errorf("deactivated_at = %q after the re-enrolment, want NULL: the roster would keep"+
			" calling a working account deactivated", got.String)
	}
}

// TestTheTokensSurviveADeactivationThatWasRefused is the cheap proof that the new UPDATE lives
// inside the transaction, following the shape TestDeactivateAccountRevokesSessionsOnlyWhenItSucceeds
// already uses for the session revocation. refuseIfLastActiveAdmin rolls the whole call back, so an
// UPDATE moved outside WithTx would cancel the pending invite of an account that was never
// deactivated: the refusal would do damage while reporting that it did nothing.
func TestTheTokensSurviveADeactivationThatWasRefused(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	onlyAdmin := mustCreateActiveAccount(t, s, "admin@example.com", domain.UserRoleAdmin)
	if err := s.ResetPassword(ctx, onlyAdmin, onlyAdmin, auth.HashEnrollmentToken("pending"), expiresAt); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if n := unredeemedTokenCount(t, s, onlyAdmin); n != 1 {
		t.Fatalf("unredeemed tokens before the refused call = %d, want 1", n)
	}

	err := s.DeactivateAccount(ctx, CLIActor(), onlyAdmin)
	if !errors.Is(err, ErrLastActiveAdmin) {
		t.Fatalf("DeactivateAccount of the only active admin = %v, want %v: the refusal this case"+
			" is built on did not happen", err, ErrLastActiveAdmin)
	}
	if n := unredeemedTokenCount(t, s, onlyAdmin); n != 1 {
		t.Errorf("unredeemed tokens after the refused call = %d, want 1: the refusal invalidated"+
			" the token anyway, so the write is outside the transaction", n)
	}
}

// issueLink is how the table below says "issue a link" without each case repeating either call.
// The two verbs that issue one take different arguments -- ResetSecondFactor carries an audit
// actor, ResetPassword the administrator's own id -- and both end in insertEnrollmentToken, which
// is the only thing the cases are about.
type issueLink func(t *testing.T, s *Store, userID, adminID, tokenHash string)

// TestTheLinkIssuedFirstIsRefusedOnceTheSecondIsIssued is criteria 1, 2 and 3 of task
// THE-NEW-LINK-RETIRES-THE-OLD-ONE, and the one that judges the defect.
//
// handbook/guide/users.md promises that re-sending an activation link stops the old one working,
// and says why: somebody re-sends precisely when they no longer know who is holding the previous
// one. Both verbs only inserted, so the two links lived side by side until the first expired, and
// the administrator who re-issued to take a link out of circulation had not taken it anywhere.
//
// Asserted through the error BeginAccountEnrollment returns rather than through used_at, so the
// assertion stays true to what the holder of the old link experiences even if the mechanism
// changes. The four cases are every pairing of the two verbs, because each of them issues a
// credential and neither inherits the other's invalidation.
func TestTheLinkIssuedFirstIsRefusedOnceTheSecondIsIssued(t *testing.T) {
	ctx := context.Background()
	expiresAt := time.Now().UTC().Add(time.Hour)

	resetPassword := func(t *testing.T, s *Store, userID, adminID, tokenHash string) {
		t.Helper()
		if err := s.ResetPassword(ctx, userID, adminID, tokenHash, expiresAt); err != nil {
			t.Fatalf("ResetPassword: %v", err)
		}
	}
	resetSecondFactor := func(t *testing.T, s *Store, userID, adminID, tokenHash string) {
		t.Helper()
		if err := s.ResetSecondFactor(ctx, CLIActor(), userID, tokenHash, expiresAt); err != nil {
			t.Fatalf("ResetSecondFactor: %v", err)
		}
	}

	tests := []struct {
		name   string
		first  issueLink
		second issueLink
	}{
		{name: "two password resets", first: resetPassword, second: resetPassword},
		{name: "a second factor reset after a password reset", first: resetPassword, second: resetSecondFactor},
		{name: "a password reset after a second factor reset", first: resetSecondFactor, second: resetPassword},
		{name: "two second factor resets", first: resetSecondFactor, second: resetSecondFactor},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestStoreWithSchema(t)
			admin := mustCreateActiveAccount(t, s, "admin@example.com", domain.UserRoleAdmin)
			id := mustCreateActiveAccount(t, s, "alice@example.com", domain.UserRolePentester)
			now := time.Now().UTC()

			tt.first(t, s, id, admin, auth.HashEnrollmentToken("first-link"))

			// The premise, checked and not assumed: the first link works before the second is
			// issued. A link that was never redeemable -- expired, hashed with the wrong function,
			// belonging to another account -- is refused for reasons that have nothing to do with
			// this task, and the assertion below would go green against it while proving nothing.
			if _, _, _, _, err := auth.BeginAccountEnrollment(ctx, s, "first-link", now); err != nil {
				t.Fatalf("BeginAccountEnrollment(first link) before the second issuance = %v, want"+
					" nil: the link this case is about was not redeemable to begin with", err)
			}

			insertRawSession(t, s, "sess-before", id)
			tt.second(t, s, id, admin, auth.HashEnrollmentToken("second-link"))

			_, _, _, _, err := auth.BeginAccountEnrollment(ctx, s, "first-link", now)
			if !errors.Is(err, auth.ErrEnrollmentTokenInvalid) {
				t.Errorf("BeginAccountEnrollment(first link) after the second issuance = %v, want"+
					" %v: whoever still holds the first link can enrol with it, which is the one"+
					" thing re-issuing exists to prevent", err, auth.ErrEnrollmentTokenInvalid)
			}

			// The failure mode the order in the contract exists to prevent, and the worse of the
			// two: an invalidation that ran after the insert erases its own issuance, leaving the
			// account with no redeemable link at all and nobody able to tell why.
			if _, _, _, _, err := auth.BeginAccountEnrollment(ctx, s, "second-link", now); err != nil {
				t.Errorf("BeginAccountEnrollment(second link) = %v, want nil: the link just issued"+
					" is already refused, so the invalidation ran after the insert", err)
			}

			// Criterion 6, asserted here rather than somewhere quieter: the new write shares the
			// transaction with this one, so a mistake in it takes the revocation down with it, and
			// the regression would otherwise surface as a failure about links.
			if !sessionRevokedAt(t, s, "sess-before") {
				t.Error("the open session survived the re-issuance: the new link write broke the" +
					" revocation that was already there")
			}
		})
	}
}

// TestReissuingRetiresOnlyTheLinksStillRedeemable is criterion 4: the invalidation reaches every
// link that can still be redeemed and no further. A link already redeemed keeps the used_at it
// has, because that date is when somebody came in, and an issuance is not allowed to rewrite it.
func TestReissuingRetiresOnlyTheLinksStillRedeemable(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	expiresAt := time.Now().UTC().Add(time.Hour)
	admin := mustCreateActiveAccount(t, s, "admin@example.com", domain.UserRoleAdmin)
	id := mustCreateActiveAccount(t, s, "alice@example.com", domain.UserRolePentester)
	redeemed := "alice@example.com-token" // the invite mustCreateActiveAccount enrolled with

	// Back-dated on purpose, and the test does not work without it: formatTime writes RFC3339 to
	// the second, so an enrolment and a re-issuance that happen in the same test produce the same
	// string, and the comparison below would hold against an UPDATE that rewrote the column --
	// exactly how the same mutation went green for TestTheWithdrawalInvalidatesOnlyTheTokensStill
	// Redeemable above. A redeemed link's date is in the past in any real installation.
	if _, err := s.db.ExecContext(ctx,
		`UPDATE account_enrollment_token SET used_at = ? WHERE token_hash = ?`,
		formatTime(time.Now().UTC().Add(-48*time.Hour)), redeemed); err != nil {
		t.Fatalf("back-date the redeemed link: %v", err)
	}

	// Read before any issuance runs, and that order is the whole assertion. Reading it after the
	// first issuance made this test pass with "AND used_at IS NULL" dropped: the first write had
	// already rewritten the column, so the value captured was the mutated one, and the second write
	// landed in the same formatTime second and matched it.
	redeemedBefore := usedAtOfToken(t, s, redeemed)
	if !redeemedBefore.Valid {
		t.Fatal("the redeemed link has no used_at before the re-issuance: there is nothing for the" +
			" preservation assertion to be about")
	}

	if err := s.ResetPassword(ctx, id, admin, auth.HashEnrollmentToken("first-link"), expiresAt); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}

	if n := unredeemedTokenCount(t, s, id); n != 1 {
		t.Fatalf("redeemable links before the re-issuance = %d, want 1: the account this test is"+
			" about does not have the pending link it is about", n)
	}

	if err := s.ResetSecondFactor(ctx, CLIActor(), id, auth.HashEnrollmentToken("second-link"), expiresAt); err != nil {
		t.Fatalf("ResetSecondFactor: %v", err)
	}

	if n := unredeemedTokenCount(t, s, id); n != 1 {
		t.Errorf("redeemable links after the re-issuance = %d, want 1: an account has at most one"+
			" live link, the one most recently issued", n)
	}
	if got := usedAtOfToken(t, s, redeemed); got != redeemedBefore {
		t.Errorf("used_at of the already-redeemed link = %v, want the %v it had: that column is"+
			" when the person enrolled, and a later issuance is not allowed to rewrite it",
			got, redeemedBefore)
	}
	if got := usedAtOfToken(t, s, auth.HashEnrollmentToken("second-link")); got.Valid {
		t.Errorf("used_at of the link just issued = %v, want NULL: the invalidation ran after the"+
			" insert and retired the very link it was issuing", got.String)
	}
}

// TestIssuingWithNothingPendingSucceedsAndLeavesTheNewLinkRedeemable carries criterion 5 and the
// order in the contract, which belong together because an account with nothing pending is the only
// state in which the second claim can be judged on its own.
//
// Criterion 5: zero rows affected by the new UPDATE is the ordinary case, not a failure. An
// enrolled account has no link outstanding, which is what most issuances run against, so
// requireRowsAffected on that write would break the common path to protect the rare one.
//
// The order: retiring has to happen before the insert, or the issuance retires the link it is
// issuing. That is the worse of the two failure modes, and it is judged here rather than in
// TestTheLinkIssuedFirstIsRefusedOnceTheSecondIsIssued above, where it cannot be: with the order
// inverted, the first issuance of that test already kills its own link, so the premise check fires
// and the assertion about the second link never runs. Here there is no earlier issuance to trip
// over, and the claim is read through the error its holder would meet, not through the column.
func TestIssuingWithNothingPendingSucceedsAndLeavesTheNewLinkRedeemable(t *testing.T) {
	ctx := context.Background()
	expiresAt := time.Now().UTC().Add(time.Hour)

	tests := []struct {
		name  string
		issue issueLink
	}{
		{
			name: "password reset",
			issue: func(t *testing.T, s *Store, userID, adminID, tokenHash string) {
				t.Helper()
				if err := s.ResetPassword(ctx, userID, adminID, tokenHash, expiresAt); err != nil {
					t.Fatalf("ResetPassword with no link pending: %v", err)
				}
			},
		},
		{
			name: "second factor reset",
			issue: func(t *testing.T, s *Store, userID, adminID, tokenHash string) {
				t.Helper()
				if err := s.ResetSecondFactor(ctx, CLIActor(), userID, tokenHash, expiresAt); err != nil {
					t.Fatalf("ResetSecondFactor with no link pending: %v", err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestStoreWithSchema(t)
			admin := mustCreateActiveAccount(t, s, "admin@example.com", domain.UserRoleAdmin)
			id := mustCreateActiveAccount(t, s, "alice@example.com", domain.UserRolePentester)

			if n := unredeemedTokenCount(t, s, id); n != 0 {
				t.Fatalf("redeemable links = %d, want 0: this case is about the account that has"+
					" none, and the setup gave it one", n)
			}

			tt.issue(t, s, id, admin, auth.HashEnrollmentToken("only-link"))

			if _, _, _, _, err := auth.BeginAccountEnrollment(ctx, s, "only-link", time.Now().UTC()); err != nil {
				t.Errorf("BeginAccountEnrollment(the link just issued) = %v, want nil: the issuance"+
					" retired its own link, so the invalidation ran after the insert and the"+
					" account is left with no redeemable link at all", err)
			}
			if n := unredeemedTokenCount(t, s, id); n != 1 {
				t.Errorf("redeemable links after the issuance = %d, want 1", n)
			}
		})
	}
}
