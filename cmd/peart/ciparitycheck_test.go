// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// parityFixture writes a Makefile and a workflows directory and returns both paths. An empty workflow
// map leaves the directory itself behind, which is the state the fail-closed case below is about.
func parityFixture(t *testing.T, makefile string, workflows map[string]string) (string, string) {
	t.Helper()
	root := t.TempDir()
	mk := filepath.Join(root, "Makefile")
	if err := os.WriteFile(mk, []byte(makefile), 0o600); err != nil {
		t.Fatalf("write Makefile: %v", err)
	}
	dir := filepath.Join(root, "workflows")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir workflows: %v", err)
	}
	for name, body := range workflows {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return mk, dir
}

// gateWithGroups is the shape the real Makefile now has: the gate is the concatenation of groups plus
// the suite, and the suite is deliberately not a group.
// Every group reaches a preflight, because a group that reaches none is its own refusal now (task
// EVERY-GROUP-DECLARES-THE-TOOL-IT-USES). The probe is for the Go binary on purpose: it is the one
// exempt tool, so these fixtures say nothing about what a job installs and stay about the half they
// were written for.
const gateWithGroups = "check: check-go check-vuln check-spec test ## Everything CI runs\n" +
	"check-go: pin\ncheck-vuln: pin\ncheck-spec: pin\n" +
	"GO ?= go\npin:\n\t@command -v $(GO) >/dev/null 2>&1 || exit 1\n"

