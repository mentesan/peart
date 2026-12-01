// SPDX-License-Identifier: AGPL-3.0-only

package makefile

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// signOffTrailer and signOffOther are the two certifications the cases below combine. Two different
// lines are the case the guard must keep accepting, so the second name exists only to be different
// from the first.
const (
	signOffTrailer = "Signed-off-by: Fabio Almeida <mentesan@gmail.com>"
	signOffOther   = "Signed-off-by: Outra Pessoa <outra@exemplo.invalid>"
)

// newSignOffRepo is a git repository whose history this test writes, with refs/remotes/origin/main
// pointing at its first commit, so the window the guard reads is the commits the case asked for.
//
// A repository of its own and not this one: the guard's subject is the message of a commit, and the
// only way to plant a doubled trailer in this repository would be to rewrite its history.
func newSignOffRepo(t *testing.T, messages ...string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "sign-off-test@example.invalid"},
		{"config", "user.name", "sign-off test"},
		{"commit", "-q", "--allow-empty", "-m", "base\n\n" + signOffTrailer},
	} {
		gitInScratch(t, dir, args...)
	}
	gitInScratch(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	for _, message := range messages {
		gitInScratch(t, dir, "commit", "-q", "--allow-empty", "-m", message)
	}
	return dir
}

// runSignOffGuard runs this repository's own sign-off-guard against repo, which is the working
// directory the guard's git commands then read. Any vars are make variable assignments, which is
// where a case says what it wants the guard to see: WINDOW_BASE is cut out of the inherited
// environment, so a case that passed it any other way would be measuring the shell that started the
// test.
func runSignOffGuard(t *testing.T, repo string, vars ...string) (code int, output string) {
	t.Helper()
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not on PATH")
	}
	makefile, err := filepath.Abs(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatalf("resolve the Makefile: %v", err)
	}
	args := append([]string{"--no-print-directory", "-f", makefile, "sign-off-guard"}, vars...)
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
		t.Fatalf("run make sign-off-guard: %v", err)
	}
	return code, string(out)
}

