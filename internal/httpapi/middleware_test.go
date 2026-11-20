// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/domain"
)

func okHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// ---------------------------------------------------------------------------------------------
// Security headers
// ---------------------------------------------------------------------------------------------

func TestSecurityHeadersSetsExpectedHeaders(t *testing.T) {
	handler := SecurityHeaders(false)(http.HandlerFunc(okHandler))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	h := rec.Header()
	if h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", h.Get("X-Content-Type-Options"))
	}
	if h.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("Referrer-Policy = %q, want no-referrer", h.Get("Referrer-Policy"))
	}
	csp := h.Get("Content-Security-Policy")
	for _, want := range []string{"object-src 'none'", "base-uri 'none'", "frame-ancestors 'none'", "form-action 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP = %q, want it to contain %q", csp, want)
		}
	}
}

// TestCSPHasNoUnsafeInlineOrUnsafeEval is a direct regression guard on the property the task calls
// out as the one most likely to be violated for convenience later: docs/security.md section 11
// treats this as architecture, not configuration, and this test is what makes a slip show up here
// instead of only in a manual review during phase 8.
func TestCSPHasNoUnsafeInlineOrUnsafeEval(t *testing.T) {
	if strings.Contains(cspHeaderValue, "unsafe-inline") {
		t.Error("CSP contains unsafe-inline")
	}
	if strings.Contains(cspHeaderValue, "unsafe-eval") {
		t.Error("CSP contains unsafe-eval")
	}
}

// permissionsPolicyWantFeatures is the exact set of features this API's Permissions-Policy denies.
// The test below reads the header off a real response and compares it against this list in both
// directions, so adding or removing a feature stops being a header nobody checks and becomes a
// visible decision in this file's diff. Before task
// THE-POLICY-DOES-NOT-NAME-A-FEATURE-THE-BROWSER-DROPPED the only assertion was that the header was
// not empty, which is how it kept naming a feature the browser had dropped.
var permissionsPolicyWantFeatures = []string{"camera", "geolocation", "microphone", "payment", "usb"}

