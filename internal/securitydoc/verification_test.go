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

// skipDirs never contain relevant test files and are large or unrelated enough to skip walking:
// .git is version control metadata, and render/.venv is a Python virtualenv this repository does
// not own the contents of.
var skipDirs = map[string]bool{".git": true, ".venv": true, "node_modules": true}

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

	declared := map[string]bool{}
	err = filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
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
