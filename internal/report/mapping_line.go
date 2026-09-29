// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"fmt"
	"strings"

	"github.com/mentesan/peart/internal/domain"
)

// mappingSeparator is what stands between two codes on the classification line. A middle dot rather
// than a comma: the codes are labels, not a sentence's list, and a comma next to "CWE-653 (Improper
// Isolation or Compartmentalization)" reads as part of the parenthesis it just left.
const mappingSeparator = " · "

// classificationLine composes a finding's classification as the one line both report formats print.
//
// It exists as a function rather than twice in two templates because markdown.go and html.go are two
// renderers of one model: if one compacts and the other does not, the client receives two documents
// that disagree about the same finding. TestMarkdownAndHTMLAgreeOnTheClassification is what holds
// them together.
//
// Two decisions live here.
//
// The taxonomy is never printed. It is a storage enum -- cwe, owasp, capec, other -- and it was
// reaching the client in lowercase, calling ASVS "owasp". It is also redundant: normalizeTechniqueMapping
// (internal/store) prefixes a code with its own framework whenever the code does not already start
// with it, so CWE-653, ASVS V1.2.1, WSTG-CONF-11 and OWASP A01 all identify themselves. The one
// entry that may not is a hand-curated "other" whose code the pentester typed, and that text is
// theirs and goes out as they wrote it.
//
// The label is spelled out for CWE only. A business reader does not decode CWE-653 from memory,
// while anyone consulting ASVS or WSTG recognises the code -- and those titles are long enough to
// dominate the line without adding anything to it.
//
// Nothing is grouped by family. Taxonomy is a storage axis, not a reading one, and grouping would
// need either a third rule deriving the family from the code's prefix -- the duplication the two
// preceding tasks removed -- or the framework carried in the snapshot, which changes the canonical
// encoding and therefore the content hash. The order the entries already arrive in is
// domain.FindingSnapshot.Canonical's own, by (Taxonomy, Code), which is stable and enough.
//
// An empty slice yields an empty string, and both callers print nothing at all for it: a finding
// with no classification says nothing, never "Classification: —".
func classificationLine(mappings []domain.FindingMapping) string {
	parts := make([]string, 0, len(mappings))
	for _, m := range mappings {
		parts = append(parts, classificationEntry(m))
	}
	return strings.Join(parts, mappingSeparator)
}

// classificationEntry is one code as it is printed: the code alone, or the code followed by its
// label in parentheses when the label is worth the width -- see classificationLine's own comment.
func classificationEntry(m domain.FindingMapping) string {
	if reproducesCWETitle(m) {
		return m.Code + " (" + m.Label + ")"
	}
	return m.Code
}

// reproducesCWETitle reports whether printing m puts MITRE's own words on the page: a cwe entry that
// carries a title of its own, which is what classificationEntry spells out in parentheses.
//
// One expression, called by the two places that must agree about it -- what gets printed, and whether
// the report carries the notice saying where it came from. A curated cwe with no title is a real case
// (the pentester types the code and leaves the title blank): the line then says "CWE-79" and nothing
// of MITRE's is reproduced, so no notice is owed. Written twice, in neighbouring functions, these two
// answers drift apart in a couple of months and the report starts attributing text it never printed.
func reproducesCWETitle(m domain.FindingMapping) bool {
	return m.Taxonomy == "cwe" && m.Label != "" && m.Label != m.Code
}

// cweCatalogueVersion is the CWE release the titles this product reproduces were taken from, and the
// version the delivered report names (task REPORT-CARRIES-ITS-MITRE-NOTICE).
//
// The titles arrive here from the embedded technique catalogue, whose own header declares the same
// version in its attribution line. Two places, one fact: TestMitreNoticeNamesTheEmbeddedCatalogueVersion
// reads that header and fails when the two disagree, so updating the catalogue without updating this
// constant stops make check instead of shipping a report that names the wrong release. A constant with
// a test rather than a value read at render time, so this package keeps no runtime dependency on
// catalogs/ -- the alternative, and its cost, are in the task's own report.
const cweCatalogueVersion = "4.20"

// mitreNotice is the notice the delivered report carries when it reproduces CWE titles, in the
// document's own language, or the empty string when it reproduces none.
//
// One function for both renderers, for the same reason classificationLine is one: a notice printed by
// markdown and missing from the PDF, or worded differently in each, is two documents disagreeing about
// where the same text came from. TestMarkdownAndHTMLAgreeOnTheMitreNotice holds them together.
//
// Emitted only when a classification line actually prints a MITRE title, which is not the same as
// classifying under cwe: reproducesCWETitle is the one condition both this and the printing itself
// ask. A notice on every report, including those that reproduce nothing, is a frame: it stops being
// read, and then it stops being true. ASVS and WSTG are deliberately not covered: the report prints
// their codes and never their titles (classificationLine's own comment), and a code is a reference.
func mitreNotice(doc Document, labels Labels) string {
	if !sectionActive(doc.Sections, SectionFindingsDetail) || !reproducesAnyCWETitle(doc) {
		return ""
	}
	return fmt.Sprintf(labels.MitreCWENotice, cweCatalogueVersion)
}

// reproducesAnyCWETitle reports whether this document prints at least one MITRE title. One is enough:
// a report where one finding names a titled CWE and another an untitled one did reproduce text, and
// the condition is never "every entry has a title".
func reproducesAnyCWETitle(doc Document) bool {
	for _, group := range doc.AssetGroups {
		for _, detail := range group.Details {
			for _, m := range detail.Mappings {
				if reproducesCWETitle(m) {
					return true
				}
			}
		}
	}
	return false
}
