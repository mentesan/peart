// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/store"
)

// withCapturedLog points the default slog logger at buf for the duration of fn, then restores
// whatever logger was previously installed. This package's tests do not run in parallel, which is
// what makes swapping the process-global default safe here.
func withCapturedLog(t *testing.T, fn func(buf *bytes.Buffer)) {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(previous)
	fn(&buf)
}

func okHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// ---------------------------------------------------------------------------------------------
// Security headers
// ---------------------------------------------------------------------------------------------

func TestSecurityHeadersSetsExpectedHeaders(t *testing.T) {
	handler := SecurityHeaders("", false)(http.HandlerFunc(okHandler))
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
	for _, want := range []string{"object-src 'none'", "base-uri 'none'", "frame-ancestors 'none'", "form-action 'self'", "script-src 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP = %q, want it to contain %q", csp, want)
		}
	}
}

// permissionsPolicyWantFeatures is the exact set of features the portal's Permissions-Policy denies.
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
	SecurityHeaders("", false)(http.HandlerFunc(okHandler)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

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

// TestCSPHasNoUnsafeInlineOrUnsafeEval is a direct regression guard on CLAUDE.md invariant 14,
// architecture rather than configuration, whichever importMapScriptHash is passed in.
func TestCSPHasNoUnsafeInlineOrUnsafeEval(t *testing.T) {
	for _, hash := range []string{"", "'sha256-abc123'"} {
		handler := SecurityHeaders(hash, false)(http.HandlerFunc(okHandler))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		csp := rec.Header().Get("Content-Security-Policy")
		if strings.Contains(csp, "unsafe-inline") {
			t.Errorf("hash=%q: CSP contains unsafe-inline: %s", hash, csp)
		}
		if strings.Contains(csp, "unsafe-eval") {
			t.Errorf("hash=%q: CSP contains unsafe-eval: %s", hash, csp)
		}
	}
}

// TestSecurityHeadersScriptSrcExemptsOnlyTheGivenHash proves the deferred-hash design this file's
// own doc comment describes: with no hash (task 8.11's own state, before web/portal/ exists),
// script-src exempts nothing beyond 'self'; once a hash is passed, script-src carries exactly that
// exemption.
func TestSecurityHeadersScriptSrcExemptsOnlyTheGivenHash(t *testing.T) {
	handler := SecurityHeaders("", false)(http.HandlerFunc(okHandler))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	csp := rec.Header().Get("Content-Security-Policy")
	if strings.Contains(csp, "sha256") {
		t.Errorf("CSP with no hash still names one: %s", csp)
	}

	handler = SecurityHeaders("'sha256-abc123'", false)(http.HandlerFunc(okHandler))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	csp = rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self' 'sha256-abc123'") {
		t.Errorf("CSP = %q, want script-src to carry the given hash", csp)
	}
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
			handler := SecurityHeaders("", c.secureTransport)(http.HandlerFunc(okHandler))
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

// TestCSRFCookieSecureFlagMatchesTransport mirrors internal/httpapi's own regression guard for the
// same bug: the cookie's own Secure flag was hardcoded true regardless of secureTransport, which
// Safari (unlike Chrome and Firefox) refuses to store over plain http://localhost, so the very next
// state-changing request has no cookie to echo back and 403s with "missing or invalid CSRF token".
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

// TestCSRFCookieNameDiffersFromInternalSurface guards the collision this file's own doc comment on
// csrfCookieName explains: a shared-domain deployment can deliver both surfaces' CSRF cookies to
// the same request, so they must never share a name.
func TestCSRFCookieNameDiffersFromInternalSurface(t *testing.T) {
	if csrfCookieName == "peart_csrf" {
		t.Errorf("csrfCookieName = %q, want it distinct from internal/httpapi's own peart_csrf", csrfCookieName)
	}
}

// TestCSRFCookiePathIsRootNotPortal is a real regression: the CSRF cookie once carried
// Path=/portal, matching the session cookie's own convention, which made it invisible to
// document.cookie on every page web/portal actually ships (all served from the bare root, not
// under /portal) -- task 8.14's own browser test caught this as a 403 on logout. Unlike the
// session cookie, this one exists specifically for JavaScript to read back into a header, so its
// Path has to cover the pages that need to read it, not just the API paths it gets attached to.
func TestCSRFCookiePathIsRootNotPortal(t *testing.T) {
	handler := CSRF(false)(http.HandlerFunc(okHandler))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	var found bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == csrfCookieName {
			found = true
			if c.Path != "/" {
				t.Errorf("CSRF cookie Path = %q, want %q so pages served from the bare root can read it", c.Path, "/")
			}
		}
	}
	if !found {
		t.Fatal("CSRF cookie was not issued on the GET request")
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
// RequireSession
// ---------------------------------------------------------------------------------------------

func TestRequireSessionRejectsRequestWithNoCookie(t *testing.T) {
	fake := newFakeSessionStore()
	svc := newTestAuthService(t, fake)
	handler := RequireSession(svc)(http.HandlerFunc(okHandler))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/engagements", nil))

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestRequireSessionInjectsActorForValidSession(t *testing.T) {
	fake := newFakeSessionStore()
	fake.addCredential("alice@example.com", store.PortalCredential{
		UserID: "user-1", ClientID: "client-1", PasswordHash: mustHashPassword(t, "correct horse"), IsActive: true,
	})
	svc := newTestAuthService(t, fake)

	loginResult, err := svc.Login(context.Background(), "alice@example.com", "correct horse", "203.0.113.1", "test-agent", time.Now())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	var seen Actor
	var found bool
	handler := RequireSession(svc)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, found = ActorFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))

	req := requestWithPortalCookie(loginResult.Cookie)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !found {
		t.Fatal("ActorFromContext found nothing, want the Actor RequireSession resolved")
	}
	if seen.UserID != "user-1" || seen.ClientID != "client-1" {
		t.Errorf("actor = %+v, want UserID=user-1 ClientID=client-1", seen)
	}
}

func TestActorFromContextNotFoundOutsideRequireSession(t *testing.T) {
	_, found := ActorFromContext(httptest.NewRequest(http.MethodGet, "/", nil).Context())
	if found {
		t.Fatal("found an Actor on a request never routed through RequireSession")
	}
}
