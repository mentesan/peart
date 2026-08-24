package webtest

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestInstallationSettingsNarrativeDefaultsOverBrowser is task 2b's own end-to-end proof:
// PeartInstallationSettings' new collapsible section really reaches PUT
// /installation-settings/report-defaults, and a reload confirms the write persisted server-side, not
// only in the page's own in-memory state.
func TestInstallationSettingsNarrativeDefaultsOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/settings.html"),
		chromedp.WaitVisible(`peart-installation-settings`, chromedp.ByQuery),
		chromedp.Click(`peart-installation-settings .peart-narrative-defaults summary`, chromedp.ByQuery),
		chromedp.WaitVisible(`#default-report-opening-title`, chromedp.ByQuery),
		setInputValue(`#default-report-opening-title`, "Web Application Penetration Test Report"),
		setInputValue(`#default-conclusion-text`, "Overall security posture is adequate."),
		chromedp.Click(`peart-installation-settings .peart-narrative-defaults button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-installation-settings .peart-narrative-defaults p`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (fill and save): %v", err)
	}
	watcher.Assert(t)

	var titleAfterReload, conclusionAfterReload string
	if err := chromedp.Run(ctx,
		chromedp.Reload(),
		chromedp.WaitVisible(`peart-installation-settings`, chromedp.ByQuery),
		chromedp.Click(`peart-installation-settings .peart-narrative-defaults summary`, chromedp.ByQuery),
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