// TestCIParityCheck covers a group that is invoked, a group that is not, and the four ways the check
// could end up with nothing to compare -- each of which has to read as red, because the whole point is
// that a list must not be able to shrink unnoticed.
func TestCIParityCheck(t *testing.T) {
	cases := []struct {
		name      string
		makefile  string
		workflows map[string]string
		wantErr   string
	}{
		{
			name:     "every group is invoked",
			makefile: gateWithGroups,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    steps:\n      - run: make check-go\n      - run: make check-vuln\n",
				"b.yaml": "jobs:\n  spec:\n    steps:\n      - run: make check-spec\n",
			},
		},
		{
			name:     "one group is invoked nowhere",
			makefile: gateWithGroups,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    steps:\n      - run: make check-go\n      - run: make check-vuln\n",
			},
			wantErr: "check-spec",
		},
		{
			name:     "a group named only in a comment",
			makefile: gateWithGroups,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    steps:\n      - run: make check-go\n" +
					"      - run: make check-vuln\n      # the spec job used to run make check-spec\n",
			},
			wantErr: "check-spec",
		},
		{
			name:     "a group named in a trailing comment",
			makefile: gateWithGroups,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    steps:\n      - run: make check-go\n" +
					"      - run: make check-vuln\n      - run: make something #make check-spec\n",
			},
			wantErr: "check-spec",
		},
		{
			name:      "the gate has no group at all",
			makefile:  "check: fmt-check vet lint test ## Everything CI runs\n",
			workflows: map[string]string{"ci.yml": "jobs:\n  go:\n    steps:\n      - run: make check\n"},
			wantErr:   "depends on no check-* group",
		},
		{
			name:      "the gate target is not there",
			makefile:  "build: ## Build\n",
			workflows: map[string]string{"ci.yml": "jobs: {}\n"},
			wantErr:   `defines no "check" target`,
		},
		{
			name:      "the workflows directory is empty",
			makefile:  gateWithGroups,
			workflows: map[string]string{},
			wantErr:   "holds no workflow file",
		},
		{
			// A directory of files that are not workflows is the same state as an empty one.
			name:      "the directory holds no yaml",
			makefile:  gateWithGroups,
			workflows: map[string]string{"README.md": "not a workflow\n"},
			wantErr:   "holds no workflow file",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mk, dir := parityFixture(t, tc.makefile, tc.workflows)
			err := runCIParityCheck(mk, dir, io.Discard)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("runCIParityCheck = %v, want no error", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("runCIParityCheck = nil, want an error mentioning %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("runCIParityCheck = %q, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// TestCIParityCheckFailsClosedOnMissingInputs covers the two paths that are not there at all. The
// workflows one deserves its own test because it is the first gate check to depend on the contents of
// .github, and an export that drops it has to read as red rather than as nothing to do.
func TestCIParityCheckFailsClosedOnMissingInputs(t *testing.T) {
	mk, dir := parityFixture(t, gateWithGroups, map[string]string{"ci.yml": "- run: make check-go\n"})

	t.Run("the Makefile is gone", func(t *testing.T) {
		err := runCIParityCheck(filepath.Join(t.TempDir(), "Makefile"), dir, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "is missing") {
			t.Errorf("runCIParityCheck = %v, want it to say the Makefile is missing", err)
		}
	})

	t.Run("the workflows directory is gone", func(t *testing.T) {
		err := runCIParityCheck(mk, filepath.Join(t.TempDir(), "absent"), io.Discard)
		if err == nil {
			t.Fatal("the workflows directory is not there and the check passed")
		}
		if !strings.Contains(err.Error(), "does not exist") {
			t.Errorf("the failure does not say the directory is not there:\n%v", err)
		}
		if !strings.Contains(err.Error(), "not a configuration") {
			t.Errorf("the failure does not say the absence is a failure and not a configuration,"+
				" which is what keeps somebody from reading it as a bug:\n%v", err)
		}
	})

	t.Run("the workflows path is a file", func(t *testing.T) {
		err := runCIParityCheck(mk, mk, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Errorf("runCIParityCheck = %v, want it to refuse a non-directory", err)
		}
	})
}

// TestCIParityCheckAgainstTheRealTree is the check run where it will actually run: this repository's
// own Makefile and workflow directory, which is the half a fixture cannot stand in for.
func TestCIParityCheckAgainstTheRealTree(t *testing.T) {
	err := runCIParityCheck(
		filepath.Join("..", "..", makefileDefault),
		filepath.Join("..", "..", workflowsDir), io.Discard)
	if err != nil {
		t.Errorf("the committed gate and the committed workflows are not one list: %v", err)
	}
}

// TestTheSuiteIsNotTreatedAsAGroup pins the one deliberate exception. The browser suite runs through
// the CI's own wrapper and no Makefile target expresses it, so `test` must not be demanded of a
// workflow -- and the way that is guaranteed is the naming rule, not a list of exceptions.
func TestTheSuiteIsNotTreatedAsAGroup(t *testing.T) {
	mk, dir := parityFixture(t, gateWithGroups, map[string]string{
		"ci.yml": "jobs:\n  go:\n    steps:\n      - run: make check-go\n      - run: make check-vuln\n" +
			"      - run: make check-spec\n",
	})
	if err := runCIParityCheck(mk, dir, io.Discard); err != nil {
		t.Errorf("no workflow runs `make test` and the check refused the tree, so the suite is being"+
			" demanded of the CI as if it were a group: %v", err)
	}
}

// The shape of the arrangement this guard now measures, as the two halves a fixture needs: a Makefile
// whose groups reach preflights that probe for a tool, and jobs that install one tool each.
//
// Written out instead of reusing gateWithGroups because the point of these cases is the chain -- group
// to target to preflight to `command -v` -- and a fixture whose gate has no preflight at all could not
// fail for the reason being tested.
const (
	splitPreflights = "check: check-go check-vuln test ## Everything CI runs\n" +
		"check-go: lint ## Go side\n" +
		"check-vuln: vuln ## Vuln side\n" +
		"GO ?= go\n" +
		"toolchain-pin-check:\n\t@command -v $(GO) >/dev/null 2>&1 || exit 1\n" +
		"lint-tool-check: toolchain-pin-check\n\t@command -v golangci-lint >/dev/null 2>&1 || exit 1\n" +
		"vuln-tool-check: toolchain-pin-check\n\t@command -v govulncheck >/dev/null 2>&1 || exit 1\n" +
		"lint: lint-tool-check\n\tgolangci-lint run\n" +
		"vuln: vuln-tool-check\n\tgovulncheck ./...\n"

	// sharedPreflight is ca9701c's arrangement: one preflight probing for both tools, and both targets
	// depending on it.
	sharedPreflight = "check: check-go check-vuln test ## Everything CI runs\n" +
		"check-go: lint ## Go side\n" +
		"check-vuln: vuln ## Vuln side\n" +
		"GO ?= go\n" +
		"toolchain-check:\n\t@command -v $(GO) >/dev/null 2>&1 || exit 1\n" +
		"\t@command -v golangci-lint >/dev/null 2>&1 || exit 1\n" +
		"\t@command -v govulncheck >/dev/null 2>&1 || exit 1\n" +
		"lint: toolchain-check\n\tgolangci-lint run\n" +
		"vuln: toolchain-check\n\tgovulncheck ./...\n"

	// twoJobs is the arrangement that is right and that the guard has to accept: each job installs the
	// tool its own group uses, and nothing else.
	twoJobs = "jobs:\n" +
		"  go:\n    steps:\n      - uses: actions/setup-go@v5\n" +
		"      - run: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2\n" +
		"      - run: make check-go\n" +
		"  vuln:\n    steps:\n      - uses: actions/setup-go@v5\n" +
		"      - run: go install golang.org/x/vuln/cmd/govulncheck@latest\n" +
		"      - run: make check-vuln\n"
)

// TestCIParityCheckMeasuresWhatAJobCanRun is the half this guard was missing: a job that invokes a
// group it cannot run. Each case asserts which job and which tool the refusal names, never the whole
// sentence, so rewording the message does not rewrite the test.
func TestCIParityCheckMeasuresWhatAJobCanRun(t *testing.T) {
	cases := []struct {
		name      string
		makefile  string
		workflows map[string]string
		// wantNamed are the substrings the refusal has to carry: the job, the group, the tool, the file.
		wantNamed []string
	}{
		{
			name:      "each job provides its own group's tool",
			makefile:  splitPreflights,
			workflows: map[string]string{"ci.yml": twoJobs},
		},
		{
			// ca9701c, which this guard would have failed on the day it was written.
			name:      "one shared preflight demands both tools of both jobs",
			makefile:  sharedPreflight,
			workflows: map[string]string{"ci.yml": twoJobs},
			wantNamed: []string{`"go"`, `"vuln"`, "check-go", "check-vuln", "golangci-lint",
				"govulncheck", "ci.yml"},
		},
		{
			name:     "the install step is gone from the job that needs it",
			makefile: splitPreflights,
			workflows: map[string]string{"ci.yml": "jobs:\n" +
				"  go:\n    steps:\n      - uses: actions/setup-go@v5\n" +
				"      - run: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2\n" +
				"      - run: make check-go\n" +
				"  vuln:\n    steps:\n      - uses: actions/setup-go@v5\n" +
				"      - run: make check-vuln\n"},
			wantNamed: []string{`"vuln"`, "check-vuln", "govulncheck", "ci.yml"},
		},
		{
			// The tool is installed, but in the job next door, which is the whole point of measuring
			// per job instead of per file.
			name:     "the tool is installed in another job of the same file",
			makefile: splitPreflights,
			workflows: map[string]string{"ci.yml": "jobs:\n" +
				"  go:\n    steps:\n      - uses: actions/setup-go@v5\n" +
				"      - run: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2\n" +
				"      - run: go install golang.org/x/vuln/cmd/govulncheck@latest\n" +
				"      - run: make check-go\n" +
				"  vuln:\n    steps:\n      - uses: actions/setup-go@v5\n" +
				"      - run: make check-vuln\n"},
			wantNamed: []string{`"vuln"`, "govulncheck"},
		},
		{
			// A job cannot provide a tool by naming it in a comment.
			name:     "the install step is commented out",
			makefile: splitPreflights,
			workflows: map[string]string{"ci.yml": "jobs:\n" +
				"  go:\n    steps:\n      - uses: actions/setup-go@v5\n" +
				"      - run: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2\n" +
				"      - run: make check-go\n" +
				"  vuln:\n    steps:\n      - uses: actions/setup-go@v5\n" +
				"      # - run: go install golang.org/x/vuln/cmd/govulncheck@latest\n" +
				"      - run: make check-vuln\n"},
			wantNamed: []string{`"vuln"`, "govulncheck"},
		},
		{
			// gofmt is provided, not exempted: the action installs one distribution holding both
			// commands, so a job with setup-go satisfies a preflight that probes for either.
			name: "a preflight probing gofmt is satisfied by setup-go",
			makefile: "check: check-go test ## Everything CI runs\n" +
				"check-go: fmt-check ## Go side\n" +
				"fmt-check:\n\t@command -v gofmt >/dev/null 2>&1 || exit 1\n",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    steps:\n      - uses: actions/setup-go@v5\n" +
					"      - run: make check-go\n",
			},
		},
		{
			// The form the spec job uses: a distribution installed with pip, whose name is the command
			// name here. The guard reads it, so declaring the preflight and teaching the form are one
			// change and not two.
			name: "a preflight probing a pip-installed tool is satisfied by pip install",
			makefile: "check: check-spec test ## Everything CI runs\n" +
				"check-spec: spec ## Spec side\n" +
				"spec-tool-check:\n\t@command -v openapi-spec-validator >/dev/null 2>&1 || exit 1\n" +
				"spec: spec-tool-check\n\topenapi-spec-validator api/openapi.yaml\n",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  spec:\n    steps:\n      - uses: actions/setup-python@v5\n" +
					"      - run: pip install openapi-spec-validator\n      - run: make check-spec\n",
			},
		},
		{
			// A pinned distribution installs the same command, so the version constraint must not be
			// read as part of the name.
			name: "the pip install carries a version constraint",
			makefile: "check: check-spec test ## Everything CI runs\n" +
				"check-spec: spec ## Spec side\n" +
				"spec-tool-check:\n\t@command -v openapi-spec-validator >/dev/null 2>&1 || exit 1\n" +
				"spec: spec-tool-check\n\topenapi-spec-validator api/openapi.yaml\n",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  spec:\n    steps:\n" +
					"      - run: pip install --quiet openapi-spec-validator==0.7.1\n" +
					"      - run: make check-spec\n",
			},
		},
		{
			// And the job that does not install it is refused by name, which is the mutation of this
			// task's own criterion 4 in fixture form.
			name: "the pip install step is gone from the job that needs it",
			makefile: "check: check-spec test ## Everything CI runs\n" +
				"check-spec: spec ## Spec side\n" +
				"spec-tool-check:\n\t@command -v openapi-spec-validator >/dev/null 2>&1 || exit 1\n" +
				"spec: spec-tool-check\n\topenapi-spec-validator api/openapi.yaml\n",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  spec:\n    steps:\n      - uses: actions/setup-python@v5\n" +
					"      - run: make check-spec\n",
			},
			wantNamed: []string{`"spec"`, "check-spec", "openapi-spec-validator", "ci.yml"},
		},
		{
			// go is the one exemption, and it is what lets a job with no setup step at all run a group
			// whose only probe is for the Go binary.
			name: "the go exemption holds",
			makefile: "check: check-go test ## Everything CI runs\n" +
				"check-go: pin ## Go side\n" +
				"GO ?= go\n" +
				"pin:\n\t@command -v $(GO) >/dev/null 2>&1 || exit 1\n",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    steps:\n      - run: make check-go\n",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mk, dir := parityFixture(t, tc.makefile, tc.workflows)
			err := runCIParityCheck(mk, dir, io.Discard)
			if len(tc.wantNamed) == 0 {
				if err != nil {
					t.Fatalf("runCIParityCheck = %v, want no error", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("runCIParityCheck = nil, want a refusal naming %v", tc.wantNamed)
			}
			for _, want := range tc.wantNamed {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not name %q, so whoever reads it cannot tell what to"+
						" install where:\n%v", want, err)
				}
			}
		})
	}
}

