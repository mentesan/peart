package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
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
		// The severity filter (task 15.5) is portalled into the page header, not this element's own
		// light DOM: #findings-severity-filter button:has(peart-severity-badge[severity="critical"])
		// finds the chip by the severity it carries, independent of its own label text or locale.
		chromedp.Click(`#findings-severity-filter button:has(peart-severity-badge[severity="critical"])`, chromedp.ByQuery),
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
