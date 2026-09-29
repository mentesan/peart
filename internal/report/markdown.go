// SPDX-License-Identifier: AGPL-3.0-only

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
	labels := ResolveLabels(doc.Locale)

	if sectionActive(doc.Sections, SectionCover) {
		writeMarkdownCover(&b, doc.Cover, doc.ReleaseIdentifier, labels)
	}
	if sectionActive(doc.Sections, SectionEngagementInfo) {
		writeMarkdownEngagementInfo(&b, doc.Cover, labels)
	}
	if sectionActive(doc.Sections, SectionScopeMethodology) {
		writeMarkdownScopeMethodology(&b, doc, labels)
	}
	if sectionActive(doc.Sections, SectionFindingsMatrix) {
		writeMarkdownFindingsMatrix(&b, doc, labels)
	}
	if lines := complianceProvenanceLines(doc); len(lines) > 0 {
		writeMarkdownComplianceProvenance(&b, lines, labels)
	}
	if sectionActive(doc.Sections, SectionFindingsDetail) {
		writeMarkdownFindingsDetail(&b, doc, labels)
	}
	if doc.PrivacyNoticeActive {
		writeMarkdownPrivacyNotice(&b, doc, labels)
	}
	if sectionActive(doc.Sections, SectionCoverageAnnex) {
		writeMarkdownCoverageAnnex(&b, doc, labels)
	}
	if sectionActive(doc.Sections, SectionConclusion) && doc.Conclusion != "" {
		fmt.Fprintf(&b, "## %s\n\n%s\n\n", labels.SectionConclusion, doc.Conclusion)
	}

	return b.String(), nil
}

func writeMarkdownCover(b *strings.Builder, c Cover, releaseIdentifier string, labels Labels) {
	fmt.Fprintf(b, "# %s\n\n%s (%s)\n\n", c.ClientName, c.EngagementTitle, c.EngagementCode)
	for _, a := range c.Authorizers {
		fmt.Fprintf(b, "- %s — %s\n", a.Name, a.Role)
	}
	if releaseIdentifier != "" {
		fmt.Fprintf(b, "\n%s: %s\n", labels.ReleaseIdentifierLabel, releaseIdentifier)
	}
	b.WriteString("\n")
}

func writeMarkdownEngagementInfo(b *strings.Builder, c Cover, labels Labels) {
	fmt.Fprintf(b, "## %s\n\n", labels.SectionEngagement)
	if c.StartsOn != nil {
		fmt.Fprintf(b, "- %s: %s\n", labels.ColumnStart, derefString(c.StartsOn))
	}
	if c.EndsOn != nil {
		fmt.Fprintf(b, "- %s: %s\n", labels.ColumnEnd, derefString(c.EndsOn))
	}
	if c.TestWindowStart != nil || c.TestWindowEnd != nil {
		fmt.Fprintf(b, "- %s: %s – %s (%s)\n", labels.ColumnTestWindow, derefString(c.TestWindowStart), derefString(c.TestWindowEnd), c.Timezone)
	}
	b.WriteString("\n")

	fmt.Fprintf(b, "### %s\n\n", labels.SubsectionAssets)
	for _, a := range c.Assets {
		fmt.Fprintf(b, "- %s (%s)\n", a.Name, a.Kind)
	}
	b.WriteString("\n")
}

