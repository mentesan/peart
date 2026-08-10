package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/mentesan/peart/internal/i18n"
)

// cmdI18nCheck parses the i18n-check subcommand's flags and runs runI18nCheck against -locales.
// Task 9.5's own acceptance line asks for this "como aviso e não como bloqueio": unlike spec-diff
// or nullcheck, a missing translation key is never a reason to fail a build, only to print a
// warning a reviewer can see. cmdI18nCheck therefore always returns 0 unless the locales directory
// itself could not be read or a catalogue file fails to parse -- a real defect in the repository,
// not a translation gap.
func cmdI18nCheck(args []string) int {
	fs := flag.NewFlagSet("i18n-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	localesDir := fs.String("locales", "locales", "path to the directory holding en.json and every other locale catalogue")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	if err := runI18nCheck(*localesDir, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "i18n-check: %v\n", err)
		return 2
	}
	return 0
}

// runI18nCheck loads localesDir's own en.json as the reference catalogue (i18n.DefaultLocale) and
// every other "*.json" file beside it, reporting to out every key each translation is missing,
// sorted by locale then key for a stable, reviewable report. A locale catalogue with no gap at all
// prints nothing for itself, so a clean run's output is just the header line -- not silence, since
// silence here would be indistinguishable from a check that never ran.
func runI18nCheck(localesDir string, out, errOut io.Writer) error {
	reference, err := i18n.Load(os.DirFS(localesDir), i18n.DefaultLocale)
	if err != nil {
		return fmt.Errorf("load reference locale %q: %w", i18n.DefaultLocale, err)
	}

	entries, err := os.ReadDir(localesDir)
	if err != nil {
		return fmt.Errorf("read locales directory: %w", err)
	}

	writef(out, "i18n-check: comparing every locale against %q (%d keys)\n", i18n.DefaultLocale, len(reference))

	var locales []string
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		locale := entry.Name()[:len(entry.Name())-len(".json")]
		if locale == i18n.DefaultLocale {
			continue
		}
		locales = append(locales, locale)
	}
	sort.Strings(locales)

	for _, locale := range locales {
		catalog, err := i18n.Load(os.DirFS(localesDir), locale)
		if err != nil {
			return fmt.Errorf("load locale %q: %w", locale, err)
		}
		missing := i18n.MissingKeys(reference, catalog)
		if len(missing) == 0 {
			writef(out, "  %s: complete\n", locale)
			continue
		}
		writef(errOut, "  %s: missing %d key(s), falling back to %s:\n", locale, len(missing), i18n.DefaultLocale)
		for _, key := range missing {
			writef(errOut, "    - %s\n", key)
		}
	}
	return nil
}
