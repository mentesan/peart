// SPDX-License-Identifier: AGPL-3.0-only

package report

// complianceProvenanceLines is the crosswalk provenance the delivered document states once, one line
// per compliance framework it actually mapped something to, in the order the findings present them.
//
// It used to be printed under every mapped finding. Provenance is a fact about a framework, not about
// a finding: Input.ComplianceProvenance is a map framework -> versions, frozen at generation, and
// buildComplianceProvenance only picks the entry matching the finding's framework. A whole report
// therefore holds at most three distinct strings and usually one, which was being printed once per
// mapped finding -- forty times in a real report. A sentence repeated forty times stops being read,
// and the one the client's auditor needs to cite is the same in all of them.
//
// One function for both renderers, the same reason classificationLine and mitreNotice are one: a
// section printed by markdown and missing from the PDF, or ordered differently in each, is two
// documents disagreeing about the same report.
// TestMarkdownAndHTMLAgreeOnTheComplianceProvenance is what holds them together.
//
// Deduplicated by framework and not by text, because the framework is the unit the section is one
// line per: two frameworks that happened to compose the same sentence would still be two facts, and
// collapsing them would make the count stop matching the frameworks in use.
//
// Empty when the findings detail section is off, for the same reason mitreNotice is: this states
// where mappings printed elsewhere in the document came from, and with that section inactive there
// are none. Empty also when nothing is mapped at all, and a caller that gets nothing prints no
// heading -- never an empty section.
func complianceProvenanceLines(doc Document) []string {
	if !sectionActive(doc.Sections, SectionFindingsDetail) {
		return nil
	}
	seen := make(map[string]bool)
	var lines []string
	for _, group := range doc.AssetGroups {
		for _, detail := range group.Details {
			for _, block := range detail.ComplianceBlocks {
				if block.Provenance == "" || seen[block.Framework] {
					continue
				}
				seen[block.Framework] = true
				lines = append(lines, block.Provenance)
			}
		}
	}
	return lines
}
