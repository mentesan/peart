// SPDX-License-Identifier: AGPL-3.0-only

package makefile

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// checkLogEnv and venvDriftEnv are the namespaces each target reads, and what makeEnv keeps out of
// the subprocess that runs it.
//
// Namespaces rather than names: a list only ever covers the variables that existed when it was
// written, and check-log reads six today plus TEST_VERBOSE through its default CHECK_LOG_CMD. A
// seventh is covered by the prefix on the day it is added to the Makefile, with nothing to remember
// here, which is the whole point of cutting this way.
//
// venv-drift's three cannot reach it today, because the Makefile assigns RENDER_VENV and PYTHON_ID
// with := and a simple assignment beats the environment. Keeping them out anyway costs nothing and
// removes the dependency on that detail: the day one of them becomes ?= the harness does not quietly
// start measuring someone's shell.
//
// windowEnv is the third, and it is the sharpest of the three: WINDOW_BASE decides which commits
// `secrets` and `sign-off-guard` read, the CI exports it from the event's own payload, and a case
// that inherited it would run those targets against a base that belongs to another repository. The
// window a case wants goes on make's command line, where the case itself shows it.
var (
	checkLogEnv  = []string{"CHECK_LOG_", "TEST_VERBOSE"}
	venvDriftEnv = []string{"RENDER_VENV", "RENDER_STAMP", "RENDER_PYTHON", "PYTHON_ID"}
	windowEnv    = []string{"WINDOW_BASE"}
)

// makeEnv is the environment a make subprocess gets: this process's own, minus every variable whose
// name begins with one of prefixes, and minus the two the outer make injects.
//
// It exists because TestCheckLogRefusesADirtyTree failed for whoever had CHECK_LOG_ALLOW_DIRTY=1
// exported in their shell. The escape hatch reached the one case whose job is to prove the hatch is
// needed, and that case then measured the environment instead of the target. CHECK_LOG_CMD is the
// worse one: leaked, it swaps the entire command being measured and the output says nothing about it.
//
// What a case wants the target to see goes on make's command line, visible in the case itself, and
// never by inheritance.
func makeEnv(prefixes ...string) []string {
	// MAKEFLAGS and MAKELEVEL are the outer make's, injected whenever these tests run under
	// `make check` or `make check-log`, and an inner make must not inherit them.
	cut := append([]string{"MAKEFLAGS", "MAKELEVEL"}, prefixes...)
	outer := os.Environ()
	env := make([]string, 0, len(outer))
	for _, kv := range outer {
		name, _, _ := strings.Cut(kv, "=")
		if hasAnyPrefix(name, cut) {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func hasAnyPrefix(name string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// TestMakeEnvCutsByNamespaceAndNotByName is criterion 4 of task
// THE-HARNESS-BUILDS-THE-ENVIRONMENT-IT-ASSERTS-ABOUT.
//
// CHECK_LOG_INVENTADA appears in no list in this repository, and stands for the variable a future
// target grows. If it does not reach the recipe, the cut is by namespace; a filter written as a list
// of today's six names would let it through.
//
// The control variable is what keeps this from passing for the wrong reason. "The variable did not
// arrive" is also what a filter that drops the entire environment would produce, so one variable no
// namespace covers has to arrive, in the same run, or the assertion proves nothing.
//
// Both halves run: the slice makeEnv returns, and what a recipe actually expands, because the first
// is what this function decides and the second is what make does with it. The recipe half includes
// the real Makefile, so the defaults are in play and CHECK_LOG_CMD coming back as the default is the
// evidence that ?= found nothing in the environment to prefer.
func TestMakeEnvCutsByNamespaceAndNotByName(t *testing.T) {
	const control = "PEART_HARNESS_CONTROL"
	t.Setenv("CHECK_LOG_INVENTADA", "1")
	t.Setenv("CHECK_LOG_CMD", "echo hijacked")
	t.Setenv("CHECK_LOG_ALLOW_DIRTY", "1")
	t.Setenv("TEST_VERBOSE", "-v")
	t.Setenv("MAKELEVEL", "3")
	t.Setenv(control, "crossed")

	t.Run("the slice makeEnv builds", func(t *testing.T) {
		env := makeEnv(checkLogEnv...)
		for _, name := range []string{"CHECK_LOG_INVENTADA", "CHECK_LOG_CMD", "CHECK_LOG_ALLOW_DIRTY",
			"TEST_VERBOSE", "MAKELEVEL"} {
			if value, ok := lookup(env, name); ok {
				t.Errorf("%s=%q reached the subprocess environment: the shell running this test can"+
					" still decide what the target under test does", name, value)
			}
		}
		if value, ok := lookup(env, control); !ok || value != "crossed" {
			t.Errorf("%s did not survive (value %q, present %v): a filter that drops everything would"+
				" satisfy the assertions above while breaking every case that needs PATH", control, value, ok)
		}
	})

	t.Run("what a recipe expands", func(t *testing.T) {
		if _, err := exec.LookPath("make"); err != nil {
			t.Skip("make is not on PATH")
		}
		root, err := filepath.Abs(filepath.Join("..", ".."))
		if err != nil {
			t.Fatalf("resolve repository root: %v", err)
		}
		wrapper := filepath.Join(t.TempDir(), "probe.mk")
		const body = "include Makefile\nharness-env-say:\n" +
			"\t@printf 'INVENTADA=[%s] CMD=[%s] DIRTY=[%s] VERBOSE=[%s] CONTROL=[%s]'" +
			" \"$(CHECK_LOG_INVENTADA)\" \"$(CHECK_LOG_CMD)\" \"$(CHECK_LOG_ALLOW_DIRTY)\"" +
			" \"$(TEST_VERBOSE)\" \"$(PEART_HARNESS_CONTROL)\"\n"
		if err := os.WriteFile(wrapper, []byte(body), 0o600); err != nil {
			t.Fatalf("write the probe makefile: %v", err)
		}
		cmd := exec.Command("make", "--no-print-directory", "-f", wrapper, //nolint:gosec // G204: own literals.
			"harness-env-say")
		cmd.Dir = root
		cmd.Env = makeEnv(checkLogEnv...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("run the probe: %v\n%s", err, out)
		}
		got := string(out)
		for _, want := range []string{"INVENTADA=[]", "DIRTY=[]", "VERBOSE=[]", "CONTROL=[crossed]"} {
			if !strings.Contains(got, want) {
				t.Errorf("the recipe saw %s, want it to contain %q", got, want)
			}
		}
		if strings.Contains(got, "echo hijacked") {
			t.Errorf("the recipe saw %s: CHECK_LOG_CMD came from the environment, so a case using this"+
				" harness would measure a command nobody wrote in it", got)
		}
	})
}

// lookup reads name out of an environment slice, and reports whether it was there at all, because
// absent and empty are different answers here: an exported CHECK_LOG_ALLOW_DIRTY= would be empty and
// still prove the filter let it through.
func lookup(env []string, name string) (string, bool) {
	for _, kv := range env {
		if got, value, _ := strings.Cut(kv, "="); got == name {
			return value, true
		}
	}
	return "", false
}
