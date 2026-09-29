// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"fmt"

	"github.com/mentesan/peart/internal/content"
	"github.com/xuri/excelize/v2"
)

// findingsSheetName is the one sheet GenerateXLSX writes.
const findingsSheetName = "Findings"

// xlsxHeaders is xlsxRowValues' own column order, named once so the two never drift apart.
func xlsxHeaders(groupByAsset bool, labels Labels) []string {
	if groupByAsset {
		return []string{
			labels.ColumnID, labels.ColumnAsset, labels.ColumnTitle, labels.ColumnClass,
			labels.ColumnSeverity, labels.ColumnSeverityAdjusted, labels.ColumnVerification,
		}
	}
	return []string{
		labels.ColumnID, labels.ColumnTitle, labels.ColumnClass,
		labels.ColumnSeverity, labels.ColumnSeverityAdjusted, labels.ColumnVerification,
	}
}

// GenerateXLSX renders doc's findings matrix into a single-sheet XLSX workbook, docs/prd.md section
// 12.2. It reads only Document.AssetGroups[].Matrix and GroupByAsset, the same two fields the PDF's
// own findings-matrix table (html.go) reads: the profile's filtering already ran once, in Resolve,
// and this function does not reimplement it. Severity and its adjustment get separate columns here,
// unlike the PDF's single "Severity → Adjusted" cell -- a spreadsheet is for sorting and filtering,
// and collapsing two values into one text string would defeat that for exactly the column an analyst
// is most likely to want to filter on.
//
// Every cell goes through two independent layers of docs/security.md section 4.2's spreadsheet rule,
// in this order: content.SpreadsheetCell prefixes a value starting with =, +, -, @, tab or carriage
// return with an apostrophe, and SetCellStr -- never SetCellValue, which infers a type, or
// SetCellFormula, which is never called at all -- writes the cell as an explicit shared string, the
// type a spreadsheet must not evaluate as a formula regardless of its first character. Neither layer
// is documented as sufficient on its own; both run on every cell, header row included.
func GenerateXLSX(doc Document) ([]byte, error) {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	sheet := f.GetSheetName(0)
	if err := f.SetSheetName(sheet, findingsSheetName); err != nil {
		return nil, fmt.Errorf("report: rename xlsx sheet: %w", err)
	}
	sheet = findingsSheetName
	labels := ResolveLabels(doc.Locale)

	if err := writeXLSXRow(f, sheet, 1, xlsxHeaders(doc.GroupByAsset, labels)); err != nil {
		return nil, err
	}

	row := 2
	for _, group := range doc.AssetGroups {
		for _, m := range group.Matrix {
			if err := writeXLSXRow(f, sheet, row, xlsxRowValues(doc.GroupByAsset, group.Asset.Name, m, labels)); err != nil {
				return nil, err
			}
			row++
		}
	}

	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, fmt.Errorf("report: write xlsx: %w", err)
	}
	return buf.Bytes(), nil
}

// xlsxRowValues is xlsxHeaders' own column order, one MatrixRow at a time. SeverityAdjusted is
// empty, not "<nil>" or similar, when the finding's severity was never adjusted.
func xlsxRowValues(groupByAsset bool, assetName string, m MatrixRow, labels Labels) []string {
	adjusted := ""
	if m.SeverityAdjusted != nil {
		adjusted = labels.SeverityLabel(*m.SeverityAdjusted)
	}
	class, severity := labels.ClassLabel(m.Class), labels.SeverityLabel(m.Severity)
	verification := labels.VerificationLabel(m.VerificationStatus)
	if groupByAsset {
		return []string{m.DisplayID, assetName, m.Title, class, severity, adjusted, verification}
	}
	return []string{m.DisplayID, m.Title, class, severity, adjusted, verification}
}

// writeXLSXRow writes values across row, starting at column 1, applying both of GenerateXLSX's own
// documented protection layers to every cell -- including a header row's, since a literal Go string
// constant costs nothing extra to route through the same path as untrusted content, and a second
// code path for headers alone would be one more place the two could silently drift apart.
func writeXLSXRow(f *excelize.File, sheet string, row int, values []string) error {
	for i, v := range values {
		cell, err := excelize.CoordinatesToCellName(i+1, row)
		if err != nil {
			return fmt.Errorf("report: xlsx cell address for row %d column %d: %w", row, i+1, err)
		}
		if err := f.SetCellStr(sheet, cell, content.SpreadsheetCell(v)); err != nil {
			return fmt.Errorf("report: write xlsx cell %s: %w", cell, err)
		}
	}
	return nil
}
