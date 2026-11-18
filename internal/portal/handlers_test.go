// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/store"
)

// portalTestHarness assembles every route this package registers against one real, migrated
// SQLite database -- the same shape cmd/peart-portal will eventually build (task 8.13), minus the
// listener and the Chain of cross-cutting middleware (security headers, CSRF, access log,
// recovery), which are that later task's own concern. Router.Build() is enough to exercise every
// handler's own request/response shape and RequireSession wiring.
type portalTestHarness struct {
	mux                       http.Handler
	st                        *store.Store
	db                        *sql.DB
	auth                      *AuthService
	read                      *ReadService
	renditionRoot, reportRoot string
}

func newPortalTestHarness(t *testing.T) *portalTestHarness {
	t.Helper()
	st, db, readSvc, renditionRoot, reportRoot := newDownloadFixture(t)

	checker, err := auth.NewCredentialChecker(fastTestPasswordParams)
	if err != nil {
		t.Fatalf("NewCredentialChecker: %v", err)
	}
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	authSvc := NewAuthService(
		st, checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts, fastTestPasswordParams, false,
	)

	r := NewRouter()
	RegisterHealthRoute(r)
	RegisterAuthRoutes(r, authSvc, readSvc)
	RegisterReadRoutes(r, authSvc, readSvc)
	RegisterDownloadRoutes(r, authSvc, readSvc)
	RegisterDeclarationRoutes(r, authSvc, NewDeclareService(db, st))
	mux, err := r.Build(AccessLog)
	if err != nil {
		t.Fatalf("Router.Build: %v", err)
	}

	return &portalTestHarness{
		mux: mux, st: st, db: db, auth: authSvc, read: readSvc,
		renditionRoot: renditionRoot, reportRoot: reportRoot,
	}
}

