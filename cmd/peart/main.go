// SPDX-License-Identifier: AGPL-3.0-only

// Command peart runs the PEART internal surface: the API under /api/v1 and, embedded in the same
// binary, the pentester interface that consumes it exclusively.
package main

import (
	"fmt"
	"io"
	"os"
)

// version identifies the build. It is overwritten at build time via -ldflags; see the Makefile.
var version = "dev"

// command is one subcommand: the name the user types, the one-line summary `peart help` prints, and
// the function that runs it. The dispatch loop and the help text are both generated from this
// slice, so a new subcommand cannot be reachable and undocumented at the same time -- the failure
// this table exists to make impossible. TestDispatchGoesOnlyThroughTheTable holds the "only" half
// of that: run()'s own switch answers help and version, and nothing else.
type command struct {
	name    string
	summary string
	run     func(args []string) int
}

// commands is the whole surface of this binary, in the order `peart help` prints it: the everyday
// operational ones first, the repository gates (run by the Makefile, rarely by hand) last.
var commands = []command{
	{"serve", "Run the internal surface: API under /api/v1 and the pentester interface", cmdServe},
	{"migrate", "Apply pending migrations, then import the bundled techniques and methodologies", cmdMigrate},
	{"seed", "Populate a fictional engagement for evaluation, screenshots and bug reports", cmdSeed},
	{"user", "Create, list, deactivate a user account or reset its TOTP enrolment", cmdUser},
	{"config", "Print the effective configuration, with every sensitive value masked", cmdConfig},
	{"backup", "Write a consistent encrypted backup of database, evidence and renditions", cmdBackup},
	{"backup-roundtrip", "Back up and restore into temporary directories, proving the cycle works", cmdBackupRoundtrip},
	{"fsck", "Report missing evidence, hash mismatches and derived state that has drifted", cmdFsck},
	{"export-key", "Export the master key for escrow, with explicit confirmation", cmdExportKey},
	{"spec-diff", "Diff the OpenAPI contracts against the registered routes and the schema", cmdSpecDiff},
	{"portal-fieldcheck", "Check the portal contract's fields against the reviewed allowlist", cmdPortalFieldCheck},
	{"i18n-check", "Report translation gaps against en.json, failing for locales listed COMPLETE", cmdI18nCheck},
	{"severity-rank-check", "Check the portal's gravity table against the contract", cmdSeverityRankCheck},
	{"tracked-binary-check", "Refuse any tracked file that is a compiled executable", cmdTrackedBinaryCheck},
	{"js-syntax", "Parse every application JS module, catching a syntax error before the browser suite", cmdJSSyntax},
	{"sbom-merge-frontend", "Fold the vendored front-end into the CycloneDX SBOM", cmdSbomMergeFrontend},
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run dispatches args, writing help to stdout and usage errors to stderr. Separated from main so
// the help and dispatch behaviour is testable without a subprocess: main itself only ever exits
// with what this returns.
//
// Help that was asked for goes to stdout and exits 0; help shown because the invocation was wrong
// goes to stderr and exits 2. A script that pipes `peart help` gets the list, and one that checks
// the exit code can still tell a request from a mistake.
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
		_, _ = fmt.Fprintln(stdout, "peart "+version)
		return 0
	}
	for _, c := range commands {
		if c.name == args[0] {
			return c.run(args[1:])
		}
	}
	_, _ = fmt.Fprintf(stderr, "peart: unknown command %q\nRun 'peart help' for the list of commands.\n", args[0])
	return 2
}

// printUsage writes the command list to w. The name column is measured from the table's own longest
// name rather than set to a hand-written width, so adding a longer command realigns the whole list
// instead of pushing one row out of the column.
//
// Write errors are discarded for the reason run()'s own doc comment gives.
func printUsage(w io.Writer) {
	_, _ = fmt.Fprintf(w, "peart %s\n\nusage: peart <command> [flags]\n\ncommands:\n", version)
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
	_, _ = fmt.Fprintln(w, "\nRun 'peart <command> -h' for a command's own flags.")
}
