// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// mustInvitePortalAccount creates one portal account for clientID and returns its id. The token
// hash is unique per call because account_enrollment_token is unique on it.
func mustInvitePortalAccount(t *testing.T, s *Store, clientID, email, name, token string) string {
	t.Helper()
	id, err := s.CreatePortalAccount(
		context.Background(), CLIActor(), email, name, clientID, "placeholder-hash", token,
		time.Now().UTC().Add(72*time.Hour),
	)
	if err != nil {
		t.Fatalf("CreatePortalAccount(%s): %v", email, err)
	}
	return id
}

// TestListPortalAccountsIsScopedToItsClient is the listing the product did not have: the screen
// that created a portal account was the screen that could not show it, because ListAccounts,
// DeactivateAccount and DeleteAccount are all kind = 'internal' only.
//
// Two clients, not one. A query that forgot its scope would pass against a single client and hand
// one client's roster to another the first time a second one existed, which is the failure worth
// catching here rather than in production.
func TestListPortalAccountsIsScopedToItsClient(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	acme := mustCreateClient(t, s)
	other, err := s.CreateClient(ctx, ClientInput{LegalName: "Globex Ltda.", DisplayName: "Globex", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient(Globex): %v", err)
	}

	first := mustInvitePortalAccount(t, s, acme.ID, "ana@acme.example", "Ana", "tok-acme-1")
	second := mustInvitePortalAccount(t, s, acme.ID, "bruno@acme.example", "Bruno", "tok-acme-2")
	stranger := mustInvitePortalAccount(t, s, other.ID, "carla@globex.example", "Carla", "tok-globex-1")

	// An internal account exists too: the one table holds both populations, and the kind clause is
	// the only thing keeping them apart.
	mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)

	got, err := s.ListPortalAccounts(ctx, acme.ID)
	if err != nil {
		t.Fatalf("ListPortalAccounts: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ListPortalAccounts returned %d accounts, want 2: %+v", len(got), got)
	}
	// Newest first: second was created after first.
	if got[0].ID != second || got[1].ID != first {
		t.Errorf("order = [%s %s], want newest first [%s %s]", got[0].ID, got[1].ID, second, first)
	}
	for _, a := range got {
		if a.ID == stranger {
			t.Errorf("another client's account %s appears in %s's listing", stranger, acme.ID)
		}
	}
	if got[1].Email != "ana@acme.example" || got[1].DisplayName != "Ana" {
		t.Errorf("fields = %q/%q, want ana@acme.example/Ana", got[1].Email, got[1].DisplayName)
	}
	// A fresh invite has never been redeemed, so it is inactive with no second factor and no login.
	if got[1].IsActive || got[1].TOTPEnabled || got[1].LastLoginAt != nil {
		t.Errorf("a fresh invite reads active=%t totp=%t lastLogin=%v, want false/false/nil",
			got[1].IsActive, got[1].TOTPEnabled, got[1].LastLoginAt)
	}
}

// TestListPortalAccountsKeepsRevokedOnesVisible is the property an audit depends on: deactivating
// is the revocation, and the revoked account has to stay in the list. A listing that dropped it
// would answer "was this client's access revoked?" with silence, which reads the same as "there was
// never an account".
func TestListPortalAccountsKeepsRevokedOnesVisible(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	id := mustInvitePortalAccount(t, s, c.ID, "ana@acme.example", "Ana", "tok-1")

	if err := s.SetPortalAccountActive(ctx, c.ID, id, admin, false); err != nil {
		t.Fatalf("SetPortalAccountActive(false): %v", err)
	}

	got, err := s.ListPortalAccounts(ctx, c.ID)
	if err != nil {
		t.Fatalf("ListPortalAccounts: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("a revoked account left the listing: got %d accounts, want 1", len(got))
	}
	if got[0].IsActive {
		t.Error("the account is still active after SetPortalAccountActive(false)")
	}
}

// TestSetPortalAccountActiveRevokesOpenSessionsOnTheWayDown is the half that makes the revocation
// immediate rather than eventual. is_active alone would stop the next login; the session row is
// what an already-open browser is holding.
func TestSetPortalAccountActiveRevokesOpenSessionsOnTheWayDown(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	id := mustInvitePortalAccount(t, s, c.ID, "ana@acme.example", "Ana", "tok-1")

	now := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO session (id, user_id, surface, token_hash, created_at, last_seen_at, expires_at)
		VALUES (?, ?, 'portal', ?, ?, ?, ?)`,
		"sess-open", id, "hash-open", formatTime(now), formatTime(now), formatTime(now.Add(time.Hour)),
	); err != nil {
		t.Fatalf("insert session: %v", err)
	}

	if err := s.SetPortalAccountActive(ctx, c.ID, id, admin, false); err != nil {
		t.Fatalf("SetPortalAccountActive(false): %v", err)
	}

	var revoked int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM session WHERE user_id = ? AND revoked_at IS NOT NULL`, id,
	).Scan(&revoked); err != nil {
		t.Fatalf("count revoked sessions: %v", err)
	}
	if revoked != 1 {
		t.Errorf("%d session(s) revoked, want 1: deactivation that leaves a session open is not a revocation", revoked)
	}
}

