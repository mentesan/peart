package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// testPassword is every test account's password in this file: short enough to keep call sites
// under this codebase's 120 column limit, long enough that auth.DefaultPasswordParams' own Argon2id
// hashing is exercising something real.
const testPassword = "correct horse battery staple"

// ---------------------------------------------------------------------------------------------
// ChallengeSigner
// ---------------------------------------------------------------------------------------------

func TestChallengeSignerIssueAndVerify(t *testing.T) {
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	now := time.Now()

	challenge := signer.Issue("alice@example.com", now)
	subject, err := signer.Verify(challenge, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if subject != "alice@example.com" {
		t.Errorf("subject = %q, want alice@example.com", subject)
	}
}

func TestChallengeSignerRejectsExpired(t *testing.T) {
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	now := time.Now()
	challenge := signer.Issue("alice@example.com", now)

	if _, err := signer.Verify(challenge, now.Add(ChallengeTTL+time.Second)); !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("Verify after expiry: err = %v, want ErrInvalidChallenge", err)
	}
}

func TestChallengeSignerRejectsTamperedOrForeignSignature(t *testing.T) {
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	other, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner (other): %v", err)
	}
	now := time.Now()

	tests := []struct {
		name      string
		challenge string
	}{
		{"malformed, no separator", "not-a-challenge"},
		{"garbage payload", "!!!not-base64!!!.alsonotbase64"},
		{"signed by a different key", other.Issue("alice@example.com", now)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := signer.Verify(tt.challenge, now); !errors.Is(err, ErrInvalidChallenge) {
				t.Errorf("Verify(%q): err = %v, want ErrInvalidChallenge", tt.challenge, err)
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------
// AuthService
// ---------------------------------------------------------------------------------------------

// mustCreateActiveInternalAccount creates and fully enrolls an internal account -- active,
// TOTP-enabled, a real Argon2id password hash -- the same two-step CreateInternalAccount then
// CompleteEnrollment sequence internal/store/account_test.go's own enrollment tests use, since
// there is no shortcut store method for "just make me a logged-in-able account" and there should
// not be one: task 4.5's whole point is that this is the only path.
func mustCreateActiveInternalAccount(
	t *testing.T, st *store.Store, email, displayName string, role domain.UserRole, password string,
) (userID string, totpSecret []byte) {
	t.Helper()
	ctx := context.Background()

	id, err := st.CreateInternalAccount(
		ctx, email, displayName, role, "placeholder-hash", "enroll-"+email, time.Now().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}

	passwordHash, err := auth.HashPassword(password, auth.DefaultPasswordParams)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	if err := st.CompleteEnrollment(ctx, id, "enroll-"+email, passwordHash, secret, nil); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}
	return id, secret
}

func newTestAuthService(st *store.Store) *AuthService {
	checker, err := auth.NewCredentialChecker(auth.DefaultPasswordParams)
	if err != nil {
		panic(err) // Only fails on invalid params; DefaultPasswordParams is always valid.
	}
	signer, err := NewChallengeSigner()
	if err != nil {
		panic(err)
	}
	return NewAuthService(
		st, checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts, auth.DefaultPasswordParams,
	)
}

func TestAuthServiceLoginAlwaysRequiresTOTPForAnActiveAccount(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccount(t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword)
	svc := newTestAuthService(st)

	result, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", time.Now())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !result.TOTPRequired || result.ChallengeID == "" {
		t.Fatalf("result = %+v, want TOTPRequired true with a non-empty ChallengeID", result)
	}
	if result.Cookie != nil {
		t.Error("Login set a cookie before TOTP completed, want none: every active internal account requires TOTP")
	}
}

func TestAuthServiceLoginWrongPasswordAndUnknownAccountAreIndistinguishable(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccount(t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword)
	svc := newTestAuthService(st)
	ctx := context.Background()

	_, wrongPasswordErr := svc.Login(ctx, "alice@example.com", "not the password", "127.0.0.1", "test", time.Now())
	_, unknownAccountErr := svc.Login(ctx, "nobody@example.com", "whatever", "127.0.0.2", "test", time.Now())

	if !errors.Is(wrongPasswordErr, auth.ErrInvalidCredentials) {
		t.Errorf("wrong password: err = %v, want auth.ErrInvalidCredentials", wrongPasswordErr)
	}
	if !errors.Is(unknownAccountErr, auth.ErrInvalidCredentials) {
		t.Errorf("unknown account: err = %v, want auth.ErrInvalidCredentials", unknownAccountErr)
	}
}

func TestAuthServiceLoginRefusesADeactivatedAccountLikeAWrongPassword(t *testing.T) {
	st := newTestStore(t)
	userID, _ := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	if err := st.DeactivateAccount(context.Background(), userID); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}
	svc := newTestAuthService(st)

	_, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", time.Now())
	if !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("err = %v, want auth.ErrInvalidCredentials", err)
	}
}

