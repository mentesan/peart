// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// TestRunHelpAndUsageStreams pins the contract a script depends on: help that was asked for is
// output (stdout, 0), help shown because the invocation was wrong is a diagnostic (stderr, 2).
// Getting that backwards is invisible in a terminal, where both streams land on the same screen,
// and breaks `peart help | less` or `peart help && ...` the moment anything automates it.
func TestRunHelpAndUsageStreams(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout bool
		wantStderr bool
	}{
		{"no arguments", []string{}, 2, false, true},
		{"help", []string{"help"}, 0, true, false},
		{"-h", []string{"-h"}, 0, true, false},
		{"--help", []string{"--help"}, 0, true, false},
		{"unknown command", []string{"nope"}, 2, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tc.args, &stdout, &stderr)
			if code != tc.wantCode {
				t.Errorf("run(%q) = %d, want %d", tc.args, code, tc.wantCode)
			}
			if got := stdout.Len() > 0; got != tc.wantStdout {
				t.Errorf("run(%q) wrote to stdout = %v, want %v (stdout: %q)", tc.args, got, tc.wantStdout, stdout.String())
			}
			if got := stderr.Len() > 0; got != tc.wantStderr {
				t.Errorf("run(%q) wrote to stderr = %v, want %v (stderr: %q)", tc.args, got, tc.wantStderr, stderr.String())
			}
		})
	}
}

// TestHelpListsEveryCommand is the assertion the whole table exists for: help is generated from
// commands, so every entry must appear in it. It walks the table rather than comparing against a
// list written out here -- a second list in the test would rot exactly the way the second list in
// the source used to, and would keep passing while the help output silently lost a command.
func TestHelpListsEveryCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(help) = %d, want 0", code)
	}
	out := stdout.String()
	for _, c := range commands {
		if !strings.Contains(out, c.name) {
			t.Errorf("help output does not mention command %q", c.name)
		}
		if !strings.Contains(out, c.summary) {
			t.Errorf("help output does not carry the summary of %q", c.name)
		}
	}
	for _, builtin := range []string{"help", "version"} {
		if !strings.Contains(out, builtin) {
			t.Errorf("help output does not mention the built-in %q", builtin)
		}
	}
}

// TestEveryCommandIsDispatchable is the other direction of the same guarantee: a name that help
// prints has to actually run something. run() reaching the unknown-command branch for a listed name
// would mean the table lists a command the binary does not have.
func TestEveryCommandIsDispatchable(t *testing.T) {
	for _, c := range commands {
		if c.run == nil {
			t.Errorf("command %q has no run function: it is listed in help but cannot be dispatched", c.name)
			continue
		}
		var stdout, stderr bytes.Buffer
		// A name that dispatches never reaches the unknown-command message. The command itself is
		// not run: "-h" is handled by its own FlagSet, which prints its flags and stops there.
		run([]string{c.name, "-h"}, &stdout, &stderr)
		if strings.Contains(stderr.String(), "unknown command") {
			t.Errorf("command %q is listed in the table but run() does not dispatch it", c.name)
		}
	}
}

// TestCommandTableIsWellFormed guards the table's own invariants. A duplicate name would make the
// second entry unreachable while still being printed, and a name colliding with help or version
// would be shadowed by run()'s own switch before the table is ever consulted -- both are silent,
// and both are the sort of thing a hurried addition produces.
func TestCommandTableIsWellFormed(t *testing.T) {
	reserved := map[string]bool{"help": true, "-h": true, "--help": true, "version": true, "-v": true, "--version": true}
	seen := map[string]bool{}
	for _, c := range commands {
		if c.name == "" {
			t.Error("a command has an empty name")
			continue
		}
		if c.summary == "" {
			t.Errorf("command %q has an empty summary: it would print as a bare name in help", c.name)
		}
		if seen[c.name] {
			t.Errorf("command %q appears more than once: the later entry is unreachable", c.name)
		}
		seen[c.name] = true
		if reserved[c.name] {
			t.Errorf("command %q collides with a built-in run() handles before the table", c.name)
		}
		// The kind is declared, never inferred. Go's zero value would file a command that forgot to
		// say what it is under whichever kind came first in the enum, and it would print in that
		// section looking entirely correct -- the silent default this table exists to rule out.
		if !c.kind.valid() {
			t.Errorf("command %q declares no kind: say whether it operates an installation"+
				" (kindOperating) or checks this repository (kindChecking). Left unset it would print"+
				" in whichever section the zero value happens to mean, and read as deliberate",
				c.name)
		}
	}
}

