// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/content"
	"github.com/mentesan/peart/internal/domain"
)

func markdownTestDocument() Document {
	adjusted := "high"
	return Document{
		Sections: []SectionKey{
			SectionCover, SectionEngagementInfo, SectionScopeMethodology,
			SectionFindingsMatrix, SectionFindingsDetail, SectionCoverageAnnex, SectionConclusion,
		},
		Cover: Cover{
			ClientName: "Acme Corp", EngagementCode: "2026-001", EngagementTitle: "Web app pentest",
			Assets: []AssetRef{{ID: "asset-1", Name: "app.example.com", Kind: "web_app"}},
		},
		ScopeText:       "In scope: app.example.com.",
		MethodologyText: "OWASP Testing Guide.",
		Conclusion:      "Overall posture is acceptable.",
		GroupByAsset:    false,
		AssetGroups: []AssetGroup{{
			Matrix: []MatrixRow{
				{DisplayID: "2026-001-01", Title: "SQLi", Class: "vulnerability", Severity: "critical",
					SeverityAdjusted: &adjusted, VerificationStatus: "open"},
			},
			Details: []FindingDetail{{
				MatrixRow:            MatrixRow{DisplayID: "2026-001-01", Title: "SQLi", Class: "vulnerability", Severity: "critical", SeverityAdjusted: &adjusted, VerificationStatus: "open"},
				ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
				TechnicalDescription: "The password parameter is concatenated directly into the query.",
				Recommendation:       "Use parameterized queries throughout.",
				SeverityAdjustReason: "Confirmed remote exploitation without authentication.",
			}},
		}},
		CoverageRows: []CoverageRow{
			{CategoryID: "auth", TestCaseCode: "AUTH-01", Status: "tested_with_finding", Reason: "See 2026-001-01"},
		},
	}
}

func TestGenerateMarkdownStructure(t *testing.T) {
	out, err := GenerateMarkdown(markdownTestDocument())
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}

	for _, want := range []string{
		"# Acme Corp",
		"Web app pentest (2026-001)",
		"## Engagement",
		"## Scope",
		"## Methodology",
		"In scope: app.example.com.",
		"## Findings matrix",
		"| ID | Title | Class | Severity | Verification |",
		"| 2026-001-01 | SQLi | Vuln | Critical → High | Open |",
		"## Findings",
		"#### 2026-001-01 — SQLi",
		"##### Executive summary",
		"The login endpoint is vulnerable to SQL injection.",
		"##### Severity adjustment",
		"Confirmed remote exploitation without authentication.",
		"## Coverage",
		"| auth | AUTH-01 | Tested, with finding | See 2026-001-01 |",
		"## Conclusion",
		"Overall posture is acceptable.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q\n---\n%s", want, out)
		}
	}
}

// TestGenerateMarkdownRendersNISTControlsLine mirrors html_test.go's own
// TestGenerateHTMLRendersNISTControlsLine for the Markdown/Kit path (task COMPLIANCE-NIST-SLICE,
// generalized to ComplianceBlocks by task SELECTION-2): a finding's compliance block reaches the
// output, right after the classification line, and none appears at all for a finding with nothing
// derived.
func TestGenerateMarkdownRendersNISTControlsLine(t *testing.T) {
	doc := markdownTestDocument()
	doc.AssetGroups[0].Details[0].ComplianceBlocks = []RenderedComplianceBlock{{
		Framework:    "NIST-800-53",
		ControlsText: "Related NIST 800-53 controls: SC-8.",
		Provenance:   "NIST 800-53 rev5, PEART crosswalk v1.0",
	}}

	out, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if !strings.Contains(out, "*Related NIST 800-53 controls: SC-8.*") {
		t.Errorf("output missing the NIST controls line: %s", out)
	}
	// The provenance left the finding block and states itself once for the document, under its own
	// heading before the findings (task FINDING-BLOCK-READS-AS-ONE).
	if !strings.Contains(out, "## Provenance of the compliance mappings\n\nNIST 800-53 rev5, PEART crosswalk v1.0\n") {
		t.Errorf("output missing the provenance section: %s", out)
	}
	if strings.Contains(out, "*NIST 800-53 rev5, PEART crosswalk v1.0*") {
		t.Errorf("the provenance is still italicised inside the finding block: %s", out)
	}

	without, err := GenerateMarkdown(markdownTestDocument())
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if strings.Contains(without, "NIST 800-53") {
		t.Errorf("output mentions NIST 800-53 for a finding with nothing derived: %s", without)
	}
}

