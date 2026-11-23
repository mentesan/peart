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

// The blind spot these cases exist for: a guard that greps line by line cannot see a term its own
// file is allowed to break across two lines, and the break is not hypothetical in either language
// this touches.
//
// In Go, `chromedp.` at the end of a line with the method on the next is valid and gofmt leaves it
// exactly as written, measured with gofmt -l on a probe file: it reports nothing, so fmt-check would
// not object either. The idiom is in this tree already, in the browser suites the three Go guards
// judge, at internal/webtest/session.go:126 and internal/portaltest/session.go:94, where a chain of
// With… calls breaks after each dot. A string split across lines with a trailing + is more common
// still, and appears inside a chromedp call at internal/webtest/evidence_rail_thumbnail_test.go:176.
//
// In HTML, an opening tag whose attributes sit on their own lines is ordinary markup. No page in
// web/portal is written that way today, which is why the half of wordmark-home-guard that refuses a
// link home without an identity component had never been seen to pass something it should refuse.
//
// Each guard gets three cases, and the middle one is the one that keeps the fix honest: the term on
// a single line has to keep failing, because a flattening that changed what a guard refuses would be
// a different guard, not a repaired one.
//
// What the cases do NOT prove is the path to the awk program, because the harness copies it into the
// scratch tree the way secrets_test.go copies .gitleaks.toml: the target reads it relative to the
// working directory, and the working directory here is a temporary tree.

// guardTree builds a scratch tree holding everything the four guards under test read, with content
// that passes all of them, and returns its path. A case then writes the one file it is about.
//
// Every directory the guards sweep gets a file, for a reason each guard states in its own recipe: a
// sweep with nothing to read is a broken sweep, and two of these targets hand their file list
// straight to awk, which reads standard input when the list is empty and hangs instead of failing.
func guardTree(t *testing.T) string {
	t.Helper()
	for _, tool := range []string{"make", "awk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	dir := t.TempDir()
	for _, sub := range []string{
		"internal/webtest", "internal/portaltest", "internal/httpapi", "web/portal", "scripts",
	} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", sub, err)
		}
	}
	for path, body := range map[string]string{
		"internal/webtest/clean_test.go":    "package webtest\n\nfunc clean() {}\n",
		"internal/portaltest/clean_test.go": "package portaltest\n\nfunc clean() {}\n",
		"internal/httpapi/clean_test.go":    "package httpapi\n\nfunc clean() {}\n",
		"web/portal/clean.html":             "<h1><img src=\"/assets/peart-wordmark-white.png\" alt=\"PEART\"></h1>\n",
	} {
		write(t, dir, path, body)
	}
	copyIn(t, dir, filepath.Join("scripts", "flatten-go-continuations.awk"))
	return dir
}

