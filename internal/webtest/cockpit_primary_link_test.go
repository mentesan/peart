// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestEngagementDetailLinksToCockpitOverBrowser is task UI-5's own required proof for
// engagement.html: the dashboard's own "Open cockpit" button (.peart-hero-cta) points at
// cockpit.html, not coverage.html (the framework matrix, demoted per
// claude/design/design_language_refresh.md), and clicking it actually lands on the cockpit for this
// engagement. App.New's own demo engagement carries no bound methodology (cockpit_test.go's own
// setupCockpitFixture is what binds one, deliberately never called here), so this also proves UI-5's
// own criterion 3: a click lands on the cockpit's bind picker (task UI-1), never an error.
//
// Originally this checked peart-engagement-detail's own summary link row (Findings · Execution ·
// Reports) inside the edit drawer; task ENGAGEMENT-EDIT-DRAWER-RESET made that drawer open straight
// into the edit form by default, so the summary -- and that link -- is no longer what a plain visit
// reaches. TestEngagementDashboardShowsRealCountsAndOpensSettings already asserts the hero button's
// own href; this is the one test that actually clicks it through to the cockpit and back.
func TestEngagementDetailLinksToCockpitOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	wantHref := "/cockpit.html?engagement=" + app.Demo.EngagementID
	linkSelector := `.peart-hero-cta a[href="` + wantHref + `"]`

	var currentURL string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		chromedp.WaitVisible(linkSelector, chromedp.ByQuery),
		ClickWhenStill(linkSelector),
		chromedp.WaitVisible(".peart-cockpit-bind-select", chromedp.ByQuery),
		chromedp.Location(&currentURL),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(currentURL, wantHref) {
		t.Errorf("location after clicking the cockpit link = %q, want it to contain %q", currentURL, wantHref)
	}
}

// TestEngagementPanelLinksToCockpitOverBrowser is task UI-5's own required proof for the Painel
// ("/", PeartPortfolioDashboard as of task PAINEL): the active-engagements list's own row for this
// engagement offers the cockpit link, not the framework matrix, and clicking it actually lands on
// the cockpit for this engagement. App.New's own demo engagement is EngagementInProgress with
// findings already seeded, so it renders in the list.
func TestEngagementPanelLinksToCockpitOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	wantHref := "/cockpit.html?engagement=" + app.Demo.EngagementID
	rowLink := `.peart-portfolio-engagements-card a[href="` + wantHref + `"]`

	var rowLinkText, currentURL string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		chromedp.WaitVisible(rowLink, chromedp.ByQuery),
		chromedp.Text(rowLink, &rowLinkText, chromedp.ByQuery),
		ClickWhenStill(rowLink),
		chromedp.WaitVisible(".peart-cockpit-bind-select", chromedp.ByQuery),
		chromedp.Location(&currentURL),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(rowLinkText, "Execution") {
		t.Errorf("engagement row cockpit link text = %q, want it to contain %q", rowLinkText, "Execution")
	}
	if !strings.Contains(currentURL, wantHref) {
		t.Errorf("location after clicking the row's cockpit link = %q, want it to contain %q", currentURL, wantHref)
	}
}
