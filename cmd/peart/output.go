// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"io"

	"github.com/mentesan/peart/internal/content"
)

// writeln and writef are how every command that can reach the database writes to a terminal, and
// they strip terminal escape sequences from everything that goes out.
//
// "Can reach the database" is the boundary the cli-escape-guard enforces, and it is narrower than
// the binary: the repository-checking commands (store-mode-check, emdash and the rest) still print
// through fmt directly, because what they read is the source tree and not a database, and the
// findings they print quote the offending text with %q, which renders an escape as its own letters.
// A command that opens the database and prints through fmt is what the guard refuses.
//
// The sanitisation lives here, at the write boundary, rather than at the call sites that happen to
// print a value read from the database: docs/security.md section 4.2 requires control sequences
// gone before any content from the database reaches a terminal, and a rule each future command has
// to remember is a rule that holds until the next command is written. A display name carrying ANSI
// sequences can clear the screen and print a convincing fake prompt to whoever runs an
// administrative command, which is a path to inducing operator error, and content.Terminal is the
// function that has always existed for exactly this and had no caller at all until this change.
//
// Arguments are sanitised before formatting, and the rendered line again afterwards, which is two
// passes for two different reasons. The first is what keeps the table in `peart user list` aligned:
// fmt pads %-20s by the width of what it is given, so stripping the escapes after padding would
// leave that row short by however many bytes the payload spent and push every column after it out
// of line. The second is the catch-all for a value this code cannot see into, a struct or a
// []byte rendered by %v, and it is a no-op on bytes the first pass already cleaned.
//
// content.Terminal keeps tab, newline and carriage return, so the column layout and multi-line
// error text survive, and keeps every printable rune, so an accented or double-width name stays
// readable: this function exists to kill escape sequences, not to reduce text to ASCII.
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

// sanitisedArgs returns args with every string and error value stripped of escape sequences, in a
// fresh slice so a caller that passed its own slice through ... keeps the one it owns.
//
// Only string and error are converted, because those are the two shapes a value from the database
// arrives in at a print site here; a number or a bool cannot carry an escape sequence, and leaving
// them untouched is what keeps %d and %t working.
func sanitisedArgs(args []any) []any {
	clean := make([]any, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case string:
			clean[i] = content.Terminal(v)
		case error:
			clean[i] = content.Terminal(v.Error())
		default:
			clean[i] = a
		}
	}
	return clean
}