// TestSignOffGuardRefusesTheSameTrailerTwice is task THE-TRAILER-IS-WRITTEN-ONCE.
//
// The table is the whole point: the refusal of a repeated line and the acceptance of two different
// ones are one decision, and a case list holding only the first would be satisfied by a guard that
// counts trailers, which is the mutation this task names. Five commits of this history carry the
// same line twice; a commit written by two people carries two lines and certifies twice.
//
// The guard is run as the real target against a repository each case builds, because the defect
// lives in a commit message and planting one here would mean rewriting this repository's history.
func TestSignOffGuardRefusesTheSameTrailerTwice(t *testing.T) {
	tests := []struct {
		name     string
		messages []string
		// wantRed is whether the guard refuses, and not the exit status: a failed recipe makes make
		// itself exit 2 whatever the recipe exited with, so the number would be make's answer and
		// not this guard's.
		wantRed bool
		// wantSays is asserted on the output, and wantSilent must not appear in it.
		wantSays   []string
		wantSilent []string
	}{
		{
			name:     "the same trailer twice",
			messages: []string{"doubled\n\n" + signOffTrailer + "\n" + signOffTrailer},
			wantRed:  true,
			wantSays: []string{"carrying the same Signed-off-by twice", "written twice:",
				"mentesan@gmail.com", "Two DIFFERENT Signed-off-by lines pass"},
			wantSilent: []string{"no Signed-off-by trailer"},
		},
		{
			name:       "two different trailers",
			messages:   []string{"four hands\n\n" + signOffTrailer + "\n" + signOffOther},
			wantRed:    false,
			wantSays:   []string{"every one carrying Signed-off-by"},
			wantSilent: []string{"twice", "no Signed-off-by trailer"},
		},
		{
			name:       "one trailer",
			messages:   []string{"ordinary\n\n" + signOffTrailer},
			wantRed:    false,
			wantSays:   []string{"1 commit(s) in origin/main..HEAD"},
			wantSilent: []string{"twice"},
		},
		{
			name:       "no trailer at all",
			messages:   []string{"unsigned"},
			wantRed:    true,
			wantSays:   []string{"no Signed-off-by trailer", "git commit -s"},
			wantSilent: []string{"twice"},
		},
		{
			// Normalisation, which is why the comparison is not byte for byte: one certification
			// written twice is one certification however the second copy is spaced or cased.
			name: "the same trailer twice, spaced and cased differently",
			messages: []string{"doubled loosely\n\n" + signOffTrailer + "\n" +
				"signed-off-by:  Fabio Almeida  <mentesan@gmail.com>  "},
			wantRed:  true,
			wantSays: []string{"carrying the same Signed-off-by twice", "written twice:"},
		},
		{
			// The old half and the new one answer about different commits in one window, and the
			// first found must not swallow the second: before the refusal was a flag, the missing
			// block exited before the repeated block was ever printed.
			name:     "one commit missing it and another repeating it",
			messages: []string{"unsigned", "doubled\n\n" + signOffTrailer + "\n" + signOffTrailer},
			wantRed:  true,
			wantSays: []string{"no Signed-off-by trailer", "carrying the same Signed-off-by twice"},
		},
		{
			name:       "an empty window",
			messages:   nil,
			wantRed:    false,
			wantSays:   []string{"0 commit(s) in origin/main..HEAD"},
			wantSilent: []string{"twice", "no Signed-off-by trailer"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newSignOffRepo(t, tt.messages...)

			code, output := runSignOffGuard(t, repo)

			if red := code != 0; red != tt.wantRed {
				t.Errorf("the guard refused = %v (exit %d), want refused = %v\noutput = %s",
					red, code, tt.wantRed, output)
			}
			for _, want := range tt.wantSays {
				if !strings.Contains(output, want) {
					t.Errorf("the output does not say %q\noutput = %s", want, output)
				}
			}
			for _, unwanted := range tt.wantSilent {
				if strings.Contains(output, unwanted) {
					t.Errorf("the output says %q, which this case is not about\noutput = %s", unwanted, output)
				}
			}
		})
	}
}

// TestSignOffGuardNamesTheCommitItRefuses is the other half of criterion 1: a refusal that does not
// say which commit to amend sends whoever reads it looking through the window by hand.
func TestSignOffGuardNamesTheCommitItRefuses(t *testing.T) {
	repo := newSignOffRepo(t,
		"clean\n\n"+signOffTrailer,
		"doubled\n\n"+signOffTrailer+"\n"+signOffTrailer,
	)
	doubled := strings.TrimSpace(gitInScratch(t, repo, "rev-parse", "--short", "HEAD"))
	clean := strings.TrimSpace(gitInScratch(t, repo, "rev-parse", "--short", "HEAD~1"))

	code, output := runSignOffGuard(t, repo)

	if code == 0 {
		t.Fatalf("the guard accepted a commit carrying the same trailer twice\noutput = %s", output)
	}
	if !strings.Contains(output, doubled) {
		t.Errorf("the refusal does not name %s, the commit to amend\noutput = %s", doubled, output)
	}
	if strings.Contains(output, clean) {
		t.Errorf("the refusal names %s, which carries one trailer\noutput = %s", clean, output)
	}
}

// TestSignOffGuardStillRefusesAWindowThatDoesNotResolve is criterion 4, kept here because the new
// half must not have moved the refusal that comes before any commit is read. Without
// refs/remotes/origin/main the range is empty, and reporting an empty range as clean would be
// announcing a measurement that never happened.
func TestSignOffGuardStillRefusesAWindowThatDoesNotResolve(t *testing.T) {
	repo := newSignOffRepo(t, "ordinary\n\n"+signOffTrailer)
	gitInScratch(t, repo, "update-ref", "-d", "refs/remotes/origin/main")
	if _, err := os.Stat(filepath.Join(repo, ".git", "refs", "remotes", "origin", "main")); !os.IsNotExist(err) {
		t.Fatalf("refs/remotes/origin/main is still there, so this case would prove nothing: %v", err)
	}

	code, output := runSignOffGuard(t, repo)

	if code == 0 {
		t.Fatalf("the guard passed with no window to measure\noutput = %s", output)
	}
	if !strings.Contains(output, "the window could not be determined") {
		t.Errorf("the refusal does not say the window is the problem\noutput = %s", output)
	}
	if strings.Contains(output, "every one carrying Signed-off-by") {
		t.Errorf("the guard reported on commits it never read\noutput = %s", output)
	}
}

