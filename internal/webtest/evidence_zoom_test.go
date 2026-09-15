package webtest

import (
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/chromedp/chromedp"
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

  const deadline = Date.now() + 5000;
  while (!document.querySelector(".peart-evidence-item") && Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, 20));
  }
})()`, width, height)
}

// setZoomExpr clicks the zoom buttons until the level reads want, rather than reaching into _zoom:
// the buttons are the only way a pentester changes it, and going through them also exercises
// _stepZoom's own centre anchoring on every step the way real use does.
func setZoomExpr(want int) string {
	return fmt.Sprintf(`(async () => {
		const level = () => parseInt(document.querySelector(".peart-evidence-zoom-level").textContent, 10);
		const deadline = Date.now() + 5000;
		while (level() !== %d && Date.now() < deadline) {
			const button = level() < %d
				? document.querySelector(".peart-evidence-zoom-in")
				: document.querySelector(".peart-evidence-zoom-out");
			if (!button || button.disabled) break;
			button.click();
			await new Promise((r) => setTimeout(r, 30));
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
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.Evaluate(pasteSizedScreenshotExpr(width, height), nil, awaitPromise),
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

	const naturalWidth = 600
	if err := chromedp.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, naturalWidth, 400),
	); err != nil {
		t.Fatalf("chromedp.Run (paste a %dpx-wide screenshot): %v", naturalWidth, err)
	}

	for _, zoom := range []int{150, 200} {
		t.Run(fmt.Sprintf("%d%%", zoom), func(t *testing.T) {
			var level int
			var atOrigin, atFarRight viewportMetrics
			if err := chromedp.Run(ctx,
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
			if err := chromedp.Run(ctx,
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
	if err := chromedp.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, naturalWidth, 180),
	); err != nil {
		t.Fatalf("chromedp.Run (paste a %dpx-wide screenshot): %v", naturalWidth, err)
	}

	for _, zoom := range []int{50, 75} {
		t.Run(fmt.Sprintf("%d%%", zoom), func(t *testing.T) {
			var level int
			var m viewportMetrics
			if err := chromedp.Run(ctx,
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

	if err := chromedp.Run(ctx,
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
	if err := chromedp.Run(ctx,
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

	if err := chromedp.Run(ctx,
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

	if err := chromedp.Run(ctx,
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
			if err := chromedp.Run(ctx,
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

	if err := chromedp.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 600, 500),
		// A second screenshot, pasted into the same finding: pasting auto-selects it, so the first one
		// is reached again through the picker below.
		chromedp.Evaluate(pasteSizedScreenshotExpr(500, 400), nil, awaitPromise),
		chromedp.Poll(`document.querySelectorAll(".peart-evidence-picker-item").length === 2`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (two screenshots of different sizes): %v", err)
	}

	var level int
	var scrolled viewportMetrics
	if err := chromedp.Run(ctx,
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
	if err := chromedp.Run(ctx,
		chromedp.Click(".peart-evidence-picker li:nth-child(1) .peart-evidence-picker-item", chromedp.ByQuery),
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
