// SPDX-License-Identifier: AGPL-3.0-only

package browserretry

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/browsergate"
	"gopkg.in/yaml.v3"
)

// script is the file under test, and the two browser jobs in ci.yml run this same path.
const script = "../../scripts/browser-suite.sh"

// attempt is what the stub suite does on one attempt: the log it prints and whether it succeeds. The
// last attempt in a case's list repeats for any attempt beyond it, so "the gate refuses every time"
// is one entry rather than four.
type attempt struct {
	log string
	ok  bool
}

// gateRefusalLog is the output of a test binary whose browser gate refused, with one FAIL line per
// test named. The message is browsergate.Verdict's own rather than a copy of it: the script decides
// by matching that sentence, so a fixture that spelled it out here would keep passing after the Go
// side was reworded, which is the one way this whole mechanism can be switched off in silence.
func gateRefusalLog(t *testing.T, names ...string) string {
	t.Helper()
	message, fatal := browsergate.Verdict(errors.New("websocket url timeout reached"), browsergate.ProbeTimeout, true)
	if !fatal {
		t.Fatalf("browsergate.Verdict says a required browser is not fatal, so this fixture is not"+
			" the failure the script is for: %q", message)
	}
	var b strings.Builder
	for _, name := range names {
		fmt.Fprintf(&b, "=== RUN   %s\n    chrome.go:118: %s\n--- FAIL: %s (0.00s)\n", name, message, name)
	}
	b.WriteString("FAIL\nFAIL\tgithub.com/mentesan/peart/internal/webtest\t3.004s\nFAIL\n")
	return b.String()
}

// assertionLog is the output of a browser suite that ran and failed on its own assertions, which is
// the failure that must keep exactly the attempts the job declares.
func assertionLog(names ...string) string {
	var b strings.Builder
	for _, name := range names {
		fmt.Fprintf(&b, "=== RUN   %s\n    harness.go:42: expected one row, got none\n"+
			"--- FAIL: %s (1.52s)\n", name, name)
	}
	b.WriteString("FAIL\nFAIL\tgithub.com/mentesan/peart/internal/webtest\t1289.431s\nFAIL\n")
	return b.String()
}

// stubSuite writes one log and one status per attempt into dir and returns the command the script
// will run for it, plus the counter file that command increments. The per-attempt behaviour lives in
// files the case writes, so the command itself is the same single line in every case and the case
// stays readable.
func stubSuite(t *testing.T, dir, name string, attempts []attempt) (command, counter string) {
	t.Helper()
	if len(attempts) == 0 {
		t.Fatal("a stub suite with no attempts would decide nothing")
	}
	for i, a := range attempts {
		base := filepath.Join(dir, fmt.Sprintf("%s-%d", name, i+1))
		status := "1"
		if a.ok {
			status = "0"
		}
		for path, content := range map[string]string{base + ".log": a.log, base + ".rc": status} {
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}
		}
	}
	counter = filepath.Join(dir, name+".count")
	if err := os.WriteFile(counter, []byte("0"), 0o600); err != nil {
		t.Fatalf("write the counter: %v", err)
	}
	command = fmt.Sprintf(
		`n=$(( $(cat %[1]q) + 1 )); printf '%%s' "$n" > %[1]q; `+
			`if [ "$n" -gt %[2]d ]; then n=%[2]d; fi; `+
			`cat %[3]q/%[4]s-"$n".log; exit "$(cat %[3]q/%[4]s-"$n".rc)"`,
		counter, len(attempts), dir, name)
	return command, counter
}

// ran reads how many attempts the stub was asked for, which is the measurement criterion 2 is about:
// a ceiling is a count, and the only way to see it is to count.
func ran(t *testing.T, counter string) int {
	t.Helper()
	raw, err := os.ReadFile(counter) //nolint:gosec // the path is this test's own temporary directory
	if err != nil {
		t.Fatalf("read the counter: %v", err)
	}
	count, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("the counter holds %q, which is not a number: %v", raw, err)
	}
	return count
}

