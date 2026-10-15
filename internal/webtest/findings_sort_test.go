// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// pageSize is what the findings list asks for per request. Seeding past it is what makes the
// difference between ordering on the server and ordering in the browser observable at all: with one
// page loaded, the two are indistinguishable.
const pageSize = 50

// seedPastOnePage creates enough low-severity findings to fill more than one page, then one critical
// finding last.
//
// Last on purpose: the default order is display_id, which is the seq column, so the newest finding
// is on the final page. A browser that sorted what it had already loaded could never bring it to the
// top, and that is exactly the assertion below.
func seedPastOnePage(t *testing.T, app *App) string {
	t.Helper()
	ctx := context.Background()
	for i := 0; i < pageSize+5; i++ {
		if _, err := app.Store.CreateFinding(ctx, app.Demo.EngagementID, store.FindingInput{
			AssetID: app.Demo.AssetID, Title: fmt.Sprintf("Achado de enchimento %02d", i),
			Severity: domain.SeverityInfo,
		}, nil); err != nil {
			t.Fatalf("CreateFinding(filler %d): %v", i, err)
		}
	}
	worst, err := app.Store.CreateFinding(ctx, app.Demo.EngagementID, store.FindingInput{
		AssetID: app.Demo.AssetID, Title: "O pior achado, criado por último", Severity: domain.SeverityCritical,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding(worst): %v", err)
	}

	// The demo seed creates one finding per severity, so there is already a critical, and it carries
	// the lowest seq: in severity order the tie-break would put it first and the one created here
	// second. Lowering it leaves exactly one critical in the engagement, which is what lets the
	// assertion name a single first row instead of "one of the two".
	demoCritical := app.Demo.FindingID[domain.SeverityCritical]
	existing, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, demoCritical)
	if err != nil {
		t.Fatalf("GetFinding(demo critical): %v", err)
	}
	if _, err := app.Store.UpdateFinding(ctx, app.Demo.EngagementID, demoCritical, store.FindingInput{
		AssetID: existing.AssetID, Title: existing.Title, Severity: domain.SeverityLow,
	}); err != nil {
		t.Fatalf("UpdateFinding(demo critical to low): %v", err)
	}
	return worst.DisplayID
}

// findingsRows is what the overview table shows, read as the display ids in the order on screen.
type findingsRows struct {
	IDs   []string `json:"ids"`
	Count int      `json:"count"`
}

func readRows(ctx context.Context, t *testing.T) findingsRows {
	t.Helper()
	var got findingsRows
	const expr = `(() => {
		const rows = [...document.querySelectorAll("peart-findings-list .peart-findings-overview-row")];
		const ids = rows.map((r) => r.querySelector("td")?.textContent?.trim() ?? "?");
		return { ids, count: rows.length };
	})()`
	if err := browserrun.Run(ctx, chromedp.Evaluate(expr, &got)); err != nil {
		t.Fatalf("read the rows: %v", err)
	}
	return got
}

// openFindings loads the findings screen and waits for the first page to be on screen.
func openFindings(app *App) chromedp.Tasks {
	return chromedp.Tasks{
		chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID),
		WaitFor("the first page of findings to be listed", `({
			done: document.querySelectorAll(
				"peart-findings-list .peart-findings-overview-row").length >= 50,
			seen: {rows: document.querySelectorAll(
				"peart-findings-list .peart-findings-overview-row").length},
		})`),
	}
}

// sortByHeader clicks a sortable header and waits for the list to come back from the server.
//
// The wait is on the first row's identifier changing, which is the signal the assertion reads, not
// on a row count or on time: the count is the same before and after, and a wait on it would be
// satisfied by the old list still being on screen.
func sortByHeader(column, firstBefore string) chromedp.Tasks {
	return chromedp.Tasks{
		ClickWhenStill(fmt.Sprintf(`peart-findings-list button[data-sort=%q]`, column)),
		WaitFor("the list to come back ordered by "+column, fmt.Sprintf(`((() => {
			const first = document.querySelector(
				"peart-findings-list .peart-findings-overview-row td")?.textContent?.trim() ?? "";
			return { done: first !== "" && first !== %q, seen: { first } };
		})())`, firstBefore)),
	}
}