// TestCIParityCheckFailsClosedOnUnreadableJobs is the price of the new coupling. This check now reads
// the shape of the workflow files, and the way that dependency stays honest is that a shape it cannot
// read is red: a workflow that measures nothing must not pass as a workflow that needs nothing.
func TestCIParityCheckFailsClosedOnUnreadableJobs(t *testing.T) {
	cases := []struct {
		name      string
		workflow  string
		wantNamed string
	}{
		{
			name:      "no jobs mapping at all",
			workflow:  "name: ci\nsteps:\n  - run: make check-go\n  - run: make check-vuln\n",
			wantNamed: `no "jobs:" mapping`,
		},
		{
			// The invocations are there, so the half above passes and this case is only about the shape
			// of the mapping -- which is the half under test.
			name: "the jobs mapping is written inline",
			workflow: "jobs: {}\nsteps:\n  - run: make check-go\n" +
				"  - run: make check-vuln\n",
			wantNamed: "found no job under it",
		},
		{
			name: "the job keys moved to an indentation this check does not read",
			workflow: "jobs:\n    go:\n      steps:\n        - run: make check-go\n" +
				"    vuln:\n      steps:\n        - run: make check-vuln\n",
			wantNamed: "found no job under it",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mk, dir := parityFixture(t, splitPreflights, map[string]string{"ci.yml": tc.workflow})
			err := runCIParityCheck(mk, dir, io.Discard)
			if err == nil {
				t.Fatalf("the jobs could not be read and the check passed, so it stopped measuring" +
					" without saying so")
			}
			if !strings.Contains(err.Error(), tc.wantNamed) {
				t.Errorf("the failure does not say what could not be read (%q):\n%v", tc.wantNamed, err)
			}
		})
	}
}

