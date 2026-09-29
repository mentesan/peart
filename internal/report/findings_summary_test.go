// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// retestSummaryDocument is the shape this table was asked for: a retest, with findings in more than
// one severity, every verification state represented, and one finding whose severity was negotiated
// down after the fact.
func retestSummaryDocument() Document {
	medium := "medium"
	rows := []MatrixRow{
		{DisplayID: "2026-001-01", Title: "a", Class: "vulnerability", Severity: "critical", VerificationStatus: "fixed"},
		{DisplayID: "2026-001-02", Title: "b", Class: "vulnerability", Severity: "critical", VerificationStatus: "reopened"},
		{DisplayID: "2026-001-03", Title: "c", Class: "vulnerability", Severity: "high", SeverityAdjusted: &medium,
			VerificationStatus: "partially_fixed"},
		{DisplayID: "2026-001-04", Title: "d", Class: "vulnerability", Severity: "medium", VerificationStatus: "open"},
		{DisplayID: "2026-001-05", Title: "e", Class: "vulnerability", Severity: "medium", VerificationStatus: "open"},
	}
	doc := Document{
		Sections:    []SectionKey{SectionFindingsMatrix},
		AssetGroups: []AssetGroup{{Matrix: rows}},
	}
	doc.FindingsSummaryIntro, doc.FindingsSummaryRows = buildFindingsSummary(doc.AssetGroups, enLabels)
	return doc
}

// summaryRowsFromMarkdown reads the summary table back out of the rendered markdown, as rows of
// "severity|count|verification". The matrix table below it has five columns, so a three-column row is
// unambiguously the summary's.
func summaryRowsFromMarkdown(t *testing.T, out string) []string {
	t.Helper()
	var rows []string
	for _, line := range strings.Split(out, "\n") {
		cells := strings.Split(strings.Trim(line, "| "), "|")
		if len(cells) != 3 || strings.Contains(line, "---") {
			continue
		}
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if cells[1] == enLabels.ColumnCount {
			continue
		}
		rows = append(rows, strings.Join(cells, "|"))
	}
	return rows
}

var htmlSummaryRow = regexp.MustCompile(`(?s)<tr><td>(.*?)</td><td>(\d+)</td><td>(.*?)</td></tr>`)

// summaryRowsFromHTML reads the same rows out of the HTML, scoped to the summary table so the matrix's
// own rows below cannot be mistaken for them.
func summaryRowsFromHTML(t *testing.T, out string) []string {
	t.Helper()
	start := strings.Index(out, `<table class="findings-summary">`)
	if start == -1 {
		return nil
	}
	end := strings.Index(out[start:], "</table>")
	if end == -1 {
		t.Fatal("the summary table is never closed")
	}
	var rows []string
	for _, m := range htmlSummaryRow.FindAllStringSubmatch(out[start:start+end], -1) {
		rows = append(rows, m[1]+"|"+m[2]+"|"+m[3])
	}
	return rows
}

// TestFindingsSummaryCrossesSeverityAndVerification is the table the client asked for: one line per
// combination that occurs, none for a combination that does not, worst news first inside a severity.
func TestFindingsSummaryCrossesSeverityAndVerification(t *testing.T) {
	doc := retestSummaryDocument()

	markdown, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	html, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}

	// Reopened before fixed within the same severity; the adjusted finding counted at its destination
	// (Medium), not at the High it was authored as.
	want := []string{
		"Critical|1|Reopened",
		"Critical|1|Fixed",
		"Medium|2|Open",
		"Medium|1|Partially fixed",
	}
	fromMarkdown := summaryRowsFromMarkdown(t, markdown)
	if strings.Join(fromMarkdown, " / ") != strings.Join(want, " / ") {
		t.Errorf("markdown summary rows = %v, want %v", fromMarkdown, want)
	}
	fromHTML := summaryRowsFromHTML(t, html)
	if strings.Join(fromHTML, " / ") != strings.Join(want, " / ") {
		t.Errorf("HTML summary rows = %v, want %v", fromHTML, want)
	}
	// Criterion 5 asked as its own comparison: two renderers of one model, or the client receives two
	// documents that disagree about the same retest.
	if strings.Join(fromMarkdown, " / ") != strings.Join(fromHTML, " / ") {
		t.Errorf("markdown prints %v and HTML prints %v", fromMarkdown, fromHTML)
	}
	// The matrix still shows the transition the summary only counts the destination of.
	if !strings.Contains(html, "High → Medium") {
		t.Error("the matrix no longer shows the severity transition of the adjusted finding")
	}
}

