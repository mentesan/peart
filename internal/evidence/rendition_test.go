// SPDX-License-Identifier: AGPL-3.0-only

package evidence

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// knownColor is a color no other pixel in solidFixture uses, so its presence or absence in a
// region is unambiguous.
var knownColor = color.RGBA{R: 250, G: 10, B: 200, A: 255}

// solidFixture builds a width x height PNG whose region [rx,ry)-[rx+rw,ry+rh) is filled with
// knownColor and everything else is plain white, then encodes it the same way ingest.go's reencode
// would, so tests exercise Render against a realistic input.
func solidFixture(t *testing.T, width, height, rx, ry, rw, rh int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw := image.Rect(rx, ry, rx+rw, ry+rh)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			c := color.RGBA{R: 255, G: 255, B: 255, A: 255}
			if (image.Point{x, y}).In(draw) {
				c = knownColor
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	return buf.Bytes()
}

func countColorInRegion(t *testing.T, data []byte, region image.Rectangle, target color.RGBA) int {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode rendition: %v", err)
	}
	count := 0
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			// G115 false positive: color.Color.RGBA()'s own documented contract bounds r/g/b/a to
			// [0, 0xffff]; >>8 narrows that to [0, 0xff], the same RGBA64-to-RGBA8 idiom
			// image/color's own standard-library source uses.
			got := color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)} //nolint:gosec
			if got == target {
				count++
			}
		}
	}
	return count
}

// TestRenderRedactionRemovesKnownColorFromRegion is task 3.6's required test: fill a region of the
// original image with a color that occurs nowhere else, cover exactly that region with a redaction
// shape, and check every pixel in the region of the *rendition*, not just that a file came out.
// Checking file existence proves nothing about whether the credential underneath survived; this
// checks the pixels themselves.
func TestRenderRedactionRemovesKnownColorFromRegion(t *testing.T) {
	const w, h = 100, 80
	region := image.Rect(20, 20, 60, 50)
	original := solidFixture(t, w, h, region.Min.X, region.Min.Y, region.Dx(), region.Dy())

	// Sanity check the fixture actually contains the known color before redaction, so a pass below
	// proves redaction did something, not that the fixture never had the color to begin with.
	if n := countColorInRegion(t, original, region, knownColor); n != region.Dx()*region.Dy() {
		t.Fatalf("fixture assumption broken: only %d of %d region pixels are the known color", n, region.Dx()*region.Dy())
	}

	shapes := Shapes{{
		Type:   ShapeRedaction,
		X:      float64(region.Min.X),
		Y:      float64(region.Min.Y),
		Width:  float64(region.Dx()),
		Height: float64(region.Dy()),
	}}

	result, err := Render(original, "image/png", shapes)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	if n := countColorInRegion(t, result.Data, region, knownColor); n != 0 {
		t.Fatalf("known color still occurs in %d pixels of the redacted region, redaction did not remove it", n)
	}

	// The known color no longer appearing exactly is necessary but not sufficient: an
	// alpha-blended overlay -- exactly the "sobreposição em camada" incident docs/prd.md section
	// 14 calls out by name -- also makes the exact original color disappear, while leaving the
	// underlying value mathematically recoverable from the blend. Requiring every redacted pixel
	// to be full-opacity solid black rules that out too.
	want := region.Dx() * region.Dy()
	if n := countColorInRegion(t, result.Data, region, redactionFill); n != want {
		t.Fatalf("only %d of %d redacted pixels are solid opaque black, want all of them: a partial or blended cover would still leak the original color", n, want)
	}
}

// TestRenderRedactionDoesNotAffectPixelsOutsideItsRegion confirms the redaction is scoped to its
// own box: a bug that redacted (or otherwise altered) the whole canvas would also make the test
// above pass, since the known color would be gone everywhere, including where it should still be.
func TestRenderRedactionDoesNotAffectPixelsOutsideItsRegion(t *testing.T) {
	const w, h = 100, 80
	// Two disjoint regions, both filled with the known color in the fixture; only one is redacted.
	untouched := image.Rect(70, 60, 90, 75)
	redacted := image.Rect(10, 10, 40, 30)

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{R: 255, G: 255, B: 255, A: 255}
			p := image.Point{x, y}
			if p.In(untouched) || p.In(redacted) {
				c = knownColor
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}

	shapes := Shapes{{
		Type:   ShapeRedaction,
		X:      float64(redacted.Min.X),
		Y:      float64(redacted.Min.Y),
		Width:  float64(redacted.Dx()),
		Height: float64(redacted.Dy()),
	}}

	result, err := Render(buf.Bytes(), "image/png", shapes)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	if n := countColorInRegion(t, result.Data, redacted, knownColor); n != 0 {
		t.Fatalf("known color still occurs in %d pixels of the redacted region", n)
	}
	want := untouched.Dx() * untouched.Dy()
	if n := countColorInRegion(t, result.Data, untouched, knownColor); n != want {
		t.Fatalf("known color occurs in %d of %d pixels outside the redacted region, want all of them untouched", n, want)
	}
}

func TestRenderWithNoShapesReencodesWithoutChangingContent(t *testing.T) {
	const w, h = 40, 30
	region := image.Rect(5, 5, 20, 15)
	original := solidFixture(t, w, h, region.Min.X, region.Min.Y, region.Dx(), region.Dy())

	result, err := Render(original, "image/png", nil)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	want := region.Dx() * region.Dy()
	if n := countColorInRegion(t, result.Data, region, knownColor); n != want {
		t.Fatalf("known color occurs in %d of %d region pixels with no shapes applied, content should be unchanged", n, want)
	}
}

func TestRenderRejectsShapeOutsideImageBounds(t *testing.T) {
	original := solidFixture(t, 50, 50, 0, 0, 1, 1)
	shapes := Shapes{{Type: ShapeRedaction, X: 0, Y: 0, Width: 1000, Height: 1000}}

	if _, err := Render(original, "image/png", shapes); err == nil {
		t.Fatal("Render accepted a redaction shape larger than the image, want a refusal")
	}
}

func TestRenderJPEGKeepsJPEGMIME(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}

	result, err := Render(buf.Bytes(), "image/jpeg", nil)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if result.MIME != "image/jpeg" {
		t.Fatalf("mime = %q, want image/jpeg", result.MIME)
	}
}
