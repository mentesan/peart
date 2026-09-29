// SPDX-License-Identifier: AGPL-3.0-only

package makefile

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// runCheckLog runs `make check-log` from the repository root with the command and log directory it
// is given, and returns the verdict line, the exit code, and everything make printed.
//
// MAKEFLAGS and MAKELEVEL are dropped from the environment: when this test itself runs under
// `make check` or `make check-log`, the outer make's variables would otherwise reach the inner one.
func runCheckLog(t *testing.T, command, logDir string) (verdict string, code int, output string) {
	t.Helper()
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not on PATH")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	// G204: command and logDir come from this file's own literals and t.TempDir, never from outside.
	// CHECK_LOG_ALLOW_DIRTY: these cases are about the verdict, and they run against this repository,
	// whose tree is dirty whenever someone is working in it. The refusal itself has its own cases below,
	// in a scratch repository where the state is the test's to choose.
	cmd := exec.Command("make", "--no-print-directory", "check-log", //nolint:gosec // G204, see above
		"CHECK_LOG_CMD="+command, "CHECK_LOG_DIR="+logDir, "CHECK_LOG_ALLOW_DIRTY=1")
	cmd.Dir = root
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "MAKEFLAGS=") && !strings.HasPrefix(kv, "MAKELEVEL=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	default:
		t.Fatalf("run make check-log: %v", err)
	}
	output = string(out)
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "check-log: PASS") || strings.HasPrefix(line, "check-log: FAIL") {
			verdict = line
		}
	}
	return verdict, code, output
}

var verdictLogPath = regexp.MustCompile(`log=(\S+)`)

// TestCheckLogVerdict is task LOCAL-FULL-SUITE-ROUTINE's guard on what check-log promises: one line
// that says whether the run passed, with its exit code, where the log is, and -- on failure -- which
// tests failed, taken from `--- FAIL:` lines, sorted and without repeats. A verdict that could only
// ever say PASS is the check that knows how to pass and nothing else, so the failing rows matter more
// than the passing one.
//
// The command is a stand-in printing what `go test` prints, so the verdict logic is exercised in
// milliseconds; the real gate is the same recipe with CHECK_LOG_CMD left at its default.
func TestCheckLogVerdict(t *testing.T) {
	tests := []struct {
		name         string
		command      string
		wantCode     int
		wantPrefix   string
		wantFailed   string
		wantNoFailed bool
	}{
		{
			name:       "passing run",
			command:    "echo all good",
			wantCode:   0,
			wantPrefix: "check-log: PASS exit=0 ",
		},
		{
			name: "failing tests are named, sorted and unique, subtests included",
			command: `printf -- '--- FAIL: TestZeta (0.10s)\n    --- FAIL: TestAlpha/case (0.00s)\n` +
				`--- FAIL: TestZeta (0.20s)\nok  \tother\n'; exit 1`,
			wantCode:   1,
			wantPrefix: "check-log: FAIL exit=1 ",
			wantFailed: "failed: TestAlpha/case TestZeta",
		},
		{
			name:         "a failure with no test line says so instead of naming nothing",
			command:      "echo build broke; exit 1",
			wantCode:     1,
			wantPrefix:   "check-log: FAIL exit=1 ",
			wantNoFailed: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logDir := t.TempDir()
			verdict, code, output := runCheckLog(t, tt.command, logDir)

			// The verdict carries the command's own exit code; make itself reports any failed recipe as 2,
			// so the process is only compared as zero against non-zero.
			if (code == 0) != (tt.wantCode == 0) {
				t.Fatalf("exit code %d, want %d\n%s", code, tt.wantCode, output)
			}
			if !strings.HasPrefix(verdict, tt.wantPrefix) {
				t.Fatalf("verdict %q, want it to start with %q\n%s", verdict, tt.wantPrefix, output)
			}
			if tt.wantFailed != "" && !strings.HasSuffix(verdict, tt.wantFailed) {
				t.Errorf("verdict %q, want it to end with %q", verdict, tt.wantFailed)
			}
			if tt.wantNoFailed && !strings.Contains(verdict, "no --- FAIL line") {
				t.Errorf("verdict %q, want it to say no test line was found", verdict)
			}

			m := verdictLogPath.FindStringSubmatch(verdict)
			if m == nil {
				t.Fatalf("verdict %q names no log", verdict)
			}
			logText, err := os.ReadFile(m[1])
			if err != nil {
				t.Fatalf("read the log the verdict names: %v", err)
			}
			if resolved, _ := filepath.EvalSymlinks(logDir); !strings.HasPrefix(m[1], resolved+"/") {
				t.Errorf("log %s, want it inside CHECK_LOG_DIR %s", m[1], resolved)
			}
			if !regexp.MustCompile(`(?m)^wall-time-seconds: \d+$`).Match(logText) {
				t.Errorf("log has no wall-time-seconds line:\n%s", logText)
			}
		})
	}
}

