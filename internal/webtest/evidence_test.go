// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

// pasteScreenshotExpr synthesizes a small PNG via an off-screen canvas and dispatches it as a real
// paste event on the annotator's own paste zone -- the same event shape a real Ctrl+V of a clipboard
// screenshot produces (a ClipboardEvent carrying a DataTransfer with one image File), which is what
// docs/ux-flows.md section 4 names as evidence upload's main path ("colar é o caminho principal").
// Waits for the item to actually appear in the list before resolving, so the caller never races the
// upload's own network round trip.
const pasteScreenshotExpr = `(async () => {
  const source = document.createElement("canvas");
  source.width = 100;
  source.height = 100;
  const sctx = source.getContext("2d");
  sctx.fillStyle = "#336699";
  sctx.fillRect(0, 0, 100, 100);
  const blob = await new Promise((resolve) => source.toBlob(resolve, "image/png"));
  const file = new File([blob], "screenshot.png", { type: "image/png" });
  const dt = new DataTransfer();
  dt.items.add(file);
  const zone = document.querySelector(".peart-evidence-paste-zone");
  zone.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));

  const deadline = Date.now() + 5000;
  while (!document.querySelector(".peart-evidence-item") && Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, 20));
  }
})()`

// pasteHTMLImageExpr simulates the clipboard shape a web app's own rich-copy handler writes instead
// of a raw bitmap -- reported directly: copying a selected image out of Word Online pasted nothing
// at all, because its own clipboard write carries only text/html with an inline
// <img src="data:image/...;base64,...">, no image/* DataTransferItem the way a screenshot tool or a
// plain webpage's own "Copy Image" both produce (pasteScreenshotExpr, above). No File in the
// DataTransfer at all here, deliberately: this is the one path web/js/evidence-paste.js's own
// extractPastedImageFile falls back to decoding text/html for.
const pasteHTMLImageExpr = `(async () => {
  const source = document.createElement("canvas");
  source.width = 100;
  source.height = 100;
  const sctx = source.getContext("2d");
  sctx.fillStyle = "#663399";
  sctx.fillRect(0, 0, 100, 100);
  const dataURL = source.toDataURL("image/png");
  const html = "<meta charset='utf-8'><img width=\"100\" height=\"100\" src=\"" + dataURL + "\">";
  const dt = new DataTransfer();
  dt.setData("text/html", html);
  const zone = document.querySelector(".peart-evidence-paste-zone");
  zone.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));

  const deadline = Date.now() + 5000;
  while (!document.querySelector(".peart-evidence-item") && Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, 20));
  }
})()`

// drawShapeExpr dispatches a synthetic mouse drag on the annotation canvas -- mousedown, mousemove,
// mouseup, exactly the sequence PeartEvidenceAnnotator's own handlers expect -- at coordinates
// expressed as a fraction of the canvas's displayed size, so the drawn shape's exact pixel geometry
// never depends on how large the canvas happens to render, only that it is comfortably non-degenerate
// (this component's own mouseup handler drops anything under 2px in either dimension).
const drawShapeExpr = `(() => {
  const canvas = document.querySelector(".peart-evidence-canvas");
  const rect = canvas.getBoundingClientRect();
  const point = (fx, fy) => ({ clientX: rect.left + rect.width * fx, clientY: rect.top + rect.height * fy });
  const fire = (type, p) => canvas.dispatchEvent(new MouseEvent(type, { ...p, bubbles: true, cancelable: true }));
  fire("mousedown", point(0.2, 0.2));
  fire("mousemove", point(0.7, 0.7));
  fire("mouseup", point(0.7, 0.7));
})()`

// waitForDirtyIndicatorExpr polls the canvas's own dirty indicator until it reads want, the same
// direct-condition wait finding_test.go's own save/dirty test uses instead of a timing proxy.
func waitForDirtyIndicatorExpr(want string) string {
	return `(async () => {
		const el = document.querySelector(".peart-evidence-canvas-actions .peart-finding-dirty-indicator");
		const deadline = Date.now() + 5000;
		while (el.textContent !== "` + want + `" && Date.now() < deadline) {
			await new Promise((r) => setTimeout(r, 20));
		}
		return el.textContent;
	})()`
}

// thePasteOpenedTheDrawer waits for the effect of a paste on an editable finding: the markup drawer
// open, with the pasted image on its canvas. The selector names the drawer as open ([open]) rather
// than looking for the canvas alone, so the wait states the effect it is about instead of inferring
// it from a node inside the dialog. 100 is pasteScreenshotExpr's own image width: an unset canvas
// defaults to 300, so a width is only proof of the image once it is that one.
//
// Proven to depend on the paste (task PASTE-OPENS-THE-CANVAS-NO-CLICK): with uploadFile no longer
// selecting what it uploaded, every test that uses this fails here, naming it.
func thePasteOpenedTheDrawer() chromedp.Action {
	return WaitFor("the paste to open the markup drawer with the pasted image on its canvas", `(() => {
		const dialog = document.querySelector("dialog.peart-evidence-drawer[open]");
		const canvas = dialog?.querySelector(".peart-evidence-canvas");
		return {
			done: !!canvas && canvas.width === 100,
			seen: {drawerOpen: !!dialog, canvasWidth: canvas ? canvas.width : null},
		};
	})()`)
}

