// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/mentesan/peart/internal/crypto"
)

// exportKeyWarning is printed to stderr on every export-key invocation, successful or not: the
// explicit warning docs/security.md section 7.3 requires alongside the export command itself, "com
// aviso claro de que a perda da chave significa perda de todas as evidências."
const exportKeyWarning = `WARNING: this prints the installation's master identity: the secret that every
engagement's encryption key is ultimately wrapped by. Anyone who has it can decrypt every piece of
evidence this installation holds. If it leaks, every engagement is compromised. If it is lost with
no other copy, every encrypted engagement is unrecoverable -- there is no recovery mechanism, by
design. Store the exported value somewhere separate from this installation's own backups.`

// cmdExportKey parses the export-key subcommand's flags and hands the work to runExportKey.
//
// A thin shell over a function that takes its writers, the same shape compose-isolation-check,
// ci-parity-check and handbook-modes-check already use. Here the reason is sharper than consistency:
// this is the command that prints the master identity, and the one assertion worth having about it is
// that the secret reaches stdout on the success path and nothing reaches stdout on any other. A test
// cannot make that assertion against os.Stdout without swapping a package-level variable, and a swap
// that is not undone because the test failed halfway leaves the rest of the run writing somewhere
// else. The shape exists for testability; a new subcommand that needs no output test does not need it.
func cmdExportKey(args []string) int {
	fs := flag.NewFlagSet("export-key", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	keyPath := fs.String("key", "", "path to the master identity file (required)")
	confirm := fs.Bool("confirm", false, "required: acknowledges that losing this key means losing every evidence file")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	return runExportKey(*keyPath, *confirm, os.Stdout, os.Stderr)
}

// runExportKey refuses, or prints the master identity to out with the mandatory warning on errOut.
//
// The two streams are the design and not an accident: the secret goes to stdout because it has to be
// redirectable into a file or a secret manager, and the warning goes to stderr so it cannot
// contaminate that redirection. Nothing but the secret is ever written to out, on any path -- that is
// the property the tests are there to hold, because a refactor that lets an error message out through
// the same stream is a refactor that corrupts whatever the operator redirected it into, and one that
// lets the key out through a refusal path is worse than that.
func runExportKey(keyPath string, confirm bool, out, errOut io.Writer) int {
	if keyPath == "" {
		_, _ = fmt.Fprintln(errOut, "export-key: -key is required")
		return 2
	}
	if !confirm {
		_, _ = fmt.Fprintln(errOut, exportKeyWarning)
		_, _ = fmt.Fprintln(errOut, "\nexport-key: refusing to print the key without -confirm")
		return 2
	}

	identity, err := crypto.LoadMasterIdentity(keyPath)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "export-key: %v\n", err)
		return 2
	}

	_, _ = fmt.Fprintln(errOut, exportKeyWarning)
	_, _ = fmt.Fprintln(out, identity.ExportUnsafe())
	return 0
}
