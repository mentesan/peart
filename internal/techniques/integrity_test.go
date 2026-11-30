// SPDX-License-Identifier: AGPL-3.0-only

package techniques

import (
	"fmt"
	"io/fs"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/mentesan/peart/catalogs"
	"github.com/mentesan/peart/internal/framework"
)

// validAppliesTo is the closed set Technique.AppliesTo entries must come from.
var validAppliesTo = map[string]bool{"web": true, "rest_api": true, "graphql": true}

// loadTestFiles is every integrity test's own shared entry point: Load's real, embedded files, with
// no allowance for an empty result -- a techniques catalogue with zero files would make every check
// below pass trivially, which is a bug, not something to tolerate silently.
func loadTestFiles(t *testing.T) []File {
	t.Helper()
	files, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("Load returned no technique files")
	}
	return files
}

// TestPerFileIntegrity is table-driven over every loaded file: schema, locale, id uniqueness,
// applies_to values, the seven translatable fields, references and mappings, each checked
// independently so one file's own failures never hide another's.
func TestPerFileIntegrity(t *testing.T) {
	files := loadTestFiles(t)
	for _, f := range files {
		t.Run(fmt.Sprintf("%s-%s-%s", f.Family, f.Version, f.Locale), func(t *testing.T) {
			if f.Schema != SupportedSchema {
				t.Errorf("schema = %q, want %q", f.Schema, SupportedSchema)
			}
			if strings.TrimSpace(f.Locale) == "" {
				t.Error("locale is empty")
			}

			seen := make(map[string]bool, len(f.Techniques))
			for _, tc := range f.Techniques {
				if seen[tc.ID] {
					t.Errorf("technique id %q appears more than once", tc.ID)
				}
				seen[tc.ID] = true

				for _, kind := range tc.AppliesTo {
					if !validAppliesTo[kind] {
						t.Errorf("technique %q: applies_to has unrecognized value %q", tc.ID, kind)
					}
				}

				checkNonEmptyString(t, tc.ID, "objective", tc.Objective)
				checkNonEmptyString(t, tc.ID, "secure_behavior", tc.SecureBehavior)
				checkNonEmptyString(t, tc.ID, "safety", tc.Safety)
				checkNonEmptyString(t, tc.ID, "remediation", tc.Remediation)
				checkNonEmptyList(t, tc.ID, "requirements", tc.Requirements)
				checkNonEmptyList(t, tc.ID, "procedure", tc.Procedure)
				checkNonEmptyList(t, tc.ID, "evidence", tc.Evidence)

				for i, ref := range tc.References {
					if ref.Title == "" {
						t.Errorf("technique %q: reference %d has no title", tc.ID, i)
					}
					if ref.URL == "" {
						t.Errorf("technique %q: reference %d has no url", tc.ID, i)
					}
				}

				for i, m := range tc.Mappings {
					switch m.Framework {
					case "WSTG", "ASVS", "APISEC":
						if m.ID == "" {
							t.Errorf("technique %q: mapping %d (%s) has no id", tc.ID, i, m.Framework)
						}
						if m.Version == "" {
							t.Errorf("technique %q: mapping %d (%s) has no version", tc.ID, i, m.Framework)
						}
						if m.Title != "" {
							t.Errorf("technique %q: mapping %d (%s) has a title, want it resolved from the framework catalogue instead",
								tc.ID, i, m.Framework)
						}
					case "CWE":
						if m.ID == "" {
							t.Errorf("technique %q: mapping %d (CWE) has no id", tc.ID, i)
						}
						if m.Title == "" {
							t.Errorf("technique %q: mapping %d (CWE) has no title", tc.ID, i)
						}
					default:
						t.Errorf("technique %q: mapping %d has unrecognized framework %q", tc.ID, i, m.Framework)
					}
				}
			}
		})
	}
}

// checkNonEmptyString reports a translatable string field left blank.
func checkNonEmptyString(t *testing.T, techID, field, value string) {
	t.Helper()
	if strings.TrimSpace(value) == "" {
		t.Errorf("technique %q: %s is empty", techID, field)
	}
}

// checkNonEmptyList reports a translatable list field with no entries, or an entry that is itself
// blank.
func checkNonEmptyList(t *testing.T, techID, field string, values []string) {
	t.Helper()
	if len(values) == 0 {
		t.Errorf("technique %q: %s has no entries", techID, field)
		return
	}
	for i, v := range values {
		if strings.TrimSpace(v) == "" {
			t.Errorf("technique %q: %s entry %d is empty", techID, field, i)
		}
	}
}

// codeCheckedFamily maps a technique mapping's own short Framework name to the bundled framework
// catalogue's own Family that can resolve it. CWE is deliberately absent: this codebase carries no
// bundled CWE catalogue to resolve a CWE mapping against, only the title already written into the
// mapping itself (checked by TestPerFileIntegrity above).
var codeCheckedFamily = map[string]string{
	"WSTG": "owasp-wstg", "ASVS": "owasp-asvs", "APISEC": "owasp-api-security-top-10",
}