// scriptSaid keeps the lines the script itself wrote and drops the suite's own output, which the
// script tees through on purpose: the raw log belongs in the job's log, and the first version of
// these cases asserted against the whole stream and failed for that reason. What the contract is
// about is what the script SAYS -- its ::warning:: annotations and its closing line -- so that is
// what the cases read.
func scriptSaid(output string) string {
	var said []string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "::warning::") || strings.Contains(line, " failed after ") {
			said = append(said, line)
		}
	}
	return strings.Join(said, "\n")
}

// runScript runs the script with args and returns its status and its combined output. The pause
// between attempts is set to zero: the cases feed canned logs and decide in milliseconds, and the
// five seconds the real loop waits would be the whole cost of this package.
func runScript(t *testing.T, args ...string) (code int, output string) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not on PATH")
	}
	path, err := filepath.Abs(script)
	if err != nil {
		t.Fatalf("resolve %s: %v", script, err)
	}
	cmd := exec.Command(path, args...) //nolint:gosec // the path is this repository's own script
	cmd.Env = append(os.Environ(), "BROWSER_SUITE_PAUSE_SECONDS=0")
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	default:
		t.Fatalf("run %s: %v\n%s", script, err, out)
	}
	return code, string(out)
}

// TestBrowserSuiteRetriesTheGateRefusalAndNothingElse is criteria 1, 2 and 4 of task
// THE-GATE-REFUSAL-EARNS-A-SECOND-ATTEMPT.
//
// The three questions are one table because they are one decision. What the failure was decides
// whether there is another attempt, how many attempts ran is the ceiling, and the warning is how
// whoever reads the job learns which of the two happened. A table holding only the first would be
// satisfied by a loop that retried everything.
func TestBrowserSuiteRetriesTheGateRefusalAndNothingElse(t *testing.T) {
	gate := func(t *testing.T) attempt { return attempt{log: gateRefusalLog(t, "TestOne", "TestTwo")} }
	assertion := attempt{log: assertionLog("TestOne")}

	tests := []struct {
		name string
		// declared is what the job passes as --attempts, and retrying whether it passes --retrying.
		declared   int
		retrying   bool
		attempts   func(t *testing.T) []attempt
		wantRan    int
		wantCode   int
		wantSays   []string
		wantSilent []string
	}{
		{
			// The run that named the task: one attempt declared, the gate refusing. The extra is
			// granted once and the second refusal says what two in a row mean.
			name:     "a gate refusal where the job declares one attempt",
			declared: 1,
			attempts: func(t *testing.T) []attempt { return []attempt{gate(t)} },
			wantRan:  2,
			wantCode: 1,
			wantSays: []string{
				"attempt 1 failed before any test ran", "the browser gate refused",
				"one extra attempt beyond the 1 this job declares",
				"attempt 2 failed before any test ran", "refused again",
				"the second refusal in a row", "not the usual shape of this failure",
				"failed after 2 attempts",
			},
			// The defect: 458 names were listed for one failed probe. Not one belongs here.
			//
			// The last two are a ratchet rather than a defect of their own. The warning used to claim
			// that two refusals in a row were not a transient and that another attempt would answer
			// nothing, and on 2026-12-02 browser-portal refused twice and came back green on attempt 3
			// (task THE-PROBE-SAYS-HOW-LONG-IT-TOOK). What it observes stayed; what it predicted went,
			// and this is what keeps the prediction from coming back by reflex.
			wantSilent: []string{
				"TestOne", "TestTwo", "failing test(s)",
				"are not a transient", "would answer nothing",
			},
		},
		{
			// The objection that kept browser-webtest at one attempt: a failure that got as far as
			// running tests costs twenty-one to thirty-one minutes, and buys nothing by repeating.
			name:       "an assertion failure where the job declares one attempt",
			declared:   1,
			attempts:   func(*testing.T) []attempt { return []attempt{assertion} },
			wantRan:    1,
			wantCode:   1,
			wantSays:   []string{"attempt 1/1 failed -- failing test(s):", "--- FAIL: TestOne", "failed after 1 attempts"},
			wantSilent: []string{"the browser gate refused", "retrying"},
		},
		{
			name:     "a gate refusal where the job declares three",
			declared: 3,
			retrying: true,
			attempts: func(t *testing.T) []attempt { return []attempt{gate(t)} },
			// Three declared plus the one extra, and never two extras however many times it
			// refuses: that bound is the whole of criterion 2.
			wantRan:  4,
			wantCode: 1,
			wantSays: []string{"one extra attempt beyond the 3 this job declares", "failed after 4 attempts"},
		},
		{
			// browser-portal's behaviour, which this task must not change: three attempts, the
			// warning saying "retrying", the names listed, status 1.
			name:       "assertion failures where the job declares three and says retrying",
			declared:   3,
			retrying:   true,
			attempts:   func(*testing.T) []attempt { return []attempt{assertion} },
			wantRan:    3,
			wantCode:   1,
			wantSays:   []string{"attempt 1/3 failed; retrying -- failing test(s):", "attempt 3/3 failed; retrying"},
			wantSilent: []string{"the browser gate refused"},
		},
		{
			name:       "a gate refusal and then a green attempt",
			declared:   1,
			attempts:   func(t *testing.T) []attempt { return []attempt{gate(t), {log: "ok\n", ok: true}} },
			wantRan:    2,
			wantCode:   0,
			wantSays:   []string{"the browser gate refused"},
			wantSilent: []string{"failed after", "failing test(s)"},
		},
		{
			// The extra is granted for the refusal and not for what follows it: the second attempt
			// reached the tests, so there is no third.
			name:       "a gate refusal and then an assertion failure",
			declared:   1,
			attempts:   func(t *testing.T) []attempt { return []attempt{gate(t), assertion} },
			wantRan:    2,
			wantCode:   1,
			wantSays:   []string{"the browser gate refused", "attempt 2/1 failed -- failing test(s):", "--- FAIL: TestOne"},
			wantSilent: []string{"refused again"},
		},
		{
			name:       "a suite that passes first time",
			declared:   3,
			attempts:   func(*testing.T) []attempt { return []attempt{{log: "ok\n", ok: true}} },
			wantRan:    1,
			wantCode:   0,
			wantSilent: []string{"::warning::", "failed after"},
		},
		{
			// A build error or a panic: no FAIL line to name and no refusal either, so it keeps the
			// declared count and says why it has no name to give.
			name:     "a failure with no per-test FAIL line",
			declared: 1,
			attempts: func(*testing.T) []attempt {
				return []attempt{{log: "# github.com/mentesan/peart/internal/webtest\nvet: ...\n"}}
			},
			wantRan:    1,
			wantCode:   1,
			wantSays:   []string{"no per-test FAIL line in the output -- a build error or panic"},
			wantSilent: []string{"the browser gate refused"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			command, counter := stubSuite(t, dir, "suite", tt.attempts(t))
			args := []string{"--label", "internal/webtest", "--attempts", strconv.Itoa(tt.declared)}
			if tt.retrying {
				args = append(args, "--retrying")
			}
			args = append(args, "--suite", command)

			code, output := runScript(t, args...)

			if code != tt.wantCode {
				t.Errorf("the script exited %d, want %d\noutput = %s", code, tt.wantCode, output)
			}
			if got := ran(t, counter); got != tt.wantRan {
				t.Errorf("the suite ran %d time(s), want %d\noutput = %s", got, tt.wantRan, output)
			}
			said := scriptSaid(output)
			for _, want := range tt.wantSays {
				if !strings.Contains(said, want) {
					t.Errorf("the script does not say %q\nit said = %s\nfull output = %s", want, said, output)
				}
			}
			for _, unwanted := range tt.wantSilent {
				if strings.Contains(said, unwanted) {
					t.Errorf("the script says %q, which this failure is not about\nit said = %s", unwanted, said)
				}
			}
		})
	}
}

