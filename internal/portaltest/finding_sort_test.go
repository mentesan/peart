// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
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
	if err := chromedp.Run(ctx,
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

// TestPortalFindingsSortBySeverityUsesGravityNotAlphabet is the screen's own half of criterion 2.
// Sorted as text the severities read critical, high, info, low, medium; by gravity info is last.
func TestPortalFindingsSortBySeverityUsesGravityNotAlphabet(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	publishFindingWithSeverity(t, app, tenant.EngagementID, "Crítico", domain.SeverityCritical)
	publishFindingWithSeverity(t, app, tenant.EngagementID, "Informativo", domain.SeverityInfo)
	publishFindingWithSeverity(t, app, tenant.EngagementID, "Médio", domain.SeverityMedium)

	ctx, watcher := newBrowserContext(t)

	var order []string
	if err := chromedp.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+tenant.EngagementID),
		webtest.WaitFor("the findings table with every seeded finding", `(() => {
			const rows = document.querySelectorAll(".peart-table tbody tr");
			return {done: rows.length === 4, seen: {rows: rows.length}};
		})()`),
		webtest.ClickWhenStill(`.peart-sort-header[data-sort-column="severity"]`),
		chromedp.Evaluate(severityColumnExpr, &order),
	); err != nil {
		t.Fatalf("chromedp.Run (sort by severity): %v", err)
	}

	want := []string{"critical", "high", "medium", "info"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Errorf("sorting by severity gave %v, want %v. Sorted as text info lands third, and in a"+
			" quick visual check that reads plausibly enough to survive one", order, want)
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
	if err := chromedp.Run(ctx,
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
// The criterion assumed a page boundary: sort, and something from the last page comes to the top.
// There is no last page. The portal's list route does not paginate at the query layer yet -- it
// takes the whole scoped result and TRUNCATES it at limit (default 50, next_cursor always null,
// internal/portal/handlers_read.go). So client-side sorting can never recover a finding the server
// dropped, and the only thing that decides which ones survive is the order the server sorted them in
// before cutting.
//
// Which is exactly what the default order this task changed does. Fifty low findings are published
// first and five critical ones after them. Ordered by publication date, as it was, the fifty lows
// fill the limit and every critical falls off the end: a client with a busy engagement would not
// have seen a single critical finding on this screen. Ordered worst-first, the criticals are the
// first five rows.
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

	var rowsShown int
	var severities []string
	var afterSort int
	if err := chromedp.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+tenant.EngagementID),
		webtest.WaitFor("the findings table filled to the route's own limit", `(() => {
			const rows = document.querySelectorAll(".peart-table tbody tr");
			return {done: rows.length === 50, seen: {rows: rows.length}};
		})()`),
		chromedp.Evaluate(`document.querySelectorAll(".peart-table tbody tr").length`, &rowsShown),
		chromedp.Evaluate(severityColumnExpr, &severities),

		// Sorting must not drop or duplicate anything it was given.
		webtest.ClickWhenStill(`.peart-sort-header[data-sort-column="title"]`),
		chromedp.Evaluate(`document.querySelectorAll(".peart-table tbody tr").length`, &afterSort),
	); err != nil {
		t.Fatalf("chromedp.Run (a list past the route's limit): %v", err)
	}

	if rowsShown != 50 {
		t.Fatalf("the table shows %d rows, want the route's own limit of 50: the rest of this test is"+
			" about which 50 those are", rowsShown)
	}
	criticals := 0
	for _, s := range severities[:5] {
		if s == "critical" {
			criticals++
		}
	}
	if criticals != 5 {
		t.Errorf("the first five rows are %v, want all five critical. The server truncates at 50 and"+
			" sorts before it cuts, so the order it sorts in decides which findings a client can see"+
			" at all -- published-date order would have filled the limit with lows and dropped every"+
			" critical off the end", severities[:5])
	}
	if afterSort != rowsShown {
		t.Errorf("sorting changed the row count from %d to %d: it must reorder what it was given and"+
			" never drop or duplicate any of it", rowsShown, afterSort)
	}
	watcher.Assert(t)
}
