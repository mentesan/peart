// SPDX-License-Identifier: AGPL-3.0-only

package browsergate

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// TestVerdictHasBothModes is the whole subject of this package, and it is asserted in both
// directions on purpose: a guard that always failed would satisfy the strict half alone, and a
// guard that always skipped is exactly the behaviour this package was written to end.
func TestVerdictHasBothModes(t *testing.T) {
	probeErr := errors.New("chrome failed to start: No usable sandbox!")

	for _, tc := range []struct {
		name      string
		required  bool
		wantFatal bool
		wantText  []string
		why       string
	}{
		{
			name: "not required", required: false, wantFatal: false,
			wantText: []string{"skipping", "No usable sandbox!"},
			why: "a contributor without a browser installed must not have go test ./... fail," +
				" and the reason still has to say what was wrong",
		},
		{
			name: "required", required: true, wantFatal: true,
			wantText: []string{"No usable sandbox!", RequireEnv},
			why: "on a runner, no browser means the suite vanished; the message names the switch" +
				" because whoever reads it is the one who needs to know which one produced it",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message, fatal := Verdict(probeErr, tc.required)
			if fatal != tc.wantFatal {
				t.Errorf("fatal = %t, want %t: %s", fatal, tc.wantFatal, tc.why)
			}
			for _, want := range tc.wantText {
				if !strings.Contains(message, want) {
					t.Errorf("message = %q, want it to contain %q: %s", message, want, tc.why)
				}
			}
		})
	}
}

// TestVerdictCarriesTheCauseInEitherMode: the cause is the same fact in both modes, and a message
// that dropped it in the strict one would send the reader looking for a switch instead of for a
// browser that will not start.
func TestVerdictCarriesTheCauseInEitherMode(t *testing.T) {
	probeErr := errors.New("exec: \"chrome\": executable file not found in $PATH")
	for _, required := range []bool{false, true} {
		message, _ := Verdict(probeErr, required)
		if !strings.Contains(message, probeErr.Error()) {
			t.Errorf("required=%t: message = %q, and it never names the launch error", required, message)
		}
	}
}

// TestRequiredReadsItsOwnVariable pins the two halves that make this switch safe to own: the name
// belongs to this project, so no generic CI variable turns it on by accident, and any non-empty
// value counts, so nobody has to guess which spelling of true the code wanted.
func TestRequiredReadsItsOwnVariable(t *testing.T) {
	if !strings.HasPrefix(RequireEnv, "PEART_") {
		t.Errorf("RequireEnv = %q, and a variable without this project's own prefix can be set by"+
			" somebody else's pipeline without anybody here choosing it", RequireEnv)
	}

	for _, tc := range []struct {
		name  string
		set   bool
		value string
		want  bool
	}{
		{name: "unset", set: false, want: false},
		{name: "empty", set: true, value: "", want: false},
		{name: "one", set: true, value: "1", want: true},
		{name: "zero is still set", set: true, value: "0", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.set {
				t.Setenv(RequireEnv, tc.value)
			} else {
				t.Setenv(RequireEnv, "")
				if err := osUnset(RequireEnv); err != nil {
					t.Fatalf("unset %s: %v", RequireEnv, err)
				}
			}
			if got := Required(); got != tc.want {
				t.Errorf("Required() = %t, want %t", got, tc.want)
			}
		})
	}
}

// osUnset removes a variable for the rest of a test. t.Setenv above restores whatever was there on
// cleanup, including the removal this performs, which is why the two are used together rather than
// this being a bare os.Unsetenv in a test that then leaks it.
func osUnset(name string) error {
	return os.Unsetenv(name)
}