// writeMarkdownScopeMethodology mirrors html.go's pageTemplate own restructured scope_methodology
// block exactly, in the order the user described: opening wording, confidentiality, scope (with
// the auto-composed window sentence), scope limitations, test type, objective, legal aspects,
// methodology, contact information. Each optional field is written only when non-empty; ScopeText
// and MethodologyText, mandatory, always print even when empty, the same as before this task.
func writeMarkdownScopeMethodology(b *strings.Builder, doc Document, labels Labels) {
	if doc.ReportOpeningTitle != "" {
		fmt.Fprintf(b, "# %s\n\n", doc.ReportOpeningTitle)
		if doc.ReportOpeningText != "" {
			fmt.Fprintf(b, "%s\n\n", doc.ReportOpeningText)
		}
	}
	if doc.ConfidentialityText != "" {
		fmt.Fprintf(b, "## %s\n\n%s\n\n", labels.SectionConfidentiality, doc.ConfidentialityText)
	}

	fmt.Fprintf(b, "## %s\n\n", labels.SectionScope)
	if doc.ScopeWindowSentence != "" {
		fmt.Fprintf(b, "%s\n\n", doc.ScopeWindowSentence)
	}
	fmt.Fprintf(b, "%s\n\n", doc.ScopeText)

	if doc.ScopeLimitationsText != "" {
		fmt.Fprintf(b, "## %s\n\n%s\n\n", labels.SectionScopeLimitations, doc.ScopeLimitationsText)
	}
	if doc.TestTypeNotes != "" {
		fmt.Fprintf(b, "## %s\n\n%s\n\n", labels.SectionTestType, doc.TestTypeNotes)
	}
	if doc.ObjectiveText != "" {
		fmt.Fprintf(b, "## %s\n\n%s\n\n", labels.SectionObjective, doc.ObjectiveText)
	}
	if doc.LegalNotesText != "" {
		fmt.Fprintf(b, "## %s\n\n%s\n\n", labels.SectionLegalAspects, doc.LegalNotesText)
	}

	fmt.Fprintf(b, "## %s\n\n%s\n\n", labels.SectionMethodology, doc.MethodologyText)

	if len(doc.VersionHistory) > 0 {
		fmt.Fprintf(b, "## %s\n\n", labels.SectionVersionHistory)
		fmt.Fprintf(b, "| %s | %s | %s | %s |\n",
			labels.ColumnVersionDate, labels.ColumnVersionNumber, labels.ColumnVersionAuthor, labels.ColumnVersionNotes)
		b.WriteString("| --- | --- | --- | --- |\n")
		for _, v := range doc.VersionHistory {
			fmt.Fprintf(b, "| %s | %s | %s | %s |\n",
				markdownTableCell(v.Date), markdownTableCell(v.Version), markdownTableCell(v.Author), markdownTableCell(v.Notes))
		}
		b.WriteString("\n")
	}

	if doc.ContactInfoText != "" {
		fmt.Fprintf(b, "## %s\n\n%s\n\n", labels.SectionContactInfo, doc.ContactInfoText)
	}
}

func writeMarkdownFindingsMatrix(b *strings.Builder, doc Document, labels Labels) {
	fmt.Fprintf(b, "## %s\n\n", labels.SectionFindingsMatrix)
	if doc.FindingsSummaryIntro != "" {
		fmt.Fprintf(b, "%s\n\n", doc.FindingsSummaryIntro)
		// A table, not a list of bullets: the client asked to show, without exposing the findings
		// themselves, that the test happened and how each group ended (task
		// RETEST-SUMMARY-CROSSES-SEVERITY-AND-VERIFICATION). html.go prints the identical rows, in the
		// identical order, from the same Document field -- neither renderer counts anything itself.
		fmt.Fprintf(b, "| %s | %s | %s |\n", labels.ColumnSeverity, labels.ColumnCount, labels.ColumnVerification)
		b.WriteString("| --- | --- | --- |\n")
		for _, row := range doc.FindingsSummaryRows {
			fmt.Fprintf(b, "| %s | %d | %s |\n", row.Severity, row.Count, row.Verification)
		}
		b.WriteString("\n")
	}
	for _, group := range doc.AssetGroups {
		if doc.GroupByAsset {
			fmt.Fprintf(b, "### %s\n\n", group.Asset.Name)
		}
		// Reported directly (about the PDF path, html.go, but the same gap applies here): an asset
		// with zero findings must not get a table with only its own header row.
		if len(group.Matrix) == 0 {
			fmt.Fprintf(b, "%s\n\n", labels.NoFindings)
			continue
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n",
			labels.ColumnID, labels.ColumnTitle, labels.ColumnClass, labels.ColumnSeverity, labels.ColumnVerification)
		b.WriteString("| --- | --- | --- | --- | --- |\n")
		for _, m := range group.Matrix {
			severity := labels.SeverityLabel(m.Severity)
			if m.SeverityAdjusted != nil {
				severity = fmt.Sprintf("%s → %s", severity, labels.SeverityLabel(*m.SeverityAdjusted))
			}
			fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n",
				markdownTableCell(m.DisplayID), markdownTableCell(m.Title), markdownTableCell(labels.ClassAbbrLabel(m.Class)),
				markdownTableCell(severity), markdownTableCell(labels.VerificationLabel(m.VerificationStatus)))
		}
		b.WriteString("\n")
	}
}

