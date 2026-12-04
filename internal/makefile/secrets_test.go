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
// repository's own .gitleaks.toml and .gitleaks-version and with refs/remotes/origin/main at its
// first commit, so the window the sweep reads is the commits the case asked for.
//
// A repository of its own, because the defect the window sweep exists to catch lives in a commit,
// and planting one here would mean writing a secret into this repository's history. Both files are
// copied rather than invented, and for the same reason: a case that measured the sweep against a
// different config would not be measuring what the gate runs, and secrets-tool-check reads the pin
// out of the working directory, which here is the scratch tree -- without it the target refuses
// before sweeping anything, naming a pin it could not read.
func newSecretsRepo(t *testing.T) string {
	t.Helper()
	for _, tool := range []string{"git", "gitleaks", "make"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	dir := t.TempDir()
	for _, name := range []string{".gitleaks.toml", ".gitleaks-version"} {
		content, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatalf("read this repository's %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatalf("write the scratch %s: %v", name, err)
		}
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
// both sweeps then read. Any vars are make variable assignments, which is where a case says what it
// wants the target to see: WINDOW_BASE is cut out of the inherited environment, so a case that
// passed it any other way would be measuring the shell that started the test.
func runSecrets(t *testing.T, repo string, vars ...string) (code int, output string) {
	t.Helper()
	makefile, err := filepath.Abs(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatalf("resolve the Makefile: %v", err)
	}
	args := append([]string{"--no-print-directory", "-f", makefile, "secrets"}, vars...)
	// G204: makefile is this repository's own path, the target is a literal and the variables come
	// from the case.
	cmd := exec.Command("make", args...) //nolint:gosec // G204
	cmd.Dir = repo
	cmd.Env = makeEnv(windowEnv...)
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

// TestSecretsReadsTheWindowItIsGiven is criteria 2 and 3 of task
// THE-SWEEP-READS-THE-COMMITS-THE-PUSH-BRINGS.
//
// The window cannot be deduced from a ref the event has already moved. On a push to main,
// refs/remotes/origin/main is the tip that was just pushed, so origin/main..HEAD is empty by
// construction, and this sweep read zero commits in every CI run it ever had: measured in the Go
// job's log of 2026-12-01 16:56, "secrets: reading the 0 commit(s) in origin/main..HEAD". So the
// base is said rather than deduced, and these cases are about what the target does with what it is
// told.
//
// The count is never written in a case. It is read back out of the repository with git rev-list over
// the same base, because a case that hard-coded 2 would also pass a target that ignored the base and
// happened to have two commits in the default window.
//
// The label is its own assertion, and it is not decoration: a sweep that read the window it was
// given and reported it as origin/main..HEAD would be telling whoever reads the log that it read
// something else.
func TestSecretsReadsTheWindowItIsGiven(t *testing.T) {
	tests := []struct {
		name string
		// base is what the case passes as WINDOW_BASE. The empty string passes nothing, which is
		// the default path and the one criterion 1 is about.
		base string
		// pass is whether WINDOW_BASE is written on the command line at all, so that a case can
		// pass it empty -- the shape a trigger with no commit range in its payload hands over.
		pass       bool
		wantRed    bool
		wantSays   []string
		wantSilent []string
	}{
		{
			name: "no override reads the default window",
		},
		{
			name: "a base two commits back",
			base: "HEAD~2",
			pass: true,
			// The default window holds three commits here, so a target that ignored the override
			// would print 3 against this case's 2.
			wantSilent: []string{"origin/main..HEAD"},
		},
		{
			name: "a base at the tip",
			base: "HEAD",
			pass: true,
			// An empty range whose base resolves stays green: locally "there is nothing to push" is
			// a legitimate answer, and it is the refusal above that separates it from "I could not
			// tell".
			wantSilent: []string{"origin/main..HEAD"},
		},
		{
			name:       "a base that does not resolve",
			base:       "refs/remotes/origin/nope",
			pass:       true,
			wantRed:    true,
			wantSays:   []string{"the window could not be determined", "'refs/remotes/origin/nope'"},
			wantSilent: []string{"reading the"},
		},
		{
			// What a force-push to main hands over: github.event.before names a commit the remote
			// no longer has. Forty zeros is also what a branch's first push carries.
			name:       "a base of forty zeros",
			base:       "0000000000000000000000000000000000000000",
			pass:       true,
			wantRed:    true,
			wantSays:   []string{"the window could not be determined"},
			wantSilent: []string{"reading the"},
		},
		{
			// An empty value is the third way a payload gives no window, and it has to refuse for
			// the same reason rather than fall back to the default: a fallback would be the target
			// deciding to sweep something nobody asked for.
			name:       "an empty base",
			base:       "",
			pass:       true,
			wantRed:    true,
			wantSays:   []string{"the window could not be determined"},
			wantSilent: []string{"reading the"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newSecretsRepo(t)
			for _, name := range []string{"one.go", "two.go", "three.go"} {
				commitFile(t, repo, name, "package ordinary\n", "add "+name)
			}

			var vars []string
			if tt.pass {
				vars = append(vars, "WINDOW_BASE="+tt.base)
			}
			code, output := runSecrets(t, repo, vars...)

			if red := code != 0; red != tt.wantRed {
				t.Fatalf("the sweep refused = %v (exit %d), want refused = %v\noutput = %s",
					red, code, tt.wantRed, output)
			}
			if !tt.wantRed {
				base := tt.base
				if !tt.pass {
					base = "refs/remotes/origin/main"
				}
				count := strings.TrimSpace(gitInScratch(t, repo, "rev-list", "--count", base+"..HEAD"))
				want := fmt.Sprintf("reading the %s commit(s) in %s..HEAD",
					count, strings.TrimPrefix(base, "refs/remotes/"))
				if !strings.Contains(output, want) {
					t.Errorf("the sweep does not report %q\noutput = %s", want, output)
				}
			}
			for _, want := range tt.wantSays {
				if !strings.Contains(output, want) {
					t.Errorf("the output does not say %q\noutput = %s", want, output)
				}
			}
			for _, unwanted := range tt.wantSilent {
				if strings.Contains(output, unwanted) {
					t.Errorf("the output says %q, which is not the window this case gave"+
						"\noutput = %s", unwanted, output)
				}
			}
		})
	}
}

// TestSecretsSweepsTheCommitsTheWindowNamesAndNotOnlyTheLabel is the other half of criterion 2: the
// count and the label are what the target says, and this is what it does. A secret that sits in a
// commit the given window excludes is outside what this run is answering about, and one inside it is
// refused -- the same file, the same secret, two bases.
//
// Without this, a target that printed the window it was given and swept origin/main..HEAD anyway
// would pass every case above.
func TestSecretsSweepsTheCommitsTheWindowNamesAndNotOnlyTheLabel(t *testing.T) {
	repo := newSecretsRepo(t)
	leaked := commitFile(t, repo, "leak.go", secretBearingFile(t), "add a credential")
	if err := os.Remove(filepath.Join(repo, "leak.go")); err != nil {
		t.Fatalf("remove the file: %v", err)
	}
	gitInScratch(t, repo, "add", "-A")
	gitInScratch(t, repo, "commit", "-q", "-m", "take it back out")
	after := strings.TrimSpace(gitInScratch(t, repo, "rev-parse", "HEAD"))

	t.Run("a window that holds the commit", func(t *testing.T) {
		code, output := runSecrets(t, repo, "WINDOW_BASE="+strings.TrimSpace(
			gitInScratch(t, repo, "rev-parse", "HEAD~2")))

		if code == 0 {
			t.Fatalf("a secret inside the window went unnoticed\noutput = %s", output)
		}
		if !strings.Contains(output, leaked) {
			t.Errorf("the refusal does not name commit %s, the one that added it\noutput = %s", leaked, output)
		}
	})

	t.Run("a window that starts after it", func(t *testing.T) {
		code, output := runSecrets(t, repo, "WINDOW_BASE="+after)

		if code != 0 {
			t.Fatalf("the sweep refused over a window that holds no commit at all (exit %d)\noutput = %s",
				code, output)
		}
		if !strings.Contains(output, "reading the 0 commit(s)") {
			t.Errorf("the sweep does not say it read nothing\noutput = %s", output)
		}
	})
}