// write puts body at path inside tree.
func write(t *testing.T, tree, path, body string) {
	t.Helper()
	full := filepath.Join(tree, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// copyIn copies one of this repository's own files into the scratch tree at the same relative path.
func copyIn(t *testing.T, tree, path string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", path)) //nolint:gosec // a literal from this file
	if err != nil {
		t.Fatalf("read this repository's %s: %v", path, err)
	}
	write(t, tree, path, string(body))
}

// runGuardTarget runs one of this repository's own targets with the scratch tree as the working
// directory, which is the tree the target's own relative paths then sweep.
func runGuardTarget(t *testing.T, tree, target string) (code int, output string) {
	t.Helper()
	makefile, err := filepath.Abs(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatalf("resolve the Makefile: %v", err)
	}
	// G204: makefile is this repository's own path and target comes from a case's own literal.
	cmd := exec.Command("make", "--no-print-directory", "-f", makefile, target) //nolint:gosec // G204
	cmd.Dir = tree
	cmd.Env = makeEnv()
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	default:
		t.Fatalf("run make %s: %v\n%s", target, err, out)
	}
	return code, string(out)
}

// wrappedTermCase is one guard, one way of writing the term it refuses, and what the guard owes.
type wrappedTermCase struct {
	name    string
	target  string
	path    string
	body    string
	wantRed bool
	// names is what the refusal has to contain, so that a red says where to look rather than only
	// that something somewhere is wrong.
	names []string
}

// TestGuardsReadATermBrokenAcrossTwoLines is task
// THE-GUARD-READS-PROSE-THE-WAY-PROSE-IS-WRITTEN, contract item 3: for each guard whose term can
// break, a case that fails with the term broken in two lines and passes once the guard flattens.
//
// Run against the guards as they were before that task, the four wrapped cases pass the guard and
// fail here, and the wordmark case that wants a red is the dangerous one of the four: a portal page
// linking its wordmark home with no identity component is exactly what that guard exists to refuse,
// and it went unseen because the anchor's class sat on the next line.
func TestGuardsReadATermBrokenAcrossTwoLines(t *testing.T) {
	const (
		splitIdentityPage = "<header>\n  <h1><a\n      class=\"app-header-home\" href=\"/\">" +
			"<img src=\"/assets/peart-wordmark-white.png\" alt=\"PEART\"></a></h1>\n" +
			"  <peart-header-identity></peart-header-identity>\n</header>\n"
		splitAnchorOnlyPage = "<header>\n  <h1><a\n      class=\"app-header-home\" href=\"/\">" +
			"<img src=\"/assets/peart-wordmark-white.png\" alt=\"PEART\"></a></h1>\n</header>\n"
	)
	cases := []wrappedTermCase{
		{
			name:    "click-guard, chromedp.Click broken after the dot",
			target:  "click-guard",
			path:    "internal/webtest/wrapped_test.go",
			body:    "package webtest\n\nfunc wrapped() {\n\t_ = chromedp.\n\t\tClick(\"sel\")\n}\n",
			wantRed: true,
			names:   []string{"internal/webtest/wrapped_test.go:4"},
		},
		{
			name:    "click-guard, the same call on one line",
			target:  "click-guard",
			path:    "internal/webtest/plain_test.go",
			body:    "package webtest\n\nfunc plain() {\n\t_ = chromedp.Click(\"sel\")\n}\n",
			wantRed: true,
			names:   []string{"internal/webtest/plain_test.go:4"},
		},
		{
			name:    "click-guard, a tree with no bare click",
			target:  "click-guard",
			path:    "internal/webtest/settles_test.go",
			body:    "package webtest\n\nfunc settles() {\n\t_ = ClickWhenStill(\"sel\")\n}\n",
			wantRed: false,
		},
		{
			name:    "browser-run-guard, chromedp.Run broken after the dot",
			target:  "browser-run-guard",
			path:    "internal/portaltest/wrapped_test.go",
			body:    "package portaltest\n\nfunc wrapped(ctx int) {\n\t_ = chromedp.\n\t\tRun(ctx)\n}\n",
			wantRed: true,
			names:   []string{"internal/portaltest/wrapped_test.go:4"},
		},
		{
			name:    "browser-run-guard, the same call on one line",
			target:  "browser-run-guard",
			path:    "internal/portaltest/plain_test.go",
			body:    "package portaltest\n\nfunc plain(ctx int) {\n\t_ = chromedp.Run(ctx)\n}\n",
			wantRed: true,
			names:   []string{"internal/portaltest/plain_test.go:4"},
		},
		{
			name:    "browser-run-guard, a tree that goes through the helper",
			target:  "browser-run-guard",
			path:    "internal/portaltest/helper_test.go",
			body:    "package portaltest\n\nfunc helper(ctx int) {\n\t_ = browserrun.Run(ctx)\n}\n",
			wantRed: false,
		},
		{
			name:   "chain-guard, .click() appended across a line break",
			target: "chain-guard",
			path:   "internal/webtest/wrapped_click_test.go",
			body: "package webtest\n\nfunc wrapped(sel string) string {\n\treturn sel +\n" +
				"\t\t\".click()\"\n}\n",
			wantRed: true,
			names:   []string{"internal/webtest/wrapped_click_test.go:4"},
		},
		{
			name:    "chain-guard, the same concatenation on one line",
			target:  "chain-guard",
			path:    "internal/webtest/plain_click_test.go",
			body:    "package webtest\n\nfunc plain(sel string) string {\n\treturn sel + \".click()\"\n}\n",
			wantRed: true,
			names:   []string{"internal/webtest/plain_click_test.go:4"},
		},
		{
			name:    "chain-guard, a tree that clicks through the helper",
			target:  "chain-guard",
			path:    "internal/webtest/found_click_test.go",
			body:    "package webtest\n\nfunc found(sel string) {\n\tClickFound(\"the button\", sel)\n}\n",
			wantRed: false,
		},
		{
			name:    "wordmark-home-guard, identity present and the anchor's class on the next line",
			target:  "wordmark-home-guard",
			path:    "web/portal/split.html",
			body:    splitIdentityPage,
			wantRed: false,
		},
		{
			name:    "wordmark-home-guard, the anchor alone, its class on the next line",
			target:  "wordmark-home-guard",
			path:    "web/portal/orphan.html",
			body:    splitAnchorOnlyPage,
			wantRed: true,
			names:   []string{"web/portal/orphan.html"},
		},
		{
			name:   "wordmark-home-guard, the anchor alone on one line",
			target: "wordmark-home-guard",
			path:   "web/portal/orphan_flat.html",
			body: "<h1><a class=\"app-header-home\" href=\"/\">" +
				"<img src=\"/assets/peart-wordmark-white.png\" alt=\"PEART\"></a></h1>\n",
			wantRed: true,
			names:   []string{"web/portal/orphan_flat.html"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tree := guardTree(t)
			write(t, tree, tc.path, tc.body)
			code, out := runGuardTarget(t, tree, tc.target)
			if tc.wantRed && code == 0 {
				t.Errorf("make %s passed on %s, and the term is there to be found:\n%s\n%s",
					tc.target, tc.path, indent(tc.body), out)
			}
			if !tc.wantRed && code != 0 {
				t.Errorf("make %s failed (exit %d) on a file it has no business refusing:\n%s\n%s",
					tc.target, code, indent(tc.body), out)
			}
			for _, want := range tc.names {
				if tc.wantRed && !strings.Contains(out, want) {
					t.Errorf("the refusal from make %s does not name %q, so whoever reads the red has"+
						" to go looking:\n%s", tc.target, want, out)
				}
			}
		})
	}
}

// TestGuardsRefuseASweepWithNothingToRead is the other half of the same change, and it is not about
// line breaks: two of these targets hand their file list to awk, and awk with no file argument reads
// standard input. Under `make` that is the terminal or a closed pipe, so the guard hangs or returns
// nothing and the gate reads the nothing as clean. dead-css and fmt-check already refuse their own
// version of this, with the reasoning written at each target.
func TestGuardsRefuseASweepWithNothingToRead(t *testing.T) {
	for _, target := range []string{"click-guard", "browser-run-guard", "chain-guard", "wordmark-home-guard"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := exec.LookPath("make"); err != nil {
				t.Skip("make is not on PATH")
			}
			copyIn(t, dir, filepath.Join("scripts", "flatten-go-continuations.awk"))
			code, out := runGuardTarget(t, dir, target)
			if code == 0 {
				t.Errorf("make %s passed with no file to read, which is a broken sweep and not a clean"+
					" tree:\n%s", target, out)
			}
			if !strings.Contains(out, "judged nothing") {
				t.Errorf("make %s failed without saying it read nothing, so the red looks like a real"+
					" finding:\n%s", target, out)
			}
		})
	}
}

// indent offsets a case's own file body in a failure message, so the file under test is told apart
// from the target's output below it.
func indent(body string) string {
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
		fmt.Fprintf(&b, "    %s\n", line)
	}
	return strings.TrimRight(b.String(), "\n")
}
