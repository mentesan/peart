package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var shapeListText, dirtyAfterSave string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(".peart-evidence-annotate", chromedp.ByQuery),
		chromedp.Click(".peart-evidence-annotate", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-evidence-tool-redaction", chromedp.ByQuery),
		chromedp.Click(".peart-evidence-tool-redaction", chromedp.ByQuery),
		// 100 is the synthetic test image's own exact width (pasteScreenshotExpr): canvas.width > 0
		// is not enough to wait on, since an unset <canvas> defaults to 300, already > 0, well
		// before the fetched image has actually decoded and _redrawCanvas has resized it for real.
		chromedp.Poll(`document.querySelector(".peart-evidence-canvas")?.width === 100`, nil),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		chromedp.Text(".peart-evidence-shape-list", &shapeListText, chromedp.ByQuery),
		chromedp.Click(".peart-evidence-save", chromedp.ByQuery),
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

// TestEvidenceAnnotatorDeleteOverBrowser is this task's own required proof: DELETE /evidence/{id}
// existed, tested, since task 8.10's own upload/annotate work, with no button anywhere calling it.
func TestEvidenceAnnotatorDeleteOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(".peart-evidence-delete", chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Click(".peart-evidence-delete", chromedp.ByQuery),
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var shapeCountAfterTwoShapes, shapeCountAfterOneUndo, shapeCountAfterTwoUndos int
	var undoDisabledAfterExhausted bool
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(".peart-evidence-annotate", chromedp.ByQuery),
		chromedp.Click(".peart-evidence-annotate", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-evidence-canvas")?.width === 100`, nil),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-shape-list li").length === 2`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-shape-list li").length`, &shapeCountAfterTwoShapes),

		chromedp.Click(".peart-evidence-undo", chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-shape-list li").length === 1`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-shape-list li").length`, &shapeCountAfterOneUndo),

		chromedp.Click(".peart-evidence-undo", chromedp.ByQuery),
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var shapeCountAfterReload int
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(".peart-evidence-annotate", chromedp.ByQuery),
		chromedp.Click(".peart-evidence-annotate", chromedp.ByQuery),
		// 100 is the synthetic test image's own exact width (pasteScreenshotExpr): canvas.width > 0
		// is not enough to wait on, since an unset <canvas> defaults to 300, already > 0, well
		// before the image has actually loaded and _redrawCanvas has resized it for real.
		chromedp.Poll(`document.querySelector(".peart-evidence-canvas")?.width === 100`, nil),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		chromedp.Click(".peart-evidence-save", chromedp.ByQuery),
		chromedp.Evaluate(waitForDirtyIndicatorExpr("All saved"), nil,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }),

		// A fresh navigation: the annotator has to load this from the API, not from any state kept
		// in memory across the reload.
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-evidence-annotate", chromedp.ByQuery),
		chromedp.Click(".peart-evidence-annotate", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-shape-list li").length`, &shapeCountAfterReload),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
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

// TestEvidenceHideShowToggle is task 16.6's own required proof for "pode haver opção de
// escondê-los": evidence is visible the moment the component mounts (no gate to open it), and the
// hide toggle removes the paste zone and item list from the page without navigating away, with a
// show toggle bringing them straight back.
func TestEvidenceHideShowToggle(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["info"]

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		// Visible immediately, with no prior click: this is the default this task exists to add.
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Click(".peart-evidence-toggle-hidden", chromedp.ByQuery),
		chromedp.WaitNotPresent(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Click(".peart-evidence-toggle-hidden", chromedp.ByQuery),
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var defaultClass, afterToggleClass string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-item").length === 2`, nil),
		chromedp.WaitVisible(".peart-evidence-toggle-layout", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-evidence-list").className`, &defaultClass),
		chromedp.Click(".peart-evidence-toggle-layout", chromedp.ByQuery),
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
// already attached, its thumbnail must render as part of the item list itself -- on the finding's
// own edit page, and in the findings table's read-only "Expand" preview -- with no click on
// "Annotate" needed to see it. A fresh engagement, so the expand preview shows exactly the one
// finding this test set up, not app.Demo's own five.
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+finding.ID),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		// Back to the item list, the same way a user closes the canvas without saving an annotation.
		chromedp.Click(".peart-evidence-canvas-actions button.peart-button--secondary", chromedp.ByQuery),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		// No click on .peart-evidence-annotate anywhere above this line: the thumbnail must already
		// be part of the list render itself.
		chromedp.WaitVisible(".peart-evidence-thumb", chromedp.ByQuery),

		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagement.ID),
		chromedp.WaitVisible(".peart-findings-toggle-expand", chromedp.ByQuery),
		chromedp.Click(".peart-findings-toggle-expand", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-evidence-thumb", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	// 30s, not this file's usual 20s: paste, two zoom clicks (each waited on individually) and a
	// mouse-drag draw is more round trips than most tests here, so it is the first to run out of
	// margin under load.
	ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var zoomLabel string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteScreenshotExpr, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.Click(".peart-evidence-zoom-in", chromedp.ByQuery),
		// Waits for Lit's own re-render between the two clicks: under enough system load, a second
		// click fired immediately after the first can land before _zoom's new value has flushed to
		// the DOM, silently dropping one of the two steps (150% instead of 200%).
		chromedp.Poll(`document.querySelector(".peart-evidence-zoom-level")?.textContent === "150%"`, nil),
		chromedp.Click(".peart-evidence-zoom-in", chromedp.ByQuery),
		chromedp.Text(".peart-evidence-zoom-level", &zoomLabel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (zoom in): %v", err)
	}
	if zoomLabel != "200%" {
		t.Fatalf("zoom level after two zoom-in clicks = %q, want 200%%", zoomLabel)
	}

	var shapeCountBefore, shapeCountAfter int
	var rect struct{ X, Y, W, H float64 }
	if err := chromedp.Run(ctx,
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
	if err := chromedp.Run(ctx,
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
