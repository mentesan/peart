// SPDX-License-Identifier: AGPL-3.0-only

package content

import (
	"fmt"
	"net/url"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This file covers the output contexts that html/template does not. Each function maps to a row of
// the table in docs/security.md section 4.2, and adding an output context to the system means
// adding a row there, a function here and a case to the corpus test.

// spreadsheetTriggers are the leading characters that make a spreadsheet treat a cell as a formula.
// Tab and carriage return are included because they reach the parser just as well as the visible
// ones do.
const spreadsheetTriggers = "=+-@\t\r"

// SpreadsheetCell neutralises formula injection in a cell value.
//
// A finding whose title starts with = executes on open, on the machine of whoever received the
// matrix. Prefixing with an apostrophe is what tells the spreadsheet to treat the value as text;
// the apostrophe itself is not displayed. Writers must additionally set the cell type to string,
// which this function cannot do for them.
func SpreadsheetCell(s string) string {
	if s == "" {
		return s
	}
	if strings.ContainsRune(spreadsheetTriggers, rune(s[0])) {
		return "'" + s
	}
	return s
}

// fallbackFileName is used when sanitisation leaves nothing usable.
const fallbackFileName = "download"

// maxFileNameLength keeps the ASCII fallback within limits that filesystems and clients accept.
const maxFileNameLength = 100

// FileName reduces an arbitrary string to a safe ASCII filename.
//
// The original filename of an uploaded evidence file is metadata: it is displayed, and it never
// composes a path on disk, where a random identifier is used instead. This function exists for the
// download side, where a name still has to be offered to the client.
func FileName(s string) string {
	// Take the last path element under both separators, so that a traversal attempt collapses to
	// its harmless tail instead of being rejected outright.
	s = strings.ReplaceAll(s, "\\", "/")
	s = path.Base(s)
	if s == "." || s == "/" || s == ".." {
		return fallbackFileName
	}

	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '.' || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('_')
		default:
			// Everything else, including quotes, control characters, CR, LF and any non-ASCII
			// rune, is dropped rather than transliterated. The readable form travels in the
			// filename* parameter instead.
		}
	}

	out := strings.Trim(b.String(), "._-")
	if out == "" {
		return fallbackFileName
	}
	if len(out) > maxFileNameLength {
		out = out[:maxFileNameLength]
	}
	return out
}

// ContentDisposition builds the full header value for a download.
//
// Two parameters are emitted: an ASCII filename that no client can misparse, and the RFC 5987
// encoded filename* carrying the readable name. Percent encoding the second one is what keeps CR,
// LF and quotes from ever reaching the header, which is response splitting.
func ContentDisposition(name string) string {
	ascii := FileName(name)
	encoded := url.PathEscape(name)
	return fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", ascii, encoded)
}

// Terminal removes escape sequences from a string before it reaches a terminal.
//
// A finding title carrying ANSI sequences can clear the screen and print a convincing fake message
// to whoever runs an administrative command, which is a path to inducing operator error. OSC
// sequences additionally allow a hyperlink whose visible label differs from its target.
func Terminal(s string) string {
	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])

		if r == 0x1b {
			i += skipEscapeSequence(s[i:])
			continue
		}
		if isForbiddenControl(r) {
			i += size
			continue
		}
		b.WriteRune(r)
		i += size
	}
	return b.String()
}

// skipEscapeSequence returns how many bytes of s make up the escape sequence at its start.
func skipEscapeSequence(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	switch s[1] {
	case '[': // CSI: parameters and intermediates, then a final byte in 0x40..0x7e.
		for i := 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7e {
				return i + 1
			}
		}
		return len(s)
	case ']': // OSC: runs until BEL or ST.
		for i := 2; i < len(s); i++ {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
		}
		return len(s)
	default: // Two byte sequence.
		return 2
	}
}

// LogValue makes a string safe to place in a structured log field.
//
// Line breaks are the vector: they let content forge an additional log line and rewrite the audit
// narrative. Note that this function exists for identifiers and short labels. Content field values
// are never logged at all, per docs/security.md section 4.2.
func LogValue(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == 0x1b:
			b.WriteString(`\e`)
		case unicode.IsControl(r):
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// MarkdownFence returns a code fence long enough to contain s.
//
// Content holding a fence of its own escapes the code block of the manual assembly kit, which
// turns evidence into markup in the document the analyst is about to paste into Word. A fixed
// three or four backtick fence is exactly the bug this prevents.
func MarkdownFence(s string) string {
	longest, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			if run > longest {
				longest = run
			}
			continue
		}
		run = 0
	}
	length := longest + 1
	if length < 3 {
		length = 3
	}
	return strings.Repeat("`", length)
}

// MarkdownCodeBlock wraps s in a fence that it cannot break out of.
func MarkdownCodeBlock(s, language string) string {
	fence := MarkdownFence(s)
	return fence + language + "\n" + s + "\n" + fence
}