// TestSeverityHeaderOrdersTheWholeListNotThePageLoaded is criterion 1 of task
// THE-HEADERS-ORDER-THE-WHOLE-LIST, and it is the one that separates ordering on the server from
// ordering in the browser.
//
// The worst finding is created last, so in the default display_id order it sits on a later page and
// is not among the rows the browser has. Clicking Severidade has to put it on the first line, which
// only a server-side order can do: sorting what is loaded would leave it wherever it was, unloaded.
func TestSeverityHeaderOrdersTheWholeListNotThePageLoaded(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	worst := seedPastOnePage(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	if err := browserrun.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin), openFindings(app)); err != nil {
		t.Fatalf("open the findings screen: %v", err)
	}
	before := readRows(ctx, t)
	for _, id := range before.IDs {
		if id == worst {
			t.Fatalf("the worst finding %s is already on the first page in the default order, so this"+
				" test cannot tell a server order from a browser one. Seeding needs more fillers.", worst)
		}
	}

	if err := browserrun.Run(ctx, sortByHeader("severity", before.IDs[0])); err != nil {
		t.Fatalf("sort by severity: %v", err)
	}
	after := readRows(ctx, t)
	if len(after.IDs) == 0 {
		t.Fatal("the list came back empty after sorting by severity")
	}
	if after.IDs[0] != worst {
		t.Errorf("the first row after sorting by severity is %s and the worst finding is %s, which was"+
			" not among the %d rows loaded before the click. A list ordered in the browser can only"+
			" reorder what it already has, so this is what tells the two apart.",
			after.IDs[0], worst, len(before.IDs))
	}
}

// TestChangingTheOrderRestartsThePaging is criterion 2: a cursor is a position in an order, so
// changing the order invalidates the position.
//
// Two pages are loaded before the click, so that a restart that reused the old cursor would be
// visible: the new order would begin wherever the old one had stopped, repeating identifiers or
// leaving a hole. The assertion is on both, because the two failure modes are different sides of
// the same mistake.
func TestChangingTheOrderRestartsThePaging(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seedPastOnePage(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	if err := browserrun.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin), openFindings(app)); err != nil {
		t.Fatalf("open the findings screen: %v", err)
	}
	if err := browserrun.Run(ctx, scrollForAnotherPage()); err != nil {
		t.Fatalf("scroll for a second page: %v", err)
	}
	before := readRows(ctx, t)
	if before.Count <= pageSize {
		t.Fatalf("only %d rows after scrolling, so a second page never arrived and this test would"+
			" pass without exercising what it is about", before.Count)
	}

	if err := browserrun.Run(ctx, sortByHeader("severity", before.IDs[0])); err != nil {
		t.Fatalf("sort by severity: %v", err)
	}
	restarted := readRows(ctx, t)
	if restarted.Count != pageSize {
		t.Errorf("the list has %d rows right after the order changed, want exactly one page of %d: a"+
			" restart rebuilds the pager from nothing, and anything else means the old cursor survived",
			restarted.Count, pageSize)
	}

	// Not fatal if it does not grow: a cursor carried across the change of order is already at the
	// end of the old one, so paging on returns nothing and the rest of the list becomes unreachable.
	// That is the hole, and it is named here rather than left to surface as a wait that timed out.
	grew := scrollForMore(ctx, t)
	paged := readRows(ctx, t)
	if !grew {
		t.Fatalf("the new order would not page past its first %d rows: everything after them is"+
			" unreachable. A cursor is a position in an order, and one carried across a change of order"+
			" points at where the previous order had stopped", paged.Count)
	}
	seen := map[string]int{}
	for _, id := range paged.IDs {
		seen[id]++
	}
	var repeated []string
	for id, n := range seen {
		if n > 1 {
			repeated = append(repeated, fmt.Sprintf("%s x%d", id, n))
		}
	}
	if len(repeated) > 0 {
		t.Errorf("paging on in the new order repeated %v: the cursor is a position in an order and"+
			" was carried across a change of order", repeated)
	}
	if len(seen) != paged.Count {
		t.Errorf("%d rows on screen and %d distinct identifiers", paged.Count, len(seen))
	}
}

