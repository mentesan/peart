// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webtest"
)

// publishFindingWithSeverity adds one more published finding to a tenant's engagement. The portal
// only ever reads published revisions, so a finding that is merely created would not appear at all.
func publishFindingWithSeverity(
	t *testing.T, app *App, engagementID, title string, sev domain.Severity,
) {
	t.Helper()
	ctx := context.Background()
	// The seeded engagement's own asset, read rather than passed: the fixture does not carry its id,
	// and inventing one would make every finding here belong to an asset that does not exist.
	assets, err := app.Store.ListAssets(ctx, engagementID)
	if err != nil || len(assets) == 0 {
		t.Fatalf("ListAssets(%s) = %v, %v; the seeded engagement must have one", engagementID, assets, err)
	}
	assetID := assets[0].ID
	f, err := app.Store.CreateFinding(ctx, engagementID, store.FindingInput{
		AssetID: assetID, Title: title, Class: domain.FindingClassVulnerability, Severity: sev,
		ExecutiveSummary:     "Resumo.",
		TechnicalDescription: "Descrição.",
		Recommendation:       "Recomendação.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding(%s): %v", sev, err)
	}
	if _, err := app.Store.Publish(ctx, engagementID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish(%s): %v", sev, err)
	}
}

// severityColumnExpr reads the severity column down the table as the reader sees it, from the badge
// modifier class rather than from the label, so the reading does not depend on the interface
// language. It is the screen being read, never the component's own state: sorting that leaves
// _findings right and the table wrong is exactly the defect worth catching.
const severityColumnExpr = `Array.from(document.querySelectorAll(".peart-table tbody tr"))
	.map((tr) => {
		const badge = tr.querySelector(".peart-severity-badge");
		const cls = badge ? Array.from(badge.classList).find((c) => c.startsWith("peart-severity-badge--")) : null;
		return cls ? cls.replace("peart-severity-badge--", "") : "?";
	})`

// idColumnExpr reads the identifier column down the table, for the same reason.
const idColumnExpr = `Array.from(document.querySelectorAll(".peart-table tbody tr"))
	.map((tr) => tr.querySelector("td")?.textContent.trim() ?? "?")`

// TestPortalFindingsSortByClickAndReverse is criterion 4. The order is read off the screen, never off
// the component: a sort that updates internal state and leaves the table as it was is the failure
// worth catching, and reading the state would call it a success.
func TestPortalFindingsSortByClickAndReverse(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	publishFindingWithSeverity(t, app, tenant.EngagementID, "Crítico", domain.SeverityCritical)
	publishFindingWithSeverity(t, app, tenant.EngagementID, "Informativo", domain.SeverityInfo)
	publishFindingWithSeverity(t, app, tenant.EngagementID, "Baixo", domain.SeverityLow)

	ctx, watcher := newBrowserContext(t)

	var defaultOrder, ascending, descending []string
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+tenant.EngagementID),
		webtest.WaitFor("the findings table with every seeded finding", `(() => {
			const rows = document.querySelectorAll(".peart-table tbody tr");
			return {done: rows.length === 4, seen: {rows: rows.length}};
		})()`),
		chromedp.Evaluate(severityColumnExpr, &defaultOrder),

		// Sort by identifier, which is a column whose order has nothing to do with the default.
		webtest.ClickWhenStill(`.peart-sort-header[data-sort-column="display_id"]`),
		chromedp.Evaluate(idColumnExpr, &ascending),
		webtest.ClickWhenStill(`.peart-sort-header[data-sort-column="display_id"]`),
		chromedp.Evaluate(idColumnExpr, &descending),
	); err != nil {
		t.Fatalf("chromedp.Run (sort by identifier): %v", err)
	}

	// The default is the server's, worst first.
	if len(defaultOrder) == 0 || defaultOrder[0] != "critical" {
		t.Errorf("the table opens as %v, want the worst first: the default is what every reader gets,"+
			" and most never click a header at all", defaultOrder)
	}
	if !sortedAscending(ascending) {
		t.Errorf("after clicking the identifier header the column reads %v, which is not in order", ascending)
	}
	if !isReverseOf(descending, ascending) {
		t.Errorf("the second click gave %v, want the reverse of %v", descending, ascending)
	}
	watcher.Assert(t)
}

