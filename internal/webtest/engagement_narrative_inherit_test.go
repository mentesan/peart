// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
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

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const fieldSel = `#narrative-confidentiality-text`
	const hintSel = `#narrative-confidentiality-text-hint`
	// titleInputSel exists only inside _renderEditForm(), never in the summary view or the always-
	// rendered "Create asset" form (which has its own, differently named fields): waiting for THIS to
	// disappear is what actually proves _editing flipped back to false after a save, since the edit
	// form's own Save button stays visible (merely disabled) for the whole save. Same selector
	// duplicate_discard_test.go's own dismiss-path WaitNotPresent already establishes for this
	// identical ambiguity, on the same component. No click into the summary's own "Edit" button is
	// needed to reach the form any more (task ENGAGEMENT-EDIT-DRAWER-RESET): OpenEngagementEdit's own
	// wait already means the form itself, not the summary, is what is on screen right after it opens.
	const titleInputSel = `peart-engagement-detail input[name="title"]`

	var hintAfterOpen string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementEdit(),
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
	if err := browserrun.Run(ctx,
		ClickWhenStill(hintSel+" summary"),
		// No wait between the two, on purpose, and measured rather than assumed (task
		// DRAFT-HELPER-NAMES-ITS-STEPS): opening a <details> is the element's own synchronous
		// activation behaviour, not a Lit render, so there is no window for a read to fall into.
		// Reading both sides of the gesture in one evaluation gave {"before":{"text":"","open":false},
		// "immediately":{"text":"This document is confidential...","open":true}} -- already true when
		// the click returns. A wait here would only turn "the preview never opened" from an assertion
		// that says the text was empty into a mute timeout.
		chromedp.Text(hintSel+" details p", &previewText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open default preview): %v", err)
	}
	if previewText != defaultText {
		t.Errorf("default preview text = %q, want %q", previewText, defaultText)
	}

	var hintAfterTyping string
	if err := browserrun.Run(ctx,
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
	if err := browserrun.Run(ctx,
		ClickWhenStill(hintSel+" button.peart-narrative-revert"),
		// _revertNarrativeField writes one reactive property, and that same property drives both the
		// field's own value and which hint variant renders. So the inheriting variant's <details>
		// being back is the gesture's effect, and it lands in the same render as the emptied field
		// the read below asks for -- which is why this wait belongs above that read, not under it.
		// What was measured, corrected by task CLICK-LANDS-ON-ITS-TARGET. In page -- the click and the
		// read in the same tick -- the window exists: the field still reads "Distribution restricted to
		// the named recipients only." and only reads "" after the update. From here it does not: read
		// right after this very ClickWhenStill, it gave {"immediately":"","afterRender":""}, because the
		// reply to the click only comes back once the JS stack empties, and that drains the render.
		// The wait stays anyway: it costs nothing, and it is still right the day this effect waits on
		// a request.
		chromedp.WaitReady(hintSel+` details.peart-narrative-default-preview`, chromedp.ByQuery),
		chromedp.Value(fieldSel, &fieldValueAfterRevert, chromedp.ByQuery),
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
	if err := browserrun.Run(ctx,
		clickClosestFormSubmit(fieldSel),
		chromedp.WaitNotPresent(titleInputSel, chromedp.ByQuery),
		chromedp.Reload(),
		OpenEngagementEdit(),
		chromedp.WaitVisible(fieldSel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (save empty, reload, reopen): %v", err)
	}
	var fieldValueAfterEmptySave string
	if err := browserrun.Run(ctx, chromedp.Value(fieldSel, &fieldValueAfterEmptySave, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (read field after empty save): %v", err)
	}
	if fieldValueAfterEmptySave != "" {
		t.Errorf("field value after saving empty = %q, want empty (still inheriting)", fieldValueAfterEmptySave)
	}

	// Now save a real override and confirm it survives a reload too.
	const overrideText = "Distribution restricted to the named recipients only."
	if err := browserrun.Run(ctx,
		setInputValue(fieldSel, overrideText),
		clickClosestFormSubmit(fieldSel),
		chromedp.WaitNotPresent(titleInputSel, chromedp.ByQuery),
		chromedp.Reload(),
		OpenEngagementEdit(),
		chromedp.WaitVisible(fieldSel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (save override, reload, reopen): %v", err)
	}
	var fieldValueAfterOverrideSave string
	if err := browserrun.Run(ctx, chromedp.Value(fieldSel, &fieldValueAfterOverrideSave, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (read field after override save): %v", err)
	}
	if fieldValueAfterOverrideSave != overrideText {
		t.Errorf("field value after saving an override = %q, want %q", fieldValueAfterOverrideSave, overrideText)
	}

	watcher.Assert(t)
}
