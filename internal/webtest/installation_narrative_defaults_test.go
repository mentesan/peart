// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestInstallationSettingsNarrativeDefaultsOverBrowser is task 2b's own end-to-end proof:
// PeartInstallationSettings' narrative-defaults section really reaches PUT
// /installation-settings/report-defaults, and a reload confirms the write persisted server-side, not
// only in the page's own in-memory state. Task SETTINGS-RESTYLE-1 made the section a plain,
// always-open one (it used to be a collapsed <details>, needing its own <summary> click to reach the
// fields at all) -- this test's own first assertion, that the title field is visible with no click
// first, is that task's own required proof, not merely a side effect of simplifying the test.
func TestInstallationSettingsNarrativeDefaultsOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/settings.html"),
		chromedp.WaitVisible(`peart-installation-settings`, chromedp.ByQuery),
		// No click on a summary/toggle first: the section is open by default now.
		chromedp.WaitVisible(`#default-report-opening-title`, chromedp.ByQuery),
		setInputValue(`#default-report-opening-title`, "Web Application Penetration Test Report"),
		setInputValue(`#default-conclusion-text`, "Overall security posture is adequate."),
		ClickWhenStill(`peart-installation-settings button[type="submit"]`),
		chromedp.WaitVisible(`.peart-toast--success`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (fill and save): %v", err)
	}
	watcher.Assert(t)

	var titleAfterReload, conclusionAfterReload string
	if err := browserrun.Run(ctx,
		chromedp.Reload(),
		chromedp.WaitVisible(`peart-installation-settings`, chromedp.ByQuery),
		chromedp.WaitVisible(`#default-report-opening-title`, chromedp.ByQuery),
		chromedp.Value(`#default-report-opening-title`, &titleAfterReload, chromedp.ByQuery),
		chromedp.Value(`#default-conclusion-text`, &conclusionAfterReload, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (reload and re-check): %v", err)
	}
	if titleAfterReload != "Web Application Penetration Test Report" {
		t.Errorf("report opening title after reload = %q, want the saved value", titleAfterReload)
	}
	if conclusionAfterReload != "Overall security posture is adequate." {
		t.Errorf("conclusion after reload = %q, want the saved value", conclusionAfterReload)
	}
}
