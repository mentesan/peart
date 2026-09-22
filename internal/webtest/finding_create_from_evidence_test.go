package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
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

	if err := chromedp.Run(ctx,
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
	if err := chromedp.Run(ctx,
		chromedp.Value(`input[name="title"]`, &titleValue, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read title): %v", err)
	}
	if titleValue == "" {
		t.Fatal("title input is empty after pasting: the draft's own placeholder title should have been copied back")
	}

	const realTitle = "Reflected XSS in the search box"
	var finalURL, titleAfterSubmit string
	if err := chromedp.Run(ctx,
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
	if err := chromedp.Run(ctx,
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
func TestCancelDeletesDraftFindingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var rowCountBefore int
	if err := chromedp.Run(ctx,
		// Desktop width, not chromedp's own narrower default: task FINDINGS-REDESIGN's own responsive
		// collapse (components.css) hides .peart-findings-list-pane below 900px while a pane is open
		// (peart-findings-detail-open), and this test reads the list's own row count on both sides of
		// the cancel below, which needs that pane visible throughout, not only the docked create form.
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(".peart-findings-list-pane", chromedp.ByQuery),
		// The pane is the container, and it is on screen before the list inside it has any rows. Held
		// at the network layer, the pane is visible with this count reading 0, and it only reads 5
		// once the list is released -- measured, not guessed (task READS-AFTER-GESTURES-CLASSIFIED).
		// Reading off a pane that merely exists compared a stale 0 against a settled 5 below, which is
		// the 2-in-10 failure reported in ASSET-LIST-FAILURE-IS-SAID and reproduced 2 in 5 here.
		//
		// The list's own status, never the row count: waiting for a number would be waiting for half
		// of what the assertion compares.
		chromedp.Poll(`["ready", "empty"].includes(
			document.querySelector("peart-findings-list")?._status)`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-row").length`, &rowCountBefore),
		chromedp.WaitVisible("peart-finding-create .peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		// The Cancel button lives in the drawer's real footer (task EDITOR-ADJUST-4), a sibling of
		// peart-finding-create, not a descendant of it.
		chromedp.WaitVisible(`.peart-findings-detail-actions .peart-finding-cancel-draft`, chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		ClickWhenStill(`.peart-findings-detail-actions .peart-finding-cancel-draft`),
		// The draft's own paste zone reappears once the delete completes and this element resets
		// back to its pristine, no-draft state -- the same signal used to know the round trip
		// finished, rather than a fixed sleep.
		chromedp.Poll(`document.querySelector("peart-finding-create .peart-evidence-paste-zone") !== null`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	var rowCountAfter int
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`document.querySelectorAll(".peart-findings-row").length`, &rowCountAfter),
	); err != nil {
		t.Fatalf("chromedp.Run (read row count after cancel): %v", err)
	}
	if rowCountAfter != rowCountBefore {
		t.Errorf("findings list row count after cancel = %d, want %d (unchanged): the draft must not survive as a stray row", rowCountAfter, rowCountBefore)
	}

	watcher.Assert(t)
}
