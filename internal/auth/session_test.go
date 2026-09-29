// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"testing"
	"time"
)

func TestGenerateSessionTokenProducesDistinctTokens(t *testing.T) {
	a, err := GenerateSessionToken()
	if err != nil {
		t.Fatalf("generate a: %v", err)
	}
	b, err := GenerateSessionToken()
	if err != nil {
		t.Fatalf("generate b: %v", err)
	}
	if a == b {
		t.Fatal("two generated session tokens are identical, want distinct random tokens")
	}
}

func TestTokenMatchesAcceptsCorrectTokenAndRejectsWrong(t *testing.T) {
	token, err := GenerateSessionToken()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	hash := HashSessionToken(token)

	if !TokenMatches(token, hash) {
		t.Fatal("TokenMatches rejected the token that produced the hash")
	}
	other, err := GenerateSessionToken()
	if err != nil {
		t.Fatalf("generate other: %v", err)
	}
	if TokenMatches(other, hash) {
		t.Fatal("TokenMatches accepted a different token against the hash")
	}
}

func TestNewSessionSetsExpiryFromAbsoluteTimeout(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	timeouts := Timeouts{Inactivity: 10 * time.Minute, Absolute: 2 * time.Hour}

	s, token, err := NewSession("sess1", "user1", SurfaceInternal, "203.0.113.1", "test-agent", now, timeouts)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if token == "" {
		t.Fatal("NewSession returned an empty token")
	}
	if s.TokenHash != HashSessionToken(token) {
		t.Fatal("TokenHash does not match the returned token")
	}
	if !s.CreatedAt.Equal(now) || !s.LastSeenAt.Equal(now) {
		t.Fatalf("CreatedAt/LastSeenAt = %v/%v, want both %v", s.CreatedAt, s.LastSeenAt, now)
	}
	wantExpiry := now.Add(2 * time.Hour)
	if !s.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("ExpiresAt = %v, want %v", s.ExpiresAt, wantExpiry)
	}
	if s.RevokedAt != nil {
		t.Fatal("a new session already has RevokedAt set")
	}
}

func TestSessionRecordIsValidAcceptsFreshSession(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	timeouts := Timeouts{Inactivity: 30 * time.Minute, Absolute: 12 * time.Hour}
	s, _, err := NewSession("sess1", "user1", SurfaceInternal, "", "", now, timeouts)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if !s.IsValid(now.Add(time.Minute), timeouts) {
		t.Fatal("a fresh session used a minute later is not valid, want valid")
	}
}

func TestSessionRecordIsValidRejectsRevoked(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	timeouts := Timeouts{Inactivity: 30 * time.Minute, Absolute: 12 * time.Hour}
	s, _, err := NewSession("sess1", "user1", SurfaceInternal, "", "", now, timeouts)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	revokedAt := now.Add(time.Minute)
	s.RevokedAt = &revokedAt

	if s.IsValid(now.Add(2*time.Minute), timeouts) {
		t.Fatal("a revoked session is valid, want invalid")
	}
}

func TestSessionRecordIsValidRejectsPastAbsoluteExpiry(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	timeouts := Timeouts{Inactivity: 24 * time.Hour, Absolute: time.Hour}
	s, _, err := NewSession("sess1", "user1", SurfaceInternal, "", "", now, timeouts)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	// Touched constantly, so inactivity alone would never expire it, but the absolute ceiling
	// still applies.
	s.LastSeenAt = now.Add(59 * time.Minute)

	if s.IsValid(now.Add(61*time.Minute), timeouts) {
		t.Fatal("a session past its absolute timeout is valid despite constant activity, want invalid")
	}
}

func TestSessionRecordIsValidRejectsIdleTooLong(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	timeouts := Timeouts{Inactivity: 15 * time.Minute, Absolute: 24 * time.Hour}
	s, _, err := NewSession("sess1", "user1", SurfaceInternal, "", "", now, timeouts)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	if s.IsValid(now.Add(16*time.Minute), timeouts) {
		t.Fatal("a session idle past the inactivity timeout is valid, want invalid")
	}
}

