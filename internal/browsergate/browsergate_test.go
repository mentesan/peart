// SPDX-License-Identifier: AGPL-3.0-only

package browsergate

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// probeTook is a duration a probe could plausibly have taken, distinctive enough that finding it in
// a message proves it was carried there rather than coinciding with something else in the sentence.
const probeTook = 1500 * time.Millisecond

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
			message, fatal := Verdict(probeErr, probeTook, tc.required)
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
		message, _ := Verdict(probeErr, probeTook, required)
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

// TestSayProbeOutcomeSpeaksWhenABrowserStartedAndNotWhenNoneDid is the whole subject of task
// THE-PROBE-SAYS-HOW-LONG-IT-TOOK, and it is asserted in both directions because each one is a
// different defect. Saying nothing on success is the state the task found: a gate readable only at
// its tail, with three refusals against ProbeTimeout in two days and no idea what a working probe
// costs. Saying something on failure would be the opposite one: two messages about a single
// refusal, in a log that already carries the cause with the duration beside it.
func TestSayProbeOutcomeSpeaksWhenABrowserStartedAndNotWhenNoneDid(t *testing.T) {
	for _, tc := range []struct {
		name     string
		probeErr error
		wantLine bool
		why      string
	}{
		{
			name: "a browser started", probeErr: nil, wantLine: true,
			why: "this is the reading the whole task is for, and it is the one that did not exist",
		},
		{
			name: "no browser started", probeErr: errors.New("websocket url timeout reached"),
			wantLine: false,
			why: "Verdict already says how long the refusal took, next to the cause, and one" +
				" refusal reported twice is how a reader starts looking for two events",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			SayProbeOutcome(&out, "webtest", probeTook, tc.probeErr)

			if got := out.String() != ""; got != tc.wantLine {
				t.Fatalf("wrote something = %t, want %t (output %q): %s", got, tc.wantLine,
					out.String(), tc.why)
			}
			if !tc.wantLine {
				return
			}
			line := out.String()
			if !strings.HasPrefix(line, probeLinePrefix) {
				t.Errorf("line = %q, and it does not start with %q: a series is assembled out of"+
					" many job logs by grep, and the prefix is what makes that possible",
					line, probeLinePrefix)
			}
			if !strings.HasSuffix(line, "\n") {
				t.Errorf("line = %q, and it is not one line: whatever the suite writes next would"+
					" land on the end of this reading", line)
			}
			for _, want := range []string{
				"launcher=webtest",
				"took=" + probeTook.String(),
				"limit=" + ProbeTimeout.String(),
			} {
				if !strings.Contains(line, want) {
					t.Errorf("line = %q, want it to carry %q", line, want)
				}
			}
		})
	}
}

// TestSayProbeOutcomeCarriesTheLimitItWasMeasuredAgainst pins the field that keeps an old reading
// interpretable. The decision this line feeds is about ProbeTimeout, so the day that constant moves
// is the day every point already in a log has to say which ceiling it was measured under. A line
// that named only the duration would turn the series into numbers whose meaning nobody can
// recover, and reading the constant out of the current tree is exactly the wrong answer, because
// the current tree is not the tree that printed the line.
func TestSayProbeOutcomeCarriesTheLimitItWasMeasuredAgainst(t *testing.T) {
	var out bytes.Buffer
	SayProbeOutcome(&out, "httpapi", probeTook, nil)

	if ProbeTimeout.String() == probeTook.String() {
		t.Fatal("this case cannot tell the two fields apart while they render the same, so the" +
			" duration above has to differ from ProbeTimeout")
	}
	if !strings.Contains(out.String(), "limit="+ProbeTimeout.String()) {
		t.Errorf("line = %q, and it does not say which ceiling the reading was taken under",
			out.String())
	}
}

// TestBothProbesSayTheSameSentence is the mechanical half of what keeps two suites comparable. The
// two probes launch different browsers -- internal/webtest with its own window size and profile,
// internal/httpapi with the allocator's defaults -- so their durations differ systematically and
// the launcher field exists to let a reader slice them apart. That field is also the ONLY thing
// allowed to differ: two independently worded lines would be two series that no single grep
// collects, which is the duplication the task's own brief refuses.
func TestBothProbesSayTheSameSentence(t *testing.T) {
	var webtest, httpapi bytes.Buffer
	SayProbeOutcome(&webtest, "webtest", probeTook, nil)
	SayProbeOutcome(&httpapi, "httpapi", probeTook, nil)

	normalise := func(line string) string {
		return strings.ReplaceAll(strings.ReplaceAll(line, "webtest", "<launcher>"), "httpapi",
			"<launcher>")
	}
	if normalise(webtest.String()) != normalise(httpapi.String()) {
		t.Errorf("the two probes write lines that differ in more than the launcher they name:"+
			"\nwebtest = %q\nhttpapi = %q", webtest.String(), httpapi.String())
	}
	if webtest.String() == httpapi.String() {
		t.Errorf("both probes write the same line, so a log holding readings from both says"+
			" nothing about which browser each one timed\nline = %q", webtest.String())
	}
}

// TestVerdictSaysHowLongTheProbeWaited is the refusal's half of the same report, in both modes
// because the duration is the same fact in both. What it buys the reader is the distinction a
// refusal could not previously express: a browser that failed to start says so in milliseconds, and
// a browser that never finished starting says so at the ceiling, and until this number was on the
// line those two arrived as one sentence.
func TestVerdictSaysHowLongTheProbeWaited(t *testing.T) {
	probeErr := errors.New("websocket url timeout reached")
	for _, required := range []bool{false, true} {
		message, _ := Verdict(probeErr, ProbeTimeout, required)
		if !strings.Contains(message, ProbeTimeout.String()) {
			t.Errorf("required=%t: message = %q, and it never says the probe waited the whole"+
				" %s it is allowed", required, message, ProbeTimeout)
		}
		quick, _ := Verdict(probeErr, 120*time.Millisecond, required)
		if !strings.Contains(quick, "120ms") {
			t.Errorf("required=%t: message = %q, and it never says the probe gave up in 120ms,"+
				" which is the reading that means the browser refused rather than hung",
				required, quick)
		}
	}
}