func writeMarkdownFindingsDetail(b *strings.Builder, doc Document, labels Labels) {
	fmt.Fprintf(b, "## %s\n\n", labels.SectionFindingsDetail)
	for _, group := range doc.AssetGroups {
		if doc.GroupByAsset {
			fmt.Fprintf(b, "### %s\n\n", group.Asset.Name)
		}
		for _, d := range group.Details {
			writeMarkdownFindingDetail(b, d, labels)
		}
	}
	// At the foot of the section whose lines it is about, not on a page of its own: the notice answers
	// "where did these titles come from", and it is read where they are. Empty unless this document
	// actually reproduces a CWE title -- mitreNotice decides that for both renderers alike.
	if notice := mitreNotice(doc, labels); notice != "" {
		fmt.Fprintf(b, "%s\n\n", notice)
	}
}

// writeMarkdownComplianceProvenance prints the crosswalk provenance once for the whole document, just
// before the findings it qualifies. Called only with a non-empty list (GenerateMarkdown's own caller),
// so this never emits a heading over nothing.
func writeMarkdownComplianceProvenance(b *strings.Builder, lines []string, labels Labels) {
	fmt.Fprintf(b, "## %s\n\n", labels.SectionComplianceProvenance)
	for _, line := range lines {
		fmt.Fprintf(b, "%s\n\n", line)
	}
}

// writeMarkdownPrivacyNotice mirrors html.go's own privacy-notice section (task PRIVACY-CROSSWALK):
// doc.PrivacyCaveatText and doc.PrivacyLimitationsText, already-fixed DPO-approved prose, printed
// verbatim exactly once, under this section's own translated heading -- never once per finding, never
// once per compliance block. Called only when doc.PrivacyNoticeActive is true (GenerateMarkdown's own
// caller), the same gate the html.go template's {{if .PrivacyNoticeActive}} checks.
func writeMarkdownPrivacyNotice(b *strings.Builder, doc Document, labels Labels) {
	fmt.Fprintf(b, "## %s\n\n%s\n\n%s\n\n", labels.SectionPrivacyNotice, doc.PrivacyCaveatText, doc.PrivacyLimitationsText)
}

