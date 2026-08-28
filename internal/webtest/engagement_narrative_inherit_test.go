package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/store"
)

// clickClosestFormSubmit clicks the submit button of the <form> that contains fieldSelector.
// PeartEngagementDetail's own narrative-edit form and its create-asset form (engagement-detail.js)
// share the exact same class list on both <form> and <button>, so nothing about either element's own
// attributes can tell them apart -- only which fields live inside which form can, which
// closest("form") reads directly instead of leaning on document order between two near-identical
// forms.
func clickClosestFormSubmit(fieldSelector string) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf(`(() => {
		const form = document.querySelector(%q).closest("form");
		const button = form.querySelector('button[type="submit"]');
		button.click();
	})()`, fieldSelector), nil)
}

// TestEngagementDetailNarrativeInheritOverrideOverBrowser is task 2c's own end-to-end proof: with an
// installation default set and the engagement's own field empty, the "inheriting" indicator shows
// (plus the default's own text in the collapsed preview); typing switches it to "overriding"; the
// revert control empties the field client-side; and saving persists exactly what task 2a's own
// two-state model expects either way -- ” inherits, real text overrides -- confirmed by a real page
// reload after each save, not only the page's own in-memory state.
func TestEngagementDetailNarrativeInheritOverrideOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const defaultText = "This document is confidential and intended solely for the client."
	if _, err := app.Store.SetReportNarrativeDefaults(context.Background(), store.ReportNarrativeDefaultsInput{
		ConfidentialityText: defaultText,
	}); err != nil {
		t.Fatalf("SetReportNarrativeDefaults: %v", err)
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const fieldSel = `#narrative-confidentiality-text`
	const hintSel = `#narrative-confidentiality-text-hint`
	// The Edit button (task 2c's own _startEditing, PeartEngagementDetail's own summary view) is the
	// first .peart-button--primary in document order -- "Create asset" further down is also one, but
	// document order is what chromedp.Click's own querySelector-based ByQuery resolves to.
	const editButtonSel = `button.peart-button--primary`
	// titleInputSel exists only inside _renderEditForm(), never in the summary view or the always-
	// rendered "Create asset" form (which has its own, differently named fields) -- unlike
	// editButtonSel, waiting for THIS to disappear is what actually proves _editing flipped back to
	// false after a save. Task TXBUG: the edit form's own Save button (engagement-detail.js's own
	// _renderEditForm) shares .peart-button--primary with editButtonSel and stays visible (merely
	// disabled) for the whole save, so WaitVisible(editButtonSel) right after clicking submit was
	// already true before the save even started, letting the reload below race ahead of the still
	// in-flight PATCH and abort it -- the two save cycles' own reloads occasionally hit exactly that,
	// surfacing as the request's own context canceled deep inside store.UpdateEngagement. Same
	// selector duplicate_discard_test.go's own dismiss-path WaitNotPresent already establishes for
	// this identical ambiguity, on the same component.
	const titleInputSel = `peart-engagement-detail input[name="title"]`

	var hintAfterOpen string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementSettings(),
		chromedp.WaitVisible(editButtonSel, chromedp.ByQuery),
		chromedp.Click(editButtonSel, chromedp.ByQuery),
		chromedp.WaitVisible(fieldSel, chromedp.ByQuery),
		// _loadInstallationDefaults (engagement-detail.js) is fire-and-forget: the hint renders its
		// "no default" variant first and only flips to "inheriting" once that GET resolves. Waiting
		// for the inheriting variant's own <details> here is what keeps the read below from catching
		// the pre-fetch state.
		chromedp.WaitReady(hintSel+` details.peart-narrative-default-preview`, chromedp.ByQuery),
		chromedp.Text(hintSel, &hintAfterOpen, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open edit form): %v", err)
	}
	if !strings.Contains(hintAfterOpen, "Inheriting the installation's own default.") {
		t.Fatalf("hint on open = %q, want it to mention inheriting the default", hintAfterOpen)
	}

	var previewText string
	if err := chromedp.Run(ctx,
		chromedp.Click(hintSel+" summary", chromedp.ByQuery),
		chromedp.Text(hintSel+" details p", &previewText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open default preview): %v", err)
	}
	if previewText != defaultText {
		t.Errorf("default preview text = %q, want %q", previewText, defaultText)
	}

	var hintAfterTyping string
	if err := chromedp.Run(ctx,
		setInputValue(fieldSel, "Distribution restricted to the named recipients only."),
		// Overriding variant's own marker: waits out the re-render the input triggers before reading.
		chromedp.WaitReady(hintSel+` button.peart-narrative-revert`, chromedp.ByQuery),
		chromedp.Text(hintSel, &hintAfterTyping, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (type override): %v", err)
	}
	if !strings.Contains(hintAfterTyping, "Overriding the installation's own default.") {
		t.Fatalf("hint after typing = %q, want it to mention overriding the default", hintAfterTyping)
	}

	var fieldValueAfterRevert, hintAfterRevert string
	if err := chromedp.Run(ctx,
		chromedp.Click(hintSel+" button.peart-narrative-revert", chromedp.ByQuery),
		chromedp.Value(fieldSel, &fieldValueAfterRevert, chromedp.ByQuery),
		// Revert goes back to the inheriting variant: wait for its own <details> to reappear.
		chromedp.WaitReady(hintSel+` details.peart-narrative-default-preview`, chromedp.ByQuery),
		chromedp.Text(hintSel, &hintAfterRevert, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (revert to inherit): %v", err)
	}
	if fieldValueAfterRevert != "" {
		t.Errorf("field value after revert = %q, want empty", fieldValueAfterRevert)
	}
	if !strings.Contains(hintAfterRevert, "Inheriting the installation's own default.") {
		t.Fatalf("hint after revert = %q, want it to mention inheriting again", hintAfterRevert)
	}

	// Save with the field still empty (reverted): task 2a's own contract says this persists '',
	// which means "inherit," never the installation default's own text baked in.
	if err := chromedp.Run(ctx,
		clickClosestFormSubmit(fieldSel),
		chromedp.WaitNotPresent(titleInputSel, chromedp.ByQuery),
		chromedp.Reload(),
		OpenEngagementSettings(),
		chromedp.WaitVisible(editButtonSel, chromedp.ByQuery),
		chromedp.Click(editButtonSel, chromedp.ByQuery),
		chromedp.WaitVisible(fieldSel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (save empty, reload, reopen): %v", err)
	}
	var fieldValueAfterEmptySave string
	if err := chromedp.Run(ctx, chromedp.Value(fieldSel, &fieldValueAfterEmptySave, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (read field after empty save): %v", err)
	}
	if fieldValueAfterEmptySave != "" {
		t.Errorf("field value after saving empty = %q, want empty (still inheriting)", fieldValueAfterEmptySave)
	}

	// Now save a real override and confirm it survives a reload too.
	const overrideText = "Distribution restricted to the named recipients only."
	if err := chromedp.Run(ctx,
		setInputValue(fieldSel, overrideText),
		clickClosestFormSubmit(fieldSel),
		chromedp.WaitNotPresent(titleInputSel, chromedp.ByQuery),
		chromedp.Reload(),
		OpenEngagementSettings(),
		chromedp.WaitVisible(editButtonSel, chromedp.ByQuery),
		chromedp.Click(editButtonSel, chromedp.ByQuery),
		chromedp.WaitVisible(fieldSel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (save override, reload, reopen): %v", err)
	}
	var fieldValueAfterOverrideSave string
	if err := chromedp.Run(ctx, chromedp.Value(fieldSel, &fieldValueAfterOverrideSave, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (read field after override save): %v", err)
	}
	if fieldValueAfterOverrideSave != overrideText {
		t.Errorf("field value after saving an override = %q, want %q", fieldValueAfterOverrideSave, overrideText)
	}

	watcher.Assert(t)
}
