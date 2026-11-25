// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ceilingFixture writes a Makefile and a workflows directory and returns both paths. An empty workflow
// map leaves the directory behind with nothing in it, which is one of the states that has to read as
// red rather than as a CI with no deadlines to bound.
func ceilingFixture(t *testing.T, makefile string, workflows map[string]string) (string, string) {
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

// noDeadlines is the smallest Makefile this check can read: it needs the GO assignment, because a
// recipe spells the command through it, and no target at all.
const noDeadlines = "GO ?= go\n"

// TestJobCeilingCheck covers both properties, both comment traps, the deadline a Makefile recipe
// contributes, and every shape the check refuses to guess about.
func TestJobCeilingCheck(t *testing.T) {
	cases := []struct {
		name      string
		makefile  string
		workflows map[string]string
		wantErr   string
		wantOut   string
	}{
		{
			name:     "a ceiling its own deadlines fit inside",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    timeout-minutes: 10\n    steps:\n" +
					"      - run: go test -timeout 5m ./...\n",
			},
			wantOut: "sum=5m      ceiling=10m     margin=5m",
		},
		{
			name:     "a job that declares no ceiling",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    steps:\n      - run: go test -timeout 5m ./...\n",
			},
			wantErr: `job "go" in ci.yml, whose steps can burn 5m`,
		},
		{
			name:     "a ceiling and a deadline written only in comments",
			makefile: noDeadlines,
			workflows: map[string]string{
				// Both traps in one fixture, with values no real line carries: a textual census reads
				// the 99 and calls this job covered, and a textual sum reads the 60m and calls a
				// five-minute job an hour long. The real tree is a fixture for the same two, at
				// ci.yml:157 for the first and ci.yml:418 for the second.
				"ci.yml": "jobs:\n  go:\n    # timeout-minutes: 99\n    steps:\n      - run: |\n" +
					"          # go test -timeout 60m is what this used to pass\n" +
					"          go test -timeout 5m ./...\n",
			},
			wantErr: `job "go" in ci.yml, whose steps can burn 5m`,
		},
		{
			name:     "a deadline in a comment does not enter the sum",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    timeout-minutes: 5\n    steps:\n      - run: |\n" +
					"          # go test -timeout 60m is what this used to pass\n" +
					"          go test -timeout 5m ./...\n",
			},
			wantOut: "sum=5m      ceiling=5m      margin=0m",
		},
		{
			name:     "the sum is above the ceiling",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  browser:\n    timeout-minutes: 40\n    steps:\n      - run: |\n" +
					"          go test -timeout 30m ./internal/portaltest/...\n" +
					"          go test -timeout 30m ./internal/httpapi/...\n",
			},
			wantErr: `job "browser" in ci.yml: 60m of deadline against a 40m ceiling, over by 20m`,
		},
		{
			name:     "the sum equals the ceiling",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  browser:\n    timeout-minutes: 40\n    steps:\n      - run: |\n" +
					"          go test -timeout 20m ./internal/portaltest/...\n" +
					"          go test -timeout 20m ./internal/httpapi/...\n",
			},
			wantOut: "sum=40m     ceiling=40m     margin=0m",
		},
		{
			name:     "an invocation with no deadline counts the toolchain's own",
			makefile: noDeadlines,
			workflows: map[string]string{
				// Nine minutes, so the red has to come from the 600 seconds go test applies when no
				// -timeout is passed. A check that treated a missing flag as nothing would print 0m
				// and pass.
				"ci.yml": "jobs:\n  go:\n    timeout-minutes: 9\n    steps:\n" +
					"      - run: go test -race -run 'TestPayload' ./...\n",
			},
			wantErr: `job "go" in ci.yml: 10m of deadline against a 9m ceiling`,
		},
		{
			name:     "a deadline the invoked Makefile target carries",
			makefile: noDeadlines + "test-short:\n\t$(GO) test -short -race -timeout 20m ./...\n",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    timeout-minutes: 19\n    steps:\n      - run: make test-short\n",
			},
			wantErr: `job "go" in ci.yml: 20m of deadline against a 19m ceiling`,
		},
		{
			name: "a deadline behind a prerequisite of the invoked target",
			makefile: noDeadlines + "check-go: suite\nsuite:\n" +
				"\t$(GO) test -timeout 30m ./...\n",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    timeout-minutes: 10\n    steps:\n      - run: make check-go\n",
			},
			wantErr: `job "go" in ci.yml: 30m of deadline against a 10m ceiling`,
		},
		{
			name: "a prerequisite two invoked targets share counts once",
			makefile: noDeadlines + "check-go: suite\ncheck-vuln: suite\nsuite:\n" +
				"\t$(GO) test -timeout 10m ./...\n",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    timeout-minutes: 10\n    steps:\n" +
					"      - run: make check-go\n      - run: make check-vuln\n",
			},
			wantOut: "sum=10m     ceiling=10m     margin=0m",
		},
		{
			name:     "a local call needs no ceiling of its own",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml":     "jobs:\n  deploy:\n    uses: ./.github/workflows/deploy.yml\n",
				"deploy.yml": "jobs:\n  deploy:\n    timeout-minutes: 5\n    steps:\n      - run: echo ok\n",
			},
			wantOut: "calls ./.github/workflows/deploy.yml, whose own job carries the ceiling",
		},
		{
			name:     "a local call to a file this sweep never read",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  deploy:\n    uses: ./.github/workflows/gone.yml\n",
			},
			wantErr: "this sweep did not read",
		},
		{
			name:     "a call to a workflow outside this repository",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  deploy:\n    uses: octo/repo/.github/workflows/deploy.yml@v1\n",
			},
			wantErr: "call a reusable workflow this repository does not contain",
		},
		{
			name:     "a call that also declares a ceiling",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  deploy:\n    timeout-minutes: 5\n" +
					"    uses: ./.github/workflows/deploy.yml\n",
				"deploy.yml": "jobs:\n  deploy:\n    timeout-minutes: 5\n    steps:\n      - run: echo ok\n",
			},
			wantErr: "not a combination GitHub accepts",
		},
		{
			name:     "a deadline with no invocation beside it",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    timeout-minutes: 10\n    steps:\n" +
					"      - run: ./scripts/suite.sh -timeout 5m\n",
			},
			wantErr: "passes -timeout with no go test invocation on it",
		},
		{
			name:     "two invocations on one line",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    timeout-minutes: 10\n    steps:\n" +
					"      - run: go test ./a/... && go test ./b/...\n",
			},
			wantErr: "runs go test 2 times",
		},
		{
			name:     "a deadline go test could not parse",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    timeout-minutes: 10\n    steps:\n" +
					"      - run: go test -timeout 20minutes ./...\n",
			},
			wantErr: "which is not a duration go test accepts",
		},
		{
			name:     "a ceiling that is not a number",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    timeout-minutes: soon\n    steps:\n      - run: echo ok\n",
			},
			wantErr: "has a shape this check cannot read",
		},
		{
			name:     "a workflow with no jobs mapping",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "on:\n  push:\n    branches: [main]\n",
			},
			wantErr: "has no jobs mapping of its own",
		},
		{
			name:     "a jobs mapping written inline",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs: {}\n",
			},
			wantErr: "declares a jobs mapping with no job in it",
		},
		{
			name:     "a workflow that is not valid YAML",
			makefile: noDeadlines,
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n   timeout-minutes: 5\n  - broken\n",
			},
			wantErr: "is not valid YAML",
		},
		{
			name:      "a workflows directory with nothing in it",
			makefile:  noDeadlines,
			workflows: map[string]string{},
			wantErr:   "holds no workflow file",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mk, dir := ceilingFixture(t, tc.makefile, tc.workflows)
			var out strings.Builder
			err := runJobCeilingCheck(mk, dir, &out)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("want green, got error: %v\noutput:\n%s", err, out.String())
			case tc.wantErr != "" && err == nil:
				t.Fatalf("want an error mentioning %q, got green\noutput:\n%s", tc.wantErr, out.String())
			case tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr):
				t.Fatalf("error does not mention %q:\n%v", tc.wantErr, err)
			}
			if tc.wantOut != "" && !strings.Contains(out.String(), tc.wantOut) {
				t.Fatalf("the per-job table does not contain %q:\n%s", tc.wantOut, out.String())
			}
		})
	}
}

