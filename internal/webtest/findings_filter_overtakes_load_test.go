// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
)

// findingsListReads is every read of the findings list for one engagement. It catches two different
// callers on purpose: peart-findings-list's own paged load and _loadHeaderRollup's unfiltered sweep
// both go to this endpoint, and holding them together is what puts the screen in the state this
// test is about, with the list's first page still in flight.
func findingsListReads(engagementID string) []*fetch.RequestPattern {
	return []*fetch.RequestPattern{
		{URLPattern: "*://*:*/api/v1/engagements/" + engagementID + "/findings*"},
	}
}

// clickLowSeverityExpr presses the Low filter and reports whether it found the button to press.
const clickLowSeverityExpr = `(() => {
	const buttons = Array.from(document.querySelectorAll("#findings-header-filters button"));
	const low = buttons.find(
		(button) => button.querySelector("peart-severity-badge")?.getAttribute("severity") === "low");
	if (!low) return -1;
	low.click();
	return 1;
})()`

// TestTheFilterSurvivesAListLoadInFlight holds the window open instead of waiting for it to happen.
//
// peart-findings-list loads its first page from connectedCallback and never asks whether a response
// still belongs to the request it is answering. Click a severity while that first page is in flight
// and two things used to go wrong at once, and the second is the one that lasts: _reload() replaced
// the pager and called _loadNextPage(), which returned at its first line because _loadingMore was
// still true from the load already running, so the filtered list was never asked for at all; then
// the unfiltered response arrived and wrote its rows into the list _reload() had just emptied. The
// screen settled on every finding, under a filter it was showing as pressed, and nothing else ever
// fetched.
//
// For a pentester that is a screen that lies until the next click. For this suite it was an
// intermittent red whose own message said the filter never took effect, which was false: the filter
// took effect, the list it filtered was never requested.
//
// Held at the network layer rather than hoped for, because the window is a few milliseconds wide on
// an idle machine: a test that waits for it to happen measures the machine, and one that holds it
// measures the product (task THE-FILTER-SURVIVES-THE-LOAD-IN-FLIGHT).
func TestTheFilterSurvivesAListLoadInFlight(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newRollupFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	var lowClicked int
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"hold every read of this engagement's findings", hold.holdPatterns(findingsListReads(fx.engagementID))},
		Step{"open the findings screen",
			chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + fx.engagementID)},
		// Two reads: the list's own first page and the header's unfiltered sweep, both from
		// connectedCallback. Waiting for both is what guarantees the list's is among them, since
		// either can be the one that reaches the wire first.
		Step{"both reads are in flight", hold.waitPausedN(2)},
		Step{"the severity filters are on screen",
			chromedp.WaitVisible("#findings-header-filters button", chromedp.ByQuery)},
		Step{"filter to Low while the unfiltered list is still loading",
			chromedp.Evaluate(clickLowSeverityExpr, &lowClicked)},
		Step{"let every held read through", hold.release()},
		Step{"the screen settles on the filtered list", WaitFor(
			"the one low finding, and not the three the overtaken load would have painted", `(() => {
			const rows = Array.from(document.querySelectorAll(".peart-findings-overview-row"));
			const list = document.querySelector("peart-findings-list");
			return {
				done: rows.length === 1,
				seen: {
					rows: rows.length,
					severityFilter: list ? list.severity : null,
					status: list ? list._status : null,
					loadingMore: list ? list._loadingMore : null,
				},
			};
		})()`)},
	)
	watcher.Assert(t)

	if lowClicked != 1 {
		t.Fatal("no Low button in the findings header to filter with: this run never reached the state " +
			"it is about")
	}
}
