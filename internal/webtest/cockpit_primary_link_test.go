package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestEngagementDetailLinksToCockpitOverBrowser is task UI-5's own required proof for
// engagement.html: the outbound link row -- Findings · Execution · Reports -- now points at
// cockpit.html, not coverage.html (the framework matrix, demoted per
// claude/design/design_language_refresh.md), and clicking it actually lands on the cockpit for this
// engagement. App.New's own demo engagement carries no bound methodology (cockpit_test.go's own
// setupCockpitFixture is what binds one, deliberately never called here), so this also proves UI-5's
// own criterion 3: a click lands on the cockpit's bind picker (task UI-1), never an error.
func TestEngagementDetailLinksToCockpitOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	wantHref := "/cockpit.html?engagement=" + app.Demo.EngagementID
	linkSelector := `peart-engagement-detail a[href="` + wantHref + `"]`

	var linkText, currentURL string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementSettings(),
		chromedp.WaitVisible(linkSelector, chromedp.ByQuery),
		chromedp.Text(linkSelector, &linkText, chromedp.ByQuery),
		chromedp.Click(linkSelector, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-cockpit-bind-select", chromedp.ByQuery),
		chromedp.Location(&currentURL),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if strings.TrimSpace(linkText) != "Execution" {
		t.Errorf("engagement-detail cockpit link text = %q, want %q", linkText, "Execution")
	}
	if !strings.Contains(currentURL, wantHref) {
		t.Errorf("location after clicking the cockpit link = %q, want it to contain %q", currentURL, wantHref)
	}
}

// TestEngagementPanelLinksToCockpitOverBrowser is task UI-5's own required proof for the dashboard
// (PeartEngagementPanel, "/"): both outbound link rows it renders for the same engagement -- the
// resume card (UI-05b) and the active table's own row -- offer the cockpit link, not the framework
// matrix, and clicking the table row's own copy actually lands on the cockpit for this engagement.
// App.New's own demo engagement is EngagementInProgress with findings already seeded, so it renders
// in both rows at once, the same state TestEngagementPanelDashboardResumeOverBrowser already relies
// on for the resume card specifically.
func TestEngagementPanelLinksToCockpitOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	wantHref := "/cockpit.html?engagement=" + app.Demo.EngagementID
	resumeCardLink := `.peart-resume-card a[href="` + wantHref + `"]`
	tableRowLink := `.peart-table a[href="` + wantHref + `"]`

	var resumeCardLinkText, tableRowLinkText, currentURL string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`peart-engagement-panel table`, chromedp.ByQuery),
		chromedp.WaitVisible(resumeCardLink, chromedp.ByQuery),
		chromedp.Text(resumeCardLink, &resumeCardLinkText, chromedp.ByQuery),
		chromedp.WaitVisible(tableRowLink, chromedp.ByQuery),
		chromedp.Text(tableRowLink, &tableRowLinkText, chromedp.ByQuery),
		chromedp.Click(tableRowLink, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-cockpit-bind-select", chromedp.ByQuery),
		chromedp.Location(&currentURL),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if strings.TrimSpace(resumeCardLinkText) != "Execution" {
		t.Errorf("resume card cockpit link text = %q, want %q", resumeCardLinkText, "Execution")
	}
	if strings.TrimSpace(tableRowLinkText) != "Execution" {
		t.Errorf("active table row cockpit link text = %q, want %q", tableRowLinkText, "Execution")
	}
	if !strings.Contains(currentURL, wantHref) {
		t.Errorf("location after clicking the table row's cockpit link = %q, want it to contain %q", currentURL, wantHref)
	}
}