// TestMappingsResolveAgainstFrameworkCatalogues is table-driven over every WSTG/ASVS/APISEC mapping
// in every loaded technique file: each one must name an id that actually exists in the matching
// bundled framework catalogue (catalogs.FS, parsed the same way internal/httpapi.parseBundledCatalogues
// parses it, through internal/framework.Import). Every offender is collected and reported together,
// rather than stopping at the first one, so a reviewer sees the whole gap in one run.
func TestMappingsResolveAgainstFrameworkCatalogues(t *testing.T) {
	files := loadTestFiles(t)

	codesByFamily := make(map[string]map[string]bool)
	entries, err := fs.ReadDir(catalogs.FS, ".")
	if err != nil {
		t.Fatalf("ReadDir catalogs.FS: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := fs.ReadFile(catalogs.FS, entry.Name())
		if err != nil {
			t.Fatalf("ReadFile %s: %v", entry.Name(), err)
		}
		cat, err := framework.Import(data)
		if err != nil {
			t.Fatalf("framework.Import %s: %v", entry.Name(), err)
		}
		codes := codesByFamily[cat.Family]
		if codes == nil {
			codes = make(map[string]bool)
			codesByFamily[cat.Family] = codes
		}
		for _, category := range cat.Categories {
			for _, tc := range category.Tests {
				codes[tc.Code] = true
			}
		}
	}

	var missing []string
	for _, f := range files {
		for _, tc := range f.Techniques {
			for _, m := range tc.Mappings {
				family, ok := codeCheckedFamily[m.Framework]
				if !ok {
					continue
				}
				if !codesByFamily[family][m.ID] {
					missing = append(missing, fmt.Sprintf("%s/%s (%s): technique %s references %s %s, not found in %s",
						f.Family, f.Version, f.Locale, tc.ID, m.Framework, m.ID, family))
				}
			}
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("%d unresolved mapping(s):\n%s", len(missing), strings.Join(missing, "\n"))
	}
}

// frozenTechnique is Technique's own frozen spine projected out on its own: every field that must
// stay byte-for-byte identical across every locale translating the same technique.
type frozenTechnique struct {
	ID         string
	Title      string
	AppliesTo  []string
	Keywords   []string
	References []Reference
	Mappings   []Mapping
}

// frozenProjection extracts tc's own frozen spine, leaving out the seven translatable fields.
func frozenProjection(tc Technique) frozenTechnique {
	return frozenTechnique{
		ID: tc.ID, Title: tc.Title, AppliesTo: tc.AppliesTo, Keywords: tc.Keywords,
		References: tc.References, Mappings: tc.Mappings,
	}
}

// idSet returns the set of technique ids m's own keys name.
func idSet(m map[string]Technique) map[string]bool {
	set := make(map[string]bool, len(m))
	for id := range m {
		set[id] = true
	}
	return set
}

// TestFrozenSpineMatchesAcrossLocales is table-driven over every (family, version) group discovered
// by glob, not by a fixed locale list, so a sibling file (e.g. peart-techniques-1.0-pt-br.yaml) comes
// under this guard automatically the moment it exists on disk. A group with only one locale file --
// today's actual state, English only -- has nothing to compare and passes trivially; the moment a
// second locale joins the same (family, version), this starts checking that its own technique id set
// matches the first locale's, and that every shared id's own frozen spine (id, title, applies_to,
// keywords, references, mappings) is deep-equal between the two.
func TestFrozenSpineMatchesAcrossLocales(t *testing.T) {
	files := loadTestFiles(t)

	type groupKey struct{ family, version string }
	groups := make(map[groupKey][]File)
	for _, f := range files {
		key := groupKey{f.Family, f.Version}
		groups[key] = append(groups[key], f)
	}

	for key, group := range groups {
		t.Run(fmt.Sprintf("%s-%s", key.family, key.version), func(t *testing.T) {
			if len(group) < 2 {
				t.Skipf("only one locale file for %s %s so far, nothing to compare yet", key.family, key.version)
			}

			byLocale := make(map[string]map[string]Technique, len(group))
			for _, f := range group {
				m := make(map[string]Technique, len(f.Techniques))
				for _, tc := range f.Techniques {
					m[tc.ID] = tc
				}
				byLocale[f.Locale] = m
			}

			locales := make([]string, 0, len(byLocale))
			for locale := range byLocale {
				locales = append(locales, locale)
			}
			sort.Strings(locales)
			base := locales[0]
			baseIDs := idSet(byLocale[base])

			for _, locale := range locales[1:] {
				if !reflect.DeepEqual(baseIDs, idSet(byLocale[locale])) {
					t.Errorf("technique id set for locale %q does not match locale %q's own", locale, base)
				}
				for id, baseTech := range byLocale[base] {
					otherTech, ok := byLocale[locale][id]
					if !ok {
						continue // Already reported by the id-set check above.
					}
					if !reflect.DeepEqual(frozenProjection(baseTech), frozenProjection(otherTech)) {
						t.Errorf("technique %q: frozen spine differs between locale %q and %q", id, base, locale)
					}
				}
			}
		})
	}
}
