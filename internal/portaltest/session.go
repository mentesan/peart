// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/webtest"
)

// csrfCookieName mirrors internal/portal/middleware.go's own constant: the double-submit cookie
// login itself, a state-changing POST, still has to carry even though the route is Public().
const csrfCookieName = "peart_portal_csrf"
const csrfHeaderName = "X-CSRF-Token"

// LoginCookie logs email/password in through a real HTTP round trip against a.Server -- the same
// two requests a browser makes: a safe GET first, to receive the CSRF cookie CSRF middleware only
// issues on a safe method, then the POST itself echoing it back as a header, exactly the protocol
// internal/portal/middleware.go's own CSRF function implements. It returns the session cookie the
// server set, ready for LoginAs to install into a browser via CDP.
func (a *App) LoginCookie(t *testing.T, email, password string) *http.Cookie {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("portaltest: new cookie jar: %v", err)
	}
	client := &http.Client{Jar: jar}

	getResp, err := client.Get(a.Server.URL + apiPrefix + "/healthz")
	if err != nil {
		t.Fatalf("portaltest: GET healthz for CSRF cookie: %v", err)
	}
	_ = getResp.Body.Close()

	var csrfToken string
	for _, c := range jar.Cookies(getResp.Request.URL) {
		if c.Name == csrfCookieName {
			csrfToken = c.Value
		}
	}
	if csrfToken == "" {
		t.Fatal("portaltest: no CSRF cookie was issued by the GET request")
	}

	body, err := json.Marshal(map[string]string{"email": email, "password": password})
	if err != nil {
		t.Fatalf("portaltest: marshal login body: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, a.Server.URL+apiPrefix+"/auth/login", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("portaltest: build login request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfHeaderName, csrfToken)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("portaltest: POST login: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("portaltest: login status = %d, want 200", resp.StatusCode)
	}

	for _, c := range resp.Cookies() {
		if c.Name == auth.CookieName(auth.SurfacePortal) {
			return c
		}
	}
	t.Fatal("portaltest: login response did not set the portal session cookie")
	return nil
}

// LoginAs returns a chromedp action that installs cookie into the browser for baseURL's origin via
// the DevTools protocol, so a subsequent chromedp.Navigate to that origin arrives already
// authenticated -- the same technique internal/webtest.LoginAs uses for the internal surface,
// rewritten here to take a *http.Cookie directly rather than a DemoUser, since this package's own
// session comes from a real login response (LoginCookie), not a cookie issued by bypassing the
// login flow entirely the way the internal surface's own session-to-Actor gap still requires.
func LoginAs(baseURL string, cookie *http.Cookie) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		expires := cdp.TimeSinceEpoch(cookie.Expires)
		return network.SetCookie(cookie.Name, cookie.Value).
			WithURL(baseURL).
			WithPath(cookie.Path).
			WithHTTPOnly(cookie.HttpOnly).
			WithSecure(cookie.Secure).
			WithSameSite(network.CookieSameSiteLax).
			WithExpires(&expires).
			Do(ctx)
	})
}

// LoginViaUI returns chromedp actions that drive the real /login.html form -- email, password,
// submit -- and wait for the redirect to "/" that a successful, non-TOTP login produces. This is
// the one path a test should use to prove the login page itself works; every other test uses
// LoginAs, which skips the form entirely.
func LoginViaUI(baseURL, email, password string) chromedp.Action {
	return chromedp.Tasks{
		chromedp.Navigate(baseURL + "/login.html"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="email"]`, email, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="password"]`, password, chromedp.ByQuery),
		webtest.ClickWhenStill(`button[type="submit"]`),
		chromedp.WaitVisible(`peart-engagement-list`, chromedp.ByQuery),
	}
}

// CompleteTotpLoginViaUI drives /login.html through both steps: credentials, then the TOTP code
// generated fresh from secret at submit time (RFC 6238 codes are time based, so this cannot be
// precomputed by a fixture the way a password can).
func CompleteTotpLoginViaUI(baseURL, email, password string, secret []byte) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		tasks := chromedp.Tasks{
			chromedp.Navigate(baseURL + "/login.html"),
			chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
			chromedp.SendKeys(`input[name="email"]`, email, chromedp.ByQuery),
			chromedp.SendKeys(`input[name="password"]`, password, chromedp.ByQuery),
			webtest.ClickWhenStill(`button[type="submit"]`),
			chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
			chromedp.SendKeys(`input[name="code"]`, auth.GenerateTOTP(secret, time.Now()), chromedp.ByQuery),
			webtest.ClickWhenStill(`button[type="submit"]`),
			chromedp.WaitVisible(`peart-engagement-list`, chromedp.ByQuery),
		}
		return tasks.Do(ctx)
	})
}
