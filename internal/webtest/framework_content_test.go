package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/framework"
)

// mustCreateContentTestFramework creates a small, not-yet-adopted framework directly through the
// store, the same shortcut internal/httpapi/framework_test.go's own mustCreateTestFramework takes:
// there is no route to create one outside a real catalogue import, which the bundled-catalogue
// tests already exercise separately.
func mustCreateContentTestFramework(t *testing.T, app *App, family string) {
	t.Helper()
	if _, err := app.Store.CreateFramework(context.Background(), &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: family, Version: "1.0", Locale: "en",
		Name: "Content Test Framework",
		Categories: []framework.Category{
			{Code: "CAT1", Name: "Category One", Tests: []framework.TestCase{{Code: "T1", Title: "First test"}}},
		},
	}, false); err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
}

// TestAddCategoryAndTestCaseToDerivedFrameworkOverBrowser is task 15.7's own required proof:
// docs/framework-format.md section 4's "acrescentar checagens próprias" -- store.CreateCategory and
// store.CreateTestCase existed, tested, only from this task on, with real routes and a real UI
// reaching both for the first time. Adds a category the seed catalogue never had, then a test case
// inside it, then corrects an inherited test case's own title, all on a framework no engagement has
// adopted. Task FRAMEWORKS-RESTYLE-1 moves these forms from an expandable table row into the detail
// drawer, opened via "View" -- every selector below now scopes to frameworkDrawerSel rather than the
// retired .peart-framework-test-cases-row wrapper. Task FRAMEWORKS-RESTYLE-2 moves the edit-test-case
// form specifically one step further, out of its own remaining <tr> and into the drawer body proper
// (every other admin form's own home since phase 1) -- its submit button is found off the field
// itself now, not a wrapper class the table row used to carry.
func TestAddCategoryAndTestCaseToDerivedFrameworkOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	mustCreateContentTestFramework(t, app, "content-editable")

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		// Not just chromedp.WaitVisible("peart-framework-list table.peart-table--card"): the table
		// exists (empty) before GET /frameworks resolves, and evaluating frameworkRowButtonExpr
		// against that intermediate state finds no matching row, so .querySelectorAll throws on
		// undefined -- waiting on the seeded framework's own name is waiting for the real data to
		// have landed.
		chromedp.Poll(`document.querySelector("peart-framework-list")?.textContent.includes("Content Test Framework")`, nil),
		chromedp.Evaluate(frameworkRowButtonExpr("Content Test Framework", "View")+".click()", nil),
		chromedp.WaitVisible(frameworkDrawerSel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and open detail): %v", err)
	}

	// Add a category the seed catalogue never had. Matched by its own text, not a positional
	// selector: "New category" and "New test case" both render a button[type="submit"] with the
	// same class, so a compound-class selector alone would be ambiguous between the two.
	addCategoryButtonExpr := fmt.Sprintf(`Array.from(document.querySelectorAll(%q))
		.find((b) => b.textContent.trim() === "Add category")`, frameworkDrawerSel+` button[type="submit"]`)
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`input[id="new-category-code"]`, chromedp.ByQuery),
		setInputValue(`input[id="new-category-code"]`, "CUSTOM"),
		setInputValue(`input[id="new-category-name"]`, "Custom checks"),
		chromedp.Evaluate(addCategoryButtonExpr+".click()", nil),
		chromedp.Poll(`document.querySelector('select[id="new-test-case-category"]')?.options.length >= 3`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (add category): %v", err)
	}

	// Add a test case inside the new category.
	const newTestCaseTitle = "A custom check the source catalogue never had"
	addTestCaseButtonExpr := fmt.Sprintf(`Array.from(document.querySelectorAll(%q))
		.find((b) => b.textContent.trim() === "Add test case")`, frameworkDrawerSel+` button[type="submit"]`)
	if err := chromedp.Run(ctx,
		selectOptionByText(`select[id="new-test-case-category"]`, "Custom checks"),
		setInputValue(`input[id="new-test-case-code"]`, "CUSTOM-1"),
		setInputValue(`input[id="new-test-case-title"]`, newTestCaseTitle),
		chromedp.Evaluate(addTestCaseButtonExpr+".click()", nil),
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector(%q)?.textContent.includes(%q)`, frameworkDrawerSel, newTestCaseTitle,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (add test case): %v", err)
	}

	// Correct the inherited test case's own title.
	editButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll(%q))
			.find((tr) => tr.textContent.includes("T1"))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === "Edit")`, frameworkDrawerSel+" table tbody tr")
	const correctedTitle = "First test, corrected"
	// task FRAMEWORKS-RESTYLE-2: the edit-test-case form left the test cases table's own <tr> for the
	// drawer body, the same place every other admin form already renders, so its own submit button is
	// found off the field itself (input[id="test-case-edit-title"]'s own <form>) rather than a wrapper
	// class the table row used to carry.
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(editButtonExpr+".click()", nil),
		chromedp.WaitVisible(`input[id="test-case-edit-title"]`, chromedp.ByQuery),
		setInputValue(`input[id="test-case-edit-title"]`, correctedTitle),
		chromedp.Evaluate(
			`document.querySelector('input[id="test-case-edit-title"]').closest("form")
				.querySelector('button[type="submit"]').click()`,
			nil,
		),
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector(%q)?.textContent.includes(%q)`, frameworkDrawerSel, correctedTitle,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (edit test case): %v", err)
	}

	var drawerHTML string
	if err := chromedp.Run(ctx,
		chromedp.OuterHTML(frameworkDrawerSel, &drawerHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read drawer): %v", err)
	}
	if !strings.Contains(drawerHTML, newTestCaseTitle) {
		t.Errorf("test cases table does not contain the new test case %q:\n%s", newTestCaseTitle, drawerHTML)
	}
	if !strings.Contains(drawerHTML, correctedTitle) {
		t.Errorf("test cases table does not contain the corrected title %q:\n%s", correctedTitle, drawerHTML)
	}
	if strings.Contains(drawerHTML, "First test<") {
		t.Errorf("test cases table still shows the original, uncorrected title:\n%s", drawerHTML)
	}
	watcher.Assert(t)
}

// TestEditTestCaseFormRendersInDrawerBodyNotTableRowOverBrowser is task FRAMEWORKS-RESTYLE-2's own
// required structural proof: clicking "Edit" on a test case no longer expands a <tr><td colspan>
// inside the test cases table (phase 1's own explicit compromise) -- it opens the same house form
// section every other admin form in this drawer already uses, in the drawer body, with its own
// section heading, and its own <form> is not a descendant of any <tr> at all.
func TestEditTestCaseFormRendersInDrawerBodyNotTableRowOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	mustCreateContentTestFramework(t, app, "restyle2-structure")

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	editButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll(%q))
			.find((tr) => tr.textContent.includes("T1"))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === "Edit")`, frameworkDrawerSel+" table tbody tr")

	var headingText string
	var formIsInsideRow bool
	var formIsInsideDrawerBody bool
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		chromedp.Poll(`document.querySelector("peart-framework-list")?.textContent.includes("Content Test Framework")`, nil),
		chromedp.Evaluate(frameworkRowButtonExpr("Content Test Framework", "View")+".click()", nil),
		chromedp.WaitVisible(frameworkDrawerSel, chromedp.ByQuery),
		chromedp.Evaluate(editButtonExpr+".click()", nil),
		chromedp.WaitVisible(`input[id="test-case-edit-title"]`, chromedp.ByQuery),
		chromedp.Evaluate(
			`document.querySelector('input[id="test-case-edit-title"]').closest("form")
				.querySelector("h4")?.textContent.trim()`,
			&headingText,
		),
		chromedp.Evaluate(
			`!!document.querySelector('input[id="test-case-edit-title"]').closest("tr")`,
			&formIsInsideRow,
		),
		chromedp.Evaluate(
			`!!document.querySelector('input[id="test-case-edit-title"]').closest(".peart-drawer-body")`,
			&formIsInsideDrawerBody,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if headingText != "Edit test case" {
		t.Errorf("edit-test-case form's own section heading = %q, want %q", headingText, "Edit test case")
	}
	if formIsInsideRow {
		t.Error("edit-test-case form is still inside a <tr>, want it in the drawer body instead")
	}
	if !formIsInsideDrawerBody {
		t.Error("edit-test-case form is not inside .peart-drawer-body, want it rendered there like every other admin form")
	}
}

