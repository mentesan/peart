// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"regexp"
	"strings"
	"testing"
)

// provenanceDocument builds a document with n findings, every one of them mapped to the same
// framework with the same provenance -- which is the real shape: provenance is per framework, frozen
// at generation, so a report with forty mapped findings holds one string forty times.
func provenanceDocument(t *testing.T, n int, framework, provenance string) Document {
	t.Helper()
	var rows []MatrixRow
	var details []FindingDetail
	for i := 0; i < n; i++ {
		row := MatrixRow{
			DisplayID: "2026-001-0" + string(rune('1'+i)), Title: "Weak transport",
			Class: "vulnerability", Severity: "medium",
		}
		rows = append(rows, row)
		details = append(details, FindingDetail{
			MatrixRow: row,
			ComplianceBlocks: []RenderedComplianceBlock{{
				Framework: framework, ControlsText: "Related NIST 800-53 controls: SC-8.", Provenance: provenance,
			}},
		})
	}
	return Document{
		Sections:     []SectionKey{SectionFindingsMatrix, SectionFindingsDetail},
		GroupByAsset: false,
		AssetGroups:  []AssetGroup{{Matrix: rows, Details: details}},
	}
}

// TestComplianceProvenanceIsOnePerFrameworkNotOnePerFinding is the defect this section exists for,
// stated as a count: three findings mapped to one framework produce one line, not three.
func TestComplianceProvenanceIsOnePerFrameworkNotOnePerFinding(t *testing.T) {
	const line = "NIST 800-53 rev5, PEART crosswalk v1.0, CWE 4.20"
	doc := provenanceDocument(t, 3, "NIST-800-53", line)

	lines := complianceProvenanceLines(doc)
	if len(lines) != 1 {
		t.Fatalf("complianceProvenanceLines returned %d lines for 3 findings on one framework, want 1: %v",
			len(lines), lines)
	}

	md, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if got := strings.Count(md, line); got != 1 {
		t.Errorf("the markdown prints the provenance %d times for 3 mapped findings, want 1", got)
	}
	html, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if got := strings.Count(html, line); got != 1 {
		t.Errorf("the html prints the provenance %d times for 3 mapped findings, want 1", got)
	}
}

// TestComplianceProvenanceHasOneLinePerFrameworkUsed covers the other half of the count: two
// frameworks are two lines, so the rule is one per framework and not simply "one".
func TestComplianceProvenanceHasOneLinePerFrameworkUsed(t *testing.T) {
	doc := provenanceDocument(t, 2, "NIST-800-53", "NIST 800-53 rev5, PEART crosswalk v1.0, CWE 4.20")
	doc.AssetGroups[0].Details[1].ComplianceBlocks = append(
		doc.AssetGroups[0].Details[1].ComplianceBlocks,
		RenderedComplianceBlock{
			Framework: "LGPD", ControlsText: "Potential LGPD nexus: art. 46.",
			Provenance: "LGPD, PEART crosswalk v1.0, CWE 4.20",
		},
	)

	lines := complianceProvenanceLines(doc)
	if len(lines) != 2 {
		t.Fatalf("want one line per framework used, got %d: %v", len(lines), lines)
	}
	if lines[0] != "NIST 800-53 rev5, PEART crosswalk v1.0, CWE 4.20" ||
		lines[1] != "LGPD, PEART crosswalk v1.0, CWE 4.20" {
		t.Errorf("lines are not in the order the findings present them: %v", lines)
	}
}

