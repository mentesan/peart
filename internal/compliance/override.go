// SPDX-License-Identifier: AGPL-3.0-only

package compliance

import "sort"

// Op names what a specialist's own override does to a derived control (task
// COMPLIANCE-OVERRIDE-CHECKPOINT): OpAdd introduces a control the crosswalk did not derive; OpRemove
// suppresses one the crosswalk does derive, and keeps suppressing it even if a later crosswalk edit
// or relinked technique makes the crosswalk derive it again -- a removal is a decision about one
// finding, not a comment on whether the crosswalk is right, so ComposeControls never lets a later
// derivation quietly undo it; OpRefine keeps a derived control but overrides its own
// relation/confidence/condition. Mirrors compliance_control_override.op's own CHECK constraint
// exactly (migrations/0022_compliance_control_override.sql).
type Op string

const (
	OpAdd    Op = "add"
	OpRemove Op = "remove"
	OpRefine Op = "refine"
)

// Override is one specialist's own curated correction to a finding's derived controls, framework-
// generic by design (task COMPLIANCE-OVERRIDE-CHECKPOINT's own requirement: NIST is the only
// framework with real data today, but the mechanism must not need reopening for ISO/LGPD/CIS).
// Relation, Confidence and Condition are meaningful only for OpAdd and OpRefine; empty for OpRemove,
// which needs nothing but the control id it suppresses.
type Override struct {
	Framework  string
	Control    string
	Op         Op
	Relation   string
	Confidence string
	Condition  string
}

// ComposedControl is one control in a finding's own final, curation-aware view for one framework:
// either purely derived (Curated false) or touched by a human override, added new or refining a
// derived one (Curated true) -- the marker a report or an editor renders to distinguish the two, the
// same role finding.severity_adjusted plays next to finding.severity.
type ComposedControl struct {
	Framework  string
	ControlID  string
	Relation   string
	Confidence string
	Condition  string
	Curated    bool
}

// ComposeControls applies overrides on top of derived, returning framework's own final, effective
// set of controls: derived is what a framework's own live deriver (DeriveNISTControls today) computed
// fresh; overrides is whatever a specialist has curated for this finding and this framework, read
// as-is from storage -- frozen at whatever state it was last set to, never re-derived. "O derivado
// fica vivo, a sobreposição curada congela": a caller re-runs this against a freshly derived set every
// time the catalogue or the finding's own linked techniques change, and gets the SAME override
// decisions applied on top every time, because overrides is a value this function receives, never one
// it looks up or recomputes on its own.
//
// An override's own Control is matched against derived by ControlID. OpRemove suppresses it from the
// result outright, regardless of whether derived still produces it -- a stale-relative-to-the-
// override derived entry is not silently restored just because the catalogue still names it, the
// exact case task COMPLIANCE-OVERRIDE-CHECKPOINT's own tests are built around. OpAdd and OpRefine
// both insert or replace the control with the override's own Relation/Confidence/Condition rather
// than derived's, marking it Curated -- "um override explícito sobre um controle vence os atributos
// derivados daquele controle." Every control this function returns is tagged with framework, an
// opaque label copied through, never branched on: this function has no NIST-specific behaviour to
// generalise away, because it never had any framework-specific behaviour to begin with.
func ComposeControls(framework string, derived []DerivedControl, overrides []Override) []ComposedControl {
	byControl := make(map[string]ComposedControl, len(derived))
	for _, d := range derived {
		byControl[d.ControlID] = ComposedControl{
			Framework: framework, ControlID: d.ControlID,
			Relation: d.Relation, Confidence: d.Confidence, Condition: d.Condition,
		}
	}

	for _, o := range overrides {
		if o.Framework != framework {
			continue
		}
		switch o.Op {
		case OpRemove:
			delete(byControl, o.Control)
		case OpAdd, OpRefine:
			byControl[o.Control] = ComposedControl{
				Framework: framework, ControlID: o.Control,
				Relation: o.Relation, Confidence: o.Confidence, Condition: o.Condition,
				Curated: true,
			}
		}
	}

	out := make([]ComposedControl, 0, len(byControl))
	for _, c := range byControl {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ControlID < out[j].ControlID })
	return out
}
