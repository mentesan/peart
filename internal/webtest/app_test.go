// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestAppSessionBridgeAuthenticatesAdminRequest proves the hard, non-browser half of App's wiring
// without paying for a Chrome launch: a plain net/http request carrying the admin demo cookie reaches
// a route that requires authentication (docs/security.md section 3.4 scopes it further to engagement
// membership, which an admin bypasses) through the real /api/v1 prefix stripping, the real
// httpapi.Router, and sessionBridge resolving that cookie back to the same Actor App issued the
// session for.
func TestAppSessionBridgeAuthenticatesAdminRequest(t *testing.T) {
	app := New(t)

	req, err := http.NewRequest(http.MethodGet, app.BaseURL()+"/api/v1/engagements/"+app.Demo.EngagementID, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.AddCookie(app.Demo.Admin.Cookie)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET engagement: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET engagement: status = %d, want 200; body: %s", resp.StatusCode, body)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if !strings.Contains(string(body), app.Demo.EngagementID) {
		t.Errorf("response does not contain the engagement id %q: %s", app.Demo.EngagementID, body)
	}
}

// TestAppSessionBridgeRejectsRequestWithNoCookie is the negation-by-default half (CLAUDE.md invariant
// 2): the same route, with no session cookie at all, must refuse rather than silently answer as some
// default identity.
func TestAppSessionBridgeRejectsRequestWithNoCookie(t *testing.T) {
	app := New(t)

	resp, err := http.Get(app.BaseURL() + "/api/v1/engagements/" + app.Demo.EngagementID)
	if err != nil {
		t.Fatalf("GET engagement: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d (Unauthorized) for a request with no session cookie", resp.StatusCode, http.StatusUnauthorized)
	}
}

// TestAppLoginAsAuthenticatesRealBrowserRequest is the browser half TestAppSessionBridge* above
// deliberately skips paying for: LoginAs's CDP-injected cookie really does authenticate a request a
// browser sends, not only one net/http constructs by hand. Navigating straight to a JSON API URL and
// reading document.body.textContent (a bare JSON response renders as text) is the simplest browser
// action that proves this without needing any page to exist yet that calls web/js/api.js.
func TestAppLoginAsAuthenticatesRealBrowserRequest(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var body string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/api/v1/engagements/"+app.Demo.EngagementID),
		chromedp.Text("body", &body, chromedp.NodeVisible),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(body, app.Demo.EngagementID) {
		t.Errorf("page body does not contain the engagement id %q: %s", app.Demo.EngagementID, body)
	}
	// A bare JSON response is not HTML: this is the one case in this codebase where the browser
	// itself, not this page, decides what to render, so it is not held to CLAUDE.md invariant 14.
	watcher.Assert(t)
}

// TestAuthenticatedShellHasNoCSPViolations drives the real App-served shell -- not a fake mux --
// through Watcher, proving App's own SecurityHeaders wiring produces a CSP the portfolio already
// satisfies.
//
// It signs in first, and that is the whole point of the change that renamed it. Without a session the
// root is not the shell: header-identity.js reads GET /auth/session, finds none, and sends the
// browser to /login.html. Waiting for the body then settles on whichever document won the race, so
// the Watcher measured the shell, the login page, or the two in sequence, depending on the clock --
// with nothing saying which. A CSP the shell violated and the login page did not would have slipped
// through in whatever proportion the race fell the wrong way (task
// A-PAGE-ABOUT-TO-REDIRECT-ANSWERS-NOTHING).
//
// Signed in, the root is terminal, and the page this asserts about is the one the name promises. The
// login page's own CSP is watched by TestLoginPageRespectsPrefersColorScheme and
// TestTextareaSizeSettingIsAppliedOnLogin, both of which navigate to it and carry a Watcher.
//
// WaitVisible on the portfolio's own grid, not WaitReady("body"): a body exists on the way to
// anywhere, and this has to be the shell rendered, not a document that happens to have a body.
func TestAuthenticatedShellHasNoCSPViolations(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var at string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		chromedp.Location(&at),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	// The subject is named, so it is also checked: a test that asserts about "the shell" has to know
	// it is looking at the shell.
	if !strings.HasSuffix(at, "/") {
		t.Fatalf("the page under the watcher is %q, not the root shell this test is named for", at)
	}

	watcher.Assert(t)
}
