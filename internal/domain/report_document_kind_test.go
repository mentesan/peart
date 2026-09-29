// SPDX-License-Identifier: AGPL-3.0-only

package domain

import (
	"errors"
	"testing"
)

// TestReportDocumentKind is the type's own rule, case by case: the two values the schema allows, the
// refusal of anything else, and the pairing with format that ADR 0018 restricts -- the summary is a
// PDF and only a PDF, while a full report is any encoding.
func TestReportDocumentKind(t *testing.T) {
	tests := []struct {
		name       string
		value      string
		wantValid  bool
		wantFormat map[ReportFormat]bool
	}{
		{
			name: "full", value: "full", wantValid: true,
			wantFormat: map[ReportFormat]bool{
				ReportFormatPDF: true, ReportFormatMarkdown: true, ReportFormatXLSX: true, ReportFormatKit: true,
			},
		},
		{
			name: "retest summary", value: "retest_summary", wantValid: true,
			wantFormat: map[ReportFormat]bool{
				ReportFormatPDF: true, ReportFormatMarkdown: false, ReportFormatXLSX: false, ReportFormatKit: false,
			},
		},
		{name: "a format is not a kind", value: "pdf"},
		{name: "the old ADR 0017 spelling", value: "retest-summary"},
		{name: "empty", value: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind, err := ParseReportDocumentKind(tt.value)
			if tt.wantValid {
				if err != nil {
					t.Fatalf("ParseReportDocumentKind(%q): %v", tt.value, err)
				}
				for format, want := range tt.wantFormat {
					if got := kind.AllowsFormat(format); got != want {
						t.Errorf("%s.AllowsFormat(%s) = %v, want %v", kind, format, got, want)
					}
				}
				return
			}
			if err == nil {
				t.Fatalf("ParseReportDocumentKind(%q) accepted a value the schema refuses", tt.value)
			}
			if !errors.Is(err, ErrInvalidReportDocumentKind) {
				t.Errorf("error = %v, want it to wrap ErrInvalidReportDocumentKind", err)
			}
			if ReportDocumentKind(tt.value).Valid() {
				t.Errorf("Valid() accepted %q", tt.value)
			}
		})
	}
}