// sortStateExpr reads which column the table says is ordering it, straight off the DOM: the header
// cell's own aria-sort, whether the button carries the active class, and whether the indicator has
// any glyph in it. Three readings rather than one because they are three different promises to
// three different readers, and a fix that marked the button and forgot aria-sort would leave a
// screen reader with the old lie.
const sortStateExpr = `Array.from(document.querySelectorAll(".peart-table thead th"))
	.map((th) => {
		const btn = th.querySelector(".peart-sort-header");
		const ind = th.querySelector(".peart-sort-indicator");
		return {
			column: btn ? btn.getAttribute("data-sort-column") : null,
			ariaSort: th.getAttribute("aria-sort"),
			active: btn ? btn.classList.contains("peart-sort-header--active") : false,
			indicator: ind ? ind.textContent.trim() : "",
		};
	})`

// sortHeaderState is one header column as the screen presents it.
type sortHeaderState struct {
	Column    string `json:"column"`
	AriaSort  string `json:"ariaSort"`
	Active    bool   `json:"active"`
	Indicator string `json:"indicator"`
}

// TestPortalFindingsSortSeverityIsMarkedBeforeAnyClick is criterion 1. The component used to be born
// claiming no column ordered the table while severity plainly did, and that gap is the whole of the
// reported defect: a reader clicking Severity was asking for the order they already had.
func TestPortalFindingsSortSeverityIsMarkedBeforeAnyClick(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	publishFindingWithSeverity(t, app, tenant.EngagementID, "Crítico", domain.SeverityCritical)
	publishFindingWithSeverity(t, app, tenant.EngagementID, "Informativo", domain.SeverityInfo)

	ctx, watcher := newBrowserContext(t)

	var headers []sortHeaderState
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+tenant.EngagementID),
		webtest.WaitFor("the findings table with every seeded finding", `(() => {
			const rows = document.querySelectorAll(".peart-table tbody tr");
			return {done: rows.length === 3, seen: {rows: rows.length}};
		})()`),
		// Read before touching anything at all. The subject of this test is the state the reader is
		// handed, and a click of any kind would destroy it.
		chromedp.Evaluate(sortStateExpr, &headers),
	); err != nil {
		t.Fatalf("chromedp.Run (load the findings table): %v", err)
	}

	if len(headers) == 0 {
		t.Fatal("no sortable headers found; the rest of this test would pass over an empty list")
	}
	for _, h := range headers {
		wantMarked := h.Column == "severity"
		marked := h.AriaSort != "none" && h.AriaSort != ""
		if marked != wantMarked {
			t.Errorf("on a clean load the %q header reads aria-sort=%q; severity orders this table and"+
				" every other column does not, and a header that says otherwise is describing a screen"+
				" that is not there", h.Column, h.AriaSort)
		}
		if h.Active != wantMarked {
			t.Errorf("on a clean load the %q header active=%v, want %v", h.Column, h.Active, wantMarked)
		}
		if (h.Indicator != "") != wantMarked {
			t.Errorf("on a clean load the %q header shows the indicator %q, want %v",
				h.Column, h.Indicator, wantMarked)
		}
	}
	watcher.Assert(t)
}