// TestCIParityCheckFailsOnACircularChain is the third fail-closed direction contract 5 asks for: a
// dependency chain that cannot be walked stops the check instead of reporting the requirements it
// managed to collect before giving up.
func TestCIParityCheckFailsOnACircularChain(t *testing.T) {
	makefile := "check: check-go test ## Everything CI runs\n" +
		"check-go: a ## Go side\n" +
		"a: b\n\t@command -v golangci-lint >/dev/null 2>&1 || exit 1\n" +
		"b: a\n"
	mk, dir := parityFixture(t, makefile, map[string]string{
		"ci.yml": "jobs:\n  go:\n    steps:\n      - run: make check-go\n",
	})
	err := runCIParityCheck(mk, dir, io.Discard)
	if err == nil {
		t.Fatal("a circular dependency chain and the check passed")
	}
	if !strings.Contains(err.Error(), "circular") {
		t.Errorf("the failure does not say the chain is circular:\n%v", err)
	}
}

// TestCIParityCheckResolvesAProbedVariable covers the one expansion this check does, and the refusal
// when it cannot: `command -v $(GO)` is a requirement spelled through a variable, and a tool literally
// named "$(GO)" would be a requirement nothing could ever satisfy.
func TestCIParityCheckResolvesAProbedVariable(t *testing.T) {
	makefile := "check: check-go test ## Everything CI runs\n" +
		"check-go: pin ## Go side\n" +
		"pin:\n\t@command -v $(LINTER) >/dev/null 2>&1 || exit 1\n"
	mk, dir := parityFixture(t, makefile, map[string]string{
		"ci.yml": "jobs:\n  go:\n    steps:\n      - run: make check-go\n",
	})
	err := runCIParityCheck(mk, dir, io.Discard)
	if err == nil {
		t.Fatal("the probed variable is assigned nowhere and the check passed")
	}
	if !strings.Contains(err.Error(), "LINTER") {
		t.Errorf("the failure does not name the variable it could not resolve:\n%v", err)
	}
}

