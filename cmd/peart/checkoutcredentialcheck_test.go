// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"strings"
	"testing"
)

// checkoutStepYAML is one step that checks out the repository, with whatever with: block the case
// wants under it, so that a case about the credential is not also a case about everything the fixture
// forgot to write.
func checkoutStepYAML(with string) string {
	body := "jobs:\n  one:\n    steps:\n      - uses: actions/checkout@" + fortyHex + " # v7.0.1\n"
	if with != "" {
		body += "        with:\n" + with
	}
	return body
}

func TestCheckoutCredentialCheck(t *testing.T) {
	cases := []struct {
		name      string
		workflows map[string]string
		wantErr   string
		wantOut   string
	}{
		{
			name: "a checkout that keeps no credential",
			workflows: map[string]string{
				"ci.yml": checkoutStepYAML("          persist-credentials: false\n"),
			},
			wantOut: "1 actions/checkout step(s) in 1 workflow file(s)",
		},
		{
			name:      "a checkout with no with block at all",
			workflows: map[string]string{"ci.yml": checkoutStepYAML("")},
			wantErr:   "ci.yml:4: uses: actions/checkout",
		},
		{
			// The with: block exists for another reason, which is the shape of ci.yml's first checkout,
			// and the key being absent from a block that is present has to read the same as no block.
			name: "a checkout whose with block says something else",
			workflows: map[string]string{
				"ci.yml": checkoutStepYAML("          fetch-depth: 0\n"),
			},
			wantErr: "does not declare persist-credentials: false",
		},
		{
			// The case that separates measuring the value from measuring the key. A check that looked
			// for the key would call this green, and the green would then say the opposite of what the
			// file does.
			name: "a checkout that declares the credential true",
			workflows: map[string]string{
				"ci.yml": checkoutStepYAML("          persist-credentials: true\n"),
			},
			wantErr: "something other than false",
		},
		{
			// Actions reads every with: input as a string, so the quoted scalar is the same declaration
			// as the bare one and has to pass for the same reason.
			name: "a checkout that declares it as a quoted string",
			workflows: map[string]string{
				"ci.yml": checkoutStepYAML("          persist-credentials: 'false'\n"),
			},
			wantOut: "1 of them declaring persist-credentials: false",
		},
		{
			// Neither true nor false in the spelling the contract admits. It is reported with what was
			// found rather than guessed at, because a near-miss accepted silently is presence again.
			name: "a checkout that declares it with a near miss",
			workflows: map[string]string{
				"ci.yml": checkoutStepYAML("          persist-credentials: no\n"),
			},
			wantErr: "persist-credentials: no",
		},
		{
			// A with: block belonging to a different action is not this step's, and a sweep that read
			// the file by proximity rather than by mapping would take it for one.
			name: "the next action declares it instead",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  one:\n    steps:\n" +
					"      - uses: actions/checkout@" + fortyHex + " # v7.0.1\n" +
					"      - uses: actions/setup-go@" + fortyHex + " # v7.1.0\n" +
					"        with:\n          persist-credentials: false\n",
			},
			wantErr: "ci.yml:4: uses: actions/checkout",
		},
		{
			// Another action's own with: block is read for its own keys and never for this rule, so a
			// tree whose only checkout is correct stays green however its neighbours are written.
			name: "another action with its own inputs",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  one:\n    steps:\n" +
					"      - uses: actions/checkout@" + fortyHex + " # v7.0.1\n" +
					"        with:\n          persist-credentials: false\n" +
					"      - uses: actions/setup-go@" + fortyHex + " # v7.1.0\n" +
					"        with:\n          go-version-file: go.mod\n",
			},
			wantOut: "1 of them declaring persist-credentials: false",
		},
		{
			// The trap that decides parse over grep, the same one the pin check carries: a checkout
			// named inside a comment is not a step.
			name: "a checkout mentioned inside a YAML comment",
			workflows: map[string]string{
				"ci.yml": "# uses: actions/checkout@v7 without persist-credentials\n" +
					checkoutStepYAML("          persist-credentials: false\n"),
			},
			wantOut: "1 actions/checkout step(s)",
		},
		{
			// And through the other door: a block scalar carries its own text into the string.
			name: "a checkout written inside a run script",
			workflows: map[string]string{
				"ci.yml": "jobs:\n  one:\n    steps:\n      - run: |\n" +
					"          echo \"uses: actions/checkout@v7\"\n",
			},
			wantOut: "0 actions/checkout step(s)",
		},
		{
			// The reusable workflow in this repository is not a checkout, and the sweep that finds no
			// checkout in a file is not the sweep that found no file.
			name:      "a workflow with no checkout in it",
			workflows: map[string]string{"release.yml": "jobs:\n  one:\n    uses: ./.github/workflows/deploy-artifacts.yml\n"},
			wantOut:   "0 actions/checkout step(s) in 1 workflow file(s)",
		},
		{
			name:      "a directory with nothing in it",
			workflows: map[string]string{},
			wantErr:   "read no workflow file",
		},
		{
			name:      "a file that is not YAML at all",
			workflows: map[string]string{"ci.yml": "jobs:\n  one:\n   steps: 1\n  - broken\n"},
			wantErr:   "parse",
		},
		{
			// Counted once per step and not once per file, which is what makes the green number the
			// same twelve the census of the real tree names.
			name: "two checkouts in two files",
			workflows: map[string]string{
				"ci.yml":   checkoutStepYAML("          persist-credentials: false\n"),
				"docs.yml": checkoutStepYAML("          persist-credentials: false\n"),
			},
			wantOut: "2 actions/checkout step(s) in 2 workflow file(s)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := pinFixture(t, tc.workflows)
			var out strings.Builder
			err := runCheckoutCredentialCheck(dir, &out)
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

// TestCheckoutCredentialCheckRefusesADirectoryThatIsNotThere is the other half of "refuse when nothing
// was read", separate for the reason the pin check's own is separate: a missing directory reaches the
// refusal by a different path from an empty one, and an implementation that let os.ReadDir's error
// through would report a read failure instead of the measurement that never happened.
func TestCheckoutCredentialCheckRefusesADirectoryThatIsNotThere(t *testing.T) {
	missing := pinFixture(t, map[string]string{}) + "/no-such-directory"
	var out strings.Builder
	err := runCheckoutCredentialCheck(missing, &out)
	if err == nil {
		t.Fatalf("want a refusal over a directory that does not exist, got green\noutput:\n%s", out.String())
	}
	if !strings.Contains(err.Error(), "read no workflow file") {
		t.Fatalf("the refusal does not say that nothing was read:\n%v", err)
	}
}

// TestCheckoutCredentialCheckNamesEverySiteItRefuses is the contract that makes a red usable: with
// several steps wrong at once, the fix is one pass over the named lines, and a refusal that stopped at
// the first would turn twelve sites into twelve runs.
func TestCheckoutCredentialCheckNamesEverySiteItRefuses(t *testing.T) {
	var body strings.Builder
	body.WriteString("jobs:\n  one:\n    steps:\n")
	for range 3 {
		fmt.Fprintf(&body, "      - uses: actions/checkout@%s # v7.0.1\n", fortyHex)
	}
	dir := pinFixture(t, map[string]string{"ci.yml": body.String()})
	var out strings.Builder
	err := runCheckoutCredentialCheck(dir, &out)
	if err == nil {
		t.Fatalf("want a refusal over three bare checkouts, got green\noutput:\n%s", out.String())
	}
	for _, line := range []string{"ci.yml:4", "ci.yml:5", "ci.yml:6"} {
		if !strings.Contains(err.Error(), line) {
			t.Fatalf("the refusal does not name %s:\n%v", line, err)
		}
	}
	if !strings.Contains(out.String(), "3 actions/checkout step(s)") {
		t.Fatalf("the count printed with the failure does not say how many were measured:\n%s", out.String())
	}
}
