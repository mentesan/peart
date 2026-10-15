// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
)

// dispatchModifierEnter is task KEYBOARD-SAVE's own test helper: a synthetic KeyboardEvent
// dispatched directly on selector, bubbling up to the <form>'s own @keydown listener the same way a
// real keypress in that field would -- no focus or actual key hardware involved, matching the
// ticket's own suggested Evaluate-based approach.
func dispatchModifierEnter(selector string, useMeta bool) chromedp.Action {
	modifier := "ctrlKey"
	if useMeta {
		modifier = "metaKey"
	}
	return chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).dispatchEvent(
		new KeyboardEvent("keydown", { key: "Enter", %s: true, bubbles: true, cancelable: true })
	)`, selector, modifier), nil)
}

// testFindingEditorModifierEnterSaves is the shared body for the ctrlKey and metaKey editor cases:
// change the title from within the form, fire the modifier+Enter shortcut from that same field, wait
// for the dirty indicator to report saved, then reload the page from scratch and read the title back
// -- proving the save reached the server, not only this tab's own in-memory state.
func testFindingEditorModifierEnterSaves(t *testing.T, useMeta bool) {
	t.Helper()
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["critical"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	newTitle := "Título salvo via Ctrl+Enter"
	if useMeta {
		newTitle = "Título salvo via Cmd+Enter"
	}

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		setInputValue(`input[name="title"]`, newTitle),
		dispatchModifierEnter(`input[name="title"]`, useMeta),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent.trim() === "All saved"`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (edit and shortcut-save): %v", err)
	}

	var titleAfterReload string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		chromedp.Value(`input[name="title"]`, &titleAfterReload, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (reload): %v", err)
	}
	if titleAfterReload != newTitle {
		t.Errorf("title after reload = %q, want %q (the shortcut save did not persist server-side)",
			titleAfterReload, newTitle)
	}
	watcher.Assert(t)
}

// TestFindingEditorCtrlEnterSavesOverBrowser is task KEYBOARD-SAVE's own required proof: Ctrl+Enter
// from within the edit form saves, the same effect as clicking the Salvar button.
func TestFindingEditorCtrlEnterSavesOverBrowser(t *testing.T) {
	testFindingEditorModifierEnterSaves(t, false)
}

// TestFindingEditorCmdEnterSavesOverBrowser is the metaKey half of the same proof, for macOS's own
// Cmd key in place of Ctrl.
func TestFindingEditorCmdEnterSavesOverBrowser(t *testing.T) {
	testFindingEditorModifierEnterSaves(t, true)
}

// TestCreateFindingCtrlEnterFromTextareaOverBrowser is task KEYBOARD-SAVE's own required proof for
// the create form: Ctrl+Enter fired from a textarea -- not just a single-line input, the one case
// the create form's own native Enter-submits-from-input behavior never covered -- creates the
// finding. Mirrors TestCreateFormContentFieldsPersistOnSubmitOverBrowser's own submit-and-verify
// shape, substituting the shortcut for a click on the submit button.
func TestCreateFindingCtrlEnterFromTextareaOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const findingTitle = "Achado criado via Ctrl+Enter na textarea"
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(`#finding-title`, chromedp.ByQuery),
		setInputValue(`#finding-title`, findingTitle),
		dispatchModifierEnter(`textarea[name="technical_description"]`, false),
		// Submitting resets the form immediately (Fase 23): the title input going back to empty is
		// what proves the round trip completed, the same signal
		// TestCreateFormContentFieldsPersistOnSubmitOverBrowser already relies on.
		chromedp.Poll(`document.querySelector('#finding-title')?.value === ""`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	all, err := app.Store.ListFindings(context.Background(), app.Demo.EngagementID, store.FindingFilter{}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	var found bool
	for _, f := range all {
		if f.Title == findingTitle {
			found = true
		}
	}
	if !found {
		t.Fatalf("no finding titled %q found among %d listed -- the shortcut did not create it", findingTitle, len(all))
	}
}