// TestReopeningDrawerClearsStaleEditTestCaseFormOverBrowser proves task FRAMEWORKS-RESTYLE-2's own
// _openDetail reset: starting to edit a test case, then closing the drawer without submitting and
// reopening it, must not leave that edit form open with its own stale title text. The old
// <tr><td colspan> version this replaced could never leak this way -- _editingTestCaseId only ever
// matched a specific row still on screen, so a closed drawer simply had no row left to match against.
// The body-level form has no such row to scope itself to, so this reset is now load-bearing.
func TestReopeningDrawerClearsStaleEditTestCaseFormOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	mustCreateContentTestFramework(t, app, "restyle2-reopen")

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	editButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll(%q))
			.find((tr) => tr.textContent.includes("T1"))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === "Edit")`, frameworkDrawerSel+" table tbody tr")

	var editFormPresentAfterReopen bool
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		chromedp.Poll(`document.querySelector("peart-framework-list")?.textContent.includes("Content Test Framework")`, nil),
		chromedp.Evaluate(frameworkRowButtonExpr("Content Test Framework", "View")+".click()", nil),
		chromedp.WaitVisible(frameworkDrawerSel, chromedp.ByQuery),
		chromedp.Evaluate(editButtonExpr+".click()", nil),
		chromedp.WaitVisible(`input[id="test-case-edit-title"]`, chromedp.ByQuery),
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotPresent(frameworkDrawerSel, chromedp.ByQuery),
		chromedp.Evaluate(frameworkRowButtonExpr("Content Test Framework", "View")+".click()", nil),
		chromedp.WaitVisible(frameworkDrawerSel, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector('input[id="test-case-edit-title"]')`, &editFormPresentAfterReopen),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if editFormPresentAfterReopen {
		t.Error("edit-test-case form is still open after closing and reopening the drawer, want it cleared")
	}
}

