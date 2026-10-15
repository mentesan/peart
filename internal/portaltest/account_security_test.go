// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"encoding/base32"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webtest"
)

// createFreshPortalAccount creates a genuinely production-shaped client account -- a real ULID from
// store.CreatePortalAccount, redeemed through the real store.CompletePortalEnrollment, not seed.go's
// own human-readable fixture ids ("portal-user-acme"). Task TOTP-PORTAL's own pack/unpack mechanism
// (internal/portal/auth.go's packTOTPSubject/unpackTOTPSubject) assumes a real 26-character ULID the
// way every production account id always has it; a seed.go-style short id would silently corrupt
// the packed secret the moment activation actually ran, confirmed the hard way while writing this
// test's own first draft against seed.go's own TenantA.
func createFreshPortalAccount(t *testing.T, app *App, email, password string) string {
	t.Helper()
	ctx := context.Background()
	client, err := app.Store.CreateClient(ctx, store.ClientInput{
		LegalName: "Fresh Co. Consultoria", DisplayName: "fresh", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	tokenHash := auth.HashEnrollmentToken("fresh-account-token-" + email)
	userID, err := app.Store.CreatePortalAccount(
		ctx, store.CLIActor(), email, "Fresh Client", client.ID, "placeholder", tokenHash, time.Now().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}
	if err := app.Store.CompletePortalEnrollment(ctx, userID, tokenHash, mustHashPassword(password)); err != nil {
		t.Fatalf("CompletePortalEnrollment: %v", err)
	}
	return userID
}

// secretFromProvisioningURIText mirrors internal/webtest/bootstrap_test.go's own identically named
// helper: extracts the base32 "secret" query parameter a real authenticator app would decode from
// the page's own copy of the otpauth:// URI, so this test computes a real, valid code the same way
// a person typing it back from their phone would, rather than reaching into the server process.
func secretFromProvisioningURIText(t *testing.T, provisioningURI string) []byte {
	t.Helper()
	u, err := url.Parse(provisioningURI)
	if err != nil {
		t.Fatalf("parse provisioning uri %q: %v", provisioningURI, err)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(u.Query().Get("secret"))
	if err != nil {
		t.Fatalf("decode secret from provisioning uri %q: %v", provisioningURI, err)
	}
	return secret
}

// TestAccountSecurityActivateThenDeactivateTOTPOverBrowser is task TOTP-PORTAL's own required
// end-to-end proof, driven through the real UI (web/portal/account.html,
// PeartAccountSecurity): a client starts password-only, activates TOTP through the two-step
// QR/code flow, sees the status switch, logs out and back in through the real login form now
// requiring the second step, then deactivates TOTP again from the same screen and confirms a
// fresh login goes back to being password-only.
func TestAccountSecurityActivateThenDeactivateTOTPOverBrowser(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	const email, password = "fresh-totp@example.com", "correct horse battery staple fresh"
	createFreshPortalAccount(t, app, email, password)

	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, email, password)

	// Steady state before activation: the disabled hint and an "activate" button, no "deactivate".
	var disabledHintText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/account.html"),
		chromedp.WaitVisible(`.peart-login-card`, chromedp.ByQuery),
		chromedp.Text(`.peart-login-card`, &disabledHintText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (initial state): %v", err)
	}
	if !strings.Contains(strings.ToLower(disabledHintText), "off") {
		t.Fatalf("initial account.html text = %q, want it to say two-factor authentication is off", disabledHintText)
	}

	// Begin activation: click, get a QR/provisioning URI, no write yet.
	var provisioningURI string
	if err := browserrun.Run(ctx,
		webtest.ClickWhenStill(`.peart-login-card button.peart-button--primary`),
		chromedp.WaitVisible(`#account-totp-code`, chromedp.ByQuery),
		chromedp.Text(`.peart-setup-secret`, &provisioningURI, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (begin activation): %v", err)
	}
	secret := secretFromProvisioningURIText(t, provisioningURI)

	// Confirm with a real, freshly computed code: the account switches to enabled.
	var enabledHintText string
	if err := browserrun.Run(ctx,
		chromedp.SendKeys(`#account-totp-code`, auth.GenerateTOTP(secret, time.Now()), chromedp.ByQuery),
		webtest.ClickWhenStill(`.peart-login-card button[type="submit"]`),
		chromedp.WaitVisible(`.peart-login-card button.peart-button--secondary`, chromedp.ByQuery),
		chromedp.Text(`.peart-login-card`, &enabledHintText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (confirm activation): %v", err)
	}
	if !strings.Contains(strings.ToLower(enabledHintText), "on") {
		t.Fatalf("account.html text after activation = %q, want it to say two-factor authentication is on", enabledHintText)
	}

	// The login flow now requires the second step for this exact account -- proof this really
	// persisted, not just an optimistic client-side flip of _totpEnabled.
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/login.html"),
	); err != nil {
		t.Fatalf("chromedp.Run (navigate to login): %v", err)
	}
	var urlAfterFullLogin string
	if err := browserrun.Run(ctx,
		CompleteTotpLoginViaUI(app.BaseURL(), email, password, secret),
		chromedp.Location(&urlAfterFullLogin),
	); err != nil {
		t.Fatalf("chromedp.Run (two-step login after self-activation): %v", err)
	}
	if !strings.HasSuffix(urlAfterFullLogin, "/") {
		t.Errorf("url after two-step login = %q, want the engagement list at the origin root", urlAfterFullLogin)
	}

	// Deactivate: window.confirm is overridden to auto-accept, the same technique
	// internal/webtest's own TestDeleteClientOverBrowser uses for a comparable confirm-gated action.
	var disabledHintTextAgain string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/account.html"),
		chromedp.WaitVisible(`.peart-login-card button.peart-button--secondary`, chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		webtest.ClickWhenStill(`.peart-login-card button.peart-button--secondary`),
		chromedp.WaitVisible(`.peart-login-card button.peart-button--primary`, chromedp.ByQuery),
		chromedp.Text(`.peart-login-card`, &disabledHintTextAgain, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (deactivate): %v", err)
	}
	if !strings.Contains(strings.ToLower(disabledHintTextAgain), "off") {
		t.Fatalf("account.html text after deactivation = %q, want it to say two-factor authentication is off",
			disabledHintTextAgain)
	}

	// A fresh login is password-only again.
	var urlAfterPasswordOnlyLogin string
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), email, password),
		chromedp.Location(&urlAfterPasswordOnlyLogin),
	); err != nil {
		t.Fatalf("chromedp.Run (password-only login after deactivation): %v", err)
	}
	if !strings.HasSuffix(urlAfterPasswordOnlyLogin, "/") {
		t.Errorf("url after password-only login = %q, want the engagement list at the origin root", urlAfterPasswordOnlyLogin)
	}
	watcher.Assert(t)
}

// TestAccountSecurityActivationFailsWithWrongCode proves the second step actually verifies: a wrong
// code shows an error and does not enable TOTP, so a later login stays password-only.
func TestAccountSecurityActivationFailsWithWrongCode(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	const email, password = "fresh-totp-wrongcode@example.com", "correct horse battery staple wrong"
	createFreshPortalAccount(t, app, email, password)

	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, email, password)

	var errorText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/account.html"),
		chromedp.WaitVisible(`.peart-login-card button.peart-button--primary`, chromedp.ByQuery),
		webtest.ClickWhenStill(`.peart-login-card button.peart-button--primary`),
		chromedp.WaitVisible(`#account-totp-code`, chromedp.ByQuery),
		chromedp.SendKeys(`#account-totp-code`, "000000", chromedp.ByQuery),
		webtest.ClickWhenStill(`.peart-login-card button[type="submit"]`),
		chromedp.WaitVisible(`[role="alert"]`, chromedp.ByQuery),
		chromedp.Text(`[role="alert"]`, &errorText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if errorText == "" {
		t.Error("no error message shown for a wrong activation code")
	}

	var urlAfterLogin string
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), email, password),
		chromedp.Location(&urlAfterLogin),
	); err != nil {
		t.Fatalf("chromedp.Run (login after failed activation): %v", err)
	}
	if !strings.HasSuffix(urlAfterLogin, "/") {
		t.Errorf("url after login = %q, want an immediate password-only session (activation must not have persisted)",
			urlAfterLogin)
	}
	watcher.Assert(t)
}