func TestRotateProducesFreshIDAndTokenPreservingUserSurfaceAndClientInfo(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	timeouts := Timeouts{Inactivity: 30 * time.Minute, Absolute: 12 * time.Hour}
	old, oldToken, err := NewSession("sess-old", "user1", SurfacePortal, "203.0.113.1", "test-agent", now, timeouts)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	rotationTime := now.Add(5 * time.Minute)
	next, newToken, err := Rotate(old, "sess-new", rotationTime, timeouts)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}

	if next.ID == old.ID {
		t.Fatal("Rotate did not change the session id")
	}
	if newToken == oldToken {
		t.Fatal("Rotate did not generate a fresh token")
	}
	if next.TokenHash == old.TokenHash {
		t.Fatal("Rotate produced the same token hash as the old session")
	}
	if next.UserID != old.UserID {
		t.Errorf("UserID = %q, want %q", next.UserID, old.UserID)
	}
	if next.Surface != old.Surface {
		t.Errorf("Surface = %q, want %q", next.Surface, old.Surface)
	}
	if next.IP != old.IP || next.UserAgent != old.UserAgent {
		t.Errorf("IP/UserAgent = %q/%q, want %q/%q", next.IP, next.UserAgent, old.IP, old.UserAgent)
	}
	if !next.CreatedAt.Equal(rotationTime) {
		t.Errorf("CreatedAt = %v, want %v", next.CreatedAt, rotationTime)
	}
}

func TestRevokeAllRevokesOnlyActiveSessionsAndPreservesExistingRevokedAt(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	original := now.Add(-time.Hour)
	sessions := []SessionRecord{
		{ID: "a", RevokedAt: nil},
		{ID: "b", RevokedAt: &original},
	}

	out := RevokeAll(sessions, now)

	if out[0].RevokedAt == nil {
		t.Fatal("active session was not revoked")
	}
	if !out[0].RevokedAt.Equal(now) {
		t.Errorf("newly revoked session RevokedAt = %v, want %v", out[0].RevokedAt, now)
	}
	if out[1].RevokedAt == nil || !out[1].RevokedAt.Equal(original) {
		t.Errorf("already-revoked session RevokedAt = %v, want unchanged %v", out[1].RevokedAt, original)
	}
	// The input slice's own entries are untouched; RevokeAll returns a new slice.
	if sessions[0].RevokedAt != nil {
		t.Error("RevokeAll mutated the input slice's active session in place")
	}
}

// TestNewSessionCookieSecureFlagMatchesTransport is the regression guard for a real bug: Secure
// was hardcoded true regardless of secureTransport, which Chrome and Firefox tolerate on
// http://localhost (both grant it the same "potentially trustworthy" exception a real TLS origin
// gets) but Safari does not -- it silently drops a Secure cookie set over plain HTTP, so a
// plain-HTTP local deployment (config.yaml's own tls: false) never actually established a session
// in Safari at all, no matter how many times sign-in appeared to succeed server side.
func TestNewSessionCookieSecureFlagMatchesTransport(t *testing.T) {
	cases := []struct {
		name            string
		secureTransport bool
	}{
		{"plain HTTP", false},
		{"TLS or TLS-terminating proxy", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cookie := NewSessionCookie(SurfaceInternal, "token-value", time.Now().Add(time.Hour), c.secureTransport)
			if cookie.Secure != c.secureTransport {
				t.Errorf("cookie Secure = %v, want %v (secureTransport)", cookie.Secure, c.secureTransport)
			}
		})
	}
}

func TestCookieNameAndPathDifferPerSurface(t *testing.T) {
	if CookieName(SurfaceInternal) == CookieName(SurfacePortal) {
		t.Fatal("internal and portal surfaces share a cookie name, want distinct names")
	}
	if CookiePath(SurfaceInternal) == CookiePath(SurfacePortal) {
		t.Fatal("internal and portal surfaces share a cookie path, want distinct paths")
	}
}