// TestEvidenceAnnotatorPasteUploadsAndRedactionIsNotRect is task 8.10's own required proof: pasting
// a screenshot is the upload path, and drawing with the redaction tool produces a shape whose type is
// "redaction", never "rect" -- the plan's own acceptance line, and CLAUDE.md's "armadilhas
// conhecidas" names exactly why: a redaction is flattened destructively at publication, a plain
// rectangle is only ever drawn on top. Getting the type wrong here is a credential leak, not a
// cosmetic bug.
func TestEvidenceAnnotatorPasteUploadsAndRedactionIsNotRect(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["critical"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var shapeListText, dirtyAfterSave string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		// No click on Annotate here. The paste opens the markup drawer itself, by product decision
		// (task EDITOR-ADJUST: "a paste opens the markup surface, always"), and that drawer is a modal:
		// the Annotate button sits behind it, so a click aimed there landed on the drawer's own picker and
		// never happened. The test passed anyway, because the steps after it only need the drawer open,
		// which the paste had already done (task PASTE-OPENS-THE-CANVAS-NO-CLICK). What is waited on is
		// that effect of the paste, not a button click that was never needed.
		thePasteOpenedTheDrawer(),
		chromedp.WaitVisible(".peart-evidence-tool-redaction", chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-tool-redaction"),
		// 100 is the synthetic test image's own exact width (pasteScreenshotExpr): canvas.width > 0
		// is not enough to wait on, since an unset <canvas> defaults to 300, already > 0, well
		// before the fetched image has actually decoded and _redrawCanvas has resized it for real.
		chromedp.Poll(`document.querySelector(".peart-evidence-canvas")?.width === 100`, nil),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		chromedp.Text(".peart-evidence-shape-list", &shapeListText, chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-save"),
		chromedp.Evaluate(waitForDirtyIndicatorExpr("All saved"), &dirtyAfterSave,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(shapeListText, "Redaction") {
		t.Fatalf("shape list = %q, want it to name the redaction tool", shapeListText)
	}
	if strings.Contains(shapeListText, "Rectangle") {
		t.Fatalf("shape list = %q, drawing with the redaction tool must never produce a rect", shapeListText)
	}
	if dirtyAfterSave != "All saved" {
		t.Errorf("dirty indicator after saving = %q, want %q", dirtyAfterSave, "All saved")
	}

	items, err := app.Store.ListEvidence(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("ListEvidence: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("ListEvidence = %+v, want exactly one uploaded item", items)
	}
	if len(items[0].Shapes) != 1 {
		t.Fatalf("Shapes = %+v, want exactly one saved shape", items[0].Shapes)
	}
	if items[0].Shapes[0].Type != evidence.ShapeRedaction {
		t.Errorf("persisted shape type = %q, want %q", items[0].Shapes[0].Type, evidence.ShapeRedaction)
	}
	watcher.Assert(t)
}

// TestEvidenceAnnotatorPasteFromHTMLClipboardUploads is the required proof for the reported "só
// funciona colar como print": pasting an image copied out of Word Online -- confirmed, by
// inspecting the clipboard directly, to carry only text/html with an inline data: URI <img>, no
// image/* DataTransferItem at all -- must upload exactly the same way a screenshot does.
// web/js/evidence-paste.js's own extractPastedImageFile is what falls back to decoding that HTML;
// pasteHTMLImageExpr (above) is the same clipboard shape, synthesized rather than requiring a real
// Word Online document for a test to depend on.
func TestEvidenceAnnotatorPasteFromHTMLClipboardUploads(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteHTMLImageExpr, nil,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }),
		chromedp.WaitVisible(".peart-evidence-item", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	items, err := app.Store.ListEvidence(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("ListEvidence: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("ListEvidence = %+v, want exactly one uploaded item", items)
	}
	if items[0].Kind != evidence.KindImage {
		t.Errorf("uploaded evidence kind = %q, want %q", items[0].Kind, evidence.KindImage)
	}
}

// TestEvidenceAnnotatorDeleteOverBrowser is this task's own required proof: DELETE /evidence/{id}
// existed, tested, since task 8.10's own upload/annotate work, with no button anywhere calling it.
func TestEvidenceAnnotatorDeleteOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		// Pasting opens the annotation modal on what was just pasted; the item list, and its delete
		// control, are behind it.
		CloseEvidenceDrawer(),
		chromedp.WaitVisible(".peart-evidence-delete", chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		ClickWhenStill(".peart-evidence-delete"),
		chromedp.Poll(`!document.querySelector(".peart-evidence-item")`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	items, err := app.Store.ListEvidence(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("ListEvidence: %v", err)
	}
	if len(items) != 0 {
		t.Errorf("ListEvidence = %+v, want none: the delete must reach the server, not only the screen", items)
	}
	watcher.Assert(t)
}

// TestEvidenceAnnotatorUndo is task 13.1's own end-to-end proof: drawing two shapes and undoing
// twice returns the canvas to its own empty starting state, one shape removed per click, and the
// Undo button disables itself once the stack is exhausted rather than doing nothing silently.
func TestEvidenceAnnotatorUndo(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var shapeCountAfterTwoShapes, shapeCountAfterOneUndo, shapeCountAfterTwoUndos int
	var undoDisabledAfterExhausted bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		// No click on Annotate here. The paste opens the markup drawer itself, by product decision
		// (task EDITOR-ADJUST: "a paste opens the markup surface, always"), and that drawer is a modal:
		// the Annotate button sits behind it, so a click aimed there landed on the drawer's own picker and
		// never happened. The test passed anyway, because the steps after it only need the drawer open,
		// which the paste had already done (task PASTE-OPENS-THE-CANVAS-NO-CLICK). What is waited on is
		// that effect of the paste, not a button click that was never needed.
		thePasteOpenedTheDrawer(),
		chromedp.Poll(`document.querySelector(".peart-evidence-canvas")?.width === 100`, nil),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-shape-list li").length === 2`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-shape-list li").length`, &shapeCountAfterTwoShapes),

		ClickWhenStill(".peart-evidence-undo"),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-shape-list li").length === 1`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-shape-list li").length`, &shapeCountAfterOneUndo),

		ClickWhenStill(".peart-evidence-undo"),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-shape-list li").length === 0`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-shape-list li").length`, &shapeCountAfterTwoUndos),
		chromedp.Evaluate(`document.querySelector(".peart-evidence-undo").disabled`, &undoDisabledAfterExhausted),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if shapeCountAfterTwoShapes != 2 {
		t.Fatalf("shapes after drawing two = %d, want 2", shapeCountAfterTwoShapes)
	}
	if shapeCountAfterOneUndo != 1 {
		t.Fatalf("shapes after one undo = %d, want 1", shapeCountAfterOneUndo)
	}
	if shapeCountAfterTwoUndos != 0 {
		t.Fatalf("shapes after two undos = %d, want 0", shapeCountAfterTwoUndos)
	}
	if !undoDisabledAfterExhausted {
		t.Error("undo button is not disabled once the undo stack is exhausted")
	}
	watcher.Assert(t)
}

// TestEvidenceAnnotatorReloadsSavedShapes proves the prerequisite commit's own point: reopening an
// already annotated evidence item shows what was saved, rather than a blank canvas that would
// silently discard it on the next save.
func TestEvidenceAnnotatorReloadsSavedShapes(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var shapeCountAfterReload int
	// Named steps, not one long Run (task PASTE-OPENS-THE-CANVAS-NO-CLICK). This test clicks
	// .peart-evidence-annotate twice, and with both clicks inside one Run a failure came out at the
	// Run's own t.Fatalf line, unable to say which of the two it was -- which is exactly how the
	// previous report misattributed it. RunSteps also watches each step for a stall, so the WatchStall
	// this used to arm by hand (task BROWSER-SUITE-HANGS-AT-THE-DEADLINE) comes with it.
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the finding", chromedp.Navigate(app.BaseURL() + "/finding.html?id=" + findingID)},
		Step{"the edit button is there", chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery)},
		Step{"enter edit mode", ClickWhenStill(".peart-finding-edit")},
		Step{"the paste zone is there", chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery)},
		Step{"paste a screenshot", chromedp.Evaluate(pasteScreenshotExpr, nil, awaitPromise)},
		// No click on Annotate after the paste: the paste opens the markup drawer itself (task
		// EDITOR-ADJUST), a modal with the Annotate button behind it. Named steps are how this was
		// confirmed: the step that failed was this click, "click Annotate (after the paste)", and not
		// the one after the reload (task PASTE-OPENS-THE-CANVAS-NO-CLICK).
		Step{"the paste opened the markup drawer", thePasteOpenedTheDrawer()},
		// 100 is the synthetic test image's own exact width (pasteScreenshotExpr): canvas.width > 0
		// is not enough to wait on, since an unset <canvas> defaults to 300, already > 0, well
		// before the image has actually loaded and _redrawCanvas has resized it for real.
		Step{"the pasted image is on the canvas",
			chromedp.Poll(`document.querySelector(".peart-evidence-canvas")?.width === 100`, nil)},
		Step{"draw a shape", chromedp.Evaluate(drawShapeExpr, nil)},
		Step{"the shape is listed", chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery)},
		Step{"save the annotations", ClickWhenStill(".peart-evidence-save")},
		Step{"everything is saved", chromedp.Evaluate(waitForDirtyIndicatorExpr("All saved"), nil, awaitPromise)},
		// A fresh navigation: the annotator has to load this from the API, not from any state kept
		// in memory across the reload. Read-only again after the reload (a fresh mount never starts
		// editing on its own): the item list is reachable there too, since the section's own heading,
		// unlike the paste zone, is there outside edit mode, so it can expand and click Annotate on the
		// already-saved item without ever re-entering edit mode -- the reload itself, not "already
		// expanded" or "still editing," is what this test means to prove.
		Step{"reload the finding", chromedp.Navigate(app.BaseURL() + "/finding.html?id=" + findingID)},
		Step{"the evidence heading is there", chromedp.WaitVisible(evidenceHeadingToggle, chromedp.ByQuery)},
		Step{"open the evidence section", ClickWhenStill(evidenceHeadingToggle)},
		Step{"the annotate button is there (after the reload)",
			chromedp.WaitVisible(".peart-evidence-annotate", chromedp.ByQuery)},
		Step{"click Annotate (after the reload)", ClickWhenStill(".peart-evidence-annotate")},
		Step{"the saved shape is listed", chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery)},
		Step{"count the shapes", chromedp.Evaluate(
			`document.querySelectorAll(".peart-evidence-shape-list li").length`, &shapeCountAfterReload)},
	)

	if shapeCountAfterReload != 1 {
		t.Errorf("shapes shown after reload = %d, want 1 (the previously saved shape)", shapeCountAfterReload)
	}
	watcher.Assert(t)
}

// TestEvidencePasteOpensCanvasDirectly is task 16.6's own required proof for "a imagem ao ser colada
// deve já aparecer, sem precisar clicar em Annotate": pasting a screenshot must open it straight into
// the annotation canvas, with no separate click needed.
func TestEvidencePasteOpensCanvasDirectly(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		// No click on .peart-evidence-annotate anywhere in this test: the canvas must appear from the
		// paste alone.
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-evidence-canvas")?.width === 100`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)
}

// TestEvidenceCollapsedByDefaultWithAlwaysAvailablePasteZone supersedes task 16.6's original
// "visible by default": reported directly as clutter on an otherwise plain finding page, the item
// list (and, once something is selected, the annotation split) now starts collapsed, and the hide
// toggle's own label reflects that starting state. The paste zone itself never collapses while
// editing -- pasting the very first screenshot has to work with zero prior clicks beyond "Editar",
// seeded evidence or not -- proven here against a finding that already has a saved item, so the
// paste zone's own presence cannot be mistaken for "nothing to collapse yet." A later report scoped
// the paste zone to edit mode only (it must not still be offered in read-only presentation), so
// every fresh page load below re-enters edit mode explicitly, same as the very first one.
func TestEvidenceCollapsedByDefaultWithAlwaysAvailablePasteZone(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["info"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		// A fresh navigation: the item just pasted is now a saved item like any other, so this is a
		// clean read of the collapsed-by-default resting state, not the paste's own auto-expand. Back
		// to read-only on reload, so this re-enters edit mode before checking anything below.
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		// Never collapsed, even though the list below it is: this is what keeps a second paste
		// possible with zero clicks beyond "Editar".
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.WaitNotPresent(".peart-evidence-item", chromedp.ByQuery),
		ClickWhenStill(evidenceHeadingToggle),
		chromedp.WaitVisible(".peart-evidence-item", chromedp.ByQuery),
		ClickWhenStill(evidenceHeadingToggle),
		chromedp.WaitNotPresent(".peart-evidence-item", chromedp.ByQuery),
		// The paste zone is still there after collapsing again: the toggle only ever gates the list.
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)
}

// TestEvidenceSideBySideIsDefaultWithStackOption is task 16.6's own required proof for "coloque-as
// lado a lado, mas deixe uma opção de mantê-las uma embaixo da outra": two or more evidence items lay
// out side by side by default, and the layout toggle switches to the pre-existing one-below-another
// list.
func TestEvidenceSideBySideIsDefaultWithStackOption(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["critical"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var defaultClass, afterToggleClass string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-item").length === 2`, nil),
		CloseEvidenceDrawer(),
		chromedp.WaitVisible(".peart-evidence-toggle-layout", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-evidence-list").className`, &defaultClass),
		ClickWhenStill(".peart-evidence-toggle-layout"),
		// No wait, on purpose, and measured rather than argued. _toggleLayout writes a reactive
		// property, so Lit renders in a microtask -- but the reply to this click only comes back once
		// the JS stack empties, and draining the stack drains that microtask. Reading both sides of a
		// frame right after this very click gave the new class on both:
		// {"immediately":"...--column","afterRender":"...--column"}. The render window is real and is
		// not reachable from here.
		chromedp.Evaluate(`document.querySelector(".peart-evidence-list").className`, &afterToggleClass),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(defaultClass, "peart-evidence-list--row") {
		t.Errorf("default list class = %q, want it to include peart-evidence-list--row", defaultClass)
	}
	if !strings.Contains(afterToggleClass, "peart-evidence-list--column") {
		t.Errorf("list class after toggling = %q, want it to include peart-evidence-list--column", afterToggleClass)
	}
	watcher.Assert(t)
}

// TestEvidenceThumbnailShowsInlineOverBrowser is Fase 18's own required proof for "a imagem nos
// achados não está aparecendo inline, é preciso clicar em anotar para vê-la": once an image is
// already attached, its thumbnail must render as part of the item view itself -- on the finding's
// own edit page, and in findings.html's docked detail pane (task FINDINGS-REDESIGN's own
// master-detail, replacing the table's own now-removed per-row "Expand" preview) -- with no click on
// "Annotate" needed to see it, and no separate expand step: selecting the row is the only action.
// A fresh engagement, so the detail pane shows exactly the one finding this test set up, not
// app.Demo's own five.
func TestEvidenceThumbnailShowsInlineOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	engagement, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento com miniatura de evidência",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	asset, err := app.Store.CreateAsset(context.Background(), engagement.ID, store.AssetInput{
		Name: "thumb.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	finding, err := app.Store.CreateFinding(context.Background(), engagement.ID, store.FindingInput{
		AssetID: asset.ID, Title: "Achado com evidência", Severity: domain.SeverityHigh,
	}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+finding.ID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		// Back to the item list, the same way a user closes the canvas without saving an annotation.
		ClickWhenStill(".peart-evidence-canvas-actions button.peart-button--secondary"),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		// No click on .peart-evidence-annotate anywhere above this line: the thumbnail must already
		// be part of the list render itself.
		chromedp.WaitVisible(".peart-evidence-thumb", chromedp.ByQuery),

		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagement.ID),
		// Selecting the row is the only action needed to reach the item: task FINDINGS-REDESIGN's
		// docked detail pane shows the full finding, evidence included, with no separate expand step.
		// Task FINDINGS-LAYOUT-OVERVIEW: the one row starts out in the overview table, not the
		// master-detail list, since nothing is selected on arrival any more -- this engagement has
		// exactly one finding, so any overview row found is unambiguously it.
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-findings-overview-row").click()`, nil),
		// The list itself is collapsed by default in the docked editor (task shipped 2026-08-17, "Split
		// evidence paste zone and toggle out to each host's own layout"), unrelated to and predating
		// this assertion -- expanding it is what this test's own doc comment above always meant by
		// "the thumbnail must already be part of the list render itself." The section's own heading
		// opens it (task EVIDENCE-HEADING-DISCLOSURE).
		chromedp.WaitVisible(evidenceHeadingToggle, chromedp.ByQuery),
		ClickWhenStill(evidenceHeadingToggle),
		chromedp.WaitVisible(".peart-evidence-thumb", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)
}

// TestEvidenceAnnotationPickerSwitchesBetweenPastedScreenshots is the required proof for "ao lado
// esquerdo uma listagem dos prints... para escolher qual será anotado": pasting a second screenshot
// while a first one is already annotated must list both in the stacked picker beside the canvas, the
// newest one selected automatically (task 16.6's own paste-opens-canvas-directly, now through the
// picker), and clicking the other one in the picker must load that item's own already-saved shapes,
// not the one just left -- proving the switch is real, not merely a highlighted thumbnail.
func TestEvidenceAnnotationPickerSwitchesBetweenPastedScreenshots(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		// Screenshot A: pasted, annotated with one shape, saved.
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.Poll(`document.querySelector(".peart-evidence-canvas")?.width === 100`, nil),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-save"),
		chromedp.Evaluate(waitForDirtyIndicatorExpr("All saved"), nil,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }),
	); err != nil {
		t.Fatalf("chromedp.Run (screenshot A, annotated and saved): %v", err)
	}

	var pickerCount int
	var selectedAfterB, aItemSelectedClass string
	if err := browserrun.Run(ctx,
		// Screenshot B: pasted while A is still selected. Auto-select must move to B.
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-picker-item").length === 2`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-picker-item").length`, &pickerCount),
		// B, the just-pasted one, must be second in upload order and the one currently selected; A
		// must not be.
		chromedp.Evaluate(`document.querySelector(".peart-evidence-picker li:nth-child(2) .peart-evidence-picker-item").getAttribute("aria-pressed")`, &selectedAfterB),
		chromedp.Evaluate(`document.querySelector(".peart-evidence-picker li:nth-child(1) .peart-evidence-picker-item").className`, &aItemSelectedClass),
	); err != nil {
		t.Fatalf("chromedp.Run (screenshot B pasted): %v", err)
	}
	if pickerCount != 2 {
		t.Fatalf("picker items = %d, want 2", pickerCount)
	}
	if selectedAfterB != "true" {
		t.Errorf("screenshot B (just pasted, second in the picker) aria-pressed = %q, want it auto-selected", selectedAfterB)
	}
	if strings.Contains(aItemSelectedClass, "peart-evidence-picker-item--selected") {
		t.Errorf("screenshot A's picker item class = %q, want it not selected once B was auto-selected", aItemSelectedClass)
	}

	// B has no shapes of its own yet, since it was pasted fresh: the canvas must show none.
	var bShapeCount int
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-shape-list li").length`, &bShapeCount),
	); err != nil {
		t.Fatalf("chromedp.Run (read B's own shape list): %v", err)
	}
	if bShapeCount != 0 {
		t.Errorf("screenshot B's own shape count = %d, want 0 (it was never annotated)", bShapeCount)
	}

	// Switching back to A through the picker must load A's own saved shape, not B's empty one.
	var aShapeCountAfterSwitch int
	var bItemSelectedAfterSwitch string
	if err := browserrun.Run(ctx,
		ClickWhenStill(".peart-evidence-picker li:nth-child(1) .peart-evidence-picker-item"),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-shape-list li").length`, &aShapeCountAfterSwitch),
		chromedp.Evaluate(`document.querySelector(".peart-evidence-picker li:nth-child(2) .peart-evidence-picker-item").getAttribute("aria-pressed")`, &bItemSelectedAfterSwitch),
	); err != nil {
		t.Fatalf("chromedp.Run (switch back to A via the picker): %v", err)
	}
	if aShapeCountAfterSwitch != 1 {
		t.Errorf("shape count after switching back to A = %d, want 1 (A's own saved shape)", aShapeCountAfterSwitch)
	}
	if bItemSelectedAfterSwitch != "false" {
		t.Errorf("screenshot B's aria-pressed after switching away = %q, want false", bItemSelectedAfterSwitch)
	}
	watcher.Assert(t)
}

