// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A command table in the shape cmd/peart/main.go writes it, with one checking subcommand, one
// operating command, and a commented-out entry that must not be read.
const tableWithOneCheck = `package main

var commands = []command{
	{"serve", "Run the internal surface", kindOperating, cmdServe},
	{
		"demo-check", "Check something",
		kindChecking, cmdDemoCheck,
	},
	// {"ghost-check", "Commented out, and therefore not declared", kindChecking, cmdGhostCheck},
}
`

// A Makefile in the shape this tree writes one: groups between the gate and the target that calls.
const makefileReaching = `GO ?= go

.PHONY: check-go
check-go: demo-guard

.PHONY: demo-guard
demo-guard:
	@$(GO) run ./cmd/peart demo-check -list

.PHONY: check
check: check-go test
`

// writeReachTree writes the two inputs and returns their paths.
func writeReachTree(t *testing.T, table, makefile string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	tablePath := filepath.Join(dir, "main.go")
	makePath := filepath.Join(dir, "Makefile")
	if err := os.WriteFile(tablePath, []byte(table), 0o600); err != nil {
		t.Fatalf("write table: %v", err)
	}
	if err := os.WriteFile(makePath, []byte(makefile), 0o600); err != nil {
		t.Fatalf("write Makefile: %v", err)
	}
	return tablePath, makePath
}

// TestSubcommandReachCheckReadsReachAndNotExistence is the property that decides the whole design: a
// target nothing invokes is the same hole one layer up, so the same Makefile passes or fails
// depending only on whether the gate reaches the target that calls.
func TestSubcommandReachCheckReadsReachAndNotExistence(t *testing.T) {
	cases := []struct {
		name     string
		makefile string
		wantErr  string
	}{
		{
			name:     "the gate reaches the target that invokes it",
			makefile: makefileReaching,
		},
		{
			// Same target, same recipe, same invocation. Only the group's prerequisite is gone.
			name:     "the target exists and the gate reaches nothing",
			makefile: strings.Replace(makefileReaching, "check-go: demo-guard", "check-go:", 1),
			wantErr:  "run nowhere `check` reaches",
		},
		{
			name:     "no check target at all",
			makefile: strings.Replace(makefileReaching, "check: check-go test", "verify: check-go test", 1),
			wantErr:  `declares no "check" target`,
		},
		{
			name: "a dependency chain that cannot be walked",
			makefile: makefileReaching + `
.PHONY: loop-a
loop-a: loop-b

.PHONY: loop-b
loop-b: loop-a
` + "\ncheck: loop-a\n",
			wantErr: "circular",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			table, makefile := writeReachTree(t, tableWithOneCheck, tc.makefile)
			err := runSubcommandReachCheck(makefile, table, filepath.Join(t.TempDir(), "absent"),
				&strings.Builder{})
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("runSubcommandReachCheck() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("runSubcommandReachCheck() = nil, want a refusal")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("the refusal does not say %q: %v", tc.wantErr, err)
			}
		})
	}
}

// TestSubcommandReachCheckRefusalNamesTheOrphanAndBothWaysOut holds what the message has to carry:
// the task's own risk note is that this guard creates an obligation, and an obligation is only
// cheap when the refusal says how to discharge it.
func TestSubcommandReachCheckRefusalNamesTheOrphanAndBothWaysOut(t *testing.T) {
	table, makefile := writeReachTree(t, tableWithOneCheck,
		strings.Replace(makefileReaching, "check-go: demo-guard", "check-go:", 1))
	err := runSubcommandReachCheck(makefile, table, "the-exceptions-file", &strings.Builder{})
	if err == nil {
		t.Fatal("runSubcommandReachCheck() = nil, want a refusal")
	}
	for _, want := range []string{"demo-check", "gate group", "the-exceptions-file", "with the reason"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal does not say %q: %v", want, err)
		}
	}
}

// TestSubcommandReachCheckReadsTheTableAndNotItsText is the reason this parses Go: a commented-out
// entry leaves the text in the file and takes the declaration out, and only one of the two readings
// notices. The fixture carries `ghost-check` in a comment and nothing invokes it; a text sweep would
// demand a target for it.
func TestSubcommandReachCheckReadsTheTableAndNotItsText(t *testing.T) {
	table, makefile := writeReachTree(t, tableWithOneCheck, makefileReaching)
	var out strings.Builder
	if err := runSubcommandReachCheck(makefile, table, filepath.Join(t.TempDir(), "absent"), &out); err != nil {
		t.Fatalf("runSubcommandReachCheck() = %v, want nil: a commented-out entry is not a declaration", err)
	}
	if !strings.Contains(out.String(), "1 subcommand(s) declared kindChecking") {
		t.Fatalf("the census does not report exactly the one declared entry: %q", out.String())
	}
	if strings.Contains(out.String(), "ghost-check") {
		t.Fatalf("the commented-out entry was read: %q", out.String())
	}
}

