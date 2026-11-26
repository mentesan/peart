// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"io"

	"github.com/mentesan/peart/internal/content"
)

// writef is how serve, the one command here that opens the database, writes to a terminal, and it
// neutralises control sequences in everything that goes out. The reasoning, the boundary the
// cli-escape-guard draws, and why the two passes use different functions, content.LogValue over the
// interpolated value and content.Terminal over the rendered line, are all cmd/peart/output.go's.
//
// It is repeated here rather than shared because these are two separate main packages and neither
// can import the other. A shared package whose whole content is one four-line function would buy
// one copy back at the price of a package that exists for nothing else, and the copy here is what
// lets the cli-escape-guard hold for both binaries with nothing to except.
//
// There is deliberately no writeln twin of cmd/peart's: nothing here writes a bare line today, and
// a function with no caller is the defect this whole change exists to fix.
//
// What this binary prints today is addresses, paths and errors, never a content field. That is a
// property of the commands it has now, not a reason to leave the writes unsanitised: the guard has
// to hold for the command somebody adds next.
func writef(out io.Writer, format string, args ...any) {
	_, _ = io.WriteString(out, content.Terminal(fmt.Sprintf(format, sanitisedArgs(args)...)))
}

// sanitisedArgs returns args with every string and error value escaped for a one-record-per-line
// sink, in a fresh slice so a caller that passed its own slice through ... keeps the one it owns.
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
