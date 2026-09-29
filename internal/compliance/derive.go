// SPDX-License-Identifier: AGPL-3.0-only

package compliance

import "sort"

// DerivedControl is one compliance-framework control DeriveNISTControls (or a future framework's own
// deriver) resolved for a finding's own set of CWEs, carrying what a report needs to speak about it
// honestly: Relation and Confidence name the strongest link found among every CWE that reached this
// control (see DeriveNISTControls' own doc comment for what "strongest" means when two CWEs
// disagree), Condition is set only when Confidence is "conditional", and Justification is the
// crosswalk's own short reason for the winning link -- never shown verbatim in a report (the report's
// own wording is composed from Relation/Confidence/Condition instead, task COMPLIANCE-NIST-SLICE
// section 3), but available to a caller that wants it, e.g. a UI detail view.
//
// Deliberately not named for NIST specifically (task COMPLIANCE-OVERRIDE-CHECKPOINT): the shape a
// derived control carries -- an id plus relation/confidence/condition/justification -- is the same
// regardless of which framework's own crosswalk produced it, and Override/ComposeControls (override.go)
// are framework-generic by design; only DeriveNISTControls itself, and the crosswalk it reads, are
// NIST-specific, because that is the one framework this codebase has real data for today.
type DerivedControl struct {
	ControlID     string
	Relation      string
	Confidence    string
	Condition     string
	Justification string
}

// DeriveNISTControls returns the union of NIST 800-53 controls crosswalk maps for cwes: one
// DerivedControl per distinct control id, sorted for a deterministic report, never duplicated even
// when two different CWEs both name it. A CWE the crosswalk has no entry for contributes nothing --
// the honest-blank coverage this package's own doc comment names, not an error and not a guess. cwes
// may repeat or arrive in any order; the result never depends on either.
//
// When two of the finding's own CWEs both name the same control through different links, the
// STRONGER one wins: confidence is compared first (high beats conditional), then relation (mitigates
// beats supports) -- see strongerLink. A control genuinely relates with at least the best confidence
// any one of the finding's CWEs earns it, so downgrading it to the weaker of two true links would
// itself be a kind of dishonesty, the same direction as overclaiming a link the crosswalk never made.
func DeriveNISTControls(crosswalk NISTCrosswalk, cwes []string) []DerivedControl {
	wanted := make(map[string]bool, len(cwes))
	for _, c := range cwes {
		wanted[c] = true
	}

	byControl := make(map[string]NISTLink)
	for _, link := range crosswalk.Mappings {
		if !wanted[link.CWE] {
			continue
		}
		for _, controlID := range link.Controls {
			if existing, ok := byControl[controlID]; !ok || strongerLink(link, existing) {
				byControl[controlID] = link
			}
		}
	}

	out := make([]DerivedControl, 0, len(byControl))
	for controlID, link := range byControl {
		out = append(out, DerivedControl{
			ControlID: controlID, Relation: link.Relation, Confidence: link.Confidence,
			Condition: link.Condition, Justification: link.Justification,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ControlID < out[j].ControlID })
	return out
}

// strongerLink reports whether a should replace b as the link a control's own wording is built from:
// confidence decides first (high beats conditional), relation second (mitigates beats supports). See
// DeriveNISTControls' own doc comment for why the stronger of two true links wins.
func strongerLink(a, b NISTLink) bool {
	if a.Confidence != b.Confidence {
		return a.Confidence == "high"
	}
	if a.Relation != b.Relation {
		return a.Relation == "mitigates"
	}
	return false
}
