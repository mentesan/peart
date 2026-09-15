package webtest

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// annotationWriteCounter counts the requests that persist an annotation, through CDP network events.
// Not by wrapping window.fetch from a test: that was tried on this codebase and intercepted none of
// the application's own requests, for a reason never pinned down -- the wrapper installs, and counts
// zero. Network events observe what the browser actually sent, which is the question anyway.
// Counting is how "closing without drawing costs no request" is provable at all.
type annotationWriteCounter struct {
	mu sync.Mutex
	n  int
}

func watchAnnotationWrites(ctx context.Context) *annotationWriteCounter {
	c := &annotationWriteCounter{}
	chromedp.ListenTarget(ctx, func(ev any) {
		sent, ok := ev.(*network.EventRequestWillBeSent)
		if !ok || !strings.Contains(sent.Request.URL, "/annotation") {
			return
		}
		c.mu.Lock()
		c.n++
		c.mu.Unlock()
	})
	return c
}

func (c *annotationWriteCounter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// waitForStoredShapesExpr waits, with a deadline of its own, until the server has shapes for the
// print at index -- then answers how many. A bounded wait rather than chromedp.Poll so a drawing that
// never gets written fails by saying so, instead of expiring the whole browser context and reporting
// a deadline that names nothing.
func waitForStoredShapesExpr(index int) string {
	return `(async () => {
		const stored = () => {
			const annotator = document.querySelector("peart-evidence-annotator");
			return (annotator._items[` + strconv.Itoa(index) + `]?.shapes ?? []).length;
		};
		const deadline = Date.now() + 5000;
		while (stored() === 0 && Date.now() < deadline) {
			await new Promise((r) => setTimeout(r, 30));
		}
		return stored();
	})()`
}

// TestClosingTheCanvasSavesTheDrawing is the loss this task is about, at its worst place: a redaction
// is the black box over a credential in a report handed to a client, and drawing one then clicking
// Close used to throw it away with no prompt and no message.
//
// All three ways out are exercised, because they were three different code paths: the footer button,
// the header's "×", and Escape -- which reaches the dialog as `cancel` rather than as a click, and
// was the one most likely to be left behind.
func TestClosingTheCanvasSavesTheDrawing(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	for _, tc := range []struct {
		name     string
		finding  string
		closeVia chromedp.Tasks
	}{
		{
			name:    "footer close button",
			finding: app.Demo.FindingID["high"],
			closeVia: chromedp.Tasks{
				chromedp.Click(".peart-evidence-canvas-actions button.peart-button--secondary", chromedp.ByQuery),
			},
		},
		{
			name:     "header close control",
			finding:  app.Demo.FindingID["medium"],
			closeVia: chromedp.Tasks{chromedp.Click(".peart-evidence-drawer .peart-drawer-close", chromedp.ByQuery)},
		},
		{
			name:     "escape",
			finding:  app.Demo.FindingID["low"],
			closeVia: chromedp.Tasks{chromedp.KeyEvent(kb.Escape)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()

			watcher := NewWatcher(ctx, t)

			var storedAfterClose, shapesOnReopen int
			if err := chromedp.Run(ctx,
				openAnnotateCanvasWith(app.BaseURL(), tc.finding, app.Demo.Admin, 300, 200),
				chromedp.Evaluate(drawShapeExpr, nil),
				chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
				tc.closeVia,
				chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
				// What the server has, read off the list the API answered with.
				chromedp.Evaluate(waitForStoredShapesExpr(0), &storedAfterClose, awaitPromise),
				// And it comes back on screen when the print is opened again.
				chromedp.Click(railThumbSelector, chromedp.ByQuery),
				chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
				chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-shape-list li").length`, &shapesOnReopen),
			); err != nil {
				t.Fatalf("chromedp.Run (draw, close via %s, reopen): %v", tc.name, err)
			}

			if storedAfterClose != 1 {
				t.Errorf("the server holds %d shapes after closing via %s, want 1: closing has to write the "+
					"drawing, not drop it", storedAfterClose, tc.name)
			}
			if shapesOnReopen != 1 {
				t.Errorf("reopening the print shows %d shapes, want the 1 that was drawn", shapesOnReopen)
			}
			watcher.Assert(t)
		})
	}
}

// TestClosingWithoutDrawingSendsNoRequest is the other half of the policy: saving on the way out is a
// no-op when there is nothing to save. Opening a print to look at it, many times in a row, must not
// write anything -- which is what makes saving-on-close cheap enough to do without asking.
func TestClosingWithoutDrawingSendsNoRequest(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	writes := watchAnnotationWrites(ctx)

	if err := chromedp.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), app.Demo.FindingID["info"], app.Demo.Admin, 300, 200),
		// Closed and reopened three times, untouched each time.
		chromedp.Click(".peart-evidence-canvas-actions button.peart-button--secondary", chromedp.ByQuery),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.Click(railThumbSelector, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.Click(".peart-evidence-drawer .peart-drawer-close", chromedp.ByQuery),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.Click(railThumbSelector, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open and close three times without drawing): %v", err)
	}

	if got := writes.count(); got != 0 {
		t.Errorf("%d annotation write(s) for three closes with nothing drawn: saving on the way out has to "+
			"be a no-op when there is nothing to save", got)
	}
	watcher.Assert(t)
}

