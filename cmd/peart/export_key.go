// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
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

// cmdExportKey parses the export-key subcommand's flags and prints the master identity's raw key
// material to stdout, after the mandatory warning on stderr. It refuses to run without -confirm, so
// this never happens as the accidental result of a copy-pasted command line.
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
	if *keyPath == "" {
		fmt.Fprintln(os.Stderr, "export-key: -key is required")
		return 2
	}
	if !*confirm {
		fmt.Fprintln(os.Stderr, exportKeyWarning)
		fmt.Fprintln(os.Stderr, "\nexport-key: refusing to print the key without -confirm")
		return 2
	}

	identity, err := crypto.LoadMasterIdentity(*keyPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "export-key: %v\n", err)
		return 2
	}

	fmt.Fprintln(os.Stderr, exportKeyWarning)
	fmt.Println(identity.ExportUnsafe())
	return 0
}