// scrollListToBottom scrolls whichever container this screen is currently scrolling.
//
// The overview table has a scroll container of its own and is what the screen shows with nothing
// selected; .peart-findings-list-pane is the master-detail one. Scrolling the wrong element moves
// nothing, and a wait after it would blame the paging for a gesture that never happened.
func scrollListToBottom() chromedp.Action {
	return chromedp.Evaluate(`(() => {
		const pane = document.querySelector("peart-findings-list .peart-findings-overview-scroll")
			?? document.querySelector("peart-findings-list .peart-findings-list-pane");
		if (!pane) return false;
		pane.scrollTop = pane.scrollHeight;
		return true;
	})()`, nil)
}

// scrollForAnotherPage scrolls to the bottom and waits for a page to arrive, failing if none does.
// Setup, for the tests that need a second page on screen before they begin.
func scrollForAnotherPage() chromedp.Tasks {
	var before int
	return chromedp.Tasks{
		chromedp.ActionFunc(func(ctx context.Context) error {
			return chromedp.Evaluate(`document.querySelectorAll(
				"peart-findings-list .peart-findings-overview-row").length`, &before).Do(ctx)
		}),
		scrollListToBottom(),
		chromedp.ActionFunc(func(ctx context.Context) error {
			return WaitFor("the next page to arrive", fmt.Sprintf(`({
				done: document.querySelectorAll(
					"peart-findings-list .peart-findings-overview-row").length > %d,
				seen: {rows: document.querySelectorAll(
					"peart-findings-list .peart-findings-overview-row").length},
			})`, before)).Do(ctx)
		}),
	}
}

