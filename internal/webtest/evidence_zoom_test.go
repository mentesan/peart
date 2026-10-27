// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// pasteSizedScreenshotExpr is pasteScreenshotExpr with the synthesized image's own dimensions under
// the test's control. Zoom behaviour is entirely about how the image's size compares to the viewport
// it scrolls in, so a fixed 100x100 (what pasteScreenshotExpr produces) can only ever exercise the
// "fits comfortably" half of it.
func pasteSizedScreenshotExpr(width, height int) string {
	return fmt.Sprintf(`(async () => {
  const source = document.createElement("canvas");
  source.width = %d;
  source.height = %d;
  const sctx = source.getContext("2d");
  sctx.fillStyle = "#336699";
  sctx.fillRect(0, 0, source.width, source.height);
  // A marker in the top-left corner, so a test that claims to have clicked the corner of the image
  // is looking at a corner that is actually distinguishable in the bitmap.
  sctx.fillStyle = "#ffcc00";
  sctx.fillRect(0, 0, 20, 20);
  const blob = await new Promise((resolve) => source.toBlob(resolve, "image/png"));
  const file = new File([blob], "screenshot.png", { type: "image/png" });
  const dt = new DataTransfer();
  dt.items.add(file);
  const zone = document.querySelector(".peart-evidence-paste-zone");
  zone.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));

})()`, width, height)
}

// pasteSizedScreenshot is pasteScreenshot for an image of a given size: the dispatch, then the
// package's own wait for the item it should produce.
func pasteSizedScreenshot(width, height int) chromedp.Action {
	return chromedp.Tasks{
		chromedp.Evaluate(pasteSizedScreenshotExpr(width, height), nil, awaitPromise),
		anEvidenceItemAppeared(),
	}
}

// setZoomExpr clicks the zoom buttons until the level reads want, rather than reaching into _zoom:
// the buttons are the only way a pentester changes it, and going through them also exercises
// _stepZoom's own centre anchoring on every step the way real use does.
// The loop is bounded by how many clicks the control could possibly need, never by a clock. This is
// the one site in the sweep that was not a wait at all: it drives the buttons, and a wall-clock
// budget there means a loaded machine stops clicking halfway and reports the level it got to. The
// step count is a property of the component (far more than the number of zoom stops between the
// extremes), and each step waits for the element's own render rather than for a fixed pause, so
// neither half of it scales with load (task THE-WAITS-OUTLIVE-THE-LOAD-EVERYWHERE).
func setZoomExpr(want int) string {
	return fmt.Sprintf(`(async () => {
		const level = () => parseInt(document.querySelector(".peart-evidence-zoom-level").textContent, 10);
		const host = document.querySelector("peart-evidence-annotator");
		for (let step = 0; step < 32 && level() !== %d; step++) {
			const button = level() < %d
				? document.querySelector(".peart-evidence-zoom-in")
				: document.querySelector(".peart-evidence-zoom-out");
			if (!button || button.disabled) break;
			button.click();
			if (host && host.updateComplete) {
				await host.updateComplete;
			} else {
				await new Promise((r) => requestAnimationFrame(r));
			}
		}
		return level();
	})()`, want, want)
}

// viewportMetricsExpr reads, in one go, everything the zoom assertions are about: how much there is
// to scroll, how much is on screen, and where the canvas's own box sits relative to the viewport's
// content box. leftGap is the discriminator between centring that stops at the overflow point and
// centring that does not -- a negative leftGap is content pushed to where no scrollbar reaches.
const viewportMetricsExpr = `(() => {
	const viewport = document.querySelector(".peart-evidence-canvas-viewport");
	const canvas = document.querySelector(".peart-evidence-canvas");
	const v = viewport.getBoundingClientRect();
	const c = canvas.getBoundingClientRect();
	const style = getComputedStyle(viewport);
	const padLeft = parseFloat(style.paddingLeft) || 0;
	const padRight = parseFloat(style.paddingRight) || 0;
	return {
		scrollWidth: viewport.scrollWidth,
		clientWidth: viewport.clientWidth,
		scrollHeight: viewport.scrollHeight,
		clientHeight: viewport.clientHeight,
		scrollLeft: viewport.scrollLeft,
		scrollTop: viewport.scrollTop,
		canvasWidth: c.width,
		canvasHeight: c.height,
		// Both measured with the viewport scrolled wherever it currently is, so leftGap < 0 means the
		// image starts outside the scrollable origin, not merely that the view is scrolled right.
		leftGap: (c.left - (v.left + padLeft)) + viewport.scrollLeft,
		rightGap: ((v.right - padRight) - c.right) - (viewport.scrollWidth - viewport.clientWidth - viewport.scrollLeft),
		transform: getComputedStyle(canvas).transform,
	};
})()`