// TestTheZeroValueIsNotAKind pins the property the whole field rests on. kindUnset exists to be
// invalid: if some later edit made the zero value mean something, every command that forgot to
// declare a kind would start printing in that section and read as deliberate, and
// TestCommandTableIsWellFormed would go on passing.
func TestTheZeroValueIsNotAKind(t *testing.T) {
	var unset commandKind
	if unset != kindUnset {
		t.Fatalf("the zero value of commandKind is %v, want kindUnset (%v)", unset, kindUnset)
	}
	if unset.valid() {
		t.Error("the zero value of commandKind reports itself valid, so a command that declares no" +
			" kind would be filed under it silently")
	}
}

// TestEveryKindHasCommands keeps the two sections from becoming one by attrition. A section with no
// commands still prints its heading, and a heading over nothing is worse than no heading: it tells
// the reader a category exists and then shows them an empty one.
func TestEveryKindHasCommands(t *testing.T) {
	counts := map[commandKind]int{}
	for _, c := range commands {
		counts[c.kind]++
	}
	for kind, name := range map[commandKind]string{
		kindOperating: "kindOperating", kindChecking: "kindChecking",
	} {
		if counts[kind] == 0 {
			t.Errorf("no command declares %s, so help prints that section's heading over nothing", name)
		}
	}
}

// TestRunVersion covers the one path that answers on stdout without being help.
func TestRunVersion(t *testing.T) {
	for _, arg := range []string{"version", "-v", "--version"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{arg}, &stdout, &stderr); code != 0 {
			t.Errorf("run(%q) = %d, want 0", arg, code)
		}
		if !strings.Contains(stdout.String(), version) {
			t.Errorf("run(%q) stdout = %q, want it to carry the version %q", arg, stdout.String(), version)
		}
		if stderr.Len() > 0 {
			t.Errorf("run(%q) wrote to stderr: %q", arg, stderr.String())
		}
	}
}

// TestUnknownCommandNamesWhatWasTyped keeps the diagnostic useful: "unknown command" alone leaves
// the operator guessing which of several words on the line was wrong.
func TestUnknownCommandNamesWhatWasTyped(t *testing.T) {
	var stdout, stderr bytes.Buffer
	run([]string{"migrat"}, &stdout, &stderr)
	if !strings.Contains(stderr.String(), "migrat") {
		t.Errorf("unknown-command message = %q, want it to quote the name received", stderr.String())
	}
	if !strings.Contains(stderr.String(), "peart help") {
		t.Errorf("unknown-command message = %q, want it to point at 'peart help'", stderr.String())
	}
}

// TestSubcommandHelpExitsZero covers the flag.ErrHelp half of this task. Every subcommand builds a
// FlagSet with flag.ContinueOnError, whose Parse returns flag.ErrHelp for -h; treating that as a
// parse failure made `peart fsck -h` exit 2, so `peart fsck -h && echo ok` printed nothing and any
// script trusting the exit code saw asking for help as an error.
//
// Every command in the table is exercised, driven off the table itself rather than a hand-kept
// list. Nothing here does real work: -h is answered inside Parse, before any command opens a
// database or reads a config. Were one to do work first, this test would catch it as a non-zero
// exit rather than silently skipping it -- which is why there is no exclusion list.
func TestSubcommandHelpExitsZero(t *testing.T) {
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			if code := c.run([]string{"-h"}); code != 0 {
				t.Errorf("%s -h = %d, want 0: asking for help is not an error", c.name, code)
			}
		})
	}
}