// TestCheckLogRefusesAVersionedLogDirectory covers what the guard is actually for: a log git would
// track shows up in `git status` and is one `git add -A` from a commit. The directory is reached
// through a symlink, so a check comparing the path as written would let it through.
func TestCheckLogRefusesAVersionedLogDirectory(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	link := filepath.Join(t.TempDir(), "looks-outside")
	if err := os.Symlink(root, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	before, err := filepath.Glob(filepath.Join(root, "*.log"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}

	verdict, code, output := runCheckLog(t, "echo should not run", link)

	if code == 0 {
		t.Fatalf("check-log accepted a log directory inside the repository\n%s", output)
	}
	if !strings.Contains(output, "is versioned") {
		t.Errorf("output does not say why it refused:\n%s", output)
	}
	if verdict != "" || strings.Contains(output, "should not run") {
		t.Errorf("the command ran although the log directory was refused:\n%s", output)
	}
	after, err := filepath.Glob(filepath.Join(root, "*.log"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(after) != len(before) {
		t.Errorf("log files at the repository root went from %v to %v", before, after)
	}
}

// TestCheckLogAcceptsAnIgnoredDirectoryInsideTheRepository is the other half of asking git instead of
// comparing paths (task CHECK-LOG-DIR-ALLOWS-IGNORED-PATHS): a directory the repository ignores cannot
// reach a commit, and putting the run's log there is what lets whoever reviews the run read it without
// anyone transcribing names into a chat.
func TestCheckLogAcceptsAnIgnoredDirectoryInsideTheRepository(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	// bin/ is ignored (.gitignore); the name is this test's own so nothing else collides with it.
	dir := filepath.Join(root, "bin", "check-log-ignored-dir-test")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	// G204: dir is this file's own literal path under the repository root, never outside input.
	ignored := exec.Command("git", "check-ignore", "-q", dir) //nolint:gosec // G204, see above
	ignored.Dir = root
	if err := ignored.Run(); err != nil {
		t.Skipf("%s is not ignored by this repository, so this case would prove nothing: %v", dir, err)
	}

	verdict, code, output := runCheckLog(t, "echo all good", dir)

	if code != 0 {
		t.Fatalf("check-log refused an ignored directory inside the repository (exit %d)\n%s", code, output)
	}
	if !strings.HasPrefix(verdict, "check-log: PASS exit=0 ") {
		t.Fatalf("verdict %q, want a passing run\n%s", verdict, output)
	}
	m := verdictLogPath.FindStringSubmatch(verdict)
	if m == nil {
		t.Fatalf("verdict %q names no log", verdict)
	}
	if _, err := os.Stat(m[1]); err != nil {
		t.Errorf("the log the verdict names is not there: %v", err)
	}
}

// newScratchRepo is a git repository of its own, with one commit, for the cases about what the tree
// was doing during a run: dirtying this repository, or committing into it, to watch check-log react
// is not something a test may do.
func newScratchRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "check-log-test@example.invalid"},
		{"config", "user.name", "check-log test"},
	} {
		gitInScratch(t, dir, args...)
	}
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatalf("write the scratch file: %v", err)
	}
	gitInScratch(t, dir, "add", "-A")
	gitInScratch(t, dir, "commit", "-qm", "first")
	return dir
}

func gitInScratch(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...) //nolint:gosec // G204: args are this file's own literals.
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in the scratch repository: %v\n%s", args, err, out)
	}
	return string(out)
}

// runCheckLogInScratch runs this repository's own check-log target with a scratch repository as the
// working directory, so the tree it measures is the one the test controls.
func runCheckLogInScratch(t *testing.T, repo string, vars ...string) (verdict string, code int, output string) {
	t.Helper()
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not on PATH")
	}
	makefile, err := filepath.Abs(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatalf("resolve the Makefile: %v", err)
	}
	args := append([]string{"--no-print-directory", "-f", makefile, "check-log"}, vars...)
	cmd := exec.Command("make", args...) //nolint:gosec // G204: args are literals and temp paths.
	cmd.Dir = repo
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "MAKEFLAGS=") && !strings.HasPrefix(kv, "MAKELEVEL=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	default:
		t.Fatalf("run make check-log: %v", err)
	}
	output = string(out)
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "check-log: PASS") || strings.HasPrefix(line, "check-log: FAIL") {
			verdict = line
		}
	}
	return verdict, code, output
}

