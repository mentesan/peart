package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/store"
)

// methodologyTableContainsTextExpr is a chromedp.Poll predicate: true once peart-methodology-list's
// own <tbody> text contains want. Optional chaining tolerates the tbody not existing yet, the same
// reasoning library_test.go's own tableContainsTextExpr already documents.
func methodologyTableContainsTextExpr(want string) string {
	return fmt.Sprintf(`document.querySelector("peart-methodology-list tbody")?.textContent.includes(%q)`, want)
}

// rowButtonExpr is a JS expression finding the button whose own text is exactly label, inside
// whichever <tbody> row's own text contains rowText -- the same "match the row by its own content,
// not by position" reasoning client_edit_test.go's own deleteButtonExpr already uses, since a
// system-origin row and a user-origin one sit in the same table with a different button set.
func rowButtonExpr(rowText, label string) string {
	return fmt.Sprintf(`(() => {
		const row = Array.from(document.querySelectorAll("peart-methodology-list tbody tr"))
			.find((tr) => tr.textContent.includes(%q));
		if (!row) return null;
		return Array.from(row.querySelectorAll("button")).find((b) => b.textContent.trim() === %q) ?? null;
	})()`, rowText, label)
}

// TestMethodologyListShowsCatalogueOverBrowser is task METHODOLOGIES-SCREEN's own required proof
// for the list half: the nav item "Metodologias" reaches /methodologies.html (the URL and label
// FRAMEWORKS-RENAME freed), the catalogue renders as a card table (.peart-table--card), and the
// "Excluir" button appears only on a "user"-origin row -- store.DeleteMethodology's own guard
// (ErrMethodologyNotDeletable) refuses a "system"-origin methodology with a 409, and this element
// never even offers the button for one, rather than rendering it and letting the server refuse.
func TestMethodologyListShowsCatalogueOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	if _, _, err := store.ImportBundledExecutionPlane(ctx, app.Store); err != nil {
		t.Fatalf("ImportBundledExecutionPlane: %v", err)
	}
	systemMethodology := mustFindSystemMethodology(t, app)
	userMethodology, err := app.Store.CreateMethodology(ctx, store.MethodologyInput{
		Slug: "catalogue-list-test", Title: "Catalogue List Test", Version: "1.0",
	})
	if err != nil {
		t.Fatalf("CreateMethodology: %v", err)
	}

	cctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	var tableHTML string
	if err := chromedp.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		// Proves the nav item itself, not just that the page happens to exist at the right URL.
		chromedp.WaitVisible(`a[href="/methodologies.html"]`, chromedp.ByQuery),
		chromedp.Click(`a[href="/methodologies.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-methodology-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(methodologyTableContainsTextExpr(userMethodology.Title), nil),
		chromedp.OuterHTML("peart-methodology-list", &tableHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(tableHTML, "peart-table--card") {
		t.Errorf("methodology list is not a card table (.peart-table--card):\n%s", tableHTML)
	}
	if !strings.Contains(tableHTML, systemMethodology.Title) {
		t.Errorf("methodology list does not show the bundled methodology %q:\n%s", systemMethodology.Title, tableHTML)
	}

	var userHasDelete, systemHasDelete bool
	if err := chromedp.Run(cctx,
		chromedp.Evaluate(`!!`+rowButtonExpr(userMethodology.Title, "Delete"), &userHasDelete),
		chromedp.Evaluate(`!!`+rowButtonExpr(systemMethodology.Title, "Delete"), &systemHasDelete),
	); err != nil {
		t.Fatalf("chromedp.Run (row buttons): %v", err)
	}
	if !userHasDelete {
		t.Error("user-origin row has no Delete button")
	}
	if systemHasDelete {
		t.Error("system-origin row has a Delete button, which store.DeleteMethodology would refuse with a 409")
	}
}

// TestMethodologyDetailDrawerOverBrowser proves the read-only detail half: opening a row's own
// "View" shows its steps in position order, each with its own techniques in position order -- the
// same execution order the cockpit renders (store.GetMethodology's own contract) -- with no form
// and no edit control anywhere, plus the drawer's own accessible name and Escape-to-close, the
// browser's native <dialog> behaviour asserted rather than merely trusted (library_test.go's own
// TestLibraryDrawerAccessibleNameAndEscapeOverBrowser already established why: it is the one part
// this element could still get wrong, e.g. showModal never called).
func TestMethodologyDetailDrawerOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	if _, _, err := store.ImportBundledExecutionPlane(ctx, app.Store); err != nil {
		t.Fatalf("ImportBundledExecutionPlane: %v", err)
	}
	systemMethodology := mustFindSystemMethodology(t, app)
	detail, err := app.Store.GetMethodology(ctx, systemMethodology.ID)
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if len(detail.Steps) == 0 || len(detail.Steps[0].Techniques) == 0 {
		t.Fatalf("bundled methodology fixture has no step with a technique to assert against: %+v", detail)
	}
	firstStepTitle := detail.Steps[0].Title
	firstTechniqueExternalID := detail.Steps[0].Techniques[0].ExternalID

	cctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	var accessibleName, drawerHTML string
	if err := chromedp.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/methodologies.html"),
		chromedp.WaitVisible(`peart-methodology-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(methodologyTableContainsTextExpr(systemMethodology.Title), nil),
		chromedp.Evaluate(rowButtonExpr(systemMethodology.Title, "View")+`.click()`, nil),
		chromedp.WaitVisible(`peart-methodology-list dialog.peart-drawer[open]`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector("peart-methodology-list dialog.peart-drawer[open]")?.textContent.includes(%q)`,
			firstTechniqueExternalID,
		), nil),
		chromedp.Evaluate(`(() => {
			const dialog = document.querySelector("peart-methodology-list dialog.peart-drawer[open]");
			const labelId = dialog.getAttribute("aria-labelledby");
			return labelId ? (document.getElementById(labelId)?.textContent ?? "").trim() : "";
		})()`, &accessibleName),
		chromedp.OuterHTML(`peart-methodology-list dialog.peart-drawer[open]`, &drawerHTML, chromedp.ByQuery),
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotPresent(`peart-methodology-list dialog.peart-drawer[open]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if accessibleName != systemMethodology.Title {
		t.Errorf("drawer accessible name = %q, want the methodology's own title %q", accessibleName, systemMethodology.Title)
	}
	if !strings.Contains(drawerHTML, firstStepTitle) {
		t.Errorf("detail drawer does not show step title %q:\n%s", firstStepTitle, drawerHTML)
	}
	if !strings.Contains(drawerHTML, firstTechniqueExternalID) {
		t.Errorf("detail drawer does not show technique %q:\n%s", firstTechniqueExternalID, drawerHTML)
	}
	hasFormControl := strings.Contains(drawerHTML, "<form") || strings.Contains(drawerHTML, "<input") ||
		strings.Contains(drawerHTML, "<textarea")
	if hasFormControl {
		t.Errorf("detail drawer is not read-only -- it renders a form control:\n%s", drawerHTML)
	}
}

// TestDeleteMethodologyOverBrowser proves the success path: a user-origin methodology no
// engagement has adopted deletes cleanly, its own row leaving the table, with a success toast --
// no confirm() stub needed to reach it, since window.confirm's own default in a headless browser
// (no dialog handler installed) is to accept, the same assumption client_edit_test.go's own
// TestDeleteClientOverBrowser relies on for the identical confirm-then-delete shape.
func TestDeleteMethodologyOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	toDelete, err := app.Store.CreateMethodology(ctx, store.MethodologyInput{
		Slug: "delete-me-test", Title: "Delete Me Test", Version: "1.0",
	})
	if err != nil {
		t.Fatalf("CreateMethodology: %v", err)
	}

	cctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	if err := chromedp.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/methodologies.html"),
		chromedp.WaitVisible(`peart-methodology-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(methodologyTableContainsTextExpr(toDelete.Title), nil),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Evaluate(rowButtonExpr(toDelete.Title, "Delete")+`.click()`, nil),
		chromedp.WaitVisible(`.peart-toast--success`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(
			`!document.querySelector("peart-methodology-list tbody")?.textContent.includes(%q)`, toDelete.Title,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if _, err := app.Store.GetMethodology(ctx, toDelete.ID); !strings.Contains(fmt.Sprint(err), "not found") {
		t.Errorf("GetMethodology after delete: err = %v, want a not-found error", err)
	}
}

// TestDeleteMethodologyInUseOverBrowser proves the refusal path task 6 of METHODOLOGIES-SCREEN's
// own ticket asks for: a methodology the demo engagement has adopted is refused with a 409, and the
// server's own friendly detail text (store.ErrMethodologyInUse, mapped by storeErrorProblem) reaches
// the pentester through a toast, not a generic failure message -- and the row survives, unlike the
// success case above.
func TestDeleteMethodologyInUseOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	inUse, err := app.Store.CreateMethodology(ctx, store.MethodologyInput{
		Slug: "in-use-test", Title: "In Use Test", Version: "1.0",
	})
	if err != nil {
		t.Fatalf("CreateMethodology: %v", err)
	}
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, inUse.ID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	cctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	var toastText string
	if err := chromedp.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/methodologies.html"),
		chromedp.WaitVisible(`peart-methodology-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(methodologyTableContainsTextExpr(inUse.Title), nil),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Evaluate(rowButtonExpr(inUse.Title, "Delete")+`.click()`, nil),
		chromedp.WaitVisible(`.peart-toast--error`, chromedp.ByQuery),
		chromedp.Text(`.peart-toast--error .peart-toast-message`, &toastText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(toastText, "adopted") {
		t.Errorf("error toast text = %q, want the server's own ErrMethodologyInUse detail (mentions \"adopted\")", toastText)
	}

	if _, err := app.Store.GetMethodology(ctx, inUse.ID); err != nil {
		t.Errorf("methodology should still exist after a refused delete: %v", err)
	}
	var afterRowHTML string
	if err := chromedp.Run(cctx,
		chromedp.OuterHTML("peart-methodology-list", &afterRowHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read list): %v", err)
	}
	if !strings.Contains(afterRowHTML, inUse.Title) {
		t.Errorf("methodology row disappeared from the list after a refused delete:\n%s", afterRowHTML)
	}
}

// mustFindSystemMethodology returns the bundled "system"-origin methodology setupCockpitFixture's
// own sibling fixtures already rely on ImportBundledExecutionPlane to seed -- read fresh from the
// store rather than hard-coded, so a future catalogue edit (a renamed methodology, an added one)
// never has to touch this test's own literal strings.
func mustFindSystemMethodology(t *testing.T, app *App) store.Methodology {
	t.Helper()
	list, err := app.Store.ListMethodologies(context.Background())
	if err != nil {
		t.Fatalf("ListMethodologies: %v", err)
	}
	for _, m := range list {
		if m.Origin == "system" {
			return m
		}
	}
	t.Fatalf("no system-origin methodology found after ImportBundledExecutionPlane: %+v", list)
	return store.Methodology{}
}