// TestUserSubcommandHelpExitsZero reaches the four FlagSets nested one level down, which
// TestSubcommandHelpExitsZero cannot: `peart user -h` is answered by cmdUser's own dispatch, not by
// the FlagSet of create, list, deactivate or reset-totp.
func TestUserSubcommandHelpExitsZero(t *testing.T) {
	for _, sub := range []string{"create", "list", "deactivate", "reset-totp"} {
		t.Run(sub, func(t *testing.T) {
			if code := cmdUser([]string{sub, "-h"}); code != 0 {
				t.Errorf("user %s -h = %d, want 0", sub, code)
			}
		})
	}
}

// TestDispatchGoesOnlyThroughTheTable is what makes "reachable and undocumented at the same time"
// actually impossible rather than merely discouraged. Every other test here walks `commands`, so a
// command deleted from the table and kept alive by a stray `case` in run() is invisible to all of
// them: the table no longer mentions it, so nothing looks for it, and it stays dispatchable with no
// line in help.
//
// The only way to catch that is to read the dispatch itself. This parses main.go and asserts run()'s
// switch handles help and version and nothing else -- every other name must be reached by the loop
// over `commands`, which is the same loop printUsage prints from.
func TestDispatchGoesOnlyThroughTheTable(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}

	// The case values as they appear in source, quotes included, which is what ast.BasicLit carries.
	allowed := map[string]bool{
		`"help"`: true, `"-h"`: true, `"--help"`: true,
		`"version"`: true, `"-v"`: true, `"--version"`: true,
	}

	var runFunc *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "run" {
			runFunc = fn
		}
	}
	if runFunc == nil {
		t.Fatal("no run() in main.go: this test can no longer see what it is guarding")
	}

	switches := 0
	ast.Inspect(runFunc, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		switches++
		for _, stmt := range sw.Body.List {
			clause, ok := stmt.(*ast.CaseClause)
			if !ok {
				continue
			}
			for _, expr := range clause.List {
				lit, ok := expr.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				if !allowed[lit.Value] {
					t.Errorf("run() dispatches %s from its own switch, not from the commands table: a name "+
						"reachable this way is absent from help, since printUsage only prints the table",
						lit.Value)
				}
			}
		}
		return true
	})
	if switches == 0 {
		t.Fatal("found no switch in run(): this test is no longer reading the dispatch it claims to guard")
	}
}

// TestHelpColumnIsMeasuredFromTheTable backs printUsage's own claim that the name column comes from
// the longest name in the table rather than a hand-written width. A fixed width is fine until
// someone adds a name longer than it, and then exactly one row hangs out of the column -- the kind
// of thing nobody notices in review and nobody bothers to file. Asserting every summary starts at
// the same column is what turns that comment into something checked.
func TestHelpColumnIsMeasuredFromTheTable(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(help) = %d, want 0", code)
	}

	longest := ""
	for _, c := range commands {
		if len(c.name) > len(longest) {
			longest = c.name
		}
	}

	column := -1
	rows := 0
	for _, line := range strings.Split(stdout.String(), "\n") {
		if !strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "   ") {
			continue
		}
		name := strings.Fields(line)[0]
		at := strings.Index(line, strings.Fields(line[2+len(name):])[0])
		rows++
		if column == -1 {
			column = at
			continue
		}
		if at != column {
			t.Errorf("summary of %q starts at column %d, but earlier rows start at %d: the name column is "+
				"not wide enough for every name in the table", name, at, column)
		}
	}
	// Every command in the table, printed exactly once in one of the two sections, plus help and
	// version, which run() answers before the table and printUsage writes by hand. The arithmetic is
	// exact rather than a range: a row that went missing in one section and a row printed twice in the
	// other would cancel out in any looser check.
	//
	// It used to read the same way over a single undivided list. The sections changed what the output
	// looks like, not what this test is for, so the count is rewritten rather than relaxed -- the
	// earlier form was describing the old shape, which is not the same thing as a regression.
	wantRows := len(commands) + 2
	if rows != wantRows {
		t.Fatalf("read %d command rows out of help, want %d (every command in the table, in one"+
			" section each, plus help and version): this test is no longer measuring what it claims to",
			rows, wantRows)
	}
	if column <= len(longest) {
		t.Errorf("summaries start at column %d, which does not clear the longest name %q (%d chars)",
			column, longest, len(longest))
	}
}
