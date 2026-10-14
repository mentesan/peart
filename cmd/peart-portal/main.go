// SPDX-License-Identifier: AGPL-3.0-only

// Command peart-portal runs the PEART client facing surface: the read only API under
// /portal/api/v1 and, embedded in the same binary, the client interface that consumes it.
package main

import (
	"fmt"
	"io"
	"os"

	// The IANA timezone database, carried in the binary. The production image is
	// gcr.io/distroless/static-debian12 (Dockerfile), which ships no zoneinfo at all, so without
	// this every time.LoadLocation fails there and the engagement's own timezone -- validated on
	// write and printed beside the test window in the report the client receives -- could neither
	// be checked nor resolved (task THE-WINDOW-SAYS-WHICH-CLOCK-IT-MEANS). Blank import because
	// nothing calls it: it registers itself as the fallback time uses when the system has no
	// database, which on a developer machine is never and in production is always. A few hundred
	// kilobytes of binary, paid once.
	_ "time/tzdata"
)

// version identifies the build. It is overwritten at build time via -ldflags; see the Makefile.
var version = "dev"

// command is one subcommand: the name the user types, the one-line summary `peart-portal help`
// prints, and the function that runs it. The dispatch loop and the help text are both generated
// from this slice, so a new subcommand cannot be reachable and undocumented at the same time.
//
// This mirrors cmd/peart/main.go rather than living in a package both import: these are two
// independent programs, each owning its own command-line interface, and an internal/cli that
// existed only to format two lists would be coupling with nothing bought by it.
type command struct {
	name    string
	summary string
	run     func(args []string) int
}

// commands is the whole surface of this binary. One entry today; the table is what keeps a second
// one from arriving dispatchable and undocumented.
var commands = []command{
	{"serve", "Run the client portal: read-only API under /portal/api/v1 and the client interface", cmdServe},
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run dispatches args, writing help to stdout and usage errors to stderr. Separated from main so
// the help and dispatch behaviour is testable without a subprocess: main itself only ever exits
// with what this returns.
//
// Help that was asked for goes to stdout and exits 0; help shown because the invocation was wrong
// goes to stderr and exits 2.
//
// Write errors are discarded throughout: stdout and stderr are the process's own streams, and a
// program whose help could not be printed has nowhere left to report that it could not print help.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	case "version", "-v", "--version":
		_, _ = fmt.Fprintln(stdout, "peart-portal "+version)
		return 0
	}
	for _, c := range commands {
		if c.name == args[0] {
			return c.run(args[1:])
		}
	}
	_, _ = fmt.Fprintf(stderr, "peart-portal: unknown command %q\n"+
		"Run 'peart-portal help' for the list of commands.\n", args[0])
	return 2
}

// printUsage writes the command list to w. The name column is measured from the table's own longest
// name rather than set to a hand-written width, so adding a longer command realigns the whole list
// instead of pushing one row out of the column.
//
// Write errors are discarded for the reason run()'s own doc comment gives.
func printUsage(w io.Writer) {
	_, _ = fmt.Fprintf(w, "peart-portal %s\n\nusage: peart-portal <command> [flags]\n\ncommands:\n", version)
	width := len("version")
	for _, c := range commands {
		if len(c.name) > width {
			width = len(c.name)
		}
	}
	for _, c := range commands {
		_, _ = fmt.Fprintf(w, "  %-*s  %s\n", width, c.name, c.summary)
	}
	_, _ = fmt.Fprintf(w, "  %-*s  %s\n", width, "help", "Print this message")
	_, _ = fmt.Fprintf(w, "  %-*s  %s\n", width, "version", "Print the build version")
	_, _ = fmt.Fprintln(w, "\nRun 'peart-portal <command> -h' for a command's own flags.")
}