// TestPermissionsPolicyDeniesExactlyTheExpectedFeatures fails in both directions: a feature dropped
// from the header is named as removed, a feature added is named as unexpected.
func TestPermissionsPolicyDeniesExactlyTheExpectedFeatures(t *testing.T) {
	rec := httptest.NewRecorder()
	SecurityHeaders(false)(http.HandlerFunc(okHandler)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	got := parsePermissionsPolicy(t, rec.Header().Get("Permissions-Policy"))
	want := make(map[string]bool, len(permissionsPolicyWantFeatures))
	for _, feature := range permissionsPolicyWantFeatures {
		want[feature] = true
	}
	for feature := range got {
		if !want[feature] {
			t.Errorf("Permissions-Policy denies %q, which this test does not expect: a feature was added",
				feature)
		}
	}
	for feature := range want {
		if !got[feature] {
			t.Errorf("Permissions-Policy no longer denies %q: a feature was removed", feature)
		}
	}
}

// parsePermissionsPolicy returns the set of features header denies outright, failing t for an entry
// whose allowlist is not empty. "camera=()" denies the feature to everyone; "camera=(self)" would
// still permit it to this origin, and a check that read only the names could not tell those apart.
func parsePermissionsPolicy(t *testing.T, header string) map[string]bool {
	t.Helper()
	if header == "" {
		t.Fatal("Permissions-Policy is empty")
	}
	denied := make(map[string]bool)
	for _, entry := range strings.Split(header, ",") {
		entry = strings.TrimSpace(entry)
		name, allowlist, ok := strings.Cut(entry, "=")
		if !ok {
			t.Errorf("Permissions-Policy entry %q has no allowlist", entry)
			continue
		}
		if allowlist != "()" {
			t.Errorf("Permissions-Policy entry %q does not deny %s outright", entry, name)
			continue
		}
		denied[name] = true
	}
	return denied
}

func TestSecurityHeadersSendsHSTSOnlyOverSecureTransport(t *testing.T) {
	cases := []struct {
		name            string
		secureTransport bool
		wantHSTS        bool
	}{
		{"plain HTTP", false, false},
		{"TLS or TLS-terminating proxy", true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			handler := SecurityHeaders(c.secureTransport)(http.HandlerFunc(okHandler))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

			got := rec.Header().Get("Strict-Transport-Security") != ""
			if got != c.wantHSTS {
				t.Errorf("HSTS present = %v, want %v", got, c.wantHSTS)
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------
// CSRF
// ---------------------------------------------------------------------------------------------

func TestCSRFAllowsSafeMethodWithoutToken(t *testing.T) {
	handler := CSRF(false)(http.HandlerFunc(okHandler))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

// TestCSRFCookieSecureFlagMatchesTransport is the regression guard for a real bug: the cookie's own
// Secure flag was hardcoded true regardless of secureTransport, which Chrome and Firefox tolerate
// on http://localhost (both grant it the same "potentially trustworthy" exception a real TLS origin
// gets) but Safari does not -- it silently drops a Secure cookie set over plain HTTP, so the very
// next state-changing request (sign-in itself) has no cookie to echo back and 403s with "missing or
// invalid CSRF token". SecurityHeaders already takes this same parameter for HSTS; CSRF's own
// cookie needed the identical treatment.
func TestCSRFCookieSecureFlagMatchesTransport(t *testing.T) {
	cases := []struct {
		name            string
		secureTransport bool
	}{
		{"plain HTTP", false},
		{"TLS or TLS-terminating proxy", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			handler := CSRF(c.secureTransport)(http.HandlerFunc(okHandler))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

			var found bool
			for _, cookie := range rec.Result().Cookies() {
				if cookie.Name != csrfCookieName {
					continue
				}
				found = true
				if cookie.Secure != c.secureTransport {
					t.Errorf("cookie Secure = %v, want %v (secureTransport)", cookie.Secure, c.secureTransport)
				}
			}
			if !found {
				t.Fatal("CSRF cookie was not issued")
			}
		})
	}
}

func TestCSRFRejectsStateChangingRequestWithoutToken(t *testing.T) {
	handler := CSRF(false)(http.HandlerFunc(okHandler))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestCSRFRejectsMismatchedHeaderAndCookie(t *testing.T) {
	handler := CSRF(false)(http.HandlerFunc(okHandler))
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "cookie-value"})
	req.Header.Set(csrfHeaderName, "a-different-value")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestCSRFAcceptsStateChangingRequestWithMatchingTokenIssuedByAnEarlierRequest(t *testing.T) {
	handler := CSRF(false)(http.HandlerFunc(okHandler))

	// A GET establishes the CSRF cookie, the same way a page load would.
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/", nil))
	var token string
	for _, c := range getRec.Result().Cookies() {
		if c.Name == csrfCookieName {
			token = c.Value
		}
	}
	if token == "" {
		t.Fatal("CSRF cookie was not issued on the GET request")
	}

	postReq := httptest.NewRequest(http.MethodPost, "/", nil)
	postReq.AddCookie(&http.Cookie{Name: csrfCookieName, Value: token})
	postReq.Header.Set(csrfHeaderName, token)

	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, postReq)

	if postRec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", postRec.Code)
	}
}

// TestCSRFRefusesAStateChangingRequestCarryingOnlyAnAuthorizationHeader is the judgement on the
// defect task THE-BYPASS-GOES-WITH-THE-FEATURE-THAT-NEVER-CAME removed. The middleware used to
// skip its whole check on the Bearer prefix, for an API token authentication that no code in this
// repository ever implemented, which made the header a switch rather than a credential. The table
// varies the shape of the header because the old branch matched a prefix and nothing else: a value
// nobody issued, a value that is only the scheme word, and a lowercase spelling all have to be
// treated as what they are, which is an ordinary request with no CSRF token.
func TestCSRFRefusesAStateChangingRequestCarryingOnlyAnAuthorizationHeader(t *testing.T) {
	cases := []struct {
		name          string
		authorization string
	}{
		{"a token nobody issued", "Bearer some-api-token"},
		{"the scheme word and nothing after it", "Bearer "},
		{"a lowercase scheme", "bearer some-api-token"},
		{"another scheme entirely", "Basic dXNlcjpwYXNz"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := CSRF(false)(http.HandlerFunc(okHandler))
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			req.Header.Set("Authorization", tc.authorization)

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 for a state-changing request with no CSRF token", rec.Code)
			}
		})
	}
}

// TestCSRFAcceptsAStateChangingRequestWithAMatchingTokenWithAndWithoutAnAuthorizationHeader is the
// opposite side of the test above, and it is what keeps the removal from being a blanket refusal:
// the header is now neither a pass nor a penalty. Both subtests send the same valid double-submit
// pair; only the presence of the header differs.
func TestCSRFAcceptsAStateChangingRequestWithAMatchingTokenWithAndWithoutAnAuthorizationHeader(t *testing.T) {
	for _, tc := range []struct {
		name          string
		authorization string
	}{
		{"without an Authorization header", ""},
		{"with an Authorization header", "Bearer some-api-token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := CSRF(false)(http.HandlerFunc(okHandler))

			getRec := httptest.NewRecorder()
			handler.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/", nil))
			var token string
			for _, c := range getRec.Result().Cookies() {
				if c.Name == csrfCookieName {
					token = c.Value
				}
			}
			if token == "" {
				t.Fatal("CSRF cookie was not issued on the GET request")
			}

			req := httptest.NewRequest(http.MethodPost, "/", nil)
			req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: token})
			req.Header.Set(csrfHeaderName, token)
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 for a matching CSRF token", rec.Code)
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------
// Rate limiting
// ---------------------------------------------------------------------------------------------

func TestRateLimiterAllowsUpToLimitThenRejects(t *testing.T) {
	rl := NewRateLimiter(3, time.Minute)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	for i := 0; i < 3; i++ {
		if !rl.Allow("k1", now) {
			t.Fatalf("request %d was refused, want allowed within the limit", i+1)
		}
	}
	if rl.Allow("k1", now) {
		t.Fatal("the 4th request within the window was allowed, want refused")
	}
}

func TestRateLimiterTracksKeysIndependently(t *testing.T) {
	rl := NewRateLimiter(1, time.Minute)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	if !rl.Allow("k1", now) {
		t.Fatal("first request for k1 was refused")
	}
	if !rl.Allow("k2", now) {
		t.Fatal("first request for a different key k2 was refused because of k1's usage")
	}
	if rl.Allow("k1", now) {
		t.Fatal("second request for k1 was allowed, want refused")
	}
}

func TestRateLimiterResetsAfterWindow(t *testing.T) {
	rl := NewRateLimiter(1, time.Minute)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	if !rl.Allow("k1", now) {
		t.Fatal("first request was refused")
	}
	if rl.Allow("k1", now.Add(30*time.Second)) {
		t.Fatal("second request within the same window was allowed, want refused")
	}
	if !rl.Allow("k1", now.Add(61*time.Second)) {
		t.Fatal("request after the window rolled over was refused, want allowed")
	}
}

func TestRateLimiterMiddlewareReturns429(t *testing.T) {
	rl := NewRateLimiter(0, time.Minute)
	handler := rl.Middleware(http.HandlerFunc(okHandler))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.5:12345"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Access log
// ---------------------------------------------------------------------------------------------

func TestAccessLogRecordsMethodPathAndStatusButNeverQueryOrBody(t *testing.T) {
	handler := AccessLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))

	withCapturedLog(t, func(buf *bytes.Buffer) {
		req := httptest.NewRequest(http.MethodPost, "/engagements?secret_token=abc123", strings.NewReader("classified finding content"))
		req.RemoteAddr = "203.0.113.7:9999"
		handler.ServeHTTP(httptest.NewRecorder(), req)

		logged := buf.String()
		for _, want := range []string{"POST", "/engagements", "418", "203.0.113.7"} {
			if !strings.Contains(logged, want) {
				t.Errorf("log output does not contain %q: %s", want, logged)
			}
		}
		if strings.Contains(logged, "secret_token") || strings.Contains(logged, "abc123") {
			t.Errorf("log output contains the query string: %s", logged)
		}
		if strings.Contains(logged, "classified finding content") {
			t.Errorf("log output contains the request body: %s", logged)
		}
	})
}

// ---------------------------------------------------------------------------------------------
// Panic recovery
// ---------------------------------------------------------------------------------------------

// TestRecoverReturnsGenericProblemAndLogsStackWithoutLeakingIt mirrors problem_test.go's
// TestInternalErrorNeverLeaksTheOriginalErrorText for the panic path specifically: the task's own
// framing, "devolve erro genérico e registra o rastreamento no log, sem vazá-lo na resposta."
func TestRecoverReturnsGenericProblemAndLogsStackWithoutLeakingIt(t *testing.T) {
	const secretPanicDetail = "panic-with-a-very-specific-internal-marker-9f3c"
	panicking := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(secretPanicDetail)
	})
	handler := Recover(panicking)

	var rec *httptest.ResponseRecorder
	withCapturedLog(t, func(buf *bytes.Buffer) {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

		logged := buf.String()
		if !strings.Contains(logged, secretPanicDetail) {
			t.Errorf("log output does not contain the panic value: %s", logged)
		}
		if !strings.Contains(logged, "goroutine") {
			t.Errorf("log output does not look like it contains a stack trace: %s", logged)
		}
	})

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, secretPanicDetail) {
		t.Fatalf("response body leaks the panic value: %s", body)
	}
	if strings.Contains(body, "goroutine") {
		t.Fatalf("response body leaks a stack trace: %s", body)
	}
}

