// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/browserrun"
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

// storedShapes waits until the server has shapes for the print at index, then reads how many into
// out. The wait is the package's own rather than a deadline inside the page, so a drawing that never
// gets written fails saying what it was waiting for and how many shapes it last saw, instead of
// expiring the whole browser context and reporting a deadline that names nothing.
//
// One action for both halves, so the three call sites stay one line each and, more to the point, so
// the count the assertions compare is still read: a wait that only says "it happened" would have
// taken the number with it.
func storedShapes(index int, out *int) chromedp.Action {
	read := `(() => {
		const annotator = document.querySelector("peart-evidence-annotator");
		return (annotator._items[` + strconv.Itoa(index) + `]?.shapes ?? []).length;
	})()`
	return chromedp.Tasks{
		WaitFor(fmt.Sprintf("the server to hold shapes for the print at index %d", index), `(() => {
			const shapes = `+read+`;
			return {done: shapes > 0, seen: {shapes: shapes}};
		})()`),
		chromedp.Evaluate(read, out),
	}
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
				ClickWhenStill(".peart-evidence-canvas-actions button.peart-button--secondary"),
			},
		},
		{
			name:     "header close control",
			finding:  app.Demo.FindingID["medium"],
			closeVia: chromedp.Tasks{ClickWhenStill(".peart-evidence-drawer .peart-drawer-close")},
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
			if err := browserrun.Run(ctx,
				openAnnotateCanvasWith(app.BaseURL(), tc.finding, app.Demo.Admin, 300, 200),
				chromedp.Evaluate(drawShapeExpr, nil),
				chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
				tc.closeVia,
				chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
				// What the server has, read off the list the API answered with.
				storedShapes(0, &storedAfterClose),
				// And it comes back on screen when the print is opened again.
				ClickWhenStill(railThumbSelector),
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

	if err := browserrun.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), app.Demo.FindingID["info"], app.Demo.Admin, 300, 200),
		// Closed and reopened three times, untouched each time.
		ClickWhenStill(".peart-evidence-canvas-actions button.peart-button--secondary"),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		ClickWhenStill(railThumbSelector),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-drawer .peart-drawer-close"),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		ClickWhenStill(railThumbSelector),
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
	if err := browserrun.Run(ctx,
		// Two prints: the first is drawn on, then left for the second without saving by hand.
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 300, 200),
		ClickWhenStill(".peart-evidence-drawer .peart-drawer-close"),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		pasteSizedScreenshot(320, 240),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-picker-item").length === 2`, nil),
		// Back onto the first print, draw there, then switch to the second through the picker.
		ClickWhenStill(".peart-evidence-picker li:nth-child(1) .peart-evidence-picker-item"),
		chromedp.Poll(`document.querySelector(".peart-evidence-modal-sub")?.textContent.includes("1 of 2")`, nil),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-picker li:nth-child(2) .peart-evidence-picker-item"),
		chromedp.Poll(`document.querySelector(".peart-evidence-modal-sub")?.textContent.includes("2 of 2")`, nil),
		storedShapes(0, &storedOnFirst),
		// And going back shows it again.
		ClickWhenStill(".peart-evidence-picker li:nth-child(1) .peart-evidence-picker-item"),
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
	var pasted string
	if err := browserrun.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), app.Demo.FindingID["high"], app.Demo.Admin, 300, 200),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		// Pasted straight into the open drawer, with the drawing still unsaved.
		pasteIntoDrawer(320, 240, &pasted),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-picker-item").length === 2`, nil),
		storedShapes(0, &storedOnFirst),
		chromedp.Evaluate(`document.querySelectorAll(".peart-evidence-picker-item").length`, &pickerCount),
	); err != nil {
		t.Fatalf("chromedp.Run (draw, then paste another print): %v", err)
	}
	if pasted != "attached" {
		t.Fatalf("the paste into the open drawer: %s", pasted)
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
	if err := browserrun.Run(ctx,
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
		ClickWhenStill(".peart-evidence-canvas-actions button.peart-button--secondary"),
		WaitFor("the refused save to put its error on the canvas", `(() => {
			const error = document.querySelector(".peart-evidence-canvas-wrap .peart-field-error");
			return {
				done: !!error,
				seen: {
					canvasOpen: !!document.querySelector(".peart-evidence-canvas"),
					shapes: document.querySelectorAll(".peart-evidence-shape-list li").length,
				},
			};
		})()`),
		chromedp.Evaluate(`(() => {
			const error = document.querySelector(".peart-evidence-canvas-wrap .peart-field-error");
			return {
				canvasOpen: !!document.querySelector(".peart-evidence-canvas"),
				shapes: document.querySelectorAll(".peart-evidence-shape-list li").length,
				error: error ? error.textContent.trim() : "",
			};
		})()`, &state),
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
	if err := browserrun.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), app.Demo.FindingID["low"], app.Demo.Admin, 300, 200),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-drawer .peart-drawer-close"),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		// Reopen, then delete the item from the list behind it.
		ClickWhenStill(railThumbSelector),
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
