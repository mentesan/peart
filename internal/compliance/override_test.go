// SPDX-License-Identifier: AGPL-3.0-only

package compliance

import "testing"

// fwSecondTest is a second, made-up framework used only to prove ComposeControls has no NIST-specific
// code path: task COMPLIANCE-OVERRIDE-CHECKPOINT requires the override mechanism to be generic by
// framework from the start, even though NIST is the only framework with real data today.
const fwSecondTest = "TEST-FRAMEWORK-2"

// TestComposeControls is table-driven over derived+overrides pairs, covering every composition rule
// the ticket names: addition sums, removal subtracts, refinement overrides relation/confidence/
// condition, and an override on a control absent from derived still appears (same code path as
// addition, since ComposeControls does not distinguish "add" from "refine" on a missing control).
func TestComposeControls(t *testing.T) {
	tests := []struct {
		name      string
		framework string
		derived   []DerivedControl
		overrides []Override
		want      []ComposedControl
	}{
		{
			name:      "no overrides returns derived as-is, uncurated",
			framework: FrameworkNIST80053,
			derived: []DerivedControl{
				{ControlID: "AC-3", Relation: "mitigates", Confidence: "high", Justification: "path"},
			},
			want: []ComposedControl{
				{Framework: FrameworkNIST80053, ControlID: "AC-3", Relation: "mitigates", Confidence: "high"},
			},
		},
		{
			name:      "add sums a control the crosswalk did not derive",
			framework: FrameworkNIST80053,
			derived: []DerivedControl{
				{ControlID: "AC-3", Relation: "mitigates", Confidence: "high"},
			},
			overrides: []Override{
				{Framework: FrameworkNIST80053, Control: "SC-8", Op: OpAdd, Relation: "mitigates", Confidence: "high"},
			},
			want: []ComposedControl{
				{Framework: FrameworkNIST80053, ControlID: "AC-3", Relation: "mitigates", Confidence: "high"},
				{
					Framework: FrameworkNIST80053, ControlID: "SC-8", Relation: "mitigates", Confidence: "high",
					Curated: true,
				},
			},
		},
		{
			name:      "override on a control absent from derived still appears",
			framework: FrameworkNIST80053,
			overrides: []Override{
				{
					Framework: FrameworkNIST80053, Control: "IA-2(8)", Op: OpAdd,
					Relation: "supports", Confidence: "conditional", Condition: "when MFA is enforced",
				},
			},
			want: []ComposedControl{
				{
					Framework: FrameworkNIST80053, ControlID: "IA-2(8)", Relation: "supports",
					Confidence: "conditional", Condition: "when MFA is enforced", Curated: true,
				},
			},
		},
		{
			name:      "remove subtracts a derived control",
			framework: FrameworkNIST80053,
			derived: []DerivedControl{
				{ControlID: "AC-3", Relation: "mitigates", Confidence: "high"},
				{ControlID: "SI-10", Relation: "mitigates", Confidence: "high"},
			},
			overrides: []Override{
				{Framework: FrameworkNIST80053, Control: "SI-10", Op: OpRemove},
			},
			want: []ComposedControl{
				{Framework: FrameworkNIST80053, ControlID: "AC-3", Relation: "mitigates", Confidence: "high"},
			},
		},
		{
			name:      "refine overrides relation, confidence and condition, keeping the control curated",
			framework: FrameworkNIST80053,
			derived: []DerivedControl{
				{ControlID: "SC-13", Relation: "mitigates", Confidence: "conditional", Condition: "weak crypto"},
			},
			overrides: []Override{
				{
					Framework: FrameworkNIST80053, Control: "SC-13", Op: OpRefine,
					Relation: "supports", Confidence: "high", Condition: "",
				},
			},
			want: []ComposedControl{
				{
					Framework: FrameworkNIST80053, ControlID: "SC-13", Relation: "supports", Confidence: "high",
					Curated: true,
				},
			},
		},
		{
			name:      "an override for a different framework is ignored",
			framework: FrameworkNIST80053,
			derived: []DerivedControl{
				{ControlID: "AC-3", Relation: "mitigates", Confidence: "high"},
			},
			overrides: []Override{
				{Framework: fwSecondTest, Control: "AC-3", Op: OpRemove},
			},
			want: []ComposedControl{
				{Framework: FrameworkNIST80053, ControlID: "AC-3", Relation: "mitigates", Confidence: "high"},
			},
		},
		{
			name:      "a second, made-up framework composes with no NIST-specific behaviour",
			framework: fwSecondTest,
			derived: []DerivedControl{
				{ControlID: "X-1", Relation: "mitigates", Confidence: "high"},
			},
			overrides: []Override{
				{Framework: fwSecondTest, Control: "X-1", Op: OpRemove},
				{Framework: fwSecondTest, Control: "X-2", Op: OpAdd, Relation: "supports", Confidence: "high"},
			},
			want: []ComposedControl{
				{Framework: fwSecondTest, ControlID: "X-2", Relation: "supports", Confidence: "high", Curated: true},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ComposeControls(tt.framework, tt.derived, tt.overrides)
			assertComposedEqual(t, got, tt.want)
		})
	}
}

// TestComposeControlsRemovalResistsReDerivation is the mutation-verified case the ticket names
// explicitly: a curated removal must stay removed even if the catalogue derives the control again
// later, because ComposeControls receives overrides as a value and never looks them up or reconciles
// them against derived on its own. Calling ComposeControls twice with the same overrides but two
// different derived sets (simulating a catalogue edit that reintroduces the control) proves the
// removal holds both times.
func TestComposeControlsRemovalResistsReDerivation(t *testing.T) {
	overrides := []Override{
		{Framework: FrameworkNIST80053, Control: "SI-10", Op: OpRemove},
	}

	before := ComposeControls(FrameworkNIST80053, []DerivedControl{
		{ControlID: "AC-3", Relation: "mitigates", Confidence: "high"},
		{ControlID: "SI-10", Relation: "mitigates", Confidence: "high"},
	}, overrides)
	assertComposedEqual(t, before, []ComposedControl{
		{Framework: FrameworkNIST80053, ControlID: "AC-3", Relation: "mitigates", Confidence: "high"},
	})

	// Simulates a later catalogue edit or relinked technique that derives SI-10 again -- the override
	// was set against the earlier state and must not be silently undone by it.
	after := ComposeControls(FrameworkNIST80053, []DerivedControl{
		{ControlID: "AC-3", Relation: "mitigates", Confidence: "high"},
		{ControlID: "SI-10", Relation: "mitigates", Confidence: "high"},
		{ControlID: "SC-8", Relation: "mitigates", Confidence: "high"},
	}, overrides)
	assertComposedEqual(t, after, []ComposedControl{
		{Framework: FrameworkNIST80053, ControlID: "AC-3", Relation: "mitigates", Confidence: "high"},
		{Framework: FrameworkNIST80053, ControlID: "SC-8", Relation: "mitigates", Confidence: "high"},
	})
}

func assertComposedEqual(t *testing.T, got, want []ComposedControl) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("ComposeControls returned %d controls, want %d\ngot:  %+v\nwant: %+v", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("control %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