// viewportMetrics is what viewportMetricsExpr returns.
type viewportMetrics struct {
	ScrollWidth  float64 `json:"scrollWidth"`
	ClientWidth  float64 `json:"clientWidth"`
	ScrollHeight float64 `json:"scrollHeight"`
	ClientHeight float64 `json:"clientHeight"`
	ScrollLeft   float64 `json:"scrollLeft"`
	ScrollTop    float64 `json:"scrollTop"`
	CanvasWidth  float64 `json:"canvasWidth"`
	CanvasHeight float64 `json:"canvasHeight"`
	LeftGap      float64 `json:"leftGap"`
	RightGap     float64 `json:"rightGap"`
	Transform    string  `json:"transform"`
}

// openAnnotateCanvasWith pastes one screenshot of the given size and leaves the annotate canvas open
// on it, which is where every test in this file starts.
func openAnnotateCanvasWith(baseURL, findingID string, admin DemoUser, width, height int) chromedp.Tasks {
	return chromedp.Tasks{
		LoginAs(baseURL, admin),
		chromedp.Navigate(baseURL + "/finding.html?id=" + findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		pasteSizedScreenshot(width, height),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-evidence-canvas").width === `+fmt.Sprint(width), nil),
	}
}

// TestAnnotateCanvasZoomScrollsToEveryEdge is the report this task came from: at 150% and 200% a
// scrollbar appeared and reached nothing. The zoom was a transform, which paints outside the layout
// box without enlarging it, so the viewport's scrollable area never grew and everything past the
// original box was unreachable.
//
// The assertions are about that mechanism directly: the scrollable width has to exceed what is on
// screen by roughly the amount the image grew, scrolling fully right has to bring the image's right
// edge into view, and at scroll origin the image's left edge has to be at the viewport's own left
// edge -- a negative gap there is content no scrollbar can reach, which is the same bug arriving by
// a different route (centring that does not stop at the overflow point).
func TestAnnotateCanvasZoomScrollsToEveryEdge(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Wide enough that 150% still overflows the drawer's own canvas column. It was 600 while the
	// annotator drawer was 49rem; once the drawer took the finding editor's width the same image fit
	// at 150% with room to spare and the test had nothing left to scroll -- caught by its own premise
	// assertion below rather than by passing quietly, which is what that assertion is for.
	const naturalWidth = 1200
	if err := browserrun.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, naturalWidth, 400),
	); err != nil {
		t.Fatalf("chromedp.Run (paste a %dpx-wide screenshot): %v", naturalWidth, err)
	}

	for _, zoom := range []int{150, 200} {
		t.Run(fmt.Sprintf("%d%%", zoom), func(t *testing.T) {
			var level int
			var atOrigin, atFarRight viewportMetrics
			if err := browserrun.Run(ctx,
				chromedp.Evaluate(setZoomExpr(zoom), &level, awaitPromise),
				chromedp.Evaluate(`document.querySelector(".peart-evidence-canvas-viewport").scrollLeft = 0`, nil),
				chromedp.Evaluate(viewportMetricsExpr, &atOrigin),
			); err != nil {
				t.Fatalf("chromedp.Run (zoom to %d%% and read the origin): %v", zoom, err)
			}
			if level != zoom {
				t.Fatalf("zoom level reads %d%%, want %d%% -- the test never reached the state it is about", level, zoom)
			}

			wantCanvasWidth := float64(naturalWidth) * float64(zoom) / 100
			if math.Abs(atOrigin.CanvasWidth-wantCanvasWidth) > 2 {
				t.Errorf("canvas box is %.0fpx wide at %d%%, want ~%.0fpx -- the level is not reaching the layout box",
					atOrigin.CanvasWidth, zoom, wantCanvasWidth)
			}
			if atOrigin.Transform != "none" {
				t.Errorf("canvas transform at %d%% = %q, want none -- a transform does not enlarge the layout box",
					zoom, atOrigin.Transform)
			}
			if atOrigin.ScrollWidth <= atOrigin.ClientWidth {
				t.Fatalf("scrollWidth %.0f does not exceed clientWidth %.0f at %d%%: the viewport gained no scrollable "+
					"area at all, so there is nothing for a scrollbar to reach",
					atOrigin.ScrollWidth, atOrigin.ClientWidth, zoom)
			}
			if atOrigin.LeftGap < -1 {
				t.Errorf("image starts %.0fpx left of the scroll origin at %d%%: that strip cannot be scrolled to",
					-atOrigin.LeftGap, zoom)
			}

			// Scrolled fully right, the image's right edge must have come into view.
			if err := browserrun.Run(ctx,
				chromedp.Evaluate(`(() => {
					const v = document.querySelector(".peart-evidence-canvas-viewport");
					v.scrollLeft = v.scrollWidth;
				})()`, nil),
				chromedp.Evaluate(viewportMetricsExpr, &atFarRight),
			); err != nil {
				t.Fatalf("chromedp.Run (scroll fully right at %d%%): %v", zoom, err)
			}
			if atFarRight.RightGap < -1 {
				t.Errorf("image still extends %.0fpx past the right edge with the viewport scrolled fully right at %d%%",
					-atFarRight.RightGap, zoom)
			}
		})
	}
	watcher.Assert(t)
}

