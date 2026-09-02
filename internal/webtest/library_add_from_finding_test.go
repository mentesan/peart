package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/store"
)

// closeLibraryItemDialogExpr clicks peart-library-item-dialog.js's own Close/Dismiss button,
// matched by text since both the success state's "Close" and the form state's "Dismiss" share the
// same peart-button--secondary class with nothing else distinguishing them structurally.
func closeLibraryItemDialogExpr(label string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll(".peart-library-item-dialog button"))
		.find((b) => b.textContent.trim() === %q).click()`, label)
}

// TestAddToLibraryFromFindingCreateFormOverBrowser is Fase 23's own required proof for "criar um
// item de biblioteca à partir de um achado em qualquer estado": the pre-submit finding-create.js
// form is the first of the three states asked for, and the one with no finding record behind it at
// all until a title blur or a paste creates a draft. Cancelling that draft afterwards (real DELETE,
// not just a UI reset) must never undo the library item already created from it -- the exact
// guarantee reported directly ("mesmo que o achado sendo criado seja cancelado ou alterado, deve
// funcionar a adição do item à biblioteca") -- since peart-library-item-dialog.js's own submit is a
// one-shot copy with no reference back to the finding it was opened from.
func TestAddToLibraryFromFindingCreateFormOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const title = "Item reutilizável a partir do formulário de criação"
	const references = "https://owasp.org/www-community/attacks/SQL_Injection"
	var prefilledTitle, prefilledReferences string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(`peart-finding-create input#finding-title`, chromedp.ByQuery),
		setInputValue(`peart-finding-create input#finding-title`, title),
		// A real blur, not just the input event setInputValue already fired: _onTitleBlur is what
		// triggers _ensureDraftFinding, and the draft's own existence (proven by
		// .peart-finding-cancel-draft appearing) is what this test's own "cancelled afterwards" half
		// needs something real to cancel.
		chromedp.Evaluate(`document.querySelector("peart-finding-create input#finding-title").dispatchEvent(new Event("blur", { bubbles: true }))`, nil),
		// The Cancel button lives in the detail pane's own real footer (task FINDINGS-REDESIGN,
		// formerly the drawer's, task EDITOR-ADJUST-4), a sibling of
		// peart-finding-create, not a descendant of it.
		chromedp.WaitVisible(`.peart-findings-detail-actions .peart-finding-cancel-draft`, chromedp.ByQuery),
		// references_note lives behind "Extra fields" -- proves the dialog's own prefill reads
		// _content generically (this._openLibraryItemDialog's own mapping), not a hand-picked subset
		// that happened to leave the always-visible three working and everything past them untested.
		chromedp.Click(`peart-finding-create .peart-finding-toggle-extra-fields`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-finding-create textarea[name="references_note"]`, chromedp.ByQuery),
		setInputValue(`peart-finding-create textarea[name="references_note"]`, references),
		chromedp.Click(`peart-finding-create .peart-library-item-add-button`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-library-item-dialog input#library-dialog-title`, chromedp.ByQuery),
		chromedp.Value(`.peart-library-item-dialog input#library-dialog-title`, &prefilledTitle, chromedp.ByQuery),
		chromedp.Value(`.peart-library-item-dialog textarea#library-dialog-references-note`, &prefilledReferences, chromedp.ByQuery),
		chromedp.Click(`.peart-library-item-dialog form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-library-item-dialog-success`, chromedp.ByQuery),
		chromedp.Evaluate(closeLibraryItemDialogExpr("Close"), nil),
		// The dialog was modal (showModal): the rest of the page is inert until it closes, so the
		// cancel-draft click below would silently no-op if it ran before this.
		chromedp.WaitNotPresent(`.peart-library-item-dialog[open]`, chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Click(`.peart-findings-detail-actions .peart-finding-cancel-draft`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`.peart-findings-detail-actions .peart-finding-cancel-draft`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if prefilledTitle != title {
		t.Errorf("dialog's own title field = %q, want it pre-filled with %q", prefilledTitle, title)
	}
	if prefilledReferences != references {
		t.Errorf("dialog's own references_note field = %q, want it pre-filled with %q", prefilledReferences, references)
	}

	items, err := app.Store.ListLibraryItems(context.Background(), store.LibraryItemFilter{Query: title}, "", 10)
	if err != nil {
		t.Fatalf("ListLibraryItems: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("library items matching %q = %d, want 1", title, len(items))
	}
	if items[0].Title != title {
		t.Errorf("created library item title = %q, want %q", items[0].Title, title)
	}
	if items[0].ReferencesNote != references {
		t.Errorf("created library item references_note = %q, want %q", items[0].ReferencesNote, references)
	}

	findings, err := app.Store.ListFindings(context.Background(), app.Demo.EngagementID, store.FindingFilter{}, store.FindingSortDisplayID, "", 20)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	for _, f := range findings {
		if f.Title == title {
			t.Errorf("draft finding %q still exists after cancelling it", title)
		}
	}
}

// TestAddToLibraryWhileEditingFindingOverBrowser covers the "inclusive que esteja sendo editado"
// half directly: opening a seeded finding for editing, changing a field without saving it yet, then
// adding to the library must copy the live unsaved edit -- proving _openLibraryItemDialog reads
// this._form, not the last-saved this._finding, while _editing is true.
func TestAddToLibraryWhileEditingFindingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const unsavedTitle = "Título não salvo, copiado mesmo assim"
	var prefilledTitle string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		setInputValue(`input[name="title"]`, unsavedTitle),
		chromedp.Click(".peart-library-item-add-button", chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-library-item-dialog input#library-dialog-title`, chromedp.ByQuery),
		chromedp.Value(`.peart-library-item-dialog input#library-dialog-title`, &prefilledTitle, chromedp.ByQuery),
		chromedp.Click(`.peart-library-item-dialog form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-library-item-dialog-success`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if prefilledTitle != unsavedTitle {
		t.Errorf("dialog's own title field while editing = %q, want the unsaved %q", prefilledTitle, unsavedTitle)
	}

	items, err := app.Store.ListLibraryItems(context.Background(), store.LibraryItemFilter{Query: unsavedTitle}, "", 10)
	if err != nil {
		t.Fatalf("ListLibraryItems: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("library items matching %q = %d, want 1", unsavedTitle, len(items))
	}

	// The source finding itself was never saved with this title: PATCH was never sent, only the
	// dialog's own POST /library/items was.
	persisted, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if persisted.Title == unsavedTitle {
		t.Error("source finding's own persisted title changed just from opening the library dialog")
	}
}

// TestAddToLibraryFromReadOnlyFindingOverBrowser covers the third state: a finding open for
// viewing, never entering edit mode at all.
func TestAddToLibraryFromReadOnlyFindingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		// Not .peart-finding-edit clicked anywhere in this test: this is the read-only path.
		chromedp.Click(".peart-library-item-add-button", chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-library-item-dialog input#library-dialog-title`, chromedp.ByQuery),
		chromedp.Click(`.peart-library-item-dialog form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-library-item-dialog-success`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	items, err := app.Store.ListLibraryItems(context.Background(), store.LibraryItemFilter{Query: "Achado de demonstração — high"}, "", 10)
	if err != nil {
		t.Fatalf("ListLibraryItems: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("library items matching the seeded finding's own title = %d, want 1", len(items))
	}
}
