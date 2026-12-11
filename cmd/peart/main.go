// SPDX-License-Identifier: AGPL-3.0-only

// Command peart runs the PEART internal surface: the API under /api/v1 and, embedded in the same
// binary, the pentester interface that consumes it exclusively.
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

// command is one subcommand: the name the user types, the one-line summary `peart help` prints, and
// the function that runs it. The dispatch loop and the help text are both generated from this
// slice, so a new subcommand cannot be reachable and undocumented at the same time -- the failure
// this table exists to make impossible. TestDispatchGoesOnlyThroughTheTable holds the "only" half
// of that: run()'s own switch answers help and version, and nothing else.
type command struct {
	name    string
	summary string
	kind    commandKind
	run     func(args []string) int
}

// commandKind is what a command is for: running an installation, or checking this repository.
//
// A field rather than a position in the slice, which is where the distinction lived before. Position
// is right until someone inserts a line in the middle, and then it is quietly wrong with nothing to
// notice: the answer has to travel with the command.
//
// The zero value is deliberately invalid. A new command that forgets to say what it is would
// otherwise be filed under whichever kind happened to be first, which is the silent-default failure
// this tree keeps removing; TestCommandTableIsWellFormed refuses it instead.
type commandKind int

const (
	kindUnset commandKind = iota
	// kindOperating is a command someone runs against a PEART installation.
	kindOperating
	// kindChecking checks this repository rather than an installation, and is invoked by a Makefile
	// target rather than by a person.
	//
	// "This repository" and not "the source tree": site-stamp-check reads a file the published
	// documentation site serves, which is an artefact of this repository that does not live in it.
	// It is still this kind, because what decides the kind is who runs it and what it is for, and
	// nothing an installation does reaches any of these.
	kindChecking
)

// valid reports whether k is one of the declared kinds, which the zero value is not.
func (k commandKind) valid() bool { return k == kindOperating || k == kindChecking }