func TestAuthServiceLoginLocksAfterAFailedAttempt(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccount(t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword)
	svc := newTestAuthService(st)
	now := time.Now()

	_, firstErr := svc.Login(context.Background(), "alice@example.com", "wrong", "127.0.0.1", "test", now)
	if !errors.Is(firstErr, auth.ErrInvalidCredentials) {
		t.Fatalf("first (failing) login: err = %v, want auth.ErrInvalidCredentials", firstErr)
	}
	// The very next attempt, at the same instant, is refused before the password is even checked --
	// ProgressiveDelay(1) alone is already enough to lock out the account for a second.
	_, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("second login at the same instant: err = %v, want ErrLocked", err)
	}
}

func TestAuthServiceCompleteTOTPEstablishesSession(t *testing.T) {
	st := newTestStore(t)
	userID, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()

	login, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	code := auth.GenerateTOTP(secret, now)
	result, err := svc.CompleteTOTP(context.Background(), login.ChallengeID, code, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("CompleteTOTP: %v", err)
	}
	if result.Cookie == nil {
		t.Fatal("CompleteTOTP: no cookie set")
	}
	wantRole, wantName := domain.UserRolePentester, "Alice"
	if result.Actor.UserID != userID || result.Actor.Role != wantRole || result.Actor.DisplayName != wantName {
		t.Errorf("Actor = %+v", result.Actor)
	}
}

func TestAuthServiceCompleteTOTPWrongCode(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccount(t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword)
	svc := newTestAuthService(st)
	now := time.Now()

	login, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	_, totpErr := svc.CompleteTOTP(context.Background(), login.ChallengeID, "000000", "127.0.0.1", "test", now)
	if !errors.Is(totpErr, ErrInvalidChallenge) {
		t.Fatalf("err = %v, want ErrInvalidChallenge", totpErr)
	}
}

func TestAuthServiceCompleteTOTPExpiredChallenge(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()

	login, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	later := now.Add(ChallengeTTL + time.Second)
	code := auth.GenerateTOTP(secret, later)
	_, totpErr := svc.CompleteTOTP(context.Background(), login.ChallengeID, code, "127.0.0.1", "test", later)
	if !errors.Is(totpErr, ErrInvalidChallenge) {
		t.Fatalf("err = %v, want ErrInvalidChallenge", totpErr)
	}
}

