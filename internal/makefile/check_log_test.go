package makefile

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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
	cmd := exec.Command("make", "--no-print-directory", "check-log", //nolint:gosec // G204, see above
		"CHECK_LOG_CMD="+command, "CHECK_LOG_DIR="+logDir)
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