// scrollForMore scrolls to the bottom and reports whether more rows arrived, instead of failing.
//
// Its own helper because the two uses want different things from the same gesture: loading a second
// page is setup, and a failure there is a broken test, while paging on after the order changed is
// the measurement, and "nothing more ever came" is a result to name rather than an error to raise.
func scrollForMore(ctx context.Context, t *testing.T) bool {
	t.Helper()
	before := readRows(ctx, t).Count
	if err := browserrun.Run(ctx, scrollListToBottom()); err != nil {
		t.Fatalf("scroll the list: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if readRows(ctx, t).Count > before {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// headerState is what the header row announces about ordering.
type headerState struct {
	Sortable  []string          `json:"sortable"`
	AriaSort  map[string]string `json:"ariaSort"`
	Headers   int               `json:"headers"`
	WithAria  int               `json:"withAria"`
	WithPlain int               `json:"withPlain"`
}

func readHeaders(ctx context.Context, t *testing.T) headerState {
	t.Helper()
	var got headerState
	const expr = `(() => {
		const ths = [...document.querySelectorAll("peart-findings-list thead th")];
		const sortable = [];
		const ariaSort = {};
		let withAria = 0;
		let withPlain = 0;
		for (const th of ths) {
			const button = th.querySelector("button[data-sort]");
			if (button) sortable.push(button.dataset.sort);
			else withPlain += 1;
			const value = th.getAttribute("aria-sort");
			if (value !== null) { withAria += 1; ariaSort[button ? button.dataset.sort : "(no button)"] = value; }
		}
		return { sortable, ariaSort, headers: ths.length, withAria, withPlain };
	})()`
	if err := browserrun.Run(ctx, chromedp.Evaluate(expr, &got)); err != nil {
		t.Fatalf("read the headers: %v", err)
	}
	return got
}

// TestOnlyTheFourServerOrdersAreClickableAndTheActiveOneIsAnnounced is criteria 3 and 4 together,
// because they are the two halves of the same promise: the screen offers exactly the orders the
// server implements, and says which one is in force.
//
// Four and seven rather than "some": a header that looks clickable and is not, or an order offered
// that the allowlist refuses, is the screen promising more than it delivers.
func TestOnlyTheFourServerOrdersAreClickableAndTheActiveOneIsAnnounced(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		WaitFor("the findings table to be on screen", `({
			done: document.querySelectorAll("peart-findings-list thead th").length > 0,
			seen: {headers: document.querySelectorAll("peart-findings-list thead th").length},
		})`),
	); err != nil {
		t.Fatalf("open the findings screen: %v", err)
	}

	got := readHeaders(ctx, t)
	want := []string{"display_id", "severity", "remediation_due_on", "updated_at"}
	if fmt.Sprint(got.Sortable) != fmt.Sprint(want) {
		t.Errorf("the clickable headers are %v, want exactly %v: these are the four orders"+
			" findingSortExprs implements, and offering any other asks the server for what it refuses",
			got.Sortable, want)
	}
	if got.WithPlain != 7 {
		t.Errorf("%d headers are plain text, want 7 of the %d", got.WithPlain, got.Headers)
	}
	if got.WithAria != 1 {
		t.Errorf("%d headers carry aria-sort, want exactly 1: absent is what 'not sorted by this'"+
			" means, so marking more than the active column says nothing", got.WithAria)
	}
	// display_id is the order the screen opens in, and the server's own default, so it is the one
	// that has to be announced before anybody clicks anything.
	if got.AriaSort["display_id"] != "ascending" {
		t.Errorf("aria-sort on the opening column is %q, want \"ascending\": the identifier column is"+
			" ordered by seq ascending and the reader is told which way", got.AriaSort["display_id"])
	}

	if err := browserrun.Run(ctx, ClickWhenStill(`peart-findings-list button[data-sort="severity"]`)); err != nil {
		t.Fatalf("click Severidade: %v", err)
	}
	if err := browserrun.Run(ctx, WaitFor("severity to become the announced order", `({
		done: document.querySelector(
			"peart-findings-list thead th[aria-sort]")?.querySelector("button")?.dataset?.sort === "severity",
		seen: {announced: document.querySelector(
			"peart-findings-list thead th[aria-sort]")?.querySelector("button")?.dataset?.sort ?? "(none)"},
	})`)); err != nil {
		t.Fatalf("wait for the announcement to move: %v", err)
	}
	after := readHeaders(ctx, t)
	if after.WithAria != 1 {
		t.Errorf("%d headers carry aria-sort after the click, want exactly 1", after.WithAria)
	}
	// Worst first is what the reader sees in the column, whatever the rank numbers do underneath.
	if after.AriaSort["severity"] != "descending" {
		t.Errorf("aria-sort on Severidade is %q, want \"descending\": the column shows the worst at the"+
			" top, and announcing the rank's own ascending order would announce something nobody sees",
			after.AriaSort["severity"])
	}
}

// TestTheChosenOrderSurvivesOpeningAFinding is what criterion 6 can actually be, and the gap is
// reported rather than papered over.
//
// Criterion 6 asks for a finding to be selected and then the order changed. That is not reachable on
// this screen: render() switches on !_selectedId && !_creating, so the overview table and its headers
// exist only while nothing is selected, and the master-detail view that replaces it has a narrow
// list with no header row. With a finding open there is no header to click.
//
// What contract 8 is really protecting is that an order change does not disturb the selection, and
// structurally it cannot: _sortBy goes through _reload(), whose own contract is that it never
// touches _selectedId. The reachable half of that, and the one a reader would notice breaking, is
// the other direction: the order chosen before opening a finding is still in force on coming back,
// across the very render switch that makes the criterion unreachable.
func TestTheChosenOrderSurvivesOpeningAFinding(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	worst := seedPastOnePage(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	// Narrow, and that is itself part of what this test reports. Above 900px the back control is
	// display:none, because the list column stays visible beside the detail, so once a finding is
	// open there is no way back to the overview table in that layout at all: its headers are
	// reachable only before the first selection of a page load. The round trip this test needs
	// exists in the narrow layout, which is a real one, so it runs there.
	if err := browserrun.Run(ctx, chromedp.EmulateViewport(800, 900)); err != nil {
		t.Fatalf("narrow the viewport: %v", err)
	}

	if err := browserrun.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin), openFindings(app)); err != nil {
		t.Fatalf("open the findings screen: %v", err)
	}
	before := readRows(ctx, t)
	if err := browserrun.Run(ctx, sortByHeader("severity", before.IDs[0])); err != nil {
		t.Fatalf("sort by severity: %v", err)
	}
	sorted := readRows(ctx, t)
	if sorted.IDs[0] != worst {
		t.Fatalf("the first row is %s and the worst finding is %s, so this test is not starting from"+
			" the state it means to", sorted.IDs[0], worst)
	}

	if err := browserrun.Run(ctx,
		ClickWhenStill(`peart-findings-list .peart-findings-overview-row`),
		WaitFor("the finding to open in the detail pane", `({
			done: !!document.querySelector("peart-finding-editor .peart-finding-id-chip"),
			seen: {chip: document.querySelector(
				"peart-finding-editor .peart-finding-id-chip")?.textContent?.trim() ?? "(none)"},
		})`),
	); err != nil {
		t.Fatalf("open the first finding: %v", err)
	}

	// While it is open there is no header at all, which is the fact the comment above reports.
	var headers int
	if err := browserrun.Run(ctx, chromedp.Evaluate(
		`document.querySelectorAll("peart-findings-list thead th").length`, &headers)); err != nil {
		t.Fatalf("count the headers with a finding open: %v", err)
	}
	if headers != 0 {
		t.Errorf("%d headers are on screen with a finding open. If the overview table now coexists with"+
			" the detail pane, criterion 6 of THE-HEADERS-ORDER-THE-WHOLE-LIST became reachable and"+
			" should be asserted directly instead of through this test", headers)
	}

	if err := browserrun.Run(ctx,
		ClickWhenStill(`peart-findings-list .peart-findings-detail-back`),
		WaitFor("the overview table to come back", `({
			done: document.querySelectorAll("peart-findings-list thead th").length > 0,
			seen: {headers: document.querySelectorAll("peart-findings-list thead th").length},
		})`),
	); err != nil {
		t.Fatalf("go back to the list: %v", err)
	}

	back := readHeaders(ctx, t)
	if back.AriaSort["severity"] != "descending" {
		t.Errorf("the announced order after coming back is %v, want severity still descending: the"+
			" chosen order is view state and opening a finding is not a request to forget it", back.AriaSort)
	}
	again := readRows(ctx, t)
	if len(again.IDs) == 0 || again.IDs[0] != worst {
		t.Errorf("the first row after coming back is %q, want the worst finding %s: the list came back"+
			" in a different order from the one that was chosen", firstOf(again.IDs), worst)
	}
}

// firstOf names the first identifier, or says there was none, so a failure reads as itself.
func firstOf(ids []string) string {
	if len(ids) == 0 {
		return "(no rows)"
	}
	return ids[0]
}

// rollupCalls counts how many times the header rollup ran, read back from the page.
type rollupCalls struct {
	Calls int `json:"calls"`
}

// TestChangingTheOrderDoesNotRedoTheHeaderRollup is criterion 5.
//
// The header counts are per severity over the whole engagement and do not depend on order, and
// _loadHeaderRollup walks every page of findings to build them. Redoing that on each header click is
// waste that grows with the engagement.
//
// The method is instrumented rather than the requests counted. Wrapping window.fetch does not
// intercept this application's own calls, which is already written down in this suite, and a counter
// that silently sees nothing would make this test pass for the wrong reason.
func TestChangingTheOrderDoesNotRedoTheHeaderRollup(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seedPastOnePage(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	if err := browserrun.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin), openFindings(app)); err != nil {
		t.Fatalf("open the findings screen: %v", err)
	}
	// Counting starts once the screen has settled, so the load's own rollup is not charged to the
	// click. The wrapper is installed on the element itself and still calls through, so the screen
	// behaves exactly as it would without it.
	if err := browserrun.Run(ctx, chromedp.Evaluate(`(() => {
		const list = document.querySelector("peart-findings-list");
		window.__rollups = 0;
		const real = list._loadHeaderRollup.bind(list);
		list._loadHeaderRollup = (...args) => { window.__rollups += 1; return real(...args); };
		return true;
	})()`, nil)); err != nil {
		t.Fatalf("instrument the rollup: %v", err)
	}

	before := readRows(ctx, t)
	if err := browserrun.Run(ctx, sortByHeader("severity", before.IDs[0])); err != nil {
		t.Fatalf("sort by severity: %v", err)
	}

	var counted rollupCalls
	if err := browserrun.Run(ctx, chromedp.Evaluate(`({ calls: window.__rollups })`, &counted)); err != nil {
		t.Fatalf("read the rollup counter: %v", err)
	}
	if counted.Calls != 0 {
		t.Errorf("changing the order ran the header rollup %d time(s), want 0: those counts are per"+
			" severity over the whole engagement and do not depend on order, and the rollup walks every"+
			" page to build them", counted.Calls)
	}
}