// TestGenerateMarkdownRendersNarrativeFieldsWhenPresent mirrors html_test.go's own proof for the
// PDF path: Structure and section order mirror html.go's pageTemplate exactly, per this file's own
// doc comment, so the Kit/Markdown output must carry the same narrative fields the PDF does.
func TestGenerateMarkdownRendersNarrativeFieldsWhenPresent(t *testing.T) {
	doc := markdownTestDocument()
	doc.ReportOpeningTitle = "Web Application Penetration Test Report"
	doc.ReportOpeningText = "This report presents the results."
	doc.ConfidentialityText = "This document is confidential."
	doc.ScopeWindowSentence = "Between July 1, 2026 and July 29, 2026, testing was carried out."
	doc.ScopeLimitationsText = "Payment gateway excluded."
	doc.TestTypeNotes = "Grey-box testing."
	doc.ObjectiveText = "Identify exploitable vulnerabilities."
	doc.LegalNotesText = "Testing was authorized in writing."
	doc.ContactInfoText = "Jane Doe, jane@example.com"
	doc.FindingsSummaryIntro = "1 findings were identified, distributed across severities:"
	doc.FindingsSummaryRows = []FindingsSummaryRow{{Severity: "Critical", Count: 1, Verification: "Open"}}

	out, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	for _, want := range []string{
		"# Web Application Penetration Test Report", "This report presents the results.",
		"## Confidentiality", "This document is confidential.",
		"Between July 1, 2026 and July 29, 2026, testing was carried out.",
		"## Scope limitations", "Payment gateway excluded.",
		"## Test type", "Grey-box testing.",
		"## Objective", "Identify exploitable vulnerabilities.",
		"## Legal aspects", "Testing was authorized in writing.",
		"## Contact information", "Jane Doe, jane@example.com",
		"1 findings were identified, distributed across severities:", "| Critical | 1 | Open |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q\n---\n%s", want, out)
		}
	}
}

// TestGenerateMarkdownOmitsNarrativeFieldsWhenEmpty is the Markdown/Kit counterpart of
// html_test.go's own TestGenerateHTMLOmitsNarrativeFieldsWhenEmpty: an unset optional narrative
// field must never leave an empty heading behind here either.
func TestGenerateMarkdownOmitsNarrativeFieldsWhenEmpty(t *testing.T) {
	out, err := GenerateMarkdown(markdownTestDocument())
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	for _, heading := range []string{
		"## Confidentiality", "## Scope limitations", "## Test type",
		"## Objective", "## Legal aspects", "## Contact information",
	} {
		if strings.Contains(out, heading) {
			t.Errorf("output contains %q, want it absent: the field behind it was never set", heading)
		}
	}
}

// TestGenerateMarkdownRendersRiskWhenPresent and TestGenerateMarkdownOmitsRiskHeadingWhenEmpty are
// task FIELD-RISK's own required proof for the report markdown format, the same present/empty pair
// html_test.go's TestGenerateHTMLRendersRiskWhenPresent/TestGenerateHTMLOmitsRiskHeadingWhenEmpty
// already prove for HTML.
func TestGenerateMarkdownRendersRiskWhenPresent(t *testing.T) {
	doc := markdownTestDocument()
	doc.AssetGroups[0].Details[0].Risk = "Client data exposure and reputational damage if exploited."

	out, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if !strings.Contains(out, "##### Risks") {
		t.Errorf("output does not contain the Risks heading\n---\n%s", out)
	}
	if !strings.Contains(out, "Client data exposure and reputational damage if exploited.") {
		t.Errorf("output does not contain the risk content\n---\n%s", out)
	}
}

