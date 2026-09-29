// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/framework"
)

// realFixturePath is the real official WSTG checklist
// (https://github.com/OWASP/wstg/blob/master/checklists/checklist.json, CC BY-SA 4.0), committed
// here so this tool is tested against the actual format it exists to parse.
const realFixturePath = "testdata/checklist.json"

func readRealFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(realFixturePath)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

// TestConvertIsDeterministic is this tool's own reason to exist, made concrete:
// docs/framework-format.md section 6's "rodar de novo sobre a mesma versão da fonte produz um
// arquivo byte a byte idêntico." This is the test that would fail most reliably if Convert ever
// iterated doc.Categories (a Go map, randomised order) without sorting first.
func TestConvertIsDeterministic(t *testing.T) {
	data := readRealFixture(t)
	opts := options{locale: "en", version: "4.2", retrieved: "2026-08-10"}

	var outputs [][]byte
	for i := 0; i < 5; i++ {
		cat, err := Convert(data, opts)
		if err != nil {
			t.Fatalf("Convert (run %d): %v", i, err)
		}
		exported, err := framework.Export(cat)
		if err != nil {
			t.Fatalf("Export (run %d): %v", i, err)
		}
		outputs = append(outputs, exported)
	}
	for i := 1; i < len(outputs); i++ {
		if !bytes.Equal(outputs[0], outputs[i]) {
			t.Fatalf("run %d produced different bytes than run 0 -- category map iteration order is leaking into the output", i)
		}
	}
}

func TestConvertProducesImportableCatalogue(t *testing.T) {
	cat, err := Convert(readRealFixture(t), options{locale: "en", version: "4.2", retrieved: "2026-08-10"})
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
	cat, err := Convert(readRealFixture(t), options{locale: "en", version: "4.2"})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}

	var found *framework.TestCase
	for _, category := range cat.Categories {
		for i, tc := range category.Tests {
			if tc.Code == "WSTG-INFO-01" {
				found = &category.Tests[i]
			}
		}
	}
	if found == nil {
		t.Fatal("WSTG-INFO-01 not found: docs/framework-format.md section 3 requires the source's own stable identifier to survive unaltered")
	}
	if found.Title != "Conduct Search Engine Discovery Reconnaissance for Information Leakage" {
		t.Errorf("title = %q, does not match the real WSTG test name", found.Title)
	}
	if !strings.Contains(found.Description, "WSTG reference") {
		t.Errorf("description = %q, want the WSTG reference link included", found.Description)
	}
}

// TestConvertOrdersCategoriesByID proves the sort Convert's own doc comment promises: category
// order is by id, not by the source JSON's own incidental (and, for a Go map, unstable) key order.
func TestConvertOrdersCategoriesByID(t *testing.T) {
	cat, err := Convert(readRealFixture(t), options{locale: "en", version: "4.2"})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if len(cat.Categories) < 2 {
		t.Fatalf("only %d categories, want at least 2 to prove ordering", len(cat.Categories))
	}
	for i := 1; i < len(cat.Categories); i++ {
		if cat.Categories[i-1].Code >= cat.Categories[i].Code {
			t.Fatalf("categories not sorted by id: %q then %q", cat.Categories[i-1].Code, cat.Categories[i].Code)
		}
	}
}

func TestConvertSetsIdentityAndProvenance(t *testing.T) {
	cat, err := Convert(readRealFixture(t), options{locale: "pt-BR", version: "4.2", retrieved: "2026-08-10"})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if cat.Family != "owasp-wstg" {
		t.Errorf("Family = %q, want owasp-wstg", cat.Family)
	}
	if cat.Version != "4.2" {
		t.Errorf("Version = %q, want the value passed in options (checklist.json carries none itself)", cat.Version)
	}
	if cat.Locale != "pt-BR" {
		t.Errorf("Locale = %q, want the value passed in options", cat.Locale)
	}
	if cat.Source.License != "CC-BY-SA-4.0" || cat.Source.Attribution == "" {
		t.Errorf("Source = %+v, want the CC BY-SA 4.0 licence with attribution set", cat.Source)
	}
	if cat.Source.Converter != "tools/wstg-import" {
		t.Errorf("Source.Converter = %q, want tools/wstg-import", cat.Source.Converter)
	}
}

func TestConvertRejectsMissingVersion(t *testing.T) {
	_, err := Convert(readRealFixture(t), options{locale: "en"})
	if err == nil {
		t.Fatal("Convert accepted an empty -version")
	}
}

func TestConvertRejectsMalformedJSON(t *testing.T) {
	_, err := Convert([]byte(`not json at all`), options{locale: "en", version: "4.2"})
	if err == nil {
		t.Fatal("Convert accepted malformed JSON")
	}
}

func TestConvertRejectsEmptyCategories(t *testing.T) {
	_, err := Convert([]byte(`{"categories": {}}`), options{locale: "en", version: "4.2"})
	if err == nil {
		t.Fatal("Convert accepted a source with no categories")
	}
}
