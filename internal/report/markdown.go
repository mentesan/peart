package report

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/mentesan/peart/internal/content"
	"github.com/mentesan/peart/internal/domain"
)

// GenerateMarkdown renders doc as a single, self-contained Markdown document, docs/prd.md section
// 12.1's alternate report format alongside PDF. Structure and section order mirror html.go's
// pageTemplate exactly -- same sections, same gating through doc.Sections, same asset grouping --
// because both read the same resolved Document and neither reimplements the profile's own
// filtering, task 7.1's Resolve already did that once.
//
// Every content field (executive summary, technical description, scope text and the rest) is
// written verbatim, not escaped or transformed: it already is the canonical restricted Markdown
// ADR 0012 stores, and docs/security.md section 4.2's own table lists exactly one rule for this
// output context -- code fence sizing, which only applies where this file constructs a fence of its
// own (GenerateKit, not here). Restricted Markdown's own allowlist reserves heading levels 3 through
// 6 for field content specifically so it can be embedded directly into a larger document without
// colliding with the levels this function uses for its own scaffolding (1 for the cover, 2 for each
// section, 4 for a finding's own heading).
func GenerateMarkdown(doc Document) (string, error) {
	var b strings.Builder

	if sectionActive(doc.Sections, SectionCover) {
		writeMarkdownCover(&b, doc.Cover)
	}
	if sectionActive(doc.Sections, SectionEngagementInfo) {
		writeMarkdownEngagementInfo(&b, doc.Cover)
	}
	if sectionActive(doc.Sections, SectionScopeMethodology) {
		writeMarkdownScopeMethodology(&b, doc)
	}
	if sectionActive(doc.Sections, SectionFindingsMatrix) {
		writeMarkdownFindingsMatrix(&b, doc)
	}
	if sectionActive(doc.Sections, SectionFindingsDetail) {
		writeMarkdownFindingsDetail(&b, doc)
	}
	if sectionActive(doc.Sections, SectionCoverageAnnex) {
		writeMarkdownCoverageAnnex(&b, doc)
	}
	if sectionActive(doc.Sections, SectionConclusion) && doc.Conclusion != "" {
		fmt.Fprintf(&b, "## Conclusion\n\n%s\n\n", doc.Conclusion)
	}

	return b.String(), nil
}

func writeMarkdownCover(b *strings.Builder, c Cover) {
	fmt.Fprintf(b, "# %s\n\n%s (%s)\n\n", c.ClientName, c.EngagementTitle, c.EngagementCode)
	for _, a := range c.Authorizers {
		fmt.Fprintf(b, "- %s — %s\n", a.Name, a.Role)
	}
	b.WriteString("\n")
}

func writeMarkdownEngagementInfo(b *strings.Builder, c Cover) {
	b.WriteString("## Engagement\n\n")
	fmt.Fprintf(b, "- Start: %s\n", derefString(c.StartsOn))
	fmt.Fprintf(b, "- End: %s\n", derefString(c.EndsOn))
	fmt.Fprintf(b, "- Test window: %s – %s (%s)\n", derefString(c.TestWindowStart), derefString(c.TestWindowEnd), c.Timezone)
	fmt.Fprintf(b, "- Source IPs: %s\n\n", strings.Join(c.SourceIPs, " "))

	b.WriteString("### Assets\n\n")
	for _, a := range c.Assets {
		fmt.Fprintf(b, "- %s (%s)\n", a.Name, a.Kind)
	}
	b.WriteString("\n")
}

func writeMarkdownScopeMethodology(b *strings.Builder, doc Document) {
	fmt.Fprintf(b, "## Scope and methodology\n\n%s\n\n%s\n\n", doc.ScopeText, doc.MethodologyText)
}