// TestSessionTokenFromRequestReadsOnlyItsOwnSurfaceCookie is the realistic case ADR 0007's
// deployment produces: two ports on what can be the same domain, so a browser sends both surfaces'
// cookies together (port is not part of RFC 6265 cookie scoping, so Path scoping alone would not
// separate them if both used the same path). What has to hold regardless is that a handler reading
// its own surface's cookie by name never sees the other one's value, even when both are present on
// the same request.
func TestSessionTokenFromRequestReadsOnlyItsOwnSurfaceCookie(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://peart.example.com/api/v1/engagements", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.AddCookie(NewSessionCookie(SurfaceInternal, "internal-token-value", time.Now().Add(time.Hour), true))
	req.AddCookie(NewSessionCookie(SurfacePortal, "portal-token-value", time.Now().Add(time.Hour), true))

	internalToken, err := SessionTokenFromRequest(req, SurfaceInternal)
	if err != nil {
		t.Fatalf("read internal token: %v", err)
	}
	if internalToken != "internal-token-value" {
		t.Errorf("internal token = %q, want %q", internalToken, "internal-token-value")
	}

	portalToken, err := SessionTokenFromRequest(req, SurfacePortal)
	if err != nil {
		t.Fatalf("read portal token: %v", err)
	}
	if portalToken != "portal-token-value" {
		t.Errorf("portal token = %q, want %q", portalToken, "portal-token-value")
	}
}

func TestSessionTokenFromRequestErrorsWithoutCookie(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://peart.example.com/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if _, err := SessionTokenFromRequest(req, SurfaceInternal); err != ErrNoSessionCookie {
		t.Fatalf("err = %v, want ErrNoSessionCookie", err)
	}
}

// TestPortalCookieNotSentToInternalPathThroughRealCookieJar exercises Go's own net/http/cookiejar,
// a real RFC 6265 implementation, instead of hand checking string fields: it proves that in a
// shared-origin deployment where the two surfaces are split by path prefix (a reverse proxy
// fronting both, matching api/openapi-portal.yaml's own "/portal/..." convention), a browser's
// cookie jar itself withholds the portal's cookie from a request under the internal path, driven
// entirely by CookiePath's distinct values -- not by any logic this package would need to get
// right on every request.
func TestPortalCookieNotSentToInternalPathThroughRealCookieJar(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("new cookiejar: %v", err)
	}

	origin, err := url.Parse("https://peart.example.com/")
	if err != nil {
		t.Fatalf("parse origin: %v", err)
	}
	expires := time.Now().Add(time.Hour)
	jar.SetCookies(origin, []*http.Cookie{
		NewSessionCookie(SurfaceInternal, "internal-token-value", expires, true),
		NewSessionCookie(SurfacePortal, "portal-token-value", expires, true),
	})

	internalURL, err := url.Parse("https://peart.example.com/api/v1/engagements")
	if err != nil {
		t.Fatalf("parse internal url: %v", err)
	}
	sentToInternal := jar.Cookies(internalURL)
	for _, c := range sentToInternal {
		if c.Name == CookieName(SurfacePortal) {
			t.Fatalf("the real cookiejar attached the portal cookie to a request under the internal path: %v", sentToInternal)
		}
	}
	if !containsCookieNamed(sentToInternal, CookieName(SurfaceInternal)) {
		t.Fatalf("the internal cookie itself was not sent to its own path: %v", sentToInternal)
	}

	portalURL, err := url.Parse("https://peart.example.com/portal/dashboard")
	if err != nil {
		t.Fatalf("parse portal url: %v", err)
	}
	sentToPortal := jar.Cookies(portalURL)
	if !containsCookieNamed(sentToPortal, CookieName(SurfacePortal)) {
		t.Fatalf("the portal cookie was not sent to its own path: %v", sentToPortal)
	}
}

func containsCookieNamed(cookies []*http.Cookie, name string) bool {
	for _, c := range cookies {
		if c.Name == name {
			return true
		}
	}
	return false
}