// TestSubcommandReachCheckRefusesATableItCannotRead covers the fail-closed directions on the Go
// side. Each one is a way of reading a smaller table than the file declares, and a smaller table is
// a weaker claim nobody asked for.
func TestSubcommandReachCheckRefusesATableItCannotRead(t *testing.T) {
	cases := []struct {
		name    string
		table   string
		wantErr string
	}{
		{
			name:    "no command table",
			table:   "package main\n\nvar other = 1\n",
			wantErr: "declares no commands variable",
		},
		{
			name:    "a table with no checking subcommand",
			table:   "package main\n\nvar commands = []command{\n\t{\"serve\", \"s\", kindOperating, cmdServe},\n}\n",
			wantErr: "declares no subcommand of kind kindChecking",
		},
		{
			name:    "an entry of the wrong arity",
			table:   "package main\n\nvar commands = []command{\n\t{\"serve\", kindOperating, cmdServe},\n}\n",
			wantErr: "element(s); this check reads the four",
		},
		{
			name:    "a kind that is not a plain identifier",
			table:   "package main\n\nvar commands = []command{\n\t{\"x-check\", \"s\", kinds[0], cmdX},\n}\n",
			wantErr: "not a plain identifier",
		},
		{
			name:    "a name that is not a string",
			table:   "package main\n\nvar commands = []command{\n\t{nameOf(x), \"s\", kindChecking, cmdX},\n}\n",
			wantErr: "is not a string",
		},
		{
			name:    "a file that will not parse",
			table:   "package main\n\nvar commands = []command{\n",
			wantErr: "parse",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			table, makefile := writeReachTree(t, tc.table, makefileReaching)
			err := runSubcommandReachCheck(makefile, table, filepath.Join(t.TempDir(), "absent"),
				&strings.Builder{})
			if err == nil {
				t.Fatal("runSubcommandReachCheck() = nil, want a refusal")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("the refusal does not say %q: %v", tc.wantErr, err)
			}
		})
	}
}

// TestSubcommandReachExceptionsAreDeclarationsAndNotSuppressions is the ratchet, in the four
// directions that make it one. A missing file forgives nothing; a line without a reason is refused;
// a line naming nothing is refused, so the list only shrinks; and a line naming something the gate
// now reaches is refused too, so a spent declaration cannot outlive its reason.
func TestSubcommandReachExceptionsAreDeclarationsAndNotSuppressions(t *testing.T) {
	orphaned := strings.Replace(makefileReaching, "check-go: demo-guard", "check-go:", 1)
	cases := []struct {
		name       string
		makefile   string
		exceptions string
		wantErr    string
	}{
		{
			name:       "declared, with a reason, for a subcommand the gate does not reach",
			makefile:   orphaned,
			exceptions: "# a comment\ndemo-check\tIt talks to a host nobody in the gate can reach.\n",
		},
		{
			name:       "no file at all forgives nothing",
			makefile:   orphaned,
			exceptions: "",
			wantErr:    "run nowhere `check` reaches",
		},
		{
			name:       "a line with no reason",
			makefile:   orphaned,
			exceptions: "demo-check\n",
			wantErr:    "A declaration without a reason is a suppression",
		},
		{
			name:       "a line naming a subcommand the table does not carry",
			makefile:   makefileReaching,
			exceptions: "gone-check\tIt used to run nowhere.\n",
			wantErr:    "which the command table does not",
		},
		{
			name:       "a line naming a subcommand the gate reaches now",
			makefile:   makefileReaching,
			exceptions: "demo-check\tIt used to run nowhere.\n",
			wantErr:    "the declaration is spent and the list only shrinks",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			table, makefile := writeReachTree(t, tableWithOneCheck, tc.makefile)
			path := filepath.Join(t.TempDir(), "exceptions")
			if tc.exceptions != "" {
				if err := os.WriteFile(path, []byte(tc.exceptions), 0o600); err != nil {
					t.Fatalf("write exceptions: %v", err)
				}
			}
			err := runSubcommandReachCheck(makefile, table, path, &strings.Builder{})
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("runSubcommandReachCheck() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("runSubcommandReachCheck() = nil, want a refusal")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("the refusal does not say %q: %v", tc.wantErr, err)
			}
		})
	}
}

// TestSubcommandInvocationReadsTheNameAndNotTheShape holds the contract's own sentence: the same
// subcommand appears with -list, -write, -json and -0 in different targets, and the answer does not
// change.
func TestSubcommandInvocationReadsTheNameAndNotTheShape(t *testing.T) {
	cases := []struct {
		line string
		want string
	}{
		{"\t@$(GO) run ./cmd/peart demo-check", "demo-check"},
		{"\t@$(GO) run ./cmd/peart demo-check -list", "demo-check"},
		{"\t$(GO) run ./cmd/peart demo-check -json \"$$out\" -exceptions .x", "demo-check"},
		{"\tgit ls-files -z | $(GO) run ./cmd/peart demo-check -0", "demo-check"},
		{"\t@$(GO) run ./cmd/peart-portal demo-check", "demo-check"},
		{"\tgo run ./cmd/peart  demo-check", "demo-check"},
		{"\t@echo nothing here", ""},
	}
	for _, tc := range cases {
		t.Run(strings.TrimSpace(tc.line), func(t *testing.T) {
			m := subcommandInvocation.FindStringSubmatch(tc.line)
			got := ""
			if m != nil {
				got = m[1]
			}
			if got != tc.want {
				t.Fatalf("subcommandInvocation on %q = %q, want %q", tc.line, got, tc.want)
			}
		})
	}
}

// TestSubcommandReachCheckReadsThisTree is the one case that reads the real Makefile and the real
// command table instead of a fixture, because a check that only ever sees what a test wrote proves
// its own regexps and not the repository. It asserts only what cannot drift: every checking
// subcommand the tree carries is either reached by the gate or declared.
func TestSubcommandReachCheckReadsThisTree(t *testing.T) {
	var out strings.Builder
	err := runSubcommandReachCheck(filepath.Join("..", "..", "Makefile"),
		filepath.Join("..", "..", commandTableDefault),
		filepath.Join("..", "..", subcommandReachExcptFile), &out)
	if err != nil {
		t.Fatalf("this tree does not pass its own reach check: %v\noutput:\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "subcommand(s) declared kindChecking") {
		t.Errorf("the run reported no census line:\n%s", out.String())
	}
}
