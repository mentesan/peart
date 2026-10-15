// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// pickToolAndColourExpr selects one annotation tool and sets the toolbar colour to a value chosen to
// be nowhere near black, so "the shape came out black" cannot be satisfied by the colour that
// happened to be selected. The colour input is driven through a real input event, the same way the
// native picker delivers one.
func pickToolAndColourExpr(tool, colour string) string {
	return fmt.Sprintf(`(() => {
		document.querySelector(".peart-evidence-tool-%s").click();
		const input = document.querySelector(".peart-evidence-color");
		input.value = %q;
		input.dispatchEvent(new Event("input", { bubbles: true }));
	})()`, tool, colour)
}

// drawFilledShapeExpr drags a comfortably large shape across the middle of the canvas and returns the
// RGBA of the pixel at its centre, read straight out of the canvas the pentester is looking at. The
// drag is expressed in the canvas's own displayed box, so it works at any zoom.
const drawFilledShapeExpr = `(() => {
	const canvas = document.querySelector(".peart-evidence-canvas");
	const rect = canvas.getBoundingClientRect();
	const point = (fx, fy) => ({
		clientX: rect.left + rect.width * fx,
		clientY: rect.top + rect.height * fy,
	});
	const fire = (type, p) => canvas.dispatchEvent(new MouseEvent(type, { ...p, bubbles: true, cancelable: true }));
	fire("mousedown", point(0.2, 0.2));
	fire("mousemove", point(0.8, 0.8));
	fire("mouseup", point(0.8, 0.8));
	// The centre of the shape just drawn, in the canvas's own natural pixels.
	const ctx = canvas.getContext("2d");
	const pixel = ctx.getImageData(Math.round(canvas.width * 0.5), Math.round(canvas.height * 0.5), 1, 1).data;
	const shapes = document.querySelector("peart-evidence-annotator")._shapes;
	return {
		r: pixel[0], g: pixel[1], b: pixel[2], a: pixel[3],
		type: shapes[shapes.length - 1]?.type ?? "",
		color: shapes[shapes.length - 1]?.color ?? "",
	};
})()`

// drawnPixel is what drawFilledShapeExpr returns: the colour actually painted, plus the shape the
// component recorded, so a test can tell "drawn in the wrong colour" apart from "drew the wrong
// kind of shape".
type drawnPixel struct {
	R     int    `json:"r"`
	G     int    `json:"g"`
	B     int    `json:"b"`
	A     int    `json:"a"`
	Type  string `json:"type"`
	Color string `json:"color"`
}

// TestRedactionPreviewsInTheColourPublicationBurns is the contract this canvas exists to honour: a
// redaction is previewed as what the client will actually receive. internal/evidence/rendition.go's
// redactionFill is opaque black and ignores Shape.Color entirely, so a preview painted in the
// toolbar's colour let a pentester approve a cover the client never gets -- in the one tool whose
// whole job is confirming a secret is gone.
//
// The colour is read out of the canvas with getImageData rather than inferred from the shape record:
// what is stored is unchanged by this (still type "redaction" carrying whatever colour was selected,
// which publication ignores), and it is the painted pixel, not the record, that the pentester judges.
func TestRedactionPreviewsInTheColourPublicationBurns(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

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

	const chosenColour = "#00ff00"
	var drawn drawnPixel
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(pickToolAndColourExpr("redaction", chosenColour), nil),
		chromedp.Evaluate(drawFilledShapeExpr, &drawn),
	); err != nil {
		t.Fatalf("chromedp.Run (draw a redaction in %s): %v", chosenColour, err)
	}

	if drawn.Type != "redaction" {
		t.Fatalf("shape recorded as type %q, want \"redaction\" -- the test never drew the thing it is about",
			drawn.Type)
	}
	if drawn.R != 0 || drawn.G != 0 || drawn.B != 0 || drawn.A != 255 {
		t.Errorf("redaction drawn with %s selected paints rgba(%d, %d, %d, %d) at its centre, want opaque black "+
			"rgba(0, 0, 0, 255) -- the preview shows a cover the client will never receive, since "+
			"internal/evidence/rendition.go burns redactionFill regardless of the shape's colour",
			chosenColour, drawn.R, drawn.G, drawn.B, drawn.A)
	}
	watcher.Assert(t)
}

