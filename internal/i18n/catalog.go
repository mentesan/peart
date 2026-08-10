package i18n

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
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