// TestSetPortalAccountActiveRestoresAccess covers the undo, and asserts the asymmetry that goes
// with it: reactivating must not resurrect the sessions the revocation cut. The client logs in
// again, which is the point at which the password is proved once more.
func TestSetPortalAccountActiveRestoresAccess(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	id := mustInvitePortalAccount(t, s, c.ID, "ana@acme.example", "Ana", "tok-1")

	now := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO session (id, user_id, surface, token_hash, created_at, last_seen_at, expires_at)
		VALUES (?, ?, 'portal', ?, ?, ?, ?)`,
		"sess-open", id, "hash-open", formatTime(now), formatTime(now), formatTime(now.Add(time.Hour)),
	); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	if err := s.SetPortalAccountActive(ctx, c.ID, id, admin, false); err != nil {
		t.Fatalf("SetPortalAccountActive(false): %v", err)
	}
	if err := s.SetPortalAccountActive(ctx, c.ID, id, admin, true); err != nil {
		t.Fatalf("SetPortalAccountActive(true): %v", err)
	}

	got, err := s.GetPortalAccount(ctx, c.ID, id)
	if err != nil {
		t.Fatalf("GetPortalAccount: %v", err)
	}
	if !got.IsActive {
		t.Error("the account is still inactive after SetPortalAccountActive(true)")
	}

	var live int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM session WHERE user_id = ? AND revoked_at IS NULL`, id,
	).Scan(&live); err != nil {
		t.Fatalf("count live sessions: %v", err)
	}
	if live != 0 {
		t.Errorf("%d session(s) came back to life on reactivation, want 0", live)
	}
}