// TestBrowserSuiteNamesTheRefusalAndNotTheTestsItFailed is criterion 3 at the scale the defect had.
// Every test in the package fails when the gate refuses, so the log carries as many FAIL lines as
// the package has tests -- 458 in the run of 2026-12-01 -- and listing them is true to the letter
// and useless. The count here is small; what matters is that none of the names reaches the warning.
func TestBrowserSuiteNamesTheRefusalAndNotTheTestsItFailed(t *testing.T) {
	names := make([]string, 0, 12)
	for i := 1; i <= 12; i++ {
		names = append(names, fmt.Sprintf("TestSomethingOverBrowser%02d", i))
	}
	dir := t.TempDir()
	command, _ := stubSuite(t, dir, "suite", []attempt{{log: gateRefusalLog(t, names...)}})

	_, output := runScript(t, "--label", "internal/webtest", "--attempts", "1", "--suite", command)

	said := scriptSaid(output)
	for _, name := range names {
		if strings.Contains(said, name) {
			t.Fatalf("the warning names %s, one of the %d tests one failed probe failed\nit said = %s",
				name, len(names), said)
		}
	}
	if !strings.Contains(said, "the browser gate refused") {
		t.Errorf("the warning does not name the refusal that was the cause\nit said = %s", said)
	}
	// The names are in the job's log all the same, through the tee, which is what makes the warning
	// a summary rather than a filter.
	if !strings.Contains(output, names[0]) {
		t.Errorf("the suite's own output did not reach the log, so the warning is all there is"+
			"\noutput = %s", output)
	}
}

