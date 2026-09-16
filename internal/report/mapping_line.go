package report

import (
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
	if m.Taxonomy == "cwe" && m.Label != "" && m.Label != m.Code {
		return m.Code + " (" + m.Label + ")"
	}
	return m.Code
}
