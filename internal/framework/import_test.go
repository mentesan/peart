// SPDX-License-Identifier: AGPL-3.0-only

package framework

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// seedCataloguePath is the catalogue shipped with every installation
// (docs/framework-format.md section 7), read from disk rather than embedded in a fixture string so
// this test fails the moment the real file itself stops parsing, not only a copy of it.
const seedCataloguePath = "../../catalogs/peart-web-baseline-1.0-en.yaml"

func readSeedCatalogue(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(seedCataloguePath))
	if err != nil {
		t.Fatalf("read seed catalogue: %v", err)
	}
	return data
}

func TestImportSeedCatalogue(t *testing.T) {
	cat, err := Import(readSeedCatalogue(t))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if cat.Schema != SupportedSchema {
		t.Errorf("Schema = %q, want %q", cat.Schema, SupportedSchema)
	}
	if cat.Family != "peart-web-baseline" {
		t.Errorf("Family = %q, want peart-web-baseline", cat.Family)
	}
	if cat.Version != "1.0" {
		t.Errorf("Version = %q, want %q (a string, not a float)", cat.Version, "1.0")
	}
	if len(cat.Categories) == 0 {
		t.Fatal("no categories parsed from the seed catalogue")
	}
	if cat.Categories[0].Code != "RECON" {
		t.Errorf("first category code = %q, want RECON (document order preserved)", cat.Categories[0].Code)
	}
}

// mustImportShippedCatalogue is TestImportSeedCatalogue's assertion, reused by each derived
// catalogue's own test (tasks 9.3, 9.4): every file catalogs/ ships has to keep passing this
// package's own importer, not just at the moment its converter wrote it.
func mustImportShippedCatalogue(t *testing.T, path, wantFamily, wantVersion string) {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	cat, err := Import(data)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if cat.Family != wantFamily {
		t.Errorf("Family = %q, want %q", cat.Family, wantFamily)
	}
	if cat.Version != wantVersion {
		t.Errorf("Version = %q, want %q", cat.Version, wantVersion)
	}
	if len(cat.Categories) == 0 {
		t.Error("no categories parsed")
	}
}

// TestImportShippedASVSCatalogue is task 9.3's own proof that its converter's real output
// (tools/asvs-import) keeps passing this package's importer.
func TestImportShippedASVSCatalogue(t *testing.T) {
	mustImportShippedCatalogue(t, "../../catalogs/owasp-asvs-5.0.0-en.yaml", "owasp-asvs", "5.0.0")
}

// TestImportShippedWSTGCatalogue is task 9.4's own proof that its converter's real output
// (tools/wstg-import) keeps passing this package's importer.
func TestImportShippedWSTGCatalogue(t *testing.T) {
	mustImportShippedCatalogue(t, "../../catalogs/owasp-wstg-4.2-en.yaml", "owasp-wstg", "4.2")
}

// minimalValidCatalogue is the smallest file every negative test below mutates one thing in, so
// each test isolates exactly the property it means to check.
const minimalValidCatalogue = `
schema: peart.framework/v1
family: test-family
version: "1.0"
locale: en
name: Test Catalogue
categories:
  - code: CAT1
    name: Category One
    tests:
      - code: T1
        title: First test
`

func TestImportAcceptsMinimalValidCatalogue(t *testing.T) {
	if _, err := Import([]byte(minimalValidCatalogue)); err != nil {
		t.Fatalf("Import: %v", err)
	}
}