// TestPortalFindingsSortSeverityClickInverts is criterion 2, and it replaces
// TestPortalFindingsSortBySeverityUsesGravityNotAlphabet, which asserted the order after one click
// on Severity and nothing before it. That order was the one the server had already sent, so the old
// test passed with the click doing nothing whatsoever -- and it did pass, for as long as the defect
// existed. A criterion cannot be satisfied by the very thing it judges.
//
// So both states are read, and the assertion is the difference between them. Severity is already the
// active column, so the click inverts: the worst-first list comes back best-first.
func TestPortalFindingsSortSeverityClickInverts(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	publishFindingWithSeverity(t, app, tenant.EngagementID, "Crítico", domain.SeverityCritical)
	publishFindingWithSeverity(t, app, tenant.EngagementID, "Informativo", domain.SeverityInfo)
	publishFindingWithSeverity(t, app, tenant.EngagementID, "Médio", domain.SeverityMedium)

	ctx, watcher := newBrowserContext(t)

	var before, after []string
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+tenant.EngagementID),
		webtest.WaitFor("the findings table with every seeded finding", `(() => {
			const rows = document.querySelectorAll(".peart-table tbody tr");
			return {done: rows.length === 4, seen: {rows: rows.length}};
		})()`),
		chromedp.Evaluate(severityColumnExpr, &before),
		webtest.ClickWhenStill(`.peart-sort-header[data-sort-column="severity"]`),
		webtest.WaitFor("the severity column to change order", `(() => {
			const read = Array.from(document.querySelectorAll(".peart-table tbody tr"))
				.map((tr) => {
					const badge = tr.querySelector(".peart-severity-badge");
					const cls = badge
						? Array.from(badge.classList).find((c) => c.startsWith("peart-severity-badge--"))
						: null;
					return cls ? cls.replace("peart-severity-badge--", "") : "?";
				});
			return {done: read[0] === "info", seen: {order: read}};
		})()`),
		chromedp.Evaluate(severityColumnExpr, &after),
	); err != nil {
		t.Fatalf("chromedp.Run (click severity): %v", err)
	}

	wantBefore := []string{"critical", "high", "medium", "info"}
	if strings.Join(before, ",") != strings.Join(wantBefore, ",") {
		t.Fatalf("before the click the column reads %v, want %v: the comparison below is only"+
			" meaningful against a known starting order", before, wantBefore)
	}
	if !isReverseOf(after, before) {
		t.Errorf("clicking Severity gave %v; want the reverse of %v. Severity already orders this"+
			" table, so a click asks to turn it around, and an implementation that re-applies the"+
			" order it already had leaves the screen exactly as it was and looks broken to the"+
			" person who clicked", after, before)
	}
	watcher.Assert(t)
}

// TestPortalFindingsSortSeverityReturnsToGravityFromAnotherColumn is criterion 3. Inverting is the
// right answer only when severity is already the active column; arriving from Title it has to sort,
// worst first. Without this, "Severity only ever toggles" would pass criterion 2 perfectly.
func TestPortalFindingsSortSeverityReturnsToGravityFromAnotherColumn(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	publishFindingWithSeverity(t, app, tenant.EngagementID, "Crítico", domain.SeverityCritical)
	publishFindingWithSeverity(t, app, tenant.EngagementID, "Informativo", domain.SeverityInfo)
	publishFindingWithSeverity(t, app, tenant.EngagementID, "Médio", domain.SeverityMedium)

	ctx, watcher := newBrowserContext(t)

	var afterTitle, afterSeverity []string
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+tenant.EngagementID),
		webtest.WaitFor("the findings table with every seeded finding", `(() => {
			const rows = document.querySelectorAll(".peart-table tbody tr");
			return {done: rows.length === 4, seen: {rows: rows.length}};
		})()`),
		webtest.ClickWhenStill(`.peart-sort-header[data-sort-column="title"]`),
		webtest.WaitFor("the table to be ordered by title", `(() => {
			const th = Array.from(document.querySelectorAll(".peart-table thead th"))
				.find((c) => c.querySelector('[data-sort-column="title"]'));
			return {done: th !== undefined && th.getAttribute("aria-sort") === "ascending",
				seen: {ariaSort: th ? th.getAttribute("aria-sort") : "no title header"}};
		})()`),
		chromedp.Evaluate(severityColumnExpr, &afterTitle),
		webtest.ClickWhenStill(`.peart-sort-header[data-sort-column="severity"]`),
		webtest.WaitFor("the table to be back on gravity, worst first", `(() => {
			const read = Array.from(document.querySelectorAll(".peart-table tbody tr"))
				.map((tr) => {
					const badge = tr.querySelector(".peart-severity-badge");
					const cls = badge
						? Array.from(badge.classList).find((c) => c.startsWith("peart-severity-badge--"))
						: null;
					return cls ? cls.replace("peart-severity-badge--", "") : "?";
				});
			return {done: read[0] === "critical", seen: {order: read}};
		})()`),
		chromedp.Evaluate(severityColumnExpr, &afterSeverity),
	); err != nil {
		t.Fatalf("chromedp.Run (title then severity): %v", err)
	}

	want := []string{"critical", "high", "medium", "info"}
	if strings.Join(afterSeverity, ",") != strings.Join(want, ",") {
		t.Errorf("coming from Title, clicking Severity gave %v, want %v (gravity, worst first)."+
			" Title had ordered the table as %v, so this is a real move and not a no-op",
			afterSeverity, want, afterTitle)
	}
	if strings.Join(afterTitle, ",") == strings.Join(want, ",") {
		t.Error("ordering by Title produced the same severity column as gravity does, so the" +
			" assertion above cannot tell the two apart; the fixture needs titles whose alphabetical" +
			" order disagrees with severity")
	}
	watcher.Assert(t)
}

