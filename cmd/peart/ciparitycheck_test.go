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
const gateWithGroups = "check: check-go check-vuln check-spec test ## Everything CI runs\n"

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
		"ci.yml": "- run: make check-go\n- run: make check-vuln\n- run: make check-spec\n",
	})
	if err := runCIParityCheck(mk, dir, io.Discard); err != nil {
		t.Errorf("no workflow runs `make test` and the check refused the tree, so the suite is being"+
			" demanded of the CI as if it were a group: %v", err)
	}
}
