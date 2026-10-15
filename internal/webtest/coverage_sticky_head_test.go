// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestCoverageTableHeaderIsStickyOverBrowser is task COVERAGE-STICKY-HEAD's own required proof: a
// coverage category can run to hundreds of rows, so its column header must stay pinned to the top of
// the scrolling viewport instead of scrolling away with the rows -- checked via computed style
// (position: sticky, top: 0px), not just that the CSS rule text exists somewhere in the stylesheet.
func TestCoverageTableHeaderIsStickyOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seedCoverageFixture(t, app, app.Demo.EngagementID)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const headerSel = ".peart-coverage-category thead th"
	var position, top string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/coverage.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(headerSel, chromedp.ByQuery),
		chromedp.Evaluate(`getComputedStyle(document.querySelector(`+"`"+headerSel+"`"+`)).position`, &position),
		chromedp.Evaluate(`getComputedStyle(document.querySelector(`+"`"+headerSel+"`"+`)).top`, &top),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if position != "sticky" {
		t.Errorf("thead th computed position = %q, want %q", position, "sticky")
	}
	if top != "0px" {
		t.Errorf("thead th computed top = %q, want %q", top, "0px")
	}
	watcher.Assert(t)
}
