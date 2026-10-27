// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// This file covers web/findings.html's own master-detail screen (task FINDINGS-REDESIGN), which
// replaced the table-that-opened-a-drawer-over-itself findings-list.js used to be -- see that file's
// own doc comment for the shape. Three tests this file used to carry are gone, not rewritten, because
// the feature they proved no longer exists to prove:
//
//   - Multi-row expand/collapse (task 13.2, "duas linhas abertas ao mesmo tempo"): a single
//     always-visible detail pane replaced the accordion it approximated; there is only ever one row
//     expanded now, by construction, so "two expanded at once" is not a reachable state.
//   - The read-only expand preview's own separate, non-mutating evidence view, contrasted with a
//     writable one behind Edit: the docked detail pane mounts the very same peart-evidence-annotator
//     findings.html's own peart-finding-editor already reuses for finding.html and Cockpit (never
//     readonly there either), so there is no longer a second, read-only evidence surface to compare
//     against. TestEvidenceThumbnailShowsInlineOverBrowser (evidence_test.go) already proves the
//     thumbnail shows the instant a finding is selected, no separate action needed.
//   - Task 16.4's own "recent, then load more" default view and its RECENT_LIMIT: infinite scroll
//     (item 2) already shows the whole filtered list without dumping it in one page, which was the
//     entire reason that default existed. TestFindingsListInfiniteScrollLoadsNextPageOverBrowser below
//     is its replacement.
//   - The per-row Expand/Collapse content preview's own stale-cache bug and its dedicated regression
//     test: that risk lived in _expandedContent, a Map findings-list.js kept to avoid refetching a
//     row's content on every reopen. The new architecture has no equivalent cache -- reselecting a
//     finding (arrows or a row click) always changes peart-finding-editor's own finding-id attribute,
//     and its willUpdate (task FINDINGS-REDESIGN) always reloads on that change -- so the bug class
//     the old test caught cannot recur by construction, not just by discipline.
//
// Neither the row's own Delete button nor its own publication-state cell survived either, though
// both capabilities did: a draft's delete and a publish both now go through the docked detail pane
// (TestFindingsListDeleteFromDetailPaneOverBrowser, TestFindingsListPublishFromDetailPaneOverBrowser
// below) rather than a button embedded in the row itself -- the mockup this redesign followed put
// nothing but id, title, a severity badge and the technique count chip on a row, on purpose, since
// the always-visible detail pane one click away is what a wide button grid inside a single-line row
// used to approximate.

// TestFindingsListRendersSeededFindings is task 8.6's own required proof, carried forward by task
// FINDINGS-REDESIGN: web/findings.html, served by a real App, lists the real findings SeedDemo
// created -- one row per severity -- through web/js/components/findings-list.js's own infinite
// scroll pager, with zero CSP violations or console errors. There is no "recent" view to switch out
// of anymore (see this file's own doc comment): every seeded finding is already on the page.
//
// Task FINDINGS-LAYOUT-OVERVIEW makes the overview table (.peart-findings-overview-row) the entry
// state this reads its row count from, not the narrow master-detail list -- nothing here selects a
// finding, so the master-detail list never mounts at all.
func TestFindingsListRendersSeededFindings(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var rowCount int
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-overview-row").length`, &rowCount),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if rowCount != len(app.Demo.FindingID) {
		t.Errorf("rendered %d rows, want %d (one per seeded severity)", rowCount, len(app.Demo.FindingID))
	}
	watcher.Assert(t)
}

