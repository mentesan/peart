// Package content implements the single content format of PEART and the escaping that surrounds
// it at every output context.
//
// The rule the package exists to enforce, from docs/security.md section 4.1: store the raw text,
// never escape on input, always escape on output, specifically for each context. Its corollary is
// stronger than it first looks. Silencing a payload is as wrong as executing it, because it
// destroys the evidence the pentester documented. If the analyst typed <script>alert(1)</script>,
// that exact text appears on screen and in the PDF.
//
// The package deliberately does not reimplement what html/template already does correctly. What it
// provides are the contexts the standard library leaves exposed: spreadsheet cells, filenames and
// headers, terminal output, structured logs and Markdown export.
package content

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

// DefaultMaxFieldBytes is the size limit applied to a single content field. The backend is the
// authority on this limit even when the interface also enforces it.
const DefaultMaxFieldBytes = 64 << 10

// Validation errors. Input that fails validation is refused at the boundary and never stored.
// Refusing is not the same as silencing: a rejected input never entered the system, whereas a
// stored payload must survive every output context intact.
var (
	// ErrInvalidUTF8 means the input is not valid UTF-8. Escaping it would replace the offending
	// bytes with the replacement character, which is silent corruption of evidence.
	ErrInvalidUTF8 = errors.New("content: input is not valid UTF-8")

	// ErrControlCharacter means the input carries a control character that truncates or reframes
	// the value in a downstream consumer. Tab, line feed and carriage return are allowed because
	// they are legitimate in authored text.
	ErrControlCharacter = errors.New("content: input contains a forbidden control character")

	// ErrTooLong means the input is above the configured field limit.
	ErrTooLong = errors.New("content: input is above the field size limit")
)

// Validate reports whether raw input may be stored as a content field. It is the only place in the
// system that refuses content, and it refuses on encoding grounds alone: hostile meaning is never
// a reason to reject, because documenting hostile input is the purpose of the product.
//
// A maxBytes of zero applies DefaultMaxFieldBytes.
func Validate(s string, maxBytes int) error {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxFieldBytes
	}
	if len(s) > maxBytes {
		return fmt.Errorf("%w: %d bytes, limit is %d", ErrTooLong, len(s), maxBytes)
	}
	if !utf8.ValidString(s) {
		return ErrInvalidUTF8
	}
	for i, r := range s {
		if isForbiddenControl(r) {
			return fmt.Errorf("%w: U+%04X at byte %d", ErrControlCharacter, r, i)
		}
	}
	return nil
}

// isForbiddenControl reports whether r is a control character that must not reach storage.
//
// NUL truncates strings in several downstream consumers. The remaining C0 controls and the C1
// range carry no meaning in authored prose and are the raw material of terminal and log forgery,
// which is neutralised on output but is better refused on the way in.
func isForbiddenControl(r rune) bool {
	switch r {
	case '\t', '\n', '\r':
		return false
	}
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f)
}