// TestAnnotateCanvasZoomedOutStaysCentred is the other half of the same report: below 100% the image
// hugged the left and left all the slack on the right. It has to sit in the middle instead -- and
// still be the smaller box, which is what separates "centred" from "stretched to fill".
func TestAnnotateCanvasZoomedOutStaysCentred(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const naturalWidth = 240
	if err := browserrun.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, naturalWidth, 180),
	); err != nil {
		t.Fatalf("chromedp.Run (paste a %dpx-wide screenshot): %v", naturalWidth, err)
	}

	for _, zoom := range []int{50, 75} {
		t.Run(fmt.Sprintf("%d%%", zoom), func(t *testing.T) {
			var level int
			var m viewportMetrics
			if err := browserrun.Run(ctx,
				chromedp.Evaluate(setZoomExpr(zoom), &level, awaitPromise),
				chromedp.Evaluate(viewportMetricsExpr, &m),
			); err != nil {
				t.Fatalf("chromedp.Run (zoom to %d%%): %v", zoom, err)
			}
			if level != zoom {
				t.Fatalf("zoom level reads %d%%, want %d%%", level, zoom)
			}
			if m.CanvasWidth >= m.ClientWidth {
				t.Fatalf("canvas is %.0fpx wide in a %.0fpx viewport at %d%%: it does not fit with room to spare, so "+
					"there is no centring to assert", m.CanvasWidth, m.ClientWidth, zoom)
			}
			if math.Abs(m.LeftGap-m.RightGap) > 2 {
				t.Errorf("gaps around the image at %d%% are %.0fpx left and %.0fpx right, want them equal -- the image "+
					"is pinned to one side with the dead space all on the other",
					zoom, m.LeftGap, m.RightGap)
			}
		})
	}
	watcher.Assert(t)
}

// TestAnnotateCanvasZoomKeepsTheCentre covers "o zoom mostra centralizado": stepping a level must
// keep whatever was in the middle of the viewport in the middle, rather than leaving the raw scroll
// offset where it was while the image grows out from under it.
func TestAnnotateCanvasZoomKeepsTheCentre(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 600, 400),
	); err != nil {
		t.Fatalf("chromedp.Run (paste a wide screenshot): %v", err)
	}

	// centreFractionExpr is the position being preserved, expressed the only way that survives the
	// scrollable size changing underneath it: as a fraction of the whole, not a pixel offset.
	const centreFractionExpr = `(() => {
		const v = document.querySelector(".peart-evidence-canvas-viewport");
		return (v.scrollLeft + v.clientWidth / 2) / Math.max(v.scrollWidth, 1);
	})()`

	var level int
	var before, after float64
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(setZoomExpr(150), &level, awaitPromise),
		// Somewhere clearly off-centre, so "preserved" cannot be satisfied by accident by a viewport
		// that happens to be sitting at its default position.
		chromedp.Evaluate(`(() => {
			const v = document.querySelector(".peart-evidence-canvas-viewport");
			v.scrollLeft = (v.scrollWidth - v.clientWidth) * 0.8;
		})()`, nil),
		chromedp.Evaluate(centreFractionExpr, &before),
	); err != nil {
		t.Fatalf("chromedp.Run (zoom to 150%% and scroll off-centre): %v", err)
	}
	if level != 150 {
		t.Fatalf("zoom level reads %d%%, want 150%%", level)
	}

	if err := browserrun.Run(ctx,
		chromedp.Evaluate(setZoomExpr(200), &level, awaitPromise),
		chromedp.Evaluate(centreFractionExpr, &after),
	); err != nil {
		t.Fatalf("chromedp.Run (step to 200%%): %v", err)
	}
	if level != 200 {
		t.Fatalf("zoom level reads %d%%, want 200%%", level)
	}
	if math.Abs(after-before) > 0.05 {
		t.Errorf("centre of the viewport moved from %.3f to %.3f of the image when stepping 150%%->200%%, want it held "+
			"within 0.05 -- the image slid out from under whatever was being looked at", before, after)
	}
	watcher.Assert(t)
}

