// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"
)

// TestRunHelpAndUsageStreams pins the same stream-and-exit-code contract cmd/peart's own test does:
// help that was asked for is output (stdout, 0), help shown because the invocation was wrong is a
// diagnostic (stderr, 2).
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

// TestHelpListsEveryCommand walks the table rather than comparing against a list written out here,
// for the same reason cmd/peart's own copy does: a second list in the test rots the way the second
// list in the source used to.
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

// TestCommandTableIsWellFormed guards the table's own invariants: no empty field, no duplicate
// name, no name shadowed by a built-in run() handles before the table is consulted.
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
		if c.run == nil {
			t.Errorf("command %q has no run function: it is listed in help but cannot be dispatched", c.name)
		}
		if seen[c.name] {
			t.Errorf("command %q appears more than once: the later entry is unreachable", c.name)
		}
		seen[c.name] = true
		if reserved[c.name] {
			t.Errorf("command %q collides with a built-in run() handles before the table", c.name)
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
	}
}

// TestUnknownCommandNamesWhatWasTyped keeps the diagnostic useful.
func TestUnknownCommandNamesWhatWasTyped(t *testing.T) {
	var stdout, stderr bytes.Buffer
	run([]string{"serv"}, &stdout, &stderr)
	if !strings.Contains(stderr.String(), "serv") {
		t.Errorf("unknown-command message = %q, want it to quote the name received", stderr.String())
	}
	if !strings.Contains(stderr.String(), "peart-portal help") {
		t.Errorf("unknown-command message = %q, want it to point at 'peart-portal help'", stderr.String())
	}
}

// TestSubcommandHelpExitsZero covers the flag.ErrHelp half of this task on the portal's own side:
// `peart-portal serve -h` prints the flags and exits 0, not 2.
func TestSubcommandHelpExitsZero(t *testing.T) {
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			if code := c.run([]string{"-h"}); code != 0 {
				t.Errorf("%s -h = %d, want 0: asking for help is not an error", c.name, code)
			}
		})
	}
}