func TestRecoverDoesNothingWhenHandlerDoesNotPanic(t *testing.T) {
	handler := Recover(http.HandlerFunc(okHandler))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Chain
// ---------------------------------------------------------------------------------------------

func TestChainAppliesMiddlewareOutermostFirst(t *testing.T) {
	var order []string
	mark := func(name string) Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, name)
				next.ServeHTTP(w, r)
			})
		}
	}

	handler := Chain(mark("outer"), mark("middle"), mark("inner"))(http.HandlerFunc(okHandler))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	want := []string{"outer", "middle", "inner"}
	if len(order) != len(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order = %v, want %v", order, want)
		}
	}
}

// TestChainRecoverCatchesPanicFromInnerMiddleware confirms Recover, placed outermost as this
// package's own doc comment recommends, catches a panic raised by another middleware in the chain,
// not only one raised by the final handler.
func TestChainRecoverCatchesPanicFromInnerMiddleware(t *testing.T) {
	panickingMiddleware := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			panic("boom from a middleware, not the handler")
		})
	}

	handler := Chain(Recover, panickingMiddleware)(http.HandlerFunc(okHandler))

	withCapturedLog(t, func(*bytes.Buffer) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
	})
}

// ---------------------------------------------------------------------------------------------
// Session
// ---------------------------------------------------------------------------------------------