// TestAnnotateCanvasDrawingLandsAtTheSameImagePixelAtEveryZoom is the assertion that stops the zoom
// from being a cosmetic change: _canvasPoint maps a click to natural image pixels by dividing the
// canvas's pixel dimensions by its displayed box, so a drag starting at the top-left corner of the
// image must produce a shape at roughly (0, 0) whether the image is displayed at half size or double
// -- a mapping that silently multiplied by the zoom would put it at a different pixel each time.
func TestAnnotateCanvasDrawingLandsAtTheSameImagePixelAtEveryZoom(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["critical"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 400, 300),
	); err != nil {
		t.Fatalf("chromedp.Run (paste a screenshot): %v", err)
	}

	// dragFromTopLeftExpr starts the drag one displayed pixel inside the image's own top-left corner
	// and ends well inside it, so the shape is comfortably above _onCanvasMouseUp's 2px floor at
	// every zoom, and returns the shape the component actually recorded, in natural image pixels.
	const dragFromTopLeftExpr = `(() => {
		const canvas = document.querySelector(".peart-evidence-canvas");
		const rect = canvas.getBoundingClientRect();
		const fire = (type, x, y) => canvas.dispatchEvent(
			new MouseEvent(type, { clientX: x, clientY: y, bubbles: true, cancelable: true }));
		fire("mousedown", rect.left + 1, rect.top + 1);
		fire("mousemove", rect.left + rect.width * 0.5, rect.top + rect.height * 0.5);
		fire("mouseup", rect.left + rect.width * 0.5, rect.top + rect.height * 0.5);
		const shapes = document.querySelector("peart-evidence-annotator")._shapes;
		return shapes[shapes.length - 1] ?? null;
	})()`

	for _, zoom := range []int{50, 200} {
		t.Run(fmt.Sprintf("%d%%", zoom), func(t *testing.T) {
			var level int
			var shape struct {
				X      float64 `json:"x"`
				Y      float64 `json:"y"`
				Width  float64 `json:"width"`
				Height float64 `json:"height"`
			}
			if err := browserrun.Run(ctx,
				chromedp.Evaluate(setZoomExpr(zoom), &level, awaitPromise),
				chromedp.Evaluate(`document.querySelector(".peart-evidence-canvas-viewport").scrollLeft = 0`, nil),
				chromedp.Evaluate(`document.querySelector(".peart-evidence-canvas-viewport").scrollTop = 0`, nil),
				chromedp.Evaluate(dragFromTopLeftExpr, &shape),
			); err != nil {
				t.Fatalf("chromedp.Run (draw from the corner at %d%%): %v", zoom, err)
			}
			if level != zoom {
				t.Fatalf("zoom level reads %d%%, want %d%%", level, zoom)
			}
			// One displayed pixel in is 2 natural pixels at 50% and half a natural pixel at 200%, so
			// a few pixels of tolerance covers the whole range without admitting a scaled mapping,
			// which would land at 0.5x or 2x of the image's own half-width instead.
			if shape.X > 6 || shape.Y > 6 {
				t.Errorf("drag from the image's top-left corner at %d%% recorded a shape at (%.1f, %.1f) in image "+
					"pixels, want both near 0 -- the click-to-image mapping is off by the zoom",
					zoom, shape.X, shape.Y)
			}
			// A band, not a floor: a mapping that multiplies by the zoom is the identity at 200% and
			// would satisfy any lower bound there while still being wrong. Half the image is 200x150,
			// and the two wrong answers a scaled mapping gives (100x75 at 50%, 400x300 at 200%) are
			// nowhere near it.
			if math.Abs(shape.Width-200) > 12 || math.Abs(shape.Height-150) > 12 {
				t.Errorf("shape drawn from the corner to the middle of the image at %d%% is %.0fx%.0f in image "+
					"pixels, want ~200x150 (half of a 400x300 image) -- the click-to-image mapping is scaled by "+
					"the zoom instead of by the displayed box", zoom, shape.Width, shape.Height)
			}
		})
	}
	watcher.Assert(t)
}

