// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The gate as this check needs to read it: a concatenation of groups, which is the shape the real
// Makefile has and the shape that makes `docs` a target the gate does not depend on.
const scheduledGroupMakefile = `check: check-go check-vuln check-docs test ## the gate
	@true

check-go:
	@true

check-vuln:
	@true

check-docs:
	@true

docs:
	@true
`

// The nightly, with a cron and a run step that invokes the declared group.
const scheduledNightly = `name: vuln-nightly
on:
  schedule:
    - cron: '41 6 * * *'
  workflow_dispatch:
jobs:
  vuln:
    runs-on: ubuntu-latest
    steps:
      - run: make check-vuln
`

// The same file with its schedule key gone and its job intact, which is one of the two ways a clock
// disappears and the one the file still exists to show.
const scheduledNightlyUnclocked = `name: vuln-nightly
on:
  workflow_dispatch:
jobs:
  vuln:
    runs-on: ubuntu-latest
    steps:
      - run: make check-vuln
`

// The push gate, which invokes the same group and answers about the tree rather than about the
// world: it is why deleting the nightly leaves ci-parity-guard green.
const scheduledPushGate = `name: ci
on:
  push:
    branches: [main]
  pull_request:
jobs:
  go:
    runs-on: ubuntu-latest
    steps:
      - run: make check-go
      - run: make check-vuln
`

