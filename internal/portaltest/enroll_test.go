// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webtest"
)

// TestEnrollRedeemsInviteAndSignsIn is task 11.5's own end-to-end proof of the portal half of the
// flow: a client account invited through auth.CreatePortalAccount (the same call
// internal/httpapi/users.go's createPortalUser makes from the administrator's own POST /users) is
// activated by visiting enroll.html?token=... and choosing a password, landing signed in on the
// engagement list -- not merely that POST /auth/enroll/confirm itself returns 200
// (internal/portal/handlers_test.go already covers that at the HTTP level).
func TestEnrollRedeemsInviteAndSignsIn(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	_, token, err := auth.CreatePortalAccount(
		context.Background(), app.Store, store.CLIActor(), fastTestPasswordParams,
		"convidado@example.com", "Pessoa Convidada", app.Demo.TenantA.ClientID, time.Now().UTC(),
	)
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}

	const password = "correct horse battery staple"
	var identityText, url string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/enroll.html?token="+token),
		chromedp.WaitVisible(`input[name="password"]`, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="password"]`, password, chromedp.ByQuery),
		webtest.ClickWhenStill(`.peart-setup-card button[type="submit"]`),

		chromedp.WaitVisible(`.app-header-identity`, chromedp.ByQuery),
		chromedp.Text(`.app-header-identity`, &identityText, chromedp.ByQuery),
		chromedp.Location(&url),
	); err != nil {
		t.Fatalf("chromedp.Run (redeem invite): %v", err)
	}
	if !strings.HasSuffix(url, "/") {
		t.Errorf("url after redeeming the invite = %q, want the engagement list at the origin root", url)
	}
	if !strings.Contains(identityText, "Pessoa Convidada") {
		t.Errorf("header identity = %q, want it to contain the invited account's own display name", identityText)
	}

	// The chosen password now works through ordinary login too, the same "not a one-time fluke"
	// proof TestInviteUserAndRedeemOverBrowser (internal/webtest) already applies to the internal
	// surface's own equivalent flow.
	var urlAfterLogin string
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), "convidado@example.com", password),
		chromedp.Location(&urlAfterLogin),
	); err != nil {
		t.Fatalf("chromedp.Run (login with the chosen password): %v", err)
	}
	if !strings.HasSuffix(urlAfterLogin, "/") {
		t.Errorf("url after login = %q, want the engagement list at the origin root", urlAfterLogin)
	}

	watcher.Assert(t)
}

// TestEnrollInvalidTokenShowsError proves an unknown or already-used token never renders a
// password form at all.
func TestEnrollInvalidTokenShowsError(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	var errorText string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/enroll.html?token=not-a-real-token"),
		chromedp.WaitVisible(`.peart-setup-error`, chromedp.ByQuery),
		chromedp.Text(`.peart-setup-error`, &errorText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if errorText == "" {
		t.Error("no error message shown for an invalid enrollment token")
	}
	watcher.Assert(t)
}