// TestAnnotateCanvasSwitchingEvidenceResetsZoomAndScroll covers the state the canvas carries between
// two images: _selectEvidence already returns the level to 100%, and the scroll offset has to come
// back with it, or the next screenshot opens part-way down for no reason the pentester can see.
func TestAnnotateCanvasSwitchingEvidenceResetsZoomAndScroll(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["info"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 600, 500),
		// A second screenshot, pasted into the same finding: pasting auto-selects it, so the first one
		// is reached again through the picker below.
		pasteSizedScreenshot(500, 400),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-picker-item").length === 2`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (two screenshots of different sizes): %v", err)
	}

	var level int
	var scrolled viewportMetrics
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(setZoomExpr(200), &level, awaitPromise),
		chromedp.Evaluate(`(() => {
			const v = document.querySelector(".peart-evidence-canvas-viewport");
			v.scrollTop = v.scrollHeight;
			v.scrollLeft = v.scrollWidth;
		})()`, nil),
		chromedp.Evaluate(viewportMetricsExpr, &scrolled),
	); err != nil {
		t.Fatalf("chromedp.Run (zoom in and scroll away from the origin): %v", err)
	}
	if level != 200 {
		t.Fatalf("zoom level reads %d%%, want 200%%", level)
	}
	if scrolled.ScrollTop <= 0 && scrolled.ScrollLeft <= 0 {
		t.Fatalf("viewport is still at the origin (%.0f, %.0f) after scrolling away: the test never reached the state "+
			"it is about", scrolled.ScrollLeft, scrolled.ScrollTop)
	}

	var levelAfter int
	var afterSwitch viewportMetrics
	if err := browserrun.Run(ctx,
		ClickWhenStill(".peart-evidence-picker li:nth-child(1) .peart-evidence-picker-item"),
		chromedp.Poll(`document.querySelector(".peart-evidence-canvas").width === 600`, nil),
		chromedp.Evaluate(`parseInt(document.querySelector(".peart-evidence-zoom-level").textContent, 10)`, &levelAfter),
		chromedp.Evaluate(viewportMetricsExpr, &afterSwitch),
	); err != nil {
		t.Fatalf("chromedp.Run (switch to the other evidence): %v", err)
	}
	if levelAfter != 100 {
		t.Errorf("zoom level after switching evidence = %d%%, want 100%%", levelAfter)
	}
	if afterSwitch.ScrollTop != 0 || afterSwitch.ScrollLeft != 0 {
		t.Errorf("viewport after switching evidence is scrolled to (%.0f, %.0f), want the origin -- the previous "+
			"image's offset survived the switch", afterSwitch.ScrollLeft, afterSwitch.ScrollTop)
	}
	if math.Abs(afterSwitch.CanvasWidth-600) > 2 {
		t.Errorf("canvas box after switching evidence is %.0fpx wide, want ~600px (the new image at 100%%) -- the "+
			"previous image's displayed width survived the switch", afterSwitch.CanvasWidth)
	}
	watcher.Assert(t)
}

// drawerLayoutExpr reads the annotate drawer's own geometry in one go: how wide the dialog is beside
// the finding editor's drawer, how much height the canvas viewport actually got, and which boxes in
// the chain are scrolling. Measured against the browser's own viewport, so the assertions can say
// "more than 65% of the screen" without knowing what screen the test runs on.
const drawerLayoutExpr = `(() => {
	const dialog = document.querySelector("dialog.peart-evidence-drawer");
	const split = document.querySelector(".peart-evidence-annotate-split");
	const wrap = document.querySelector(".peart-evidence-canvas-wrap");
	const viewport = document.querySelector(".peart-evidence-canvas-viewport");
	const picker = document.querySelector(".peart-evidence-picker");
	const toolbar = document.querySelector(".peart-evidence-toolbar");
	const actions = document.querySelector(".peart-evidence-canvas-actions");
	const findingDrawer = document.querySelector(".peart-drawer--finding");
	const scrolls = (el) => {
		const overflow = getComputedStyle(el).overflowY;
		return (overflow === "auto" || overflow === "scroll") && el.scrollHeight > el.clientHeight + 1;
	};
	const dialogBox = dialog.getBoundingClientRect();
	const toolbarBox = toolbar.getBoundingClientRect();
	const actionsBox = actions.getBoundingClientRect();
	// How much height is actually left for the image: the canvas column minus the furniture that
	// keeps its natural size around it -- the toolbar above, the shape list, caption and actions
	// below -- margins included, since those take room too.
	const outer = (el) => {
		const style = getComputedStyle(el);
		return el.getBoundingClientRect().height +
			(parseFloat(style.marginTop) || 0) + (parseFloat(style.marginBottom) || 0);
	};
	const viewportStyle = getComputedStyle(viewport);
	const viewportMargins = (parseFloat(viewportStyle.marginTop) || 0) +
		(parseFloat(viewportStyle.marginBottom) || 0);
	let furniture = 0;
	for (const child of wrap.children) {
		if (child !== viewport) furniture += outer(child);
	}
	const wrapStyle = getComputedStyle(wrap);
	const wrapInner = wrap.getBoundingClientRect().height -
		(parseFloat(wrapStyle.paddingTop) || 0) - (parseFloat(wrapStyle.paddingBottom) || 0);

	return {
		dialogWidth: dialogBox.width,
		findingDrawerWidth: findingDrawer ? findingDrawer.getBoundingClientRect().width : 0,
		innerHeight: window.innerHeight,
		dialogHeight: dialogBox.height,
		viewportHeight: viewport.clientHeight,
		availableHeight: wrapInner - furniture - viewportMargins,
		viewportScrollHeight: viewport.scrollHeight,
		pickerWidth: picker.getBoundingClientRect().width,
		// Which boxes in the chain actually scroll vertically: exactly one of them should.
		splitScrolls: scrolls(split),
		wrapScrolls: scrolls(wrap),
		viewportScrolls: scrolls(viewport),
		// The toolbar above and the actions below have to stay inside the dialog without the dialog
		// itself scrolling: a tall capture must not push them out of the bottom.
		toolbarInside: toolbarBox.top >= dialogBox.top - 1 && toolbarBox.bottom <= dialogBox.bottom + 1,
		actionsInside: actionsBox.top >= dialogBox.top - 1 && actionsBox.bottom <= dialogBox.bottom + 1,
	};
})()`

