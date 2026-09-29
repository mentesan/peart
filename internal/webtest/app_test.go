// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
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
	if err := chromedp.Run(ctx,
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

// TestAppServesShellWithoutCSPViolations drives the real App-served shell -- not a fake mux -- through
// Watcher, proving App's own SecurityHeaders wiring produces a CSP the existing pages already satisfy.
func TestAppServesShellWithoutCSPViolations(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitReady("body"),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	watcher.Assert(t)
}
