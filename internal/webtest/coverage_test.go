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

// seedCoverageFixture inserts one framework with two categories directly via SQL: internal/store has
// no production method for creating a framework, category or test case (only
// internal/store/coverage_test.go's own unexported test helpers do, in package store, unreachable
// from here), because frameworks/import (api/openapi.yaml) is not implemented in internal/httpapi
// yet. This stays local to this file rather than webtest's shared seedDemo, since no other test needs
// it -- see App.DB's own doc comment for why this kind of direct SQL is here at all.
//
// Category A gets three test cases, one of which is set to tested_no_finding via Store.SetCoverage
// before the caller ever touches it -- origin "manual" -- so a bulk apply over category A has
// something real to preserve. Category B gets two test cases with no coverage row at all, the
// ordinary state of a just-started asset.
func seedCoverageFixture(t *testing.T, app *App, engagementID string) (categoryAID, categoryBID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)

	const frameworkID = "webtest-framework"
	if _, err := app.DB.ExecContext(ctx, `
		INSERT INTO framework (id, slug, name, version, is_seed, is_active, created_at, updated_at)
		VALUES (?, 'webtest-framework', 'Framework de demonstração', '1.0', 0, 1, ?, ?)`,
		frameworkID, now, now,
	); err != nil {
		t.Fatalf("seed framework: %v", err)
	}
	// Adopting a framework (PUT /engagements/{id}/frameworks) has no store method yet either (see
	// internal/store/framework.go's own doc comment): a fresh engagement_framework row is the only
	// way ListEngagementFrameworks -- and so the coverage page itself -- ever sees this framework.
	if _, err := app.DB.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`,
		engagementID, frameworkID,
	); err != nil {
		t.Fatalf("seed engagement_framework: %v", err)
	}

	categoryAID, categoryBID = "webtest-cat-a", "webtest-cat-b"
	for _, cat := range []struct{ id, code, name string }{
		{categoryAID, "A", "Categoria A"},
		{categoryBID, "B", "Categoria B"},
	} {
		if _, err := app.DB.ExecContext(ctx, `
			INSERT INTO test_case_category (id, framework_id, code, name, position) VALUES (?, ?, ?, ?, 0)`,
			cat.id, frameworkID, cat.code, cat.name,
		); err != nil {
			t.Fatalf("seed category %s: %v", cat.id, err)
		}
	}

	testCaseIDs := map[string][]string{categoryAID: nil, categoryBID: nil}
	seeds := []struct{ categoryID, code string }{
		{categoryAID, "TC-A1"}, {categoryAID, "TC-A2"}, {categoryAID, "TC-A3"},
		{categoryBID, "TC-B1"}, {categoryBID, "TC-B2"},
	}
	for i, s := range seeds {
		id := fmt.Sprintf("webtest-tc-%d", i+1)
		if _, err := app.DB.ExecContext(ctx, `
			INSERT INTO test_case (id, framework_id, category_id, code, title, position, is_active)
			VALUES (?, ?, ?, ?, ?, ?, 1)`,
			id, frameworkID, s.categoryID, s.code, "Caso de teste "+s.code, i,
		); err != nil {
			t.Fatalf("seed test case %s: %v", id, err)
		}
		testCaseIDs[s.categoryID] = append(testCaseIDs[s.categoryID], id)
	}

	firstInCategoryA := testCaseIDs[categoryAID][0]
	if _, err := app.Store.SetCoverage(ctx, engagementID, app.Demo.AssetID, firstInCategoryA,
		store.CoverageInput{Status: domain.CoverageTestedNoFinding}, &app.Demo.Admin.UserID,
	); err != nil {
		t.Fatalf("seed manual coverage row: %v", err)
	}

	return categoryAID, categoryBID
}

// TestCoverageMatrixShowsGroupedCategoriesWithCounts is docs/ux-flows.md section 7's own first
// step: grouped by framework and category, with per-status counters -- including a test case that
// has no coverage row at all yet, shown as not_tested, the ordinary state for a just-started asset,
// not an error.
func TestCoverageMatrixShowsGroupedCategoriesWithCounts(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seedCoverageFixture(t, app, app.Demo.EngagementID)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var categoryCount int
	var countsTextA string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/coverage.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-coverage-category", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-coverage-category").length`, &categoryCount),
		chromedp.Text(".peart-coverage-category:first-of-type .peart-coverage-counts", &countsTextA, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if categoryCount != 2 {
		t.Fatalf("category sections rendered = %d, want 2", categoryCount)
	}
	if !strings.Contains(countsTextA, "Tested, no finding: 1") {
		t.Errorf("category A counts = %q, want it to include the one manually set row", countsTextA)
	}
	if !strings.Contains(countsTextA, "Not tested: 2") {
		t.Errorf("category A counts = %q, want the other two (no coverage row yet) counted as not tested", countsTextA)
	}
	watcher.Assert(t)
}

