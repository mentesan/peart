// SPDX-License-Identifier: AGPL-3.0-only

package makefile

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// highEntropySecret is a value gitleaks' generic-api-key rule finds: random, so no literal secret
// is ever written into this repository's own source, and each run plants a different one, which
// also keeps the cases honest about matching on shape rather than on a memorised string.
func highEntropySecret(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatalf("read random bytes: %v", err)
	}
	return hex.EncodeToString(raw)
}

// secretBearingFile is the content of a file the sweep must refuse: a keyword the rule looks for
// next to a high-entropy value, which is the shape of a real leaked credential.
func secretBearingFile(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("package leak\n\nconst zzSecretsTestApiKey = %q\n", highEntropySecret(t))
}

// newSecretsRepo is a git repository whose history this test writes, carrying a copy of this
// repository's own .gitleaks.toml and with refs/remotes/origin/main at its first commit, so the
// window the sweep reads is the commits the case asked for.
//
// A repository of its own, because the defect the window sweep exists to catch lives in a commit,
// and planting one here would mean writing a secret into this repository's history. The
// configuration is copied rather than invented: a case that measured the sweep against a different
// config would not be measuring what the gate runs.
func newSecretsRepo(t *testing.T) string {
	t.Helper()
	for _, tool := range []string{"git", "gitleaks", "make"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	dir := t.TempDir()
	config, err := os.ReadFile(filepath.Join("..", "..", ".gitleaks.toml"))
	if err != nil {
		t.Fatalf("read this repository's .gitleaks.toml: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitleaks.toml"), config, 0o600); err != nil {
		t.Fatalf("write the scratch .gitleaks.toml: %v", err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "secrets-test@example.invalid"},
		{"config", "user.name", "secrets test"},
		{"add", "-A"},
		{"commit", "-q", "-m", "base"},
	} {
		gitInScratch(t, dir, args...)
	}
	gitInScratch(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	return dir
}

// commitFile writes name with content and commits it, returning the full sha, which is what
// gitleaks prints for a finding and therefore what a case asserts the refusal names.
func commitFile(t *testing.T, repo, name, content, message string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	gitInScratch(t, repo, "add", "-A")
	gitInScratch(t, repo, "commit", "-q", "-m", message)
	return strings.TrimSpace(gitInScratch(t, repo, "rev-parse", "HEAD"))
}

// runSecrets runs this repository's own secrets target against repo, which is the working directory
// both sweeps then read.
func runSecrets(t *testing.T, repo string) (code int, output string) {
	t.Helper()
	makefile, err := filepath.Abs(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatalf("resolve the Makefile: %v", err)
	}
	// G204: makefile is this repository's own path and the target is a literal.
	cmd := exec.Command("make", "--no-print-directory", "-f", makefile, "secrets") //nolint:gosec // G204
	cmd.Dir = repo
	cmd.Env = makeEnv()
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	default:
		t.Fatalf("run make secrets: %v", err)
	}
	return code, string(out)
}

// TestSecretsReadsTheCommitsAndNotOnlyTheTree is task THE-SECRET-SCAN-READS-THE-COMMITS-TOO.
//
// The case that names the task is the second one: a secret added in one commit and removed in the
// next is absent from the working tree and permanent in the history. The tree sweep passes on it by
// construction, so before this target read commits nothing in the gate could have seen it, and a
// published repository hands that history to everyone.
//
// The refusal has to name the commit, which is why the target asks gitleaks for -v: without it the
// output is "leaks found: 1" and whoever reads the red has to go looking. --redact rides along for
// a reason of its own, written at the target: this output lands in a check-log, and the unredacted
// finding would write the secret into one more file on disk.
func TestSecretsReadsTheCommitsAndNotOnlyTheTree(t *testing.T) {
	// A secret committed and left in place is refused, and it is the tree sweep that answers,
	// because it runs first and make abandons the recipe there. Measured rather than assumed: the
	// first version of this case asserted the commit sha and went red, since the git sweep never
	// ran. So this case judges that the ordinary case is caught at all, and the next one judges the
	// naming, on the only arrangement where the window sweep is the sole sweep that can answer.
	t.Run("a secret in a commit and still in the tree", func(t *testing.T) {
		repo := newSecretsRepo(t)
		commitFile(t, repo, "leak.go", secretBearingFile(t), "add a credential")

		code, output := runSecrets(t, repo)

		if code == 0 {
			t.Fatalf("the sweep accepted a commit carrying a secret\noutput = %s", output)
		}
		if !strings.Contains(output, "leak.go") {
			t.Errorf("the refusal does not name the file\noutput = %s", output)
		}
		if !strings.Contains(output, "generic-api-key") {
			t.Errorf("the refusal does not name the rule that fired\noutput = %s", output)
		}
	})

	t.Run("a secret committed and then removed", func(t *testing.T) {
		repo := newSecretsRepo(t)
		sha := commitFile(t, repo, "leak.go", secretBearingFile(t), "add a credential")
		if err := os.Remove(filepath.Join(repo, "leak.go")); err != nil {
			t.Fatalf("remove the file: %v", err)
		}
		gitInScratch(t, repo, "add", "-A")
		gitInScratch(t, repo, "commit", "-q", "-m", "take it back out")

		// The tree is clean now, which is the whole point: the first sweep cannot see this.
		if _, err := os.Stat(filepath.Join(repo, "leak.go")); !os.IsNotExist(err) {
			t.Fatalf("the file is still on disk, so this case would prove nothing: %v", err)
		}

		code, output := runSecrets(t, repo)

		if code == 0 {
			t.Fatalf("a secret that only exists in the history went unnoticed\noutput = %s", output)
		}
		if !strings.Contains(output, sha) {
			t.Errorf("the refusal does not name commit %s, the one that added it\noutput = %s", sha, output)
		}
	})

	t.Run("a secret in the working tree", func(t *testing.T) {
		repo := newSecretsRepo(t)
		if err := os.WriteFile(filepath.Join(repo, "leak.go"), []byte(secretBearingFile(t)), 0o600); err != nil {
			t.Fatalf("write the file: %v", err)
		}

		code, output := runSecrets(t, repo)

		if code == 0 {
			t.Fatalf("the sweep accepted a secret sitting in the working tree\noutput = %s", output)
		}
		if !strings.Contains(output, "leak.go") {
			t.Errorf("the refusal does not name the file\noutput = %s", output)
		}
	})

	t.Run("a clean window", func(t *testing.T) {
		repo := newSecretsRepo(t)
		commitFile(t, repo, "ordinary.go", "package ordinary\n\nconst Greeting = \"hello\"\n", "add a file")

		code, output := runSecrets(t, repo)

		if code != 0 {
			t.Fatalf("the sweep refused a clean window (exit %d)\noutput = %s", code, output)
		}
		if !strings.Contains(output, "reading the 1 commit(s)") {
			t.Errorf("the sweep does not say how many commits it read\noutput = %s", output)
		}
	})
}

// TestSecretsStillAllowsThisRepositoryOwnTestSecretsInTheWindow is the criterion that keeps the new
// sweep from becoming noise. internal/crypto and internal/portal carry key and token material in
// their tests because what they test is cryptography and authentication, and a window sweep that
// started refusing them would stop the queue on every task that touched those packages.
//
// Their real files are committed into the window of a scratch repository, so what is measured is
// this repository's own content rather than a fixture written to pass. The one thing this cannot
// measure is a file that is already in origin/main and therefore never in a window; that half is
// the tree sweep's, and it is green on this tree.
func TestSecretsStillAllowsThisRepositoryOwnTestSecretsInTheWindow(t *testing.T) {
	repo := newSecretsRepo(t)
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}

	copied := 0
	for _, pkg := range []string{"crypto", "portal", "webhook", "auth"} {
		matches, err := filepath.Glob(filepath.Join(root, "internal", pkg, "*_test.go"))
		if err != nil {
			t.Fatalf("glob internal/%s: %v", pkg, err)
		}
		for _, match := range matches {
			content, err := os.ReadFile(match)
			if err != nil {
				t.Fatalf("read %s: %v", match, err)
			}
			name := pkg + "_" + filepath.Base(match)
			if err := os.WriteFile(filepath.Join(repo, name), content, 0o600); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
			copied++
		}
	}
	if copied == 0 {
		t.Fatal("no test file was copied, so this case would pass for the wrong reason")
	}
	gitInScratch(t, repo, "add", "-A")
	gitInScratch(t, repo, "commit", "-q", "-m", "this repository's own test files")

	code, output := runSecrets(t, repo)

	if code != 0 {
		t.Fatalf("the sweep refused %d of this repository's own test files (exit %d)\noutput = %s",
			copied, code, output)
	}
	t.Logf("%d test file(s) from internal/{crypto,portal,webhook,auth} read clean in the window", copied)
}

// TestSecretsRefusesAWindowThatDoesNotResolve is the same refusal sign-off-guard already carries,
// and it is here because the new sweep introduced a second way to report a clean verdict about
// commits nobody read. Without refs/remotes/origin/main the range is empty, and gitleaks would
// cheerfully announce "no leaks found" over zero commits.
func TestSecretsRefusesAWindowThatDoesNotResolve(t *testing.T) {
	repo := newSecretsRepo(t)
	gitInScratch(t, repo, "update-ref", "-d", "refs/remotes/origin/main")

	code, output := runSecrets(t, repo)

	if code == 0 {
		t.Fatalf("the sweep passed with no window to read\noutput = %s", output)
	}
	if !strings.Contains(output, "the window could not be determined") {
		t.Errorf("the refusal does not say the window is the problem\noutput = %s", output)
	}
	if strings.Contains(output, "reading the") {
		t.Errorf("the sweep claimed to read commits after refusing to resolve the window\noutput = %s", output)
	}
}
