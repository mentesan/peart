// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
)

// TestCreateFindingStartingFromPastedEvidenceOverBrowser is task 14.9's own end-to-end proof: a
// screenshot pasted before any title is typed creates the underlying finding by itself
// (_ensureDraftFinding), attaches the pasted image to it, and lets the pentester finish the rest of
// the form -- title included -- afterward, exactly the "às vezes começo pelo print" workflow this
// task exists for. Fase 23's own rework means submitting no longer leaves the finished finding on
// screen in an embedded editor (a required "Concluir" click used to be the only way to leave that
// view, reported directly as redundant); the finding is looked up by title afterward instead, the
// same way TestCreateFormContentFieldsPersistOnSubmitOverBrowser already does.
func TestCreateFindingStartingFromPastedEvidenceOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible("peart-finding-create .peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		// pasteScreenshotExpr's own wait is satisfied by the first .peart-evidence-item anywhere on
		// the page; this element's own "Cancel and delete everything" button only ever renders once
		// _draftFindingId is actually set, so waiting for it too closes the gap between "an item
		// appeared" and "the draft finding this form will submit against really exists."
		// The Cancel button lives in the drawer's real footer (task EDITOR-ADJUST-4), a sibling of
		// peart-finding-create, not a descendant of it.
		chromedp.WaitVisible(`.peart-findings-detail-actions .peart-finding-cancel-draft`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (paste before any title): %v", err)
	}

	var titleValue string
	if err := browserrun.Run(ctx,
		chromedp.Value(`input[name="title"]`, &titleValue, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read title): %v", err)
	}
	if titleValue == "" {
		t.Fatal("title input is empty after pasting: the draft's own placeholder title should have been copied back")
	}

	const realTitle = "Reflected XSS in the search box"
	var finalURL, titleAfterSubmit string
	if err := browserrun.Run(ctx,
		// The paste opened the markup drawer over the form (task EDITOR-ADJUST); finishing the finding
		// means coming back out of it first, which is also what a person does.
		CloseEvidenceDrawer(),
		setInputValue(`input[name="title"]`, realTitle),
		// The Create button lives in the drawer's real footer (task EDITOR-ADJUST-4), a sibling of
		// peart-finding-create, not a descendant of it. SubmitFinding (task HYGIENE-2) scopes to it.
		SubmitFinding(),
		// Fase 23's own rework: submitting resets the form immediately, no intermediate screen to
		// wait out -- the title input going back to empty is what proves the round trip completed.
		chromedp.Poll(`document.querySelector('input[name="title"]')?.value === ""`, nil),
		chromedp.Value(`input[name="title"]`, &titleAfterSubmit, chromedp.ByQuery),
		chromedp.Location(&finalURL),
	); err != nil {
		t.Fatalf("chromedp.Run (finish and submit): %v", err)
	}
	if !strings.HasPrefix(finalURL, app.BaseURL()+"/findings.html") {
		t.Fatalf("final URL = %q, want to have stayed on findings.html", finalURL)
	}
	if titleAfterSubmit != "" {
		t.Errorf("title input after submit = %q, want the form reset back to blank with no further click", titleAfterSubmit)
	}

	findings, err := app.Store.ListFindings(context.Background(), app.Demo.EngagementID, store.FindingFilter{}, store.FindingSortDisplayID, "", 20)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	var findingID string
	for _, f := range findings {
		if f.Title == realTitle {
			findingID = f.ID
		}
	}
	if findingID == "" {
		t.Fatalf("no finding titled %q found among %d listed", realTitle, len(findings))
	}

	var headerText string
	var evidenceItemCount int
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-header", chromedp.ByQuery),
		chromedp.Text(".peart-finding-header", &headerText, chromedp.ByQuery),
		// The item list is collapsed by default on this fresh mount (Fase 24's own change): the
		// screenshot pasted through finding-create.js's own pre-draft paste zone never went through
		// the real annotator's own auto-expand-on-paste, since that upload happened before the real
		// component even existed.
		chromedp.WaitVisible(evidenceHeadingToggle, chromedp.ByQuery),
		ClickWhenStill(evidenceHeadingToggle),
		chromedp.WaitVisible(".peart-evidence-item", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-item").length`, &evidenceItemCount),
	); err != nil {
		t.Fatalf("chromedp.Run (read finished finding): %v", err)
	}
	if !strings.Contains(headerText, realTitle) {
		t.Errorf("finding header = %q, want it to contain the final title %q", headerText, realTitle)
	}
	if evidenceItemCount != 1 {
		t.Errorf("evidence item count on the finished finding = %d, want 1 (the screenshot pasted before the title existed)", evidenceItemCount)
	}

	watcher.Assert(t)
}

