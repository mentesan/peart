// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestGenerateXLSXHeadersAndRows(t *testing.T) {
	adjusted := "high"
	doc := Document{
		AssetGroups: []AssetGroup{{
			Matrix: []MatrixRow{
				{DisplayID: "2026-001-01", Title: "SQLi", Class: "vulnerability", Severity: "critical",
					SeverityAdjusted: &adjusted, VerificationStatus: "open"},
				{DisplayID: "2026-001-02", Title: "XSS", Class: "vulnerability", Severity: "medium",
					VerificationStatus: "not_tested"},
			},
		}},
	}

	raw, err := GenerateXLSX(doc)
	if err != nil {
		t.Fatalf("GenerateXLSX: %v", err)
	}

	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("OpenReader: %v", err)
	}
	defer func() { _ = f.Close() }()

	wantHeaders := []string{"ID", "Title", "Class", "Severity", "Severity Adjusted", "Verification"}
	for i, want := range wantHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		got, err := f.GetCellValue(findingsSheetName, cell)
		if err != nil {
			t.Fatalf("GetCellValue(%s): %v", cell, err)
		}
		if got != want {
			t.Errorf("header %s = %q, want %q", cell, got, want)
		}
	}

	wantRow1 := []string{"2026-001-01", "SQLi", "Vulnerability", "Critical", "High", "Open"}
	for i, want := range wantRow1 {
		cell, _ := excelize.CoordinatesToCellName(i+1, 2)
		got, err := f.GetCellValue(findingsSheetName, cell)
		if err != nil {
			t.Fatalf("GetCellValue(%s): %v", cell, err)
		}
		if got != want {
			t.Errorf("row 1 %s = %q, want %q", cell, got, want)
		}
	}

	// Second finding was never severity-adjusted: the column exists but the cell is empty, not
	// some placeholder like "<nil>".
	cell, _ := excelize.CoordinatesToCellName(5, 3)
	got, err := f.GetCellValue(findingsSheetName, cell)
	if err != nil {
		t.Fatalf("GetCellValue(%s): %v", cell, err)
	}
	if got != "" {
		t.Errorf("unadjusted severity cell %s = %q, want empty", cell, got)
	}
}

func TestGenerateXLSXAddsAssetColumnOnlyWhenGrouped(t *testing.T) {
	doc := Document{
		GroupByAsset: true,
		AssetGroups: []AssetGroup{{
			Asset:  AssetRef{ID: "asset-1", Name: "app.example.com"},
			Matrix: []MatrixRow{{DisplayID: "2026-001-01", Title: "SQLi", Class: "vulnerability", Severity: "high"}},
		}},
	}

	raw, err := GenerateXLSX(doc)
	if err != nil {
		t.Fatalf("GenerateXLSX: %v", err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("OpenReader: %v", err)
	}
	defer func() { _ = f.Close() }()

	if got, _ := f.GetCellValue(findingsSheetName, "B1"); got != "Asset" {
		t.Errorf("B1 = %q, want %q", got, "Asset")
	}
	if got, _ := f.GetCellValue(findingsSheetName, "B2"); got != "app.example.com" {
		t.Errorf("B2 = %q, want %q", got, "app.example.com")
	}
}

func TestGenerateXLSXEmptyDocumentProducesHeaderOnly(t *testing.T) {
	raw, err := GenerateXLSX(Document{})
	if err != nil {
		t.Fatalf("GenerateXLSX: %v", err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("OpenReader: %v", err)
	}
	defer func() { _ = f.Close() }()

	if got, _ := f.GetCellValue(findingsSheetName, "A1"); got != "ID" {
		t.Errorf("A1 = %q, want %q", got, "ID")
	}
	if got, _ := f.GetCellValue(findingsSheetName, "A2"); got != "" {
		t.Errorf("A2 = %q, want empty: no findings, no rows", got)
	}
}

// TestGenerateXLSXCorpusNeverProducesAFormulaCell is task 7.6's own required test: run the payload
// corpus against the generated file, open it back, and confirm no cell holding a payload ended up
// as a formula. Every "xlsx" payload's disposition is "preserve" (testdata/payloads/payloads.yaml),
// so this also confirms the payload survives intact as text, not merely that it fails to execute --
// docs/security.md section 4.4's two properties, in the one context table 4.2 names as spreadsheet-
// specific.
func TestGenerateXLSXCorpusNeverProducesAFormulaCell(t *testing.T) {
	payloads := loadCorpus(t)

	var rows []MatrixRow
	var values []string
	for _, p := range payloads {
		if !p.hasContext("xlsx") {
			continue
		}
		v := p.value(t)
		values = append(values, v)
		rows = append(rows, MatrixRow{
			DisplayID: "2026-001-01", Title: v, Class: "vulnerability", Severity: "high", VerificationStatus: "open",
		})
	}
	if len(rows) == 0 {
		t.Fatal("no xlsx-context payloads in the corpus, which would make this test vacuously pass")
	}

	doc := Document{AssetGroups: []AssetGroup{{Matrix: rows}}}
	raw, err := GenerateXLSX(doc)
	if err != nil {
		t.Fatalf("GenerateXLSX: %v", err)
	}

	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("OpenReader: %v", err)
	}
	defer func() { _ = f.Close() }()

	for i, want := range values {
		row := i + 2 // header row, then 1-indexed data rows
		cell, _ := excelize.CoordinatesToCellName(2, row)

		cellType, err := f.GetCellType(findingsSheetName, cell)
		if err != nil {
			t.Fatalf("GetCellType(%s): %v", cell, err)
		}
		if cellType == excelize.CellTypeFormula {
			t.Errorf("cell %s (payload %q) has CellTypeFormula, want a string type", cell, want)
		}

		formula, err := f.GetCellFormula(findingsSheetName, cell)
		if err != nil {
			t.Fatalf("GetCellFormula(%s): %v", cell, err)
		}
		if formula != "" {
			t.Errorf("cell %s (payload %q) has formula %q, want none", cell, want, formula)
		}

		got, err := f.GetCellValue(findingsSheetName, cell)
		if err != nil {
			t.Fatalf("GetCellValue(%s): %v", cell, err)
		}
		if !strings.Contains(got, want) {
			t.Errorf("cell %s = %q, want it to still contain the original payload %q", cell, got, want)
		}
	}
}
