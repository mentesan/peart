// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goInstallStepYAML wraps a shell script in the smallest workflow that carries one, so that a case
// about a version is not also a case about everything the fixture forgot to write.
func goInstallStepYAML(script string) string {
	var b strings.Builder
	b.WriteString("jobs:\n  one:\n    steps:\n      - run: |\n")
	for _, line := range strings.Split(script, "\n") {
		b.WriteString("          " + line + "\n")
	}
	return b.String()
}

// goInstallExceptionsFixture writes the declaration file.
func goInstallExceptionsFixture(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".go-install-pin-exceptions")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write exceptions: %v", err)
	}
	return path
}

func TestGoInstallPinCheck(t *testing.T) {
	cases := []struct {
		name       string
		workflows  map[string]string
		exceptions string
		noFile     bool
		wantErr    string
		wantOut    string
	}{
		{
			name: "an install pinned to a version",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install example.com/tool/cmd/tool@v1.2.3"),
			},
			wantOut: "1 go install argument(s) in 1 workflow file(s)",
		},
		{
			// The clause the two pinned tools of this tree depend on: the version lives in a one-line
			// file the Makefile reads too, and what the YAML carries is the expansion.
			name: "an install whose version comes from a file the step reads",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("version=$(sed -n '1s/^v*//p' .tool-version)\n" +
					"go install \"example.com/tool/cmd/tool@v$version\""),
			},
			wantOut: "1 naming a version",
		},
		{
			name: "an install left at latest",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install example.com/tool/cmd/tool@latest"),
			},
			wantErr: "ci.yml:5: go install example.com/tool/cmd/tool@latest",
		},
		{
			name: "an install left at latest and declared with its reason",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install example.com/tool/cmd/tool@latest"),
			},
			exceptions: "ci.yml\texample.com/tool/cmd/tool@latest\tits newest version is the right one\n",
			wantOut:    "1 declared in",
		},
		{
			// The direction that makes the file a declaration instead of a suppression: the install was
			// pinned and the line forgiving it stayed behind.
			name: "a declaration that forgives nothing",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install example.com/tool/cmd/tool@v1.2.3"),
			},
			exceptions: "ci.yml\texample.com/tool/cmd/tool@latest\tits newest version is the right one\n",
			wantErr:    "matches no unpinned install",
		},
		{
			// A declaration naming another workflow does not cover this one, which is what makes a
			// second unpinned install a second decision somebody writes down.
			name: "a declaration for a different workflow",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install example.com/tool/cmd/tool@latest"),
			},
			exceptions: "docs.yml\texample.com/tool/cmd/tool@latest\tanother file's decision\n",
			wantErr:    "ci.yml:5: go install example.com/tool/cmd/tool@latest",
		},
		{
			name: "a declaration whose reason is empty",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install example.com/tool/cmd/tool@latest"),
			},
			exceptions: "ci.yml\texample.com/tool/cmd/tool@latest\t\n",
			wantErr:    "declares an exception with an empty field",
		},
		{
			name: "a declaration that is not three fields",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install example.com/tool/cmd/tool@latest"),
			},
			exceptions: "ci.yml example.com/tool/cmd/tool@latest no tabs anywhere\n",
			wantErr:    "is not three tab-separated fields",
		},
		{
			// The trap that decides parse over grep, in its YAML half: release.yml's ceiling budget
			// writes `go install` twice in prose that installs nothing.
			name: "an install named inside a YAML comment",
			workflows: map[string]string{
				"ci.yml": "# go install example.com/tool/cmd/tool@latest, in prose\njobs:\n  one:\n" +
					"    steps:\n      - run: echo nothing\n",
			},
			wantOut: "0 go install argument(s) in 1 workflow file(s)",
		},
		{
			// And its other half: a block scalar carries its own shell comments into the string the
			// parser returns, which is what release.yml:85 is.
			name: "an install named inside a shell comment in a run block",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("# go install example.com/tool/cmd/tool@latest is manual\n" +
					"echo nothing"),
			},
			wantOut: "0 go install argument(s)",
		},
		{
			name: "an install with no version at all",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install example.com/tool/cmd/tool"),
			},
			wantErr: "go install example.com/tool/cmd/tool",
		},
		{
			// This repository's own code is not a module version query, and there is no version for it
			// to name.
			name: "an install of a local package",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install ./cmd/peart"),
			},
			wantOut: "0 go install argument(s)",
		},
		{
			name: "an install pinned to a commit",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install example.com/tool/cmd/tool@" + fortyHex),
			},
			wantOut: "1 naming a version",
		},
		{
			// The case that decides an allowlist over a blocklist. A list of the pointers Go accepts
			// (latest, upgrade, patch, master, main) leaves every other branch name through, and a
			// branch moves exactly like @latest with none of the visibility.
			name: "an install pointed at a branch nobody would blocklist",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install example.com/tool/cmd/tool@release-train"),
			},
			wantErr: "go install example.com/tool/cmd/tool@release-train",
		},
		{
			// A version arriving from an event payload is not a property of the commit, and this tree's
			// own ci.yml refuses to let a workflow expression reach a shell.
			name: "an install whose version comes from a workflow expression",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install \"example.com/tool/cmd/tool@${{ inputs.v }}\""),
			},
			wantErr: "go install example.com/tool/cmd/tool@${{inputs.v}}",
		},
		{
			name: "two arguments on one invocation, one of them unpinned",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML(
					"go install example.com/a/cmd/a@v1.0.0 example.com/b/cmd/b@latest"),
			},
			wantErr: "go install example.com/b/cmd/b@latest",
		},
		{
			// A redirection is not a package argument. Read past the separator and it becomes one, and
			// then it is refused for naming no version.
			name: "an install whose output is redirected",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install example.com/tool/cmd/tool@v1.2.3 >/dev/null 2>&1"),
			},
			wantOut: "1 go install argument(s)",
		},
		{
			// The cursor that makes two identical installs report at their own lines rather than both
			// at the first.
			name: "the same unpinned install in two steps of one file",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  one:\n    steps:\n      - run: |\n" +
					"          go install example.com/tool/cmd/tool@latest\n" +
					"      - run: |\n" +
					"          go install example.com/tool/cmd/tool@latest\n",
			},
			wantErr: "ci.yml:7",
		},
		{
			name: "a flag before the argument",
			workflows: map[string]string{
				"ci.yml": goInstallStepYAML("go install -v example.com/tool/cmd/tool@latest"),
			},
			wantErr: "go install example.com/tool/cmd/tool@latest",
		},
		{
			name:    "a directory with nothing in it",
			noFile:  true,
			wantErr: "read no workflow file",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := pinFixture(t, tc.workflows)
			if tc.noFile {
				dir = filepath.Join(t.TempDir(), "absent")
			}
			exceptions := filepath.Join(t.TempDir(), "none")
			if tc.exceptions != "" {
				exceptions = goInstallExceptionsFixture(t, tc.exceptions)
			}
			var out strings.Builder
			err := runGoInstallPinCheck(dir, exceptions, &out)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("want green, got error: %v\noutput:\n%s", err, out.String())
			case tc.wantErr != "" && err == nil:
				t.Fatalf("want an error mentioning %q, got green\noutput:\n%s", tc.wantErr, out.String())
			case tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr):
				t.Fatalf("error does not mention %q:\n%v", tc.wantErr, err)
			}
			if tc.wantOut != "" && !strings.Contains(out.String(), tc.wantOut) {
				t.Errorf("output does not mention %q:\n%s", tc.wantOut, out.String())
			}
		})
	}
}

// TestGoInstallPinCheckReadsThisTree is the one case that reads the real .github/workflows instead of
// a fixture, because a check that only ever sees what a test wrote proves its own regexps and not the
// repository. What it asserts is only what cannot drift: every install the tree carries is either
// pinned or declared, which is the guard's whole claim.
func TestGoInstallPinCheckReadsThisTree(t *testing.T) {
	var out strings.Builder
	if err := runGoInstallPinCheck(filepath.Join("..", "..", workflowsDir),
		filepath.Join("..", "..", goInstallPinExceptions), &out); err != nil {
		t.Fatalf("the tree's own workflows do not pass: %v\noutput:\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "go install argument(s)") {
		t.Errorf("the run reported no census line:\n%s", out.String())
	}
}