// TestCreateFindingFromHTMLClipboardPasteOverBrowser confirms finding-create.js's own paste zone
// reaches the same web/js/evidence-paste.js fallback evidence_test.go's own
// TestEvidenceAnnotatorPasteFromHTMLClipboardUploads already proves in detail (a clipboard carrying
// only text/html with an inline data: URI <img>, the shape Word Online writes instead of a raw
// bitmap, reported directly) -- this only needs to prove the wiring, not re-prove the extraction
// logic itself, which is shared, not duplicated.
func TestCreateFindingFromHTMLClipboardPasteOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Named steps (task READS-WAIT-FOR-THE-EFFECT): this stalled for the full sixty seconds in the
	// 42f14e8 batches, reported as one deadline over five gestures, which says nothing about which of
	// them never happened.
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings screen", chromedp.Navigate(
			app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"open the creation pane", OpenFindingCreate()},
		Step{"the paste zone is there", chromedp.WaitVisible(
			"peart-finding-create .peart-evidence-paste-zone", chromedp.ByQuery)},
		Step{"paste a screenshot as HTML", chromedp.Evaluate(pasteHTMLImageExpr, nil,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) })},
		// The Cancel button lives in the drawer's real footer (task EDITOR-ADJUST-4), a sibling of
		// peart-finding-create, not a descendant of it.
		Step{"the draft exists, so its Cancel appears", chromedp.WaitVisible(
			`.peart-findings-detail-actions .peart-finding-cancel-draft`, chromedp.ByQuery)},
	)
	watcher.Assert(t)
}

// TestCancelDeletesDraftFindingOverBrowser is task 14.9's own required proof for the other half:
// "Cancelar e apagar tudo" removes a draft finding for real, evidence included, once the pentester
// confirms (window.confirm, patched to auto-accept -- the same pattern
// TestEngagementDetailAssetCreateEditDeleteOverBrowser already uses for a destructive action with
// no undo).
//
// Rewritten by task CLICK-LANDS-ON-ITS-TARGET, because for a long time it proved none of that. Three
// pieces, each measured:
//
//   - The cancel click never reached its button. The paste opens the markup drawer, a modal <dialog>,
//     by design (task EDITOR-ADJUST: "a paste opens the markup surface, always"), and the click went to
//     the drawer's canvas: div.peart-evidence-canvas-wrap received pointerdown, mousedown and click at
//     the button's centre. A pentester sees that drawer and closes it first; so does this test now.
//   - The wait for the cancel to finish was a poll for the paste zone, which renderEvidenceCard draws
//     unconditionally: present on both sides of the cancel, so satisfied the moment it ran.
//   - The assertion compared the list's row count before and after, and the list does not reload when
//     a draft is born, so the count was the same with or without a deletion.
//
// So the draft's own id is read, the cancel's own effect is waited on, and the server is asked.
func TestCancelDeletesDraftFindingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// The Cancel button lives in the drawer's real footer (task EDITOR-ADJUST-4), a sibling of
	// peart-finding-create, not a descendant of it.
	const cancelDraft = `.peart-findings-detail-actions .peart-finding-cancel-draft`
	var draftID string
	RunSteps(ctx, t,
		// Desktop width, not chromedp's own narrower default: the diagnosis above was measured there,
		// and it is the width a pentester with a mouse meets this screen at.
		Step{"size the window", DesktopViewport()},
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings screen",
			chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"open the creation pane", OpenFindingCreate()},
		Step{"the paste zone is there",
			chromedp.WaitVisible("peart-finding-create .peart-evidence-paste-zone", chromedp.ByQuery)},
		Step{"paste a screenshot, which is what creates the draft",
			chromedp.Evaluate(pasteScreenshotExpr, nil, awaitPromise)},
		Step{"the draft exists", chromedp.Poll(
			`document.querySelector("peart-finding-create")?._draftFindingId !== ""`, nil)},
		Step{"read the draft's own id", chromedp.Evaluate(
			`document.querySelector("peart-finding-create")._draftFindingId`, &draftID)},
		Step{"the markup drawer the paste opened is up",
			chromedp.WaitVisible(`dialog.peart-evidence-drawer[open]`, chromedp.ByQuery)},
		Step{"close it, as the pentester would",
			ClickWhenStill(`dialog.peart-evidence-drawer[open] .peart-drawer-close`)},
		Step{"the markup drawer is gone",
			chromedp.WaitNotPresent(`dialog.peart-evidence-drawer[open]`, chromedp.ByQuery)},
		Step{"the cancel button is there", chromedp.WaitVisible(cancelDraft, chromedp.ByQuery)},
		Step{"accept the confirmation", chromedp.Evaluate(`window.confirm = () => true`, nil)},
		Step{"cancel and delete the draft", ClickWhenStill(cancelDraft)},
		// The cancel's own effect: _cancelAndDeleteDraft clears the id only once the DELETE has
		// answered, so this is the round trip having finished and not a node that was there anyway.
		Step{"the pane let go of its draft", chromedp.Poll(
			`document.querySelector("peart-finding-create")?._draftFindingId === ""`, nil)},
	)
	watcher.Assert(t)

	if draftID == "" {
		t.Fatal("no draft id was read before the cancel: this run never reached the state it is about")
	}
	// The server, not the page: the page letting go of an id says the client believes it deleted
	// something, and only the store says whether it did.
	_, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, draftID)
	if err == nil {
		t.Fatalf("draft %s still exists on the server after \"Cancel and delete everything\": the page "+
			"let go of it, and nothing was deleted", draftID)
	}
	if !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("looking the draft up after the cancel: %v, want it not found", err)
	}
}