// TestPortalFindingsSortKeepsTheOrderAcrossAFilter is criterion 6. Someone who sorted and then
// narrowed the list has not asked to go back to the default.
func TestPortalFindingsSortKeepsTheOrderAcrossAFilter(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	publishFindingWithSeverity(t, app, tenant.EngagementID, "Alfa", domain.SeverityHigh)
	publishFindingWithSeverity(t, app, tenant.EngagementID, "Beta", domain.SeverityHigh)

	ctx, watcher := newBrowserContext(t)

	var beforeFilter, afterFilter []string
	var sortStillActive bool
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+tenant.EngagementID),
		webtest.WaitFor("the findings table", `(() => {
			const rows = document.querySelectorAll(".peart-table tbody tr");
			return {done: rows.length === 3, seen: {rows: rows.length}};
		})()`),
		// Sort descending by identifier, which is the opposite of any default.
		webtest.ClickWhenStill(`.peart-sort-header[data-sort-column="display_id"]`),
		webtest.ClickWhenStill(`.peart-sort-header[data-sort-column="display_id"]`),
		chromedp.Evaluate(idColumnExpr, &beforeFilter),

		// Narrow to high, which leaves three of the four rows but reloads the list from the server.
		// The severity filter is the first select in the filter bar; it carries no id of its own, and
		// giving it one would be a change to the screen this task is not about.
		chromedp.Evaluate(`(() => {
			const sel = document.querySelector(".peart-filter-bar select");
			sel.value = "high";
			sel.dispatchEvent(new Event("change", {bubbles: true}));
		})()`, nil),
		webtest.WaitFor("the filtered list", `(() => {
			const rows = document.querySelectorAll(".peart-table tbody tr");
			return {done: rows.length === 3, seen: {rows: rows.length}};
		})()`),
		chromedp.Evaluate(idColumnExpr, &afterFilter),
		chromedp.Evaluate(`!!document.querySelector('.peart-sort-header--active[data-sort-column="display_id"]')`,
			&sortStillActive),
	); err != nil {
		t.Fatalf("chromedp.Run (sort then filter): %v", err)
	}

	if !sortStillActive {
		t.Error("the identifier column stopped being the active sort after a filter, so the reader" +
			" cannot see which order they are looking at")
	}
	if !sortedDescending(afterFilter) {
		t.Errorf("after filtering the column reads %v, which is not the descending order that was"+
			" asked for before it (%v). Narrowing a list is not asking to reorder it",
			afterFilter, beforeFilter)
	}
	watcher.Assert(t)
}

func sortedAscending(xs []string) bool {
	for i := 1; i < len(xs); i++ {
		if xs[i-1] > xs[i] {
			return false
		}
	}
	return len(xs) > 1
}

