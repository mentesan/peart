// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
)

// methodologyTableContainsTextExpr is a chromedp.Poll predicate: true once peart-methodology-list's
// own <tbody> text contains want. Optional chaining tolerates the tbody not existing yet, the same
// reasoning library_test.go's own tableContainsTextExpr already documents.
func methodologyTableContainsTextExpr(want string) string {
	return fmt.Sprintf(`document.querySelector("peart-methodology-list tbody")?.textContent.includes(%q)`, want)
}

// clickMethodologyRowButton waits for the row matched by its own text and clicks its button. The
// row is a predicate search, which no selector wait can stand in for, so the wait lives here.
func clickMethodologyRowButton(rowText, label string) chromedp.Action {
	return ClickFoundSeeing(
		fmt.Sprintf("the %q button in the methodology row for %q", label, rowText),
		rowButtonExpr(rowText, label),
		RowTextsExpr("peart-methodology-list tbody tr"),
	)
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

// rowCellExpr is a JS expression returning the trimmed text of the columnIndex'th <td> (0-based) of
// whichever row's own text contains rowText -- the same "match the row by its own content" reasoning
// rowButtonExpr above already uses, needed here because two adjacent numeric cells (task
// METHODOLOGIES-SCREEN-2's own step/technique counts) concatenate with no separator in a plain
// textContent check, so the count column has to be read on its own, not grepped out of the row's
// whole text.
func rowCellExpr(rowText string, columnIndex int) string {
	return fmt.Sprintf(`(() => {
		const row = Array.from(document.querySelectorAll("peart-methodology-list tbody tr"))
			.find((tr) => tr.textContent.includes(%q));
		if (!row) return null;
		return row.children[%d]?.textContent.trim() ?? null;
	})()`, rowText, columnIndex)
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

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	var tableHTML string
	if err := browserrun.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		// Proves the nav item itself, not just that the page happens to exist at the right URL.
		chromedp.WaitVisible(`a[href="/methodologies.html"]`, chromedp.ByQuery),
		ClickWhenStill(`a[href="/methodologies.html"]`),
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
	if err := browserrun.Run(cctx,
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

	// Task METHODOLOGIES-SCREEN-2: the table's own step/technique count columns (index 2 and 3 --
	// title, version, steps, techniques, origin, actions) come pre-counted from GET /methodologies,
	// checked here against the store's own live count for the freshly-created (empty) methodology
	// and the bundled one (whatever real step/technique count it happens to carry, read fresh from
	// systemMethodology rather than hard-coded, the same reasoning mustFindSystemMethodology's own
	// doc comment already gives for not hard-coding its title).
	var userSteps, userTechniques, systemSteps, systemTechniques string
	if err := browserrun.Run(cctx,
		chromedp.Evaluate(rowCellExpr(userMethodology.Title, 2), &userSteps),
		chromedp.Evaluate(rowCellExpr(userMethodology.Title, 3), &userTechniques),
		chromedp.Evaluate(rowCellExpr(systemMethodology.Title, 2), &systemSteps),
		chromedp.Evaluate(rowCellExpr(systemMethodology.Title, 3), &systemTechniques),
	); err != nil {
		t.Fatalf("chromedp.Run (count cells): %v", err)
	}
	if userSteps != "0" || userTechniques != "0" {
		t.Errorf("freshly-created methodology counts = {steps=%s techniques=%s}, want {0 0}", userSteps, userTechniques)
	}
	if want := strconv.Itoa(systemMethodology.StepCount); systemSteps != want {
		t.Errorf("bundled methodology steps column = %q, want %q (store's own StepCount)", systemSteps, want)
	}
	if want := strconv.Itoa(systemMethodology.TechniqueCount); systemTechniques != want {
		t.Errorf("bundled methodology techniques column = %q, want %q (store's own TechniqueCount)", systemTechniques, want)
	}
}

// bundledMethodologyWithATechnique imports the bundled execution plane and returns the system
// methodology together with its own detail, having checked it carries a step with a technique --
// which is what every assertion about the drawer's technique lines needs to exist at all.
func bundledMethodologyWithATechnique(t *testing.T, app *App) (store.Methodology, store.MethodologyDetail) {
	t.Helper()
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
	return systemMethodology, detail
}

// techniqueTitleFor is the title the catalogue carries for externalID, in the interface's own default
// locale -- the same locale the drawer resolves its titles against (document.documentElement.lang).
func techniqueTitleFor(t *testing.T, app *App, ctx context.Context, externalID string) string {
	t.Helper()
	techniques, err := app.Store.ListTechniques(ctx, "en")
	if err != nil {
		t.Fatalf("ListTechniques: %v", err)
	}
	for _, tc := range techniques {
		if tc.ExternalID == externalID {
			return tc.Title
		}
	}
	t.Fatalf("technique %s not found in the technique catalogue", externalID)
	return ""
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
	firstStepPosition := detail.Steps[0].Position
	firstTechniqueExternalID := detail.Steps[0].Techniques[0].ExternalID

	// The interface's own default locale (internal/i18n.DefaultLocale) is what the admin user sees
	// with no preference set, the same locale _techniqueTitleById resolves the drawer's own technique
	// titles against client-side (document.documentElement.lang).
	techniques, err := app.Store.ListTechniques(ctx, "en")
	if err != nil {
		t.Fatalf("ListTechniques: %v", err)
	}
	var firstTechniqueTitle string
	for _, tc := range techniques {
		if tc.ExternalID == firstTechniqueExternalID {
			firstTechniqueTitle = tc.Title
			break
		}
	}
	if firstTechniqueTitle == "" {
		t.Fatalf("technique %s not found in the technique catalogue", firstTechniqueExternalID)
	}

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	const openDrawerSel = `peart-methodology-list dialog.peart-drawer[open]`
	var accessibleName, drawerHTML, drawerClass, firstStepPositionText string
	// Named steps, so a run that stops says where (task GATE-RUN-SHOWS-ITS-TIMES): every red this test
	// has produced was a wait expiring, reported as "waiting for function failed" with nothing about
	// which wait it was.
	RunSteps(cctx, t,
		Step{"log in", chromedp.Tasks{DesktopViewport(), LoginAs(app.BaseURL(), app.Demo.Admin)}},
		Step{"open the methodologies screen", chromedp.Navigate(app.BaseURL() + "/methodologies.html")},
		Step{"the methodology table renders",
			chromedp.WaitVisible(`peart-methodology-list table.peart-table--card`, chromedp.ByQuery)},
		Step{"the bundled methodology is listed",
			chromedp.Poll(methodologyTableContainsTextExpr(systemMethodology.Title), nil)},
		Step{"open its detail drawer",
			clickMethodologyRowButton(systemMethodology.Title, "View")},
		Step{"the drawer opens", chromedp.WaitVisible(openDrawerSel, chromedp.ByQuery)},
		Step{"the drawer shows the first technique's own title", chromedp.Poll(fmt.Sprintf(
			`document.querySelector(%q)?.textContent.includes(%q)`, openDrawerSel, firstTechniqueTitle,
		), nil)},
		Step{"read the drawer's accessible name", chromedp.Evaluate(fmt.Sprintf(`(() => {
			const dialog = document.querySelector(%q);
			const labelId = dialog.getAttribute("aria-labelledby");
			return labelId ? (document.getElementById(labelId)?.textContent ?? "").trim() : "";
		})()`, openDrawerSel), &accessibleName)},
		Step{"read the drawer's class",
			chromedp.AttributeValue(openDrawerSel, "class", &drawerClass, nil, chromedp.ByQuery)},
		Step{"read the first step's own position", chromedp.Text(
			openDrawerSel+` .peart-methodology-step:first-child .peart-methodology-step-position`,
			&firstStepPositionText, chromedp.ByQuery,
		)},
		Step{"read the drawer", chromedp.OuterHTML(openDrawerSel, &drawerHTML, chromedp.ByQuery)},
		Step{"Escape closes it", chromedp.KeyEvent(kb.Escape)},
		Step{"the drawer is gone", chromedp.WaitNotPresent(openDrawerSel, chromedp.ByQuery)},
	)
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
	// Task METHODOLOGIES-SCREEN-2 item 3: code plus title side by side, never the code alone.
	if !strings.Contains(drawerHTML, firstTechniqueTitle) {
		t.Errorf("detail drawer does not show technique title %q next to its code %q:\n%s",
			firstTechniqueTitle, firstTechniqueExternalID, drawerHTML)
	}
	// Task METHODOLOGIES-SCREEN-2 item 1: positions are 1-based in the data (the seed file's own
	// position: 1..N); step.position + 1 used to double-shift them ("2" for the very first step).
	if want := strconv.Itoa(firstStepPosition); strings.TrimSpace(firstStepPositionText) != want {
		t.Errorf("first step's own displayed position = %q, want %q (step.position, not step.position + 1)",
			strings.TrimSpace(firstStepPositionText), want)
	}
	// Task METHODOLOGIES-SCREEN-2 item 3: wider than the base drawer, via the existing generic
	// .peart-drawer--wide modifier (framework-list.js's own detail drawer already uses it), not a
	// bespoke width class or a change to .peart-drawer's own default.
	if !strings.Contains(drawerClass, "peart-drawer--wide") {
		t.Errorf("drawer class = %q, want it to include peart-drawer--wide", drawerClass)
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

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	if err := browserrun.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/methodologies.html"),
		chromedp.WaitVisible(`peart-methodology-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(methodologyTableContainsTextExpr(toDelete.Title), nil),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		clickMethodologyRowButton(toDelete.Title, "Delete"),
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

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	var toastText string
	if err := browserrun.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/methodologies.html"),
		chromedp.WaitVisible(`peart-methodology-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(methodologyTableContainsTextExpr(inUse.Title), nil),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		clickMethodologyRowButton(inUse.Title, "Delete"),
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
	if err := browserrun.Run(cctx,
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

// techniqueCataloguePattern is the technique catalogue's own read, held open by the two cases below.
// The collection, never a single technique: the drawer resolves titles from the catalogue it loaded
// once, and /techniques/{ref} is a different route nothing here asks for.
func techniqueCataloguePattern() []*fetch.RequestPattern {
	return []*fetch.RequestPattern{{URLPattern: "*://*:*/api/v1/techniques?*"}}
}

// TestMethodologyDrawerPicksUpTitlesWhenTheCatalogueArrives is task
// TITLES-AND-OPTIONS-RENDER-WHEN-THEY-ARRIVE, for the drawer.
//
// The catalogue is a second request, and when it landed after the methodology list the map of titles
// was written with nothing reactive after it: a drawer already open kept showing bare external ids
// until it was closed and opened again. Held on the network, that race becomes a fixed state, which
// is what makes this a proof rather than a repetition.
//
// Both sides are read: external id alone while the catalogue is held -- which is the fallback, and
// it stays -- and the id with its title afterwards, in the same drawer, never reopened.
func TestMethodologyDrawerPicksUpTitlesWhenTheCatalogueArrives(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	systemMethodology, detail := bundledMethodologyWithATechnique(t, app)
	externalID := detail.Steps[0].Techniques[0].ExternalID
	title := techniqueTitleFor(t, app, ctx, externalID)

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)
	hold := newRequestHold(cctx)

	const openDrawerSel = `peart-methodology-list dialog.peart-drawer[open]`
	var whileHeld, afterRelease string
	RunSteps(cctx, t,
		Step{"log in", chromedp.Tasks{DesktopViewport(), LoginAs(app.BaseURL(), app.Demo.Admin)}},
		Step{"hold the technique catalogue", hold.holdPatterns(techniqueCataloguePattern())},
		Step{"open the methodologies screen", chromedp.Navigate(app.BaseURL() + "/methodologies.html")},
		Step{"the page asked for the catalogue", hold.waitPausedN(1)},
		Step{"the methodology table renders",
			chromedp.WaitVisible(`peart-methodology-list table.peart-table--card`, chromedp.ByQuery)},
		Step{"the bundled methodology is listed",
			chromedp.Poll(methodologyTableContainsTextExpr(systemMethodology.Title), nil)},
		Step{"open its detail drawer",
			clickMethodologyRowButton(systemMethodology.Title, "View")},
		Step{"the drawer opens", chromedp.WaitVisible(openDrawerSel, chromedp.ByQuery)},
		Step{"the technique is listed by its external id",
			chromedp.Poll(fmt.Sprintf(`document.querySelector(%q)?.textContent.includes(%q)`,
				openDrawerSel, externalID), nil)},
		Step{"read the drawer while the catalogue is held", chromedp.Evaluate(
			fmt.Sprintf(`document.querySelector(%q).textContent`, openDrawerSel), &whileHeld)},

		Step{"let the catalogue through", hold.release()},
		Step{"the title appears in the drawer that is already open",
			chromedp.Poll(fmt.Sprintf(`document.querySelector(%q)?.textContent.includes(%q)`,
				openDrawerSel, title), nil)},
		Step{"read the drawer again", chromedp.Evaluate(
			fmt.Sprintf(`document.querySelector(%q).textContent`, openDrawerSel), &afterRelease)},
	)
	watcher.Assert(t)

	if !strings.Contains(whileHeld, externalID) {
		t.Errorf("with the catalogue held the drawer shows %q, want the technique's own external id %s: "+
			"the fallback is what it has while it knows no title", condense(whileHeld), externalID)
	}
	if strings.Contains(whileHeld, title) {
		t.Fatalf("the drawer already showed the title %q while the catalogue was held: this run never "+
			"reached the state it is about", title)
	}
	if !strings.Contains(afterRelease, title) {
		t.Errorf("after the catalogue arrived the drawer shows %q, want the title %q in it without the "+
			"drawer being closed and opened again", condense(afterRelease), title)
	}
}

// TestMethodologyDrawerKeepsExternalIDsWhenTheCatalogueFails is the other side of the same decision,
// which this task does not change: a catalogue that fails leaves the screen fully usable, with every
// technique named by its own external id and no error anywhere.
func TestMethodologyDrawerKeepsExternalIDsWhenTheCatalogueFails(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	systemMethodology, detail := bundledMethodologyWithATechnique(t, app)
	externalID := detail.Steps[0].Techniques[0].ExternalID
	title := techniqueTitleFor(t, app, ctx, externalID)

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)
	hold := newRequestHold(cctx)

	const openDrawerSel = `peart-methodology-list dialog.peart-drawer[open]`
	var drawerText string
	var errorStates int
	RunSteps(cctx, t,
		Step{"log in", chromedp.Tasks{DesktopViewport(), LoginAs(app.BaseURL(), app.Demo.Admin)}},
		Step{"hold the technique catalogue", hold.holdPatterns(techniqueCataloguePattern())},
		Step{"open the methodologies screen", chromedp.Navigate(app.BaseURL() + "/methodologies.html")},
		Step{"the page asked for the catalogue", hold.waitPausedN(1)},
		Step{"fail the catalogue outright", hold.fail()},
		Step{"the methodology table renders anyway",
			chromedp.WaitVisible(`peart-methodology-list table.peart-table--card`, chromedp.ByQuery)},
		Step{"the bundled methodology is listed",
			chromedp.Poll(methodologyTableContainsTextExpr(systemMethodology.Title), nil)},
		Step{"open its detail drawer",
			clickMethodologyRowButton(systemMethodology.Title, "View")},
		Step{"the drawer opens", chromedp.WaitVisible(openDrawerSel, chromedp.ByQuery)},
		Step{"the technique is listed by its external id",
			chromedp.Poll(fmt.Sprintf(`document.querySelector(%q)?.textContent.includes(%q)`,
				openDrawerSel, externalID), nil)},
		Step{"read the drawer", chromedp.Evaluate(
			fmt.Sprintf(`document.querySelector(%q).textContent`, openDrawerSel), &drawerText)},
		Step{"count error states on the page", chromedp.Evaluate(
			`document.querySelectorAll("peart-list-state[state=error]").length`, &errorStates)},
	)
	watcher.Assert(t)

	if strings.Contains(drawerText, title) {
		t.Errorf("the drawer shows the title %q although the catalogue failed", title)
	}
	if errorStates != 0 {
		t.Errorf("%d error state(s) on screen, want none: a catalogue that failed costs the titles, "+
			"never the screen", errorStates)
	}
}

// condense makes a drawer's own text readable in a failure message.
func condense(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
