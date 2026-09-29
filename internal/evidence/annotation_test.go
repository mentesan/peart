// SPDX-License-Identifier: AGPL-3.0-only

package evidence

import (
	"errors"
	"strings"
	"testing"
)

func TestShapesValidateAcceptsShapesWithinBounds(t *testing.T) {
	shapes := Shapes{
		{Type: ShapeRect, X: 10, Y: 10, Width: 50, Height: 30},
		{Type: ShapeArrow, X: 0, Y: 0, X2: 100, Y2: 100},
		{Type: ShapeText, X: 5, Y: 5, Text: "admin session"},
		{Type: ShapeRedaction, X: 0, Y: 0, Width: 100, Height: 100},
	}

	if err := shapes.Validate(100, 100); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestShapesValidateRejectsUnknownType(t *testing.T) {
	shapes := Shapes{{Type: "circle", X: 1, Y: 1}}

	if err := shapes.Validate(100, 100); err == nil {
		t.Fatal("Validate accepted an unknown shape type, want a refusal")
	}
}

func TestShapesValidateRejectsCoordinatesOutsideRealImageDimensions(t *testing.T) {
	cases := map[string]Shapes{
		"rect past right edge":      {{Type: ShapeRect, X: 90, Y: 0, Width: 20, Height: 10}},
		"rect past bottom edge":     {{Type: ShapeRect, X: 0, Y: 90, Width: 10, Height: 20}},
		"rect negative origin":      {{Type: ShapeRect, X: -1, Y: 0, Width: 10, Height: 10}},
		"arrow endpoint outside":    {{Type: ShapeArrow, X: 0, Y: 0, X2: 1000, Y2: 1000}},
		"arrow start point outside": {{Type: ShapeArrow, X: -5, Y: 0, X2: 10, Y2: 10}},
		"text outside":              {{Type: ShapeText, X: 500, Y: 0, Text: "x"}},
		"redaction past edge":       {{Type: ShapeRedaction, X: 0, Y: 0, Width: 1000, Height: 10}},
	}
	for name, shapes := range cases {
		t.Run(name, func(t *testing.T) {
			// A 100x100 image: every fixture above deliberately claims a coordinate this image,
			// not some larger one the client might wish were true, does not actually contain.
			if err := shapes.Validate(100, 100); err == nil {
				t.Fatalf("Validate accepted shape %+v against a 100x100 image, want a refusal", shapes[0])
			}
		})
	}
}

func TestShapesValidateRejectsZeroAreaBox(t *testing.T) {
	shapes := Shapes{{Type: ShapeRect, X: 0, Y: 0, Width: 0, Height: 10}}

	if err := shapes.Validate(100, 100); err == nil {
		t.Fatal("Validate accepted a zero-width rect, want a refusal")
	}
}

func TestShapesValidateRejectsZeroLengthArrow(t *testing.T) {
	shapes := Shapes{{Type: ShapeArrow, X: 10, Y: 10, X2: 10, Y2: 10}}

	if err := shapes.Validate(100, 100); err == nil {
		t.Fatal("Validate accepted an arrow whose start and end point are identical, want a refusal")
	}
}

func TestShapesValidateRejectsEmptyText(t *testing.T) {
	shapes := Shapes{{Type: ShapeText, X: 5, Y: 5, Text: ""}}

	if err := shapes.Validate(100, 100); err == nil {
		t.Fatal("Validate accepted a text shape with no text, want a refusal")
	}
}

func TestShapesValidateRejectsNonPositiveImageDimensions(t *testing.T) {
	if err := (Shapes{}).Validate(0, 100); err == nil {
		t.Fatal("Validate accepted a zero image width, want a refusal")
	}
}

func TestShapesValidateNamesTheFailingShape(t *testing.T) {
	shapes := Shapes{
		{Type: ShapeRect, X: 0, Y: 0, Width: 10, Height: 10},
		{Type: ShapeArrow, X: 0, Y: 0, X2: 5000, Y2: 5000},
	}

	err := shapes.Validate(100, 100)
	if err == nil {
		t.Fatal("Validate accepted an out-of-bounds arrow, want a refusal")
	}
	if !strings.Contains(err.Error(), "shape 1") {
		t.Fatalf("error %q does not identify shape index 1 as the failing one", err.Error())
	}
	if !errors.Is(err, ErrInvalidShape) {
		t.Fatalf("error %v does not wrap ErrInvalidShape", err)
	}
}

func TestShapesHashIsStableForEquivalentShapes(t *testing.T) {
	a := Shapes{{Type: ShapeRect, X: 1, Y: 2, Width: 3, Height: 4}}
	b := Shapes{{Type: ShapeRect, X: 1, Y: 2, Width: 3, Height: 4}}

	ha, err := a.Hash()
	if err != nil {
		t.Fatalf("hash a: %v", err)
	}
	hb, err := b.Hash()
	if err != nil {
		t.Fatalf("hash b: %v", err)
	}
	if ha != hb {
		t.Fatalf("hash of two equivalent shape sets differs: %s vs %s", ha, hb)
	}
}

// TestShapesHashChangesWithOrder is the reason Canonical never sorts Shapes, unlike
// domain.FindingSnapshot.Canonical sorting Mappings: shape order is the draw order, which is part
// of what the annotation actually depicts, so two orderings are not the same annotation and must
// not hash the same.
func TestShapesHashChangesWithOrder(t *testing.T) {
	rect := Shape{Type: ShapeRect, X: 0, Y: 0, Width: 10, Height: 10}
	text := Shape{Type: ShapeText, X: 0, Y: 0, Text: "note"}

	forward := Shapes{rect, text}
	backward := Shapes{text, rect}

	hf, err := forward.Hash()
	if err != nil {
		t.Fatalf("hash forward: %v", err)
	}
	hb, err := backward.Hash()
	if err != nil {
		t.Fatalf("hash backward: %v", err)
	}
	if hf == hb {
		t.Fatal("hash is the same for two different shape orderings, want a different hash: draw order changed")
	}
}

func TestShapesHashChangesWhenAShapeValueChanges(t *testing.T) {
	a := Shapes{{Type: ShapeRedaction, X: 0, Y: 0, Width: 10, Height: 10}}
	b := Shapes{{Type: ShapeRedaction, X: 0, Y: 0, Width: 20, Height: 10}}

	ha, err := a.Hash()
	if err != nil {
		t.Fatalf("hash a: %v", err)
	}
	hb, err := b.Hash()
	if err != nil {
		t.Fatalf("hash b: %v", err)
	}
	if ha == hb {
		t.Fatal("hash did not change when a shape's width changed, rendition staleness would go undetected")
	}
}
