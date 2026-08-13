package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestFindingsListRendersSeededFindings is task 8.6's own required proof: web/findings.html, served
// by a real App, lists the real findings SeedDemo created -- one row per severity -- through
// web/js/components/findings-list.js's own pager, with zero CSP violations or console errors.
func TestFindingsListRendersSeededFindings(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var rowCount int
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll("table.peart-table tbody tr").length`, &rowCount),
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
// leave exactly the one seeded finding of that severity, out of five.
func TestFindingsListSeverityFilterNarrowsResults(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var rowCount int
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		// The severity filter (task 15.5, joined by class/state in task 16.3) is portalled into the
		// page header, not this element's own light DOM: #findings-header-filters
		// button:has(peart-severity-badge[severity="critical"]) finds the chip by the severity it
		// carries, independent of its own label text or locale.
		chromedp.Click(`#findings-header-filters button:has(peart-severity-badge[severity="critical"])`, chromedp.ByQuery),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll("table.peart-table tbody tr").length`, &rowCount),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if rowCount != 1 {
		t.Errorf("rows after checking severity=critical = %d, want 1", rowCount)
	}
	watcher.Assert(t)
}

// TestFindingsListEmptyStateOffersClearFilters exercises the empty-with-exit-action state
// (docs/ux-flows.md section 2) for real: filtering to a class no seeded finding has must show the
// empty message and a working "Limpar filtros" action that brings every row back.
func TestFindingsListEmptyStateOffersClearFilters(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var afterFilterRows, afterClearRows int
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		// Every seeded finding is class=vulnerability; "observation" must yield nothing.
		chromedp.Evaluate(`(() => {
			const select = document.querySelector('select[name="class"]');
			select.value = "observation";
			select.dispatchEvent(new Event("change", { bubbles: true }));
		})()`, nil),
		chromedp.WaitVisible(".peart-list-state--empty", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll("table.peart-table tbody tr").length`, &afterFilterRows),
		chromedp.Click(".peart-findings-clear-filters", chromedp.ByQuery),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll("table.peart-table tbody tr").length`, &afterClearRows),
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

// TestFindingsListExpandCollapseShowsContentForMultipleRows is task 13.2's own required proof: two
// rows can be expanded to their full "live report" content at the same time (the user's own stated
// use case is keeping an earlier finding open while working on a later one on a vertical monitor),
// each fetched lazily and independently, and collapsing one leaves the other's content untouched.
func TestFindingsListExpandCollapseShowsContentForMultipleRows(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var afterFirstCount, afterSecondCount, afterCollapseFirstCount int
	var firstContentText string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Click(".peart-findings-toggle-expand", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-finding-content", chromedp.ByQuery),
		chromedp.Text(".peart-finding-content", &firstContentText, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-finding-content").length`, &afterFirstCount),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-toggle-expand")[1].click()`, nil),
		chromedp.Poll(`document.querySelectorAll(".peart-finding-content").length === 2`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-finding-content").length`, &afterSecondCount),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-toggle-expand")[0].click()`, nil),
		chromedp.Poll(`document.querySelectorAll(".peart-finding-content").length === 1`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-finding-content").length`, &afterCollapseFirstCount),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(firstContentText, "Resumo executivo de demonstração.") {
		t.Errorf("expanded content = %q, want it to contain the seeded executive summary", firstContentText)
	}
	if afterFirstCount != 1 {
		t.Errorf("expanded rows after expanding one = %d, want 1", afterFirstCount)
	}
	if afterSecondCount != 2 {
		t.Errorf("expanded rows after expanding a second, without collapsing the first, = %d, want 2", afterSecondCount)
	}
	if afterCollapseFirstCount != 1 {
		t.Errorf("expanded rows after collapsing the first = %d, want 1 (the second must stay expanded)", afterCollapseFirstCount)
	}
	watcher.Assert(t)
}

// TestFindingsListExpandRowShowsEvidence is task 16.6's own required proof: expanding a row in the
// findings table's own read-only preview -- not editing it -- must show its evidence too, the same
// "sempre que se abrir um achado, os prints devem vir na tela" requirement finding.html's standalone
// page already satisfied. Before this task, the expanded row rendered only the text content fields.
func TestFindingsListExpandRowShowsEvidence(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Click(".peart-findings-toggle-expand", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-finding-content", chromedp.ByQuery),
		// Not .peart-findings-toggle-edit anywhere in this test: this is the read-only expand path.
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)
}

// TestFindingsListShowsRecentFiveWithExpandToFull is task 16.4's own required proof: with more than
// RECENT_LIMIT findings in the engagement, the table shows only the most recently updated 5 by
// default, and "View full list" switches to the ordinary full, cursor-paginated view that shows
// every one of them.
func TestFindingsListShowsRecentFiveWithExpandToFull(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	// SeedDemo already leaves 5 findings (one per severity); two more push the total to 7, past
	// RECENT_LIMIT, so "recent" and "full" views actually differ.
	for i := 0; i < 2; i++ {
		if _, err := app.Store.CreateFinding(context.Background(), app.Demo.EngagementID, store.FindingInput{
			AssetID:              app.Demo.AssetID,
			Title:                fmt.Sprintf("Achado extra %d", i),
			Class:                domain.FindingClassVulnerability,
			Severity:             domain.SeverityMedium,
			Disposition:          domain.DispositionNone,
			ExecutiveSummary:     "Resumo executivo extra.",
			TechnicalDescription: "Descrição técnica extra.",
			Recommendation:       "Recomendação extra.",
		}, &app.Demo.Admin.UserID); err != nil {
			t.Fatalf("CreateFinding: %v", err)
		}
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var recentRows, fullRows int
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll("table.peart-table tbody tr").length`, &recentRows),
		chromedp.WaitVisible(".peart-findings-show-full-list", chromedp.ByQuery),
		chromedp.Click(".peart-findings-show-full-list", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-findings-show-recent-only", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll("table.peart-table tbody tr").length`, &fullRows),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if recentRows != 5 {
		t.Errorf("rows in the default recent view = %d, want 5 (RECENT_LIMIT)", recentRows)
	}
	if fullRows != 7 {
		t.Errorf("rows after switching to the full list = %d, want 7 (every seeded finding)", fullRows)
	}
	watcher.Assert(t)
}

// TestFindingsListMissingEngagementShowsError is the page-level error state a filter or fetch
// failure does not otherwise cover: navigating with no engagement in the query string at all must
// show a clear message, not a blank page or a JavaScript exception.
func TestFindingsListMissingEngagementShowsError(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var errorText string
	if err := chromedp.Run(ctx,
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

// TestEditFindingInlineOverBrowser is task 15.6's own required proof: opening a finding for editing
// from the list used to always navigate to finding.html; clicking a row's own Edit button now mounts
// the exact same <peart-finding-editor> element inline, in place of that row, and saving a change
// through it never leaves findings.html at all. Closing the inline editor reloads the list, which is
// what actually proves the edit reached the server -- the row's own title cell, a FindingSummary
// field the embedded editor's internal state never touches directly, only updates through that
// reload.
func TestEditFindingInlineOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Matched by its own row's text, not a positional selector: each row carries both an Edit and
	// an Expand/Collapse button, and their own order must never matter to which one this finds.
	editButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("table.peart-table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, "— low", "Edit")

	var locationAfterOpen string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(editButtonExpr+".click()", nil),
		chromedp.WaitVisible("peart-finding-editor .peart-finding-edit", chromedp.ByQuery),
		chromedp.Location(&locationAfterOpen),
	); err != nil {
		t.Fatalf("chromedp.Run (open inline editor): %v", err)
	}
	if !strings.HasPrefix(locationAfterOpen, app.BaseURL()+"/findings.html") {
		t.Errorf("location after opening the inline editor = %q, want to stay on findings.html", locationAfterOpen)
	}

	const newTitle = "Título editado inline pelo teste"
	if err := chromedp.Run(ctx,
		chromedp.Click("peart-finding-editor .peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`peart-finding-editor input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const input = document.querySelector('peart-finding-editor input[name="title"]');
			input.value = %q;
			input.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, newTitle), nil),
		chromedp.Click("peart-finding-editor .peart-finding-save", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent === "All saved"`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (edit and save): %v", err)
	}

	if err := chromedp.Run(ctx,
		chromedp.Click("peart-finding-editor .peart-finding-stop-editing", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-findings-toggle-edit", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (finish editing): %v", err)
	}

	// Matched by its own text, not a positional selector, the same reasoning editButtonExpr's own
	// comment gives: "Close" now sits where "Edit" did on the same row.
	closeButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("table.peart-table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, "— low", "Close")

	var tableHTML string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(closeButtonExpr+".click()", nil),
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector("table.peart-table")?.textContent.includes(%q)`, newTitle,
		), nil),
		chromedp.OuterHTML("table.peart-table", &tableHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (close inline editor): %v", err)
	}
	if !strings.Contains(tableHTML, newTitle) {
		t.Errorf("table does not show the edited title %q after closing the inline editor:\n%s", newTitle, tableHTML)
	}
	if strings.Contains(tableHTML, "peart-finding-editor") {
		t.Error("inline editor is still present after closing it")
	}
	watcher.Assert(t)
}
