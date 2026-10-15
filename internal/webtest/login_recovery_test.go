// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestLoginWithRecoveryCodeOverBrowser is task RECOVERY-LOGIN's own end-to-end proof, every
// required assertion in one page load: the totp step's recovery-code control is invisible until
// asked for, toggling shows the recovery-code field in place of the authenticator one (with focus
// moved to it), toggling again shows the authenticator field back in place of the recovery one
// (with focus moved to it too), and a real recovery code submitted from recovery mode reaches
// POST /auth/totp and authenticates exactly the way TestLoginFullFlowOverBrowser's own TOTP code
// does -- reusing newLoginTestServer, whose account (login_test.go) now also carries one real
// recovery code for this test to spend.
func TestLoginWithRecoveryCodeOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, account := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var recoveryFieldCountBeforeToggle int
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, account.Email),
		setInputValue(`input[name="password"]`, account.Password),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll('input[name="recovery_code"]').length`, &recoveryFieldCountBeforeToggle),
	); err != nil {
		t.Fatalf("chromedp.Run (reach totp step): %v", err)
	}
	if recoveryFieldCountBeforeToggle != 0 {
		t.Fatalf("recovery code field count before toggling = %d, want 0", recoveryFieldCountBeforeToggle)
	}

	var focusedInRecoveryMode string
	var codeFieldCountInRecoveryMode int
	if err := browserrun.Run(ctx,
		ClickWhenStill(`button.peart-button--link`),
		chromedp.WaitVisible(`input[name="recovery_code"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &focusedInRecoveryMode),
		chromedp.Evaluate(`document.querySelectorAll('input[name="code"]').length`, &codeFieldCountInRecoveryMode),
	); err != nil {
		t.Fatalf("chromedp.Run (toggle to recovery mode): %v", err)
	}
	if focusedInRecoveryMode != "login-recovery-code" {
		t.Errorf("focused element after toggling to recovery mode = %q, want login-recovery-code", focusedInRecoveryMode)
	}
	if codeFieldCountInRecoveryMode != 0 {
		t.Errorf("authenticator code field count in recovery mode = %d, want 0", codeFieldCountInRecoveryMode)
	}

	var focusedBackInTotpMode string
	var recoveryFieldCountBackInTotpMode int
	if err := browserrun.Run(ctx,
		ClickWhenStill(`button.peart-button--link`),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &focusedBackInTotpMode),
		chromedp.Evaluate(`document.querySelectorAll('input[name="recovery_code"]').length`, &recoveryFieldCountBackInTotpMode),
	); err != nil {
		t.Fatalf("chromedp.Run (toggle back to authenticator mode): %v", err)
	}
	if focusedBackInTotpMode != "login-code" {
		t.Errorf("focused element after toggling back = %q, want login-code", focusedBackInTotpMode)
	}
	if recoveryFieldCountBackInTotpMode != 0 {
		t.Errorf("recovery code field count back in authenticator mode = %d, want 0", recoveryFieldCountBackInTotpMode)
	}

	if err := browserrun.Run(ctx,
		ClickWhenStill(`button.peart-button--link`),
		chromedp.WaitVisible(`input[name="recovery_code"]`, chromedp.ByQuery),
		setInputValue(`input[name="recovery_code"]`, account.RecoveryCode),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		// Back on "/", now with a real session: the same proof TestLoginFullFlowOverBrowser's own
		// TOTP-code path uses that the session the login flow established is what the Painel's own
		// API calls are actually using, not merely that a redirect happened.
		chromedp.WaitVisible(".peart-portfolio-kpi-grid", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (submit recovery code): %v", err)
	}

	watcher.Assert(t)
}
