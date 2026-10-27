// SPDX-License-Identifier: AGPL-3.0-only

package makefile

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// testInvocation is one `go test` the test target runs, named by the coverage profile it writes,
// which is the only thing in the command that says which half of the suite it is.
type testInvocation struct {
	label string
	line  string
}

// coverageProfileLabels names the two invocations the test target is made of. Fail-closed on a
// profile name that is not here: a third invocation, or a renamed one, means the target changed
// shape and this test must be read again rather than quietly cover less of it.
var coverageProfileLabels = map[string]string{
	"coverage.out":         "the non-browser invocation",
	"coverage.browser.out": "the browser invocation (internal/webtest, internal/portaltest)",
}

// TestTargetNeverServesTheGateFromTheCache is the guard for task
// THE-GATE-CANNOT-PASS-WITHOUT-RUNNING, and it exists because the effect that task bought is one
// deleted flag away from being lost with nothing to say so.
//
// Measured on 2026-10-20: a make check came back green in 267 seconds with internal/webtest and
// internal/portaltest both "(cached)", and the same tree under GOFLAGS=-count=1 ran 1712 seconds
// and failed. That was not the cache working around the gate. go1.26.9's `go help test` lists
// -coverprofile among the cacheable flags, next to -outputdir and -skip, so neither invocation had
// anything in it that disqualified reuse; older releases did not list it, which is why it reads as
// a surprise. -count=1 is the idiomatic way out, and the only one that is a property of the target
// rather than of the caller's environment.
//
// The assertion is on the token and never on a contiguous substring. TestCheckLogAsksForATimePerTest
// pins "$(GO) test -race $(TEST_VERBOSE)" literally, so inserting a flag between -race and
// $(TEST_VERBOSE) failed it with a message about verbosity, which is a different defect from the one
// that occurred. Repeating that shape here would plant the same hour for the next person to add a
// flag.
func TestTargetNeverServesTheGateFromTheCache(t *testing.T) {
	for _, inv := range testTargetInvocations(t) {
		if !disablesTestCache(inv.line) {
			t.Errorf("%s of the test target does not carry -count=1, so the gate can be served from"+
				" the test cache instead of running: go1.26.9 lists -coverprofile among the cacheable"+
				" flags, so without -count=1 a second run reuses the first result and the suite never"+
				" executes. The command is:\n  %s", inv.label, inv.line)
		}
	}
}

// TestShortKeepsTheCache is the other half of the same decision, and it is here so that somebody
// copying the flag across targets by symmetry finds out that the asymmetry is deliberate. The fast
// local loop exists to return in seconds, and reusing a result is how it does that.
func TestShortKeepsTheCache(t *testing.T) {
	line := strings.Join(makeDryRun(t, "test-short"), "\n")
	if !strings.Contains(line, "go test") {
		t.Fatalf("make -n test-short ran no go test at all:\n%s", line)
	}
	if disablesTestCache(line) {
		t.Error("test-short carries -count=1, which defeats the only reason it exists: it is the local" +
			" loop, and reusing a cached result is what makes it return in seconds. The gate target" +
			" (test) is the one that must never be cached.")
	}
}

// testTargetInvocations returns the test target's go test commands, after expansion, one per
// coverage profile. It reads `make -n` rather than the Makefile's text so that what is judged is
// what would actually run.
// vars are make variable assignments, passed on the command line so they beat the Makefile's own
// ?= defaults. TEST_VERBOSE is the one caller that needs them: it is empty by default, so a dry run
// without it shows a command the gate never runs.
func testTargetInvocations(t *testing.T, vars ...string) []testInvocation {
	t.Helper()
	var found []testInvocation
	for _, line := range makeDryRun(t, "test", vars...) {
		if !strings.Contains(line, "go test") || !strings.Contains(line, "-coverprofile=") {
			continue
		}
		label := ""
		for _, tok := range strings.Fields(line) {
			profile, ok := strings.CutPrefix(tok, "-coverprofile=")
			if !ok {
				continue
			}
			label = coverageProfileLabels[filepath.Base(profile)]
			if label == "" {
				t.Fatalf("the test target writes a coverage profile this test does not know, %q."+
					" The target changed shape, so read this test again instead of adding the name:"+
					" every go test the gate runs has to be covered here.", profile)
			}
		}
		found = append(found, testInvocation{label: label, line: strings.TrimSpace(line)})
	}
	if len(found) != len(coverageProfileLabels) {
		t.Fatalf("the test target shows %d go test invocation(s) writing a coverage profile, want %d."+
			" A test that cannot find what it judges cannot pass.", len(found), len(coverageProfileLabels))
	}
	return found
}

// makeDryRun returns the commands target would run, without running them.
func makeDryRun(t *testing.T, target string, vars ...string) []string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	// #nosec G204 -- target and vars are literals written in this package, never input: the
	// callers pass "test", "test-short" and "TEST_VERBOSE=-v".
	cmd := exec.Command("make", append([]string{"--no-print-directory", "-n", target}, vars...)...)
	cmd.Dir = root
	cmd.Env = makeEnv(checkLogEnv...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("make -n %s: %v", target, err)
	}
	return strings.Split(string(out), "\n")
}

// carriesToken reports whether line carries tok as a whole field. Whole field and not substring,
// and nowhere in particular: what a flag check wants to know is whether the command receives it,
// never where it sits among the others. Fixing the position is how the literal
// "$(GO) test -race $(TEST_VERBOSE)" turned inserting -count=1 between the two into a failure
// about verbosity (task THE-ASSERTION-NAMES-THE-PROPERTY-NOT-THE-ORDER).
func carriesToken(line, tok string) bool {
	for _, field := range strings.Fields(line) {
		if field == tok {
			return true
		}
	}
	return false
}

// disablesTestCache reports whether line carries a count flag set to 1, in either spelling go test
// accepts. Both forms are read because rejecting `-count 1` would be a false red over punctuation,
// and a guard that fails for the wrong reason is the thing this file is careful not to be.
func disablesTestCache(line string) bool {
	fields := strings.Fields(line)
	for i, tok := range fields {
		if tok == "-count=1" {
			return true
		}
		if tok == "-count" && i+1 < len(fields) && fields[i+1] == "1" {
			return true
		}
	}
	return false
}