// echoActorHandler writes "actor" if SessionActor attached one to the request context, "none"
// otherwise -- enough for these tests to observe what the middleware did without a real route.
func echoActorHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := ActorFromContext(r.Context()); ok {
		_, _ = w.Write([]byte("actor"))
		return
	}
	_, _ = w.Write([]byte("none"))
}

func TestSessionActorAttachesActorForAValidSessionCookie(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	authSvc := newTestAuthService(st)
	now := time.Now()

	login, err := authSvc.Login(t.Context(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	code := auth.GenerateTOTP(secret, now)
	result, err := authSvc.CompleteTOTP(t.Context(), login.ChallengeID, code, "", "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("CompleteTOTP: %v", err)
	}

	handler := SessionActor(authSvc)(http.HandlerFunc(echoActorHandler))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(result.Cookie)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Body.String() != "actor" {
		t.Errorf("body = %q, want %q", rec.Body.String(), "actor")
	}
}

// TestSessionActorPassesThroughSilentlyWithNoValidSession is the middleware's own core contract:
// it never itself refuses a request, whatever the reason a session did not resolve -- no cookie,
// an unknown token, or one belonging to the wrong surface. requireRole (actor.go), reached later in
// the chain a real route builds, is what turns the absence into a 401 for a route that needed one.
func TestSessionActorPassesThroughSilentlyWithNoValidSession(t *testing.T) {
	st := newTestStore(t)
	authSvc := newTestAuthService(st)
	handler := SessionActor(authSvc)(http.HandlerFunc(echoActorHandler))

	tests := []struct {
		name   string
		cookie *http.Cookie
	}{
		{"no cookie at all", nil},
		{"unknown token", &http.Cookie{Name: "peart_session", Value: "not-a-real-token"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.cookie != nil {
				req.AddCookie(tt.cookie)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (SessionActor itself never refuses)", rec.Code)
			}
			if rec.Body.String() != "none" {
				t.Errorf("body = %q, want %q", rec.Body.String(), "none")
			}
		})
	}
}

// TestSessionActorIntegratesWithRequireRole is the end-to-end proof: a route declared
// Authenticated(), reached with no session, is refused by requireRole precisely because
// SessionActor left no Actor in context -- the two are designed to compose, not tested only in
// isolation from each other.
func TestSessionActorIntegratesWithRequireRole(t *testing.T) {
	st := newTestStore(t)
	authSvc := newTestAuthService(st)

	r := NewRouter()
	r.HandleFunc("GET /whoami", Authenticated(), func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := requireRole(r); !ok {
			WriteProblem(w, Unauthorized("authentication required"))
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	handler := SessionActor(authSvc)(mux)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/whoami", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 with no session", rec.Code)
	}
}
