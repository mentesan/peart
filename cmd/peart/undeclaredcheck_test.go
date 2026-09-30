// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// jsTree writes files (path relative to the root, content) into a fresh directory and returns it.
func jsTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatalf("mkdir for %s: %v", name, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return root
}

// testEnvironment is the fixture stand-in for web/js-environment.txt, with the two shapes the real
// file has: comments and blank lines around the names.
const testEnvironment = "# globals\n\nwindow\ndocument\nconsole\n"

// TestUndeclaredCheck covers the defect the guard exists for, the four import forms that must not be
// mistaken for it, and the ways the check could report success having examined nothing.
func TestUndeclaredCheck(t *testing.T) {
	cases := []struct {
		name    string
		files   map[string]string
		wantErr string
	}{
		{
			name:  "a name declared in the module",
			files: map[string]string{"a.js": "const seen = 1;\nconsole.log(seen);\n"},
		},
		{
			name:    "a name declared nowhere",
			files:   map[string]string{"a.js": "const seen = 1;\nconsole.log(seen);\nconsole.log(missing);\n"},
			wantErr: "a.js:3: missing",
		},
		{
			name:  "default import",
			files: map[string]string{"a.js": "import def from \"m\";\nconsole.log(def);\n"},
		},
		{
			name:  "namespace import",
			files: map[string]string{"a.js": "import * as ns from \"m\";\nconsole.log(ns.x);\n"},
		},
		{
			name:  "named import",
			files: map[string]string{"a.js": "import { plain } from \"m\";\nconsole.log(plain);\n"},
		},
		{
			name:  "named import with an alias",
			files: map[string]string{"a.js": "import { orig as alias } from \"m\";\nconsole.log(alias);\n"},
		},
		{
			name:  "default and named in one statement",
			files: map[string]string{"a.js": "import def, { mixed } from \"m\";\nconsole.log(def, mixed);\n"},
		},
		{
			// The half the message promises and the check does not do: the binding exists, so this is
			// silence by design, and the target's description says so where somebody will read it.
			name:  "an imported name the other module does not export",
			files: map[string]string{"a.js": "import { htlm } from \"m\";\nconsole.log(htlm);\n"},
		},
		{
			name: "a name one file imports is not thereby allowed in another",
			files: map[string]string{
				"a.js": "import { shared } from \"m\";\nconsole.log(shared);\n",
				"b.js": "console.log(shared);\n",
			},
			// The class of defect a global allowlist of imported names would let through.
			wantErr: "b.js:1: shared",
		},
		{
			name:  "a global from the environment list",
			files: map[string]string{"a.js": "window.addEventListener(\"load\", () => document.title);\n"},
		},
		{
			name:    "a global nobody has listed",
			files:   map[string]string{"a.js": "navigator.clipboard.writeText(\"x\");\n"},
			wantErr: "a.js:1: navigator",
		},
		{
			name:  "vendored code is not ours to judge",
			files: map[string]string{"a.js": "console.log(1);\n", "vendor/lit.js": "console.log(nothingDeclaresThis);\n"},
		},
		{
			// js-syntax's business: one defect failing two gates with two messages helps nobody.
			name:  "a file that does not parse",
			files: map[string]string{"a.js": "console.log(1);\n", "broken.js": "function ( {{{\n"},
		},
		{
			name:    "nothing to parse",
			files:   map[string]string{"readme.md": "no modules here\n"},
			wantErr: "an empty sweep is a broken check",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := jsTree(t, tc.files)
			envPath := writeTemp(t, "environment.txt", testEnvironment)
			err := runUndeclaredCheck([]string{root}, envPath, io.Discard)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("runUndeclaredCheck = %v, want no error", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("runUndeclaredCheck = nil, want an error mentioning %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("runUndeclaredCheck = %q, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// TestUndeclaredCheckEnvironmentFile covers the control file's three failure states separately,
// because a guard whose allowlist was not read has to say which way it was not read: restoring a
// deleted file and restoring an emptied one are different repairs.
func TestUndeclaredCheckEnvironmentFile(t *testing.T) {
	cases := []struct {
		name    string
		write   func(t *testing.T) string
		wantErr string
	}{
		{
			name:    "missing",
			write:   func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent.txt") },
			wantErr: "is missing",
		},
		{
			name:    "empty",
			write:   func(t *testing.T) string { return writeTemp(t, "environment.txt", "") },
			wantErr: "is empty",
		},
		{
			name:    "every line a comment",
			write:   func(t *testing.T) string { return writeTemp(t, "environment.txt", "# globals\n\n# and nothing else\n") },
			wantErr: "declares no globals",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := jsTree(t, map[string]string{"a.js": "console.log(1);\n"})
			err := runUndeclaredCheck([]string{root}, tc.write(t), io.Discard)
			if err == nil {
				t.Fatalf("runUndeclaredCheck = nil, want an error mentioning %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("runUndeclaredCheck = %q, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// TestUndeclaredCheckAgainstTheRealTree is the guard run where it will actually run: the two default
// roots and the committed environment file, which a fixture can never stand in for.
func TestUndeclaredCheckAgainstTheRealTree(t *testing.T) {
	root := filepath.Join("..", "..")
	err := runUndeclaredCheck(
		[]string{filepath.Join(root, "web", "js"), filepath.Join(root, "web", "portal", "js")},
		filepath.Join(root, "web", "js-environment.txt"),
		io.Discard,
	)
	if err != nil {
		t.Errorf("the committed tree references an identifier declared nowhere: %v", err)
	}
}