// TestTheProbeReadsAToolNameAndNotTheShellAroundIt is task
// THE-PROBE-READS-A-TOOL-NAME-AND-NOT-THE-SHELL-AROUND-IT. commandProbe takes every non-space
// character after `command -v`, so a probe written inside a command substitution used to read the tool
// as `gitleaks)`, a name no job provides and none can: the refusal then sent whoever read it looking
// for a job that fails to install a tool that does not exist.
//
// Three shapes plus a quoted one, because the risk here is trimming too little and leaving the defect
// somewhere nobody tested. The assertion is on the name the refusal prints, which is the name the
// check compared: a fixture whose job installs nothing has to name gitleaks, and must not name any of
// the punctuated spellings.
//
// The last case is the other direction, and it is the one that proves the trimmed name is what gets
// matched rather than merely printed: a job that does install gitleaks makes the check pass, which it
// cannot do while the requirement is spelled with a paren on the end.
func TestTheProbeReadsAToolNameAndNotTheShellAroundIt(t *testing.T) {
	const substitution = "secrets-tool-check:\n\t@binary=$(command -v gitleaks) || exit 1\n"
	cases := []struct {
		name  string
		probe string
	}{
		{"inside a command substitution", substitution},
		{"redirected", "secrets-tool-check:\n\t@command -v gitleaks >/dev/null 2>&1 || exit 1\n"},
		{"followed by a semicolon", "secrets-tool-check:\n\t@command -v gitleaks; exit 1\n"},
		{"quoted", "secrets-tool-check:\n\t@command -v \"gitleaks\" >/dev/null || exit 1\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			makefile := "check: check-go test ## Everything CI runs\n" +
				"check-go: secrets-tool-check ## Go side\n" + c.probe
			mk, dir := parityFixture(t, makefile, map[string]string{
				"ci.yml": "jobs:\n  go:\n    steps:\n      - run: make check-go\n",
			})

			err := runCIParityCheck(mk, dir, io.Discard)
			if err == nil {
				t.Fatal("the job installs nothing and the check passed, so it compared no requirement")
			}
			if !strings.Contains(err.Error(), "gitleaks") {
				t.Fatalf("the refusal does not name the tool at all:\n%v", err)
			}
			for _, spelling := range []string{"gitleaks)", "gitleaks;", "gitleaks\"", "\"gitleaks"} {
				if strings.Contains(err.Error(), spelling) {
					t.Errorf("the refusal names %q, so shell punctuation was read as part of the tool"+
						" name:\n%v", spelling, err)
				}
			}
		})
	}

	t.Run("a job that installs it satisfies the probe", func(t *testing.T) {
		makefile := "check: check-go test ## Everything CI runs\n" +
			"check-go: secrets-tool-check ## Go side\n" + substitution
		mk, dir := parityFixture(t, makefile, map[string]string{
			"ci.yml": "jobs:\n  go:\n    steps:\n" +
				"      - run: go install github.com/zricethezav/gitleaks/v8@v8.30.1\n" +
				"      - run: make check-go\n",
		})

		if err := runCIParityCheck(mk, dir, io.Discard); err != nil {
			t.Errorf("the job installs gitleaks and the check still refused, so what it compared was"+
				" not the tool name:\n%v", err)
		}
	})
}