// TestJobCeilingCheckPrintsEveryJobInBothColours is the contract the ticket makes of the output rather
// than of the verdict: a green with no numbers would read as comfort on a job whose margin is zero, so
// the table prints for every job and prints when the check fails too.
func TestJobCeilingCheckPrintsEveryJobInBothColours(t *testing.T) {
	mk, dir := ceilingFixture(t, noDeadlines, map[string]string{
		"ci.yml": "jobs:\n  tight:\n    timeout-minutes: 5\n    steps:\n" +
			"      - run: go test -timeout 5m ./...\n" +
			"  over:\n    timeout-minutes: 1\n    steps:\n      - run: go test -timeout 5m ./...\n",
	})
	var out strings.Builder
	err := runJobCeilingCheck(mk, dir, &out)
	if err == nil {
		t.Fatalf("want the second job to fail, got green\noutput:\n%s", out.String())
	}
	for _, want := range []string{
		"sum=5m      ceiling=5m      margin=0m",
		"sum=5m      ceiling=1m      margin=-4m",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("the table printed with the failure does not contain %q:\n%s", want, out.String())
		}
	}
}

// TestJobCeilingCheckCountsTheJobsItPrints is the arithmetic the header owes the table: a reader who
// counts rows has to arrive at the number the first line claims. Nothing asserted it before, and the
// jobs whose body is a `uses:` call are where it would break first -- they declare no ceiling of their
// own, so a table that printed only the arithmetic would be short of its own count, and a reader could
// not tell a missing row from a wrong number.
func TestJobCeilingCheckCountsTheJobsItPrints(t *testing.T) {
	const callee = "jobs:\n  deploy:\n    timeout-minutes: 5\n    steps:\n      - run: echo ok\n"
	cases := []struct {
		name      string
		workflows map[string]string
		wantJobs  int
		wantErr   bool
	}{
		{
			name: "green, with a caller whose callee carries the ceiling",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    timeout-minutes: 5\n    steps:\n      - run: echo ok\n" +
					"  deploy:\n    uses: ./.github/workflows/deploy.yml\n",
				"deploy.yml": callee,
			},
			wantJobs: 3,
		},
		{
			name: "red, where the table prints beside a failure",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  go:\n    timeout-minutes: 1\n" +
					"    steps:\n      - run: go test -timeout 5m ./...\n" +
					"  deploy:\n    uses: ./.github/workflows/deploy.yml\n",
				"deploy.yml": callee,
			},
			wantJobs: 3,
			wantErr:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mk, dir := ceilingFixture(t, noDeadlines, tc.workflows)
			var out strings.Builder
			if err := runJobCeilingCheck(mk, dir, &out); (err != nil) != tc.wantErr {
				t.Fatalf("want a failure: %v, got %v\noutput:\n%s", tc.wantErr, err, out.String())
			}
			lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
			var claimed int
			if _, err := fmt.Sscanf(lines[0], "job-ceiling-check: %d job(s)", &claimed); err != nil {
				t.Fatalf("the header does not open with the job count: %q", lines[0])
			}
			rows := 0
			for _, line := range lines[1:] {
				if strings.HasPrefix(line, "  ") {
					rows++
				}
			}
			if claimed != tc.wantJobs || rows != tc.wantJobs {
				t.Fatalf("the header counts %d job(s), the table prints %d row(s), and the fixture"+
					" has %d\n%s", claimed, rows, tc.wantJobs, out.String())
			}
		})
	}
}

// TestJobCeilingCheckRefusesAMissingWorkflowsDirectory keeps the last fail-closed direction, which the
// table above cannot express because the fixture always creates the directory.
func TestJobCeilingCheckRefusesAMissingWorkflowsDirectory(t *testing.T) {
	mk, dir := ceilingFixture(t, noDeadlines, map[string]string{
		"ci.yml": "jobs:\n  go:\n    timeout-minutes: 5\n    steps:\n      - run: echo ok\n",
	})
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("remove workflows: %v", err)
	}
	err := runJobCeilingCheck(mk, dir, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("want a refusal naming the missing directory, got %v", err)
	}
}
