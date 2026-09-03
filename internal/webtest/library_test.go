package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// tableContainsTextExpr is a chromedp.Poll predicate: true once peart-library-list's own <tbody>
// text contains want. Optional chaining (?.) tolerates the tbody not existing yet at all, the same
// way a plain WaitVisible would keep retrying instead of erroring on a temporarily missing node.
func tableContainsTextExpr(want string) string {
	return fmt.Sprintf(`document.querySelector("peart-library-list tbody")?.textContent.includes(%q)`, want)
}

// TestCreateEditLibraryItemAndUseInFindingOverBrowser is task 11.4's own end-to-end proof:
// GET/POST /library/items and PATCH /library/items/{id} have existed, tested, since task 9.13, but
// nothing anywhere called any of them. Also closes the loop task 11.1's own commit left open on
// purpose ("task 11.4's own library screen is what populates the list this renders, empty for
// now"): the item created here is what PeartFindingCreate's own library picker should offer once
// it loads.
//
// Task REDESIGN-LIBRARY brings the create/edit half of this test to the house drawer pattern
// (user-list.js's REDESIGN-USERS, client-list.js's CLIENTS-REDESIGN): the always-open inline form
// and the in-place edit row are both gone, replaced by a toolbar button opening a `.peart-drawer`
// for create, and a per-row "Edit" button opening the SAME drawer pre-filled -- `_editingId` decides
// which. The list itself is now a `.peart-table--card`, asserted below.
func TestCreateEditLibraryItemAndUseInFindingOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`a[href="/library.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	const originalTitle = "Reflected XSS in search box"
	var drawerOpenBeforeClick, drawerOpenAfterClick bool
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Click(`a[href="/library.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-library-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector("peart-library-list dialog.peart-drawer[open]")`, &drawerOpenBeforeClick),
		chromedp.Click(`peart-library-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-drawer[open] input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector("peart-library-list dialog.peart-drawer[open]")`, &drawerOpenAfterClick),
		setInputValue(`input[name="title"]`, originalTitle),
		setInputValue(`input[name="tags"]`, "web, xss"),
		// Scoped through .peart-drawer-foot: nothing else on this screen has a submit button, but
		// every other REDESIGN drawer test scopes the same way, and matching that convention costs
		// nothing here.
		chromedp.Click(`peart-library-list .peart-drawer-foot button[type="submit"]`, chromedp.ByQuery),
		// The drawer's own submit closes it and reloads the whole list (this._load()); polling the
		// table's own text is what actually waits for that round trip to settle, the same reasoning
		// this test already needed before the redesign, now against the card table instead of an
		// inline row.
		chromedp.Poll(tableContainsTextExpr(originalTitle), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (create library item): %v", err)
	}
	if drawerOpenBeforeClick {
		t.Error("the create drawer is open before anyone asked for it; the roster is what this screen opens on")
	}
	if !drawerOpenAfterClick {
		t.Error(`"Novo item" did not open the create drawer`)
	}

	const editedTitle = "Stored XSS in profile bio"
	if err := chromedp.Run(ctx,
		// Exactly one row exists at this point (the item just created), so its own single "Edit"
		// button is unambiguous by position.
		chromedp.Click(`peart-library-list tbody button`, chromedp.ByQuery),
		// The edit drawer opens pre-filled with the SAME field id the create drawer just used
		// (library-item-fields.js's own idPrefix "library-drawer" for this host) -- proving _editingId
		// really did switch this into edit mode against the same markup, not a second form.
		chromedp.WaitVisible(`.peart-drawer[open] input#library-drawer-title`, chromedp.ByQuery),
		setInputValue(`input#library-drawer-title`, editedTitle),
		chromedp.Click(`peart-library-list .peart-drawer-foot button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(tableContainsTextExpr(editedTitle), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (edit library item): %v", err)
	}

	var tableHTML string
	if err := chromedp.Run(ctx, chromedp.OuterHTML("peart-library-list", &tableHTML, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (read library list): %v", err)
	}
	if strings.Contains(tableHTML, originalTitle) {
		t.Errorf("library table still contains the original title %q after editing:\n%s", originalTitle, tableHTML)
	}
	if !strings.Contains(tableHTML, "peart-table--card") {
		t.Errorf("library list is not a card table (.peart-table--card):\n%s", tableHTML)
	}
	if strings.Contains(tableHTML, `class="peart-finding-form`) {
		t.Errorf("library list still renders the old inline form/edit-row markup:\n%s", tableHTML)
	}

	// Task 11.1's own finding-create form: the library picker it left empty should now offer the
	// item just edited above. loginTestAccount exposes no engagement id to build the URL from
	// directly, so this follows the same links a real user would, the same as a real user.
	//
	// task BROWSER-SUITE-GREEN: "/" no longer lists a direct Findings link per row (task PAINEL
	// retired PeartEngagementPanel, which used to); the seeded engagement's own row on the new
	// portfolio dashboard offers "Details" (/engagement.html?id=...) and "Cockpit" only, and
	// engagement-detail.js's own summary view is where the Findings link now actually lives. This
	// test predates PAINEL and was never updated -- waiting on a findings link that never appears
	// on "/" any more waited out the full BrowserTestTimeout deterministically, not a load-dependent
	// flake. Reaching findings.html through Details first is what every other webtest file PAINEL's
	// own commit already touched does (framework_link_test.go's own "Details" navigation, among
	// others).
	//
	// The seeded engagement has no asset yet either, so PeartFindingCreate forces its own asset
	// creation step open first (task 11.1's own behavior) before the finding form -- and the
	// library picker inside it -- ever appears. Since task 13.3 removed the toggle that used to hide
	// this form, it is already visible once the page loads, with no click needed to reveal it.
	var findingCreateHTML string
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		chromedp.Click(`a[href^="/engagement.html?id="]`, chromedp.ByQuery),
		WaitForLocationContaining("/engagement.html?id="),
		chromedp.WaitVisible(`a[href^="/findings.html?engagement="]`, chromedp.ByQuery),
		chromedp.Click(`a[href^="/findings.html?engagement="]`, chromedp.ByQuery),
		OpenFindingCreate(),
		chromedp.WaitVisible(`input[name="name"]`, chromedp.ByQuery),
		setInputValue(`input[name="name"]`, "app.example.com"),
		chromedp.Click(`peart-finding-create form button[type="submit"]`, chromedp.ByQuery),
		// The asset form's own submit swaps in the finding form; the <select> itself exists as soon
		// as that happens, but its own options only populate once PeartFindingCreate's async
		// searchLibraryItems call resolves, so this waits on an actual non-placeholder <option>, not
		// merely the <select> around it. WaitReady, not WaitVisible: a browser never gives <option>
		// elements real box-model layout outside an open dropdown, so WaitVisible's own visibility
		// check can never succeed on one even once it genuinely exists in the DOM.
		chromedp.WaitReady(`select[name="library_item_id"] option:nth-child(2)`, chromedp.ByQuery),
		chromedp.OuterHTML("peart-finding-create", &findingCreateHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (check finding create picker): %v", err)
	}
	if !strings.Contains(findingCreateHTML, editedTitle) {
		t.Errorf("finding-create's own library picker does not offer %q:\n%s", editedTitle, findingCreateHTML)
	}

	watcher.Assert(t)
}

// TestLibraryDrawerAccessibleNameAndEscapeOverBrowser is task REDESIGN-LIBRARY's own required a11y
// proof for the new drawer: the dialog's own aria-labelledby resolves to real, visible heading text
// (never a blank or missing accessible name), the heading itself switches between create and edit,
// and Escape closes it -- a native <dialog>'s own built-in behaviour (user-list.js's own doc comment:
// "the focus trap, Esc, and focus returning ... are the browser's job rather than this element's"),
// asserted here rather than merely trusted, since it is the one part of "foco/Esc da drawer" this
// element could still get wrong (e.g. a non-dialog element, or showModal never called).
//
// Task LIBRARY-DRAWER-WIDTH extends this same drawer-open flow with its own required structural
// proof: the dialog itself is .peart-drawer--wide (56rem, not the base drawer's own narrower
// width), its own fields sit inside the .peart-library-drawer-fields scope the two-column grid and
// the peart-field--long span rule (components.css) both key off, and a long field (executive
// summary) genuinely renders wider than a short one (title) sharing its own row -- proving the grid
// really applies, not just that the right classes are present in markup with the CSS rule itself
// silently not matching (a wrong selector, a typo) left uncaught.
func TestLibraryDrawerAccessibleNameAndEscapeOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`a[href="/library.html"]`, chromedp.ByQuery),
		chromedp.Click(`a[href="/library.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and navigate): %v", err)
	}

	var accessibleName string
	var isWide bool
	var longFieldCount int
	var titleWidth, executiveSummaryWidth float64
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`peart-library-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.Click(`peart-library-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-library-list dialog.peart-drawer[open]`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const dialog = document.querySelector("peart-library-list dialog.peart-drawer[open]");
			const labelId = dialog.getAttribute("aria-labelledby");
			return labelId ? (document.getElementById(labelId)?.textContent ?? "").trim() : "";
		})()`, &accessibleName),
		chromedp.Evaluate(
			`document.querySelector("peart-library-list dialog.peart-drawer[open]").classList.contains("peart-drawer--wide")`,
			&isWide,
		),
		chromedp.Evaluate(
			`document.querySelectorAll("peart-library-list .peart-library-drawer-fields .peart-field--long").length`,
			&longFieldCount,
		),
		chromedp.Evaluate(`document.querySelector(
			"peart-library-list .peart-library-drawer-fields input#library-drawer-title"
		).closest(".peart-field").getBoundingClientRect().width`, &titleWidth),
		chromedp.Evaluate(`document.querySelector(
			"peart-library-list .peart-library-drawer-fields textarea#library-drawer-executive-summary"
		).closest(".peart-field").getBoundingClientRect().width`, &executiveSummaryWidth),
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotPresent(`peart-library-list dialog.peart-drawer[open]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open drawer, read structure, press Escape): %v", err)
	}
	watcher.Assert(t)

	if accessibleName == "" {
		t.Error("the drawer's own aria-labelledby does not resolve to any visible text")
	}
	if !isWide {
		t.Error("the library drawer is not .peart-drawer--wide")
	}
	// Ten LibraryItemInput fields, six of them textareas (library-item-fields.js's own field list):
	// title, class, severity, tags are short; executive_summary, technical_description,
	// recommendation, references_note, defense_note, exploitation_steps are all marked long.
	const wantLongFields = 6
	if longFieldCount != wantLongFields {
		t.Errorf("long fields under .peart-library-drawer-fields = %d, want %d", longFieldCount, wantLongFields)
	}
	// A field spanning both grid columns is not merely "wider" than a one-column field by some
	// margin -- at two equal-width columns plus one gap, it is close to double. 1.5x is comfortably
	// above what layout noise (borders, scrollbar) could produce but well below 2x, so this catches
	// the grid not applying at all (same width) without being brittle about the exact gap size.
	if executiveSummaryWidth < titleWidth*1.5 {
		t.Errorf(
			"executive summary field width = %.0fpx, title field width = %.0fpx -- want the long field close to "+
				"double, proving it actually spans both grid columns",
			executiveSummaryWidth, titleWidth,
		)
	}
}

