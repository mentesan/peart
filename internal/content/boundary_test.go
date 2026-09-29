// SPDX-License-Identifier: AGPL-3.0-only

package content

import (
	"strings"
	"testing"
)

// Boundary conditions the payload corpus cannot express, because the corpus is a list of hostile
// strings and these cases are about the edges of size and emptiness instead: the empty field, a
// value that a stripping function reduces to nothing, and the byte exactly at and exactly past a
// configured limit. Task 0.3 of docs/implementation-plan.md.

// TestValidateBoundaries exercises the field size limit at the two bytes that matter: the last one
// still inside it and the first one past it. Off-by-one here means either a silent truncation
// downstream or a field that can never be filled to the size the interface advertises.
func TestValidateBoundaries(t *testing.T) {
	cases := []struct {
		name     string
		s        string
		maxBytes int
		wantErr  bool
	}{
		{"empty string, default limit", "", 0, false},
		{"exactly at a custom limit", strings.Repeat("a", 8), 8, false},
		{"one byte past a custom limit", strings.Repeat("a", 9), 8, true},
		{"exactly at DefaultMaxFieldBytes", strings.Repeat("a", DefaultMaxFieldBytes), 0, false},
		{"one byte past DefaultMaxFieldBytes", strings.Repeat("a", DefaultMaxFieldBytes+1), 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := Validate(c.s, c.maxBytes)
			if c.wantErr && err == nil {
				t.Errorf("Validate(%d bytes, limit %d) = nil, want an error", len(c.s), c.maxBytes)
			}
			if !c.wantErr && err != nil {
				t.Errorf("Validate(%d bytes, limit %d) = %v, want nil", len(c.s), c.maxBytes, err)
			}
		})
	}
}

// TestValidateEmptyIsNotAControlCharacterError guards against a subtly wrong implementation of the
// NUL check that would treat the absence of any byte as index 0 of nothing and misfire.
func TestValidateEmptyIsNotAControlCharacterError(t *testing.T) {
	if err := Validate("", 0); err != nil {
		t.Errorf("Validate(\"\", 0) = %v, want nil", err)
	}
}

// TestSpreadsheetCellBoundaries covers what the corpus cannot: SpreadsheetCell's job is to prefix
// exactly the characters in spreadsheetTriggers, and an apostrophe is not one of them, because it
// is the neutralisation character itself. A value already starting with one must survive untouched,
// not gain a second prefix that would show up literally in the delivered spreadsheet.
func TestSpreadsheetCellBoundaries(t *testing.T) {
	t.Run("empty string", func(t *testing.T) {
		if got := SpreadsheetCell(""); got != "" {
			t.Errorf("SpreadsheetCell(\"\") = %q, want empty", got)
		}
	})
	t.Run("leading apostrophe alone survives unchanged", func(t *testing.T) {
		in := "'already text"
		if got := SpreadsheetCell(in); got != in {
			t.Errorf("SpreadsheetCell(%q) = %q, want unchanged", in, got)
		}
	})
	t.Run("leading apostrophe ahead of a trigger character is not re-escaped", func(t *testing.T) {
		// The trigger check only looks at index 0. An apostrophe there means the value is left
		// alone, even though the next byte is one of spreadsheetTriggers; the apostrophe already
		// occupies the position a spreadsheet reader treats as significant.
		in := "'=1+1"
		if got := SpreadsheetCell(in); got != in {
			t.Errorf("SpreadsheetCell(%q) = %q, want unchanged", in, got)
		}
	})
}

// TestFileNameBoundaries covers the case the corpus payloads do not produce by construction: a
// string that, once every disallowed character is dropped, has nothing left. Returning an empty
// filename would still be a valid string to the caller and a malformed Content-Disposition header
// to everyone downstream, so this has to fall back explicitly rather than by accident.
func TestFileNameBoundaries(t *testing.T) {
	t.Run("empty string falls back", func(t *testing.T) {
		if got := FileName(""); got != fallbackFileName {
			t.Errorf("FileName(\"\") = %q, want %q", got, fallbackFileName)
		}
	})
	t.Run("only removable characters falls back", func(t *testing.T) {
		// No letters, digits, dot, dash, underscore or space: every rune here is dropped by the
		// character loop, and none of them is a path separator, so this does not exercise the
		// earlier traversal-collapse path, only the "nothing survived" one.
		in := "@@@###!!!"
		if got := FileName(in); got != fallbackFileName {
			t.Errorf("FileName(%q) = %q, want fallback %q", in, got, fallbackFileName)
		}
	})
}

// TestTerminalBoundaries covers a title that is only escape sequences and control characters: once
// Terminal strips what it exists to strip, nothing is left. That is the correct outcome here, not
// silencing in the sense docs/security.md section 4.1 forbids, because the raw bytes remain intact
// in storage; this function only governs one ephemeral, display-only rendering of them.
func TestTerminalBoundaries(t *testing.T) {
	t.Run("empty string", func(t *testing.T) {
		if got := Terminal(""); got != "" {
			t.Errorf("Terminal(\"\") = %q, want empty", got)
		}
	})
	t.Run("only removable characters", func(t *testing.T) {
		// A CSI sequence, an OSC sequence and two bare C0 controls, none of them printable.
		in := "\x1b[31m\x1b]8;;\x1b\\\x01\x02"
		if got := Terminal(in); got != "" {
			t.Errorf("Terminal(%q) = %q, want empty", in, got)
		}
	})
}

// TestLogValueEmpty, TestMarkdownFenceEmpty, TestToHTMLEmpty and TestAllowedLinkURLEmpty round out
// the empty-string boundary across every remaining exported function of the package, so that
// completing coverage of docs/security.md section 4.2 means every context's function agrees on
// what an absent value looks like, not just the ones with a dedicated fallback.

func TestLogValueEmpty(t *testing.T) {
	if got := LogValue(""); got != "" {
		t.Errorf("LogValue(\"\") = %q, want empty", got)
	}
}

func TestMarkdownFenceEmpty(t *testing.T) {
	fence := MarkdownFence("")
	if strings.Trim(fence, "`") != "" || len(fence) < 3 {
		t.Errorf("MarkdownFence(\"\") = %q, want a bare fence of at least three backticks", fence)
	}
}

func TestToHTMLEmpty(t *testing.T) {
	out, err := NewRenderer().ToHTML("")
	if err != nil {
		t.Fatalf("ToHTML(\"\"): %v", err)
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("ToHTML(\"\") = %q, want no visible markup", out)
	}
}

func TestAllowedLinkURLEmpty(t *testing.T) {
	if AllowedLinkURL("") {
		t.Error("AllowedLinkURL(\"\") = true, want false: an empty destination is not a link")
	}
}