// TestCoverageMatrixPicksAssetWhenNoneSelected is the required proof for a reported dead end: every
// link into this page (the panel's own "Cobertura," the engagement screen's own) only ever carries
// `?engagement=`, since coverage is per-asset and neither one knows which asset the pentester wants
// yet -- the old plain error state's own "Tentar novamente" could never succeed, since nothing ever
// set an asset afterward. This proves the fix reaches all the way through: a working picker listing
// the engagement's own asset, that a click actually leads to a real, working matrix for it.
func TestCoverageMatrixPicksAssetWhenNoneSelected(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seedCoverageFixture(t, app, app.Demo.EngagementID)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var pickerLinkText string
	var categoryCount int
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		// No &asset= anywhere in this URL: exactly what every real link into this page sends today.
		chromedp.Navigate(app.BaseURL()+"/coverage.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-coverage-asset-picker a", chromedp.ByQuery),
		chromedp.Text(".peart-coverage-asset-picker a", &pickerLinkText, chromedp.ByQuery),
		ClickWhenStill(".peart-coverage-asset-picker a"),
		chromedp.WaitVisible(".peart-coverage-category", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-coverage-category").length`, &categoryCount),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(pickerLinkText, "Aplicação web principal") {
		t.Errorf("picker's own link text = %q, want the demo asset's own name", pickerLinkText)
	}
	if categoryCount != 2 {
		t.Fatalf("category sections rendered after picking the asset = %d, want 2 (the seeded fixture)", categoryCount)
	}
	watcher.Assert(t)
}