func TestImportRejectsOversizedFile(t *testing.T) {
	oversized := make([]byte, MaxCatalogueBytes+1)
	_, err := Import(oversized)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func TestImportRejectsUnknownField(t *testing.T) {
	data := minimalValidCatalogue + "unexpected_field: surprise\n"
	_, err := Import([]byte(data))
	if !errors.Is(err, ErrUnknownField) {
		t.Fatalf("err = %v, want ErrUnknownField", err)
	}
}

func TestImportRejectsUnknownNestedField(t *testing.T) {
	data := strings.Replace(minimalValidCatalogue,
		"schema: peart.framework/v1",
		"schema: peart.framework/v1\nsource:\n  url: https://example.invalid\n  unexpected_nested: x",
		1,
	)
	_, err := Import([]byte(data))
	if !errors.Is(err, ErrUnknownField) {
		t.Fatalf("err = %v, want ErrUnknownField", err)
	}
}

func TestImportRejectsAnchorAndAlias(t *testing.T) {
	// A category defined once with an anchor, reused by alias for a second: exactly the
	// expansion vector docs/framework-format.md section 5 step 3 names, syntactically valid YAML
	// a strict-fields decoder would still walk into.
	data := `
schema: peart.framework/v1
family: test-family
version: "1.0"
locale: en
name: Test Catalogue
categories:
  - &cat1
    code: CAT1
    name: Category One
    tests:
      - code: T1
        title: First test
  - <<: *cat1
`
	_, err := Import([]byte(data))
	if !errors.Is(err, ErrAnchorOrAlias) {
		t.Fatalf("err = %v, want ErrAnchorOrAlias", err)
	}
}

func TestImportRejectsUnsupportedSchema(t *testing.T) {
	data := strings.Replace(minimalValidCatalogue, "schema: peart.framework/v1", "schema: peart.framework/v2", 1)
	_, err := Import([]byte(data))
	if !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("err = %v, want ErrUnsupportedSchema", err)
	}
	if !strings.Contains(err.Error(), SupportedSchema) {
		t.Errorf("err = %v, want it to name the supported schema %q", err, SupportedSchema)
	}
}

func TestImportRejectsMissingRequiredFields(t *testing.T) {
	cases := []struct {
		name string
		data string
	}{
		{"missing schema", strings.Replace(minimalValidCatalogue, "schema: peart.framework/v1\n", "", 1)},
		{"missing family", strings.Replace(minimalValidCatalogue, "family: test-family\n", "", 1)},
		{"missing version", strings.Replace(minimalValidCatalogue, `version: "1.0"`+"\n", "", 1)},
		{"missing locale", strings.Replace(minimalValidCatalogue, "locale: en\n", "", 1)},
		{"missing name", strings.Replace(minimalValidCatalogue, "name: Test Catalogue\n", "", 1)},
		{"missing category code", strings.Replace(minimalValidCatalogue, "code: CAT1", "code: \"\"", 1)},
		{"missing category name", strings.Replace(minimalValidCatalogue, "name: Category One", "name: \"\"", 1)},
		{"missing test code", strings.Replace(minimalValidCatalogue, "code: T1\n", "", 1)},
		{"missing test title", strings.Replace(minimalValidCatalogue, "title: First test\n", "", 1)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Import([]byte(c.data))
			if !errors.Is(err, ErrMissingField) && !errors.Is(err, ErrUnsupportedSchema) {
				t.Fatalf("err = %v, want ErrMissingField (or ErrUnsupportedSchema for the schema case)", err)
			}
		})
	}
}

func TestImportRejectsDuplicateCategoryCode(t *testing.T) {
	data := `
schema: peart.framework/v1
family: test-family
version: "1.0"
locale: en
name: Test Catalogue
categories:
  - code: CAT1
    name: Category One
    tests:
      - code: T1
        title: First test
  - code: CAT1
    name: Category One Again
    tests:
      - code: T2
        title: Second test
`
	_, err := Import([]byte(data))
	if !errors.Is(err, ErrDuplicateCode) {
		t.Fatalf("err = %v, want ErrDuplicateCode", err)
	}
}

func TestImportRejectsDuplicateTestCodeAcrossCategories(t *testing.T) {
	data := `
schema: peart.framework/v1
family: test-family
version: "1.0"
locale: en
name: Test Catalogue
categories:
  - code: CAT1
    name: Category One
    tests:
      - code: T1
        title: First test
  - code: CAT2
    name: Category Two
    tests:
      - code: T1
        title: Reused code from another category
`
	_, err := Import([]byte(data))
	if !errors.Is(err, ErrDuplicateCode) {
		t.Fatalf("err = %v, want ErrDuplicateCode (test codes are unique across the whole catalogue)", err)
	}
}

func TestImportRequiresAttributionWhenLicenceDemandsIt(t *testing.T) {
	data := strings.Replace(minimalValidCatalogue,
		"schema: peart.framework/v1",
		"schema: peart.framework/v1\nsource:\n  license: CC-BY-SA-4.0",
		1,
	)
	_, err := Import([]byte(data))
	if !errors.Is(err, ErrAttributionRequired) {
		t.Fatalf("err = %v, want ErrAttributionRequired", err)
	}
}