// TestPortalAccountWritesAreScopedByClient is the invariant stated as a test: an id that belongs to
// another client is not reachable through this client, in either direction. Without the client_id
// clause both of these would succeed, and an administrator with one client's id could read and
// revoke another client's accounts by guessing a user id.
func TestPortalAccountWritesAreScopedByClient(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	acme := mustCreateClient(t, s)
	other, err := s.CreateClient(ctx, ClientInput{LegalName: "Globex Ltda.", DisplayName: "Globex", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient(Globex): %v", err)
	}
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	stranger := mustInvitePortalAccount(t, s, other.ID, "carla@globex.example", "Carla", "tok-globex-1")

	if _, err := s.GetPortalAccount(ctx, acme.ID, stranger); err == nil {
		t.Error("GetPortalAccount read another client's account")
	}
	if err := s.SetPortalAccountActive(ctx, acme.ID, stranger, admin, false); err == nil {
		t.Error("SetPortalAccountActive wrote to another client's account")
	}

	got, err := s.GetPortalAccount(ctx, other.ID, stranger)
	if err != nil {
		t.Fatalf("GetPortalAccount in its own client: %v", err)
	}
	if got.IsActive {
		t.Error("the stranger's account changed state despite the refusal above")
	}
}

// TestSetPortalAccountActiveAuditsWhoRevoked is contract 6 read for what an audit trail is for.
// The event names the administrator and the internal surface, rather than copying
// DeactivateAccount's own record, which labels itself surface cli / actor system even when a PATCH
// over HTTP called it. For revoking a client's access to their own findings, who did it is the
// reason to write anything down.
func TestSetPortalAccountActiveAuditsWhoRevoked(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	id := mustInvitePortalAccount(t, s, c.ID, "ana@acme.example", "Ana", "tok-1")

	if err := s.SetPortalAccountActive(ctx, c.ID, id, admin, false); err != nil {
		t.Fatalf("SetPortalAccountActive(false): %v", err)
	}
	if err := s.SetPortalAccountActive(ctx, c.ID, id, admin, true); err != nil {
		t.Fatalf("SetPortalAccountActive(true): %v", err)
	}

	for _, tc := range []struct{ action string }{
		{"account.portal_deactivated"},
		{"account.portal_reactivated"},
	} {
		var actor, surface string
		err := s.db.QueryRowContext(ctx, `
			SELECT actor_user_id, surface FROM audit_event
			WHERE action = ? AND subject_id = ?`, tc.action, id,
		).Scan(&actor, &surface)
		if err != nil {
			t.Errorf("no audit event for %s: %v", tc.action, err)
			continue
		}
		if actor != admin {
			t.Errorf("%s recorded actor %q, want the administrator %q", tc.action, actor, admin)
		}
		if surface != string(AuditSurfaceInternal) {
			t.Errorf("%s recorded surface %q, want %q", tc.action, surface, AuditSurfaceInternal)
		}
	}
}

// portalRowTimes is what the account row itself says, read past the store's own types. These tests
// assert on the column rather than on what the function returned, because a mapper that invents the
// value and a column that holds it look identical from the Go side.
type portalRowTimes struct {
	deactivatedAt sql.NullString
	updatedAt     sql.NullString
}

func readPortalRowTimes(t *testing.T, s *Store, userID string) portalRowTimes {
	t.Helper()
	var got portalRowTimes
	if err := s.db.QueryRowContext(context.Background(),
		`SELECT deactivated_at, updated_at FROM user_account WHERE id = ?`, userID,
	).Scan(&got.deactivatedAt, &got.updatedAt); err != nil {
		t.Fatalf("read user_account row %s: %v", userID, err)
	}
	return got
}

// TestSetPortalAccountActiveStampsTheWithdrawalWithItsOwnInstant is the column doing the one job it
// exists for. An invited account and a revoked one are both is_active = 0, and until this write
// nothing stored told them apart; the screen that has to label them was reading a fact that was
// never recorded.
//
// The instant is asserted equal to updated_at rather than merely non-null, because the two come
// from one time.Now in the same statement. A second clock reading would be a row claiming it was
// changed at one moment and revoked at another, which is a difference nobody could later explain.
func TestSetPortalAccountActiveStampsTheWithdrawalWithItsOwnInstant(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	id := mustInvitePortalAccount(t, s, c.ID, "ana@acme.example", "Ana", "tok-1")

	if invited := readPortalRowTimes(t, s, id); invited.deactivatedAt.Valid {
		t.Fatalf("a freshly invited account already carries deactivated_at = %q: nobody has withdrawn"+
			" anything from it", invited.deactivatedAt.String)
	}

	if err := s.SetPortalAccountActive(ctx, c.ID, id, admin, false); err != nil {
		t.Fatalf("SetPortalAccountActive(false): %v", err)
	}

	revoked := readPortalRowTimes(t, s, id)
	if !revoked.deactivatedAt.Valid {
		t.Fatal("revoking left deactivated_at null: the row is now byte for byte an unredeemed invite")
	}
	if revoked.deactivatedAt.String != revoked.updatedAt.String {
		t.Errorf("deactivated_at = %q but updated_at = %q: both come from one time.Now in the same"+
			" statement, and a row that disagrees with itself about when access was withdrawn cannot"+
			" be explained later", revoked.deactivatedAt.String, revoked.updatedAt.String)
	}

	got, err := s.GetPortalAccount(ctx, c.ID, id)
	if err != nil {
		t.Fatalf("GetPortalAccount: %v", err)
	}
	if got.DeactivatedAt == nil {
		t.Fatal("GetPortalAccount dropped deactivated_at: the column is set and the read does not carry it")
	}
	if carried := formatTime(*got.DeactivatedAt); carried != revoked.deactivatedAt.String {
		t.Errorf("GetPortalAccount carried deactivated_at = %q, the row holds %q",
			carried, revoked.deactivatedAt.String)
	}

	if err := s.SetPortalAccountActive(ctx, c.ID, id, admin, true); err != nil {
		t.Fatalf("SetPortalAccountActive(true): %v", err)
	}

	if restored := readPortalRowTimes(t, s, id); restored.deactivatedAt.Valid {
		t.Errorf("restoring left deactivated_at = %q: the value outlived the access it describes, and"+
			" the account now reads as withdrawn while it can sign in", restored.deactivatedAt.String)
	}
	got, err = s.GetPortalAccount(ctx, c.ID, id)
	if err != nil {
		t.Fatalf("GetPortalAccount after restore: %v", err)
	}
	if got.DeactivatedAt != nil {
		t.Errorf("GetPortalAccount still carries deactivated_at = %s after the restore", got.DeactivatedAt)
	}
}

// TestListPortalAccountsTellsWithdrawnFromNeverRedeemed is the listing answering the question the
// screen asks. Two accounts under one client, both is_active = false, differing in nothing a reader
// can see except this column: that is the whole point, and a listing that dropped the field would
// hand the screen two rows it has no way to label differently.
func TestListPortalAccountsTellsWithdrawnFromNeverRedeemed(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	invited := mustInvitePortalAccount(t, s, c.ID, "ana@acme.example", "Ana", "tok-1")
	withdrawn := mustInvitePortalAccount(t, s, c.ID, "bruno@acme.example", "Bruno", "tok-2")

	if err := s.SetPortalAccountActive(ctx, c.ID, withdrawn, admin, false); err != nil {
		t.Fatalf("SetPortalAccountActive(false): %v", err)
	}

	accounts, err := s.ListPortalAccounts(ctx, c.ID)
	if err != nil {
		t.Fatalf("ListPortalAccounts: %v", err)
	}
	byID := map[string]PortalAccount{}
	for _, a := range accounts {
		byID[a.ID] = a
	}
	if len(byID) != 2 {
		t.Fatalf("ListPortalAccounts returned %d accounts, want 2", len(byID))
	}
	if a := byID[invited]; a.IsActive || a.DeactivatedAt != nil {
		t.Errorf("the never-redeemed account reads is_active=%t deactivated_at=%s, want false and null",
			a.IsActive, a.DeactivatedAt)
	}
	if a := byID[withdrawn]; a.IsActive || a.DeactivatedAt == nil {
		t.Errorf("the withdrawn account reads is_active=%t deactivated_at=%s, want false and a date",
			a.IsActive, a.DeactivatedAt)
	}
}