func TestGenerateMarkdownOmitsRiskHeadingWhenEmpty(t *testing.T) {
	out, err := GenerateMarkdown(markdownTestDocument())
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if strings.Contains(out, "##### Risks") {
		t.Error("Risks heading rendered despite an empty Risk field")
	}
}

// TestGenerateKitRendersRiskWhenPresent and TestGenerateKitOmitsRiskWhenEmpty are the manual
// assembly kit's own counterpart: the kit is the copy-and-paste path a pentester uses to assemble
// the report in Word, so Risk has to reach it exactly like every other content field
// TestGenerateKitOmitsEmptyFields already covers.
func TestGenerateKitRendersRiskWhenPresent(t *testing.T) {
	doc := markdownTestDocument()
	doc.AssetGroups[0].Details[0].Risk = "Client data exposure and reputational damage if exploited."

	out, err := GenerateKit(doc)
	if err != nil {
		t.Fatalf("GenerateKit: %v", err)
	}
	if !strings.Contains(out, "**Risk**") {
		t.Errorf("kit output does not contain the Risk label\n---\n%s", out)
	}
	if !strings.Contains(out, "Client data exposure and reputational damage if exploited.") {
		t.Errorf("kit output does not contain the risk content\n---\n%s", out)
	}
}

func TestGenerateKitOmitsRiskWhenEmpty(t *testing.T) {
	out, err := GenerateKit(markdownTestDocument())
	if err != nil {
		t.Fatalf("GenerateKit: %v", err)
	}
	if strings.Contains(out, "**Risk**") {
		t.Error("kit output labels an empty Risk field, want it omitted entirely")
	}
}

// TestGenerateMarkdownRendersVersionHistoryWhenPresent is the Markdown/Kit counterpart of
// html_test.go's own TestGenerateHTMLRendersVersionHistoryWhenPresent.
func TestGenerateMarkdownRendersVersionHistoryWhenPresent(t *testing.T) {
	doc := markdownTestDocument()
	doc.VersionHistory = []VersionEntry{
		{Date: "2026-07-01T10:00:00Z", Version: "v1", Author: "Alice", Notes: "First release."},
	}
	out, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	for _, want := range []string{"## Version history", "2026-07-01T10:00:00Z", "v1", "Alice", "First release."} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q\n---\n%s", want, out)
		}
	}
}

func TestGenerateMarkdownOmitsVersionHistoryWhenNeverReleased(t *testing.T) {
	out, err := GenerateMarkdown(markdownTestDocument())
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if strings.Contains(out, "## Version history") {
		t.Errorf("output contains a version-history heading despite VersionHistory being empty: %s", out)
	}
}

// TestGenerateMarkdownRendersReleaseIdentifierWhenPresent and
// TestGenerateMarkdownOmitsReleaseIdentifierWhenEmpty mirror html_test.go's own present/empty pair
// for Document.ReleaseIdentifier (task REPORT-SIGNED-IMPORT item 1): the two delivered formats that
// carry a cover section stay consistent with each other, the same reasoning writeMarkdownCover's
// own call site already applies to every other cover field.
func TestGenerateMarkdownRendersReleaseIdentifierWhenPresent(t *testing.T) {
	doc := markdownTestDocument()
	doc.ReleaseIdentifier = "2026-001 / 01M1HX2XX14XETV6DW1YSZYTKE / 2026-09-02T17:00:00Z"

	out, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if !strings.Contains(out, "2026-001 / 01M1HX2XX14XETV6DW1YSZYTKE / 2026-09-02T17:00:00Z") {
		t.Errorf("output does not contain the release identifier: %s", out)
	}
}