// overviewOnScreen reports whether the overview table, and so its sortable headers, is rendered.
func overviewOnScreen(ctx context.Context, t *testing.T) bool {
	t.Helper()
	var headers int
	if err := browserrun.Run(ctx, chromedp.Evaluate(
		`document.querySelectorAll("peart-findings-list thead th").length`, &headers)); err != nil {
		t.Fatalf("count the headers: %v", err)
	}
	return headers > 0
}

// TestTheOverviewIsReachableFromTheDetailInTheWideLayout is task
// THE-OVERVIEW-IS-REACHABLE-IN-EVERY-LAYOUT, and it runs wide on purpose: the narrow layout already
// had this and the wide one did not.
//
// Above 900px the control was display:none, on the sound-sounding ground that the list column stays
// visible beside the detail so "back" had nowhere to go. What that missed is that the overview table
// is not the list column: it is the only place the eleven headers live, and four of them order the
// whole list. So opening a finding cost the ability to reorder until the page was reloaded, which is
// the flow this exists to unblock: triage by severity, open a finding, work on it, then go and check
// deadlines by Atraso.
//
// One test for the whole sequence, because the sequence is the property. Each step alone would pass
// against a control that reached the overview and lost the order, or kept the order and refused a
// new one.
func TestTheOverviewIsReachableFromTheDetailInTheWideLayout(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	worst := seedPastOnePage(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	// Comfortably past the 900px breakpoint, so the control is being read in the layout where it
	// used to be hidden rather than in the one that always had it.
	if err := browserrun.Run(ctx, chromedp.EmulateViewport(1400, 900)); err != nil {
		t.Fatalf("widen the viewport: %v", err)
	}
	if err := browserrun.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin), openFindings(app)); err != nil {
		t.Fatalf("open the findings screen: %v", err)
	}

	before := readRows(ctx, t)
	if err := browserrun.Run(ctx, sortByHeader("severity", before.IDs[0])); err != nil {
		t.Fatalf("sort by severity: %v", err)
	}
	if first := readRows(ctx, t).IDs[0]; first != worst {
		t.Fatalf("the first row after sorting by severity is %s, want the worst finding %s: this test"+
			" is not starting from the state it means to", first, worst)
	}

	if err := browserrun.Run(ctx,
		ClickWhenStill(`peart-findings-list .peart-findings-overview-row`),
		WaitFor("the finding to open in the detail pane", `({
			done: !!document.querySelector("peart-finding-editor .peart-finding-id-chip"),
			seen: {chip: document.querySelector(
				"peart-finding-editor .peart-finding-id-chip")?.textContent?.trim() ?? "(none)"},
		})`),
	); err != nil {
		t.Fatalf("open a finding: %v", err)
	}
	if overviewOnScreen(ctx, t) {
		t.Fatal("the overview table is on screen with a finding open. That is not what this screen" +
			" does today, and if it became so, criterion 6 of THE-HEADERS-ORDER-THE-WHOLE-LIST turned" +
			" reachable and should be asserted directly")
	}

	// Criterion 1: the control exists up here and leads to the overview.
	if err := browserrun.Run(ctx,
		ClickWhenStill(`peart-findings-list .peart-findings-detail-back`),
		WaitFor("the overview table to come back", `({
			done: document.querySelectorAll("peart-findings-list thead th").length > 0,
			seen: {headers: document.querySelectorAll("peart-findings-list thead th").length},
		})`),
	); err != nil {
		t.Fatalf("reach the overview from the detail in the wide layout: %v", err)
	}

	// Criterion 4: the selection is cleared, which is why the overview is what appears. Measured
	// rather than assumed, because it is the contract that keeps one piece of state deciding one
	// thing.
	var stillOpen bool
	if err := browserrun.Run(ctx, chromedp.Evaluate(
		`!!document.querySelector("peart-finding-editor")`, &stillOpen)); err != nil {
		t.Fatalf("read the detail pane: %v", err)
	}
	if stillOpen {
		t.Error("a finding is still open after reaching the overview: the control clears the selection," +
			" and the overview appearing at all depends on nothing being selected")
	}

	// Criterion 2: the order chosen before opening is still in force.
	back := readHeaders(ctx, t)
	if back.AriaSort["severity"] != "descending" {
		t.Errorf("the announced order after coming back is %v, want severity still descending", back.AriaSort)
	}
	if first := readRows(ctx, t).IDs[0]; first != worst {
		t.Errorf("the first row after coming back is %q, want the worst finding %s", first, worst)
	}

	// Criterion 3: and a different order can now be asked for, which is what the ticket exists for.
	if err := browserrun.Run(ctx, sortByHeader("display_id", worst)); err != nil {
		t.Fatalf("change the order after coming back: %v", err)
	}
	after := readRows(ctx, t)
	if after.IDs[0] == worst {
		t.Errorf("the first row is still %s after asking for display_id order: reaching the overview"+
			" is only worth something if the headers there work", worst)
	}
	if got := readHeaders(ctx, t).AriaSort["display_id"]; got != "ascending" {
		t.Errorf("aria-sort on the identifier column is %q after the second sort, want \"ascending\"", got)
	}
}

