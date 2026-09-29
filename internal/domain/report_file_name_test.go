// SPDX-License-Identifier: AGPL-3.0-only

package domain

import "testing"

// TestDownloadedFileNamesTellTheDocumentsApart is contract 7's second half: a client who downloads
// both used to get "report.pdf" and "report (1).pdf", with nothing but the order of downloading to
// say which was which.
func TestDownloadedFileNamesTellTheDocumentsApart(t *testing.T) {
	full := ReportDocumentKindFull.FileBaseName() + "." + ReportFormatPDF.FileExtension()
	summary := ReportDocumentKindRetestSummary.FileBaseName() + "." + ReportFormatPDF.FileExtension()

	if full == summary {
		t.Errorf("both documents download as %q in the same format", full)
	}
	if full != "report.pdf" {
		t.Errorf("the full report downloads as %q, want report.pdf: this name is what clients already have", full)
	}
	if summary != "retest-summary.pdf" {
		t.Errorf("the summary downloads as %q, want retest-summary.pdf", summary)
	}
}