// TestCoverageMatrixBulkApplyInformsWrittenAndPreserved is the plan's own acceptance line:
// "informa escritas e preservadas." Applying a status to category A must write the two rows with no
// prior manual choice and leave the manually set one exactly as it was.
func TestCoverageMatrixBulkApplyInformsWrittenAndPreserved(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seedCoverageFixture(t, app, app.Demo.EngagementID)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var messageText, countsAfter string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/coverage.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-coverage-category", chromedp.ByQuery),
		// Category A is rendered first (frameworkName/categoryName sort "Categoria A" before "B").
		chromedp.Evaluate(`(() => {
			const select = document.querySelector(".peart-coverage-category:first-of-type .peart-coverage-bulk-status");
			select.value = "tested_with_finding";
			select.dispatchEvent(new Event("change", { bubbles: true }));
		})()`, nil),
		ClickWhenStill(".peart-coverage-category:first-of-type .peart-coverage-bulk-apply"),
		chromedp.WaitVisible(".peart-coverage-category:first-of-type .peart-coverage-bulk-message", chromedp.ByQuery),
		chromedp.Text(".peart-coverage-category:first-of-type .peart-coverage-bulk-message", &messageText, chromedp.ByQuery),
		chromedp.Text(".peart-coverage-category:first-of-type .peart-coverage-counts", &countsAfter, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(messageText, "2 updated") || !strings.Contains(messageText, "1 preserved") {
		t.Errorf("bulk apply message = %q, want it to report 2 written and 1 preserved", messageText)
	}
	if !strings.Contains(countsAfter, "Tested, with finding: 2") {
		t.Errorf("counts after bulk apply = %q, want 2 rows now tested_with_finding", countsAfter)
	}
	if !strings.Contains(countsAfter, "Tested, no finding: 1") {
		t.Errorf("counts after bulk apply = %q, want the manually set row preserved as tested_no_finding", countsAfter)
	}
	watcher.Assert(t)
}

// TestCoverageMatrixIndividualEditRequiresReasonAndSaves is the item-by-item half of
// docs/ux-flows.md section 7: a status that requires a reason is refused before any write, and once
// filled in, saves.
func TestCoverageMatrixIndividualEditRequiresReasonAndSaves(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seedCoverageFixture(t, app, app.Demo.EngagementID)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// The manually seeded row (TC-A1, category A, sorted first) already carries a real coverage id,
	// so its own per-row Salvar is reachable without a bulk apply first.
	const rowSelector = `tr[data-test-case-id="webtest-tc-1"]`

	var rowErrorText, originText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/coverage.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(rowSelector, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const select = document.querySelector('%s select');
			select.value = "not_applicable";
			select.dispatchEvent(new Event("change", { bubbles: true }));
		})()`, rowSelector), nil),
		ClickWhenStill(rowSelector+" .peart-coverage-row-save"),
		chromedp.WaitVisible(rowSelector+" .peart-coverage-row-error", chromedp.ByQuery),
		chromedp.Text(rowSelector+" .peart-coverage-row-error", &rowErrorText, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const input = document.querySelector('%s input[type="text"]');
			input.value = "Fora do escopo combinado";
			input.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, rowSelector), nil),
		ClickWhenStill(rowSelector+" .peart-coverage-row-save"),
		// A successful save clears the local edit, and the Salvar button only renders while dirty:
		// its disappearance is the save completing.
		chromedp.WaitNotPresent(rowSelector+" .peart-coverage-row-save", chromedp.ByQuery),
		chromedp.Text(rowSelector+" td:nth-child(5)", &originText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(rowErrorText, "A reason is required") {
		t.Errorf("row error before filling a reason = %q, want it to demand a reason", rowErrorText)
	}
	if strings.TrimSpace(originText) != "Manual" {
		t.Errorf("origin after saving = %q, want %q", originText, "Manual")
	}

	rows, err := app.Store.ListCoverage(context.Background(), app.Demo.EngagementID,
		store.CoverageFilter{AssetID: app.Demo.AssetID}, "", 200)
	if err != nil {
		t.Fatalf("ListCoverage: %v", err)
	}
	var found bool
	for _, row := range rows {
		if row.TestCaseID == "webtest-tc-1" {
			found = true
			if row.Status != domain.CoverageNotApplicable {
				t.Errorf("persisted status = %q, want %q", row.Status, domain.CoverageNotApplicable)
			}
			if row.Reason != "Fora do escopo combinado" {
				t.Errorf("persisted reason = %q, want %q", row.Reason, "Fora do escopo combinado")
			}
		}
	}
	if !found {
		t.Fatal("webtest-tc-1 not found in ListCoverage after saving")
	}
	watcher.Assert(t)
}

// TestCoverageMatrixIndividualEditWithNoExistingRowSaves is task COVERAGE-ROW-UPSERT's own required
// proof: TC-A2 (seedCoverageFixture) has no coverage row at all yet -- the ordinary state of a
// just-started asset -- so this is the case that used to render with the status select disabled and
// no way to set it without the category's own bulk apply first. PUT /engagements/{id}/coverage
// (a single-row upsert) is what the per-row Salvar now calls instead of PATCH /coverage/{id}, which
// this row had no id to address.
func TestCoverageMatrixIndividualEditWithNoExistingRowSaves(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seedCoverageFixture(t, app, app.Demo.EngagementID)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const rowSelector = `tr[data-test-case-id="webtest-tc-2"]`

	var selectDisabled bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/coverage.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(rowSelector, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`document.querySelector('%s select').disabled`, rowSelector), &selectDisabled),
	); err != nil {
		t.Fatalf("chromedp.Run (initial state): %v", err)
	}
	if selectDisabled {
		t.Fatal("status select for a test case with no coverage row is disabled, want it editable")
	}

	var originText string
	if err := browserrun.Run(ctx,
		selectOptionByText(rowSelector+" select", "Tested, no finding"),
		ClickWhenStill(rowSelector+" .peart-coverage-row-save"),
		// A successful save clears the local edit, and the Salvar button only renders while dirty:
		// its disappearance is the save completing.
		chromedp.WaitNotPresent(rowSelector+" .peart-coverage-row-save", chromedp.ByQuery),
		chromedp.Text(rowSelector+" td:nth-child(5)", &originText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (edit and save): %v", err)
	}
	if strings.TrimSpace(originText) != "Manual" {
		t.Errorf("origin after saving a row with no prior coverage = %q, want %q", originText, "Manual")
	}

	rows, err := app.Store.ListCoverage(context.Background(), app.Demo.EngagementID,
		store.CoverageFilter{AssetID: app.Demo.AssetID}, "", 200)
	if err != nil {
		t.Fatalf("ListCoverage: %v", err)
	}
	var found bool
	for _, row := range rows {
		if row.TestCaseID == "webtest-tc-2" {
			found = true
			if row.Status != domain.CoverageTestedNoFinding {
				t.Errorf("persisted status = %q, want %q", row.Status, domain.CoverageTestedNoFinding)
			}
			if row.Origin != store.CoverageOriginManual {
				t.Errorf("persisted origin = %q, want %q", row.Origin, store.CoverageOriginManual)
			}
		}
	}
	if !found {
		t.Fatal("webtest-tc-2 not found in ListCoverage after saving -- the row was never created")
	}
	watcher.Assert(t)
}
