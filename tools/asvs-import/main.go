// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/mentesan/peart/internal/framework"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

func run(args []string, errOut *os.File) int {
	fs := flag.NewFlagSet("asvs-import", flag.ContinueOnError)
	fs.SetOutput(errOut)
	in := fs.String("in", "", "path to an official ASVS release's \"..._en.json\" asset (required)")
	out := fs.String("out", "", "path to write the resulting PEART catalogue file (required)")
	locale := fs.String("locale", "en", "catalogue locale (BCP 47)")
	retrieved := fs.String("retrieved", "", "conversion date to record in source.retrieved (e.g. 2026-08-10)."+
		" Left empty by default rather than defaulting to today: a converter that stamps the current date on"+
		" every run could never reproduce a prior run's output byte for byte.")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *in == "" || *out == "" {
		_, _ = fmt.Fprintln(errOut, "asvs-import: -in and -out are both required")
		fs.Usage()
		return 2
	}

	data, err := os.ReadFile(*in)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "asvs-import: %v\n", err)
		return 1
	}

	cat, err := Convert(data, options{locale: *locale, retrieved: *retrieved})
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "asvs-import: %v\n", err)
		return 1
	}

	// Import(Export(cat)) before writing anything: a converter that produced a file its own
	// project's importer refuses would be a broken tool nobody could actually use, and this is the
	// cheapest possible point to catch that.
	exported, err := framework.Export(cat)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "asvs-import: export: %v\n", err)
		return 1
	}
	if _, err := framework.Import(exported); err != nil {
		_, _ = fmt.Fprintf(errOut, "asvs-import: the converted catalogue does not pass its own importer's validation: %v\n", err)
		return 1
	}

	// Task SECURITY-MAKE-CHECK, gosec G306: 0o600, not 0o644 -- the exported catalogue is not
	// itself sensitive (a public ASVS export), but there is no reason for world-readable either,
	// and tightening it costs this tool's own operator nothing.
	if err := os.WriteFile(*out, exported, 0o600); err != nil {
		_, _ = fmt.Fprintf(errOut, "asvs-import: write %s: %v\n", *out, err)
		return 1
	}
	return 0
}
