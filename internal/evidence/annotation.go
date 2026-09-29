// SPDX-License-Identifier: AGPL-3.0-only

package evidence

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

// ShapeType is one of the four marks docs/prd.md section 14 and api/openapi.yaml's AnnotationShape
// allow: rect, arrow, text and redaction. Anything else is refused by Validate.
type ShapeType string

const (
	ShapeRect      ShapeType = "rect"
	ShapeArrow     ShapeType = "arrow"
	ShapeText      ShapeType = "text"
	ShapeRedaction ShapeType = "redaction"
)

// Shape is one annotation mark over the original evidence image, stored as structured data rather
// than baked into pixels so it stays editable until the finding is published. Fields mirror
// api/openapi.yaml's AnnotationShape exactly, field for field and in the same order, so JSON
// travels between the API boundary and this type with no translation layer.
//
// Which fields a given shape actually uses depends on Type; see Validate. Redaction reuses rect's
// fields (x, y, width, height): both describe an axis-aligned box, and a redaction's box is what
// task 3.6's destructive flattening replaces with solid fill in the delivered rendition.
type Shape struct {
	Type   ShapeType `json:"type"`
	X      float64   `json:"x,omitempty"`
	Y      float64   `json:"y,omitempty"`
	Width  float64   `json:"width,omitempty"`
	Height float64   `json:"height,omitempty"`
	X2     float64   `json:"x2,omitempty"`
	Y2     float64   `json:"y2,omitempty"`
	Text   string    `json:"text,omitempty"`
	Color  string    `json:"color,omitempty"`
}

// Shapes is an evidence item's full annotation: every mark, in the order they are drawn. Unlike
// domain.FindingSnapshot's Mappings, order here is part of the meaning -- a later shape draws over
// an earlier one -- so Canonical preserves it exactly as given and never sorts it.
type Shapes []Shape

// Canonical returns the deterministic JSON encoding of s, following the same convention as
// domain.FindingSnapshot.Canonical: struct field order is fixed at compile time, HTML escaping is
// off so the stored value stays directly inspectable, and the encoder's trailing newline is
// trimmed so this is exactly the represented bytes.
func (s Shapes) Canonical() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("evidence: canonicalize annotation shapes: %w", err)
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// Hash returns the lowercase hex SHA-256 of s.Canonical(). This is evidence_annotation.shapes_hash:
// publication (a later task) compares it against the hash recorded on the most recent rendition to
// detect that the annotation changed since that rendition was generated, which is what
// api/openapi.yaml's Evidence.rendition_stale reports and is the entire reason this hash exists.
func (s Shapes) Hash() (string, error) {
	canonical, err := s.Canonical()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// ErrInvalidShape means a Shape failed Validate: an unknown type, a field its type does not carry,
// or coordinates that fall outside the evidence image's real dimensions.
var ErrInvalidShape = errors.New("evidence: invalid annotation shape")

// Validate checks every shape in s against imageWidth and imageHeight, the evidence image's actual
// decoded dimensions -- read from the stored, reencoded file itself (see ingest.go), never a value
// the client supplies -- so a shape can never describe a region that does not exist in the image it
// annotates. It reports the first violation found, naming the shape's index and type.
func (s Shapes) Validate(imageWidth, imageHeight int) error {
	if imageWidth <= 0 || imageHeight <= 0 {
		return fmt.Errorf("%w: image dimensions %dx%d are not positive", ErrInvalidShape, imageWidth, imageHeight)
	}
	for i, shape := range s {
		if err := shape.validate(imageWidth, imageHeight); err != nil {
			return fmt.Errorf("%w: shape %d (%s): %v", ErrInvalidShape, i, shape.Type, err)
		}
	}
	return nil
}

func (sh Shape) validate(imageWidth, imageHeight int) error {
	switch sh.Type {
	case ShapeRect, ShapeRedaction:
		return sh.validateBox(imageWidth, imageHeight)
	case ShapeArrow:
		return sh.validateArrow(imageWidth, imageHeight)
	case ShapeText:
		return sh.validateText(imageWidth, imageHeight)
	default:
		return fmt.Errorf("unknown shape type %q", sh.Type)
	}
}

func (sh Shape) validateBox(imageWidth, imageHeight int) error {
	if sh.Width <= 0 || sh.Height <= 0 {
		return fmt.Errorf("width and height must be positive, got %gx%g", sh.Width, sh.Height)
	}
	if err := inBounds("origin", sh.X, sh.Y, imageWidth, imageHeight); err != nil {
		return err
	}
	if sh.X+sh.Width > float64(imageWidth) || sh.Y+sh.Height > float64(imageHeight) {
		return fmt.Errorf("box [%g,%g]+[%g,%g] extends past the image bounds %dx%d",
			sh.X, sh.Y, sh.Width, sh.Height, imageWidth, imageHeight)
	}
	return nil
}

func (sh Shape) validateArrow(imageWidth, imageHeight int) error {
	if err := inBounds("start point", sh.X, sh.Y, imageWidth, imageHeight); err != nil {
		return err
	}
	if err := inBounds("end point", sh.X2, sh.Y2, imageWidth, imageHeight); err != nil {
		return err
	}
	if sh.X == sh.X2 && sh.Y == sh.Y2 {
		return errors.New("start and end point are identical, arrow has zero length")
	}
	return nil
}

func (sh Shape) validateText(imageWidth, imageHeight int) error {
	if sh.Text == "" {
		return errors.New("text shape has no text")
	}
	return inBounds("origin", sh.X, sh.Y, imageWidth, imageHeight)
}

func inBounds(label string, x, y float64, imageWidth, imageHeight int) error {
	if x < 0 || y < 0 || x > float64(imageWidth) || y > float64(imageHeight) {
		return fmt.Errorf("%s (%g,%g) is outside the image bounds %dx%d", label, x, y, imageWidth, imageHeight)
	}
	return nil
}
