// SPDX-License-Identifier: AGPL-3.0-only

package sidecargate_test

import (
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/sidecargate"
)

func TestRequired(t *testing.T) {
	tests := []struct {
		name  string
		value string
		set   bool
		want  bool
	}{
		{"unset is off, which is what every machine that never heard of it does", "", false, false},
		{"empty is off too, so an unset variable and an empty one agree", "", true, false},
		{"one is on", "1", true, true},
		{"zero is on, because this is a switch and not a flag", "0", true, true},
		{"any other value is on", "yes please", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.set {
				t.Setenv(sidecargate.RequireEnv, tt.value)
			} else {
				// Setenv to empty is the only way to guarantee absence here: the process may have
				// inherited the variable, and this case is about what an untouched machine sees.
				t.Setenv(sidecargate.RequireEnv, "")
			}
			if got := sidecargate.Required(); got != tt.want {
				t.Errorf("Required() = %v, want %v for %q", got, tt.want, tt.value)
			}
		})
	}
}

func TestVerdict(t *testing.T) {
	candidates := []string{"render/.venv/bin/python", "python3", "python"}

	tests := []struct {
		name       string
		required   bool
		wantFatal  bool
		wantInMsg  []string
		wantNotMsg []string
	}{
		{
			name:      "not required skips with the message this tree already had",
			required:  false,
			wantFatal: false,
			wantInMsg: []string{
				"no Python with weasyprint importable",
				"there is nothing to run it with",
			},
			// The skip must not name the switch: a contributor who never set it would be sent to
			// look up a variable that has nothing to do with why their machine skipped.
			wantNotMsg: []string{sidecargate.RequireEnv, "render/.venv/bin/python"},
		},
		{
			name:      "required fails naming what is missing, what was tried and the way back",
			required:  true,
			wantFatal: true,
			wantInMsg: []string{
				"no Python with weasyprint importable",
				"render/.venv/bin/python, python3, python",
				sidecargate.RequireEnv,
				"make sidecar-proofs",
				"pango",
			},
			wantNotMsg: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			message, fatal := sidecargate.Verdict(candidates, tt.required)
			if fatal != tt.wantFatal {
				t.Errorf("fatal = %v, want %v", fatal, tt.wantFatal)
			}
			for _, want := range tt.wantInMsg {
				if !strings.Contains(message, want) {
					t.Errorf("message does not mention %q:\n%s", want, message)
				}
			}
			for _, unwanted := range tt.wantNotMsg {
				if strings.Contains(message, unwanted) {
					t.Errorf("message should not mention %q:\n%s", unwanted, message)
				}
			}
		})
	}
}

// TestVerdictIsAPureFunctionOfItsArgument is the half that matters for a switch: the decision has to
// follow the argument and not the environment the test happens to run in, or a run with the variable
// set would turn every skip into a failure in places that never asked.
func TestVerdictIsAPureFunctionOfItsArgument(t *testing.T) {
	t.Setenv(sidecargate.RequireEnv, "1")
	if _, fatal := sidecargate.Verdict(nil, false); fatal {
		t.Error("Verdict(_, false) is fatal while the variable is set: it read the environment")
	}
	t.Setenv(sidecargate.RequireEnv, "")
	if _, fatal := sidecargate.Verdict(nil, true); !fatal {
		t.Error("Verdict(_, true) is not fatal while the variable is unset: it read the environment")
	}
}
