// SPDX-License-Identifier: AGPL-3.0-only

package evidence

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"strconv"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// defaultShapeColor is used for rect, arrow and text when Shape.Color is empty or not a valid
// "#RRGGBB" hex string. Redaction ignores Color entirely; see Render.
var defaultShapeColor = color.RGBA{R: 255, G: 0, B: 0, A: 255}

// redactionFill is what a redaction shape becomes in the rendition: solid, fully opaque black,
// regardless of Shape.Color. docs/prd.md section 14 and docs/data-model.md section 8 describe the
// result as a black rectangle; fixing the color removes any path by which a stray or malformed
// Color value could produce a redaction that is not fully opaque.
var redactionFill = color.RGBA{R: 0, G: 0, B: 0, A: 255}

// Render produces the client-facing rendition of an image evidence item: originalData (mime must
// be "image/png" or "image/jpeg", exactly what Ingest's Result.MIME ever is) decoded, every shape
// in shapes drawn onto a copy of it, and the result reencoded fresh.
//
// Reencoding through image/png or image/jpeg -- the same mechanism Ingest's mandatory reencode
// relies on -- is what satisfies docs/prd.md section 14's metadata removal requirement here too:
// neither codec's Decode/Encode pair reads or writes EXIF, GPS or any other ancillary metadata, so
// none of it survives into Data, exactly as none of it survives ingestion.
//
// A redaction shape is filled with redactionFill, overwriting the pixels underneath in the actual
// raster this function builds. There is no overlay layer anywhere in this package for a viewer to
// peel back: draw.Draw copies the original once into a fresh canvas, every shape including
// redaction is then painted directly onto that same canvas, and only the finished canvas is
// encoded. By the time Render returns, whatever color was under a redaction is gone from Data, not
// merely hidden by something drawn on top of it.
//
// docs/data-model.md section 6 invariant 9 decides *when* Render should run for a given evidence
// item -- finding evidence at publication, retest evidence when the retest is recorded, with
// evidence_rendition.revision_id set only in the first case -- but that trigger, and the resulting
// evidence_rendition row, belong to whichever internal/store service calls this function (finding
// publication, retest creation), not to this package: like Ingest, Render only ever turns bytes
// into bytes.
func Render(originalData []byte, mime string, shapes Shapes) (*Result, error) {
	img, err := decodeByMIME(originalData, mime)
	if err != nil {
		return nil, fmt.Errorf("evidence: decode original for rendition: %w", err)
	}

	bounds := img.Bounds()
	if err := shapes.Validate(bounds.Dx(), bounds.Dy()); err != nil {
		return nil, fmt.Errorf("evidence: render: %w", err)
	}

	canvas := image.NewRGBA(bounds)
	draw.Draw(canvas, bounds, img, bounds.Min, draw.Src)
	for _, shape := range shapes {
		drawShape(canvas, shape)
	}

	var buf bytes.Buffer
	outMIME := mime
	switch mime {
	case "image/jpeg":
		err = jpeg.Encode(&buf, canvas, &jpeg.Options{Quality: 90})
	case "image/png":
		err = png.Encode(&buf, canvas)
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedType, mime)
	}
	if err != nil {
		return nil, fmt.Errorf("evidence: reencode rendition: %w", err)
	}

	return &Result{Kind: KindImage, MIME: outMIME, Data: buf.Bytes()}, nil
}

func decodeByMIME(data []byte, mime string) (image.Image, error) {
	switch mime {
	case "image/png":
		return png.Decode(bytes.NewReader(data))
	case "image/jpeg":
		return jpeg.Decode(bytes.NewReader(data))
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedType, mime)
	}
}

func drawShape(canvas *image.RGBA, shape Shape) {
	switch shape.Type {
	case ShapeRedaction:
		fillRect(canvas, shapeRect(shape), redactionFill)
	case ShapeRect:
		strokeRect(canvas, shapeRect(shape), parseColor(shape.Color), 3)
	case ShapeArrow:
		drawArrow(canvas, shape.X, shape.Y, shape.X2, shape.Y2, parseColor(shape.Color))
	case ShapeText:
		drawText(canvas, int(shape.X), int(shape.Y), shape.Text, parseColor(shape.Color))
	}
}

