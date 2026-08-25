package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestFindingsListRendersSeededFindings is task 8.6's own required proof: web/findings.html, served
// by a real App, lists the real findings SeedDemo created -- one row per severity -- through
// web/js/components/findings-list.js's own pager, with zero CSP violations or console errors. The
// default view is "recent" (task 16.4, RECENT_LIMIT lowered to 4 in Fase 22's own follow-up pass),
// which with 5 seeded findings already hides one -- "View full list" is what this test's own
// "lists the real findings SeedDemo created" actually needs, unchanged since before that view
// existed.
func TestFindingsListRendersSeededFindings(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var rowCount int
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Click(".peart-findings-show-full-list", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-findings-show-recent-only", chromedp.ByQuery),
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
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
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
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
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
		// "Recent" (RECENT_LIMIT, lowered to 4 in Fase 22's own follow-up pass) is the default view,
		// which with 5 seeded findings would already hide one on its own -- "View full list" is what
		// this test's own "brings every row back" actually needs.
		chromedp.Click(".peart-findings-show-full-list", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-findings-show-recent-only", chromedp.ByQuery),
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
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var afterFirstCount, afterSecondCount, afterCollapseFirstCount int
	var firstContentText string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Click(".peart-findings-toggle-expand", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-finding-preview", chromedp.ByQuery),
		chromedp.Text(".peart-finding-preview", &firstContentText, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-finding-preview").length`, &afterFirstCount),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-toggle-expand")[1].click()`, nil),
		chromedp.Poll(`document.querySelectorAll(".peart-finding-preview").length === 2`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-finding-preview").length`, &afterSecondCount),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-toggle-expand")[0].click()`, nil),
		chromedp.Poll(`document.querySelectorAll(".peart-finding-preview").length === 1`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-finding-preview").length`, &afterCollapseFirstCount),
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

// TestFindingsListExpandRowShowsEvidence is task 16.6's own required proof, updated for Fase 22's
// own read-only rework: expanding a row in the findings table's own read-only preview -- not editing
// it -- must show its evidence too, the same "sempre que se abrir um achado, os prints devem vir na
// tela" requirement finding.html's standalone page already satisfied. Before task 16.6, the expanded
// row rendered only the text content fields; before this test's own update, it embedded a fully
// writable <peart-evidence-annotator> (paste zone, annotate/delete buttons, the whole toolbar) inside
// what is otherwise a strictly read-only preview -- an inconsistency the operator reported directly
// ("não aparecem os campos para edição mas tem área para colar print"). It must now show the evidence
// already attached (thumbnail, opens into a view-only canvas with zoom) with every mutating control
// gone; editing evidence is what the row's own Edit button (a real, writable annotator) is for.
func TestFindingsListExpandRowShowsEvidence(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Attaches one real screenshot through finding.html's own writable annotator first, so the
	// list's read-only preview below has something real to display -- not asserting a paste-zone's
	// mere presence, which is exactly the control this test used to (wrongly) require. The paste
	// zone only renders once editing (reported directly: it must not still be there in read-only
	// presentation mode after "Concluir edição"), so this clicks "Editar" first.
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(".peart-evidence-item", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (attach evidence): %v", err)
	}

	// Matched by its own row's text, the same reasoning TestEditFindingInlineOverBrowser's own
	// editButtonExpr gives: five findings are seeded, one per severity, only the "low" one is the
	// row the evidence above was actually attached to, and (per the rest of this file's own
	// convention of matching on "— low") it is also the one guaranteed to still show in the
	// default "recent" view -- unlike "critical", seeded first and so the one RECENT_LIMIT hides.
	expandButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("table.peart-table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, "— low", "Expand")

	var pasteZoneCount, annotateButtonCount, deleteButtonCount, toolbarButtonCount, saveButtonCount, zoomCount int
	if err := chromedp.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(expandButtonExpr+".click()", nil),
		chromedp.WaitVisible(".peart-finding-preview", chromedp.ByQuery),
		// Not .peart-findings-toggle-edit anywhere in this test: this is the read-only expand path.
		chromedp.WaitVisible(".peart-evidence-thumb", chromedp.ByQuery),
		// Scoped to .peart-findings-expanded-row, not document-wide: findings.html also always mounts
		// <peart-finding-create> below the table, whose own _renderEvidenceArea deliberately reuses
		// .peart-evidence-paste-zone verbatim (finding-create.js's own doc comment says so) for a
		// finding that does not exist yet -- an unscoped query would find that one too and report a
		// false positive here.
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-expanded-row .peart-evidence-paste-zone").length`, &pasteZoneCount),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-expanded-row .peart-evidence-annotate").length`, &annotateButtonCount),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-expanded-row .peart-evidence-delete").length`, &deleteButtonCount),
		chromedp.Click(".peart-evidence-thumb", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-expanded-row .peart-evidence-toolbar button[class*='peart-evidence-tool-']").length`, &toolbarButtonCount),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-expanded-row .peart-evidence-save").length`, &saveButtonCount),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-expanded-row .peart-evidence-zoom").length`, &zoomCount),
	); err != nil {
		t.Fatalf("chromedp.Run (expand and inspect): %v", err)
	}

	if pasteZoneCount != 0 {
		t.Error("expanded row's read-only evidence still renders a paste zone")
	}
	if annotateButtonCount != 0 {
		t.Error("expanded row's read-only evidence still renders an Annotate button")
	}
	if deleteButtonCount != 0 {
		t.Error("expanded row's read-only evidence still renders a Delete button")
	}
	if toolbarButtonCount != 0 {
		t.Error("expanded row's read-only evidence canvas still renders drawing tool buttons")
	}
	if saveButtonCount != 0 {
		t.Error("expanded row's read-only evidence canvas still renders a Save button")
	}
	if zoomCount != 1 {
		t.Errorf("zoom controls in expanded row's evidence canvas = %d, want 1 (zoom must stay available read-only)", zoomCount)
	}
	watcher.Assert(t)
}

// TestFindingsListShowsRecentFourWithExpandToFull is task 16.4's own required proof (RECENT_LIMIT
// lowered from 5 to 4 in Fase 22's own follow-up pass): with more than RECENT_LIMIT findings in the
// engagement, the table shows only the most recently updated 4 by default, and "View full list"
// switches to the ordinary full, cursor-paginated view that shows every one of them.
func TestFindingsListShowsRecentFourWithExpandToFull(t *testing.T) {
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
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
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

	if recentRows != 4 {
		t.Errorf("rows in the default recent view = %d, want 4 (RECENT_LIMIT)", recentRows)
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
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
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
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Matched by its own row's text, not a positional selector: each row carries both an Edit and
	// an Expand/Collapse button, and their own order must never matter to which one this finds.
	editButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("table.peart-table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, "— low", "Edit")

	// Fase 21's own "ao clicar em Editar... elimine esse passo": the table's own Edit button now
	// passes auto-edit straight through to <peart-finding-editor>, so the editable form -- not the
	// read-only view and its own second "Editar" click -- is what must appear here. A
	// .peart-finding-edit button anywhere on the page after this would mean auto-edit silently
	// stopped working.
	var locationAfterOpen string
	var readOnlyEditButtonCount int
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(editButtonExpr+".click()", nil),
		chromedp.WaitVisible(`peart-finding-editor input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll("peart-finding-editor .peart-finding-edit").length`, &readOnlyEditButtonCount),
		chromedp.Location(&locationAfterOpen),
	); err != nil {
		t.Fatalf("chromedp.Run (open inline editor): %v", err)
	}
	if !strings.HasPrefix(locationAfterOpen, app.BaseURL()+"/findings.html") {
		t.Errorf("location after opening the inline editor = %q, want to stay on findings.html", locationAfterOpen)
	}
	if readOnlyEditButtonCount != 0 {
		t.Errorf("peart-finding-editor still shows %d .peart-finding-edit button(s); clicking the table's own Edit should go straight to the editable form", readOnlyEditButtonCount)
	}

	const newTitle = "Título editado inline pelo teste"
	if err := chromedp.Run(ctx,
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

// TestFindingsListExpandThenEditClosesExpandOverBrowser is Fase 21's own required proof for "quando
// clica em editar o botão de expandir se mantém e não é possível 'Recolher' novamente": a row's own
// Expand and Edit sub-views are mutually exclusive now (_toggleExpand/_toggleEditRow both clear the
// other id's own Set before setting their own) -- expanding a row, then editing the same row, must
// leave no trace of the expanded read-only view behind once editing closes again.
func TestFindingsListExpandThenEditClosesExpandOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Optional chaining throughout: this is also used inside a chromedp.Poll predicate below, which
	// evaluates it repeatedly while _toggleEditRow's own _reload() is still in flight and the table
	// (render()'s own ternary) is briefly absent altogether -- a plain .querySelectorAll on the
	// find()'s own undefined would throw on every one of those ticks instead of just yielding false.
	rowButtonExpr := func(text, label string) string {
		return fmt.Sprintf(`Array.from(
			Array.from(document.querySelectorAll("table.peart-table tbody tr"))
				.find((tr) => tr.textContent.includes(%q))
				?.querySelectorAll("button") ?? []
		).find((b) => b.textContent.trim() === %q)`, text, label)
	}

	var expandButtonLabelAfterEdit string
	var contentReadOnlyPresent bool
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(rowButtonExpr("— low", "Expand")+".click()", nil),
		chromedp.WaitVisible(".peart-finding-preview", chromedp.ByQuery),
		// Editing the same row must take over the sub-row and drop the expanded read-only content --
		// the bug being fixed here left it reachable underneath once editing closed.
		chromedp.Evaluate(rowButtonExpr("— low", "Edit")+".click()", nil),
		chromedp.WaitVisible(`peart-finding-editor input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector(".peart-finding-preview")`, &contentReadOnlyPresent),
		chromedp.Evaluate(rowButtonExpr("— low", "Close")+".click()", nil),
		// Close's own _toggleEditRow calls _reload(): the table is briefly absent altogether while
		// _status is "loading" (render()'s own ternary), so the row this test keeps looking up by its
		// own text has to be waited for again, not assumed still there the instant the editor itself
		// is gone.
		chromedp.WaitNotPresent("peart-finding-editor", chromedp.ByQuery),
		chromedp.Poll(`!!(`+rowButtonExpr("— low", "Expand")+`)`, nil),
		chromedp.Evaluate(rowButtonExpr("— low", "Expand")+".textContent.trim()", &expandButtonLabelAfterEdit),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if contentReadOnlyPresent {
		t.Error(".peart-finding-preview (the expanded read-only view) is still present while editing the same row")
	}
	if expandButtonLabelAfterEdit != "Expand" {
		t.Errorf("Expand button label after closing edit = %q, want %q -- it must not be stuck reading Collapse", expandButtonLabelAfterEdit, "Expand")
	}
	watcher.Assert(t)
}

// TestFindingsListDeleteButtonInTableRowOverBrowser is Fase 21's own required proof for "coloque o
// botão de excluir na linha (tabela) do achado": a draft row's own Delete button lives in the table
// row itself now, not only inside the (now auto-edit) editor, and clicking it removes the finding
// without ever opening the editor first.
func TestFindingsListDeleteButtonInTableRowOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const findingTitle = "Achado descartável para o botão excluir da tabela"
	finding, err := app.Store.CreateFinding(context.Background(), app.Demo.EngagementID, store.FindingInput{
		AssetID: app.Demo.AssetID, Title: findingTitle, Severity: domain.SeverityLow,
	}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	deleteButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("table.peart-table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, findingTitle, "Delete")

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID+"&view=full"),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Click(".peart-findings-show-full-list", chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(`document.querySelector("table.peart-table")?.textContent.includes(%q)`, findingTitle), nil),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Evaluate(deleteButtonExpr+".click()", nil),
		chromedp.Poll(fmt.Sprintf(`!document.querySelector("table.peart-table")?.textContent.includes(%q)`, findingTitle), nil),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if _, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, finding.ID); err == nil {
		t.Error("finding still exists after clicking the table row's own Delete button")
	}
}

// TestFindingsListPublishFromStateCellOverBrowser is Fase 21's own required proof for "remova o
// botão publicar e coloque a funcionalidade dentro da tabela no campo Rascunho," updated for Fase
// 23's own rework of the same feature into a centered dialog (no-trigger: the row's own "Draft"
// button is the only trigger, opening peart-finding-publish.js's own dialog directly via `open()`
// rather than expanding a colspan="9" sub-row): a successful publish updates the row's own State
// cell without a page reload -- _onPublished's own local patch (findings-list.js's own
// connectedCallback) is what that depends on, not a full _reload().
func TestFindingsListPublishFromStateCellOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	// SeedDemo's own findings already carry every field Publish requires (executive summary,
	// technical description, recommendation): no extra setup needed to make this one publishable.
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	stateButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("table.peart-table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, "— low", "Draft")

	var tableHTML string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(stateButtonExpr+".click()", nil),
		// no-trigger means peart-finding-publish itself renders nothing visible until its own dialog
		// is actually open (async: _openPublishDialog awaits updateComplete before calling open());
		// waiting on the confirm button inside it is what actually waits for that, rather than the
		// custom element's own light-DOM wrapper, which has no box of its own to become visible.
		chromedp.WaitVisible(".peart-finding-publish-button", chromedp.ByQuery),
		chromedp.Click(".peart-finding-publish-button", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-finding-publish-result") !== null`, nil),
		// _onPublished's own local patch is what updates the row without a reload; poll for the row
		// no longer reading Draft rather than assuming a fixed delay was enough.
		chromedp.Poll(fmt.Sprintf(
			`!(Array.from(document.querySelectorAll("table.peart-table tbody tr")).find((tr) => tr.textContent.includes(%q))?.textContent.includes("Draft"))`,
			"— low",
		), nil),
		chromedp.OuterHTML("table.peart-table", &tableHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	updated, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if updated.PublishedRevisionID == nil {
		t.Error("finding has no published_revision_id after publishing from the table's own state cell")
	}
}

// TestFindingsListRepublishFromPendingChangesStateCellOverBrowser is the required proof for the
// reported "não tem como tirar do estado Pendências": findings-list.js's own State cell trigger used
// to gate on publication_state === "draft" alone, so a finding already published once and then
// edited (published_with_pending_changes, "Pendências") had no discoverable way back to Published
// from the table -- api.publishFinding already cleared that state correctly server-side
// (TestFindingPublishAfterEditShowsChangedFieldsList proves as much), the gap was purely a missing
// trigger, now PUBLISHABLE_STATES.
func TestFindingsListRepublishFromPendingChangesStateCellOverBrowser(t *testing.T) {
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

	browserCtx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	stateButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("table.peart-table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, "editado", "Published, with pending changes")

	if err := chromedp.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(stateButtonExpr+".click()", nil),
		chromedp.WaitVisible(".peart-finding-publish-button", chromedp.ByQuery),
		chromedp.Click(".peart-finding-publish-button", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-finding-publish-result") !== null`, nil),
		// _onPublished's own local patch always sets "published" regardless of the row's prior state
		// (see findings-list.js), so polling for the row no longer reading "pending changes" is enough
		// to prove this specific gap closed, the same shape as the sibling draft test above.
		chromedp.Poll(fmt.Sprintf(
			`!(Array.from(document.querySelectorAll("table.peart-table tbody tr")).find((tr) => tr.textContent.includes(%q))?.textContent.includes("pending changes"))`,
			"editado",
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	updated, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if updated.HasPendingChanges {
		t.Error("has_pending_changes is still true after republishing from the table's own state cell")
	}
	if updated.PublishedRevisionID == nil {
		t.Error("finding has no published_revision_id after republishing from the table's own state cell")
	}
}

// TestFindingsListPublishIncompleteOpensHighlightedEditOverBrowser is the required proof for the
// reported "não deveria ser esse caminho Rascunho->Publicar->Erro": clicking a draft row's own
// state cell and confirming publish, when the finding is missing required content, must not just
// show one error sentence in a dialog with no direct path forward -- it must dismiss that dialog,
// expand the row straight into edit (the same auto-edit shape _toggleEditRow already gives a manual
// "Edit" click), and highlight (.peart-field--highlight, web/components.css) exactly the fields
// domain.IncompleteSnapshotError named as missing. Direct API calls (Burp, ZAP, a bypassed
// interface) still only ever see the sanitized 422 body TestPublishRefusedWithIncompleteFinding-
// CreatesNoRevision (internal/httpapi/publish_test.go) already proves -- this is a frontend
// convenience layered on top of that, not a replacement for it.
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

	ctx2, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx2, cancel = context.WithTimeout(ctx2, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx2, t)

	stateButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("table.peart-table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, "Achado incompleto", "Draft")

	var highlightedFields []string
	if err := chromedp.Run(ctx2,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID+"&view=full"),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(stateButtonExpr+".click()", nil),
		chromedp.WaitVisible(".peart-finding-publish-button", chromedp.ByQuery),
		chromedp.Click(".peart-finding-publish-button", chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-editor .peart-field--highlight", chromedp.ByQuery),
		chromedp.WaitNotPresent(".peart-finding-publish-dialog[open]", chromedp.ByQuery),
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

// TestFindingsListExpandDropsStaleCacheAfterEditOverBrowser is Fase 22's own required proof for
// "mesmo com os itens preenchidos não aparece nada na expansão": _expandedContent caches a finding
// by id the first time a row is expanded (task 13.2's own "collapsing and reopening the same row
// never refetches"), which is exactly wrong the moment that same row gets edited afterwards --
// without dropping the cache entry, expanding it again would show what the finding looked like
// before the edit, not what was just saved. Expand once (to populate the stale entry), edit and
// save a real change, close, then expand again: the fresh value must be what shows.
func TestFindingsListExpandDropsStaleCacheAfterEditOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	rowButtonExpr := func(text, label string) string {
		return fmt.Sprintf(`Array.from(
			Array.from(document.querySelectorAll("table.peart-table tbody tr"))
				.find((tr) => tr.textContent.includes(%q))
				?.querySelectorAll("button") ?? []
		).find((b) => b.textContent.trim() === %q)`, text, label)
	}
	const newSummary = "Resumo alterado pelo teste de cache"

	var expandedHTML string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		// Expand once, to populate the cache this bug left stale.
		chromedp.Evaluate(rowButtonExpr("— low", "Expand")+".click()", nil),
		chromedp.WaitVisible(".peart-finding-preview", chromedp.ByQuery),
		chromedp.Evaluate(rowButtonExpr("— low", "Collapse")+".click()", nil),
		chromedp.WaitNotPresent(".peart-finding-preview", chromedp.ByQuery),
		chromedp.Evaluate(rowButtonExpr("— low", "Edit")+".click()", nil),
		chromedp.WaitVisible(`peart-finding-editor textarea[name="executive_summary"]`, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const el = document.querySelector('peart-finding-editor textarea[name="executive_summary"]');
			el.value = %q;
			el.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, newSummary), nil),
		chromedp.Click("peart-finding-editor .peart-finding-save", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent === "All saved"`, nil),
		chromedp.Evaluate(rowButtonExpr("— low", "Close")+".click()", nil),
		chromedp.WaitNotPresent("peart-finding-editor", chromedp.ByQuery),
		chromedp.Poll(`!!(`+rowButtonExpr("— low", "Expand")+`)`, nil),
		chromedp.Evaluate(rowButtonExpr("— low", "Expand")+".click()", nil),
		chromedp.WaitVisible(".peart-finding-preview", chromedp.ByQuery),
		chromedp.OuterHTML(".peart-finding-preview", &expandedHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(expandedHTML, newSummary) {
		t.Errorf("expanded content after editing = %s, want it to contain the just-saved %q", expandedHTML, newSummary)
	}
}