func writeMarkdownFindingsMatrix(b *strings.Builder, doc Document) {
	b.WriteString("## Findings matrix\n\n")
	for _, group := range doc.AssetGroups {
		if doc.GroupByAsset {
			fmt.Fprintf(b, "### %s\n\n", group.Asset.Name)
		}
		b.WriteString("| ID | Title | Class | Severity | Verification |\n")
		b.WriteString("| --- | --- | --- | --- | --- |\n")
		for _, m := range group.Matrix {
			severity := m.Severity
			if m.SeverityAdjusted != nil {
				severity = fmt.Sprintf("%s → %s", m.Severity, *m.SeverityAdjusted)
			}
			fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n",
				markdownTableCell(m.DisplayID), markdownTableCell(m.Title), markdownTableCell(m.Class),
				markdownTableCell(severity), markdownTableCell(m.VerificationStatus))
		}
		b.WriteString("\n")
	}
}

func writeMarkdownFindingsDetail(b *strings.Builder, doc Document) {
	b.WriteString("## Findings\n\n")
	for _, group := range doc.AssetGroups {
		if doc.GroupByAsset {
			fmt.Fprintf(b, "### %s\n\n", group.Asset.Name)
		}
		for _, d := range group.Details {
			writeMarkdownFindingDetail(b, d)
		}
	}
}

func writeMarkdownFindingDetail(b *strings.Builder, d FindingDetail) {
	fmt.Fprintf(b, "#### %s — %s\n\n", d.DisplayID, d.Title)

	severity := d.Severity
	if d.SeverityAdjusted != nil {
		severity = fmt.Sprintf("%s → %s", d.Severity, *d.SeverityAdjusted)
	}
	fmt.Fprintf(b, "%s · %s · %s\n\n", d.Class, severity, d.VerificationStatus)

	fmt.Fprintf(b, "##### Executive summary\n\n%s\n\n", d.ExecutiveSummary)
	fmt.Fprintf(b, "##### Technical description\n\n%s\n\n", d.TechnicalDescription)
	fmt.Fprintf(b, "##### Recommendation\n\n%s\n\n", d.Recommendation)

	if d.SeverityAdjustReason != "" {
		fmt.Fprintf(b, "##### Severity adjustment\n\n%s\n\n", d.SeverityAdjustReason)
	}
	if d.CVSSVector != nil {
		b.WriteString("CVSS: " + *d.CVSSVector)
		if d.CVSSScore != nil {
			fmt.Fprintf(b, " (%s)", strconv.FormatFloat(*d.CVSSScore, 'f', -1, 64))
		}
		b.WriteString("\n\n")
	}
	if d.DefenseNote != "" {
		fmt.Fprintf(b, "##### Defense note\n\n%s\n\n", d.DefenseNote)
	}
	if d.DeepeningImpact != "" {
		fmt.Fprintf(b, "##### Impact deepening\n\n%s\n\n", d.DeepeningImpact)
	}
	if d.ChainNote != "" {
		fmt.Fprintf(b, "##### Chain note\n\n%s\n\n", d.ChainNote)
	}
	if d.RemediationDueOn != nil {
		fmt.Fprintf(b, "Remediation due %s\n\n", *d.RemediationDueOn)
	}
	for _, m := range d.Mappings {
		fmt.Fprintf(b, "- %s %s — %s\n", m.Taxonomy, m.Code, m.Label)
	}
	if len(d.Mappings) > 0 {
		b.WriteString("\n")
	}
	if d.Disposition != "" {
		b.WriteString("Disposition: " + d.Disposition)
		if d.DispositionReason != "" {
			b.WriteString(" — " + d.DispositionReason)
		}
		b.WriteString("\n\n")
	}
}

func writeMarkdownCoverageAnnex(b *strings.Builder, doc Document) {
	b.WriteString("## Coverage\n\n")
	if len(doc.CoverageRows) > 0 {
		b.WriteString("| Category | Test case | Status | Reason |\n")
		b.WriteString("| --- | --- | --- | --- |\n")
		for _, r := range doc.CoverageRows {
			fmt.Fprintf(b, "| %s | %s | %s | %s |\n",
				markdownTableCell(r.CategoryID), markdownTableCell(r.TestCaseCode),
				markdownTableCell(r.Status), markdownTableCell(r.Reason))
		}
		b.WriteString("\n")
	}
	if len(doc.CoverageCategorySummaries) > 0 {
		b.WriteString("| Category | Status counts |\n")
		b.WriteString("| --- | --- |\n")
		for _, s := range doc.CoverageCategorySummaries {
			fmt.Fprintf(b, "| %s | %s |\n", markdownTableCell(s.CategoryID), markdownTableCell(formatStatusCounts(s.StatusCounts)))
		}
		b.WriteString("\n")
	}
}

