// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestLoginFullFlowOverBrowser is task 9.21's own end-to-end proof: an anonymous visit to "/"
// redirects to /login.html (no session), signing in with a correct password and TOTP code redirects
// back to "/", and the panel that greets the caller there shows their own display name
// (PeartHeaderIdentity) and the real engagement seeded for this test (PeartEngagementPanel) --
// proof the session the login flow established is what the panel's own API calls are actually
// using, not merely that a redirect happened.
func TestLoginFullFlowOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, account := NewUnseeded(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var locationAfterAnonymousVisit string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		// index.html's own script (task 9.21) mounts <peart-header-identity>, whose own
		// GET /auth/session fails with no cookie at all and redirects -- waiting on the login
		// form's own email input is what proves that redirect actually completed, not merely that
		// window.location.href was assigned.
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		chromedp.Location(&locationAfterAnonymousVisit),
	); err != nil {
		t.Fatalf("chromedp.Run (anonymous visit): %v", err)
	}
	if locationAfterAnonymousVisit != baseURL+"/login.html" {
		t.Fatalf("location after an anonymous visit = %q, want %q", locationAfterAnonymousVisit, baseURL+"/login.html")
	}

	code := auth.GenerateTOTP(account.TOTPSecret, time.Now())
	var panelHTML string
	if err := browserrun.Run(ctx,
		setInputValue(`input[name="email"]`, account.Email),
		setInputValue(`input[name="password"]`, account.Password),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),

		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),

		// Back on "/", now with a real session: the Painel's own KPI grid only ever appears once
		// GET /portfolio/dashboard succeeded (task PAINEL), so waiting for it is also waiting for
		// the whole chain -- login, TOTP, redirect, session cookie honoured by a fresh API call --
		// to have worked.
		chromedp.WaitVisible(".peart-portfolio-kpi-grid", chromedp.ByQuery),
		chromedp.OuterHTML("peart-portfolio-dashboard", &panelHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (credentials and totp steps): %v", err)
	}
	if !strings.Contains(panelHTML, account.EngagementTitle) {
		t.Errorf("panel HTML does not contain the seeded engagement title %q:\n%s", account.EngagementTitle, panelHTML)
	}

	var identityText string
	if err := browserrun.Run(ctx,
		chromedp.WaitVisible(".app-header-identity", chromedp.ByQuery),
		chromedp.Text(".app-header-identity", &identityText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (identity check): %v", err)
	}
	if !strings.Contains(identityText, "Administradora") {
		t.Errorf("header identity text = %q, want it to contain the account's own display name", identityText)
	}

	watcher.Assert(t)
}

// TestLoginKeyboardOnlyOverBrowser proves the login form supports signing in without ever touching
// the mouse, the concept the user flagged as important beyond this one screen: focus lands on the
// email field the instant the page loads, and on the TOTP code field the instant that second step
// appears, so a pentester never has to click into either; and pressing Enter in either step submits
// its form, the native behaviour a single-submit-button <form> already gives an Enter keypress, kept
// honest here because the totp step's <input> is swapped for a genuinely new element each time
// (PeartLoginForm._renderTotpStep), not merely unhidden.
func TestLoginKeyboardOnlyOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, account := NewUnseeded(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var activeFieldAfterLoad string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &activeFieldAfterLoad),
	); err != nil {
		t.Fatalf("chromedp.Run (load): %v", err)
	}
	if activeFieldAfterLoad != "login-email" {
		t.Errorf("focused element after load = %q, want login-email", activeFieldAfterLoad)
	}

	code := auth.GenerateTOTP(account.TOTPSecret, time.Now())
	var activeFieldAfterTotpStep string
	if err := browserrun.Run(ctx,
		setInputValue(`input[name="email"]`, account.Email),
		setInputValue(`input[name="password"]`, account.Password),
		// A real Enter keypress dispatched at the focused field, not a click on the submit button:
		// this is what actually proves a single-submit-button <form> honours Enter, not merely that
		// clicking the button works.
		chromedp.KeyEvent(kb.Enter),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &activeFieldAfterTotpStep),
	); err != nil {
		t.Fatalf("chromedp.Run (submit credentials with Enter): %v", err)
	}
	if activeFieldAfterTotpStep != "login-code" {
		t.Errorf("focused element after the totp step appeared = %q, want login-code", activeFieldAfterTotpStep)
	}

	if err := browserrun.Run(ctx,
		setInputValue(`input[name="code"]`, code),
		chromedp.KeyEvent(kb.Enter),
		chromedp.WaitVisible(".peart-portfolio-kpi-grid", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (submit totp with Enter): %v", err)
	}

	watcher.Assert(t)
}

// TestLoginInvalidCredentialsAnnounceErrorViaAlert is task U-10's own required proof, end to end
// under a real browser: a failed submission's error paragraph must carry role="alert"
// (BaseElement.formError, web/js/base.js) so a screen reader announces it, not merely appear
// silently on screen for a sighted user to notice. Submitting a wrong password is enough to prove
// this -- api.apiErrorMessage's own fallback text always resolves to something non-empty, so the
// specific server-side wording is not what this test is about.
func TestLoginInvalidCredentialsAnnounceErrorViaAlert(t *testing.T) {
	RequireChrome(t)
	baseURL, account := NewUnseeded(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var alertText string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, account.Email),
		setInputValue(`input[name="password"]`, "not the real password"),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`[role="alert"]`, chromedp.ByQuery),
		chromedp.Text(`[role="alert"]`, &alertText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (invalid password): %v", err)
	}
	if strings.TrimSpace(alertText) == "" {
		t.Error(`[role="alert"] is present but empty; want the login error message inside it`)
	}

	watcher.Assert(t)
}