// TestComplianceProvenanceAbsentWithoutMapping is criterion 2: a report whose findings map to nothing
// prints no section and no empty heading. A heading over nothing is worse than the repetition this
// task removed, because it is a promise of content.
func TestComplianceProvenanceAbsentWithoutMapping(t *testing.T) {
	row := MatrixRow{DisplayID: "2026-001-01", Title: "Weak transport", Class: "vulnerability", Severity: "medium"}
	doc := Document{
		Sections:     []SectionKey{SectionFindingsMatrix, SectionFindingsDetail},
		GroupByAsset: false,
		AssetGroups:  []AssetGroup{{Matrix: []MatrixRow{row}, Details: []FindingDetail{{MatrixRow: row}}}},
	}

	if lines := complianceProvenanceLines(doc); len(lines) != 0 {
		t.Fatalf("want no provenance for an unmapped document, got %v", lines)
	}

	md, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if strings.Contains(md, enLabels.SectionComplianceProvenance) {
		t.Errorf("the markdown carries a provenance heading with nothing mapped:\n%s", md)
	}
	html, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if strings.Contains(html, `id="compliance-provenance"`) {
		t.Errorf("the html carries a provenance section with nothing mapped:\n%s", html)
	}
}

// TestComplianceProvenanceSkipsFindingsDetailOff states the gate: with the findings detail section
// inactive the mappings are not printed anywhere, so saying where they came from would qualify
// content this document does not carry.
func TestComplianceProvenanceSkipsFindingsDetailOff(t *testing.T) {
	doc := provenanceDocument(t, 1, "NIST-800-53", "NIST 800-53 rev5, PEART crosswalk v1.0, CWE 4.20")
	doc.Sections = []SectionKey{SectionFindingsMatrix}

	if lines := complianceProvenanceLines(doc); len(lines) != 0 {
		t.Fatalf("want no provenance with the findings detail off, got %v", lines)
	}
}

// TestMarkdownAndHTMLAgreeOnTheComplianceProvenance is criterion 3, and the reason the section is
// composed by one function: two renderers of one model that disagree hand the client two documents
// that disagree about the same report.
//
// It extracts what each writer actually put on the page and compares the two sequences, rather than
// asking whether each line appears somewhere. A Contains check passes for a renderer that prefixed,
// suffixed or padded the line, which is exactly the drift this is here to catch.
func TestMarkdownAndHTMLAgreeOnTheComplianceProvenance(t *testing.T) {
	doc := provenanceDocument(t, 2, "NIST-800-53", "NIST 800-53 rev5, PEART crosswalk v1.0, CWE 4.20")
	doc.AssetGroups[0].Details[1].ComplianceBlocks = append(
		doc.AssetGroups[0].Details[1].ComplianceBlocks,
		RenderedComplianceBlock{
			Framework: "LGPD", ControlsText: "Potential LGPD nexus: art. 46.",
			Provenance: "LGPD, PEART crosswalk v1.0, CWE 4.20",
		},
	)

	md, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	html, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}

	want := complianceProvenanceLines(doc)
	if len(want) == 0 {
		t.Fatal("the fixture produced no provenance, so this test would pass on any renderer")
	}

	gotHTML := htmlProvenanceLines(html)
	gotMD := markdownProvenanceLines(md, enLabels.SectionComplianceProvenance)

	if !equalStrings(gotMD, want) {
		t.Errorf("the markdown section is %q, want %q", gotMD, want)
	}
	if !equalStrings(gotHTML, want) {
		t.Errorf("the html section is %q, want %q", gotHTML, want)
	}
	if !equalStrings(gotMD, gotHTML) {
		t.Errorf("the two writers disagree: markdown %q, html %q", gotMD, gotHTML)
	}
}

var htmlProvenancePattern = regexp.MustCompile(`<p class="nist-provenance">(.*?)</p>`)

// htmlProvenanceLines is what the html writer actually printed in the provenance section, in order.
func htmlProvenanceLines(out string) []string {
	var lines []string
	for _, m := range htmlProvenancePattern.FindAllStringSubmatch(out, -1) {
		lines = append(lines, m[1])
	}
	return lines
}

// markdownProvenanceLines is the same for the markdown writer: the non-empty lines between the
// section heading and whatever heading comes next.
func markdownProvenanceLines(out, heading string) []string {
	start := strings.Index(out, "## "+heading+"\n")
	if start < 0 {
		return nil
	}
	body := out[start+len("## "+heading+"\n"):]
	var lines []string
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "#") {
			break
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
