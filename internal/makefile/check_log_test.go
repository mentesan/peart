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
// The environment comes from makeEnv, which keeps out the outer make's own variables and everything
// in check-log's namespace, so what this target sees is what the arguments below say and nothing the
// shell running the test happens to export.
func runCheckLog(t *testing.T, command, logDir string, extra ...string) (verdict string, code int, output string) {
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
	args := append([]string{"--no-print-directory", "check-log",
		"CHECK_LOG_CMD=" + command, "CHECK_LOG_DIR=" + logDir, "CHECK_LOG_ALLOW_DIRTY=1"}, extra...)
	// extra carries further make variables, and exists for the two cases that have to drive
	// CHECK_LOG_RUN_PATTERN: one shows the anchor earning its place, the other reaches the
	// fail-loud path by making the recipe's own count come back zero.
	cmd := exec.Command("make", args...) //nolint:gosec // G204, see above
	cmd.Dir = root
	cmd.Env = makeEnv(checkLogEnv...)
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
			// Either form: these stand-ins run no go test at all, so since task
			// THE-GATE-CLOSES-ITS-LAST-FOUR-GAPS their logs carry the marked line rather than the bare
			// number. What this case is about is the log recording the time at all, which both forms do.
			if !anyWallLine.Match(logText) {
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

// expandedMakeVariable asks make what a recipe would see in name, by including this repository's own
// Makefile from a probe elsewhere and printing the expansion.
//
// Asked of make rather than read out of the file because `?=` means the answer depends on the
// environment as well as on the text, and what a case about a default needs is the value a run gets.
// The environment comes from makeEnv, so an exported CHECK_LOG_DIR in the shell running the tests
// cannot stand in for the default and make a red default look green.
func expandedMakeVariable(t *testing.T, name string) string {
	t.Helper()
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not on PATH")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	probe := filepath.Join(t.TempDir(), "probe.mk")
	body := fmt.Sprintf("include Makefile\ncheck-log-say-variable:\n\t@printf '%%s' \"$(%s)\"\n", name)
	if err := os.WriteFile(probe, []byte(body), 0o600); err != nil {
		t.Fatalf("write the probe makefile: %v", err)
	}
	// G204: probe is this test's own temporary path and name is a literal from the caller.
	cmd := exec.Command("make", "--no-print-directory", "-f", probe, //nolint:gosec // G204, see above
		"check-log-say-variable")
	cmd.Dir = root
	cmd.Env = makeEnv(checkLogEnv...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ask make for %s: %v\n%s", name, err, out)
	}
	return string(out)
}

// TestCheckLogDefaultsToTheDirectoryTheSeriesLivesIn is task THE-RUN-RECORD-LANDS-WHERE-IT-IS-READ.
//
// The series of wall times is what CLAUDE.md names as deciding whether the suite must shrink, and it
// is only a series while the records sit together. They did not: the default was
// $HOME/peart-check-runs, the directory read by whoever reviews a run is `Claude outputs/check-runs`,
// and the two agreed only for a shell that exported the variable. The window of 31/10 was fired
// without it, and its log landed where nobody looking at the other hundred and seventy-one would find
// it.
//
// What is asserted is the directory and not the spelling: the expansion is resolved against the
// repository root, so a default written relative, derived from CURDIR, or anchored any other way
// passes as long as it names that directory. A case comparing the literal string would turn a
// harmless change of form into a red.
//
// The second half is the coupling that makes the first half usable. The target refuses a log
// directory the repository versions, which is right, and it would refuse the default itself on the
// day `Claude outputs/` stops being ignored -- discovered by whoever fires the gate, at the start of
// the run they were about to leave the machine to. Asked here instead, where it is a red in the
// gate.
//
// What this case deliberately does not do is run the target with the default in play. That would
// write a timestamped record claiming a verdict into the real series, from `make check`, every time
// the gate runs; a stamped log for a run that was not the gate is the one thing this directory must
// not hold, which is the same reason the dry run is refused. The run with the default is measured by
// hand, once, in the task's report.
func TestCheckLogDefaultsToTheDirectoryTheSeriesLivesIn(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	want := filepath.Join(root, "Claude outputs", "check-runs")

	got := expandedMakeVariable(t, "CHECK_LOG_DIR")
	if got == "" {
		t.Fatal("CHECK_LOG_DIR expands to nothing, so a run would write its log into the current directory")
	}
	resolved := got
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(root, resolved)
	}
	if resolved != want {
		t.Errorf("CHECK_LOG_DIR defaults to %q, which resolves to %q, want %q: a run fired without the"+
			" variable set has to land in the directory the series is read from", got, resolved, want)
	}

	// G204: want is built from this test's own literals and the resolved repository root.
	ignored := exec.Command("git", "check-ignore", "-q", want) //nolint:gosec // G204, see above
	ignored.Dir = root
	if err := ignored.Run(); err != nil {
		t.Errorf("git does not ignore %s (%v), so the default log directory is one this target refuses:"+
			" the first run after that would stop before compiling anything", want, err)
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
	cmd.Env = makeEnv(checkLogEnv...)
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
	// Asked of the expanded command under TEST_VERBOSE=-v, one invocation at a time, and never of
	// the Makefile's own text: the property is that each invocation receives the verbosity, not that
	// the flag sits in a particular place among the others.
	for _, inv := range testTargetInvocations(t, "TEST_VERBOSE=-v") {
		if !carriesToken(inv.line, "-v") {
			t.Errorf("%s of the test target drops $(TEST_VERBOSE), so a gate run passing"+
				" TEST_VERBOSE=-v gets no per-test time out of it and the log carries durations only"+
				" for what failed. The command is:\n  %s", inv.label, inv.line)
		}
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

// recipeGoTestRuns counts the go test invocations the `test` target would run, the same way check-log
// counts them: by asking make to print the recipe without executing it.
//
// Asked rather than written down as 2, so these cases keep meaning what they mean if the target gains
// a third invocation. Writing the number here would turn a correct change to `test` into a failure of
// a test about the verdict, which is the coupling this whole task exists to avoid.
func recipeGoTestRuns(t *testing.T) int {
	t.Helper()
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not on PATH")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	cmd := exec.Command("make", "--no-print-directory", "-n", "test")
	cmd.Dir = root
	cmd.Env = makeEnv(checkLogEnv...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("make -n test: %v", err)
	}
	runs := regexp.MustCompile(`go test .*-coverprofile=`).FindAllString(string(out), -1)
	if len(runs) < 2 {
		t.Fatalf("the test target shows %d go test run(s); these cases need at least two, because what"+
			" they are about is one of them not being reached", len(runs))
	}
	return len(runs)
}

// standInEmitting builds a CHECK_LOG_CMD printing runs echoed go test commands, each followed by a
// package result, so the log has the shape a real gate run leaves behind.
//
// packageName is what the result lines name, and no case asserts anything about it: it is a parameter
// precisely so one case can hand in a package that does not exist and show the verdict unchanged.
func standInEmitting(runs int, packageName string, exitCode int) string {
	var b strings.Builder
	b.WriteString("printf -- '")
	for i := 0; i < runs; i++ {
		fmt.Fprintf(&b, `go test -race -v -timeout 30m -coverprofile=coverage%d.out \\\n`, i)
		fmt.Fprintf(&b, "\t\tsome/packages\\n")
		fmt.Fprintf(&b, "ok  \\t%s%d\\t1.0s\\n", packageName, i)
	}
	b.WriteString("'")
	if exitCode != 0 {
		fmt.Fprintf(&b, "; exit %d", exitCode)
	}
	return b.String()
}

// plainWallLine is the bare number a complete run leaves, which is what a series grepped from the
// logs collects; anyWallLine accepts that or the marked form a run that did not reach the suite
// leaves, for the cases that only care that the time was recorded.
var plainWallLine = regexp.MustCompile(`(?m)^wall-time-seconds: \d+$`)
var anyWallLine = regexp.MustCompile(`(?m)^wall-time-seconds: (?:\d+|partial \d+ \([^)]*\))$`)
var wallSeconds = regexp.MustCompile(`wall=\d+s`)

// logOf reads the log the verdict names.
func logOf(t *testing.T, verdict string) string {
	t.Helper()
	m := verdictLogPath.FindStringSubmatch(verdict)
	if m == nil {
		t.Fatalf("verdict %q names no log", verdict)
	}
	data, err := os.ReadFile(m[1])
	if err != nil {
		t.Fatalf("read the log the verdict names: %v", err)
	}
	return string(data)
}

// TestCheckLogSaysWhenTheSuiteWasNotReached is criterion 1 of task THE-VERDICT-SAYS-WHAT-DID-NOT-RUN.
//
// The run of 2026-10-01 at 20:35 failed inside the first of the test target's two go test
// invocations, so make abandoned the recipe and the browser suite never ran. The verdict said
// `wall=426s` next to four PASS lines and nothing at all about the suite, which is how a run that
// cost a quarter of the time came to look like a whole one.
func TestCheckLogSaysWhenTheSuiteWasNotReached(t *testing.T) {
	wanted := recipeGoTestRuns(t)
	logDir := t.TempDir()
	verdict, code, output := runCheckLog(t, standInEmitting(wanted-1, "github.com/x/pkg", 2), logDir)

	if code == 0 {
		t.Fatalf("exit code 0, want non-zero\n%s", output)
	}
	want := fmt.Sprintf("SUITE-NOT-REACHED: %d/%d go test runs produced results", wanted-1, wanted)
	if !strings.Contains(verdict, want) {
		t.Errorf("verdict %q, want it to contain %q", verdict, want)
	}
	// The seconds leave the wall= field, and not merely gain a warning beside them: the series of
	// wall times is assembled by grep, and a marked number is still a number grep collects.
	if !strings.Contains(verdict, "wall=partial") {
		t.Errorf("verdict %q, want wall=partial", verdict)
	}
	if m := wallSeconds.FindString(verdict); m != "" {
		t.Errorf("verdict %q still carries %q, so this run's time enters the series as if comparable", verdict, m)
	}

	logText := logOf(t, verdict)
	if m := plainWallLine.FindString(logText); m != "" {
		t.Errorf("the log carries %q, so a series grepped from the logs collects this run too", m)
	}
	if !strings.Contains(logText, fmt.Sprintf("go-test-runs: %d/%d", wanted-1, wanted)) {
		t.Errorf("the log does not record how many runs were reached:\n%s", logText)
	}
}

// TestCheckLogVerdictOnACompleteRunSaysSoWithoutWarning is criterion 2: a run that reached every
// invocation still reads as it did, with the count stated and no warning term.
//
// The count is stated on this path too, and not only on the bad one, because contract 1 asks the
// verdict to say what produced results on every path: a reader who has to know that absence means
// success is reading a verdict that says nothing.
func TestCheckLogVerdictOnACompleteRunSaysSoWithoutWarning(t *testing.T) {
	wanted := recipeGoTestRuns(t)
	logDir := t.TempDir()
	verdict, code, output := runCheckLog(t, standInEmitting(wanted, "github.com/x/pkg", 0), logDir)

	if code != 0 {
		t.Fatalf("exit code %d, want 0\n%s", code, output)
	}
	if !strings.Contains(verdict, fmt.Sprintf("go-test-runs=%d/%d", wanted, wanted)) {
		t.Errorf("verdict %q, want it to say every run produced results", verdict)
	}
	if strings.Contains(verdict, "SUITE-NOT-REACHED") {
		t.Errorf("verdict %q warns about a run that reached everything", verdict)
	}
	if wallSeconds.FindString(verdict) == "" {
		t.Errorf("verdict %q lost its wall time, which a complete run has to keep", verdict)
	}
	if plainWallLine.FindString(logOf(t, verdict)) == "" {
		t.Error("the log of a complete run must keep a plain wall-time-seconds line for the series")
	}
}

// TestCheckLogReachIgnoresPackageNames is criterion 4, and contract 4 is why it exists: a detection
// that recognised the browser suite by name would be wrong the day a third browser package appeared,
// which is the defect three guards in this repository have already been fixed for.
//
// Both halves use a package name that exists nowhere in this repository. What decides the verdict is
// how many invocations produced results, so the made-up name changes nothing in either direction.
func TestCheckLogReachIgnoresPackageNames(t *testing.T) {
	wanted := recipeGoTestRuns(t)
	const invented = "github.com/mentesan/peart/internal/thirdbrowsertest"

	t.Run("complete, naming a package that does not exist", func(t *testing.T) {
		verdict, code, output := runCheckLog(t, standInEmitting(wanted, invented, 0), t.TempDir())
		if code != 0 {
			t.Fatalf("exit code %d, want 0\n%s", code, output)
		}
		if strings.Contains(verdict, "SUITE-NOT-REACHED") {
			t.Errorf("verdict %q warns although every invocation produced results: the mechanism is"+
				" reading names instead of counting runs", verdict)
		}
		if !strings.Contains(verdict, fmt.Sprintf("go-test-runs=%d/%d", wanted, wanted)) {
			t.Errorf("verdict %q, want the count regardless of what the packages are called", verdict)
		}
	})

	t.Run("incomplete, naming a package that does not exist", func(t *testing.T) {
		verdict, _, _ := runCheckLog(t, standInEmitting(wanted-1, invented, 2), t.TempDir())
		want := fmt.Sprintf("SUITE-NOT-REACHED: %d/%d", wanted-1, wanted)
		if !strings.Contains(verdict, want) {
			t.Errorf("verdict %q, want %q: an unreached invocation is unreached whatever it would have run", verdict, want)
		}
	})
}

// TestCheckLogRunPatternDoesNotCountTestOutput is why the pattern is anchored on -coverprofile=
// instead of matching `go test ` on its own.
//
// internal/webtest/chrome.go skips a browser test with the message "skipping browser test in -short
// mode (go test -short)", so a loose pattern counts a line of ordinary test output as an invocation
// of the suite -- and counting too many is the worse direction, because it reports a run as complete
// when it stopped early. The second half runs the same log through the loose pattern and shows the
// miscount, so the anchor is a measured choice and not a precaution.
func TestCheckLogRunPatternDoesNotCountTestOutput(t *testing.T) {
	wanted := recipeGoTestRuns(t)
	noise := `printf -- 'skipping browser test in -short mode (go test -short)\n` +
		`skipping browser test in -short mode (go test -short)\n'; `
	command := noise + standInEmitting(wanted, "github.com/x/pkg", 0)

	t.Run("anchored, as shipped", func(t *testing.T) {
		verdict, code, output := runCheckLog(t, command, t.TempDir())
		if code != 0 {
			t.Fatalf("exit code %d, want 0\n%s", code, output)
		}
		want := fmt.Sprintf("go-test-runs=%d/%d", wanted, wanted)
		if !strings.Contains(verdict, want) {
			t.Errorf("verdict %q, want %q: a skip message is output, not an invocation", verdict, want)
		}
	})

	t.Run("loosened, to show what the anchor prevents", func(t *testing.T) {
		verdict, _, _ := runCheckLog(t, command, t.TempDir(), "CHECK_LOG_RUN_PATTERN=go test ")
		if !strings.Contains(verdict, fmt.Sprintf("go-test-runs=%d/", wanted+2)) {
			t.Errorf("verdict %q: the loose pattern was expected to count the two skip messages as"+
				" invocations, and if it no longer does, the anchor's reason has changed and this"+
				" test is what should tell us", verdict)
		}
	})
}

// TestCheckLogSaysSoWhenItCannotCountTheRecipe is the fail-loud path: a check that cannot check must
// not read as a pass, which is the same rule fmt-check's missing-gofmt refusal already follows here.
//
// Reached by naming a pattern the log contains and the recipe cannot, so the recipe's count comes
// back zero while the log's does not -- the shape of a `make -n test` that failed or a `test` target
// that stopped running go test the way this expects.
func TestCheckLogSaysSoWhenItCannotCountTheRecipe(t *testing.T) {
	_ = recipeGoTestRuns(t)
	command := `printf -- 'NOT-IN-ANY-RECIPE marker\nok  \tsome/pkg\t1.0s\n'`
	verdict, code, output := runCheckLog(t, command, t.TempDir(), "CHECK_LOG_RUN_PATTERN=NOT-IN-ANY-RECIPE")
	if code != 0 {
		t.Fatalf("exit code %d, want 0\n%s", code, output)
	}
	if !strings.Contains(verdict, "SUITE-REACH-UNKNOWN") {
		t.Errorf("verdict %q, want it to say the recipe's runs could not be counted rather than stay"+
			" silent, which would read as a complete run", verdict)
	}
}

// TestCheckLogSaysWhenTheSuiteWasNeverEntered is item 1 of task THE-GATE-CLOSES-ITS-LAST-FOUR-GAPS:
// the case where not one of the test target's invocations happened.
//
// check is check-go check-vuln check-spec check-render test, and make abandons the recipe at the
// first group that fails, so a red in any of the four leaves the test target unentered. The run of
// 2026-10-02 did exactly that, failing in five seconds on a line over 120 columns, and its wall time
// went back into the series as if it were a measurement of something. A run that reached none of the
// invocations is at least as incomparable as one that reached half of them, and it is marked the same
// way for the same reason.
func TestCheckLogSaysWhenTheSuiteWasNeverEntered(t *testing.T) {
	wanted := recipeGoTestRuns(t)
	verdict, code, output := runCheckLog(t, "echo 'lines above 120 columns'; exit 1", t.TempDir())

	if code == 0 {
		t.Fatalf("exit code 0, want non-zero\n%s", output)
	}
	want := fmt.Sprintf("SUITE-NOT-REACHED: 0/%d go test runs produced results", wanted)
	if !strings.Contains(verdict, want) {
		t.Errorf("verdict %q, want it to contain %q", verdict, want)
	}
	if !strings.Contains(verdict, "wall=partial") {
		t.Errorf("verdict %q, want wall=partial", verdict)
	}
	if m := wallSeconds.FindString(verdict); m != "" {
		t.Errorf("verdict %q still carries %q, so a run that never entered the test target enters the"+
			" series as if comparable", verdict, m)
	}
	if m := plainWallLine.FindString(logOf(t, verdict)); m != "" {
		t.Errorf("the log carries %q, so a series grepped from the logs collects this run too", m)
	}
}

// TestCheckLogSaysSoWhenNothingWasCountedOnEitherSide is item 1 of task
// THE-GUARD-READS-THE-ORDER-NOT-THE-SET: both counters at zero.
//
// The first arm used to require runs_had > 0 as well, so this combination matched no arm at all and
// the wall time came out raw, with the verdict saying nothing about reach. It is the worst
// combination to go quiet on, because it means the recipe could not be counted and nothing ran. The
// three arms are now exhaustive, and the message is the one the sibling case gets, because the repair
// is the same either way.
func TestCheckLogSaysSoWhenNothingWasCountedOnEitherSide(t *testing.T) {
	// No marker in the output, unlike the sibling case: the pattern matches neither the recipe nor
	// the log, so runs_wanted and runs_had are both zero.
	command := `printf -- 'ok  \tsome/pkg\t1.0s\n'`
	verdict, code, output := runCheckLog(t, command, t.TempDir(), "CHECK_LOG_RUN_PATTERN=NOT-IN-ANY-RECIPE")
	if code != 0 {
		t.Fatalf("exit code %d, want 0\n%s", code, output)
	}
	if !strings.Contains(verdict, "SUITE-REACH-UNKNOWN") {
		t.Errorf("verdict %q, want it to say the recipe's runs could not be counted: with both counters"+
			" at zero no arm used to match, and the verdict went quiet about reach entirely", verdict)
	}
	if strings.Contains(verdict, "SUITE-NOT-REACHED") {
		t.Errorf("verdict %q reports a partial run: a recipe that could not be counted is not a recipe"+
			" that was partly reached, and the two have separate treatments on purpose", verdict)
	}
}

// runCheckLogWithFlags is runCheckLog for the cases that are about make's own flags rather than
// about the verdict: the flags go before the target, which is where make reads them, and the
// returned list is what the log directory holds afterwards. CHECK_LOG_CMD is a one-word echo so a
// case that does run costs nothing.
func runCheckLogWithFlags(t *testing.T, flags []string, logDir string) (code int, output string, files int) {
	t.Helper()
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not on PATH")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	// G204: flags and logDir come from this file's own literals and t.TempDir, never from outside.
	args := append(append([]string{}, flags...), "check-log",
		"CHECK_LOG_CMD=echo medido", "CHECK_LOG_DIR="+logDir, "CHECK_LOG_ALLOW_DIRTY=1")
	cmd := exec.Command("make", args...) //nolint:gosec // G204, see above
	cmd.Dir = root
	cmd.Env = makeEnv(checkLogEnv...)
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	default:
		t.Fatalf("run make check-log: %v", err)
	}
	entries, err := os.ReadDir(logDir)
	if err != nil {
		t.Fatalf("read the log directory: %v", err)
	}
	return code, string(out), len(entries)
}

// TestCheckLogDryRunReadsTheFlagsWhereMakeKeepsThem is task THE-CHECK-LOG-MEASURES-THE-RUNNER.
//
// Four check-log tests failed on the CI runner and passed here, and the cause was not the version of
// make answering a question differently: it was which variable the refusal read. GNU Make 4.4 made
// MAKEFLAGS carry the command-line variable definitions at parse time, which through 4.3 it carried
// only for the recipes, so `CHECK_LOG_CMD='... -timeout 30m ...'` put a word beginning with one dash
// and holding a t where a reader hunting for n, t and q would find it. The four that failed are
// exactly the four whose command carries such a word; the seven whose commands carry none passed.
// MFLAGS is built from the same switches before those definitions are appended, in every version, so
// that is where the bundle is read from now.
//
// Both halves are driven here, on this machine's GNU Make 3.81, by handing make the two variables on
// its command line, where a command-line definition outranks make's own and survives to parse time.
// Measured before writing the cases: a command-line MAKEFLAGS reaches $(MAKEFLAGS) verbatim and is
// not decoded as flags, so the first case below reproduces, on 3.81, the exact string 4.4 builds for
// itself -- the runner's defect, on a make that does not have it.
//
// The real flags are not simulated anywhere: TestCheckLogHasNoDryRun runs -n, -t and -q for real,
// against this make, and that is what says the refusal still refuses. This test says only that it
// reads the right variable, which is the half that version-dependent and could not be reached from
// a real invocation here.
func TestCheckLogDryRunReadsTheFlagsWhereMakeKeepsThem(t *testing.T) {
	tests := []struct {
		name    string
		vars    []string
		wantRun bool
	}{
		{
			// The runner's own case. The string is what GNU Make 4.4 puts in MAKEFLAGS while parsing,
			// for the invocation runCheckLog makes: a long option, the "--" separator, and then the
			// command-line variables, whose value carries -race, -v, -timeout and -coverprofile.
			name: "a command's own dashed words, in MAKEFLAGS as 4.4 parses it",
			vars: []string{
				"MAKEFLAGS=--no-print-directory -- CHECK_LOG_LEAK=printf -- go test -race -v -timeout 30m",
			},
			wantRun: true,
		},
		{
			// Where make keeps the bundle when no long option sorts ahead of it.
			name:    "a real bundle in MFLAGS",
			vars:    []string{"MFLAGS=-n"},
			wantRun: false,
		},
		{
			// And where it keeps it when one does, which is the shape every other case in this file
			// produces, because runCheckLog passes --no-print-directory.
			name:    "a real bundle in MFLAGS, after a long option",
			vars:    []string{"MFLAGS=- --no-print-directory -q"},
			wantRun: false,
		},
		{
			// The opposite error, and the one that costs a whole gate run: --no-print-directory has
			// both an n and a t in it, and reading the variable as a whole refuses an ordinary run.
			name:    "a long option alone in MFLAGS",
			vars:    []string{"MFLAGS=- --no-print-directory"},
			wantRun: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			_, output, files := runCheckLogWithFlags(t, tt.vars, dir)
			refused := strings.Contains(output, "check-log: no dry run for this target")
			switch {
			case tt.wantRun && refused:
				t.Errorf("the refusal fired for an invocation that asked for no preview: the flag"+
					" letters were read out of something that is not the short-option bundle."+
					"\noutput = %s", output)
			case !tt.wantRun && !refused:
				t.Errorf("the refusal did not fire although the bundle carries a preview letter: it"+
					" is not being read where make keeps it.\noutput = %s", output)
			}
			switch {
			case tt.wantRun && files != 1:
				t.Errorf("%d file(s) in the log directory, want 1: the run was swallowed."+
					"\noutput = %s", files, output)
			case !tt.wantRun && files != 0:
				t.Errorf("%d file(s) in the log directory, want none: a preview left a record."+
					"\noutput = %s", files, output)
			}
		})
	}
}

// TestCheckLogHasNoDryRun is task THE-DRY-RUN-DOES-NOT-PREVIEW-THE-GATE.
//
// A recipe line containing $(MAKE) is treated by GNU make as if it carried a '+', so it runs under
// -n, and this target's whole recipe is one such line. Measured before the refusal existed:
// `make -n check-log` created a timestamped log, wrote 45 KB into it and printed
// `PASS exit=0 wall=1s go-test-runs=2/2` for a run that never happened -- the inner $(MAKE)
// inherits -n through MAKEFLAGS and only prints, so the preview does not cost the suite's half
// hour, it manufactures a green record of it.
//
// The log directory is the oracle, not the printed text: whether a file was written is the
// difference between running and printing, and it cannot be satisfied by a message.
//
// All three of make's previews are here, not only -n. The sentence above is true of -t and -q as
// well, and the first version of this refusal read only the letter somebody types by mistake;
// measured on GNU Make 3.81 with the refusal reading -n alone, `-t` and `-q` each ran the recipe and
// left a stamped log printing PASS. Nobody previews a gate with -t or -q on purpose: what is at
// stake there is not the session of whoever typed it but the record, and a file saying PASS for a
// suite that never ran is the one thing this log must never hold.
//
// The flags that are not dry runs are in the same table on purpose. Searching the whole of MFLAGS
// for the letter n would match --no-print-directory, which every other case in this file passes, and
// reading MAKEFLAGS instead of MFLAGS matches a command-line variable's own value from GNU Make 4.4
// on; both turn an ordinary run into a refusal, which is the opposite failure and just as silent,
// and the second one did, on the CI runner, for a month. The same reasoning is what adds t and q to
// the letters read: --no-print-directory carries a t as well. Which variable the bundle is read out
// of is TestCheckLogDryRunReadsTheFlagsWhereMakeKeepsThem's question, not this one's.
//
// The exit status is asserted only where make is running this target's recipe. In the three preview
// modes it is make's answer to make's own question rather than this target's, and the two supported
// versions answer it differently. Measured, both on this repository's own check-log target with the
// same arguments this test passes: GNU Make 3.81 (the macOS system make) returns 1 for -q and
// --question, and GNU Make 4.3 (Linux) returns 0 for the same invocation. Both refuse, both print
// the refusal, and both write nothing.
//
// Under -q make reports whether the target is up to date, 0 for yes and 1 for no, and decides that
// before the recipe runs and regardless of what the recipe then does. check-log is .PHONY, so there
// is no up-to-date answer to give at all, and which code stands for that turned out to be a
// convention that moved between versions. Pinning it here pinned one make's convention and made
// every other make's correct answer a failing test, which is what the CI found and the development
// machine could not (task THE-CHECK-LOG-TEST-DOES-NOT-ASSUME-ONE-MAKE).
//
// What the refusal does promise is asserted instead, for all three letters and on both versions:
// nothing ran, no record was written, and the line saying so was printed. The log directory is the
// oracle for the first two, and no message can satisfy it.
func TestCheckLogHasNoDryRun(t *testing.T) {
	tests := []struct {
		name    string
		flags   []string
		wantRun bool
	}{
		{name: "no flags", flags: nil, wantRun: true},
		{name: "-n", flags: []string{"-n"}, wantRun: false},
		{name: "--dry-run", flags: []string{"--dry-run"}, wantRun: false},
		{name: "-n with a long option", flags: []string{"-n", "--no-print-directory"}, wantRun: false},
		{name: "-n bundled with -s", flags: []string{"-sn"}, wantRun: false},
		{name: "-t", flags: []string{"-t"}, wantRun: false},
		{name: "--touch", flags: []string{"--touch"}, wantRun: false},
		{name: "-q", flags: []string{"-q"}, wantRun: false},
		{name: "--question", flags: []string{"--question"}, wantRun: false},
		{name: "--no-print-directory alone", flags: []string{"--no-print-directory"}, wantRun: true},
		{name: "-s alone", flags: []string{"-s"}, wantRun: true},
		{name: "-s with --no-print-directory", flags: []string{"-s", "--no-print-directory"}, wantRun: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			code, output, files := runCheckLogWithFlags(t, tt.flags, dir)
			// Only where make ran the recipe. In a preview mode the status is make's answer to its
			// own question and differs between supported versions; see this test's doc comment.
			if tt.wantRun && code != 0 {
				t.Errorf("exit = %d, want 0: this invocation is an ordinary run and it failed."+
					"\noutput = %s", code, output)
			}
			switch {
			case tt.wantRun && files != 1:
				t.Errorf("%d file(s) in the log directory, want 1: this invocation is an ordinary"+
					" run and the refusal swallowed it.\noutput = %s", files, output)
			case !tt.wantRun && files != 0:
				t.Errorf("%d file(s) in the log directory, want none: the dry run executed the"+
					" recipe and left a run record behind.\noutput = %s", files, output)
			}
			if !tt.wantRun && !strings.Contains(output, "check-log: no dry run for this target") {
				t.Errorf("the dry run printed no line saying this target has no preview.\noutput = %s", output)
			}
			if tt.wantRun && !strings.Contains(output, "check-log: PASS") {
				t.Errorf("an ordinary run produced no verdict.\noutput = %s", output)
			}
		})
	}
}