func TestGenerateMarkdownOmitsReleaseIdentifierWhenEmpty(t *testing.T) {
	out, err := GenerateMarkdown(markdownTestDocument())
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if strings.Contains(out, "Release identifier:") {
		t.Errorf("output contains a release identifier despite the field being empty: %s", out)
	}
}

func TestGenerateMarkdownSkipsInactiveSections(t *testing.T) {
	doc := markdownTestDocument()
	doc.Sections = []SectionKey{SectionCover}

	out, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if strings.Contains(out, "## Findings matrix") {
		t.Error("output contains the findings matrix section, want it absent: not in doc.Sections")
	}
	if strings.Contains(out, "## Conclusion") {
		t.Error("output contains the conclusion section, want it absent: not in doc.Sections")
	}
}

func TestGenerateMarkdownShowsAssetHeadingOnlyWhenGrouped(t *testing.T) {
	doc := markdownTestDocument()
	doc.GroupByAsset = true
	doc.AssetGroups[0].Asset = AssetRef{ID: "asset-1", Name: "app.example.com"}

	out, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if !strings.Contains(out, "### app.example.com") {
		t.Error("output does not contain the asset heading, want it present: GroupByAsset is true")
	}
}

func TestMarkdownTableCellEscapesPipesAndNewlines(t *testing.T) {
	got := markdownTableCell("a | b\nc\rd")
	if strings.ContainsAny(got, "\n\r") {
		t.Errorf("markdownTableCell(...) = %q, still contains a raw newline or carriage return", got)
	}
	if !strings.Contains(got, `\|`) {
		t.Errorf("markdownTableCell(...) = %q, want the pipe escaped as \\|", got)
	}
}

func TestGenerateKitOrganizesByFindingAndAsset(t *testing.T) {
	doc := markdownTestDocument()
	doc.GroupByAsset = true
	doc.AssetGroups[0].Asset = AssetRef{ID: "asset-1", Name: "app.example.com"}

	out, err := GenerateKit(doc)
	if err != nil {
		t.Fatalf("GenerateKit: %v", err)
	}

	// No document structure: none of GenerateMarkdown's own scaffolding appears.
	for _, absent := range []string{"# Acme Corp", "## Findings matrix", "## Coverage", "## Conclusion"} {
		if strings.Contains(out, absent) {
			t.Errorf("kit output contains %q, want the kit to impose no document structure", absent)
		}
	}

	for _, want := range []string{
		"## app.example.com",
		"### 2026-001-01 — SQLi",
		"**Executive summary**",
		"The login endpoint is vulnerable to SQL injection.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("kit output does not contain %q\n---\n%s", want, out)
		}
	}
}

func TestGenerateKitOmitsEmptyFields(t *testing.T) {
	doc := markdownTestDocument()
	doc.AssetGroups[0].Details[0].DefenseNote = ""
	doc.AssetGroups[0].Details[0].ChainNote = ""

	out, err := GenerateKit(doc)
	if err != nil {
		t.Fatalf("GenerateKit: %v", err)
	}
	if strings.Contains(out, "Defense note") {
		t.Error("kit output labels an empty Defense note field, want it omitted entirely")
	}
	if strings.Contains(out, "Chain note") {
		t.Error("kit output labels an empty Chain note field, want it omitted entirely")
	}
}