// createPortalAccount inserts a real client-kind user_account row directly, the same discipline
// every raw insert helper in this package's tests already follows (no store method creates one
// yet -- task 6.2's own note). totpSecret is nil for a password-only account.
func (h *portalTestHarness) createPortalAccount(t *testing.T, clientID, email, password string, totpSecret []byte) string {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)
	userID := "portal-user-" + email
	_, err := h.db.ExecContext(ctx, `
		INSERT INTO user_account (
			id, kind, client_id, email, display_name, password_hash, totp_secret_enc, totp_enabled,
			is_active, created_at, updated_at
		) VALUES (?, 'client', ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
		userID, clientID, email, "Portal User", mustHashPassword(t, password), totpSecret, totpSecret != nil, now, now,
	)
	if err != nil {
		t.Fatalf("insert portal account: %v", err)
	}
	return userID
}

func (h *portalTestHarness) createClient(t *testing.T, name string) store.Client {
	t.Helper()
	c, err := h.st.CreateClient(context.Background(), store.ClientInput{LegalName: name, DisplayName: name, IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	return c
}

func doRequest(t *testing.T, mux http.Handler, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.NewDecoder(rec.Body).Decode(v); err != nil {
		t.Fatalf("decode response body %q: %v", rec.Body.String(), err)
	}
}

// login POSTs valid credentials through the real mux and returns the session cookie, failing the
// test if login did not succeed immediately (no TOTP).
func (h *portalTestHarness) login(t *testing.T, email, password string) *http.Cookie {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/auth/login", jsonBody(t, loginRequest{Email: email, Password: password}))
	rec := doRequest(t, h.mux, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName(auth.SurfacePortal) {
			return c
		}
	}
	t.Fatalf("login response did not set the portal session cookie: %s", rec.Body.String())
	return nil
}

func jsonBody(t *testing.T, v any) *bytes.Reader {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal request body: %v", err)
	}
	return bytes.NewReader(data)
}

// ---------------------------------------------------------------------------------------------
// Health
// ---------------------------------------------------------------------------------------------

func TestHealthzIsPublicAndReturnsOK(t *testing.T) {
	h := newPortalTestHarness(t)
	rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]string
	decodeBody(t, rec, &body)
	if body["status"] != "ok" {
		t.Errorf("status field = %q, want ok", body["status"])
	}
}

// ---------------------------------------------------------------------------------------------
// Login
// ---------------------------------------------------------------------------------------------

func TestLoginNoTOTPSetsCookieAndReturnsAck(t *testing.T) {
	h := newPortalTestHarness(t)
	client := h.createClient(t, "Acme")
	h.createPortalAccount(t, client.ID, "alice@example.com", "correct horse battery staple", nil)

	req := httptest.NewRequest(http.MethodPost, "/auth/login",
		jsonBody(t, loginRequest{Email: "alice@example.com", Password: "correct horse battery staple"}))
	rec := doRequest(t, h.mux, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body loginResponse
	decodeBody(t, rec, &body)
	if body.TOTPRequired {
		t.Error("totp_required = true for an account with no TOTP")
	}
	if body.ChallengeID != "" {
		t.Errorf("challenge_id = %q, want empty when TOTP is not required", body.ChallengeID)
	}

	found := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName(auth.SurfacePortal) {
			found = true
			if c.Path != auth.CookiePath(auth.SurfacePortal) {
				t.Errorf("cookie path = %q, want %q", c.Path, auth.CookiePath(auth.SurfacePortal))
			}
		}
	}
	if !found {
		t.Error("response did not set the portal session cookie")
	}
}

func TestLoginWrongPasswordReturns401(t *testing.T) {
	h := newPortalTestHarness(t)
	client := h.createClient(t, "Acme")
	h.createPortalAccount(t, client.ID, "alice@example.com", "correct horse battery staple", nil)

	req := httptest.NewRequest(http.MethodPost, "/auth/login",
		jsonBody(t, loginRequest{Email: "alice@example.com", Password: "wrong password"}))
	rec := doRequest(t, h.mux, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestLoginTOTPFlowReturnsFullSession(t *testing.T) {
	h := newPortalTestHarness(t)
	client := h.createClient(t, "Acme")
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	h.createPortalAccount(t, client.ID, "carol@example.com", "correct horse battery staple", secret)

	loginRec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/login",
		jsonBody(t, loginRequest{Email: "carol@example.com", Password: "correct horse battery staple"})))
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", loginRec.Code, loginRec.Body.String())
	}
	var loginBody loginResponse
	decodeBody(t, loginRec, &loginBody)
	if !loginBody.TOTPRequired || loginBody.ChallengeID == "" {
		t.Fatalf("login body = %+v, want totp_required=true with a challenge_id", loginBody)
	}

	code := auth.GenerateTOTP(secret, time.Now())
	totpRec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/totp",
		jsonBody(t, totpRequest{ChallengeID: loginBody.ChallengeID, Code: code})))
	if totpRec.Code != http.StatusOK {
		t.Fatalf("totp status = %d, body = %s", totpRec.Code, totpRec.Body.String())
	}

	var session portalSessionResponse
	decodeBody(t, totpRec, &session)
	if session.DisplayName != "Portal User" || session.ClientName != "Acme" {
		t.Errorf("session = %+v, want DisplayName=Portal User ClientName=Acme", session)
	}
	if session.ExpiresAt.IsZero() {
		t.Error("expires_at is zero")
	}

	found := false
	for _, c := range totpRec.Result().Cookies() {
		if c.Name == auth.CookieName(auth.SurfacePortal) {
			found = true
		}
	}
	if !found {
		t.Error("POST /auth/totp did not set the portal session cookie")
	}
}

// TestPortalTOTPSecretStaysPlaintextAndLoginStillWorks is task C-02's own required proof #3: the
// asymmetry is deliberate, not a leftover gap. A portal account's totp_secret_enc is never encrypted
// -- this surface never holds the installation master identity, ADR 0007 -- and the full login/TOTP
// flow over real HTTP routes still authenticates against it exactly as before task C-02, which
// touched internal/httpapi and internal/auth only, never this package.
func TestPortalTOTPSecretStaysPlaintextAndLoginStillWorks(t *testing.T) {
	h := newPortalTestHarness(t)
	client := h.createClient(t, "Acme")
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	h.createPortalAccount(t, client.ID, "frank@example.com", "correct horse battery staple", secret)

	cred, err := h.st.GetPortalCredential(context.Background(), "frank@example.com")
	if err != nil {
		t.Fatalf("GetPortalCredential: %v", err)
	}
	if !bytes.Equal(cred.TOTPSecretEnc, secret) {
		t.Fatalf("TOTPSecretEnc = %v, want it to equal the plaintext secret %v unchanged", cred.TOTPSecretEnc, secret)
	}

	loginRec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/login",
		jsonBody(t, loginRequest{Email: "frank@example.com", Password: "correct horse battery staple"})))
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", loginRec.Code, loginRec.Body.String())
	}
	var loginBody loginResponse
	decodeBody(t, loginRec, &loginBody)

	code := auth.GenerateTOTP(secret, time.Now())
	totpRec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/totp",
		jsonBody(t, totpRequest{ChallengeID: loginBody.ChallengeID, Code: code})))
	if totpRec.Code != http.StatusOK {
		t.Fatalf("totp status = %d, body = %s", totpRec.Code, totpRec.Body.String())
	}
}

func TestTOTPInvalidChallengeReturns401(t *testing.T) {
	h := newPortalTestHarness(t)
	rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/totp",
		jsonBody(t, totpRequest{ChallengeID: "not-a-real-challenge", Code: "000000"})))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestPortalCompleteTOTPRefusalWhileLockedIsTheSameRefusalAsAWrongCode is the indistinguishability
// contract, measured over the real router rather than on the error value: a caller must not be able
// to tell that it found the account worth attacking. It is also why CompleteTOTP returns
// ErrInvalidChallenge and never ErrLocked, which loginHandler turns into a 429.
//
// Both challenges are minted through h.auth.Login directly rather than over POST /auth/login,
// because that route carries a limiter of its own, and the two POSTs to /auth/totp stay well inside
// the route's own ten-per-minute allowance for this address.
func TestPortalCompleteTOTPRefusalWhileLockedIsTheSameRefusalAsAWrongCode(t *testing.T) {
	h := newPortalTestHarness(t)
	client := h.createClient(t, "Acme")
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	const password = "correct horse battery staple"
	userID := h.createPortalAccount(t, client.ID, "dave@example.com", password, secret)

	post := func(t *testing.T) (int, string) {
		t.Helper()
		login, err := h.auth.Login(context.Background(), "dave@example.com", password, "192.0.2.1", "test-agent", time.Now())
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/totp",
			jsonBody(t, totpRequest{ChallengeID: login.ChallengeID, Code: "000000"})))
		return rec.Code, rec.Body.String()
	}

	wrongStatus, wrongBody := post(t)
	lockedStatus, lockedBody := post(t)

	// The second request is the locked path only if the audit says so: auth.ProgressiveDelay(1) is
	// one second and these two requests are microseconds apart, but asserting the mechanism beats
	// assuming the clock.
	actions := h.deniedActionsFor(t, userID)
	if got := countString(actions, "portal.login_totp_locked"); got != 1 {
		t.Fatalf("portal.login_totp_locked events = %d, want 1; denied actions = %v", got, actions)
	}
	if got := countString(actions, "portal.login_totp"); got != 1 {
		t.Fatalf("portal.login_totp events = %d, want 1 (the wrong code); denied actions = %v", got, actions)
	}
	if wrongStatus != lockedStatus || wrongBody != lockedBody {
		t.Fatalf("locked refusal differs from a wrong code:\n  wrong : %d %s\n  locked: %d %s",
			wrongStatus, wrongBody, lockedStatus, lockedBody)
	}
}

// deniedActionsFor is deniedSecondFactorActions's counterpart against the real database the harness
// builds: the same question, asked of store.ListAuditEvents instead of the fake's slice.
func (h *portalTestHarness) deniedActionsFor(t *testing.T, userID string) []string {
	t.Helper()
	events, err := h.st.ListAuditEvents(context.Background(), store.AuditEventFilter{}, "", 200)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	var actions []string
	for _, e := range events {
		if e.SubjectID == userID && e.Result == store.AuditResultDenied {
			actions = append(actions, e.Action)
		}
	}
	return actions
}

// ---------------------------------------------------------------------------------------------
// Session
// ---------------------------------------------------------------------------------------------

func TestGetSessionWithoutCookieReturns401(t *testing.T) {
	h := newPortalTestHarness(t)
	rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodGet, "/auth/session", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestGetSessionWithValidCookieReturnsDetails(t *testing.T) {
	h := newPortalTestHarness(t)
	client := h.createClient(t, "Acme")
	h.createPortalAccount(t, client.ID, "dana@example.com", "correct horse battery staple", nil)
	cookie := h.login(t, "dana@example.com", "correct horse battery staple")

	req := httptest.NewRequest(http.MethodGet, "/auth/session", nil)
	req.AddCookie(cookie)
	rec := doRequest(t, h.mux, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var session portalSessionResponse
	decodeBody(t, rec, &session)
	if session.ClientName != "Acme" {
		t.Errorf("client_name = %q, want Acme", session.ClientName)
	}
}

func TestLogoutIsIdempotentAndRevokesTheCookie(t *testing.T) {
	h := newPortalTestHarness(t)
	client := h.createClient(t, "Acme")
	h.createPortalAccount(t, client.ID, "erin@example.com", "correct horse battery staple", nil)
	cookie := h.login(t, "erin@example.com", "correct horse battery staple")

	// No cookie at all: still 204, per Logout's own idempotency.
	rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodDelete, "/auth/session", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout with no cookie: status = %d, want 204", rec.Code)
	}

	req := httptest.NewRequest(http.MethodDelete, "/auth/session", nil)
	req.AddCookie(cookie)
	rec = doRequest(t, h.mux, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout: status = %d, want 204", rec.Code)
	}

	// The same cookie must no longer authenticate anything.
	getReq := httptest.NewRequest(http.MethodGet, "/auth/session", nil)
	getReq.AddCookie(cookie)
	getRec := doRequest(t, h.mux, getReq)
	if getRec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /auth/session after logout: status = %d, want 401", getRec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Enrollment redemption (task 11.5)
// ---------------------------------------------------------------------------------------------

// invitePortalAccount issues a real portal invite through auth.CreatePortalAccount against the
// harness's own real store, the same call createPortalUser (internal/httpapi/users.go) makes from
// the administrator's own POST /users -- what the raw token this returns actually redeems against.
func (h *portalTestHarness) invitePortalAccount(t *testing.T, clientID, email, displayName string) string {
	t.Helper()
	_, token, err := auth.CreatePortalAccount(
		context.Background(), h.st, store.CLIActor(), fastTestPasswordParams,
		email, displayName, clientID, time.Now().UTC(),
	)
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}
	return token
}

func TestBeginEnrollmentReturnsEmailAndPendingToken(t *testing.T) {
	h := newPortalTestHarness(t)
	client := h.createClient(t, "Acme")
	token := h.invitePortalAccount(t, client.ID, "fiona@example.com", "Fiona")

	rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/enroll", jsonBody(t, beginEnrollmentRequest{Token: token})))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body beginEnrollmentResponse
	decodeBody(t, rec, &body)
	if body.Email != "fiona@example.com" {
		t.Errorf("email = %q, want fiona@example.com", body.Email)
	}
	if body.PendingToken == "" {
		t.Error("pending_token is empty")
	}
}

func TestBeginEnrollmentUnknownTokenReturns401(t *testing.T) {
	h := newPortalTestHarness(t)
	rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/enroll", jsonBody(t, beginEnrollmentRequest{Token: "no-such-token"})))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestConfirmEnrollmentActivatesAccountAndSignsIn is the end-to-end proof: begin, confirm with a
// chosen password, and then a fresh login with that same password succeeds -- not merely that
// confirm itself returned 200.
func TestConfirmEnrollmentActivatesAccountAndSignsIn(t *testing.T) {
	h := newPortalTestHarness(t)
	client := h.createClient(t, "Acme")
	token := h.invitePortalAccount(t, client.ID, "gina@example.com", "Gina")

	beginRec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/enroll", jsonBody(t, beginEnrollmentRequest{Token: token})))
	if beginRec.Code != http.StatusOK {
		t.Fatalf("begin status = %d, body = %s", beginRec.Code, beginRec.Body.String())
	}
	var beginBody beginEnrollmentResponse
	decodeBody(t, beginRec, &beginBody)

	confirmRec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/enroll/confirm", jsonBody(t, confirmEnrollmentRequest{
		Token: token, PendingToken: beginBody.PendingToken, Password: "a real chosen password",
	})))
	if confirmRec.Code != http.StatusOK {
		t.Fatalf("confirm status = %d, body = %s", confirmRec.Code, confirmRec.Body.String())
	}
	var session portalSessionResponse
	decodeBody(t, confirmRec, &session)
	if session.ClientName != "Acme" {
		t.Errorf("client_name = %q, want Acme", session.ClientName)
	}
	found := false
	for _, c := range confirmRec.Result().Cookies() {
		if c.Name == auth.CookieName(auth.SurfacePortal) {
			found = true
		}
	}
	if !found {
		t.Error("POST /auth/enroll/confirm did not set the portal session cookie")
	}

	// The same token cannot be redeemed twice.
	secondConfirmRec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/enroll/confirm", jsonBody(t, confirmEnrollmentRequest{
		Token: token, PendingToken: beginBody.PendingToken, Password: "another password",
	})))
	if secondConfirmRec.Code != http.StatusUnauthorized {
		t.Fatalf("second confirm status = %d, want 401", secondConfirmRec.Code)
	}

	// The password chosen during enrollment now works through ordinary login.
	loginRec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/login",
		jsonBody(t, loginRequest{Email: "gina@example.com", Password: "a real chosen password"})))
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login with the chosen password: status = %d, body = %s", loginRec.Code, loginRec.Body.String())
	}
}

func TestConfirmEnrollmentMissingPasswordReturns401(t *testing.T) {
	h := newPortalTestHarness(t)
	client := h.createClient(t, "Acme")
	token := h.invitePortalAccount(t, client.ID, "hank@example.com", "Hank")

	beginRec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/enroll", jsonBody(t, beginEnrollmentRequest{Token: token})))
	var beginBody beginEnrollmentResponse
	decodeBody(t, beginRec, &beginBody)

	rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/enroll/confirm", jsonBody(t, confirmEnrollmentRequest{
		Token: token, PendingToken: beginBody.PendingToken, Password: "",
	})))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