func TestAuthServiceAuthenticateResolvesActorFromARealSession(t *testing.T) {
	st := newTestStore(t)
	userID, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()

	login, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	code := auth.GenerateTOTP(secret, now)
	result, err := svc.CompleteTOTP(context.Background(), login.ChallengeID, code, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("CompleteTOTP: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/auth/session", nil)
	req.AddCookie(result.Cookie)
	actor, err := svc.Authenticate(context.Background(), req, now)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if actor.UserID != userID {
		t.Errorf("UserID = %q, want %q", actor.UserID, userID)
	}
	ok, err := actor.IsEngagementMember(context.Background(), "some-engagement")
	if err != nil || ok {
		t.Errorf("IsEngagementMember = (%v, %v), want (false, nil) for an engagement with no membership row", ok, err)
	}
}

func TestAuthServiceAuthenticateNoCookie(t *testing.T) {
	st := newTestStore(t)
	svc := newTestAuthService(st)
	req := httptest.NewRequest(http.MethodGet, "/auth/session", nil)

	if _, err := svc.Authenticate(context.Background(), req, time.Now()); !errors.Is(err, ErrNoSession) {
		t.Fatalf("err = %v, want ErrNoSession", err)
	}
}

func TestAuthServiceLogoutIsIdempotent(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()

	login, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	code := auth.GenerateTOTP(secret, now)
	result, err := svc.CompleteTOTP(context.Background(), login.ChallengeID, code, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("CompleteTOTP: %v", err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/auth/session", nil)
	req.AddCookie(result.Cookie)
	if err := svc.Logout(context.Background(), req, "127.0.0.1", "test", now); err != nil {
		t.Fatalf("first Logout: %v", err)
	}
	if err := svc.Logout(context.Background(), req, "127.0.0.1", "test", now); err != nil {
		t.Fatalf("second Logout (idempotent): %v", err)
	}
	if _, err := svc.Authenticate(context.Background(), req, now); !errors.Is(err, ErrNoSession) {
		t.Fatalf("Authenticate after logout: err = %v, want ErrNoSession", err)
	}

	// Logout with no cookie at all, and with an unknown token, are both silently no-ops.
	noCookieReq := httptest.NewRequest(http.MethodDelete, "/auth/session", nil)
	if err := svc.Logout(context.Background(), noCookieReq, "127.0.0.1", "test", now); err != nil {
		t.Errorf("Logout with no cookie: %v", err)
	}
}

// ---------------------------------------------------------------------------------------------
// HTTP, end to end: login -> TOTP -> session -> logout
// ---------------------------------------------------------------------------------------------

func newAuthTestMux(t *testing.T, st *store.Store, authSvc *AuthService) *http.ServeMux {
	t.Helper()
	r := NewRouter()
	RegisterAuthRoutes(r, authSvc)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return mux
}

// serveWithSessionActor wraps mux with SessionActor, the same middleware a real Chain(...) would
// place before the mux in production, so these tests exercise the whole path a real browser
// request takes: cookie in, Actor resolved, requireRole enforcing what the route declared.
func serveWithSessionActor(authSvc *AuthService, mux http.Handler) http.Handler {
	return SessionActor(authSvc)(mux)
}

func TestFullLoginTOTPSessionLogoutFlowOverHTTP(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	authSvc := newTestAuthService(st)
	handler := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	jar := &cookieJar{}
	client := &http.Client{}

	// 1. POST /auth/login with the correct password: 200, totp_required, a challenge_id, no cookie.
	loginBody, _ := json.Marshal(loginRequest{Email: "alice@example.com", Password: testPassword})
	resp, err := client.Post(srv.URL+"/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatalf("POST /auth/login: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/login status = %d", resp.StatusCode)
	}
	var loginResp loginResponse
	if err := json.NewDecoder(resp.Body).Decode(&loginResp); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	_ = resp.Body.Close()
	if !loginResp.TOTPRequired || loginResp.ChallengeID == "" {
		t.Fatalf("loginResp = %+v, want totp_required with a challenge_id", loginResp)
	}
	if len(resp.Cookies()) != 0 {
		t.Error("POST /auth/login set a cookie before TOTP completed")
	}

	// 2. POST /auth/totp with the correct code: 200, session body, a Set-Cookie.
	code := auth.GenerateTOTP(secret, time.Now())
	totpBody, _ := json.Marshal(totpRequest{ChallengeID: loginResp.ChallengeID, Code: code})
	resp, err = client.Post(srv.URL+"/auth/totp", "application/json", bytes.NewReader(totpBody))
	if err != nil {
		t.Fatalf("POST /auth/totp: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/totp status = %d", resp.StatusCode)
	}
	var session sessionResponse
	if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
		t.Fatalf("decode session response: %v", err)
	}
	_ = resp.Body.Close()
	if session.DisplayName != "Alice" || session.Role != "pentester" {
		t.Errorf("session = %+v", session)
	}
	cookies := resp.Cookies()
	if len(cookies) == 0 {
		t.Fatal("POST /auth/totp did not set a session cookie")
	}
	jar.set(cookies)

	// 3. GET /auth/session with the cookie: 200, the same identity.
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/auth/session", nil)
	jar.attach(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /auth/session: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auth/session status = %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 4. GET /auth/session with no cookie at all: 401, per requireRole's own enforcement of
	// Authenticated() with no Actor in context.
	resp, err = client.Get(srv.URL + "/auth/session")
	if err != nil {
		t.Fatalf("GET /auth/session (no cookie): %v", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /auth/session (no cookie) status = %d, want 401", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 5. DELETE /auth/session: 204.
	req, _ = http.NewRequest(http.MethodDelete, srv.URL+"/auth/session", nil)
	jar.attach(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("DELETE /auth/session: %v", err)
	}
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /auth/session status = %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 6. GET /auth/session with the now-revoked cookie: 401 again.
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/auth/session", nil)
	jar.attach(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /auth/session (after logout): %v", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /auth/session (after logout) status = %d, want 401", resp.StatusCode)
	}
	_ = resp.Body.Close()
}

func TestLoginWrongPasswordOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccount(t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword)
	authSvc := newTestAuthService(st)
	mux := newAuthTestMux(t, st, authSvc)

	body, _ := json.Marshal(loginRequest{Email: "alice@example.com", Password: "wrong"})
	req := httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Change password
// ---------------------------------------------------------------------------------------------

// mustLoginOverHTTP runs the login-then-totp handshake TestFullLoginTOTPSessionLogoutFlowOverHTTP
// already exercises step by step, and returns a jar carrying the resulting session cookie -- the
// setup every test below needs before it can reach an Authenticated() route.
func mustLoginOverHTTP(
	t *testing.T, client *http.Client, srv *httptest.Server, email, password string, secret []byte,
) *cookieJar {
	t.Helper()
	loginBody, _ := json.Marshal(loginRequest{Email: email, Password: password})
	resp, err := client.Post(srv.URL+"/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatalf("POST /auth/login: %v", err)
	}
	var loginResp loginResponse
	if err := json.NewDecoder(resp.Body).Decode(&loginResp); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	_ = resp.Body.Close()

	code := auth.GenerateTOTP(secret, time.Now())
	totpBody, _ := json.Marshal(totpRequest{ChallengeID: loginResp.ChallengeID, Code: code})
	resp, err = client.Post(srv.URL+"/auth/totp", "application/json", bytes.NewReader(totpBody))
	if err != nil {
		t.Fatalf("POST /auth/totp: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/totp status = %d", resp.StatusCode)
	}
	jar := &cookieJar{}
	jar.set(resp.Cookies())
	_ = resp.Body.Close()
	return jar
}

// TestChangePasswordOverHTTP is docs/security.md section 3.3's own requirement made end to end:
// changing the password revokes every session of the account, including the one that just made
// the change, and the new password is what a fresh login must use afterward.
func TestChangePasswordOverHTTP(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	authSvc := newTestAuthService(st)
	handler := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := &http.Client{}

	jar := mustLoginOverHTTP(t, client, srv, "alice@example.com", testPassword, secret)

	const newPassword = "a whole new correct horse"
	body, _ := json.Marshal(changePasswordRequest{CurrentPassword: testPassword, NewPassword: newPassword})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/password", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	jar.attach(req)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /auth/password: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /auth/password status = %d, want 204", resp.StatusCode)
	}

	// The very session that made the change is revoked too -- docs/security.md draws no exception
	// for it.
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/auth/session", nil)
	jar.attach(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /auth/session: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /auth/session after password change status = %d, want 401", resp.StatusCode)
	}

	// The new password works. Checked before the old-password check below: a failed login attempt
	// trips docs/security.md section 3.2's progressive lockout from the very first failure, which
	// would otherwise turn this account's next login -- the legitimate one -- into a 429 instead of
	// the 200 it deserves.
	newLoginBody, _ := json.Marshal(loginRequest{Email: "alice@example.com", Password: newPassword})
	resp, err = client.Post(srv.URL+"/auth/login", "application/json", bytes.NewReader(newLoginBody))
	if err != nil {
		t.Fatalf("POST /auth/login (new password): %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/login (new password) status = %d, want 200", resp.StatusCode)
	}

	// The old password no longer works.
	oldLoginBody, _ := json.Marshal(loginRequest{Email: "alice@example.com", Password: testPassword})
	resp, err = client.Post(srv.URL+"/auth/login", "application/json", bytes.NewReader(oldLoginBody))
	if err != nil {
		t.Fatalf("POST /auth/login (old password): %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST /auth/login (old password) status = %d, want 401", resp.StatusCode)
	}
}

func TestChangePasswordWrongCurrentPassword(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	authSvc := newTestAuthService(st)
	handler := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := &http.Client{}

	jar := mustLoginOverHTTP(t, client, srv, "alice@example.com", testPassword, secret)

	body, _ := json.Marshal(changePasswordRequest{CurrentPassword: "wrong", NewPassword: "whatever new"})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/password", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	jar.attach(req)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /auth/password: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}

	// The session survives a refused change: only a successful one revokes anything.
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/auth/session", nil)
	jar.attach(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /auth/session: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auth/session after a refused change status = %d, want 200", resp.StatusCode)
	}
}

func TestChangePasswordRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	authSvc := newTestAuthService(st)
	mux := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))

	body, _ := json.Marshal(changePasswordRequest{CurrentPassword: "x", NewPassword: "y"})
	req := httptest.NewRequest(http.MethodPost, "/auth/password", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestChangePasswordMissingFields(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	authSvc := newTestAuthService(st)
	handler := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := &http.Client{}

	jar := mustLoginOverHTTP(t, client, srv, "alice@example.com", testPassword, secret)

	body, _ := json.Marshal(changePasswordRequest{})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/password", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	jar.attach(req)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /auth/password: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", resp.StatusCode)
	}
}

// cookieJar is a minimal single-request-at-a-time cookie holder: net/http/httptest's own Client
// has no built-in jar, and pulling in net/http/cookiejar for three cookies across five requests in
// one test is more machinery than the test needs.
type cookieJar struct {
	cookies []*http.Cookie
}

func (j *cookieJar) set(cookies []*http.Cookie) {
	j.cookies = cookies
}

func (j *cookieJar) attach(req *http.Request) {
	for _, c := range j.cookies {
		req.AddCookie(c)
	}
}