// TestEvidenceAnnotationSplitComesBeforeTheFullerList is the required proof that survives from the
// original layout report even after the paste zone itself moved on to a host-owned action row (see
// TestFindingEditorEvidenceToggleAndPasteInActionsRow and
// TestFindingCreateEvidencePasteInActionsRowAndAnnotationBelowRecommendation for that half): the
// annotation split (picker + canvas) still renders ahead of the fuller item list (filenames,
// Annotate, Delete) inside peart-evidence-annotator's own DOM, top to bottom, exactly as before.
func TestEvidenceAnnotationSplitComesBeforeTheFullerList(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var splitBeforeList bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(".peart-evidence-annotate-split", chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const all = Array.from(document.querySelectorAll(".peart-evidence-annotate-split, .peart-evidence-list"));
			return all[0]?.classList.contains("peart-evidence-annotate-split") && all[1]?.classList.contains("peart-evidence-list");
		})()`, &splitBeforeList),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !splitBeforeList {
		t.Error("annotation split does not come before the fuller item list in the DOM")
	}
	watcher.Assert(t)
}

// TestFindingEditorEvidenceToggleAndPasteInRailCard is what the old "in the actions row" proof
// became when task EDITOR-REDESIGN moved the editor to the mockup's own two columns: the evidence
// toggle and the paste zone are a card in the side rail, together, and the actions row is a footer
// carrying what acts on the finding as a whole. What has not changed, and is the half of this test
// that was always the point, is that pasting into that zone reaches the real
// peart-evidence-annotator sibling -- matched by finding-id, not by a fixed DOM position, see
// finding-editor.js's own _findEvidenceAnnotator doc comment -- and reveals it, even though this
// element does not render that sibling itself.
func TestFindingEditorEvidenceToggleAndPasteInRailCard(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// The card leads with the paste zone -- the primary gesture -- and puts attach and the shortcut to
	// the section on one line under it (task EDITOR-RAIL-UNIFY compacted them), so this reads the
	// card's own order with that row flattened in.
	const orderExpr = `Array.from(document.querySelectorAll(
		".peart-finding-evidence-card > *, .peart-finding-evidence-actions > *"
	)).map((el) => ["peart-evidence-paste-zone", "peart-evidence-go-to"]
			.find((cls) => el.classList.contains(cls)))
		.filter(Boolean)`

	var order []string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		// The rail card renders in the read-only view too, so waiting on anything in it could resolve
		// before the click above has actually finished the async transition into edit mode.
		// .peart-finding-save only ever renders while editing. Task EDITOR-ADJUST-4 moved the actions
		// row out of the scrolling body into the drawer's own real footer (.peart-drawer-foot).
		chromedp.WaitVisible(".peart-drawer-foot .peart-finding-save", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-finding-evidence-card .peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(orderExpr, &order),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(".peart-evidence-item", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	// Paste zone first, then the shortcut to the fuller list: the card leads with the invitation,
	// which is what task EDITOR-ADJUST's own mockup card puts under the thumbnails.
	wantOrder := []string{"peart-evidence-paste-zone", "peart-evidence-go-to"}
	if len(order) != len(wantOrder) {
		t.Fatalf("evidence card contents = %v, want %v", order, wantOrder)
	}
	for i, want := range wantOrder {
		if order[i] != want {
			t.Errorf("evidence card contents = %v, want %v", order, wantOrder)
			break
		}
	}
	watcher.Assert(t)
}

// TestFindingCreateEvidencePasteInActionsRowAndAnnotationBelowRecommendation is the required proof
// for the new finding screen's own reported layout: the paste zone lives in
// the rail's own evidence card, which is where task EDITOR-RAIL-UNIFY put the one paste zone this
// screen has (there were two, with a duplicated file-input id between them), and once something is
// pasted, the
// annotation view (picker + canvas) appears directly below Recommendation, not in its own separate,
// full-width spot further down the form.
func TestFindingCreateEvidencePasteInActionsRowAndAnnotationBelowRecommendation(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var annotatorInsideRecommendationColumn bool
	var annotationFollowsActionsRow bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(
			"peart-finding-create .peart-finding-evidence-card .peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible("peart-finding-create .peart-evidence-item", chromedp.ByQuery),
		// Reported directly as broken: mounted inside the narrow column that holds Recommendation, the
		// wide picker-plus-canvas split squeezed that column's own layout. It must not be there
		// anymore -- the column is .peart-finding-main since task EDITOR-REDESIGN, which is the same
		// column and the same requirement.
		chromedp.Evaluate(`document.querySelector('peart-finding-create textarea[name="recommendation"]')
			?.closest(".peart-finding-main")
			?.contains(document.querySelector("peart-finding-create peart-evidence-annotator")) === true`,
			&annotatorInsideRecommendationColumn),
		// The DOM order this component actually renders in instead: full width, directly after the
		// rail that carries the evidence card's own compact paste zone. Task EDITOR-ADJUST-4 removed
		// .peart-finding-create-actions (the action row moved into the drawer's own real footer), so
		// the rail -- the sibling that was always right before the annotator in _renderFindingForm --
		// is what this now checks against.
		chromedp.Evaluate(`document.querySelector('peart-finding-create .peart-finding-rail')
			.nextElementSibling?.tagName === "PEART-EVIDENCE-ANNOTATOR"`, &annotationFollowsActionsRow),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if annotatorInsideRecommendationColumn {
		t.Error("peart-evidence-annotator is inside the primary column, want it out of there entirely")
	}
	if !annotationFollowsActionsRow {
		t.Error("peart-evidence-annotator does not immediately follow .peart-finding-rail, want it directly below the rail")
	}
	watcher.Assert(t)
}

// TestEvidenceCanvasZoomStillMapsClicksCorrectlyOverBrowser is Fase 19's own required proof for
// "veja se é possível também redimensionar a imagem na anotação": the zoom control steps the
// canvas's own displayed size through peart-evidence-canvas--zoom-N (a CSS transform: scale, not an
// inline style -- CLAUDE.md's own CSP invariant rules that out) while its internal pixel buffer
// stays fixed at the image's natural resolution. _canvasPoint (evidence-annotator.js) is what makes
// that safe: it reads the canvas's own post-transform getBoundingClientRect on every click, so a
// shape drawn at any zoom level still lands at the right natural-pixel coordinates. This draws one
// at 200% and confirms it actually commits, the one behavior a regression here would silently break
// (a wrong scale factor would still let the mouse gesture happen, just place the shape somewhere
// other than under the cursor -- which no click-count assertion alone would catch, but a shape
// failing to commit at all, e.g. because the mapped point fell outside the canvas, would).
func TestEvidenceCanvasZoomStillMapsClicksCorrectlyOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	// 30s, not this file's usual 20s: paste, two zoom clicks (each waited on individually) and a
	// mouse-drag draw is more round trips than most tests here, so it is the first to run out of
	// margin under load.
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var zoomLabel string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-zoom-in"),
		// Waits for Lit's own re-render between the two clicks: under enough system load, a second
		// click fired immediately after the first can land before _zoom's new value has flushed to
		// the DOM, silently dropping one of the two steps (150% instead of 200%).
		chromedp.Poll(`document.querySelector(".peart-evidence-zoom-level")?.textContent === "150%"`, nil),
		ClickWhenStill(".peart-evidence-zoom-in"),
		// The second click's own effect is the label leaving what the first click put there. Polling
		// for "200%" instead would be polling for the very value the assertion below is meant to
		// judge, which makes a wrong step unobservable: the wait would simply expire.
		// What was measured, corrected by task CLICK-LANDS-ON-ITS-TARGET. In page the window exists: the
		// label reads "150%" in the same tick as the click and "200%" only after the update. From here
		// it does not: read right after this very ClickWhenStill it gave
		// {"immediately":"200%","afterRender":"200%"}, because the reply to the click only comes back
		// once the JS stack empties, and that drains the render. The poll stays: it is free, and still
		// right the day the zoom waits on something slower than a render.
		chromedp.Poll(`document.querySelector(".peart-evidence-zoom-level")?.textContent !== "150%"`, nil),
		chromedp.Text(".peart-evidence-zoom-level", &zoomLabel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (zoom in): %v", err)
	}
	if zoomLabel != "200%" {
		t.Fatalf("zoom level after two zoom-in clicks = %q, want 200%%", zoomLabel)
	}

	var shapeCountBefore, shapeCountAfter int
	var rect struct{ X, Y, W, H float64 }
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-shape-list li").length`, &shapeCountBefore),
		chromedp.Evaluate(`(() => {
			const r = document.querySelector(".peart-evidence-canvas").getBoundingClientRect();
			return {X: r.x, Y: r.y, W: r.width, H: r.height};
		})()`, &rect),
	); err != nil {
		t.Fatalf("chromedp.Run (read canvas rect): %v", err)
	}

	x1, y1 := rect.X+20, rect.Y+20
	x2, y2 := rect.X+80, rect.Y+80
	if err := browserrun.Run(ctx,
		chromedp.MouseEvent(input.MouseMoved, x1, y1),
		chromedp.MouseEvent(input.MousePressed, x1, y1, chromedp.ButtonLeft),
		chromedp.MouseEvent(input.MouseMoved, x2, y2),
		chromedp.MouseEvent(input.MouseReleased, x2, y2, chromedp.ButtonLeft),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-shape-list li").length > 0`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-shape-list li").length`, &shapeCountAfter),
	); err != nil {
		t.Fatalf("chromedp.Run (draw at 200%%): %v", err)
	}
	if shapeCountAfter != shapeCountBefore+1 {
		t.Errorf("shape count before=%d after=%d, want +1: a shape drawn at 200%% zoom did not commit", shapeCountBefore, shapeCountAfter)
	}
	watcher.Assert(t)
}

// TestEvidenceAnnotatorDrawerToolbar is task EDITOR-REDESIGN's own proof for the annotator's new
// frame (mockups/peart-evidence-annotator.html), carried onto the side drawer EDITOR-ADJUST made of
// it: marking up a capture happens over the finding, and the toolbar offers exactly the four tools
// the shape model has -- rectangle, arrow, text and
// redaction, the last one still its own tool and not a styled rectangle.
//
// The redaction's own type is proved separately and deliberately, by
// TestEvidenceAnnotatorPasteUploadsAndRedactionIsNotRect: what that one guards is a credential leak,
// and it stays a test about the shape rather than about the toolbar around it.
//
// The caption field the mockup draws is proved separately, by TestEvidenceAnnotatorCaptionPersists
// below (task EVIDENCE-CAPTION-EDIT): this test stays about the toolbar around the canvas, not the
// field beside it.
func TestEvidenceAnnotatorDrawerToolbar(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var tools []string
	var modalOpen bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(`dialog.peart-evidence-drawer[open] .peart-evidence-canvas`, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector("dialog.peart-evidence-drawer[open]")`, &modalOpen),
		chromedp.Evaluate(`Array.from(
			document.querySelectorAll("dialog.peart-evidence-drawer .peart-evidence-toolbar .peart-evidence-tool")
		).map((el) => ["rect", "arrow", "text", "redaction"]
			.find((tool) => el.classList.contains("peart-evidence-tool-" + tool)))
			.filter(Boolean)`, &tools),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !modalOpen {
		t.Error("the annotator did not open over the finding")
	}
	wantTools := []string{"rect", "arrow", "text", "redaction"}
	if len(tools) != len(wantTools) {
		t.Fatalf("toolbar tools = %v, want %v", tools, wantTools)
	}
	for i := range wantTools {
		if tools[i] != wantTools[i] {
			t.Errorf("toolbar tools = %v, want %v", tools, wantTools)
			break
		}
	}
}