// TestAccountSecurityActivateWithoutSessionFails proves POST /auth/totp/activation is refused with
// no valid session, at both guards a state-changing portal route carries: a bare fetch(), with
// none of the safe-method GET this surface's own CSRF cookie needs first (isSafeMethod), is refused
// 403 by CSRF itself -- reached before Authenticated()/RequireSession ever runs. Repeated with a
// real CSRF token but still no session cookie, past that first guard, it is refused 401 by
// RequireSession instead -- the same guard every other write in this surface has. Both a proof: an
// anonymous caller never reaches BeginTOTPActivation regardless of which guard catches it.
func TestAccountSecurityActivateWithoutSessionFails(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	var statusNoCSRF int
	if err := browserrun.Run(ctx,
		// /login.html, not "/", for the reason TestEvidenceRenditionRequiresSession's own comment
		// gives at length: the root with no session redirects itself to the login page, and the
		// evaluation below races that. This test wants a same-origin document with no session, and the
		// login page is one that stays where it is.
		chromedp.Navigate(app.BaseURL()+"/login.html"),
		chromedp.Evaluate(
			`fetch("`+apiPrefix+`/auth/totp/activation", {method: "POST"}).then((r) => r.status)`,
			&statusNoCSRF,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) },
		),
	); err != nil {
		t.Fatalf("chromedp.Run (no CSRF token at all): %v", err)
	}
	if statusNoCSRF != 403 {
		t.Errorf("status with no CSRF token = %d, want 403 (CSRF itself refuses first)", statusNoCSRF)
	}

	var statusWithCSRFNoSession int
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(
			`fetch("`+apiPrefix+`/healthz").then(() => {
				const m = document.cookie.match(/peart_portal_csrf=([^;]+)/);
				const token = m ? decodeURIComponent(m[1]) : "";
				return fetch("`+apiPrefix+`/auth/totp/activation", {
					method: "POST", headers: {"X-CSRF-Token": token},
				});
			}).then((r) => r.status)`,
			&statusWithCSRFNoSession,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) },
		),
	); err != nil {
		t.Fatalf("chromedp.Run (real CSRF token, no session): %v", err)
	}
	if statusWithCSRFNoSession != 401 {
		t.Errorf("status with a real CSRF token but no session = %d, want 401 (RequireSession refuses next)",
			statusWithCSRFNoSession)
	}
	watcher.Assert(t)
}