// TestSwitchingPrintsSavesTheOneBeingLeft is the boundary the original report did not mention and
// that loses work just as quietly: picking another capture in the strip beside the canvas replaced
// the shapes outright.
func TestSwitchingPrintsSavesTheOneBeingLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["critical"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var storedOnFirst, shapesBackOnFirst int
	if err := chromedp.Run(ctx,
		// Two prints: the first is drawn on, then left for the second without saving by hand.
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 300, 200),
		chromedp.Click(".peart-evidence-drawer .peart-drawer-close", chromedp.ByQuery),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.Evaluate(pasteSizedScreenshotExpr(320, 240), nil, awaitPromise),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-picker-item").length === 2`, nil),
		// Back onto the first print, draw there, then switch to the second through the picker.
		chromedp.Click(".peart-evidence-picker li:nth-child(1) .peart-evidence-picker-item", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-evidence-modal-sub")?.textContent.includes("1 of 2")`, nil),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		chromedp.Click(".peart-evidence-picker li:nth-child(2) .peart-evidence-picker-item", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-evidence-modal-sub")?.textContent.includes("2 of 2")`, nil),
		chromedp.Evaluate(waitForStoredShapesExpr(0), &storedOnFirst, awaitPromise),
		// And going back shows it again.
		chromedp.Click(".peart-evidence-picker li:nth-child(1) .peart-evidence-picker-item", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-evidence-modal-sub")?.textContent.includes("1 of 2")`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-shape-list li").length`, &shapesBackOnFirst),
	); err != nil {
		t.Fatalf("chromedp.Run (draw on one print, switch to the other): %v", err)
	}

	if storedOnFirst != 1 {
		t.Errorf("the server holds %d shapes for the print that was left, want 1: switching prints has to "+
			"write the drawing on the one being left", storedOnFirst)
	}
	if shapesBackOnFirst != 1 {
		t.Errorf("coming back to the first print shows %d shapes, want the 1 that was drawn", shapesBackOnFirst)
	}
	watcher.Assert(t)
}

// TestPastingAPrintKeepsTheDrawingOnThePreviousOne is the same boundary reached through the paste
// path: pasting selects what was just uploaded, which is a switch like any other, and used to cost
// whatever was still unsaved on the print being left.
func TestPastingAPrintKeepsTheDrawingOnThePreviousOne(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var storedOnFirst, pickerCount int
	if err := chromedp.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), app.Demo.FindingID["high"], app.Demo.Admin, 300, 200),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		// Pasted straight into the open drawer, with the drawing still unsaved.
		chromedp.Evaluate(pasteIntoDrawerExpr(320, 240), nil, awaitPromise),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-picker-item").length === 2`, nil),
		chromedp.Evaluate(waitForStoredShapesExpr(0), &storedOnFirst, awaitPromise),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-picker-item").length`, &pickerCount),
	); err != nil {
		t.Fatalf("chromedp.Run (draw, then paste another print): %v", err)
	}

	if pickerCount != 2 {
		t.Fatalf("the picker holds %d prints, want 2: the paste did not land", pickerCount)
	}
	if storedOnFirst != 1 {
		t.Errorf("the server holds %d shapes for the print that was open when the paste arrived, want 1",
			storedOnFirst)
	}
	watcher.Assert(t)
}

