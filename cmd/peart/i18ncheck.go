// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mentesan/peart/internal/i18n"
)

// cmdI18nCheck parses the i18n-check subcommand's flags and runs runI18nCheck against -locales.
// Task 9.5 originally shipped this "como aviso e não como bloqueio": a missing translation key was
// never a reason to fail a build, only to print a warning. Task I18N-GATE narrows that: a locale
// listed in localesDir/COMPLETE (loadRequiredCompleteLocales' own doc comment has the full
// contract) has promised full parity with en.json and must never regress below it, so a gap in one
// of those now fails the build -- but a locale not on that list, including a brand-new language's
// first, deliberately partial PR (CONTRIBUTING.md's own "tradução parcial é aceita"), still only
// warns. cmdI18nCheck returns non-zero for either a locales directory that could not be read, a
// catalogue that fails to parse, or a listed locale with a real gap.
func cmdI18nCheck(args []string) int {
	fs := flag.NewFlagSet("i18n-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	localesDir := fs.String("locales", "locales", "path to the directory holding en.json and every other locale catalogue")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if err := runI18nCheck(*localesDir, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "i18n-check: %v\n", err)
		return 2
	}
	return 0
}

// loadRequiredCompleteLocales reads localesDir/COMPLETE, one locale code per line (blank lines and
// "#" comments ignored), and returns the set of locales that have promised full parity with
// en.json. A locale earns a place on this list once, deliberately, in the same review that closes
// its last gap -- the same reviewed-manifest shape as .line-length-allow -- never by inference from
// "was it 100% in a previous commit," which would make the gate depend on git history instead of
// the tree in front of it. A missing COMPLETE file means no locale is required complete yet, not a
// defect: most callers, including every table-driven test below, never need one.
func loadRequiredCompleteLocales(localesDir string) (map[string]bool, error) {
	// localesDir is always cmd/peart's own -locales CLI flag, read once at process startup, never
	// from an HTTP request -- CLAUDE.md invariant 17, the same reasoning internal/config.Load's own
	// G304 suppression documents.
	data, err := os.ReadFile(filepath.Join(localesDir, "COMPLETE")) //nolint:gosec // G304: CLI flag, see comment above
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read COMPLETE manifest: %w", err)
	}
	required := make(map[string]bool)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		required[line] = true
	}
	return required, nil
}

// runI18nCheck loads localesDir's own en.json as the reference catalogue (i18n.DefaultLocale) and
// every other "*.json" file beside it, reporting to out every key each translation is missing,
// sorted by locale then key for a stable, reviewable report. A locale catalogue with no gap at all
// prints nothing for itself, so a clean run's output is just the header line -- not silence, since
// silence here would be indistinguishable from a check that never ran. A locale named in
// localesDir/COMPLETE (loadRequiredCompleteLocales' own doc comment) that still has a gap is
// reported the same way but also turns into the returned error: task I18N-GATE's own gate, a
// listed locale must never regress below full parity. A locale absent from that list only ever
// warns, whatever its own gap -- see cmdI18nCheck's own doc comment for why that split exists.
func runI18nCheck(localesDir string, out, errOut io.Writer) error {
	reference, err := i18n.Load(os.DirFS(localesDir), i18n.DefaultLocale)
	if err != nil {
		return fmt.Errorf("load reference locale %q: %w", i18n.DefaultLocale, err)
	}

	entries, err := os.ReadDir(localesDir)
	if err != nil {
		return fmt.Errorf("read locales directory: %w", err)
	}

	required, err := loadRequiredCompleteLocales(localesDir)
	if err != nil {
		return err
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

	var regressed []string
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
		if required[locale] {
			regressed = append(regressed, locale)
		}
	}
	if len(regressed) > 0 {
		return fmt.Errorf(
			"locale(s) %s are listed in %s/COMPLETE but have missing keys; a listed locale must never"+
				" regress below full parity with %s",
			strings.Join(regressed, ", "), localesDir, i18n.DefaultLocale,
		)
	}
	return nil
}