// TestFindingsListSeverityFilterNarrowsResults exercises the plan's own acceptance line ("filtro por
// severidade, classe e estado") against the severity half: checking exactly one severity box must
// leave exactly the one seeded finding of that severity in the overview table (task
// FINDINGS-LAYOUT-OVERVIEW's own entry-state table, .peart-findings-overview-row, shown here since
// nothing is selected). Item 2's own "mudar um filtro reinicia a lista" no longer has an
// auto-selected row to prove itself against -- FINDINGS-LAYOUT-OVERVIEW retires first-page
// auto-selection along with the toolbar it used to live beside -- so what is left to check is the
// filtered count and that the one remaining row is really the critical one, not a different filter
// bug that happened to also leave one row.
func TestFindingsListSeverityFilterNarrowsResults(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var rowCount int
	var badgeSeverity string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		// The severity filter (task 15.5, joined by class/state in task 16.3) is portalled into the
		// page header, not this element's own light DOM: #findings-header-filters
		// button:has(peart-severity-badge[severity="critical"]) finds the chip by the severity it
		// carries, independent of its own label text or locale.
		ClickWhenStill(`#findings-header-filters button:has(peart-severity-badge[severity="critical"])`),
		chromedp.Poll(`document.querySelectorAll(".peart-findings-overview-row").length === 1`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-overview-row").length`, &rowCount),
		chromedp.Evaluate(
			`document.querySelector(".peart-findings-overview-row peart-severity-badge")?.getAttribute("severity")`,
			&badgeSeverity,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if rowCount != 1 {
		t.Errorf("overview rows after checking severity=critical = %d, want 1", rowCount)
	}
	if badgeSeverity != "critical" {
		t.Errorf("the one remaining row's own severity badge = %q, want %q", badgeSeverity, "critical")
	}
	watcher.Assert(t)
}

// TestFindingsListEmptyStateOffersClearFilters exercises the empty-with-exit-action state
// (docs/ux-flows.md section 2) for real: filtering to a class no seeded finding has must show the
// empty message and a working "Limpar filtros" action that brings every row back.
func TestFindingsListEmptyStateOffersClearFilters(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Task FINDINGS-LAYOUT-OVERVIEW: nothing here ever selects a row, so this stays in the overview
	// table (.peart-findings-overview-row) throughout -- both the empty state and the row count after
	// clearing filters are read from it, never the master-detail .peart-findings-row this test never
	// enters.
	var afterFilterRows, afterClearRows int
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		// Every seeded finding is class=vulnerability; "observation" must yield nothing.
		chromedp.Evaluate(`(() => {
			const select = document.querySelector('select[name="class"]');
			select.value = "observation";
			select.dispatchEvent(new Event("change", { bubbles: true }));
		})()`, nil),
		chromedp.WaitVisible(".peart-list-state--empty", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-overview-row").length`, &afterFilterRows),
		ClickWhenStill(".peart-findings-clear-filters"),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-overview-row").length`, &afterClearRows),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if afterFilterRows != 0 {
		t.Errorf("rows while class=observation filter is active = %d, want 0", afterFilterRows)
	}
	if afterClearRows != len(app.Demo.FindingID) {
		t.Errorf("rows after clearing filters = %d, want %d", afterClearRows, len(app.Demo.FindingID))
	}
	watcher.Assert(t)
}

// TestFindingsListMissingEngagementShowsError is the page-level error state a filter or fetch
// failure does not otherwise cover: navigating with no engagement in the query string at all must
// show a clear message, not a blank page or a JavaScript exception.
func TestFindingsListMissingEngagementShowsError(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var errorText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html"),
		chromedp.WaitVisible(".peart-list-state--error", chromedp.ByQuery),
		chromedp.Text(".peart-list-state--error", &errorText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(errorText, "No engagement selected") {
		t.Errorf("error state text = %q, want it to mention the missing engagement", errorText)
	}
	watcher.Assert(t)
}

// TestFindingsListMasterDetailIndependentScrollOverBrowser is item 1's own structural proof: the
// screen itself is a fixed-height frame (app-page--fixed/app-content--findings, shell.css, mirroring
// task FINAL-5a's cockpit frame) -- the document never grows past the viewport -- while the list pane
// and the detail pane each scroll on their own (components.css' own overflow-y: auto on both).
func TestFindingsListMasterDetailIndependentScrollOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var pageScrollHeight, viewportHeight float64
	var listOverflowY, detailOverflowY string
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		// Task FINDINGS-LAYOUT-OVERVIEW retired first-page auto-selection: arriving with nothing
		// selected now shows the wide overview table, not the master-detail split this test is about,
		// so a row has to be picked explicitly -- any one will do, this test only checks scroll CSS.
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-findings-overview-row").click()`, nil),
		chromedp.WaitVisible(".peart-findings-row", chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-editor", chromedp.ByQuery),
		chromedp.Evaluate(`document.documentElement.scrollHeight`, &pageScrollHeight),
		chromedp.Evaluate(`window.innerHeight`, &viewportHeight),
		chromedp.Evaluate(`getComputedStyle(document.querySelector(".peart-findings-list-pane")).overflowY`, &listOverflowY),
		// task FINDINGS-DETAIL-STICKY-FOOTER moved the detail pane's own scroll from the pane itself
		// (overflow: hidden now, so its head and footer actions can hold still) to
		// .peart-findings-detail-body, the child between them -- see
		// TestFindingsDetailHeadAndActionsStayFixedWhileBodyScrollsOverBrowser for that structural
		// proof in full; this test's own concern is narrower, that the detail side scrolls
		// independently of the list side at all, wherever inside it that scroll container now lives.
		chromedp.Evaluate(
			`getComputedStyle(document.querySelector(".peart-findings-detail-body")).overflowY`, &detailOverflowY),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if pageScrollHeight > viewportHeight+2 {
		t.Errorf("document scrollHeight = %v with viewport height %v: the page itself must never grow past"+
			" the viewport", pageScrollHeight, viewportHeight)
	}
	if listOverflowY != "auto" && listOverflowY != "scroll" {
		t.Errorf("list pane overflow-y = %q, want it independently scrollable", listOverflowY)
	}
	if detailOverflowY != "auto" && detailOverflowY != "scroll" {
		t.Errorf("detail body overflow-y = %q, want it independently scrollable", detailOverflowY)
	}
}

// TestFindingsDetailHeadAndActionsStayFixedWhileBodyScrollsOverBrowser is task
// FINDINGS-DETAIL-STICKY-FOOTER's own required structural proof: the docked detail pane's own three
// flex children each hold their assigned role -- .peart-findings-detail-head and
// .peart-findings-detail-actions both flex: none (never sharing the body's own scroll),
// .peart-findings-detail-body the one actual scroll container between them (overflow-y: auto),
// and .peart-findings-detail-pane itself no longer scrolling at all (overflow: hidden, the bug this
// task fixes at the root: a bare `overflow-y: auto` on the pane used to let the whole thing scroll as
// one block, carrying the footer actions off screen with everything else in normal flow). Checked
// against every computed style a regression could quietly touch, not just that the CSS rule text
// exists in the stylesheet -- reverting overflow to the pane, or dropping flex: none from the footer,
// must fail this test, not merely look wrong in a screenshot nobody runs here.
func TestFindingsDetailHeadAndActionsStayFixedWhileBodyScrollsOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var paneOverflow, headFlexGrow, headFlexShrink string
	var bodyOverflowY string
	var actionsFlexGrow, actionsFlexShrink string
	var actionsInsideBody bool
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		// Task FINDINGS-LAYOUT-OVERVIEW retired first-page auto-selection: this test is about the
		// master-detail pane specifically, which now only mounts once a row is picked -- any one, the
		// checks below don't care which finding.
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-findings-overview-row").click()`, nil),
		chromedp.WaitVisible(".peart-findings-row", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-findings-detail-actions", chromedp.ByQuery),
		chromedp.Evaluate(`getComputedStyle(document.querySelector(".peart-findings-detail-pane")).overflow`, &paneOverflow),
		chromedp.Evaluate(
			`getComputedStyle(document.querySelector(".peart-findings-detail-head")).flexGrow`, &headFlexGrow),
		chromedp.Evaluate(
			`getComputedStyle(document.querySelector(".peart-findings-detail-head")).flexShrink`, &headFlexShrink),
		chromedp.Evaluate(
			`getComputedStyle(document.querySelector(".peart-findings-detail-body")).overflowY`, &bodyOverflowY),
		chromedp.Evaluate(
			`getComputedStyle(document.querySelector(".peart-findings-detail-actions")).flexGrow`, &actionsFlexGrow),
		chromedp.Evaluate(
			`getComputedStyle(document.querySelector(".peart-findings-detail-actions")).flexShrink`, &actionsFlexShrink),
		chromedp.Evaluate(
			`!!document.querySelector(".peart-findings-detail-body .peart-findings-detail-actions")`, &actionsInsideBody),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if paneOverflow != "hidden" {
		t.Errorf(
			"detail pane computed overflow = %q, want %q -- it must not scroll as a whole any more", paneOverflow, "hidden",
		)
	}
	if headFlexGrow != "0" || headFlexShrink != "0" {
		t.Errorf("detail head flex-grow/flex-shrink = %q/%q, want 0/0 (flex: none)", headFlexGrow, headFlexShrink)
	}
	if bodyOverflowY != "auto" && bodyOverflowY != "scroll" {
		t.Errorf("detail body overflow-y = %q, want it to be the pane's own scroll container", bodyOverflowY)
	}
	if actionsFlexGrow != "0" || actionsFlexShrink != "0" {
		t.Errorf("detail actions flex-grow/flex-shrink = %q/%q, want 0/0 (flex: none), pinned to the pane's own bottom",
			actionsFlexGrow, actionsFlexShrink)
	}
	if actionsInsideBody {
		t.Error(
			"detail actions is nested inside detail body -- it would scroll away with the content instead of staying fixed",
		)
	}

	// The narrow breakpoint (max-width: 900px) swaps the list pane out for the detail pane entirely
	// via peart-findings-detail-open, a state-driven host class untouched by this task, and also
	// deliberately gives up the fixed-shell frame altogether (shell.css's own app-page--fixed media
	// query: "the page goes back to being a document") -- pinning the pane to viewport height there
	// would stack several few-centimetre scroll containers fighting the page's own scroll. So the
	// actions bar is not expected to stay within the fold at this width the way it does at desktop
	// width; what this checks is only that the pane toggle itself still works and the bar is still
	// really there, in the document, not display:none'd away or otherwise dropped.
	var narrowDisplay string
	var actionsExist bool
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(375, 800),
		chromedp.Evaluate(`getComputedStyle(document.querySelector(".peart-findings-list-pane")).display`, &narrowDisplay),
		chromedp.Evaluate(`!!document.querySelector(".peart-findings-detail-actions")`, &actionsExist),
	); err != nil {
		t.Fatalf("chromedp.Run (narrow viewport): %v", err)
	}
	if narrowDisplay != "none" {
		t.Errorf(
			"list pane display at 375px = %q, want %q: the narrow breakpoint shows one pane at a time", narrowDisplay, "none",
		)
	}
	if !actionsExist {
		t.Error("detail actions is gone at the narrow breakpoint, want it still present in the document")
	}
}

// TestFindingsListInfiniteScrollLoadsNextPageOverBrowser is item 2's own required proof: scrolling
// the list pane near its own bottom asks the pager for another page (findings-list.js's own
// _onListScroll/_loadNextPage, task 8.3's own Page[T] contract), with no "Carregar mais" button
// anywhere on the page. httpapi.DefaultLimit is 50, so this seeds past it -- SeedDemo's own 5 plus 50
// more, 55 total -- to force a genuine second page rather than one that merely could exist.
func TestFindingsListInfiniteScrollLoadsNextPageOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	for i := 0; i < 50; i++ {
		if _, err := app.Store.CreateFinding(context.Background(), app.Demo.EngagementID, store.FindingInput{
			AssetID: app.Demo.AssetID, Title: fmt.Sprintf("Achado extra para scroll %02d", i), Severity: domain.SeverityMedium,
		}, &app.Demo.Admin.UserID); err != nil {
			t.Fatalf("CreateFinding: %v", err)
		}
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Task FINDINGS-LAYOUT-OVERVIEW: nothing here selects a finding, so the pager and its
	// scroll-triggered loading are exercised against the overview table (.peart-findings-overview-row
	// / .peart-findings-overview-scroll) rather than the master-detail list -- _onListScroll and
	// _loadNextPage are the identical, unchanged handlers either container binds to.
	var rowsAfterFirstPage, rowsAfterScroll int
	var noLoadMoreButton bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-findings-overview-row").length >= 50`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-overview-row").length`, &rowsAfterFirstPage),
		chromedp.Evaluate(`!document.querySelector(".peart-findings-load-more")`, &noLoadMoreButton),
		chromedp.Evaluate(`(() => {
			const pane = document.querySelector(".peart-findings-overview-scroll");
			pane.scrollTop = pane.scrollHeight;
			pane.dispatchEvent(new Event("scroll"));
		})()`, nil),
		chromedp.Poll(`document.querySelectorAll(".peart-findings-overview-row").length === 55`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-overview-row").length`, &rowsAfterScroll),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if rowsAfterFirstPage != 50 {
		t.Errorf("rows after the first page = %d, want 50 (httpapi.DefaultLimit)", rowsAfterFirstPage)
	}
	if !noLoadMoreButton {
		t.Error("a .peart-findings-load-more button exists; item 2 replaced it with scroll-triggered loading")
	}
	if rowsAfterScroll != 55 {
		t.Errorf("rows after scrolling near the bottom = %d, want 55 (every seeded finding)", rowsAfterScroll)
	}
}