// coverageStatusOrder is domain.CoverageStatus's own four values, fixed once here so
// formatStatusCounts never has to range over a map: a plain Go range over map[string]int, unlike
// html/template's own {{range}}, is not sorted, and would make two generations over the same
// coverage rows disagree on the order "tested_no_finding: 3, not_tested: 1" appears in -- exactly
// the class of bug task 7.8 asks this package to be free of.
var coverageStatusOrder = []domain.CoverageStatus{
	domain.CoverageTestedNoFinding, domain.CoverageTestedWithFinding,
	domain.CoverageNotTested, domain.CoverageNotApplicable,
}

// formatStatusCounts renders counts in coverageStatusOrder's fixed order, skipping any status this
// category never saw rather than printing "status: 0".
func formatStatusCounts(counts map[string]int) string {
	parts := make([]string, 0, len(counts))
	for _, status := range coverageStatusOrder {
		if n, ok := counts[string(status)]; ok {
			parts = append(parts, fmt.Sprintf("%s: %d", status, n))
		}
	}
	return strings.Join(parts, ", ")
}

// markdownTableCell makes s safe to place inside a Markdown table cell: a literal newline or
// carriage return would end the row early, and an unescaped pipe would be read as an extra column
// boundary. Both are replaced rather than dropped, so the value stays fully present in the row, just
// no longer able to break its shape.
func markdownTableCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.ReplaceAll(s, "|", `\|`)
}

// GenerateKit renders doc as the manual assembly kit docs/prd.md section 12.3 asks for: content
// organised by finding, and by asset when there is more than one, without the document structure
// GenerateMarkdown imposes -- no cover, no matrix, no coverage annex, nothing meant to be read start
// to finish. Every field is handed over as its own labelled, fenced block instead of flowing prose,
// so a pentester can copy exactly one block into a word processor at a time without PEART's own
// labels or a neighbouring field bleeding into it.
//
// Every fence GenerateKit constructs is sized by content.MarkdownFence to the longest backtick run
// actually present in the field, docs/security.md section 4.2's own rule for this context: a field
// containing its own fenced block (restricted Markdown allows one) or an attacker-chosen run of
// backticks must never be able to close the kit's own fence early and inject content that reads as
// if it came from outside that field.
func GenerateKit(doc Document) (string, error) {
	var b strings.Builder

	for _, group := range doc.AssetGroups {
		if doc.GroupByAsset {
			fmt.Fprintf(&b, "## %s\n\n", group.Asset.Name)
		}
		for _, d := range group.Details {
			writeKitFinding(&b, d)
		}
	}

	return b.String(), nil
}

func writeKitFinding(b *strings.Builder, d FindingDetail) {
	fmt.Fprintf(b, "### %s — %s\n\n", d.DisplayID, d.Title)

	writeKitField(b, "Executive summary", d.ExecutiveSummary)
	writeKitField(b, "Technical description", d.TechnicalDescription)
	writeKitField(b, "Recommendation", d.Recommendation)
	writeKitField(b, "Severity adjustment reason", d.SeverityAdjustReason)
	writeKitField(b, "Defense note", d.DefenseNote)
	writeKitField(b, "Impact deepening", d.DeepeningImpact)
	writeKitField(b, "Chain note", d.ChainNote)
	writeKitField(b, "Disposition reason", d.DispositionReason)
}

// writeKitField writes one labelled, fenced block, or nothing at all when value is empty: an empty
// field is not part of this finding's Obrigatório/Opcional content docs/prd.md section 4.2 names,
// or was gated off by the profile, and inventing a heading with an empty body under it would claim
// structure that is not there.
func writeKitField(b *strings.Builder, label, value string) {
	if value == "" {
		return
	}
	fmt.Fprintf(b, "**%s**\n\n%s\n\n", label, content.MarkdownCodeBlock(value, ""))
}