// commands is the whole surface of this binary, in the order `peart help` prints it within each of
// its two sections. The order here is still the order printed; what decides which section a command
// lands in is its own kind, not where it sits.
var commands = []command{
	{"serve", "Run the internal surface: API under /api/v1 and the pentester interface", kindOperating, cmdServe},
	{
		"migrate", "Apply pending migrations, then import the bundled techniques and methodologies",
		kindOperating, cmdMigrate,
	},
	{"seed", "Populate a fictional engagement for evaluation, screenshots and bug reports", kindOperating, cmdSeed},
	{"user", "Create, list, deactivate a user account or reset its TOTP enrolment", kindOperating, cmdUser},
	{"config", "Print the effective configuration, with every sensitive value masked", kindOperating, cmdConfig},
	{"backup", "Write a consistent encrypted backup of database, evidence and renditions", kindOperating, cmdBackup},
	{
		"backup-roundtrip", "Back up and restore into temporary directories, proving the cycle works",
		kindOperating, cmdBackupRoundtrip,
	},
	{"fsck", "Report missing evidence, hash mismatches and derived state that has drifted", kindOperating, cmdFsck},
	{"export-key", "Export the master key for escrow, with explicit confirmation", kindOperating, cmdExportKey},
	{"spec-diff", "Diff the OpenAPI contracts against the registered routes and the schema", kindChecking, cmdSpecDiff},
	{
		"portal-fieldcheck", "Check the portal contract's fields against the reviewed allowlist",
		kindChecking, cmdPortalFieldCheck,
	},
	{
		"i18n-check", "Report translation gaps against en.json, failing for locales listed COMPLETE",
		kindChecking, cmdI18nCheck,
	},
	{"severity-rank-check", "Check the portal's gravity table against the contract", kindChecking, cmdSeverityRankCheck},
	{"tracked-binary-check", "Refuse any tracked file that is a compiled executable", kindChecking, cmdTrackedBinaryCheck},
	{
		"undeclared-check", "Refuse a JS identifier that is referenced and declared nowhere",
		kindChecking, cmdUndeclaredCheck,
	},
	{
		"deployment-isolation-check", "Check the compose portal mounts neither evidence nor the key",
		kindChecking, cmdDeploymentIsolationCheck,
	},
	{
		"ci-parity-check", "Check every gate group is invoked by a CI workflow",
		kindChecking, cmdCIParityCheck,
	},
	{
		"store-mode-check", "Check every file write in internal/store names its mode",
		kindChecking, cmdStoreModeCheck,
	},
	{
		"job-ceiling-check", "Check every CI job declares a ceiling its own deadlines fit inside",
		kindChecking, cmdJobCeilingCheck,
	},
	{
		"action-pin-check", "Check every third-party action a workflow runs is pinned to a commit",
		kindChecking, cmdActionPinCheck,
	},
	{
		"checkout-credential-check", "Check every checkout step declares persist-credentials: false",
		kindChecking, cmdCheckoutCredentialCheck,
	},
	{
		"go-install-pin-check", "Check every tool a workflow installs with go install names a version",
		kindChecking, cmdGoInstallPinCheck,
	},
	{
		"image-platform-check", "Check the Dockerfile's build stage cross compiles instead of emulating",
		kindChecking, cmdImagePlatformCheck,
	},
	{
		"weasyprint-floor-check", "Check the WeasyPrint floor agrees across the three files that declare it",
		kindChecking, cmdWeasyprintFloorCheck,
	},
	{
		"route-authz-check", "Check every route's declared authorization against the reviewed baseline",
		kindChecking, cmdRouteAuthzCheck,
	},
	{
		"handbook-modes-check", "Check handbook mode commands against what the install creates",
		kindChecking, cmdHandbookModesCheck,
	},
	{
		"handbook-methodology-check", "Check the handbook against the one-methodology-per-engagement schema",
		kindChecking, cmdHandbookMethodologyCheck,
	},
	{
		"documented-procedure-check", "Check every copy of a release verification command says the same thing",
		kindChecking, cmdDocumentedProcedureCheck,
	},
	{
		"vuln-exception-check", "Judge govulncheck's findings against the dated exceptions file",
		kindChecking, cmdVulnExceptionCheck,
	},
	{
		"vuln-python-exception-check", "Judge pip-audit's findings against the dated exceptions file",
		kindChecking, cmdVulnPythonExceptionCheck,
	},
	{
		"js-syntax", "Parse every application JS module, catching a syntax error before the browser suite",
		kindChecking, cmdJSSyntax,
	},
	{"sbom-merge-frontend", "Fold the vendored front-end into the CycloneDX SBOM", kindChecking, cmdSbomMergeFrontend},
	{
		"site-stamp-check", "Check the published documentation site documents the latest release",
		kindChecking, cmdSiteStampCheck,
	},
	{
		"site-address-check", "Check every file that declares the documentation site's address agrees",
		kindChecking, cmdSiteAddressCheck,
	},
	{
		"subcommand-reach-check", "Check every checking subcommand is invoked by a target the gate reaches",
		kindChecking, cmdSubcommandReachCheck,
	},
	{
		"support-promise-check", "Check the support window promise lives in SECURITY.md and nowhere else",
		kindChecking, cmdSupportPromiseCheck,
	},
	{
		"pull-request-reach-check", "Check no workflow filters its pull_request trigger by path",
		kindChecking, cmdPullRequestReachCheck,
	},
	{
		"scheduled-group-check", "Check every group declared in .scheduled-groups runs on a schedule",
		kindChecking, cmdScheduledGroupCheck,
	},
	{
		"native-library-check", "Check every declarant of the renderer's native library list names the same set",
		kindChecking, cmdNativeLibraryCheck,
	},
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
	_, _ = fmt.Fprintf(w, "peart %s\n\nusage: peart <command> [flags]\n", version)

	// One width across both sections, measured over every name printed. Two independently measured
	// columns would line up within a section and step sideways between them, which reads as a
	// mistake to anyone scanning the page.
	width := len("version")
	for _, c := range commands {
		if len(c.name) > width {
			width = len(c.name)
		}
	}
	row := func(name, summary string) {
		_, _ = fmt.Fprintf(w, "  %-*s  %s\n", width, name, summary)
	}
	section := func(kind commandKind) {
		for _, c := range commands {
			if c.kind == kind {
				row(c.name, c.summary)
			}
		}
	}

	_, _ = fmt.Fprint(w, "\noperating an installation:\n")
	section(kindOperating)
	// help and version are printed here rather than from the table because run() answers them before
	// the table is consulted at all. They belong with the operating commands: they are the two a
	// person actually types without being told to.
	row("help", "Print this message")
	row("version", "Print the build version")

	// The note sits in the heading, unindented, rather than as an indented line above the commands:
	// anything indented like a row reads like a row, and TestHelpColumnIsMeasuredFromTheTable would
	// count it as one.
	_, _ = fmt.Fprint(w, "\nchecking this repository (these read the source tree, not an installation;\n")
	_, _ = fmt.Fprint(w, "the Makefile's targets are what run them, not you):\n")
	section(kindChecking)

	_, _ = fmt.Fprintln(w, "\nRun 'peart <command> -h' for a command's own flags.")
}