func shapeRect(s Shape) image.Rectangle {
	return image.Rect(int(s.X), int(s.Y), int(s.X+s.Width), int(s.Y+s.Height))
}

// fillRect overwrites every pixel in r, clipped to canvas's own bounds, with col: a complete
// replacement of both color and alpha, not a blend, so nothing of what was there before remains
// recoverable from the output pixels.
func fillRect(canvas *image.RGBA, r image.Rectangle, col color.RGBA) {
	r = r.Intersect(canvas.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			canvas.SetRGBA(x, y, col)
		}
	}
}

func strokeRect(canvas *image.RGBA, r image.Rectangle, col color.RGBA, thickness int) {
	fillRect(canvas, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+thickness), col)
	fillRect(canvas, image.Rect(r.Min.X, r.Max.Y-thickness, r.Max.X, r.Max.Y), col)
	fillRect(canvas, image.Rect(r.Min.X, r.Min.Y, r.Min.X+thickness, r.Max.Y), col)
	fillRect(canvas, image.Rect(r.Max.X-thickness, r.Min.Y, r.Max.X, r.Max.Y), col)
}

// drawArrow draws a line from (x0,y0) to (x1,y1) plus a small two-stroke arrowhead at the end
// point, so the direction is visible without needing a filled triangle.
func drawArrow(canvas *image.RGBA, x0, y0, x1, y1 float64, col color.RGBA) {
	drawLine(canvas, int(x0), int(y0), int(x1), int(y1), col)

	const headLength = 10.0
	const headAngle = math.Pi / 7
	angle := math.Atan2(y1-y0, x1-x0)
	for _, a := range [2]float64{angle + math.Pi - headAngle, angle + math.Pi + headAngle} {
		hx := x1 + headLength*math.Cos(a)
		hy := y1 + headLength*math.Sin(a)
		drawLine(canvas, int(x1), int(y1), int(hx), int(hy), col)
	}
}

// drawLine plots a Bresenham line from (x0,y0) to (x1,y1), each point widened to a small square so
// the line is visible at normal screenshot resolution instead of a single, easy to miss pixel.
func drawLine(canvas *image.RGBA, x0, y0, x1, y1 int, col color.RGBA) {
	dx, dy := absInt(x1-x0), -absInt(y1-y0)
	sx, sy := 1, 1
	if x0 > x1 {
		sx = -1
	}
	if y0 > y1 {
		sy = -1
	}
	err := dx + dy
	for {
		fillRect(canvas, image.Rect(x0-1, y0-1, x0+1, y0+1), col)
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			x0 += sx
		}
		if e2 <= dx {
			err += dx
			y0 += sy
		}
	}
}

func drawText(canvas *image.RGBA, x, y int, text string, col color.RGBA) {
	d := &font.Drawer{
		Dst:  canvas,
		Src:  image.NewUniform(col),
		Face: basicfont.Face7x13,
		Dot:  fixed.P(x, y+basicfont.Face7x13.Height),
	}
	d.DrawString(text)
}

// parseColor reads s as a "#RRGGBB" hex color, falling back to defaultShapeColor if s is empty or
// not in that exact form. Malformed input degrades to a visible, wrong-looking annotation, never to
// an error: color choice is cosmetic for every shape type that reaches this function (redaction
// never does; see redactionFill), so refusing an upload over it would be misplaced strictness.
func parseColor(s string) color.RGBA {
	if len(s) != 7 || s[0] != '#' {
		return defaultShapeColor
	}
	r, err1 := strconv.ParseUint(s[1:3], 16, 8)
	g, err2 := strconv.ParseUint(s[3:5], 16, 8)
	b, err3 := strconv.ParseUint(s[5:7], 16, 8)
	if err1 != nil || err2 != nil || err3 != nil {
		return defaultShapeColor
	}
	return color.RGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: 255}
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
