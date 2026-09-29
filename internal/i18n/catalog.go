// SPDX-License-Identifier: AGPL-3.0-only

package i18n

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// DefaultLocale is the interface's own default and fallback (docs/prd.md section 16: "idioma
// padrão inglês"). Every locale file is checked against DefaultLocale's own catalogue for
// completeness; DefaultLocale's own file is the one no other file may be checked against, since it
// is the reference, not a translation of anything.
const DefaultLocale = "en"

// Catalog is one locale's interface string catalogue: key -> translated text. The key namespace
// (dotted, e.g. "loginForm.title", "severity.critical") is a convention this package does not
// itself enforce; nothing about the JSON format requires it.
type Catalog map[string]string

// Parse decodes data as one locale's catalogue file: a flat JSON object of string to string.
// Unlike framework.Import (task 9.1), this is deliberately not a hostile-input-hardened parser --
// every catalogue file lives in locales/, reviewed in a PR before it reaches an installation at
// all, the same trust boundary docs/framework-format.md draws around every other file in this
// codebase's own repository versus a file an end user uploads at runtime.
func Parse(data []byte) (Catalog, error) {
	var cat Catalog
	if err := json.Unmarshal(data, &cat); err != nil {
		return nil, fmt.Errorf("i18n: parse catalogue: %w", err)
	}
	return cat, nil
}

// Load reads and parses locale+".json" from fsys -- normally locales.FS, injected rather than
// imported directly, the same dependency-injection shape every other embedded-filesystem consumer
// in this codebase already uses (internal/httpapi.RegisterWebUIRoutes, internal/portal's own
// counterpart).
func Load(fsys fs.FS, locale string) (Catalog, error) {
	data, err := fs.ReadFile(fsys, locale+".json")
	if err != nil {
		return nil, fmt.Errorf("i18n: read locale %q: %w", locale, err)
	}
	return Parse(data)
}

// AvailableLocales returns every locale fsys carries a catalogue for -- normally locales.FS -- one
// entry per *.json file, sorted, DefaultLocale always among them since locales.FS always embeds
// en.json. This is the single source of truth for "which locale is this installation prepared to
// speak," used both to validate a caller's own choice server-side and to offer exactly the same
// list to a language picker client-side, so the two can never drift the way a hardcoded list in
// each place eventually would.
func AvailableLocales(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("i18n: read locales directory: %w", err)
	}
	var locales []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		locales = append(locales, strings.TrimSuffix(e.Name(), ".json"))
	}
	sort.Strings(locales)
	return locales, nil
}

// MissingKeys returns every key present in reference but absent from catalog, sorted for a stable,
// readable report. reference is normally the DefaultLocale catalogue: docs/prd.md section 16 says
// a key missing from a translation falls back to English, which only makes sense, and only stays
// complete, if English itself never has a gap to fall back from.
func MissingKeys(reference, catalog Catalog) []string {
	var missing []string
	for key := range reference {
		if _, ok := catalog[key]; !ok {
			missing = append(missing, key)
		}
	}
	sort.Strings(missing)
	return missing
}