// TestEvidenceAnnotatorCaptionPersists is task EVIDENCE-CAPTION-EDIT's own required proof: the
// caption field evidence-annotator.js removed (task 8.10, no route to save it to) and this task
// reopens actually saves, through the real PATCH /evidence/{evidenceId} round trip, and the saved
// value survives a fresh page load -- not merely optimistic client state that a reload would expose
// as never having reached the server at all.
func TestEvidenceAnnotatorCaptionPersists(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]
	const caption = "the vulnerable login page"

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	captionFieldSel := `dialog.peart-evidence-drawer[open] .peart-evidence-caption-field input`
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(captionFieldSel, chromedp.ByQuery),
		// Focus first: .blur() below is a no-op on an element that was never the activeElement, and
		// setInputValue's own synthetic "input" event does not itself focus anything (the same
		// caution editor_adjust7_test.go's own setInputValue callers already document).
		chromedp.Focus(captionFieldSel, chromedp.ByQuery),
		setInputValue(captionFieldSel, caption),
		chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).blur()`, captionFieldSel), nil),
		// Deliberately not polling the input's own .value: setInputValue already wrote it directly,
		// and lit-html's own dirty-checking would leave that same DOM value untouched regardless of
		// whether _saveCaption's PATCH ever actually completes, since selected?.caption's own
		// pre-save and (on failure) post-save value are both "" -- an unchanged expression lit-html
		// never rewrites into the DOM. Polling the component's own _items state instead is what
		// actually proves the save landed: it flips from "" only once the PATCH response replaces
		// the item, exactly what _saveCaption's own doc comment describes.
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector("peart-evidence-annotator")._items.some((i) => i.caption === %q)`, caption,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (set and save caption): %v", err)
	}
	watcher.Assert(t)

	items, err := app.Store.ListEvidence(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("ListEvidence: %v", err)
	}
	if len(items) != 1 || items[0].Caption != caption {
		t.Fatalf("ListEvidence = %+v, want exactly one item with Caption %q", items, caption)
	}

	// A fresh navigation, same session: reopening the same item's drawer from scratch must show the
	// caption GET /findings/{findingId}/evidence now returns, not anything cached client-side from
	// the paste above.
	var captionAfterReload string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		// The evidence section starts collapsed on every fresh mount (the drawer mounts the annotator
		// with `collapsed`) -- unlike right after a paste, which always reveals it, a plain reload needs
		// the section's heading clicked before .peart-evidence-annotate exists at all.
		chromedp.WaitVisible(evidenceHeadingToggle, chromedp.ByQuery),
		ClickWhenStill(evidenceHeadingToggle),
		chromedp.WaitVisible(".peart-evidence-annotate", chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-annotate"),
		chromedp.WaitVisible(captionFieldSel, chromedp.ByQuery),
		chromedp.Value(captionFieldSel, &captionAfterReload, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (reload and reopen): %v", err)
	}
	if captionAfterReload != caption {
		t.Errorf("caption after reload = %q, want %q", captionAfterReload, caption)
	}
}

