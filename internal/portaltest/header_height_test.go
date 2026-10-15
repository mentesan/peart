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

// headerHeightExpr measures the findings table's own header row. Read from the DOM with
// getBoundingClientRect rather than inferred from the CSS, because what a reader notices is the
// rendered box and not the rule that produced it.
const headerHeightExpr = `document.querySelector(".peart-table thead tr").getBoundingClientRect().height`

// firstBodyRowHeightExpr measures a body row too. The contract is that activating a column changes
// the size of nothing outside it, and a fix that pinned the header while the cells moved would
// satisfy half of that and still make the table jump.
const firstBodyRowHeightExpr = `document.querySelector(".peart-table tbody tr").getBoundingClientRect().height`

// columnWidthsExpr measures every header cell's rendered width. Width, not only height, because
// width is the half of this invariant that is actually load-bearing: the arrow is drawn only in the
// active column, so without a reservation the cell it appears in grows and pushes its neighbours
// along. Height never varied here (see the test's own report), and measuring only height would be a
// guard over the half that was never at risk.
const columnWidthsExpr = `Array.from(document.querySelectorAll(".peart-table thead th"))
	.map((th) => Math.round(th.getBoundingClientRect().width * 100) / 100)`

// TestPortalFindingsHeaderHeightIgnoresWhichColumnIsActive is criterion 5: activating a column
// changes the size of nothing outside it, measured across three different active columns.
//
// The three measurements are taken in one browser session, on one loaded table, so nothing but the
// active column differs between them. Measuring across three page loads would compare three layouts
// and call any difference between them this defect.
func TestPortalFindingsHeaderHeightIgnoresWhichColumnIsActive(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	publishFindingWithSeverity(t, app, tenant.EngagementID, "Crítico", domain.SeverityCritical)
	publishFindingWithSeverity(t, app, tenant.EngagementID, "Informativo", domain.SeverityInfo)

	ctx, watcher := newBrowserContext(t)

	var onSeverity, onVerification, onTitle float64
	var bodyOnSeverity, bodyOnVerification float64
	var widthsOnSeverity, widthsOnVerification, widthsOnTitle []float64
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+tenant.EngagementID),
		webtest.WaitFor("the findings table with every seeded finding", `(() => {
			const rows = document.querySelectorAll(".peart-table tbody tr");
			return {done: rows.length === 3, seen: {rows: rows.length}};
		})()`),

		// Severity is the column the table opens on, so this is the height every reader is handed.
		chromedp.Evaluate(headerHeightExpr, &onSeverity),
		chromedp.Evaluate(firstBodyRowHeightExpr, &bodyOnSeverity),
		chromedp.Evaluate(columnWidthsExpr, &widthsOnSeverity),

		// Verification carries the longest label, so it is the header with the least room to spare.
		webtest.ClickWhenStill(`.peart-sort-header[data-sort-column="verification_status"]`),
		waitForActiveColumn("verification_status"),
		chromedp.Evaluate(headerHeightExpr, &onVerification),
		chromedp.Evaluate(firstBodyRowHeightExpr, &bodyOnVerification),
		chromedp.Evaluate(columnWidthsExpr, &widthsOnVerification),

		webtest.ClickWhenStill(`.peart-sort-header[data-sort-column="title"]`),
		waitForActiveColumn("title"),
		chromedp.Evaluate(headerHeightExpr, &onTitle),
		chromedp.Evaluate(columnWidthsExpr, &widthsOnTitle),
	); err != nil {
		t.Fatalf("chromedp.Run (measure the header across active columns): %v", err)
	}

	if onSeverity != onVerification || onSeverity != onTitle {
		t.Errorf("the header row measures %.2fpx on Severity, %.2fpx on Verification and %.2fpx on"+
			" Title. Activating a column must change the size of nothing outside it: a header that"+
			" grows moves every row under the cursor that just clicked it",
			onSeverity, onVerification, onTitle)
	}
	if bodyOnSeverity != bodyOnVerification {
		t.Errorf("the first body row measures %.2fpx with Severity active and %.2fpx with"+
			" Verification active: pinning the header while the cells move is half a fix and the"+
			" table still jumps", bodyOnSeverity, bodyOnVerification)
	}

	if !sameWidths(widthsOnSeverity, widthsOnVerification) || !sameWidths(widthsOnSeverity, widthsOnTitle) {
		t.Errorf("the column widths are %v on Severity, %v on Verification and %v on Title. The"+
			" direction arrow is drawn only in the active column, so unless its width is reserved in"+
			" every header the active cell grows and shoves its neighbours along, and the whole table"+
			" shifts under the reader on every click",
			widthsOnSeverity, widthsOnVerification, widthsOnTitle)
	}
	watcher.Assert(t)
}

// sameWidths compares two width readings position by position.
func sameWidths(a, b []float64) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// waitForActiveColumn waits until the header of column is the one the table says is ordering it, so
// a measurement is never taken between the click and the re-render it caused.
func waitForActiveColumn(column string) chromedp.Action {
	return webtest.WaitFor(fmt.Sprintf("the %s column to be the active one", column), fmt.Sprintf(`(() => {
		const btn = document.querySelector('.peart-sort-header[data-sort-column=%q]');
		const th = btn ? btn.closest("th") : null;
		const active = th && th.getAttribute("aria-sort") !== "none";
		return {done: !!active, seen: {ariaSort: th ? th.getAttribute("aria-sort") : "no header"}};
	})()`, column))
}