// scheduledGroupTree writes a Makefile, a workflow directory and a declarations file into a
// throwaway tree, and returns the three paths the subcommand takes. An empty declarations string
// means the file is not written at all, which is the deletable-requirement state.
func scheduledGroupTree(t *testing.T, makefile string, files map[string]string,
	declared string) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	makePath := filepath.Join(dir, "Makefile")
	if err := os.WriteFile(makePath, []byte(makefile), 0o600); err != nil {
		t.Fatalf("write Makefile: %v", err)
	}
	workflows := filepath.Join(dir, "workflows")
	if err := os.MkdirAll(workflows, 0o700); err != nil {
		t.Fatalf("mkdir workflows: %v", err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(workflows, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	declaredPath := filepath.Join(dir, ".scheduled-groups")
	if declared != "" {
		if err := os.WriteFile(declaredPath, []byte(declared), 0o600); err != nil {
			t.Fatalf("write declarations: %v", err)
		}
	}
	return makePath, workflows, declaredPath
}

// TestScheduledGroupCheck covers both refusals, the two ways a clock goes missing, the case the
// guard deliberately does not refuse, and the readings that have to fail closed.
func TestScheduledGroupCheck(t *testing.T) {
	const declaresVuln = "# a header line\ncheck-vuln\tits answer changes when the database does\n"
	cases := []struct {
		name     string
		makefile string
		files    map[string]string
		declared string
		wantErr  []string
		wantOut  []string
	}{
		{
			name:     "a declared group a scheduled workflow invokes",
			makefile: scheduledGroupMakefile,
			files:    map[string]string{"ci.yml": scheduledPushGate, "vuln-nightly.yml": scheduledNightly},
			declared: declaresVuln,
			wantOut: []string{
				"1 group(s) declared", "2 workflow file(s) read, 1 of them carrying one",
				"check-vuln answers from", "vuln-nightly.yml", "41 6 * * *",
			},
		},
		{
			// The first way: the file stays, the job stays, the schedule key goes. The refusal has
			// to name the file under the triggers it kept, or whoever reads it cannot tell this from
			// the case below without opening the directory.
			name:     "the schedule key gone from the file that still invokes it",
			makefile: scheduledGroupMakefile,
			files: map[string]string{
				"ci.yml": scheduledPushGate, "vuln-nightly.yml": scheduledNightlyUnclocked,
			},
			declared: declaresVuln,
			wantErr: []string{
				"the scheduled run is gone, not the gate", "invoked by 2 file(s), none of them scheduled",
				"vuln-nightly.yml declares workflow_dispatch", "its answer changes when the database does",
			},
		},
		{
			// The second way, and the one that was measured passing unnoticed: the whole file goes,
			// the push gate still invokes the group, and the parity question stays satisfied.
			name:     "no workflow invoking the group at all",
			makefile: scheduledGroupMakefile,
			files:    map[string]string{"ci.yml": scheduledPushGate},
			declared: "check-docs\tplanted by a test\n",
			wantErr: []string{
				"the scheduled run is gone, not the gate", "invoked by no workflow file at all",
			},
		},
		{
			name:     "a declaration naming a target the gate does not depend on",
			makefile: scheduledGroupMakefile,
			files:    map[string]string{"ci.yml": scheduledPushGate, "vuln-nightly.yml": scheduledNightly},
			declared: "docs\tplanted by a test\n",
			wantErr: []string{
				"the gate does not depend on it", `declares "docs"`, "Nothing lost a clock here",
				"the gate depends on: check-go, check-vuln, check-docs, test",
			},
		},
		{
			// Not a refusal, by design: check-go answers on a schedule here and nobody declared it.
			// Demanding a line from every scheduled group would turn one group's reasoning into a
			// rule about all of them.
			name:     "a group on a schedule that nobody declared",
			makefile: scheduledGroupMakefile,
			files: map[string]string{
				"ci.yml": scheduledPushGate, "vuln-nightly.yml": scheduledNightly,
				"extra.yml": `name: extra
on:
  schedule:
    - cron: '7 4 * * *'
jobs:
  go:
    runs-on: ubuntu-latest
    steps:
      - run: make check-go
`,
			},
			declared: declaresVuln,
			wantOut:  []string{"1 group(s) declared", "3 workflow file(s) read, 2 of them carrying one"},
		},
		{
			// A schedule key with no cron under it never fires, so it is not a clock. Reporting
			// agreement from the key alone would be the empty green the whole mechanism argues
			// against.
			name:     "a schedule trigger carrying no cron entry",
			makefile: scheduledGroupMakefile,
			files: map[string]string{"ci.yml": scheduledPushGate, "vuln-nightly.yml": `name: vuln-nightly
on:
  schedule:
  workflow_dispatch:
jobs:
  vuln:
    runs-on: ubuntu-latest
    steps:
      - run: make check-vuln
`},
			declared: declaresVuln,
			wantErr: []string{
				"the scheduled run is gone, not the gate",
				"vuln-nightly.yml declares schedule, workflow_dispatch",
			},
		},
		{
			// The invocation is read from the step's script with its comments dropped, so a
			// commented-out make is not an answer arriving daily.
			name:     "the invocation written inside a shell comment",
			makefile: scheduledGroupMakefile,
			files: map[string]string{"ci.yml": scheduledPushGate, "vuln-nightly.yml": `name: vuln-nightly
on:
  schedule:
    - cron: '41 6 * * *'
jobs:
  vuln:
    runs-on: ubuntu-latest
    steps:
      - run: |
          # make check-vuln
          true
`},
			declared: declaresVuln,
			wantErr: []string{
				"the scheduled run is gone, not the gate", "invoked by 1 file(s), none of them scheduled",
			},
		},
		{
			// The deletable requirement. Zero declarations is a state somebody decided, and the
			// census has to say that nothing was asserted rather than print a bare green.
			name:     "no declarations file at all",
			makefile: scheduledGroupMakefile,
			files:    map[string]string{"ci.yml": scheduledPushGate, "vuln-nightly.yml": scheduledNightly},
			wantOut:  []string{"declares no group, so nothing here demands a clock today"},
		},
		{
			name:     "a declaration with no reason beside it",
			makefile: scheduledGroupMakefile,
			files:    map[string]string{"ci.yml": scheduledPushGate},
			declared: "check-vuln\n",
			wantErr:  []string{"is not two tab-separated fields with both filled"},
		},
		{
			name:     "a Makefile with no gate target",
			makefile: "build:\n\t@true\n",
			files:    map[string]string{"ci.yml": scheduledPushGate},
			declared: declaresVuln,
			wantErr:  []string{`declares no "check" target`},
		},
		{
			name:     "a workflow directory holding nothing",
			makefile: scheduledGroupMakefile,
			files:    map[string]string{},
			declared: declaresVuln,
			wantErr:  []string{"no workflow file was read under"},
		},
		{
			name:     "a workflow with no trigger list",
			makefile: scheduledGroupMakefile,
			files: map[string]string{"ci.yml": `name: ci
jobs:
  go:
    runs-on: ubuntu-latest
    steps:
      - run: make check-vuln
`},
			declared: declaresVuln,
			wantErr:  []string{"declares no `on:` key"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			makefile, workflows, declared := scheduledGroupTree(t, tc.makefile, tc.files, tc.declared)
			var out strings.Builder
			err := runScheduledGroupCheck(makefile, workflows, declared, &out)
			if len(tc.wantErr) == 0 {
				if err != nil {
					t.Fatalf("unexpected refusal: %v", err)
				}
				for _, want := range tc.wantOut {
					if !strings.Contains(out.String(), want) {
						t.Errorf("the census does not say %q:\n%s", want, out.String())
					}
				}
				return
			}
			if err == nil {
				t.Fatalf("expected a refusal, got none; census:\n%s", out.String())
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not say %q:\n%v", want, err)
				}
			}
		})
	}
}

// TestScheduledGroupCheckRefusalsAreTellableApart holds the property the two messages exist for: a
// clock that was removed and a declaration that went stale are different faults with different
// repairs, and a run that earns both reports both.
func TestScheduledGroupCheckRefusalsAreTellableApart(t *testing.T) {
	makefile, workflows, declared := scheduledGroupTree(t, scheduledGroupMakefile,
		map[string]string{"ci.yml": scheduledPushGate},
		"check-vuln\tthe advisory database moves on its own\ndocs\tplanted by a test\n")
	err := runScheduledGroupCheck(makefile, workflows, declared, io.Discard)
	if err == nil {
		t.Fatal("expected a refusal naming both faults")
	}
	got := err.Error()
	for _, want := range []string{
		"1 declared group(s) have no scheduled workflow",
		"the scheduled run is gone, not the gate",
		"name nothing the gate depends on",
		"the gate does not depend on it",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the refusal does not say %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "check-vuln is declared") && strings.Contains(got, `declares "check-vuln"`) {
		t.Error("the two refusals read as one: a group with no clock is being reported as a stale line")
	}
}
