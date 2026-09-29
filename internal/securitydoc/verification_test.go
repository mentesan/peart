// SPDX-License-Identifier: AGPL-3.0-only

package securitydoc

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// citedTestPattern matches a `TestXxx` identifier quoted alone inside a pair of backticks in
// docs/security-verification.md -- the format every citation in that document uses. A name that
// appears in prose without its own backtick pair (or alongside a file path inside the same pair)
// is deliberately not matched: the document's own convention is one identifier per backtick span,
// precisely so this pattern stays simple and exact instead of guessing at word boundaries.
var citedTestPattern = regexp.MustCompile("`(Test[A-Za-z0-9_]+)`")

// declaredTestPattern matches a top-level test function declaration in a _test.go file.
var declaredTestPattern = regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]+)\(`)

// skipDirs never contain relevant test files and are large, unrelated, or not this repository's own
// source enough to skip walking entirely: .git is version control metadata, render/.venv is a Python
// virtualenv this repository does not own the contents of, and .claude is the Claude Code agent
// harness's own working area -- task HYGIENE-TESTS's own fix for a real incident, where the harness
// recreates isolated git worktrees under .claude/worktrees/ for backgrounded work, and one left
// behind on a slow filesystem (OneDrive) made this guard time out trying to read a file inside it
// that had nothing to do with this repository's own tests. filepath.SkipDir on the directory itself
// is what actually prevents that: nothing under .claude is ever opened, readable or not, not merely
// tolerated if it happens to be.
var skipDirs = map[string]bool{".git": true, ".venv": true, "node_modules": true, ".claude": true}

// declaredTests walks root for every top-level Test func any _test.go file declares, skipDirs
// pruned entirely rather than merely read-and-discarded (see that map's own doc comment for why the
// distinction matters). Its own function, apart from TestSecurityVerificationCitesOnlyRealTests,
// so the skip behavior can be proven directly against a synthetic tree instead of the real repo.
func declaredTests(root string) (map[string]bool, error) {
	declared := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range declaredTestPattern.FindAllStringSubmatch(string(data), -1) {
			declared[m[1]] = true
		}
		return nil
	})
	return declared, err
}

// TestSecurityVerificationCitesOnlyRealTests is docs/security-verification.md's own guard, the
// same spirit as spec-diff and i18n-check: the document cites test function names as its evidence,
// and this fails the build the moment any cited name stops existing -- renamed, moved, or deleted
// without the document being updated in the same commit. A name marked "pendente" or "teste vivo"
// in the document carries no backtick-quoted identifier, so it is correctly never checked here.
func TestSecurityVerificationCitesOnlyRealTests(t *testing.T) {
	repoRoot := "../.."

	docPath := filepath.Join(repoRoot, "docs", "security-verification.md")
	doc, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read %s: %v", docPath, err)
	}

	var cited []string
	seenCited := map[string]bool{}
	for _, m := range citedTestPattern.FindAllStringSubmatch(string(doc), -1) {
		name := m[1]
		if !seenCited[name] {
			seenCited[name] = true
			cited = append(cited, name)
		}
	}
	if len(cited) == 0 {
		t.Fatal("no `TestXxx` citation found in docs/security-verification.md; the extraction pattern itself may be broken")
	}

	declared, err := declaredTests(repoRoot)
	if err != nil {
		t.Fatalf("walk %s: %v", repoRoot, err)
	}

	var missing []string
	for _, name := range cited {
		if !declared[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		t.Errorf("docs/security-verification.md cites %d test name(s) that do not exist as a func in any _test.go file: %v",
			len(missing), missing)
	}
}

// TestDeclaredTestsSkipsClaudeDirectory is task HYGIENE-TESTS's own required proof for the fix
// above. A dangling symlink named like a _test.go file stands in for the OneDrive path that actually
// times out in practice: os.ReadFile on either fails, deterministically and immediately for the
// symlink (no network, no timeout, nothing platform- or privilege-dependent the way an unreadable
// file's permission bits can be) -- both are "this must never be opened." If declaredTests ever
// attempted to read anything under .claude, this test would fail with that read error instead of
// passing; a real directory in its place, which os.ReadFile would refuse for an unrelated reason
// (EISDIR) without the walk ever reaching this file at all, would not actually prove the point.
func TestDeclaredTestsSkipsClaudeDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".claude", "worktrees", "agent-x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	dangling := filepath.Join(dir, "broken_test.go")
	if err := os.Symlink(filepath.Join(dir, "does-not-exist"), dangling); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	if _, err := declaredTests(root); err != nil {
		t.Fatalf("declaredTests: %v (a .claude subdirectory must never be opened)", err)
	}
}

// TestDeclaredTestsStillFindsRealTestFiles is the other half of the same guard: excluding .claude
// must not widen into missing real source too. A genuine _test.go file outside .claude, declaring a
// name docs/security-verification.md might cite, still has to be found.
func TestDeclaredTestsStillFindsRealTestFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "internal", "example")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	const src = "package example\n\nimport \"testing\"\n\nfunc TestSomethingRealHere(t *testing.T) {}\n"
	if err := os.WriteFile(filepath.Join(dir, "something_test.go"), []byte(src), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	declared, err := declaredTests(root)
	if err != nil {
		t.Fatalf("declaredTests: %v", err)
	}
	if !declared["TestSomethingRealHere"] {
		t.Error("declaredTests did not find TestSomethingRealHere in a real _test.go file outside .claude")
	}
}
