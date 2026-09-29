// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunJSSyntaxCheck(t *testing.T) {
	tests := []struct {
		name      string
		files     map[string]string
		wantErr   bool
		wantInErr []string
	}{
		{
			name: "a valid ES module with import and export parses clean",
			files: map[string]string{
				"a.js": `import {foo} from "./b.js"; export function bar() { return foo(); }`,
			},
		},
		{
			name: "a malformed import statement fails, naming the file",
			files: map[string]string{
				"a.js": `import {foo from "./b.js";`,
			},
			wantErr:   true,
			wantInErr: []string{"a.js"},
		},
		{
			name: "a stray backtick inside a template literal's raw content closes it early, EDITOR-ADJUST's own bug",
			files: map[string]string{
				"a.js": "function render() {\n  return html`\n  <div>\n    the `value here\n  </div>\n`;\n}\n",
			},
			wantErr:   true,
			wantInErr: []string{"a.js"},
		},
		{
			name: "an unbalanced brace fails, naming the file",
			files: map[string]string{
				"a.js": `function f() { return 1;`,
			},
			wantErr:   true,
			wantInErr: []string{"a.js"},
		},
		{
			name: "one invalid file among several valid ones still fails, and names the invalid one",
			files: map[string]string{
				"ok.js":  `export const x = 1;`,
				"bad.js": `const s = "unterminated;`,
			},
			wantErr:   true,
			wantInErr: []string{"bad.js"},
		},
		{
			name: "a nested directory is walked too",
			files: map[string]string{
				"components/widget.js": `export class Widget {}`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for rel, content := range tt.files {
				path := filepath.Join(dir, rel)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("MkdirAll: %v", err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("WriteFile(%s): %v", rel, err)
				}
			}

			var stdout, stderr bytes.Buffer
			err := runJSSyntaxCheck([]string{dir}, &stdout, &stderr)
			if tt.wantErr {
				if err == nil {
					t.Fatal("runJSSyntaxCheck: want error, got nil")
				}
				for _, want := range tt.wantInErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error = %q, want substring %q", err.Error(), want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("runJSSyntaxCheck: %v", err)
			}
		})
	}
}

// TestRunJSSyntaxCheckAcrossMultipleDirs is the shape the real Makefile target uses: web/js and
// web/portal/js as two separate roots in one run, a file invalid in either one failing the whole run.
func TestRunJSSyntaxCheckAcrossMultipleDirs(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dirA, "a.js"), []byte(`export const a = 1;`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "b.js"), []byte(`const s = "unterminated;`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	err := runJSSyntaxCheck([]string{dirA, dirB}, &stdout, &stderr)
	if err == nil {
		t.Fatal("runJSSyntaxCheck: want error from the second directory's invalid file, got nil")
	}
	if !strings.Contains(err.Error(), "b.js") {
		t.Errorf("error = %q, want substring %q", err.Error(), "b.js")
	}
}

// TestRunJSSyntaxCheckRefusesAnEmptyResult guards against a silently misconfigured root: a directory
// with no .js files at all is not a clean pass, since that would print a deceptively green summary
// without the check having examined anything.
func TestRunJSSyntaxCheckRefusesAnEmptyResult(t *testing.T) {
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	if err := runJSSyntaxCheck([]string{dir}, &stdout, &stderr); err == nil {
		t.Fatal("runJSSyntaxCheck: want error for a directory with no .js files, got nil")
	}
}

func TestCmdJSSyntaxExitCodes(t *testing.T) {
	valid := t.TempDir()
	if err := os.WriteFile(filepath.Join(valid, "a.js"), []byte(`export const a = 1;`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if code := cmdJSSyntax([]string{valid}); code != 0 {
		t.Errorf("cmdJSSyntax(valid): exit code %d, want 0", code)
	}

	invalid := t.TempDir()
	if err := os.WriteFile(filepath.Join(invalid, "a.js"), []byte(`const s = "unterminated;`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if code := cmdJSSyntax([]string{invalid}); code != 1 {
		t.Errorf("cmdJSSyntax(invalid): exit code %d, want 1", code)
	}
}

// TestJSSyntaxCheckAgainstRealTree guards the repository's own JS: every module actually served
// under web/js and web/portal/js must parse as valid ES module syntax right now. This is the test
// that would have caught EDITOR-ADJUST's own regression before the browser suite did.
func TestJSSyntaxCheckAgainstRealTree(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := runJSSyntaxCheck([]string{"../../web/js", "../../web/portal/js"}, &stdout, &stderr); err != nil {
		t.Fatalf("runJSSyntaxCheck: %v", err)
	}
}