// drawerLayout is what drawerLayoutExpr returns.
type drawerLayout struct {
	DialogWidth          float64 `json:"dialogWidth"`
	FindingDrawerWidth   float64 `json:"findingDrawerWidth"`
	InnerHeight          float64 `json:"innerHeight"`
	DialogHeight         float64 `json:"dialogHeight"`
	ViewportHeight       float64 `json:"viewportHeight"`
	AvailableHeight      float64 `json:"availableHeight"`
	ViewportScrollHeight float64 `json:"viewportScrollHeight"`
	PickerWidth          float64 `json:"pickerWidth"`
	SplitScrolls         bool    `json:"splitScrolls"`
	WrapScrolls          bool    `json:"wrapScrolls"`
	ViewportScrolls      bool    `json:"viewportScrolls"`
	ToolbarInside        bool    `json:"toolbarInside"`
	ActionsInside        bool    `json:"actionsInside"`
}

// TestAnnotateDrawerFillsItsHeightForATallCapture is the report this change came from: a full-page
// capture did not fit. The drawer is full height, but the canvas viewport was capped at 65vh
// regardless, so most of the drawer was empty while the image was squeezed into two thirds of the
// screen -- and the cap was a share of the browser window, which the drawer's own height had nothing
// to do with.
//
// The capture is deliberately far taller than any viewport, so "the image fits" is never the reason
// an assertion passes.
func TestAnnotateDrawerFillsItsHeightForATallCapture(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// A window taller than the default, stated rather than inherited: with a 65vh cap the number that
	// matters is how that share compares to the height the drawer actually has left, and on a short
	// window the two happen to coincide -- the cap lands above the available space, never binds, and
	// a regression back to it would leave no trace. At 1200px the cap is 780px and the space left is
	// larger, so the difference is real and this test can see it.
	var layout drawerLayout
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1280, 1200),
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 1440, 6000),
		chromedp.Evaluate(drawerLayoutExpr, &layout),
	); err != nil {
		t.Fatalf("chromedp.Run (paste a 1440x6000 capture): %v", err)
	}

	// The drawer is full height to begin with; if it were not, everything below is measuring the
	// wrong box.
	if layout.DialogHeight < layout.InnerHeight-1 {
		t.Fatalf("the annotate drawer is %.0fpx tall in a %.0fpx window: it is not the full-height panel the "+
			"rest of this test assumes", layout.DialogHeight, layout.InnerHeight)
	}

	// The assertion the fixed 65vh cap fails in both directions: on a window where the cap is larger
	// than the space the drawer has, the canvas overflows and pushes the controls out; on one where
	// it is smaller, the drawer keeps height the image is not allowed to use. Either way the viewport
	// is not the remaining height, which is what it has to be.
	if math.Abs(layout.ViewportHeight-layout.AvailableHeight) > 2 {
		t.Errorf("canvas viewport is %.0fpx tall but the column has %.0fpx left for it after the toolbar, shape "+
			"list, caption and actions: the image must take the drawer's own remaining height, not a fixed "+
			"share of the browser window", layout.ViewportHeight, layout.AvailableHeight)
	}

	// Scrolling reaches the bottom of the image: the scrollable content is the whole capture, not a
	// window onto part of it.
	if layout.ViewportScrollHeight <= layout.ViewportHeight {
		t.Errorf("viewport scrollHeight %.0f does not exceed its %.0fpx height: a 6000px capture has nothing "+
			"to scroll to, so it is not all there", layout.ViewportScrollHeight, layout.ViewportHeight)
	}

	// Exactly one vertical scrollbar in the chain.
	scrolling := 0
	for _, s := range []bool{layout.SplitScrolls, layout.WrapScrolls, layout.ViewportScrolls} {
		if s {
			scrolling++
		}
	}
	if scrolling != 1 {
		t.Errorf("%d boxes scroll vertically (split=%v wrap=%v viewport=%v), want exactly one: nested scrollers "+
			"give one image two scrollbars and a drag that stops at the wrong edge",
			scrolling, layout.SplitScrolls, layout.WrapScrolls, layout.ViewportScrolls)
	}
	if !layout.ViewportScrolls {
		t.Error("the canvas viewport is not the box that scrolls; something above it took the scrollbar")
	}

	// The controls around the image stay put.
	if !layout.ToolbarInside {
		t.Error("the toolbar is outside the dialog's own box: a tall capture pushed it out")
	}
	if !layout.ActionsInside {
		t.Error("the Save/Close row is outside the dialog's own box: a tall capture pushed it out")
	}
	watcher.Assert(t)
}

