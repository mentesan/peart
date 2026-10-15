// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/webtest"
)

// TestPortalFindingsListShowsEveryPage is criterion 7 of task WHAT-THE-LIST-LEAVES-OUT-IT-ANNOUNCES:
// the whole path, from the route that now admits there is more, through api.js's own paginate
// following the cursor, to the rows a client actually reads.
//
// The count asserted is the one on screen. api.collectAllPages returning 61 items proves the module
// did its part and says nothing about what the reader sees, and this defect was always about the
// difference between those two: the list looked complete either way
// (docs/browser-test-conventions.md -- "is this on the screen" is answered in the DOM).
//
// 61 findings against a default limit of 50 is chosen so that the second page holds a single row.
// A round two pages would let an implementation that stops after the page whose cursor it already
// had pass; one leftover row is the cheapest shape that cannot.
func TestPortalFindingsListShowsEveryPage(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	// One finding is already seeded and published, so 60 more make 61.
	const extra = 60
	for i := 0; i < extra; i++ {
		publishFindingWithSeverity(t, app, tenant.EngagementID,
			fmt.Sprintf("Achado paginado %02d", i), domain.SeverityMedium)
	}
	const want = extra + 1

	ctx, watcher := newBrowserContext(t)

	var rows int
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+tenant.EngagementID),
		webtest.WaitFor("every published finding to be on the screen", fmt.Sprintf(`(() => {
			const rows = document.querySelectorAll(".peart-table tbody tr");
			const error = document.querySelector(".peart-list-state--error");
			return {
				done: rows.length === %d,
				seen: {rows: rows.length, error: error ? error.textContent.trim() : null},
			};
		})()`, want)),
		chromedp.Evaluate(`document.querySelectorAll(".peart-table tbody tr").length`, &rows),
	); err != nil {
		t.Fatalf("chromedp.Run (load an engagement with more findings than one page): %v", err)
	}

	if rows != want {
		t.Errorf("the findings table shows %d rows, want %d. The screen is what the client reads, and"+
			" a table that stops at the page size looks exactly as complete as one that does not",
			rows, want)
	}
	watcher.Assert(t)
}
