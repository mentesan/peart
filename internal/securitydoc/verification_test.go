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
// A pytest name is matched too, lowercase and underscored, because not every verification this
// document cites is a Go test: the sidecar's own refusals and its concurrency ceiling are proved in
// render/, where the code being proved lives. Citing one of those by name while the guard only knew
// how to resolve Go names would have been a citation nothing checks, which is the same defect this
// repository already fixed in three guards that scanned fewer places than their subject occurs in.
var citedTestPattern = regexp.MustCompile("`((?:Test|test_)[A-Za-z0-9_]+)`")

// declaredTestPattern matches a top-level test function declaration in a _test.go file.
var declaredTestPattern = regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]+)\(`)

// declaredPyTestPattern matches a top-level pytest function declaration. Top-level only, like its Go
// sibling: a nested or indented def is not a test pytest would collect.
var declaredPyTestPattern = regexp.MustCompile(`(?m)^def (test_[A-Za-z0-9_]+)\(`)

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

// venvPrefix is the second half of the same exclusion, and it became load-bearing when this guard
// learned to read pytest names. The Python virtualenvs this repository builds are .venv-render and
// .venv-docs at the root, which skipDirs' exact ".venv" never matched; walking them cost only time
// while the walk looked for Go files, but their site-packages carry eight test_*.py files of their
// own, and collecting those would let the document cite a third-party library's test name and pass.
// A prefix rather than the two names, so a third virtualenv does not reopen the hole.
const venvPrefix = ".venv"

// isTestSource reports whether path is a test file this repository declares tests in, by the naming
// each tool actually collects: _test.go for go test, and test_*.py or *_test.py for pytest.
func isTestSource(name string) bool {
	if strings.HasSuffix(name, "_test.go") {
		return true
	}
	return strings.HasSuffix(name, ".py") &&
		(strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test.py"))
}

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
			if skipDirs[d.Name()] || strings.HasPrefix(d.Name(), venvPrefix) {
				return filepath.SkipDir
			}
			return nil
		}
		if !isTestSource(d.Name()) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		pattern := declaredTestPattern
		if strings.HasSuffix(path, ".py") {
			pattern = declaredPyTestPattern
		}
		for _, m := range pattern.FindAllStringSubmatch(string(data), -1) {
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
		t.Errorf("docs/security-verification.md cites %d test name(s) that do not exist as a top-level"+
			" func in any _test.go file or as a top-level def in any pytest file: %v", len(missing), missing)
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

// TestDeclaredTestsFindsPytestNames is the required proof for the half of this guard that reads
// Python: a pytest name the document cites has to resolve, or citing one is citing nothing.
//
// Both namings pytest collects by default are covered, because the guard's rule is "what the tool
// collects" and not "what this repository happens to use today": render/ names its files test_*.py,
// and a future *_test.py would be collected by pytest while being invisible to a prefix-only check.
func TestDeclaredTestsFindsPytestNames(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "render")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	files := map[string]string{
		"test_prefixed.py": "def test_collected_by_prefix():\n    assert True\n",
		"suffixed_test.py": "def test_collected_by_suffix():\n    assert True\n",
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", name, err)
		}
	}
	// Indented, so it is a method or a closure and not a test pytest would collect on its own. The
	// pattern is anchored at the line start for exactly this reason.
	nested := "class Helper:\n    def test_not_top_level(self):\n        assert True\n"
	if err := os.WriteFile(filepath.Join(dir, "test_nested.py"), []byte(nested), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	declared, err := declaredTests(root)
	if err != nil {
		t.Fatalf("declaredTests: %v", err)
	}
	for _, want := range []string{"test_collected_by_prefix", "test_collected_by_suffix"} {
		if !declared[want] {
			t.Errorf("declaredTests did not find %s, so the document could not cite it", want)
		}
	}
	if declared["test_not_top_level"] {
		t.Error("declaredTests found an indented def, so the document could cite a method as if it were a test")
	}
}

// TestDeclaredTestsSkipsVirtualenvDirectories is the other half, and it is the one that keeps the
// Python support from weakening the guard rather than widening it.
//
// The virtualenvs this repository builds are .venv-render and .venv-docs, which skipDirs' exact
// ".venv" never matched. While the walk only looked for Go files that cost nothing but time; now
// that it reads pytest names, their site-packages' own test files would be collected, and a cited
// name that exists only inside a third-party library would resolve and pass. A guard that accepts a
// name from a dependency is not checking this repository's citations.
func TestDeclaredTestsSkipsVirtualenvDirectories(t *testing.T) {
	root := t.TempDir()
	for _, venv := range []string{".venv", ".venv-render", ".venv-docs"} {
		dir := filepath.Join(root, venv, "lib", "python3.14", "site-packages", "somedep")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		src := "def test_belongs_to_" + strings.ReplaceAll(venv[1:], "-", "_") + "():\n    assert True\n"
		if err := os.WriteFile(filepath.Join(dir, "test_vendored.py"), []byte(src), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}

	declared, err := declaredTests(root)
	if err != nil {
		t.Fatalf("declaredTests: %v", err)
	}
	for name := range declared {
		t.Errorf("declaredTests collected %q from inside a virtualenv", name)
	}
}

// lineCitationPattern matches a citation that names a file and a line: a path with an extension,
// followed by a colon and at least one digit, with ranges and comma-separated lists included because
// `release.yml:41-51` and `totp.go:122,165` are the forms this document actually carried.
//
// Anchored on an extension so that prose this document is full of does not match: "section 3.2",
// "docs/security.md section 5", a mode like 0o700, a time like 1.23s. What it does match is the one
// shape the rule forbids, and the positive case below is what keeps that claim honest.
var lineCitationPattern = regexp.MustCompile(`[A-Za-z0-9_./-]+\.[A-Za-z0-9]+:[0-9]+(-[0-9]+)?(,[0-9]+(-[0-9]+)?)*`)

// TestSecurityVerificationCitesNoLineNumbers is a construction rule with no exception list: no
// citation in docs/security-verification.md names a line.
//
// A line number changes with every edit above it, so a citation built on one is built to rot, and it
// rots silently -- the document goes on looking precise while pointing somewhere else. When this rule
// went in, seven of the document's eleven line citations already pointed at the wrong thing: one at a
// blank line, one at an `if err != nil`, one at a `return false, err`, and four at the wrong function
// or workflow step. Path plus symbol survives any edit that does not rename the symbol, and a renamed
// symbol leaves a citation that grep can still find.
//
// No exception by file type either. The workflow citations had no Go symbol to name, and they did not
// need a line: a job name and a step name are symbols, greppable and stable, and the document already
// cited one workflow that way before this rule existed.
func TestSecurityVerificationCitesNoLineNumbers(t *testing.T) {
	path := filepath.Join("..", "..", "docs", "security-verification.md")
	doc, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	found := lineCitationPattern.FindAllString(string(doc), -1)
	if len(found) > 0 {
		t.Errorf("docs/security-verification.md names a line in %d citation(s): %s. Cite the symbol that"+
			" contains it instead -- a function, a constant, a test, or a workflow's job and step --"+
			" because a line number is wrong as soon as anything above it is edited, and wrong without"+
			" saying so.", len(found), strings.Join(found, ", "))
	}
}

// TestLineCitationPatternMatchesWhatTheRuleIsAbout is the other half of the rule above, and the
// reason it exists is that a pattern matching nothing would make that test pass for ever.
//
// The positives are the four shapes the document carried before the rule: a plain line, a range, a
// comma-separated pair, and a workflow with a range. The negatives are prose this document is full
// of, which a looser pattern would have swept up: a section reference, a file named without a line,
// an octal mode, a duration.
func TestLineCitationPatternMatchesWhatTheRuleIsAbout(t *testing.T) {
	for _, tt := range []struct {
		text  string
		match bool
	}{
		{"internal/auth/password.go:105", true},
		{".github/workflows/release.yml:41-51", true},
		{"internal/auth/totp.go:122,165", true},
		{".github/workflows/ci.yml:75-77", true},
		{"docs/security.md section 5", false},
		{"`internal/store/evidence.go`", false},
		{"o diretório com 0o700 e o arquivo com 0o600", false},
		{"Documentation built in 1.23 seconds", false},
		{"ver a seção 3.2", false},
	} {
		if got := lineCitationPattern.MatchString(tt.text); got != tt.match {
			t.Errorf("MatchString(%q) = %v, want %v", tt.text, got, tt.match)
		}
	}
}