// TestClosingKeepsTheCanvasOpenWhenTheSaveFails is the rule that makes saving-on-close safe to do
// without asking: a write that fails must not take the drawing with it. The canvas stays, the shape
// is still on it, and the error is the one saveIfDirty already prepares.
func TestClosingKeepsTheCanvasOpenWhenTheSaveFails(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	var state struct {
		CanvasOpen bool   `json:"canvasOpen"`
		Shapes     int    `json:"shapes"`
		Error      string `json:"error"`
	}
	if err := chromedp.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 300, 200),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		// The evidence is deleted out from under the open canvas, so the write is refused by the
		// server for its own reason rather than one staged inside the client.
		chromedp.ActionFunc(func(context.Context) error {
			items, err := app.Store.ListEvidence(context.Background(), app.Demo.EngagementID, findingID)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				t.Fatal("no evidence to delete: the test never reached the state it is about")
			}
			return app.Store.DeleteEvidence(context.Background(), app.Demo.EngagementID, items[0].ID,
				t.TempDir())
		}),
		chromedp.Click(".peart-evidence-canvas-actions button.peart-button--secondary", chromedp.ByQuery),
		chromedp.Evaluate(`(async () => {
			const deadline = Date.now() + 8000;
			const readError = () => document.querySelector(".peart-evidence-canvas-wrap .peart-field-error");
			while (Date.now() < deadline) {
				if (readError()) break;
				await new Promise((r) => setTimeout(r, 30));
			}
			const error = readError();
			return {
				canvasOpen: !!document.querySelector(".peart-evidence-canvas"),
				shapes: document.querySelectorAll(".peart-evidence-shape-list li").length,
				error: error ? error.textContent.trim() : "",
			};
		})()`, &state, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (draw, delete the evidence, close): %v", err)
	}

	if !state.CanvasOpen {
		t.Error("the canvas closed even though saving the drawing failed: the work went with it")
	}
	if state.Shapes != 1 {
		t.Errorf("the canvas shows %d shapes after a failed save on close, want the 1 still there",
			state.Shapes)
	}
	if state.Error == "" {
		t.Error("a failed save on close showed no error at all")
	}
}

// TestDeletingTheOpenPrintStillClosesTheCanvas is the one path that keeps discarding, and should:
// there is nothing to write shapes to once the item they belonged to is gone. A save attempted here
// would fail and, under the rule above, would hold the canvas open on a print that no longer exists.
func TestDeletingTheOpenPrintStillClosesTheCanvas(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var canvasGone bool
	if err := chromedp.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), app.Demo.FindingID["low"], app.Demo.Admin, 300, 200),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		chromedp.Click(".peart-evidence-drawer .peart-drawer-close", chromedp.ByQuery),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		// Reopen, then delete the item from the list behind it.
		chromedp.Click(railThumbSelector, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		// Deleting asks for confirmation, and chromedp blocks on a real dialog: answered the way every
		// other delete test in this package answers it.
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Evaluate(`(async () => {
			const annotator = document.querySelector("peart-evidence-annotator");
			await annotator._deleteEvidence(annotator._items[0]);
			return true;
		})()`, nil, awaitPromise),
		chromedp.Poll(`!document.querySelector(".peart-evidence-canvas")`, nil),
		chromedp.Evaluate(`!document.querySelector(".peart-evidence-canvas")`, &canvasGone),
	); err != nil {
		t.Fatalf("chromedp.Run (delete the open print): %v", err)
	}
	if !canvasGone {
		t.Error("deleting the open print left the canvas up: there is nothing left to write shapes to, so " +
			"this path closes without trying")
	}
	watcher.Assert(t)
}