// TestCIParityCheckRefusesAGroupThatDeclaresNoTool is contract 4 of task
// EVERY-GROUP-DECLARES-THE-TOOL-IT-USES. Until it, a group whose chain reached no preflight produced a
// note on a green line, which is the same shape of silence that let ca9701c survive a month. Now that
// every group in this repository declares its tool, reaching none means one was removed.
func TestCIParityCheckRefusesAGroupThatDeclaresNoTool(t *testing.T) {
	// check-spec reaches a preflight, check-go does not: the refusal has to name the second and not
	// the first, or it says nothing about where to look.
	makefile := "check: check-go check-spec test ## Everything CI runs\n" +
		"check-go: vet ## Go side\n" +
		"check-spec: spec ## Spec side\n" +
		"spec-tool-check:\n\t@command -v openapi-spec-validator >/dev/null 2>&1 || exit 1\n" +
		"spec: spec-tool-check\n\topenapi-spec-validator api/openapi.yaml\n" +
		"vet:\n\tgo vet ./...\n"
	mk, dir := parityFixture(t, makefile, map[string]string{
		"ci.yml": "jobs:\n  go:\n    steps:\n      - run: make check-go\n" +
			"  spec:\n    steps:\n      - run: pip install openapi-spec-validator\n" +
			"      - run: make check-spec\n",
	})

	err := runCIParityCheck(mk, dir, io.Discard)
	if err == nil {
		t.Fatal("a group that reaches no preflight and the check passed, which is the note on a green" +
			" line this refusal replaced")
	}
	if !strings.Contains(err.Error(), "check-go") {
		t.Errorf("the refusal does not name the group that declares nothing:\n%v", err)
	}
	if strings.Contains(err.Error(), "check-spec") {
		t.Errorf("the refusal names check-spec, which does declare a tool, so it does not say where to"+
			" look:\n%v", err)
	}
}