// TestAnnotateDrawerMatchesTheFindingEditorsWidth is the other half of the report: the annotator was
// narrower than the editor it opens over, for no reason a pentester could act on. Both rules now read
// one token, so the assertion is that the two resolve to the same width.
//
// The finding editor's own drawer is measured through an element carrying its production classes
// rather than by driving the cockpit into mounting one: peart-finding-drawer mounts only there, and
// only around a finding whose evidence would have to be attached first, which is a page of setup
// between this test and the two numbers it compares. The element is real and so is the rule it
// matches -- .peart-drawer--finding's width is applied by the same stylesheet the application
// loads -- so a change that stops either rule from reading the token fails this.
func TestAnnotateDrawerMatchesTheFindingEditorsWidth(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// measureFindingDrawerExpr opens a real dialog with the classes finding-drawer.js renders
	// ("peart-drawer peart-drawer--wide peart-drawer--finding"), reads its width, and closes it.
	const measureFindingDrawerExpr = `(() => {
		const probe = document.createElement("dialog");
		probe.className = "peart-drawer peart-drawer--wide peart-drawer--finding";
		document.body.appendChild(probe);
		probe.show();
		const width = probe.getBoundingClientRect().width;
		probe.close();
		probe.remove();
		return width;
	})()`

	var layout drawerLayout
	var findingDrawerWidth float64
	if err := browserrun.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 800, 600),
		chromedp.Evaluate(drawerLayoutExpr, &layout),
		chromedp.Evaluate(measureFindingDrawerExpr, &findingDrawerWidth),
	); err != nil {
		t.Fatalf("chromedp.Run (open the annotator and measure both drawers): %v", err)
	}

	if findingDrawerWidth <= 0 {
		t.Fatal("the finding drawer probe measured nothing: this test is not comparing the two rules it claims to")
	}
	if math.Abs(layout.DialogWidth-findingDrawerWidth) > 1 {
		t.Errorf("annotator drawer is %.0fpx wide and the finding editor's rule yields %.0fpx: the two read one "+
			"token and should match", layout.DialogWidth, findingDrawerWidth)
	}
	// The picker keeps its own narrow column regardless of how wide the dialog became.
	if math.Abs(layout.PickerWidth-88) > 4 {
		t.Errorf("picker column is %.0fpx wide, want ~88px (5.5rem): the wider dialog must not widen the strip",
			layout.PickerWidth)
	}
	watcher.Assert(t)
}

// TestAnnotateDrawerFillsItsHeightForAShortCapture is the other direction of the same rule, and the
// one a tall capture cannot exercise: an image smaller than the space available has to have the
// canvas viewport grow to the column's remaining height, not shrink to the picture. Without that the
// drawer shows a small image with an empty band under it and the Save/Close row floating in the
// middle of a full-height panel.
func TestAnnotateDrawerFillsItsHeightForAShortCapture(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var layout drawerLayout
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1280, 1200),
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 400, 300),
		chromedp.Evaluate(drawerLayoutExpr, &layout),
	); err != nil {
		t.Fatalf("chromedp.Run (paste a 400x300 capture): %v", err)
	}

	if layout.AvailableHeight <= 400 {
		t.Fatalf("the canvas column has only %.0fpx left, which a 300px image would nearly fill: this test no "+
			"longer distinguishes growing from fitting", layout.AvailableHeight)
	}
	if math.Abs(layout.ViewportHeight-layout.AvailableHeight) > 2 {
		t.Errorf("canvas viewport is %.0fpx tall for a 300px image with %.0fpx of column left: it has to grow "+
			"into the space, not shrink to the picture", layout.ViewportHeight, layout.AvailableHeight)
	}
	// Nothing to scroll: the image fits, so no box in the chain should have a scrollbar.
	if layout.ViewportScrolls || layout.SplitScrolls || layout.WrapScrolls {
		t.Errorf("something scrolls for an image that fits (split=%v wrap=%v viewport=%v)",
			layout.SplitScrolls, layout.WrapScrolls, layout.ViewportScrolls)
	}
	watcher.Assert(t)
}