// TestBrowserSuiteWatchesForTheSentenceTheGateActuallyPrints closes the coupling between the script
// and the Go package it watches. The script decides by matching two literals; internal/browsergate
// owns the sentence. Nothing but this case stops a rewording of Verdict from switching the retry off
// in silence, since the script would simply stop recognising anything and every case above would
// still pass -- they build their fixtures from Verdict too, so both sides would move together.
func TestBrowserSuiteWatchesForTheSentenceTheGateActuallyPrints(t *testing.T) {
	raw, err := os.ReadFile(script) //nolint:gosec // the path is this repository's own script
	if err != nil {
		t.Fatalf("read %s: %v", script, err)
	}
	literal := regexp.MustCompile(`(?m)^readonly gate_(?:cause|fatal)='([^']+)'$`)
	matches := literal.FindAllStringSubmatch(string(raw), -1)
	if len(matches) != 2 {
		t.Fatalf("found %d gate signature literal(s) in %s, want 2: this case reads them out of the"+
			" script rather than keeping a third copy, so a rename of either variable has to be"+
			" taught here", len(matches), script)
	}

	message, fatal := browsergate.Verdict(errors.New("websocket url timeout reached"), browsergate.ProbeTimeout, true)
	if !fatal {
		t.Fatalf("browsergate.Verdict does not fail a required browser any more, so the script is"+
			" watching for a failure that cannot happen: %q", message)
	}
	for _, m := range matches {
		if !strings.Contains(message, m[1]) {
			t.Errorf("the script matches on %q, which browsergate.Verdict no longer prints: the"+
				" conditional retry would never fire again, and no other case would notice"+
				"\nVerdict = %q", m[1], message)
		}
	}

	skip, fatal := browsergate.Verdict(errors.New("websocket url timeout reached"), browsergate.ProbeTimeout, false)
	if fatal {
		t.Fatal("browsergate.Verdict fails a browser it was not asked to require")
	}
	if strings.Contains(skip, matches[1][1]) {
		t.Errorf("the second half of the signature appears in the SKIP message too, so the script"+
			" would read an ordinary skip as a refusal\nVerdict = %q", skip)
	}
}