// TestFindingsListTechniqueBadgeOverBrowser is item 3's own required proof: the list is cheap by
// default -- a finding with no linked technique shows a dashed "no tech." state, and one with links
// shows only their count (server-aggregated, store.TechniqueCountsByFinding) -- and the actual codes
// are fetched on demand, only once the badge is clicked, from the existing per-finding techniques
// route (api.listFindingTechniques), not carried in the list response at all.
func TestFindingsListTechniqueBadgeOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	const linkedTitle = "Achado com duas técnicas vinculadas"

	findingID, err := app.Store.CreateFindingFromTechnique(
		ctx, app.Demo.EngagementID, app.Demo.AssetID, f.stepID, f.techniqueIDs[0],
		store.FindingInput{AssetID: app.Demo.AssetID, Title: linkedTitle, Severity: domain.SeverityHigh},
		&app.Demo.Admin.UserID,
	)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}
	if _, err := app.Store.LinkTechnique(ctx, findingID, f.techniqueIDs[1], f.stepID); err != nil {
		t.Fatalf("LinkTechnique: %v", err)
	}
	links, err := app.Store.ListFindingTechniques(ctx, findingID)
	if err != nil {
		t.Fatalf("ListFindingTechniques: %v", err)
	}
	if len(links) != 2 {
		t.Fatalf("linked techniques = %d, want 2", len(links))
	}

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	var noTechText string
	var badgeText string
	var codesBeforeClick int
	var codesAfterClick []string
	if err := browserrun.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		// Task FINDINGS-LAYOUT-OVERVIEW: this test is about the narrow master-detail list's own row
		// badges (findingsRowExpr, .peart-findings-row), which only mount once something is selected
		// -- which one does not matter here, the list itself shows every row's own badge regardless of
		// which is currently open in the detail pane.
		SelectFindingFromOverview(linkedTitle),
		// A seeded finding with no technique at all shows the dashed empty state, not a "0" count.
		chromedp.Evaluate(
			findingsRowExpr("— critical")+`.querySelector(".peart-findings-techchip--none").textContent.trim()`, &noTechText),
		// The linked finding shows only the count, and nothing under it yet -- the codes are not part
		// of the list payload at all until the badge is actually clicked.
		chromedp.Evaluate(
			findingsRowExpr(linkedTitle)+`.querySelector(".peart-findings-techchip").textContent.trim()`, &badgeText),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-techcodes code").length`, &codesBeforeClick),
		ClickFoundSeeing("the technique chip on the findings row for "+linkedTitle,
			findingsRowExpr(linkedTitle)+`?.querySelector(".peart-findings-techchip")`,
			RowTextsExpr(".peart-findings-row")),
		chromedp.Poll(`document.querySelectorAll(".peart-findings-techcodes code").length === 2`, nil),
		chromedp.Evaluate(
			`Array.from(document.querySelectorAll(".peart-findings-techcodes code")).map((el) => el.textContent)`,
			&codesAfterClick),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if noTechText != "no tech." {
		t.Errorf("technique badge on a finding with none = %q, want %q", noTechText, "no tech.")
	}
	if !strings.Contains(badgeText, "2") {
		t.Errorf("technique badge on a finding with two links = %q, want it to show the count 2", badgeText)
	}
	if codesBeforeClick != 0 {
		t.Errorf("technique codes visible before the badge was clicked = %d, want 0", codesBeforeClick)
	}
	wantCodes := []string{links[0].TechniqueExternalID, links[1].TechniqueExternalID}
	if len(codesAfterClick) != 2 || codesAfterClick[0] != wantCodes[0] || codesAfterClick[1] != wantCodes[1] {
		t.Errorf("technique codes after clicking the badge = %v, want %v", codesAfterClick, wantCodes)
	}
}