// TestAnnotatePickerScrollsOnItsOwnWithManyCaptures covers the strip beside the canvas: it keeps its
// narrow fixed column and scrolls itself when the finding has more captures than fit. The cap it used
// to carry was a share of the browser window, which inside a full-height drawer cut the strip short
// of the room it actually had; the split's own height bounds it now.
func TestAnnotatePickerScrollsOnItsOwnWithManyCaptures(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["info"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Enough captures that the strip cannot fit them: each thumbnail is the picker's full 5.5rem
	// width, so a dozen is well past any drawer height.
	tasks := chromedp.Tasks{
		chromedp.EmulateViewport(1280, 1200),
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 400, 400),
		ClickWhenStill(".peart-evidence-drawer .peart-drawer-close"),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
	}
	for i := 0; i < 11; i++ {
		tasks = append(tasks,
			pasteSizedScreenshot(400, 400),
			chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
			ClickWhenStill(".peart-evidence-drawer .peart-drawer-close"),
			chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		)
	}

	var picker struct {
		Width          float64 `json:"width"`
		ClientHeight   float64 `json:"clientHeight"`
		ScrollHeight   float64 `json:"scrollHeight"`
		Items          int     `json:"items"`
		Scrolls        bool    `json:"scrolls"`
		WithinTheSplit bool    `json:"withinTheSplit"`
		SplitInner     float64 `json:"splitInner"`
	}
	if err := browserrun.Run(ctx,
		tasks,
		// Back onto the canvas through the rail card's own thumbnail, which is where the picker lives.
		ClickWhenStill(railThumbSelector),
		chromedp.WaitVisible(".peart-evidence-picker", chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const picker = document.querySelector(".peart-evidence-picker");
			const split = document.querySelector(".peart-evidence-annotate-split");
			const style = getComputedStyle(picker);
			const splitStyle = getComputedStyle(split);
			const pickerBox = picker.getBoundingClientRect();
			const splitBox = split.getBoundingClientRect();
			return {
				width: pickerBox.width,
				clientHeight: picker.clientHeight,
				scrollHeight: picker.scrollHeight,
				items: picker.querySelectorAll(".peart-evidence-picker-item").length,
				scrolls: (style.overflowY === "auto" || style.overflowY === "scroll") &&
					picker.scrollHeight > picker.clientHeight + 1,
				withinTheSplit: pickerBox.bottom <= splitBox.bottom + 1,
				// What the strip has room for: the split's own content box, which is the height the
				// drawer gives it. A cap expressed as a share of the browser window lands somewhere
				// else entirely, and shows fewer captures than the drawer had space for.
				splitInner: splitBox.height -
					(parseFloat(splitStyle.paddingTop) || 0) - (parseFloat(splitStyle.paddingBottom) || 0),
			};
		})()`, &picker),
	); err != nil {
		t.Fatalf("chromedp.Run (twelve captures on one finding): %v", err)
	}

	if picker.Items < 12 {
		t.Fatalf("the picker lists %d captures, want 12: this test is not exercising a strip that overflows",
			picker.Items)
	}
	if picker.ScrollHeight <= picker.ClientHeight {
		t.Fatalf("the picker's %.0fpx of content fits in its %.0fpx box, so there is no overflow to assert",
			picker.ScrollHeight, picker.ClientHeight)
	}
	if !picker.Scrolls {
		t.Error("the picker overflows but does not scroll on its own: the captures past the fold are unreachable")
	}
	if !picker.WithinTheSplit {
		t.Error("the picker extends past the bottom of the split it sits in")
	}
	if math.Abs(picker.ClientHeight-picker.SplitInner) > 2 {
		t.Errorf("the picker is %.0fpx tall inside a %.0fpx column: it has to take the height the drawer gives "+
			"it, not a share of the browser window -- a cap there shows fewer captures than there is room for",
			picker.ClientHeight, picker.SplitInner)
	}
	if math.Abs(picker.Width-88) > 4 {
		t.Errorf("picker column is %.0fpx wide, want ~88px (5.5rem)", picker.Width)
	}
	watcher.Assert(t)
}