// TestBrowserSuiteRefusesAnInvocationItCannotRun keeps a mistyped argument from reading as a red
// suite. The status is 2 and not 1 for the same reason the Makefile's own windows refuse rather than
// measure: "the suite failed" and "I was not told what to run" are opposite facts.
func TestBrowserSuiteRefusesAnInvocationItCannotRun(t *testing.T) {
	dir := t.TempDir()
	command, counter := stubSuite(t, dir, "suite", []attempt{{log: "ok\n", ok: true}})

	tests := []struct {
		name string
		args []string
	}{
		{name: "no label", args: []string{"--attempts", "1", "--suite", command}},
		{name: "no attempt count", args: []string{"--label", "x", "--suite", command}},
		{name: "an attempt count that is not a number", args: []string{
			"--label", "x", "--attempts", "two", "--suite", command}},
		{name: "no attempts at all", args: []string{
			"--label", "x", "--attempts", "0", "--suite", command}},
		{name: "no suite", args: []string{"--label", "x", "--attempts", "1"}},
		{name: "an argument nobody knows", args: []string{
			"--label", "x", "--attempts", "1", "--tries", "2", "--suite", command}},
		{name: "a flag with its value missing", args: []string{"--label", "x", "--attempts"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, output := runScript(t, tt.args...)

			if code != 2 {
				t.Errorf("the script exited %d, want 2 so that a bad invocation is not read as a"+
					" failing suite\noutput = %s", code, output)
			}
			if !strings.Contains(output, "usage: browser-suite.sh") {
				t.Errorf("the refusal does not say how to call it\noutput = %s", output)
			}
			if got := ran(t, counter); got != 0 {
				t.Errorf("the suite ran %d time(s) under an invocation the script refused\noutput = %s",
					got, output)
			}
		})
	}
}

// TestBrowserSuiteRunsEverySuiteAndKeepsTheWorseStatus is the portal job's own arrangement, which
// had to survive the extraction: internal/portaltest and the five httpapi tests answer about
// different code, so the second invocation runs even when the first has failed and one red does not
// hide the other.
func TestBrowserSuiteRunsEverySuiteAndKeepsTheWorseStatus(t *testing.T) {
	dir := t.TempDir()
	first, firstCount := stubSuite(t, dir, "portaltest", []attempt{{log: assertionLog("TestPortal")}})
	second, secondCount := stubSuite(t, dir, "httpapi", []attempt{{log: "ok\n", ok: true}})

	code, output := runScript(t, "--label", "portaltest + httpapi", "--attempts", "1",
		"--suite", first, "--suite", second)

	if code != 1 {
		t.Errorf("the script exited %d although the first suite failed\noutput = %s", code, output)
	}
	if got := ran(t, firstCount); got != 1 {
		t.Errorf("the first suite ran %d time(s), want 1\noutput = %s", got, output)
	}
	if got := ran(t, secondCount); got != 1 {
		t.Errorf("the second suite ran %d time(s) after the first failed, want 1: skipping it would"+
			" let one red hide the other\noutput = %s", got, output)
	}
	if !strings.Contains(scriptSaid(output), "--- FAIL: TestPortal") {
		t.Errorf("the warning does not name the test that failed\noutput = %s", output)
	}
}

// TestBothBrowserJobsRunTheOneScript is criterion 5, which the ticket leaves to a reading. A reading
// is what put the loop in two copies in the first place, so it is measured here instead: the loop is
// gone from the workflow, and both jobs reach it through the script.
func TestBothBrowserJobsRunTheOneScript(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("read ci.yml: %v", err)
	}
	workflow := string(raw)

	if got := strings.Count(workflow, "scripts/browser-suite.sh"); got < 2 {
		t.Errorf("ci.yml names scripts/browser-suite.sh %d time(s), want at least one per browser job", got)
	}
	// The loop's own shape, which must not come back inline beside the script that replaced it.
	if strings.Contains(workflow, `until [ "$n" -ge "$max" ]`) {
		t.Error("ci.yml still carries the inline retry loop, so there are two of them again")
	}
	for _, job := range []string{"internal/webtest", "portaltest + httpapi"} {
		if !strings.Contains(workflow, `--label "`+job+`"`) &&
			!strings.Contains(workflow, "--label '"+job+"'") {
			t.Errorf("no step passes --label for %q, so that job is not calling the script", job)
		}
	}
}