// TestCheckLogRefusesADirtyTree is task CHECK-LOG-MEASURES-ONE-TREE's first half: twenty minutes spent
// measuring a tree that no commit describes buys nothing, so an uncommitted change stops the run
// before anything is compiled -- proven here by there being no log at all, not merely by the exit code.
func TestCheckLogRefusesADirtyTree(t *testing.T) {
	repo := newScratchRepo(t)
	logDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("two\n"), 0o600); err != nil {
		t.Fatalf("dirty the scratch tree: %v", err)
	}

	verdict, code, output := runCheckLogInScratch(t, repo, "CHECK_LOG_CMD=echo should not run",
		"CHECK_LOG_DIR="+logDir)

	if code == 0 {
		t.Fatalf("check-log ran on a dirty tree\n%s", output)
	}
	if !strings.Contains(output, "the working tree is dirty") {
		t.Errorf("the refusal does not say why:\n%s", output)
	}
	if !strings.Contains(output, "file.txt") {
		t.Errorf("the refusal does not name what is uncommitted:\n%s", output)
	}
	if verdict != "" || strings.Contains(output, "should not run") {
		t.Errorf("the run happened anyway:\n%s", output)
	}
	entries, err := os.ReadDir(logDir)
	if err != nil {
		t.Fatalf("read the log directory: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("%d log(s) written for a run that was refused, want none", len(entries))
	}
}

// TestCheckLogMeasuresADirtyTreeWhenAllowed is the escape, and what it costs: measuring uncommitted
// work is legitimate, and whoever reads the one line afterwards has to know that is what happened.
func TestCheckLogMeasuresADirtyTreeWhenAllowed(t *testing.T) {
	repo := newScratchRepo(t)
	logDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("two\n"), 0o600); err != nil {
		t.Fatalf("dirty the scratch tree: %v", err)
	}

	verdict, code, output := runCheckLogInScratch(t, repo, "CHECK_LOG_CMD=echo all good",
		"CHECK_LOG_DIR="+logDir, "CHECK_LOG_ALLOW_DIRTY=1")

	if code != 0 {
		t.Fatalf("check-log refused a dirty tree although it was allowed (exit %d)\n%s", code, output)
	}
	if !strings.Contains(verdict, "DIRTY-TREE") {
		t.Errorf("verdict %q, want it to mark the tree as dirty", verdict)
	}
}

// TestCheckLogVerdictNamesTheCommit covers what makes a green readable a week later: which commit it
// was measured on.
func TestCheckLogVerdictNamesTheCommit(t *testing.T) {
	repo := newScratchRepo(t)
	logDir := t.TempDir()
	head := strings.TrimSpace(gitInScratch(t, repo, "rev-parse", "--short", "HEAD"))

	verdict, code, output := runCheckLogInScratch(t, repo, "CHECK_LOG_CMD=echo all good",
		"CHECK_LOG_DIR="+logDir)

	if code != 0 {
		t.Fatalf("check-log failed on a clean tree (exit %d)\n%s", code, output)
	}
	if !strings.Contains(verdict, "commit="+head) {
		t.Errorf("verdict %q, want it to name the commit measured (%s)", verdict, head)
	}
	if strings.Contains(verdict, "DIRTY-TREE") {
		t.Errorf("verdict %q marks a clean tree as dirty", verdict)
	}
}