// TestFindingsSummaryLabelsMatchTheMatrix holds the summary's words to the matrix's, character for
// character: two names for one state in one document is worse than the name the client disliked.
func TestFindingsSummaryLabelsMatchTheMatrix(t *testing.T) {
	doc := retestSummaryDocument()
	for _, row := range doc.FindingsSummaryRows {
		found := false
		for _, status := range verificationSummaryOrder {
			if row.Verification == enLabels.VerificationLabel(string(status)) {
				found = true
			}
		}
		if !found {
			t.Errorf("summary row %+v carries a verification label the matrix never prints", row)
		}
	}
	if got, want := enLabels.VerificationLabel("partially_fixed"), "Partially fixed"; got != want {
		t.Errorf("VerificationLabel(partially_fixed) = %q, want %q: the summary prints whatever this says, "+
			"and this test is what notices when the two stop agreeing", got, want)
	}
}

// TestFindingsSummaryCountsAgreeWithTheIntroAndTheMatrix is criterion 2, as one reading: the table, the
// sentence above it and the matrix below it are three statements about one population, and a summary
// that counted anything of its own would be a fourth.
func TestFindingsSummaryCountsAgreeWithTheIntroAndTheMatrix(t *testing.T) {
	doc := retestSummaryDocument()

	summed := 0
	for _, row := range doc.FindingsSummaryRows {
		summed += row.Count
	}
	announced := 0
	if m := regexp.MustCompile(`\d+`).FindString(doc.FindingsSummaryIntro); m != "" {
		var err error
		announced, err = strconv.Atoi(m)
		if err != nil {
			t.Fatalf("read the announced total from %q: %v", doc.FindingsSummaryIntro, err)
		}
	}
	listed := 0
	for _, group := range doc.AssetGroups {
		listed += len(group.Matrix)
	}

	if summed != announced || summed != listed {
		t.Errorf("summary rows add up to %d, the sentence announces %d and the matrix lists %d: the three "+
			"describe one population", summed, announced, listed)
	}
	if summed == 0 {
		t.Fatal("the case counted nothing, so the three agreeing proves nothing")
	}
}

// TestNoFindingsSummaryWithoutFindings keeps the empty case as it was: no sentence, no table, and no
// header row standing on its own.
func TestNoFindingsSummaryWithoutFindings(t *testing.T) {
	doc := Document{Sections: []SectionKey{SectionFindingsMatrix}, AssetGroups: []AssetGroup{{}}}
	doc.FindingsSummaryIntro, doc.FindingsSummaryRows = buildFindingsSummary(doc.AssetGroups, enLabels)

	markdown, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	html, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}

	if doc.FindingsSummaryIntro != "" || doc.FindingsSummaryRows != nil {
		t.Errorf("a report with no findings still built a summary: %q %+v",
			doc.FindingsSummaryIntro, doc.FindingsSummaryRows)
	}
	if rows := summaryRowsFromMarkdown(t, markdown); len(rows) != 0 {
		t.Errorf("markdown prints %v for a report with no findings", rows)
	}
	if strings.Contains(html, `<table class="findings-summary">`) {
		t.Error("HTML prints an empty summary table for a report with no findings")
	}
}