func TestImportAcceptsLicenceWithAttribution(t *testing.T) {
	data := strings.Replace(minimalValidCatalogue,
		"schema: peart.framework/v1",
		"schema: peart.framework/v1\nsource:\n  license: CC-BY-SA-4.0\n  attribution: Derived from Example, CC BY-SA 4.0.",
		1,
	)
	if _, err := Import([]byte(data)); err != nil {
		t.Fatalf("Import: %v", err)
	}
}

func TestImportAllowsNoAttributionForPublicDomainLicence(t *testing.T) {
	for _, licence := range []string{"CC0-1.0", "Unlicense"} {
		t.Run(licence, func(t *testing.T) {
			data := strings.Replace(minimalValidCatalogue,
				"schema: peart.framework/v1",
				"schema: peart.framework/v1\nsource:\n  license: "+licence,
				1,
			)
			if _, err := Import([]byte(data)); err != nil {
				t.Fatalf("Import: %v", err)
			}
		})
	}
}

func TestImportAllowsNoAttributionWhenNoLicenceDeclared(t *testing.T) {
	if _, err := Import([]byte(minimalValidCatalogue)); err != nil {
		t.Fatalf("Import: %v", err)
	}
}

func TestImportRejectsTooManyCategories(t *testing.T) {
	var b strings.Builder
	b.WriteString("schema: peart.framework/v1\nfamily: test-family\nversion: \"1.0\"\nlocale: en\nname: Test Catalogue\ncategories:\n")
	for i := 0; i <= MaxCategories; i++ {
		b.WriteString("  - code: CAT" + strconv.Itoa(i) + "\n    name: Category\n    tests: []\n")
	}
	_, err := Import([]byte(b.String()))
	if !errors.Is(err, ErrStructuralLimit) {
		t.Fatalf("err = %v, want ErrStructuralLimit", err)
	}
}

func TestImportRejectsOversizedTitleField(t *testing.T) {
	longTitle := strings.Repeat("a", MaxTitleBytes+1)
	data := strings.Replace(minimalValidCatalogue, "title: First test", "title: "+longTitle, 1)
	_, err := Import([]byte(data))
	if !errors.Is(err, ErrStructuralLimit) {
		t.Fatalf("err = %v, want ErrStructuralLimit", err)
	}
}

func TestImportRejectsTooManyTestCasesTotal(t *testing.T) {
	var b strings.Builder
	b.WriteString("schema: peart.framework/v1\nfamily: test-family\nversion: \"1.0\"\nlocale: en\nname: Test Catalogue\ncategories:\n  - code: CAT1\n    name: Category\n    tests:\n")
	for i := 0; i <= MaxTestCasesTotal; i++ {
		b.WriteString("      - code: T" + strconv.Itoa(i) + "\n        title: Test\n")
	}
	_, err := Import([]byte(b.String()))
	if !errors.Is(err, ErrStructuralLimit) {
		t.Fatalf("err = %v, want ErrStructuralLimit", err)
	}
}

// content.Validate's encoding-level checks (invalid UTF-8, a NUL byte) have no reachable test
// input through Import: gopkg.in/yaml.v3 already refuses both a non-UTF-8 byte sequence and a raw
// control character while decoding a scalar, before this package's own validation ever runs, at
// the same "not valid for this format" step a truncated document would also fail at. The calls
// stay in validateStructuralLimits as defense in depth and for consistency with every other
// content field in this codebase (content's own tests cover ErrInvalidUTF8 and
// ErrControlCharacter directly); size, the one property YAML does not itself bound, is what
// TestImportRejectsOversizedTitleField above actually exercises through this path.

// TestImportPreservesHostileContentVerbatim is CLAUDE.md invariant 4, applied to catalogue import:
// a title containing markup is stored exactly as written, never sanitised or stripped on the way
// in. Escaping happens only at output, per docs/security.md section 4.1 -- and title/description
// eventually render into the coverage annex, docs/framework-format.md section 5's own closing
// point.
func TestImportPreservesHostileContentVerbatim(t *testing.T) {
	const payload = "<script>alert(1)</script>"
	data := strings.Replace(minimalValidCatalogue, "title: First test", "title: "+payload, 1)
	cat, err := Import([]byte(data))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if cat.Categories[0].Tests[0].Title != payload {
		t.Errorf("title = %q, want the payload preserved verbatim: %q", cat.Categories[0].Tests[0].Title, payload)
	}
}