func sortedDescending(xs []string) bool {
	for i := 1; i < len(xs); i++ {
		if xs[i-1] < xs[i] {
			return false
		}
	}
	return len(xs) > 1
}

func isReverseOf(got, want []string) bool {
	if len(got) != len(want) || len(got) == 0 {
		return false
	}
	for i := range got {
		if got[i] != want[len(want)-1-i] {
			return false
		}
	}
	return true
}

// TestPortalFindingsSortCoversEverythingTheApiReturned is criterion 5, and what it proves turned out
// to be worth more than what the criterion asked for.
//
// The criterion assumed a page boundary, and when this test was written there was none: the route
// cut the list at limit and said there was nothing more, so client-side sorting could never recover
// a finding the server had dropped, and the server's own order decided which findings a client
// could see at all. This test asserted that cut -- it required the table to hold exactly 50 rows.
//
// The route pages for real now (task WHAT-THE-LIST-LEAVES-OUT-IT-ANNOUNCES), so nothing is dropped
// and the browser holds every published finding. The assertion is stronger for it, and for the
// first time it proves what its own name claims: the sort covers everything the API returned, which
// is now the whole list rather than whatever fitted in one page.
//
// What the default order is worth changed with it, and that is worth being exact about. It no
// longer decides whether a client can see a critical finding, because nothing falls off any end. It
// decides what they read first, over fifty-odd rows they would otherwise have to hunt through,
// which was always the criterion's actual subject.
func TestPortalFindingsSortCoversEverythingTheApiReturned(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	// The seed's own published finding is high, so it lands between the criticals and the lows.
	for i := 0; i < 50; i++ {
		publishFindingWithSeverity(t, app, tenant.EngagementID, fmt.Sprintf("Baixo %02d", i), domain.SeverityLow)
	}
	for i := 0; i < 5; i++ {
		publishFindingWithSeverity(t, app, tenant.EngagementID, fmt.Sprintf("Critico %d", i), domain.SeverityCritical)
	}

	ctx, watcher := newBrowserContext(t)

	// Fifty lows, five criticals, and the seed's own high: every one of them, across the two pages
	// the route now serves them in.
	const wantRows = 56

	var rowsShown int
	var severities []string
	var afterSort int
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+tenant.EngagementID),
		webtest.WaitFor("the findings table holding every published finding", fmt.Sprintf(`(() => {
			const rows = document.querySelectorAll(".peart-table tbody tr");
			return {done: rows.length === %d, seen: {rows: rows.length}};
		})()`, wantRows)),
		chromedp.Evaluate(`document.querySelectorAll(".peart-table tbody tr").length`, &rowsShown),
		chromedp.Evaluate(severityColumnExpr, &severities),

		// Sorting must not drop or duplicate anything it was given.
		webtest.ClickWhenStill(`.peart-sort-header[data-sort-column="title"]`),
		chromedp.Evaluate(`document.querySelectorAll(".peart-table tbody tr").length`, &afterSort),
	); err != nil {
		t.Fatalf("chromedp.Run (a list past the route's limit): %v", err)
	}

	if rowsShown != wantRows {
		t.Fatalf("the table shows %d rows, want all %d published findings: the sort below is only"+
			" honest over the whole list, and a table holding one page of it would make every"+
			" assertion after this one a claim about the wrong set", rowsShown, wantRows)
	}
	criticals := 0
	for _, s := range severities[:5] {
		if s == "critical" {
			criticals++
		}
	}
	if criticals != 5 {
		t.Errorf("the first five rows are %v, want all five critical. Fifty low findings were"+
			" published before them, so publication order puts every critical fifty rows down a"+
			" list nobody scrolls, which is the whole of what reading the worst first is for",
			severities[:5])
	}
	if afterSort != rowsShown {
		t.Errorf("sorting changed the row count from %d to %d: it must reorder what it was given and"+
			" never drop or duplicate any of it", rowsShown, afterSort)
	}
	watcher.Assert(t)
}
