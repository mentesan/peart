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

// currentPythonID is the pair venv-drift compares against, obtained the way the Makefile obtains it.
//
// Read from python3 rather than written here, because a literal would make these cases assert that
// the comparison agrees with this file instead of with the machine.
//
// os.path.realpath, because the Makefile's python-id resolves the path and this sentence claims to
// measure the same way (task THE-DRIFT-MEASURES-BOTH-SIDES-THE-SAME-WAY). Both sides of every case
// here come from this function, so today the resolution changes no outcome; it is kept identical so
// that the third copy of this expression cannot be the one that drifts, which is the whole reason
// that task exists.
func currentPythonID(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH, and these cases are about comparing against it")
	}
	const identity = `import os, sys; print(sys.version.split()[0],` +
		` os.path.realpath(getattr(sys, "_base_executable", sys.executable)))`
	out, err := exec.Command("python3", "-c", identity).Output()
	if err != nil {
		t.Fatalf("read the interpreter identity: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// fakeVenv writes a directory that looks like a venv to venv-drift: a pyvenv.cfg recording the given
// version and executable, and a requirements stamp beside it. Returns the directory and the stamp.
func fakeVenv(t *testing.T, version, executable string) (dir, stamp string) {
	t.Helper()
	dir = t.TempDir()
	cfg := fmt.Sprintf("home = somewhere\ninclude-system-site-packages = false\nversion = %s\nexecutable = %s\n",
		version, executable)
	if err := os.WriteFile(filepath.Join(dir, "pyvenv.cfg"), []byte(cfg), 0o600); err != nil {
		t.Fatalf("write pyvenv.cfg: %v", err)
	}
	stamp = filepath.Join(dir, ".requirements-stamp")
	if err := os.WriteFile(stamp, nil, 0o600); err != nil {
		t.Fatalf("write the stamp: %v", err)
	}
	return dir, stamp
}

// askVenvDrift runs make against a wrapper that includes the real Makefile and prints what
// venv-drift concluded for dir, with any extra variables appended to the command line.
//
// A wrapper rather than a target added to the Makefile itself: the sentence is an internal variable
// and the repository does not owe the outside world a way to print it. RENDER_VENV is overridden on
// the command line, which is also what makes the whole scenario possible without touching the real
// .venv-render, and RENDER_PYTHON_ID is overridable the same way, which is what lets the empty case
// be reached on a machine that does have the pinned interpreter.
//
// RENDER_PYTHON_ID and not PYTHON_ID since task
// THE-INTERPRETER-IS-PINNED-WHERE-THE-DEPENDENCIES-ALREADY-ARE: the render venv is compared against
// the interpreter render/Dockerfile pins, and the handbook venv against the python3 on PATH, so the
// expected id is now per venv. These cases pin both sides explicitly, which also makes them
// independent of which series is pinned.
func askVenvDrift(t *testing.T, dir string, extra ...string) string {
	t.Helper()
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not on PATH")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	wrapper := filepath.Join(t.TempDir(), "wrap.mk")
	const body = "include Makefile\ndrift-say:\n\t@printf '%s' \"$(RENDER_VENV_DRIFT)\"\n"
	if err := os.WriteFile(wrapper, []byte(body), 0o600); err != nil {
		t.Fatalf("write the wrapper makefile: %v", err)
	}

	args := append([]string{"--no-print-directory", "-f", wrapper, "drift-say", "RENDER_VENV=" + dir}, extra...)
	cmd := exec.Command("make", args...) //nolint:gosec // G204: every argument is this file's own.
	cmd.Dir = root
	cmd.Env = makeEnv(venvDriftEnv...)
	out, err := cmd.Output()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("run make: %v", err)
	}
	return string(out)
}

func stampExists(t *testing.T, stamp string) bool {
	t.Helper()
	_, err := os.Stat(stamp)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("stat the stamp: %v", err)
	}
	return err == nil
}

// TestVenvDriftConcludesNothingWithoutAnInterpreter is item 1 of task
// THE-HARNESS-TIDIES-UP-AND-THE-STAMP-STAYS, and it is one test with both halves because either one
// alone is satisfied by a broken mechanism.
//
// PYTHON_ID is empty when python3 is not on PATH, or when the python3 -c that builds it fails for
// any reason. Every venv ever built differs from the empty string, so without a guard the comparison
// reads an absent measurement as a changed interpreter and deletes the stamp -- on every parse of
// the Makefile, for every target, make help included. A measurement that could not be taken is not a
// conclusion, the same principle check-log follows when it answers SUITE-REACH-UNKNOWN instead of
// deciding the suite went unreached.
//
// The other half is what keeps the guard from becoming "never detect anything": with an interpreter
// to compare against and a venv that disagrees, the stamp still goes and the sentence still names
// both sides.
func TestVenvDriftConcludesNothingWithoutAnInterpreter(t *testing.T) {
	id := currentPythonID(t)
	version, executable, ok := strings.Cut(id, " ")
	if !ok {
		t.Fatalf("interpreter identity %q is not a version and a path", id)
	}

	t.Run("no measurement concludes nothing", func(t *testing.T) {
		dir, stamp := fakeVenv(t, version, executable)
		if got := askVenvDrift(t, dir, "RENDER_PYTHON_ID="); got != "" {
			t.Errorf("venv-drift said %q with no interpreter to compare against, want silence", got)
		}
		if !stampExists(t, stamp) {
			t.Error("the stamp was deleted although nothing could be measured: an absent measurement is" +
				" being read as a changed interpreter, so every parse of the Makefile would rebuild")
		}
	})

	t.Run("a real difference is still detected", func(t *testing.T) {
		dir, stamp := fakeVenv(t, version, "/opt/somewhere-else/bin/python3.9")
		got := askVenvDrift(t, dir, "RENDER_PYTHON_ID="+id)
		if !strings.Contains(got, "/opt/somewhere-else/bin/python3.9") || !strings.Contains(got, executable) {
			t.Errorf("venv-drift said %q, want it to name both the interpreter the venv records and the"+
				" expected one", got)
		}
		if stampExists(t, stamp) {
			t.Error("the stamp survived a venv built by another interpreter, so the rebuild will not happen")
		}
	})

	t.Run("agreement concludes nothing either", func(t *testing.T) {
		dir, stamp := fakeVenv(t, version, executable)
		if got := askVenvDrift(t, dir, "RENDER_PYTHON_ID="+id); got != "" {
			t.Errorf("venv-drift said %q about a venv that matches the expected interpreter", got)
		}
		if !stampExists(t, stamp) {
			t.Error("the stamp was deleted although the venv matches: the gate would pay a pip install" +
				" on every run")
		}
	})
}