// TestDeleteLibraryItemOverBrowser is task LIBRARY-ITEM-DELETE's own required proof: "Excluir"
// lives in the edit drawer's own footer, never the create drawer and never the list's own card
// (library-list.js's own doc comment: the footer of an already-open edit drawer is a destination a
// caller reaches on purpose, not one a stray click on a row could trigger), confirms with
// window.confirm, and on success both closes the drawer and reloads the list -- the item's own row
// gone from it.
func TestDeleteLibraryItemOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	toDelete, err := app.Store.CreateLibraryItem(ctx, store.LibraryItemInput{
		Title: "Delete Me Library Item", Severity: domain.SeverityHigh,
	}, nil)
	if err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}

	cctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	var deleteButtonInCreateDrawer bool
	if err := chromedp.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/library.html"),
		chromedp.WaitVisible(`peart-library-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(tableContainsTextExpr(toDelete.Title), nil),
		// The create drawer never offers "Excluir": nothing to delete yet, and never the list's own
		// card either -- library-list.js's own _renderRow has no delete button at all, only "Edit".
		chromedp.Click(`peart-library-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-drawer[open] input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const footer = document.querySelector("peart-library-list .peart-drawer[open] .peart-drawer-foot");
			return !!Array.from(footer.querySelectorAll("button")).find((b) => b.textContent.trim() === "Delete");
		})()`, &deleteButtonInCreateDrawer),
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotPresent(`peart-library-list dialog.peart-drawer[open]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (check create drawer has no delete button): %v", err)
	}
	if deleteButtonInCreateDrawer {
		t.Error("the create drawer offers a Delete button; it should only ever appear in the edit drawer")
	}

	if err := chromedp.Run(cctx,
		// Exactly one row exists, so its own single "Edit" button is unambiguous by position, the
		// same reasoning TestCreateEditLibraryItemAndUseInFindingOverBrowser already uses.
		chromedp.Click(`peart-library-list tbody button`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-drawer[open] input#library-drawer-title`, chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Evaluate(`Array.from(
			document.querySelectorAll("peart-library-list .peart-drawer[open] .peart-drawer-foot button")
		).find((b) => b.textContent.trim() === "Delete").click()`, nil),
		chromedp.WaitVisible(`.peart-toast--success`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`peart-library-list dialog.peart-drawer[open]`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(
			`!document.querySelector("peart-library-list tbody")?.textContent.includes(%q)`, toDelete.Title,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (delete library item): %v", err)
	}
	watcher.Assert(t)

	items, err := app.Store.ListLibraryItems(ctx, store.LibraryItemFilter{Query: toDelete.Title}, "", 10)
	if err != nil {
		t.Fatalf("ListLibraryItems: %v", err)
	}
	if len(items) != 0 {
		t.Errorf("library items matching %q = %d, want 0 (really deleted, not just hidden)", toDelete.Title, len(items))
	}
}