// TestGenerateKitFenceSizedToContent is task 7.7's own required property: every code block the kit
// constructs uses a fence longer than the longest run of backticks the field itself contains, so
// content cannot close the block early and inject text that reads as if it came from outside that
// field. Every "markdown"-context corpus payload is exactly this attack, at increasing fence
// lengths (testdata/payloads/payloads.yaml's own markdown-fence-breakout and markdown-long-fence).
func TestGenerateKitFenceSizedToContent(t *testing.T) {
	payloads := loadCorpus(t)

	tested := 0
	for _, p := range payloads {
		if !p.hasContext("markdown") {
			continue
		}
		tested++
		value := p.value(t)

		doc := markdownTestDocument()
		doc.AssetGroups[0].Details[0].ExecutiveSummary = value

		out, err := GenerateKit(doc)
		if err != nil {
			t.Fatalf("payload %s: GenerateKit: %v", p.ID, err)
		}

		want := content.MarkdownCodeBlock(value, "")
		if !strings.Contains(out, want) {
			t.Errorf("payload %s: kit output does not contain the correctly-fenced block for its own content", p.ID)
		}
	}
	if tested == 0 {
		t.Fatal("no markdown-context payloads in the corpus, which would make this test vacuously pass")
	}
}

// classificationTestMappings is the spread both renderer tests classify against: a CWE, whose label a
// business reader cannot decode and which therefore keeps it, and two OWASP checklists whose codes
// speak for themselves. Both taxonomies are present because the normalization produces both -- cwe
// for CWE, owasp for every OWASP checklist, with the framework name carried inside the code.
var classificationTestMappings = []domain.FindingMapping{
	{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"},
	{Taxonomy: "owasp", Code: "ASVS V5.3.4", Label: "Verify that data selection uses parameterized queries"},
	{Taxonomy: "owasp", Code: "WSTG-INPV-05", Label: "Testing for SQL Injection"},
}

// TestMarkdownPrintsTheSnapshotsMappings is the report half of the union task: the classification a
// client reads comes from the published snapshot and nowhere else, so whatever the union froze there
// -- inherited from the finding's techniques as much as curated on the finding -- has to reach the
// page.
//
// One line now, and without the storage enum. "cwe CWE-89 — SQL Injection" put a lowercase enum in
// front of a client and called ASVS "owasp"; the code already names its own family, because
// normalizeTechniqueMapping prefixes it when it does not.
func TestMarkdownPrintsTheSnapshotsMappings(t *testing.T) {
	doc := markdownTestDocument()
	doc.AssetGroups[0].Details[0].Mappings = classificationTestMappings

	out, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	want := "Classification: CWE-89 (SQL Injection) · ASVS V5.3.4 · WSTG-INPV-05"
	if !strings.Contains(out, want) {
		t.Errorf("markdown does not carry %q; it says:\n%s", want, out)
	}
	// The label is spelled out for the CWE alone: the OWASP titles are long enough to dominate the
	// line without adding anything a reader of those guides needs.
	for _, unwanted := range []string{
		"Verify that data selection uses parameterized queries", "Testing for SQL Injection",
	} {
		if strings.Contains(out, unwanted) {
			t.Errorf("markdown spells out %q; only the CWE label is worth the width", unwanted)
		}
	}
	assertNoTaxonomyEnum(t, "markdown", out)
}

// assertNoTaxonomyEnum is the rule this task exists for, asked of both renderers: cwe, owasp, capec
// and other are storage values, and none of them belongs in a document a client reads.
func assertNoTaxonomyEnum(t *testing.T, format, out string) {
	t.Helper()
	for _, enum := range []string{"cwe", "owasp", "capec", "other"} {
		if strings.Contains(out, enum) {
			t.Errorf("%s output contains the storage enum %q: taxonomy is how a mapping is stored, never "+
				"how it is read", format, enum)
		}
	}
}

// TestMarkdownOmitsMappingsWhenTheSnapshotHasNone keeps the previous test honest: it would pass just
// as well against a writer that printed every mapping it could imagine. A finding whose snapshot
// froze nothing prints no mapping line at all.
func TestMarkdownOmitsMappingsWhenTheSnapshotHasNone(t *testing.T) {
	out, err := GenerateMarkdown(markdownTestDocument())
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if strings.Contains(out, "Classification") {
		t.Error("markdown printed a classification line for a finding whose snapshot froze none: an " +
			"absent classification says nothing, never \"Classification: —\"")
	}
	assertNoTaxonomyEnum(t, "markdown", out)
}