// TestSignOffGuardMeasuresTheWindowItIsGiven is criteria 2 and 3 of task
// THE-SWEEP-READS-THE-COMMITS-THE-PUSH-BRINGS, for the guard that reads the same window as the
// secret sweep.
//
// What the cases turn on is the verdict and not the printed count, which is the one arrangement a
// guard that relabelled its output without changing what it read could not satisfy: the window holds
// an unsigned commit or it does not, and the base is what decides. The count is read back out of the
// repository rather than written here, for the reason the secret sweep's own cases give.
func TestSignOffGuardMeasuresTheWindowItIsGiven(t *testing.T) {
	tests := []struct {
		name string
		// base is what the case passes as WINDOW_BASE, and pass says whether it is written on the
		// command line at all, so that an empty value is a case of its own.
		base       string
		pass       bool
		wantRed    bool
		wantSays   []string
		wantSilent []string
	}{
		{
			// The default window holds the unsigned commit, which is what the guard has always
			// answered, and it is here so that the two overrides below are measured against a base
			// that refuses.
			name:     "no override reads the default window",
			wantRed:  true,
			wantSays: []string{"no Signed-off-by trailer"},
		},
		{
			name:       "a base that starts after the unsigned commit",
			base:       "HEAD~1",
			pass:       true,
			wantSilent: []string{"no Signed-off-by trailer", "origin/main..HEAD"},
		},
		{
			name:     "a base that holds it",
			base:     "HEAD~3",
			pass:     true,
			wantRed:  true,
			wantSays: []string{"no Signed-off-by trailer"},
			// The refusal names the window it read, and naming the default here would send whoever
			// reads the red to a range that is not the one measured.
			wantSilent: []string{"origin/main..HEAD"},
		},
		{
			name:       "a base that does not resolve",
			base:       "refs/remotes/origin/nope",
			pass:       true,
			wantRed:    true,
			wantSays:   []string{"the window could not be determined", "'refs/remotes/origin/nope'"},
			wantSilent: []string{"every one carrying Signed-off-by"},
		},
		{
			name:       "a base of forty zeros",
			base:       "0000000000000000000000000000000000000000",
			pass:       true,
			wantRed:    true,
			wantSays:   []string{"the window could not be determined"},
			wantSilent: []string{"every one carrying Signed-off-by"},
		},
		{
			name:       "an empty base",
			base:       "",
			pass:       true,
			wantRed:    true,
			wantSays:   []string{"the window could not be determined"},
			wantSilent: []string{"every one carrying Signed-off-by"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newSignOffRepo(t,
				"first\n\n"+signOffTrailer,
				"unsigned",
				"third\n\n"+signOffTrailer,
			)

			var vars []string
			if tt.pass {
				vars = append(vars, "WINDOW_BASE="+tt.base)
			}
			code, output := runSignOffGuard(t, repo, vars...)

			if red := code != 0; red != tt.wantRed {
				t.Fatalf("the guard refused = %v (exit %d), want refused = %v\noutput = %s",
					red, code, tt.wantRed, output)
			}
			if !tt.wantRed {
				base := tt.base
				if !tt.pass {
					base = "refs/remotes/origin/main"
				}
				count := strings.TrimSpace(gitInScratch(t, repo, "rev-list", "--count", "--no-merges",
					base+"..HEAD"))
				want := fmt.Sprintf("%s commit(s) in %s..HEAD", count, strings.TrimPrefix(base, "refs/remotes/"))
				if !strings.Contains(output, want) {
					t.Errorf("the guard does not report %q\noutput = %s", want, output)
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