// TestTheBrowserJobsNeverServeACachedPass is the whole of task
// THE-BROWSER-JOBS-NEVER-SERVE-A-CACHED-PASS, and both halves are asserted because either alone
// passes on a defect: "every browser invocation carries the flag" is satisfied by a file where every
// invocation carries it, and "no other invocation carries it" is satisfied by a file where none does.
//
// The rule is derived and not a list of three line numbers. A `go test` inside a run body that calls
// scripts/browser-suite.sh is a browser suite invocation, because that script is what the two browser
// jobs and nothing else run; everywhere else in the file, the flag has no business being added by
// this task. A fourth suite added to either job therefore has to carry it too, with nobody
// remembering to extend a list.
//
// Comments are stripped before the scan, and not as a nicety: five comments in ci.yml discuss
// `go test` by name, including the arithmetic of the deadlines, and a text sweep would count them.
func TestTheBrowserJobsNeverServeACachedPass(t *testing.T) {
	bodies := runBodies(t)
	if len(bodies) == 0 {
		t.Fatalf("read no run body from %s, so nothing was measured", ciWorkflow)
	}

	flagged, bare := 0, 0
	for _, body := range bodies {
		code := withoutShellComments(body.script)
		browser := strings.Contains(code, browserSuiteScript)
		for _, invocation := range goTestInvocations(code) {
			carries := strings.Contains(invocation, "-count=1")
			switch {
			case browser && !carries:
				t.Errorf("%s runs a browser suite whose go test does not pass -count=1, so a repeat"+
					" attempt inside one run can report (cached) and say nothing about what ran:\n  %s",
					body, invocation)
			case !browser && carries:
				t.Errorf("%s passes -count=1 outside the browser jobs, which this task did not ask"+
					" for and which costs the whole file's test cache:\n  %s", body, invocation)
			case browser:
				flagged++
			default:
				bare++
			}
		}
	}
	// The counts are asserted so that a file where the browser jobs stopped running go test at all
	// cannot report agreement over nothing, which is the shape action-pin-check refuses.
	if flagged != 3 {
		t.Errorf("%d browser-suite go test invocation(s) carry -count=1, want the 3 the two jobs run:"+
			" internal/webtest, internal/portaltest and httpapi's five", flagged)
	}
	if bare == 0 {
		t.Errorf("every go test in %s is a browser suite invocation, so the half of this test that"+
			" watches the rest of the file measured nothing", ciWorkflow)
	}
}

// ciWorkflow is the file both halves of this package read.
const ciWorkflow = "../../.github/workflows/ci.yml"

// browserSuiteScript is what makes a run body a browser suite: the two browser jobs run it and
// nothing else in the file does.
const browserSuiteScript = "scripts/browser-suite.sh"

// workflowBody is one step's shell body, with where it came from so a refusal names the site.
type workflowBody struct {
	job, step, script string
}

// String reports the site in the form a failure message needs.
func (b workflowBody) String() string {
	if b.step == "" {
		return ciWorkflow + " job " + b.job
	}
	return ciWorkflow + " job " + b.job + " step " + b.step
}

// runBodies returns every `run:` body in ci.yml, by YAML parse rather than by sweeping text: a key
// written inside a block scalar is part of a string, and this file writes `go test` inside comments.
func runBodies(t *testing.T) []workflowBody {
	t.Helper()
	raw, err := os.ReadFile(ciWorkflow)
	if err != nil {
		t.Fatalf("read %s: %v", ciWorkflow, err)
	}
	var parsed struct {
		Jobs map[string]struct {
			Steps []struct {
				Name string `yaml:"name"`
				Run  string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("parse %s: %v", ciWorkflow, err)
	}
	var bodies []workflowBody
	for job, spec := range parsed.Jobs {
		for i, step := range spec.Steps {
			if step.Run == "" {
				continue
			}
			name := step.Name
			if name == "" {
				name = strconv.Itoa(i + 1)
			}
			bodies = append(bodies, workflowBody{job: job, step: name, script: step.Run})
		}
	}
	return bodies
}

// withoutShellComments drops whole-line comments from a shell body, so that a question about what a
// step runs is never answered by what a step says about what it runs.
func withoutShellComments(script string) string {
	var kept []string
	for _, line := range strings.Split(script, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// goTestInvocations returns each `go test` command in a body, one per logical line, which is the
// same unit job-ceiling-guard reads for the deadlines and the unit the two browser jobs write in.
func goTestInvocations(code string) []string {
	var found []string
	for _, line := range strings.Split(code, "\n") {
		if i := strings.Index(line, "go test"); i >= 0 {
			found = append(found, strings.TrimSpace(line[i:]))
		}
	}
	return found
}
