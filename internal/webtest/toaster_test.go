// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestToasterOverBrowser is task TOAST-1's own end-to-end proof, every required assertion in one
// page load: saving the installation's own narrative defaults -- the task's own required minimal
// adoption -- raises a success toast with the saved message and role="status" (the polite region's
// own implicit politeness, task TOAST-1's own "aria-live=polite" requirement); a toast raised with
// kind "error" carries role="alert" instead, the escalation to assertive the task itself calls for;
// and the dismiss button removes a toast on click. The success path drives the real form (proving
// the singleton mounts itself with no page markup, since settings.html never declares
// <peart-toaster>); the error path calls notify() directly on the same already-mounted component,
// since PeartInstallationSettings itself has no reachable failure for the narrative-defaults save --
// PUT /installation-settings/report-defaults takes any string in every field.
func TestToasterOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var toasterCount, successCount int
	var successRole, successText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/settings.html"),
		chromedp.WaitVisible(`peart-installation-settings`, chromedp.ByQuery),
		// No <peart-toaster> anywhere in settings.html's own static markup before this save -- the
		// singleton only exists once something actually calls notify(). SETTINGS-RESTYLE-1 made the
		// narrative-defaults section a plain, always-open one (it used to be a collapsed
		// <details>/<summary>), so the field is already in the DOM with no disclosure to open first.
		chromedp.WaitVisible(`#default-report-opening-title`, chromedp.ByQuery),
		setInputValue(`#default-report-opening-title`, "Web Application Penetration Test Report"),
		ClickWhenStill(`peart-installation-settings form button[type="submit"]`),
		chromedp.WaitVisible(`.peart-toast--success`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll("peart-toaster").length`, &toasterCount),
		chromedp.Evaluate(`document.querySelectorAll(".peart-toast--success").length`, &successCount),
		chromedp.AttributeValue(`.peart-toast--success`, "role", &successRole, nil, chromedp.ByQuery),
		chromedp.Text(`.peart-toast--success .peart-toast-message`, &successText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (save narrative defaults): %v", err)
	}
	if toasterCount != 1 {
		t.Errorf("peart-toaster element count = %d, want exactly one singleton", toasterCount)
	}
	if successCount != 1 {
		t.Fatalf("success toast count = %d, want 1", successCount)
	}
	if successRole != "status" {
		t.Errorf("success toast role = %q, want status (the polite region's own implicit role)", successRole)
	}
	if successText == "" {
		t.Error("success toast has no message text")
	}

	var errorRole string
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(
			`document.querySelector("peart-installation-settings").notify("Something failed.", "error")`, nil,
		),
		chromedp.WaitVisible(`.peart-toast--error`, chromedp.ByQuery),
		chromedp.AttributeValue(`.peart-toast--error`, "role", &errorRole, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (raise an error toast): %v", err)
	}
	if errorRole != "alert" {
		t.Errorf("error toast role = %q, want alert", errorRole)
	}

	var errorCountAfterDismiss int
	if err := browserrun.Run(ctx,
		ClickWhenStill(`.peart-toast--error .peart-toast-dismiss`),
		chromedp.Poll(`document.querySelectorAll(".peart-toast--error").length === 0`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-toast--error").length`, &errorCountAfterDismiss),
	); err != nil {
		t.Fatalf("chromedp.Run (dismiss the error toast): %v", err)
	}
	if errorCountAfterDismiss != 0 {
		t.Errorf("error toast count after dismiss = %d, want 0", errorCountAfterDismiss)
	}

	watcher.Assert(t)
}

// TestToasterDoesNotStealFocusOverBrowser is task TOAST-1's own explicit "toasts não roubam foco"
// requirement: raising a toast while a specific field is focused leaves that same field focused
// afterward, proving notify() and the toaster's own render never call .focus() on anything.
func TestToasterDoesNotStealFocusOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var focusedAfterToast string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/settings.html"),
		chromedp.WaitVisible(`peart-installation-settings`, chromedp.ByQuery),
		// SETTINGS-RESTYLE-1 made the narrative-defaults section a plain, always-open one -- the field
		// is already in the DOM, no <summary> disclosure to open first.
		chromedp.WaitVisible(`#default-report-opening-title`, chromedp.ByQuery),
		chromedp.Focus(`#default-report-opening-title`, chromedp.ByQuery),
		chromedp.Evaluate(
			`document.querySelector("peart-installation-settings").notify("A background notice.", "success")`, nil,
		),
		chromedp.WaitVisible(`.peart-toast--success`, chromedp.ByQuery),
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &focusedAfterToast),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if focusedAfterToast != "default-report-opening-title" {
		t.Errorf("focused element after a toast appeared = %q, want it unchanged (default-report-opening-title)", focusedAfterToast)
	}

	watcher.Assert(t)
}