func writeMarkdownFindingDetail(b *strings.Builder, d FindingDetail, labels Labels) {
	fmt.Fprintf(b, "#### %s — %s\n\n", d.DisplayID, d.Title)

	severity := labels.SeverityLabel(d.Severity)
	if d.SeverityAdjusted != nil {
		severity = fmt.Sprintf("%s → %s", severity, labels.SeverityLabel(*d.SeverityAdjusted))
	}
	fmt.Fprintf(b, "%s · %s · %s\n\n", labels.ClassLabel(d.Class), severity, labels.VerificationLabel(d.VerificationStatus))

	// The controls are this finding's own data and stay; the provenance of the crosswalk that produced
	// them is a fact about the framework, printed once for the document by
	// writeMarkdownComplianceProvenance above.
	for _, block := range d.ComplianceBlocks {
		fmt.Fprintf(b, "*%s*\n\n", block.ControlsText)
	}

	fmt.Fprintf(b, "##### %s\n\n%s\n\n", labels.HeadingExecutiveSummary, d.ExecutiveSummary)
	fmt.Fprintf(b, "##### %s\n\n%s\n\n", labels.HeadingTechnicalDescription, d.TechnicalDescription)
	if d.Risk != "" {
		fmt.Fprintf(b, "##### %s\n\n%s\n\n", labels.HeadingRisk, d.Risk)
	}
	fmt.Fprintf(b, "##### %s\n\n%s\n\n", labels.HeadingRecommendation, d.Recommendation)

	if d.SeverityAdjustReason != "" {
		fmt.Fprintf(b, "##### %s\n\n%s\n\n", labels.HeadingSeverityAdjustment, d.SeverityAdjustReason)
	}
	if d.CVSSVector != nil {
		b.WriteString("CVSS: " + *d.CVSSVector)
		if d.CVSSScore != nil {
			fmt.Fprintf(b, " (%s)", strconv.FormatFloat(*d.CVSSScore, 'f', -1, 64))
		}
		b.WriteString("\n\n")
	}
	if d.ReferencesNote != "" {
		fmt.Fprintf(b, "##### %s\n\n%s\n\n", labels.HeadingReferencesNote, d.ReferencesNote)
	}
	if d.DefenseNote != "" {
		fmt.Fprintf(b, "##### %s\n\n%s\n\n", labels.HeadingDefenseNote, d.DefenseNote)
	}
	if d.DeepeningImpact != "" {
		fmt.Fprintf(b, "##### %s\n\n%s\n\n", labels.HeadingImpactDeepening, d.DeepeningImpact)
	}
	if d.ChainNote != "" {
		fmt.Fprintf(b, "##### %s\n\n%s\n\n", labels.HeadingChainNote, d.ChainNote)
	}
	if d.RemediationDueOn != nil {
		fmt.Fprintf(b, "%s %s\n\n", labels.RemediationDuePrefix, *d.RemediationDueOn)
	}
	// One line, not one bullet per mapping: a list of five under a five-line description unbalances
	// the page, and a classification with more text than content costs the document credibility.
	// classificationLine decides the wording for both formats -- see its own comment.
	if line := classificationLine(d.Mappings); line != "" {
		fmt.Fprintf(b, "%s: %s\n\n", labels.ClassificationPrefix, line)
	}
	if d.Disposition != "" {
		b.WriteString(labels.DispositionPrefix + ": " + labels.DispositionLabel(d.Disposition))
		if d.DispositionReason != "" {
			b.WriteString(" — " + d.DispositionReason)
		}
		b.WriteString("\n\n")
	}
}

func writeMarkdownCoverageAnnex(b *strings.Builder, doc Document, labels Labels) {
	if len(doc.CoverageRows) == 0 && len(doc.CoverageCategorySummaries) == 0 {
		return
	}
	fmt.Fprintf(b, "## %s\n\n", labels.SectionCoverage)
	if len(doc.CoverageRows) > 0 {
		fmt.Fprintf(b, "| %s | %s | %s | %s |\n", labels.ColumnCategory, labels.ColumnTestCase, labels.ColumnStatus, labels.ColumnReason)
		b.WriteString("| --- | --- | --- | --- |\n")
		for _, r := range doc.CoverageRows {
			fmt.Fprintf(b, "| %s | %s | %s | %s |\n",
				markdownTableCell(r.CategoryID), markdownTableCell(r.TestCaseCode),
				markdownTableCell(labels.CoverageStatusLabel(r.Status)), markdownTableCell(r.Reason))
		}
		b.WriteString("\n")
	}
	if len(doc.CoverageCategorySummaries) > 0 {
		fmt.Fprintf(b, "| %s | %s |\n", labels.ColumnCategory, labels.ColumnStatusCounts)
		b.WriteString("| --- | --- |\n")
		for _, s := range doc.CoverageCategorySummaries {
			fmt.Fprintf(b, "| %s | %s |\n", markdownTableCell(s.CategoryID), markdownTableCell(formatStatusCounts(s.StatusCounts, labels)))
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
func formatStatusCounts(counts map[string]int, labels Labels) string {
	parts := make([]string, 0, len(counts))
	for _, status := range coverageStatusOrder {
		if n, ok := counts[string(status)]; ok {
			parts = append(parts, fmt.Sprintf("%s: %d", labels.CoverageStatusLabel(string(status)), n))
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
	writeKitField(b, "Risk", d.Risk)
	writeKitField(b, "Recommendation", d.Recommendation)
	writeKitField(b, "Severity adjustment reason", d.SeverityAdjustReason)
	writeKitField(b, "References", d.ReferencesNote)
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
