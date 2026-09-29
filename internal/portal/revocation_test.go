// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/store"
)

// revocationFixture is a real migrated database with one client and one active portal account,
// reached through both surfaces at once: a writable store, the way the internal surface holds it,
// and a session store, the way peart-portal does. Both are needed because the behaviour under test
// spans them -- an administrator writes on one side and the client's open session dies on the other.
type revocationFixture struct {
	st       *store.Store
	rw       *sql.DB
	sessions *store.Store
	svc      *AuthService
	clientID string
	userID   string
	adminID  string
}

const revocationPassword = "correct horse battery staple"

func newRevocationFixture(t *testing.T) *revocationFixture {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "peart.db")

	rw, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := store.Migrate(ctx, rw); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	t.Cleanup(func() {
		if err := rw.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	st := store.New(rw)

	client, err := st.CreateClient(ctx, store.ClientInput{
		LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	adminID, err := st.CreateInternalAccount(
		ctx, store.CLIActor(), "admin@peart.test", "Admin", "admin", "hash", "admin-token", time.Now().UTC().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}

	now := formatTimeForTest(time.Now().UTC())
	userID := "portal-user-revocation"
	if _, err := rw.ExecContext(ctx, `
		INSERT INTO user_account (
			id, kind, client_id, email, display_name, password_hash, totp_enabled, is_active, created_at, updated_at
		) VALUES (?, 'client', ?, ?, ?, ?, 0, 1, ?, ?)`,
		userID, client.ID, "portal@acme.example", "Portal User",
		mustHashPassword(t, revocationPassword), now, now,
	); err != nil {
		t.Fatalf("insert portal account: %v", err)
	}

	sessions, err := OpenSessionStore(dbPath)
	if err != nil {
		t.Fatalf("OpenSessionStore: %v", err)
	}
	t.Cleanup(func() {
		if err := sessions.Close(); err != nil {
			t.Errorf("close sessions: %v", err)
		}
	})

	checker, err := auth.NewCredentialChecker(fastTestPasswordParams)
	if err != nil {
		t.Fatalf("NewCredentialChecker: %v", err)
	}
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	return &revocationFixture{
		st: st, rw: rw, sessions: sessions, clientID: client.ID, userID: userID, adminID: adminID,
		svc: NewAuthService(sessions, checker, auth.NewInMemoryAttemptTracker(), signer,
			auth.DefaultTimeouts, fastTestPasswordParams, false),
	}
}

// login returns a request carrying a freshly established portal session cookie.
func (f *revocationFixture) login(t *testing.T) *http.Request {
	t.Helper()
	result, err := f.svc.Login(context.Background(), "portal@acme.example", revocationPassword,
		"203.0.113.1", "revocation-test", time.Now())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if result.Cookie == nil {
		t.Fatal("Login returned no session cookie")
	}
	req := httptest.NewRequest(http.MethodGet, "/portal/api/v1/engagements", nil)
	req.AddCookie(result.Cookie)
	return req
}

// TestDeactivationCutsAnAlreadyOpenPortalSession is the ticket's criterion 2, and the one that
// proves the revocation revokes. is_active alone would only stop the next login, which is not what
// an operator closing their laptop at the end of a meeting needs: the client is already logged in,
// and the question is whether that browser can still read the findings.
//
// Both halves are asserted. The session works before, so the refusal afterwards cannot be a session
// that was never valid; and it stops working with no new login in between, so nothing but the
// revocation can explain it.
func TestDeactivationCutsAnAlreadyOpenPortalSession(t *testing.T) {
	ctx := context.Background()
	f := newRevocationFixture(t)

	req := f.login(t)
	if _, err := f.svc.Authenticate(ctx, req, time.Now()); err != nil {
		t.Fatalf("the session does not work before the revocation, so this test proves nothing: %v", err)
	}

	if err := f.st.SetPortalAccountActive(ctx, f.clientID, f.userID, f.adminID, false); err != nil {
		t.Fatalf("SetPortalAccountActive(false): %v", err)
	}

	_, err := f.svc.Authenticate(ctx, req, time.Now())
	if !errors.Is(err, ErrNoSession) {
		t.Errorf("Authenticate after revocation = %v, want ErrNoSession: revoking a client's access has"+
			" to take effect on the next request, not at their next login", err)
	}
}

// TestAnInactiveAccountIsRefusedWithItsSessionRowIntact isolates the is_active check on the session
// path, and it exists because the test above could not.
//
// SetPortalAccountActive does two things: it clears is_active and it revokes the open sessions. So
// the revocation test passes whichever of the two is doing the work, and it did -- removing the
// is_active check from Authenticate left it green, because the session row was already revoked.
// Belt and braces is the right design, and it is also exactly what hides a broken brace.
//
// Here only is_active is written, straight to the row, leaving the session untouched. Authenticate
// has to refuse on that alone. This is the mutation target criterion 2 names.
func TestAnInactiveAccountIsRefusedWithItsSessionRowIntact(t *testing.T) {
	ctx := context.Background()
	f := newRevocationFixture(t)

	req := f.login(t)
	if _, err := f.svc.Authenticate(ctx, req, time.Now()); err != nil {
		t.Fatalf("the session does not work beforehand, so this test proves nothing: %v", err)
	}

	if _, err := f.rw.ExecContext(ctx,
		`UPDATE user_account SET is_active = 0 WHERE id = ?`, f.userID,
	); err != nil {
		t.Fatalf("deactivate without touching the session: %v", err)
	}

	var live int
	if err := f.rw.QueryRowContext(ctx,
		`SELECT count(*) FROM session WHERE user_id = ? AND revoked_at IS NULL`, f.userID,
	).Scan(&live); err != nil {
		t.Fatalf("count live sessions: %v", err)
	}
	if live != 1 {
		t.Fatalf("%d live session(s); this test needs exactly one, still unrevoked, or it is not"+
			" isolating the is_active check at all", live)
	}

	if _, err := f.svc.Authenticate(ctx, req, time.Now()); !errors.Is(err, ErrNoSession) {
		t.Errorf("Authenticate = %v, want ErrNoSession: an inactive account must be refused on every"+
			" request even when its session row is untouched", err)
	}
}

// TestReactivationLetsTheClientInAgain is criterion 3, and it asserts the shape of the undo rather
// than only its effect: the old session stays dead, and the client gets back in by logging in,
// which is where the password is proved again.
func TestReactivationLetsTheClientInAgain(t *testing.T) {
	ctx := context.Background()
	f := newRevocationFixture(t)

	stale := f.login(t)
	if err := f.st.SetPortalAccountActive(ctx, f.clientID, f.userID, f.adminID, false); err != nil {
		t.Fatalf("SetPortalAccountActive(false): %v", err)
	}
	if err := f.st.SetPortalAccountActive(ctx, f.clientID, f.userID, f.adminID, true); err != nil {
		t.Fatalf("SetPortalAccountActive(true): %v", err)
	}

	if _, err := f.svc.Authenticate(ctx, stale, time.Now()); !errors.Is(err, ErrNoSession) {
		t.Errorf("the session cut by the revocation came back on reactivation (%v); the client has to log"+
			" in again, which is where the password is proved once more", err)
	}
	fresh := f.login(t)
	if _, err := f.svc.Authenticate(ctx, fresh, time.Now()); err != nil {
		t.Errorf("the client cannot log in again after reactivation: %v", err)
	}
}

// TestReissuingAnInviteCutsTheOpenSessionAndActivatesOnRedemption is the addendum's criteria 9 and
// 12 together, because they are two halves of one flow and splitting them would mean building the
// fixture twice to assert about the same token.
//
// It is the end-to-end proof that the administrator route and the portal's own activation path
// agree: the token this issues is redeemed by auth.BeginPortalEnrollment and
// auth.ConfirmPortalEnrollment, the portal's own flow, and the account ends up active. The
// enrolment token table does not distinguish an invite from a reset, which is what makes one route
// able to serve both, and this is the test that keeps that true rather than incidental.
func TestReissuingAnInviteCutsTheOpenSessionAndActivatesOnRedemption(t *testing.T) {
	ctx := context.Background()
	f := newRevocationFixture(t)

	open := f.login(t)
	if _, err := f.svc.Authenticate(ctx, open, time.Now()); err != nil {
		t.Fatalf("the session does not work before the re-issue: %v", err)
	}

	token, err := auth.ResetPassword(ctx, f.st, f.userID, f.adminID, time.Now().UTC())
	if err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}

	// Criterion 12: re-issuing revokes what is open, which is the point of re-issuing at all --
	// somebody does it when they are not sure who holds the old link.
	if _, err := f.svc.Authenticate(ctx, open, time.Now()); !errors.Is(err, ErrNoSession) {
		t.Errorf("Authenticate after re-issue = %v, want ErrNoSession", err)
	}

	// Criterion 9: the portal's own activation path accepts that token.
	userID, email, err := auth.BeginPortalEnrollment(ctx, f.st, token, time.Now().UTC())
	if err != nil {
		t.Fatalf("BeginPortalEnrollment with an administrator-issued token: %v", err)
	}
	if userID != f.userID || email != "portal@acme.example" {
		t.Fatalf("enrollment resolved to %s/%s, want %s/portal@acme.example", userID, email, f.userID)
	}
	const newPassword = "a different correct horse"
	if err := auth.ConfirmPortalEnrollment(ctx, f.st, fastTestPasswordParams, token, userID, newPassword); err != nil {
		t.Fatalf("ConfirmPortalEnrollment: %v", err)
	}

	account, err := f.st.GetPortalAccount(ctx, f.clientID, f.userID)
	if err != nil {
		t.Fatalf("GetPortalAccount: %v", err)
	}
	if !account.IsActive {
		t.Error("the account is not active after redeeming the re-issued link")
	}

	result, err := f.svc.Login(ctx, "portal@acme.example", newPassword, "203.0.113.1", "revocation-test", time.Now())
	if err != nil {
		t.Fatalf("Login with the password set through the re-issued link: %v", err)
	}
	if result.Cookie == nil {
		t.Error("logging in with the new password produced no session")
	}
}
