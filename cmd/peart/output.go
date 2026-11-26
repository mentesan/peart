// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"io"

	"github.com/mentesan/peart/internal/content"
)

// writeln and writef are how every command that can reach the database writes to a terminal, and
// they neutralise control sequences in everything that goes out.
//
// "Can reach the database" is the boundary the cli-escape-guard enforces, and it is narrower than
// the binary: the repository-checking commands (store-mode-check, emdash and the rest) still print
// through fmt directly, because what they read is the source tree and not a database, and the
// findings they print quote the offending text with %q, which renders an escape as its own letters.
// A command that opens the database and prints through fmt is what the guard refuses.
//
// The sanitisation lives here, at the write boundary, rather than at the call sites that happen to
// print a value read from the database: docs/security.md section 4.2 requires control sequences
// neutralised before any content from the database reaches a terminal, and a rule each future
// command has to remember is a rule that holds until the next command is written. A display name
// carrying ANSI sequences can clear the screen and print a convincing fake prompt to whoever runs
// an administrative command, which is a path to inducing operator error.
//
// There are two passes, and they use different functions because they see different things. The
// first sees one interpolated value, which is somebody else's data going into a single field of a
// single record, so it goes through content.LogValue: newline, carriage return, tab and ESC come
// out as two visible characters each and every other control as \uXXXX, which is what keeps a name
// from forging a row of the table or returning the cursor over what was already printed. The second
// sees the rendered line, which is structure this program wrote, so it goes through
// content.Terminal: that one deletes escape sequences and leaves newline and tab alone, because
// deleting them there would destroy the layout the format string just built.
//
// Running them in this order is also what keeps the table in `peart user list` aligned: fmt pads
// %-20s by the width of what it is given, so a value escaped before formatting is padded at the
// width it will actually occupy.
//
// The second pass stays because it is the catch-all for a value the first one cannot reach:
// sanitisedArgs switches on string and error, so a struct under %v, a Stringer under %v or %s, and
// a []byte under %s all arrive at fmt with their control bytes intact. Those three are the vectors,
// measured, because the shape is what tells whoever writes the test for it which type to use: %v
// over a []byte renders "[27 91 50 74 120]" and is the one shape of the four that cannot carry a
// control byte at all, while %s over that same []byte renders it whole, which is what `peart
// config` does with the YAML it marshals. On what the first pass already escaped the second is a
// no-op.
//
// Escaping rather than deleting is the deliberate half of the choice. The operator sees that the
// name carries a control sequence instead of seeing a name quietly shortened, which is the same
// reason the package refuses to silence a payload anywhere else.
//
// Neither function touches a printable rune, so an accented or double-width name stays readable:
// these exist to neutralise control sequences, not to reduce text to ASCII.
//
// Write errors are discarded. out is either the process's own stdout or stderr or, in tests, an
// in-memory buffer; there is no recovery a command could attempt for a failed write to either one,
// and a diagnostic tool that aborted mid-report because its own output stream misbehaved would hide
// whatever it had already found.
func writeln(out io.Writer, s string) {
	writef(out, "%s\n", s)
}

func writef(out io.Writer, format string, args ...any) {
	_, _ = io.WriteString(out, content.Terminal(fmt.Sprintf(format, sanitisedArgs(args)...)))
}

// sanitisedArgs returns args with every string and error value escaped for a one-record-per-line
// sink, in a fresh slice so a caller that passed its own slice through ... keeps the one it owns.
//
// Only string and error are converted, because those are the two shapes a value from the database
// arrives in at a print site here; a number or a bool cannot carry a control sequence, and leaving
// them untouched is what keeps %d and %t working. An error's text is escaped the same way, which
// folds a multi-line message into one record rather than letting it forge several.
func sanitisedArgs(args []any) []any {
	clean := make([]any, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case string:
			clean[i] = content.LogValue(v)
		case error:
			clean[i] = content.LogValue(v.Error())
		default:
			clean[i] = a
		}
	}
	return clean
}
