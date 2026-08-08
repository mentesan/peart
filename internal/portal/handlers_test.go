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

	checker, err := auth.NewCredentialChecker(auth.DefaultPasswordParams)
	if err != nil {
		t.Fatalf("NewCredentialChecker: %v", err)
	}
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	authSvc := NewAuthService(st, checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts)

	r := NewRouter()
	RegisterHealthRoute(r)
	RegisterAuthRoutes(r, authSvc, readSvc)
	RegisterReadRoutes(r, authSvc, readSvc)
	RegisterDownloadRoutes(r, authSvc, readSvc)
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

func TestTOTPInvalidChallengeReturns401(t *testing.T) {
	h := newPortalTestHarness(t)
	rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodPost, "/auth/totp",
		jsonBody(t, totpRequest{ChallengeID: "not-a-real-challenge", Code: "000000"})))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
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
