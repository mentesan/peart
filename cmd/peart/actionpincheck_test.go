// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pinFixture writes a workflows directory and returns its path. An empty map leaves the directory
// behind with nothing in it, which is one of the two states that has to read as red rather than as a
// release path where every action is pinned.
func pinFixture(t *testing.T, workflows map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "workflows")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir workflows: %v", err)
	}
	for name, body := range workflows {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

// fortyHex is a plausible commit: forty lowercase hexadecimal digits and nothing else.
const fortyHex = "3d3c42e5aac5ba805825da76410c181273ba90b1"

// pinnedStep is one well-formed step, so that a case about one defect is not also a case about
// everything the fixture forgot to write.
func pinnedStep(action, sha, tag string) string {
	return fmt.Sprintf("jobs:\n  one:\n    steps:\n      - uses: %s@%s # %s\n", action, sha, tag)
}

func TestActionPinCheck(t *testing.T) {
	cases := []struct {
		name      string
		workflows map[string]string
		wantErr   string
		wantOut   string
	}{
		{
			name:      "a pin with its tag beside it",
			workflows: map[string]string{"ci.yml": pinnedStep("actions/checkout", fortyHex, "v7.0.1")},
			wantOut:   "actions/checkout                 " + fortyHex + " v7.0.1",
		},
		{
			name:      "a reference back on a moving tag",
			workflows: map[string]string{"ci.yml": "jobs:\n  one:\n    steps:\n      - uses: actions/checkout@v7\n"},
			wantErr:   "ci.yml:4: uses: actions/checkout@v7",
		},
		{
			// Thirty-nine digits are still hexadecimal, so a check that only looked for hex after the
			// @ would accept this and a reader would have no way to see the difference.
			name:      "a pin one digit short of a commit",
			workflows: map[string]string{"ci.yml": pinnedStep("actions/checkout", fortyHex[:39], "v7.0.1")},
			wantErr:   "other than a full commit",
		},
		{
			name:      "a ref that is hexadecimal but not a commit",
			workflows: map[string]string{"ci.yml": pinnedStep("actions/checkout", "v7abc", "v7.0.1")},
			wantErr:   "other than a full commit",
		},
		{
			name:      "an upper case object name",
			workflows: map[string]string{"ci.yml": pinnedStep("actions/checkout", strings.ToUpper(fortyHex), "v7")},
			wantErr:   "other than a full commit",
		},
		{
			name: "a pin with no tag comment",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  one:\n    steps:\n      - uses: actions/checkout@" + fortyHex + "\n",
			},
			wantErr: "carries no tag comment",
		},
		{
			name:      "a pin whose comment says something other than a tag",
			workflows: map[string]string{"ci.yml": pinnedStep("actions/checkout", fortyHex, "pinned by hand")},
			wantErr:   "carries no tag comment",
		},
		{
			// Already fixed by the commit the caller runs at, so it needs no pin, and it is counted
			// rather than dropped: a reference the sweep ignores silently is a reference nobody can
			// see it ignored.
			name:      "a reusable workflow in this repository",
			workflows: map[string]string{"release.yml": "jobs:\n  one:\n    uses: ./.github/workflows/deploy-artifacts.yml\n"},
			wantOut:   "1 of them local to this repository and exempt",
		},
		{
			// The trap that decides parse over grep: two workflows in this tree write `uses:` inside a
			// comment explaining why a job whose body is a call declares no ceiling of its own.
			name: "a uses mentioned inside a YAML comment",
			workflows: map[string]string{
				"ci.yml": "# a job whose body is a `uses:` call may not declare timeout-minutes\n" +
					pinnedStep("actions/checkout", fortyHex, "v7.0.1"),
			},
			wantOut: "1 reference(s) in 1 workflow file(s)",
		},
		{
			// The same trap through the other door: a block scalar carries its own text into the
			// string, so a shell line naming an action is not a reference.
			name: "a uses written inside a run script",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  one:\n    steps:\n      - run: |\n          echo \"uses: actions/checkout@v7\"\n",
			},
			wantOut: "0 reference(s) in 1 workflow file(s)",
		},
		{
			name:      "a directory with nothing in it",
			workflows: map[string]string{},
			wantErr:   "read no workflow file",
		},
		{
			name: "a file that is not YAML at all",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  one:\n   steps: 1\n  - broken\n",
			},
			wantErr: "parse",
		},
		{
			// Counted once per occurrence and not once per action: twenty-eight references over eight
			// actions is the shape of the real tree, and a count that collapsed duplicates would make
			// the header disagree with the sweep.
			name: "the same action pinned in two files",
			workflows: map[string]string{
				"ci.yml":   pinnedStep("actions/checkout", fortyHex, "v7.0.1"),
				"docs.yml": pinnedStep("actions/checkout", fortyHex, "v7.0.1"),
			},
			wantOut: "2 reference(s) in 2 workflow file(s)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := pinFixture(t, tc.workflows)
			var out strings.Builder
			err := runActionPinCheck(dir, &out)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("want green, got error: %v\noutput:\n%s", err, out.String())
			case tc.wantErr != "" && err == nil:
				t.Fatalf("want an error mentioning %q, got green\noutput:\n%s", tc.wantErr, out.String())
			case tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr):
				t.Fatalf("error does not mention %q:\n%v", tc.wantErr, err)
			}
			if tc.wantOut != "" && !strings.Contains(out.String(), tc.wantOut) {
				t.Fatalf("the output does not contain %q:\n%s", tc.wantOut, out.String())
			}
		})
	}
}

// TestActionPinCheckRefusesADirectoryThatIsNotThere is the other half of "refuse when nothing was
// read", and it is separate because a missing directory reaches the refusal by a different path from
// an empty one: os.ReadDir fails rather than returning nothing, and an implementation that let that
// error through would report a read failure instead of the measurement that never happened.
func TestActionPinCheckRefusesADirectoryThatIsNotThere(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-directory")
	var out strings.Builder
	err := runActionPinCheck(missing, &out)
	if err == nil {
		t.Fatalf("want a refusal over a directory that does not exist, got green\noutput:\n%s", out.String())
	}
	if !strings.Contains(err.Error(), "read no workflow file") {
		t.Fatalf("the refusal does not say that nothing was read:\n%v", err)
	}
}

// TestActionPinCheckPrintsTheTableInBothColours is the contract on the output rather than on the
// verdict, the same one job-ceiling-check's own table carries: what a reader wants from a green run is
// which commit each action is pinned to, and a green with no commits in it is a claim and not a
// report. The failing run prints it too, because the pin that is right is the context for the one
// that is wrong.
func TestActionPinCheckPrintsTheTableInBothColours(t *testing.T) {
	dir := pinFixture(t, map[string]string{
		"ci.yml": "jobs:\n  one:\n    steps:\n" +
			"      - uses: actions/checkout@" + fortyHex + " # v7.0.1\n" +
			"      - uses: actions/setup-go@v7\n",
	})
	var out strings.Builder
	err := runActionPinCheck(dir, &out)
	if err == nil {
		t.Fatalf("want the second reference to fail, got green\noutput:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "actions/checkout") || !strings.Contains(out.String(), fortyHex) {
		t.Fatalf("the table printed with the failure does not name the pin that is right:\n%s", out.String())
	}
}