// TestDeactivateTestCaseOverBrowser proves the other half of task 15.7: turning off a test case a
// derived copy inherited but does not want, without deleting it -- test_case.is_active, reachable
// from the interface for the first time.
func TestDeactivateTestCaseOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	mustCreateContentTestFramework(t, app, "deactivatable")

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		chromedp.Poll(`document.querySelector("peart-framework-list")?.textContent.includes("Content Test Framework")`, nil),
		chromedp.Evaluate(frameworkRowButtonExpr("Content Test Framework", "View")+".click()", nil),
		chromedp.WaitVisible(frameworkDrawerSel+" table", chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (login and open detail): %v", err)
	}

	deactivateButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll(%q))
			.find((tr) => tr.textContent.includes("T1"))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === "Deactivate")`, frameworkDrawerSel+" table tbody tr")
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(deactivateButtonExpr+".click()", nil),
		chromedp.Poll(fmt.Sprintf(`!document.querySelector(%q)?.textContent.includes("T1")`, frameworkDrawerSel), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (deactivate): %v", err)
	}

	// Once off, T1 is gone for good from the default view -- reactivating it needs the "Show
	// inactive test cases" checkbox first, the only way this codebase offers to see it again.
	if err := chromedp.Run(ctx,
		chromedp.Click(frameworkDrawerSel+` input[type="checkbox"]`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(`document.querySelector(%q)?.textContent.includes("T1")`, frameworkDrawerSel), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (show inactive): %v", err)
	}

	var rowHTML string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(fmt.Sprintf(`Array.from(document.querySelectorAll(%q))
			.find((tr) => tr.textContent.includes("T1")).outerHTML`, frameworkDrawerSel+" table tbody tr"), &rowHTML),
	); err != nil {
		t.Fatalf("chromedp.Run (read inactive row): %v", err)
	}
	if !strings.Contains(rowHTML, "inactive") {
		t.Errorf("row for the deactivated test case = %s, want it marked inactive", rowHTML)
	}

	reactivateButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll(%q))
			.find((tr) => tr.textContent.includes("T1"))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === "Reactivate")`, frameworkDrawerSel+" table tbody tr")
	// Scoped to the T1 row itself, not the whole drawer: the "Show inactive test cases" checkbox
	// label in that same drawer also contains the substring "inactive", which made an earlier
	// version of this check permanently false (a timeout, not a false pass) regardless of whether
	// T1 itself was still marked inactive.
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(reactivateButtonExpr+".click()", nil),
		chromedp.Poll(fmt.Sprintf(`!Array.from(document.querySelectorAll(%q))
			.find((tr) => tr.textContent.includes("T1"))
			?.textContent.includes("inactive")`, frameworkDrawerSel+" table tbody tr"), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (reactivate): %v", err)
	}

	// Unchecking "Show inactive" and confirming T1 is back proves the reactivation reached the
	// server, not only that the checkbox's own local state changed.
	if err := chromedp.Run(ctx,
		chromedp.Click(frameworkDrawerSel+` input[type="checkbox"]`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(`document.querySelector(%q)?.textContent.includes("T1")`, frameworkDrawerSel), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (hide inactive again): %v", err)
	}

	watcher.Assert(t)
}