// TestEvidencePasteOpensAnnotatorDrawer is task EDITOR-ADJUST's own proof for the one flow point it
// carries: pasting a screenshot opens the markup surface, and that surface is a side drawer over the
// finding rather than a box in the middle of the screen.
//
// It drives the creation form deliberately, not the editor: that is the host that mounts the
// annotator collapsed, and with the markup area inside the collapsed guard the drawer opened and
// vanished in the same frame -- the reported "ela ou não abre, ou abre e some".
func TestEvidencePasteOpensAnnotatorDrawer(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var isDrawer, anchoredRight bool
	var tools []string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(`peart-finding-create .peart-evidence-paste-zone`, chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		// Open, and still open a beat later: the failure this guards against was it opening and being
		// unmounted by the very next render.
		chromedp.WaitVisible(`dialog.peart-evidence-drawer[open] .peart-evidence-canvas`, chromedp.ByQuery),
		chromedp.Sleep(750*time.Millisecond),
		chromedp.Evaluate(`!!document.querySelector("dialog.peart-evidence-drawer[open]")`, &isDrawer),
		// A side panel, not a centred modal: it reaches the right edge and runs the full height.
		chromedp.Evaluate(`(() => {
			const el = document.querySelector("dialog.peart-evidence-drawer[open]");
			if (!el) return false;
			const r = el.getBoundingClientRect();
			return Math.abs(r.right - window.innerWidth) <= 2 && r.height >= window.innerHeight - 2;
		})()`, &anchoredRight),
		chromedp.Evaluate(`Array.from(
			document.querySelectorAll("dialog.peart-evidence-drawer .peart-evidence-toolbar .peart-evidence-tool")
		).map((el) => ["rect", "arrow", "text", "redaction"]
			.find((tool) => el.classList.contains("peart-evidence-tool-" + tool)))
			.filter(Boolean)`, &tools),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !isDrawer {
		t.Error("pasting a screenshot did not leave the annotator open")
	}
	if !anchoredRight {
		t.Error("the annotator is not anchored to the right edge at full height; it must be a side drawer")
	}
	wantTools := []string{"rect", "arrow", "text", "redaction"}
	if len(tools) != len(wantTools) {
		t.Fatalf("toolbar tools = %v, want %v", tools, wantTools)
	}
}

// TestFindingEditorMainColumnContainsItsContent is task EDITOR-ADJUST's own proof for the reported
// overflow: the technique picker's own "Link" button was crossing out of the main column and over the
// side rail. The cause is the one CSS trap this layout keeps setting -- a grid or flex item refuses to
// shrink below its content unless min-width: 0 says it may -- so this measures containment rather
// than any single declaration: nothing the main column renders may extend past its own box.
func TestFindingEditorMainColumnContainsItsContent(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var overflowing []string
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 950),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(`.peart-finding-main textarea[name="technical_description"]`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const main = document.querySelector(".peart-finding-main");
			const bounds = main.getBoundingClientRect();
			return Array.from(main.querySelectorAll("button, select, input, textarea, .peart-finding-techniques"))
				.filter((el) => {
					const r = el.getBoundingClientRect();
					return r.width > 0 && r.right > bounds.right + 1;
				})
				.map((el) => el.className || el.tagName);
		})()`, &overflowing),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if len(overflowing) != 0 {
		t.Errorf("these elements extend past the main column and into the rail: %v", overflowing)
	}
}
