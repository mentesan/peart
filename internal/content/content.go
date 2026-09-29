// SPDX-License-Identifier: AGPL-3.0-only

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
	"strings"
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

	// ErrControlCharacter means the input carries the NUL byte, which truncates strings in several
	// downstream consumers (C-based libraries, some database drivers) before any output-specific
	// escaping code gets a chance to run. Every other control character, including ESC, is
	// legitimate raw evidence to store: see isForbiddenControl.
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
	// NUL is the one control character refused at the boundary; see ErrControlCharacter. Every
	// other control character, ESC included, is stored raw and neutralised per context on output
	// instead: docs/security.md section 4.1 forbids escaping on input, and a payload documenting,
	// say, terminal escape injection in a third party tool has to survive to be evidence at all.
	if i := strings.IndexByte(s, 0); i >= 0 {
		return fmt.Errorf("%w: NUL at byte %d", ErrControlCharacter, i)
	}
	return nil
}

// isForbiddenControl reports whether r is a control character unsafe to print to a real terminal.
// It backs Terminal, not Validate: Tab, line feed and carriage return are allowed because they are
// legitimate in authored text; everything else in the C0 and C1 ranges is stripped on the way out
// rather than refused on the way in, which is why Validate does not call this function.
func isForbiddenControl(r rune) bool {
	switch r {
	case '\t', '\n', '\r':
		return false
	}
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f)
}
