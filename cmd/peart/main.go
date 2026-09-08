// Command peart runs the PEART internal surface: the API under /api/v1 and, embedded in the same
// binary, the pentester interface that consumes it exclusively.
package main

import (
	"fmt"
	"os"
)

// version identifies the build. It is overwritten at build time via -ldflags; see the Makefile.
var version = "dev"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: peart <command>")
		os.Exit(2)
	}

	switch os.Args[1] {
	case "version":
		fmt.Println("peart " + version)
	case "fsck":
		os.Exit(cmdFsck(os.Args[2:]))
	case "export-key":
		os.Exit(cmdExportKey(os.Args[2:]))
	case "user":
		os.Exit(cmdUser(os.Args[2:]))
	case "spec-diff":
		os.Exit(cmdSpecDiff(os.Args[2:]))
	case "portal-fieldcheck":
		os.Exit(cmdPortalFieldCheck(os.Args[2:]))
	case "sbom-merge-frontend":
		os.Exit(cmdSbomMergeFrontend(os.Args[2:]))
	case "i18n-check":
		os.Exit(cmdI18nCheck(os.Args[2:]))
	case "js-syntax":
		os.Exit(cmdJSSyntax(os.Args[2:]))
	case "seed":
		os.Exit(cmdSeed(os.Args[2:]))
	case "config":
		os.Exit(cmdConfig(os.Args[2:]))
	case "serve":
		os.Exit(cmdServe(os.Args[2:]))
	case "migrate":
		os.Exit(cmdMigrate(os.Args[2:]))
	case "backup":
		os.Exit(cmdBackup(os.Args[2:]))
	case "backup-roundtrip":
		os.Exit(cmdBackupRoundtrip(os.Args[2:]))
	default:
		fmt.Fprintf(os.Stderr, "peart: unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
}