// TestFindingsListNavigationArrowsFollowFilteredOrderOverBrowser is item 4's own required proof: the
// "‹ anterior / próximo ›" arrows in the detail header walk the current filtered list order, not the
// whole unfiltered engagement, and show the pentester's own position in it ("N of M", locale key
// findingsList.positionLabel). Filtering to severity=high leaves exactly one finding, so both arrows
// must be disabled and the position must read "1 of 1"; clearing the filter brings the rest back and
// the next arrow must be able to reach them.
func TestFindingsListNavigationArrowsFollowFilteredOrderOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var positionAlone string
	var prevDisabledAlone, nextDisabledAlone bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		// Task FINDINGS-LAYOUT-OVERVIEW retired first-page auto-selection: arriving with nothing
		// selected shows the overview table, not the master-detail this test needs -- filtering down
		// to the one high-severity finding there first, then clicking that one remaining row, is what
		// enters master-detail on it deterministically.
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		ClickWhenStill(`#findings-header-filters button:has(peart-severity-badge[severity="high"])`),
		chromedp.Poll(`document.querySelectorAll(".peart-findings-overview-row").length === 1`, nil),
		chromedp.Evaluate(`document.querySelector(".peart-findings-overview-row").click()`, nil),
		chromedp.WaitVisible(".peart-findings-row", chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-findings-row").length === 1`, nil),
		chromedp.WaitVisible(".peart-findings-detail-position", chromedp.ByQuery),
		chromedp.Text(".peart-findings-detail-position", &positionAlone, chromedp.ByQuery),
		// .peart-findings-detail-nav wraps exactly the previous/next pair, in that order -- scoped so
		// this never accidentally reads the back arrow that precedes it in the header.
		chromedp.Evaluate(
			`document.querySelectorAll(".peart-findings-detail-nav .peart-findings-detail-arrow")[0].disabled`,
			&prevDisabledAlone),
		chromedp.Evaluate(
			`document.querySelectorAll(".peart-findings-detail-nav .peart-findings-detail-arrow")[1].disabled`,
			&nextDisabledAlone),
	); err != nil {
		t.Fatalf("chromedp.Run (filter to one finding): %v", err)
	}
	if strings.TrimSpace(positionAlone) != "1 of 1" {
		t.Errorf("position label with one filtered finding = %q, want %q", positionAlone, "1 of 1")
	}
	if !prevDisabledAlone || !nextDisabledAlone {
		t.Errorf("prev/next disabled with one filtered finding = %v/%v, want both true", prevDisabledAlone, nextDisabledAlone)
	}

	var idBeforeNext string
	if err := browserrun.Run(ctx,
		// Unchecking the same chip with nothing else checked clears the filter entirely (_toggleSeverity's
		// own array logic), the same click a pentester would make to go back to seeing everything.
		// _toggleSeverity always clears _selectedId before reloading, same as every other filter
		// change (task FINDINGS-REDESIGN's own item 2), so this also lands back in the overview table
		// with five rows -- clicking the first one re-enters master-detail deterministically at
		// position 1 of 5, which is what the "2 of 5" assertion after one next-click below depends on.
		ClickWhenStill(`#findings-header-filters button:has(peart-severity-badge[severity="high"])`),
		chromedp.Poll(`document.querySelectorAll(".peart-findings-overview-row").length === 5`, nil),
		chromedp.Evaluate(`document.querySelector(".peart-findings-overview-row").click()`, nil),
		chromedp.WaitVisible("peart-finding-editor", chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-findings-row").length === 5`, nil),
		chromedp.Evaluate(findingIDExpr, &idBeforeNext),
	); err != nil {
		t.Fatalf("chromedp.Run (clear filter): %v", err)
	}

	var idAfterNext, positionAfterNext string
	if err := browserrun.Run(ctx,
		ClickWhenStill(`.peart-findings-detail-nav .peart-findings-detail-arrow:nth-child(2)`),
		chromedp.Poll(fmt.Sprintf(findingIDExpr+" !== %q", idBeforeNext), nil),
		chromedp.Evaluate(findingIDExpr, &idAfterNext),
		chromedp.Text(".peart-findings-detail-position", &positionAfterNext, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (click next): %v", err)
	}
	if idAfterNext == idBeforeNext {
		t.Error("finding-id did not change after clicking the next arrow")
	}
	if strings.TrimSpace(positionAfterNext) != "2 of 5" {
		t.Errorf("position label after one next click = %q, want %q", positionAfterNext, "2 of 5")
	}

	var idAfterPrev string
	if err := browserrun.Run(ctx,
		ClickWhenStill(`.peart-findings-detail-nav .peart-findings-detail-arrow:nth-child(1)`),
		chromedp.Poll(fmt.Sprintf(findingIDExpr+" === %q", idBeforeNext), nil),
		chromedp.Evaluate(findingIDExpr, &idAfterPrev),
	); err != nil {
		t.Fatalf("chromedp.Run (click previous): %v", err)
	}
	if idAfterPrev != idBeforeNext {
		t.Errorf("finding-id after next-then-previous = %q, want back to %q", idAfterPrev, idBeforeNext)
	}
	watcher.Assert(t)
}

// TestEditFindingInDetailPaneOverBrowser is task 15.6's own proof, carried through the frame task
// FINAL-3b gave the editor, a modal drawer task FINDINGS-REDESIGN then replaced with the docked
// detail pane: opening a finding for editing from the list opens the same <peart-finding-editor>
// element beside the list, auto-edit already engaged (Fase 21's "ao clicar em Editar... elimine esse
// passo"), and saving a change through it never leaves findings.html at all. Closing the detail pane
// afterwards reloads the list, which is what actually proves the edit reached the server: the row's
// own title cell is a FindingSummary field the editor's internal state never touches directly.
func TestEditFindingInDetailPaneOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var locationAfterOpen string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingEditor("— low"),
		chromedp.WaitVisible(`peart-finding-editor input[name="title"]`, chromedp.ByQuery),
		chromedp.Location(&locationAfterOpen),
	); err != nil {
		t.Fatalf("chromedp.Run (open the editor): %v", err)
	}
	if !strings.HasPrefix(locationAfterOpen, app.BaseURL()+"/findings.html") {
		t.Errorf("location after opening the editor = %q, want to stay on findings.html", locationAfterOpen)
	}

	const newTitle = "Título editado no painel de detalhe pelo teste"
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const input = document.querySelector('peart-finding-editor input[name="title"]');
			input.value = %q;
			input.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, newTitle), nil),
		ClickWhenStill(".peart-findings-detail-actions .peart-finding-save"),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent === "All saved"`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (edit and save): %v", err)
	}

	var listHTML string
	var editorStillPresent bool
	if err := browserrun.Run(ctx,
		ClickWhenStill(".peart-findings-detail-close"),
		// Waits for the screen to be back in overview, which is the state closing actually produces.
		// It used to wait for the list to show the edited title -- which was already true before the
		// click, since saving patches the row on the spot, so the wait returned immediately and the
		// assertions below read the DOM while _closeDetail was still awaiting
		// _resolveEditorBeforeLeaving. Measured: the editor is still mounted at the instant of the
		// click and gone 200ms later.
		chromedp.Poll(`!!document.querySelector("peart-findings-list.peart-findings-overview")`, nil),
		// Read from the overview table, not .peart-findings-list-pane: that pane belongs to
		// master-detail and does not exist once the screen is back in overview, which is precisely
		// where closing leaves it. The old wait returning early is what hid this -- it read the pane
		// while the close had not happened yet.
		chromedp.Evaluate(`Array.from(document.querySelectorAll(".peart-findings-overview-row"))
			.map((row) => row.textContent).join("\n")`, &listHTML),
		chromedp.Evaluate(`!!document.querySelector("peart-finding-editor")`, &editorStillPresent),
	); err != nil {
		t.Fatalf("chromedp.Run (close the detail pane): %v", err)
	}
	if !strings.Contains(listHTML, newTitle) {
		t.Errorf("the overview does not show the edited title %q after closing the detail pane:\n%s",
			newTitle, listHTML)
	}
	if editorStillPresent {
		t.Error("the editor is still mounted after the detail pane closed")
	}
	watcher.Assert(t)
}

// TestFindingsListDeleteFromDetailPaneOverBrowser is Fase 21's own required proof for "coloque o
// botão de excluir na linha (tabela) do achado," carried forward by task FINDINGS-REDESIGN: the row
// itself no longer carries the button (see this file's own doc comment), but a draft finding's own
// delete -- reachable through the editor's Delete button, visible only for a draft -- must still work
// from findings.html without a full page reload, through finding-editor.js's own cancelable
// peart-finding-deleted event: findings-list.js's own listener suppresses the editor's default
// navigation and instead clears the selection and reloads the list in place.
func TestFindingsListDeleteFromDetailPaneOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const findingTitle = "Achado descartável para o teste de excluir do painel de detalhe"
	finding, err := app.Store.CreateFinding(context.Background(), app.Demo.EngagementID, store.FindingInput{
		AssetID: app.Demo.AssetID, Title: findingTitle, Severity: domain.SeverityLow,
	}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var locationAfterDelete string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingEditor(findingTitle),
		chromedp.WaitVisible(".peart-findings-detail-actions .peart-finding-delete", chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		ClickWhenStill(".peart-findings-detail-actions .peart-finding-delete"),
		chromedp.Poll(fmt.Sprintf(
			`!document.querySelector(".peart-findings-list-pane")?.textContent.includes(%q)`, findingTitle,
		), nil),
		chromedp.Location(&locationAfterDelete),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.HasPrefix(locationAfterDelete, app.BaseURL()+"/findings.html") {
		t.Errorf("location after deleting = %q, want to have stayed on findings.html (no full navigation)",
			locationAfterDelete)
	}
	if _, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, finding.ID); err == nil {
		t.Error("finding still exists after deleting it from the detail pane")
	}
}

// TestFindingsListPublishFromDetailPaneOverBrowser is Fase 21's own required proof for "remova o
// botão publicar e coloque a funcionalidade dentro da tabela," carried forward by task
// FINDINGS-REDESIGN: the row's own state cell is gone with the table it lived in (this file's own
// doc comment), replaced by the detail pane's own header "Publish" button (findings-list.js's own
// _publish).
func TestFindingsListPublishFromDetailPaneOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	// SeedDemo's own findings already carry every field Publish requires (executive summary,
	// technical description, recommendation): no extra setup needed to make this one publishable.
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingEditor("— low"),
		chromedp.WaitVisible(".peart-findings-publish-trigger", chromedp.ByQuery),
		ClickWhenStill(".peart-findings-publish-trigger"),
		chromedp.WaitVisible(".peart-finding-publish-dialog[open] .peart-finding-publish-button", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-publish-dialog .peart-finding-publish-button"),
		chromedp.WaitVisible(".peart-finding-publish-result", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	updated, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if updated.PublishedRevisionID == nil {
		t.Error("finding has no published_revision_id after publishing from the detail pane")
	}
}

// TestFindingsListRepublishFromDetailPaneOverBrowser is the required proof for the reported "não tem
// como tirar do estado Pendências," carried forward by task FINDINGS-REDESIGN: a finding already
// published once and then edited (published_with_pending_changes) must be republishable from the
// same detail-pane Publish button a first publish uses, api.publishFinding already clearing the
// pending state correctly server-side.
func TestFindingsListRepublishFromDetailPaneOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]
	ctx := context.Background()

	if _, err := app.Store.Publish(ctx, app.Demo.EngagementID, findingID, "", nil); err != nil {
		t.Fatalf("initial Publish: %v", err)
	}
	current, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	changed := inputFromFinding(current)
	changed.Title = "Achado de demonstração — medium (editado)"
	if _, err := app.Store.UpdateFinding(ctx, app.Demo.EngagementID, findingID, changed); err != nil {
		t.Fatalf("UpdateFinding: %v", err)
	}

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	if err := browserrun.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		// Task FINDINGS-LAYOUT-OVERVIEW: select the edited finding from the overview table first --
		// nothing is selected on arrival any more, so the master-detail row this used to click
		// straight away does not exist yet.
		SelectFindingFromOverview("editado"),
		chromedp.WaitVisible(".peart-findings-publish-trigger", chromedp.ByQuery),
		ClickWhenStill(".peart-findings-publish-trigger"),
		chromedp.WaitVisible(".peart-finding-publish-dialog[open] .peart-finding-publish-button", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-publish-dialog .peart-finding-publish-button"),
		chromedp.WaitVisible(".peart-finding-publish-result", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	updated, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if updated.HasPendingChanges {
		t.Error("has_pending_changes is still true after republishing from the detail pane")
	}
	if updated.PublishedRevisionID == nil {
		t.Error("finding has no published_revision_id after republishing from the detail pane")
	}
}

// TestFindingsListPublishFlushesPendingChangesBeforeValidatingOverBrowser is item 6's own required
// proof: typing into a required field and clicking Publish without an explicit Save first must still
// publish with the fresh text, both in the finding row itself and in the revision snapshot that gets
// published -- findings-list.js's own _publish flushes the docked editor (editorEl.saveIfDirty())
// before opening finding-publish.js's own dialog, which then validates whatever the server just
// received, never a stale saved row from before the edit.
func TestFindingsListPublishFlushesPendingChangesBeforeValidatingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const newSummary = "Resumo executivo alterado sem clicar em Salvar, só em Publicar."
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingEditor("— low"),
		chromedp.WaitVisible(`peart-finding-editor textarea[name="executive_summary"]`, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const el = document.querySelector('peart-finding-editor textarea[name="executive_summary"]');
			el.value = %q;
			el.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, newSummary), nil),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent !== "All saved"`, nil),
		ClickWhenStill(".peart-findings-publish-trigger"),
		chromedp.WaitVisible(".peart-finding-publish-dialog[open] .peart-finding-publish-button", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-publish-dialog .peart-finding-publish-button"),
		chromedp.WaitVisible(".peart-finding-publish-result", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	updated, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if updated.ExecutiveSummary != newSummary {
		t.Errorf("executive_summary after publish-without-explicit-save = %q, want the unsaved edit %q --"+
			" Publish must flush pending changes first", updated.ExecutiveSummary, newSummary)
	}
	if updated.PublishedRevisionID == nil {
		t.Fatal("finding has no published_revision_id after publishing")
	}
	rev, err := app.Store.GetFindingRevisionByID(context.Background(), *updated.PublishedRevisionID)
	if err != nil {
		t.Fatalf("GetFindingRevisionByID: %v", err)
	}
	if rev.Snapshot.ExecutiveSummary != newSummary {
		t.Errorf("published revision's own executive_summary = %q, want the unsaved edit %q -- the flush must"+
			" land before validation, not after", rev.Snapshot.ExecutiveSummary, newSummary)
	}
}

// TestFindingsListPublishStopsWhenThePendingSaveFails is task HYGIENE-2's own proof for the other
// caller of the editor's saveIfDirty. _publish flushes pending edits before opening the dialog, and it
// used to learn whether that worked by reading a boolean. The editor rejects on failure now, like the
// annotator and the creation form, and a failed flush has to stop the publish right there: validating
// content the server never received would judge the wrong draft. Nothing covered this before.
//
// The save is failed at the network layer, so the finding itself is not what refuses it, and the
// request counter confirms that what was failed was the save and not some other read to that URL.
func TestFindingsListPublishStopsWhenThePendingSaveFails(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)
	requests := watchCreateRequests(ctx)

	const edited = "Resumo que a gravação recusada não pode levar."
	const summarySel = `peart-finding-editor textarea[name="executive_summary"]`
	var state struct {
		DialogOpen bool   `json:"dialogOpen"`
		Error      string `json:"error"`
		Summary    string `json:"summary"`
	}
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings screen",
			chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"open the low finding for editing", OpenFindingEditor("— low")},
		Step{"the summary field is there", chromedp.WaitVisible(summarySel, chromedp.ByQuery)},
		Step{"change the summary", chromedp.Evaluate(fmt.Sprintf(`(() => {
			const el = document.querySelector(%q);
			el.value = %q;
			el.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, summarySel, edited), nil)},
		Step{"the edit is pending", chromedp.Poll(
			`document.querySelector(".peart-finding-dirty-indicator")?.textContent !== "All saved"`, nil)},
		// Armed only now, with the editor loaded: from here on, the save is the only request that goes
		// to the finding's own URL. The counter below is what proves it, rather than the timing.
		Step{"hold the save", hold.holdPatterns([]*fetch.RequestPattern{
			{URLPattern: "*/api/v1/findings/" + findingID}})},
		Step{"publish", ClickWhenStill(".peart-findings-publish-trigger")},
		Step{"the save was attempted", hold.waitPausedN(1)},
		Step{"answer it with a network failure", hold.fail()},
		// Either signal ends the wait, never one of them alone: waiting for the error only would read
		// before a dialog that was going to open, and waiting for the dialog would turn the case this
		// test is about into a mute timeout. Both settle in the same task once the failure lands --
		// finding-publish.js's own open() only awaits updateComplete -- which the mutation that lets
		// _publish carry on shows by failing here on the dialog.
		// Either outcome ends the wait, because which one happened is the whole question: a wait on
		// the error alone would turn "the dialog opened anyway" into a timeout that names nothing.
		Step{"the screen answers the failed save", WaitFor("the publish dialog or the conflict line",
			`(() => {
			const dialogOpen = !!document.querySelector(".peart-finding-publish-dialog[open]");
			const error = document.querySelector("peart-finding-editor .peart-finding-lock-conflict")
				?.textContent?.trim() ?? "";
			return {done: dialogOpen || error !== "", seen: {dialogOpen: dialogOpen, error: error}};
		})()`)},
		Step{"read what the screen says", chromedp.Evaluate(`(() => ({
			dialogOpen: !!document.querySelector(".peart-finding-publish-dialog[open]"),
			error: document.querySelector("peart-finding-editor .peart-finding-lock-conflict")
				?.textContent?.trim() ?? "",
			summary: document.querySelector(`+"`"+summarySel+"`"+`)?.value ?? "",
		}))()`, &state)},
	)
	watcher.Assert(t)

	if requests.patches != 1 {
		t.Fatalf("%d PATCH(es) of the finding reached the network, want exactly 1: this test only means "+
			"what it says if the request it failed was the save", requests.patches)
	}
	if state.DialogOpen {
		t.Error("the publish dialog opened after the save of the pending edit failed: the publish went on " +
			"to validate content the server never received")
	}
	if state.Error == "" {
		t.Error("the editor showed no error after its save failed: the pentester is left with no reason " +
			"for the publish not happening")
	}
	if state.Summary != edited {
		t.Errorf("the summary reads %q after the failed save, want the typed %q kept", state.Summary, edited)
	}
	stored, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if stored.ExecutiveSummary == edited {
		t.Error("the server holds the edited summary, so the save was not refused at all: this run never " +
			"reached the state it is about")
	}
}

// TestFindingsListPublishIncompleteOpensHighlightedEditOverBrowser is the required proof for the
// reported "não deveria ser esse caminho Rascunho->Publicar->Erro": clicking Publish on a finding
// missing required content must not just show one error sentence with no direct path forward -- the
// docked editor must open edit mode (if it was not already) and highlight (.peart-field--highlight,
// web/components.css) exactly the fields domain.IncompleteSnapshotError named as missing, through
// finding-editor.js's own document-level peart-publish-incomplete listener, unchanged by this
// redesign. The dialog itself does not auto-dismiss on this path (finding-publish.js's own _publish
// leaves it open with the error visible); the editor underneath is still reachable and highlighted
// regardless, since a native <dialog> only makes the rest of the page inert, not invisible. Direct
// API calls (Burp, ZAP, a bypassed interface) still only ever see the sanitized 422 body
// TestPublishRefusedWithIncompleteFindingCreatesNoRevision (internal/httpapi/publish_test.go) already
// proves -- this is a frontend convenience layered on top of that, not a replacement for it.
func TestFindingsListPublishIncompleteOpensHighlightedEditOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	asset, err := app.Store.CreateAsset(ctx, app.Demo.EngagementID, store.AssetInput{
		Name: "attackerpayload", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	// Title is set (so it is not among the fields this test expects highlighted); executive_summary,
	// technical_description and recommendation are left empty, the three domain.FindingSnapshot.
	// Validate always checks and title never is in practice, since the create form requires it.
	finding, err := app.Store.CreateFinding(ctx, app.Demo.EngagementID, store.FindingInput{
		AssetID: asset.ID, Title: "Achado incompleto", Class: domain.FindingClassVulnerability, Severity: domain.SeverityCritical,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	var highlightedFields []string
	if err := browserrun.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		// Task FINDINGS-LAYOUT-OVERVIEW: select the incomplete finding from the overview table first
		// -- nothing is selected on arrival any more.
		SelectFindingFromOverview("Achado incompleto"),
		chromedp.WaitVisible(".peart-findings-publish-trigger", chromedp.ByQuery),
		ClickWhenStill(".peart-findings-publish-trigger"),
		chromedp.WaitVisible(".peart-finding-publish-dialog[open] .peart-finding-publish-button", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-publish-dialog .peart-finding-publish-button"),
		chromedp.WaitVisible("peart-finding-editor .peart-field--highlight", chromedp.ByQuery),
		chromedp.Evaluate(`Array.from(document.querySelectorAll("peart-finding-editor .peart-field--highlight"))
			.map((el) => el.querySelector("textarea, input")?.name).sort()`, &highlightedFields),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	want := []string{"executive_summary", "recommendation", "technical_description"}
	if len(highlightedFields) != len(want) {
		t.Fatalf("highlighted fields = %v, want %v", highlightedFields, want)
	}
	for i, field := range want {
		if highlightedFields[i] != field {
			t.Errorf("highlighted fields = %v, want %v", highlightedFields, want)
			break
		}
	}

	// Publish was refused, so the finding must still be exactly what it was: a draft, unpublished.
	after, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, finding.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if after.PublishedRevisionID != nil {
		t.Error("finding has a published_revision_id after a publish that should have been refused")
	}
}

// TestFindingsListSwitchWithUnsavedChangesResolvesLockOverBrowser is item 5's own central proof, the
// one the ticket itself names "crítico": switching which finding is shown -- by clicking a different
// row -- while the current one has unsaved changes must never lose the edit silently and must never
// leave its finding_lock dangling. findings-list.js's own _resolveEditorBeforeLeaving is what every
// switch (row click, arrow, close) routes through; this drives the three-way choice it opens
// (.peart-findings-confirm-switch) through all three answers: Cancel leaves the switch where it
// started, with the edit and the lock both untouched; Discard proceeds to the new finding, drops the
// unsaved text and releases the old lock without saving it; Save and continue proceeds too, but
// persists the edit first.
func TestFindingsListSwitchWithUnsavedChangesResolvesLockOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID := app.Demo.EngagementID
	criticalID := app.Demo.FindingID["critical"]
	highID := app.Demo.FindingID["high"]
	lowID := app.Demo.FindingID["low"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// --- Cancel: the switch must not happen, and neither the edit nor the lock may move. ---
	const unsavedCriticalTitle = "Título não salvo (deve ser descartado ou salvo, nunca perdido em silêncio)"
	var titleAfterCancel string
	var stillOnCritical bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingEditor("— critical"),
		chromedp.WaitVisible(`peart-finding-editor input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const input = document.querySelector('peart-finding-editor input[name="title"]');
			input.value = %q;
			input.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, unsavedCriticalTitle), nil),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent !== "All saved"`, nil),
		ClickFoundSeeing("the findings row containing — high", findingsRowExpr("— high"),
			RowTextsExpr(".peart-findings-row")),
		chromedp.WaitVisible(".peart-findings-confirm-switch[open]", chromedp.ByQuery),
		ClickWhenStill(".peart-findings-confirm-switch .peart-button--secondary"),
		chromedp.WaitNotPresent(".peart-findings-confirm-switch[open]", chromedp.ByQuery),
		chromedp.Value(`peart-finding-editor input[name="title"]`, &titleAfterCancel, chromedp.ByQuery),
		chromedp.Evaluate(findingIDExpr+fmt.Sprintf(" === %q", criticalID), &stillOnCritical),
	); err != nil {
		t.Fatalf("chromedp.Run (cancel path): %v", err)
	}
	if titleAfterCancel != unsavedCriticalTitle {
		t.Errorf("title after Cancel = %q, want the unsaved edit %q still there", titleAfterCancel, unsavedCriticalTitle)
	}
	if !stillOnCritical {
		t.Error("detail pane switched away from the finding being edited after Cancel; it must stay put")
	}
	if _, err := app.Store.GetLock(context.Background(), engagementID, criticalID); err != nil {
		t.Errorf("GetLock(critical) after Cancel: %v, want the lock to still be held", err)
	}

	// --- Discard: the switch proceeds, but the unsaved edit is thrown away and the lock released. ---
	var idAfterDiscard string
	if err := browserrun.Run(ctx,
		ClickFoundSeeing("the findings row containing — high", findingsRowExpr("— high"),
			RowTextsExpr(".peart-findings-row")),
		chromedp.WaitVisible(".peart-findings-confirm-switch[open]", chromedp.ByQuery),
		ClickWhenStill(".peart-findings-confirm-switch .peart-button--danger"),
		chromedp.Poll(fmt.Sprintf(findingIDExpr+" === %q", highID), nil),
		chromedp.Evaluate(findingIDExpr, &idAfterDiscard),
	); err != nil {
		t.Fatalf("chromedp.Run (discard path): %v", err)
	}
	if idAfterDiscard != highID {
		t.Errorf("finding-id after Discard = %q, want %q (the finding that was clicked)", idAfterDiscard, highID)
	}
	criticalAfterDiscard, err := app.Store.GetFinding(context.Background(), engagementID, criticalID)
	if err != nil {
		t.Fatalf("GetFinding(critical) after discard: %v", err)
	}
	if criticalAfterDiscard.Title == unsavedCriticalTitle {
		t.Error("critical finding's own title was saved after Discard; it must have been thrown away")
	}
	if _, err := app.Store.GetLock(context.Background(), engagementID, criticalID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetLock(critical) after Discard = %v, want store.ErrNotFound (no dangling lock)", err)
	}

	// --- Save and continue: the switch proceeds, and this time the edit is persisted first. ---
	const savedHighTitle = "Título editado e salvo antes de trocar de achado"
	var idAfterSaveAndContinue string
	if err := browserrun.Run(ctx,
		chromedp.WaitVisible(`.peart-findings-detail-actions .peart-finding-edit`, chromedp.ByQuery),
		ClickWhenStill(`.peart-findings-detail-actions .peart-finding-edit`),
		chromedp.WaitVisible(`peart-finding-editor input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const input = document.querySelector('peart-finding-editor input[name="title"]');
			input.value = %q;
			input.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, savedHighTitle), nil),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent !== "All saved"`, nil),
		ClickFoundSeeing("the findings row containing — low", findingsRowExpr("— low"),
			RowTextsExpr(".peart-findings-row")),
		chromedp.WaitVisible(".peart-findings-confirm-switch[open]", chromedp.ByQuery),
		ClickWhenStill(".peart-findings-confirm-switch .peart-button--primary"),
		chromedp.Poll(fmt.Sprintf(findingIDExpr+" === %q", lowID), nil),
		chromedp.Evaluate(findingIDExpr, &idAfterSaveAndContinue),
	); err != nil {
		t.Fatalf("chromedp.Run (save and continue path): %v", err)
	}
	if idAfterSaveAndContinue != lowID {
		t.Errorf("finding-id after Save and continue = %q, want %q", idAfterSaveAndContinue, lowID)
	}
	highAfterSave, err := app.Store.GetFinding(context.Background(), engagementID, highID)
	if err != nil {
		t.Fatalf("GetFinding(high) after save and continue: %v", err)
	}
	if highAfterSave.Title != savedHighTitle {
		t.Errorf("high finding's own title after Save and continue = %q, want the saved edit %q",
			highAfterSave.Title, savedHighTitle)
	}
	if _, err := app.Store.GetLock(context.Background(), engagementID, highID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetLock(high) after Save and continue = %v, want store.ErrNotFound (no dangling lock)", err)
	}
	watcher.Assert(t)
}

// TestConfirmSwitchIgnoresTheCloseOfAnAlreadyAnsweredRound is the deterministic proof for the defect
// behind TestFindingsListSwitchWithUnsavedChangesResolvesLockOverBrowser's own 7-in-10 failures.
//
// The unsaved-changes confirmation is one reused <dialog>, and close() queues its event rather than
// firing it inline. Answer a round with a button and open the next one before that queued event is
// delivered, and the event lands while the second confirmation is pending. The close handler used to
// read "there is a pending resolver" as "this must be an Escape" and answered cancel for a question
// nobody had answered -- the switch silently refused, the editor left on the finding the pentester
// was trying to leave.
//
// The race is driven rather than waited for: answering and reopening happen in one synchronous turn,
// which is the window the queued event lands in. That makes a timing defect a repeatable one.
func TestConfirmSwitchIgnoresTheCloseOfAnAlreadyAnsweredRound(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	highID := app.Demo.FindingID["high"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Optional-chained because the one use below is embedded in a longer expression and cannot be
	// a Go-side wait; a row that is not there yet must not throw inside that loop, which reports
	// "the confirmation never reopened" for itself.
	clickRow := func(text string) string { return findingsRowExpr(text) + "?.click()" }

	var reopened string
	var idAfterDiscard string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingEditor("— critical"),
		chromedp.WaitVisible(`peart-finding-editor input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const input = document.querySelector('peart-finding-editor input[name="title"]');
			input.value = "Edição pendente para forçar a confirmação";
			input.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, nil),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent !== "All saved"`, nil),
		ClickFoundSeeing("the findings row containing — high", findingsRowExpr("— high"),
			RowTextsExpr(".peart-findings-row")),
		chromedp.WaitVisible(".peart-findings-confirm-switch[open]", chromedp.ByQuery),
		// One synchronous turn: answer the round, then ask for the next one straight away. The close
		// event the first answer queued is delivered afterwards, with the second round pending.
		//
		// Repeated, because the window is a queued event and a single pass catches it about one time
		// in three -- measured with the fix reverted. Each pass asserts the thing that actually breaks:
		// after the reopen, the confirmation still has an answer outstanding. A round already answered
		// by the previous close reads as an open dialog nobody can answer, which is what turned into a
		// silently refused switch.
		chromedp.Evaluate(`(async () => {
			const host = document.querySelector("peart-findings-list");
			for (let pass = 0; pass < 8; pass++) {
				const dialog = document.querySelector(".peart-findings-confirm-switch[open]");
				if (!dialog) return "pass " + pass + ": no confirmation open to answer";
				dialog.querySelector(".peart-button--secondary").click();
				`+clickRow("— high")+`;
				// Bounded by frames rather than by a clock, and not lifted out to a WaitFor at all:
				// this whole block is about what happens inside one page turn, and a wait from the Go
				// side would insert the round trips whose absence is the thing under test. A frame
				// budget is a property of the page's own render loop, so it does not shrink on a
				// loaded machine the way a wall-clock budget does.
				for (let frame = 0; frame < 240 &&
						!document.querySelector(".peart-findings-confirm-switch[open]"); frame++) {
					await new Promise((r) => requestAnimationFrame(r));
				}
				if (!document.querySelector(".peart-findings-confirm-switch[open]")) {
					return "pass " + pass + ": the confirmation never reopened";
				}
				// Let any queued close from the answered round land before looking.
				await new Promise((r) => setTimeout(r, 60));
				if (!host._confirmResolve) {
					return "pass " + pass + ": the reopened confirmation was already answered by the close " +
						"of the round before it";
				}
			}
			return "reopened";
		})()`, &reopened, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (answer a round and reopen in the same turn): %v", err)
	}
	if reopened != "reopened" {
		t.Fatalf("second confirmation: %s", reopened)
	}

	if err := browserrun.Run(ctx,
		ClickWhenStill(".peart-findings-confirm-switch .peart-button--danger"),
		WaitFor("the editor to arrive at the finding Discard switched to", fmt.Sprintf(`(() => {
			const id = document.querySelector("peart-finding-editor")?.getAttribute("finding-id") ?? "";
			return {done: id === %q, seen: {findingId: id}};
		})()`, highID)),
		chromedp.Evaluate(
			`(document.querySelector("peart-finding-editor")?.getAttribute("finding-id") ?? "")`,
			&idAfterDiscard),
	); err != nil {
		t.Fatalf("chromedp.Run (discard on the second round): %v", err)
	}

	if idAfterDiscard != highID {
		t.Errorf("finding-id after Discard = %q, want %q: the close of the round already answered "+
			"resolved the next one as cancel, and the switch was refused with nobody having refused it",
			idAfterDiscard, highID)
	}
	watcher.Assert(t)
}
