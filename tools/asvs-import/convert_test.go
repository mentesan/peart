// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/framework"
)

// realFixturePath is the real official ASVS 5.0.0 release JSON
// (https://github.com/OWASP/ASVS/releases/tag/v5.0.0_release, CC BY-SA 4.0), committed here so
// this tool is tested against the actual format it exists to parse, not a hand-written
// approximation of it that could drift from what OWASP actually publishes.
const realFixturePath = "testdata/OWASP_Application_Security_Verification_Standard_5.0.0_en.json"

func readRealFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(realFixturePath)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

// TestConvertIsDeterministic is this tool's own reason to exist, made concrete:
// docs/framework-format.md section 6, "rodar de novo sobre a mesma versão da fonte produz um
// arquivo byte a byte idêntico." Two independent conversions of the same input, exported
// separately, must be byte identical.
func TestConvertIsDeterministic(t *testing.T) {
	data := readRealFixture(t)
	opts := options{locale: "en", retrieved: "2026-08-10"}

	cat1, err := Convert(data, opts)
	if err != nil {
		t.Fatalf("Convert (first run): %v", err)
	}
	cat2, err := Convert(data, opts)
	if err != nil {
		t.Fatalf("Convert (second run): %v", err)
	}

	out1, err := framework.Export(cat1)
	if err != nil {
		t.Fatalf("Export (first run): %v", err)
	}
	out2, err := framework.Export(cat2)
	if err != nil {
		t.Fatalf("Export (second run): %v", err)
	}

	if !bytes.Equal(out1, out2) {
		t.Fatal("two conversions of the same source produced different bytes")
	}
}

// TestConvertProducesImportableCatalogue proves the output is not merely well formed YAML but
// actually passes framework.Import's own full validation -- the same check main.go itself runs
// before ever writing a file, exercised here directly against the real release.
func TestConvertProducesImportableCatalogue(t *testing.T) {
	cat, err := Convert(readRealFixture(t), options{locale: "en", retrieved: "2026-08-10"})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	exported, err := framework.Export(cat)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if _, err := framework.Import(exported); err != nil {
		t.Fatalf("Import(Export(Convert(real fixture))): %v", err)
	}
}

func TestConvertPreservesStableIdentifiersUnaltered(t *testing.T) {
	cat, err := Convert(readRealFixture(t), options{locale: "en"})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}

	var found *framework.TestCase
	for _, category := range cat.Categories {
		for i, tc := range category.Tests {
			if tc.Code == "V1.1.1" {
				found = &category.Tests[i]
			}
		}
	}
	if found == nil {
		t.Fatal("V1.1.1 not found in the converted catalogue: docs/framework-format.md section 3 requires the source's own stable identifier to survive unaltered")
	}
	if !strings.Contains(found.Title, "decoded or unescaped into a canonical form") {
		t.Errorf("V1.1.1 title = %q, does not look like the real ASVS requirement text", found.Title)
	}
}

func TestConvertFlattensChapterAndSectionIntoCategory(t *testing.T) {
	cat, err := Convert(readRealFixture(t), options{locale: "en"})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}

	var found *framework.Category
	for i, category := range cat.Categories {
		if category.Code == "V1.1" {
			found = &cat.Categories[i]
		}
	}
	if found == nil {
		t.Fatal("category V1.1 not found")
	}
	if !strings.Contains(found.Name, "Encoding and Sanitization") || !strings.Contains(found.Name, "Encoding and Sanitization Architecture") {
		t.Errorf("category V1.1 name = %q, want both the chapter and section name folded in", found.Name)
	}
}

func TestConvertSetsIdentityAndProvenance(t *testing.T) {
	cat, err := Convert(readRealFixture(t), options{locale: "pt-BR", retrieved: "2026-08-10"})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if cat.Family != "owasp-asvs" {
		t.Errorf("Family = %q, want owasp-asvs", cat.Family)
	}
	if cat.Version != "5.0.0" {
		t.Errorf("Version = %q, want 5.0.0 (read from the source file's own Version field)", cat.Version)
	}
	if cat.Locale != "pt-BR" {
		t.Errorf("Locale = %q, want the value passed in options, not a hardcoded default", cat.Locale)
	}
	if cat.Source.License != "CC-BY-SA-4.0" || cat.Source.Attribution == "" {
		t.Errorf("Source = %+v, want the CC BY-SA 4.0 licence with attribution set", cat.Source)
	}
	if cat.Source.Retrieved != "2026-08-10" {
		t.Errorf("Source.Retrieved = %q, want the value passed in options", cat.Source.Retrieved)
	}
	if cat.Source.Converter != "tools/asvs-import" {
		t.Errorf("Source.Converter = %q, want tools/asvs-import", cat.Source.Converter)
	}
}

func TestConvertRejectsSourceWithNoVersion(t *testing.T) {
	_, err := Convert([]byte(`{"Name": "x", "Requirements": []}`), options{locale: "en"})
	if err == nil {
		t.Fatal("Convert accepted a source JSON with no Version field")
	}
}

func TestConvertRejectsMalformedJSON(t *testing.T) {
	_, err := Convert([]byte(`not json at all`), options{locale: "en"})
	if err == nil {
		t.Fatal("Convert accepted malformed JSON")
	}
}
