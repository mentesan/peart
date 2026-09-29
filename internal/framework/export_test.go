// SPDX-License-Identifier: AGPL-3.0-only

package framework

import (
	"reflect"
	"testing"
)

// TestExportImportRoundTripSeedCatalogue is docs/framework-format.md section 5's own closing
// promise, made concrete: the file every installation ships is imported, exported, and imported
// again, and the two parsed results must be identical field for field.
func TestExportImportRoundTripSeedCatalogue(t *testing.T) {
	original, err := Import(readSeedCatalogue(t))
	if err != nil {
		t.Fatalf("Import(seed): %v", err)
	}

	exported, err := Export(original)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}

	roundTripped, err := Import(exported)
	if err != nil {
		t.Fatalf("Import(exported): %v\n--- exported ---\n%s", err, exported)
	}

	if !reflect.DeepEqual(original, roundTripped) {
		t.Fatalf("round trip changed the catalogue:\n--- original ---\n%+v\n--- round-tripped ---\n%+v", original, roundTripped)
	}
}

// TestExportImportRoundTripEveryOptionalField exercises every optional field the seed catalogue
// itself never sets (source.url, source.retrieved, source.converter, suggested_asset_kinds,
// per-test description), so the round trip is proven for the full shape the format allows, not
// just the subset the seed happens to use.
func TestExportImportRoundTripEveryOptionalField(t *testing.T) {
	original := &Catalogue{
		Schema: SupportedSchema, Family: "full-shape", Version: "2.3", Locale: "pt-BR",
		Name: "Full Shape Catalogue", Description: "Every optional field populated.\nSecond line.",
		Source: Source{
			URL: "https://example.invalid/methodology", License: "CC-BY-4.0",
			Attribution: "Derived from Example Methodology, CC BY 4.0.",
			Retrieved:   "2026-07-20", Converter: "tools/example-import",
		},
		SuggestedAssetKinds: []string{"web_app", "api", "mobile_app"},
		Categories: []Category{
			{
				Code: "CAT1", Name: "Category One",
				Tests: []TestCase{
					{Code: "T1", Title: "First test", Description: "Multi-line\ndescription\nhere."},
					{Code: "T2", Title: "Second test"},
				},
			},
			{
				Code: "CAT2", Name: "Category Two",
				Tests: []TestCase{{Code: "T3", Title: "Third test"}},
			},
		},
	}

	exported, err := Export(original)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	roundTripped, err := Import(exported)
	if err != nil {
		t.Fatalf("Import(exported): %v\n--- exported ---\n%s", err, exported)
	}
	if !reflect.DeepEqual(original, roundTripped) {
		t.Fatalf("round trip changed the catalogue:\n--- original ---\n%+v\n--- round-tripped ---\n%+v", original, roundTripped)
	}
}