// TestNonRedactionShapesKeepTheToolbarColour is the other half of the same branch: only redaction
// overrides the colour. A fix that reached past its own branch would leave the toolbar's colour
// picker doing nothing at all, which is a worse bug than the one being fixed.
//
// Rect is drawn filled here rather than stroked -- the tool strokes a 3px outline, so the centre
// pixel of a rect is the screenshot underneath, not the shape. The arrow is what gives a large
// filled area of the chosen colour to sample, at its head; the rect is asserted through the shape
// record plus its own outline pixel instead.
func TestNonRedactionShapesKeepTheToolbarColour(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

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

	const chosenColour = "#00ff00"

	// strokePixelExpr samples the rect's own top edge, a few pixels in from its corner, which is where
	// the 3px stroke actually lands -- the middle of a rect is untouched screenshot.
	const strokePixelExpr = `(() => {
		const canvas = document.querySelector(".peart-evidence-canvas");
		const ctx = canvas.getContext("2d");
		const shapes = document.querySelector("peart-evidence-annotator")._shapes;
		const shape = shapes[shapes.length - 1];
		const x = Math.round(shape.x + shape.width / 2);
		const y = Math.round(shape.y);
		const pixel = ctx.getImageData(x, y, 1, 1).data;
		return { r: pixel[0], g: pixel[1], b: pixel[2], a: pixel[3], type: shape.type, color: shape.color };
	})()`

	var rect drawnPixel
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(pickToolAndColourExpr("rect", chosenColour), nil),
		chromedp.Evaluate(drawFilledShapeExpr, nil),
		chromedp.Evaluate(strokePixelExpr, &rect),
	); err != nil {
		t.Fatalf("chromedp.Run (draw a rect in %s): %v", chosenColour, err)
	}
	if rect.Type != "rect" {
		t.Fatalf("shape recorded as type %q, want \"rect\"", rect.Type)
	}
	if rect.G < 200 || rect.R > 60 || rect.B > 60 {
		t.Errorf("rect outline drawn with %s selected paints rgba(%d, %d, %d, %d), want the chosen green -- the "+
			"redaction branch's fixed colour has leaked past its own branch and the colour picker does nothing",
			chosenColour, rect.R, rect.G, rect.B, rect.A)
	}

	// The arrow head is a filled triangle, so its interior is a large patch of the chosen colour.
	const arrowHeadPixelExpr = `(() => {
		const canvas = document.querySelector(".peart-evidence-canvas");
		const ctx = canvas.getContext("2d");
		const shapes = document.querySelector("peart-evidence-annotator")._shapes;
		const shape = shapes[shapes.length - 1];
		// A few pixels back along the shaft from the tip, inside the head's own triangle.
		const dx = shape.x2 - shape.x, dy = shape.y2 - shape.y;
		const len = Math.hypot(dx, dy) || 1;
		const x = Math.round(shape.x2 - (dx / len) * 6);
		const y = Math.round(shape.y2 - (dy / len) * 6);
		const pixel = ctx.getImageData(x, y, 1, 1).data;
		return { r: pixel[0], g: pixel[1], b: pixel[2], a: pixel[3], type: shape.type, color: shape.color };
	})()`

	var arrow drawnPixel
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(pickToolAndColourExpr("arrow", chosenColour), nil),
		chromedp.Evaluate(drawFilledShapeExpr, nil),
		chromedp.Evaluate(arrowHeadPixelExpr, &arrow),
	); err != nil {
		t.Fatalf("chromedp.Run (draw an arrow in %s): %v", chosenColour, err)
	}
	if arrow.Type != "arrow" {
		t.Fatalf("shape recorded as type %q, want \"arrow\"", arrow.Type)
	}
	if arrow.G < 200 || arrow.R > 60 || arrow.B > 60 {
		t.Errorf("arrow head drawn with %s selected paints rgba(%d, %d, %d, %d), want the chosen green",
			chosenColour, arrow.R, arrow.G, arrow.B, arrow.A)
	}
	watcher.Assert(t)
}