// TestTheOverviewControlIsNamedAndReachableByKeyboard is criteria 5 and 6.
//
// The name is the destination and not the gesture: above 900px the list never left the screen, so
// "back" would describe nothing a reader can see, while the overview is exactly where the control
// goes. The same name serves both layouts, because the destination is the same in both; what differs
// is whether the word is painted beside the glyph.
func TestTheOverviewControlIsNamedAndReachableByKeyboard(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	if err := browserrun.Run(ctx, chromedp.EmulateViewport(1400, 900)); err != nil {
		t.Fatalf("widen the viewport: %v", err)
	}
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		WaitFor("the findings table to be on screen", `({
			done: document.querySelectorAll(
				"peart-findings-list .peart-findings-overview-row").length > 0,
			seen: {rows: document.querySelectorAll(
				"peart-findings-list .peart-findings-overview-row").length},
		})`),
		ClickWhenStill(`peart-findings-list .peart-findings-overview-row`),
		WaitFor("the finding to open", `({
			done: !!document.querySelector("peart-findings-list .peart-findings-detail-back"),
			seen: {control: !!document.querySelector("peart-findings-list .peart-findings-detail-back")},
		})`),
	); err != nil {
		t.Fatalf("open a finding: %v", err)
	}

	var named struct {
		Label   string `json:"label"`
		Tag     string `json:"tag"`
		Visible bool   `json:"visible"`
		Text    string `json:"text"`
	}
	if err := browserrun.Run(ctx, chromedp.Evaluate(`(() => {
		const b = document.querySelector("peart-findings-list .peart-findings-detail-back");
		const box = b.getBoundingClientRect();
		return {
			label: b.getAttribute("aria-label") ?? "",
			tag: b.tagName.toLowerCase(),
			visible: box.width > 0 && box.height > 0,
			text: b.querySelector(".peart-findings-detail-back-label")?.textContent?.trim() ?? "",
		};
	})()`, &named)); err != nil {
		t.Fatalf("read the control: %v", err)
	}
	if !named.Visible {
		t.Fatal("the control has no box in the wide layout, so nobody can click it")
	}
	if named.Tag != "button" {
		t.Errorf("the control is a <%s>, want a button: that is what makes it focusable and operable"+
			" from the keyboard without this component reimplementing either", named.Tag)
	}
	// The destination, not the gesture. A label reading "back" would be describing a movement the
	// wide layout does not make, since the list column never left.
	for _, want := range []string{named.Label, named.Text} {
		if want == "" {
			t.Errorf("the control has an empty name or label: %+v", named)
			continue
		}
		if !strings.Contains(strings.ToLower(want), "overview") &&
			!strings.Contains(strings.ToLower(want), "visão geral") {
			t.Errorf("the control is named %q, which names neither the destination nor anything a"+
				" reader could act on", want)
		}
	}

	// Operated from the keyboard, not merely focusable: focus it and press Enter.
	if err := browserrun.Run(ctx,
		chromedp.Focus(`peart-findings-list .peart-findings-detail-back`, chromedp.ByQuery),
		chromedp.Evaluate(`document.activeElement?.classList?.contains("peart-findings-detail-back")`, &named.Visible),
	); err != nil {
		t.Fatalf("focus the control: %v", err)
	}
	if !named.Visible {
		t.Fatal("the control did not take focus, so it cannot be reached by keyboard")
	}
	if err := browserrun.Run(ctx,
		chromedp.KeyEvent("\r"),
		WaitFor("the overview table to come back after Enter", `({
			done: document.querySelectorAll("peart-findings-list thead th").length > 0,
			seen: {headers: document.querySelectorAll("peart-findings-list thead th").length},
		})`),
	); err != nil {
		t.Fatalf("activate the control from the keyboard: %v", err)
	}
}