// TestCheckLogFailsWhenTheTreeChangesDuringTheRun is what happened on 17/09/2026: a run started on one
// tree, a commit landed thirteen minutes in, and the result named five failing tests that belong to no
// commit. Each `go test` invocation compiles the embedded front-end as it is on disk at that moment,
// so a run spanning a commit is two measurements mixed together.
//
// The run is held open by a command that waits for a file, so the commit lands squarely inside it
// rather than by timing luck; the handshake files live outside the repository, since creating them
// inside it would be a tree change of its own.
func TestCheckLogFailsWhenTheTreeChangesDuringTheRun(t *testing.T) {
	repo := newScratchRepo(t)
	logDir := t.TempDir()
	sync := t.TempDir()
	started := filepath.Join(sync, "started")
	release := filepath.Join(sync, "release")

	done := make(chan struct{})
	go func() {
		defer close(done)
		deadline := time.Now().Add(30 * time.Second)
		for {
			if _, err := os.Stat(started); err == nil {
				break
			}
			if time.Now().After(deadline) {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		gitInScratch(t, repo, "commit", "-q", "--allow-empty", "-m", "landed mid-run")
		if err := os.WriteFile(release, nil, 0o600); err != nil {
			t.Errorf("release the run: %v", err)
		}
	}()

	command := fmt.Sprintf("sh -c 'touch %s; while [ ! -f %s ]; do sleep 0.05; done'", started, release)
	verdict, code, output := runCheckLogInScratch(t, repo, "CHECK_LOG_CMD="+command,
		"CHECK_LOG_DIR="+logDir)
	<-done

	if code == 0 {
		t.Fatalf("check-log reported success for a run that spanned a commit\n%s", output)
	}
	if !strings.Contains(verdict, "MEASURED-TWO-TREES") {
		t.Errorf("verdict %q, want it to say the tree changed under the run", verdict)
	}
	if !strings.Contains(verdict, "HEAD went from") {
		t.Errorf("verdict %q, want it to name what moved", verdict)
	}
}

// TestCheckLogAsksForATimePerTest is task GATE-RUN-SHOWS-ITS-TIMES' first half: every recent red of
// the browser suite was a clock, and a log carrying times only for what failed cannot say whether the
// tail is near the ceiling or only the failures are. The gate run asks `go test` for a line per test.
//
// Two readings, because they fail for different reasons: the target's own command has to carry the
// verbosity (a log full of PASS lines proves nothing if it came from a command the test wrote itself),
// and a run's log has to end up with those lines in it.
func TestCheckLogAsksForATimePerTest(t *testing.T) {
	makefile := readMakefile(t)
	if !strings.Contains(makefile, "CHECK_LOG_CMD ?= $(MAKE) --no-print-directory check TEST_VERBOSE=-v") {
		t.Error("check-log's own default command does not ask for a time per test")
	}
	if !strings.Contains(makefile, "$(GO) test -race $(TEST_VERBOSE)") ||
		!strings.Contains(makefile, "$(GO) test -race -p 1 $(TEST_VERBOSE)") {
		t.Error("the test target does not take the verbosity the gate run passes it")
	}
	// Empty by default, so the shared target stays quiet for whoever runs it in a terminal.
	if !strings.Contains(makefile, "\nTEST_VERBOSE ?=\n") {
		t.Error("TEST_VERBOSE is not empty by default: running the suite outside the gate would be verbose")
	}

	logDir := t.TempDir()
	_, code, output := runCheckLog(t, "go test -v ./internal/domain/", logDir)
	if code != 0 {
		t.Fatalf("the sample run failed (exit %d)\n%s", code, output)
	}
	passLines := 0
	for _, line := range strings.Split(readOnlyLog(t, logDir), "\n") {
		if strings.HasPrefix(line, "--- PASS: ") {
			passLines++
		}
	}
	if passLines == 0 {
		t.Error("the log carries no duration for a test that passed, which is the whole series this task " +
			"exists to start")
	}
}

// TestCheckLogVerdictNamesTheSlowest is the other half: the series that matters is the tail, and it
// has to be readable without opening a log of megabytes. Ordered slowest first, since the question is
// always what is closest to the ceiling.
func TestCheckLogVerdictNamesTheSlowest(t *testing.T) {
	logDir := t.TempDir()
	// Out of order on purpose, and with a fast test between the slow ones, so a verdict that merely
	// echoed the log's own order would be caught.
	command := `printf -- '--- PASS: TestQuick (0.20s)\n--- PASS: TestSlow (41.00s)\n` +
		`--- PASS: TestMiddle (12.50s)\n--- FAIL: TestSlowest (58.30s)\n--- PASS: TestFourth (9.00s)\n` +
		`--- PASS: TestFifth (3.00s)\n'`

	verdict, _, output := runCheckLog(t, command, logDir)
	if verdict == "" {
		t.Fatalf("no verdict\n%s", output)
	}
	_, slowest, found := strings.Cut(verdict, " slowest: ")
	if !found {
		t.Fatalf("verdict %q names no slowest tests", verdict)
	}
	want := "TestSlowest 58.30s, TestSlow 41.00s, TestMiddle 12.50s, TestFourth 9.00s, TestFifth 3.00s"
	if slowest != want {
		t.Errorf("verdict lists\n  %s\nwant\n  %s", slowest, want)
	}
}

// readOnlyLog returns the contents of the single log the run wrote into dir.
func readOnlyLog(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read the log directory: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("%d files in the log directory, want the one log the run wrote", len(entries))
	}
	raw, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil {
		t.Fatalf("read the log: %v", err)
	}
	return string(raw)
}

// readMakefile returns this repository's own Makefile, the way TestCheckFastMirrorsCheckExceptBrowserSuite
// already reads it: what the gate runs is written there, and a claim about it is checked against it.
func readMakefile(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("../..", "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	return string(raw)
}