// TestFrameworkContentEditingHiddenWhenAdopted is the negative proof this task's own store-level
// guard (ErrFrameworkAdopted) needs at the interface too: once an engagement has adopted a
// framework, neither the per-row Edit/Deactivate buttons nor the New category/New test case forms
// are offered at all, not merely refused server side after the fact.
func TestFrameworkContentEditingHiddenWhenAdopted(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	mustCreateContentTestFramework(t, app, "adopted-hidden")

	ctx := context.Background()
	fws, err := app.Store.ListFrameworks(ctx, "", 10)
	if err != nil {
		t.Fatalf("ListFrameworks: %v", err)
	}
	var frameworkID string
	for _, fw := range fws {
		if fw.Family == "adopted-hidden" {
			frameworkID = fw.ID
		}
	}
	if frameworkID == "" {
		t.Fatal("could not find the seeded framework")
	}
	if _, err := app.DB.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`,
		app.Demo.EngagementID, frameworkID,
	); err != nil {
		t.Fatalf("adopt framework: %v", err)
	}

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	var drawerHTML string
	if err := chromedp.Run(cctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		chromedp.Poll(`document.querySelector("peart-framework-list")?.textContent.includes("Content Test Framework")`, nil),
		chromedp.Evaluate(frameworkRowButtonExpr("Content Test Framework", "View")+".click()", nil),
		chromedp.WaitVisible(frameworkDrawerSel, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(`document.querySelector(%q)?.textContent.includes("T1")`, frameworkDrawerSel), nil),
		chromedp.OuterHTML(frameworkDrawerSel, &drawerHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if strings.Contains(drawerHTML, "New category") || strings.Contains(drawerHTML, "New test case") {
		t.Error("content editing forms are offered for an adopted framework")
	}
	if strings.Contains(drawerHTML, ">Edit<") || strings.Contains(drawerHTML, "Deactivate") {
		t.Error("per-row Edit/Deactivate buttons are offered for an adopted framework")
	}
	watcher.Assert(t)
}

// TestEditAndDeleteCategoryOverBrowser is the category-management half of task 15.7's own
// "acrescentar checagens próprias": store.UpdateCategory and store.DeleteCategory existed, tested,
// only from this task on, with real routes and a real UI reaching both for the first time. Renames
// a category the seed catalogue never had, then deletes it once its own test case has been
// deactivated -- deleting it while non-empty is covered separately at the store and HTTP levels
// (ErrCategoryHasTestCases), since reaching that refusal through the UI needs nothing this test
// does not already prove works.
func TestEditAndDeleteCategoryOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	mustCreateContentTestFramework(t, app, "category-editable")

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		chromedp.Poll(`document.querySelector("peart-framework-list")?.textContent.includes("Content Test Framework")`, nil),
		chromedp.Evaluate(frameworkRowButtonExpr("Content Test Framework", "View")+".click()", nil),
		chromedp.WaitVisible(frameworkDrawerSel+" table", chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (login and open detail): %v", err)
	}

	// Add a category with no test case of its own -- the one this test edits and deletes,
	// deliberately not the seed fixture's own CAT1 (which owns T1 and would refuse deletion).
	addCategoryButtonExpr := fmt.Sprintf(`Array.from(document.querySelectorAll(%q))
		.find((b) => b.textContent.trim() === "Add category")`, frameworkDrawerSel+` button[type="submit"]`)
	if err := chromedp.Run(ctx,
		setInputValue(`input[id="new-category-code"]`, "TEMP"),
		setInputValue(`input[id="new-category-name"]`, "Temporary category"),
		chromedp.Evaluate(addCategoryButtonExpr+".click()", nil),
		chromedp.Poll(
			`document.querySelector(".peart-framework-categories-list")?.textContent.includes("Temporary category")`, nil,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (add category): %v", err)
	}

	// Rename it.
	categoryEditButtonExpr := `Array.from(
		Array.from(document.querySelectorAll(".peart-framework-categories-list li"))
			.find((li) => li.textContent.includes("Temporary category"))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === "Edit")`
	const renamedCategory = "Renamed category"
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(categoryEditButtonExpr+".click()", nil),
		chromedp.WaitVisible(".peart-framework-categories-list input[type=\"text\"]", chromedp.ByQuery),
		setInputValue(`.peart-framework-categories-list input[type="text"]`, renamedCategory),
		chromedp.Click(`.peart-framework-categories-list form button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector(".peart-framework-categories-list")?.textContent.includes(%q)`, renamedCategory,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (rename category): %v", err)
	}

	// Delete it.
	categoryDeleteButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll(".peart-framework-categories-list li"))
			.find((li) => li.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === "Delete")`, renamedCategory)
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(categoryDeleteButtonExpr+".click()", nil),
		chromedp.Poll(fmt.Sprintf(
			`!document.querySelector(".peart-framework-categories-list")?.textContent.includes(%q)`, renamedCategory,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (delete category): %v", err)
	}

	watcher.Assert(t)
}
