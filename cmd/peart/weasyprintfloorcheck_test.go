// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// floorTree is one arrangement of the four things the check reads. An empty field means "write the
// agreeing default", so each case names only what it changes.
type floorTree struct {
	renderGo       string
	appPy          string
	requirementsIn string
	requirements   string
	workflow       string
	// noWorkflow writes no workflow file at all, which is the one case where the default cannot be
	// expressed by content.
	noWorkflow bool
}

const (
	floorGoAgreeing = `// SPDX-License-Identifier: AGPL-3.0-only

package report

const sidecarMinVersion = "68.0"
`
	floorPyAgreeing = `MIN_VERSION = (68, 0)

def check_version() -> None:
    if current < MIN_VERSION:
        raise SystemExit(1)
`
	floorPinAgreeing = `# ADR 0005 requires WeasyPrint 68.0 or newer because of CVE-2025-68616.
weasyprint==68.0 \
    --hash=sha256:deadbeef
pydyf==0.11.0
    # via weasyprint
`
	floorPinInAgreeing = `# Source for requirements.txt. Edit this file, never requirements.txt directly.
weasyprint==68.0
`
	floorWorkflowClean = `name: CI
jobs:
  render:
    timeout-minutes: 5
    steps:
      - run: make check-render
`
)

// writeFloorTree lays the case out on disk and returns the five paths the check takes.
func writeFloorTree(t *testing.T, tree floorTree) (string, string, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	workflows := filepath.Join(dir, "workflows")
	if err := os.MkdirAll(workflows, 0o750); err != nil {
		t.Fatalf("create workflow directory: %v", err)
	}
	write := func(name, content, fallback string) string {
		path := filepath.Join(dir, name)
		if content == "" {
			content = fallback
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return path
	}
	renderGo := write("render.go", tree.renderGo, floorGoAgreeing)
	appPy := write("app.py", tree.appPy, floorPyAgreeing)
	requirementsIn := write("requirements.in", tree.requirementsIn, floorPinInAgreeing)
	requirements := write("requirements.txt", tree.requirements, floorPinAgreeing)
	if !tree.noWorkflow {
		content := tree.workflow
		if content == "" {
			content = floorWorkflowClean
		}
		if err := os.WriteFile(filepath.Join(workflows, "ci.yml"), []byte(content), 0o600); err != nil {
			t.Fatalf("write workflow: %v", err)
		}
	}
	return renderGo, appPy, requirementsIn, requirements, workflows
}

func TestRunWeasyprintFloorCheckAcceptsFourAgreeingDeclarations(t *testing.T) {
	renderGo, appPy, requirementsIn, requirements, workflows := writeFloorTree(t, floorTree{})
	var out strings.Builder
	if err := runWeasyprintFloorCheck(renderGo, appPy, requirementsIn, requirements, workflows, &out); err != nil {
		t.Fatalf("runWeasyprintFloorCheck on an agreeing tree: %v", err)
	}
	if !strings.Contains(out.String(), "68.0") {
		t.Errorf("the green line does not print the floor it measured: %q", out.String())
	}
}

func TestRunWeasyprintFloorCheckRefusals(t *testing.T) {
	cases := []struct {
		name string
		tree floorTree
		want string
	}{
		{
			name: "the sidecar's floor moved under the Go one",
			tree: floorTree{appPy: strings.Replace(floorPyAgreeing, "(68, 0)", "(67, 0)", 1)},
			want: "declarations disagree",
		},
		{
			name: "the pin moved under both floors",
			tree: floorTree{requirements: strings.Replace(floorPinAgreeing, "weasyprint==68.0", "weasyprint==67.9", 1)},
			want: "declarations disagree",
		},
		{
			name: "the Go const is commented out, text left in place",
			tree: floorTree{renderGo: strings.Replace(
				floorGoAgreeing, `const sidecarMinVersion = "68.0"`, `// const sidecarMinVersion = "68.0"`, 1)},
			want: "declares no const sidecarMinVersion",
		},
		{
			name: "the Go const is declared twice",
			tree: floorTree{renderGo: floorGoAgreeing + "\nconst sidecarMinVersion = \"69.0\"\n"},
			want: "declares const sidecarMinVersion 2 times",
		},
		{
			name: "the Go const stops being a string literal",
			tree: floorTree{renderGo: strings.Replace(
				floorGoAgreeing, `= "68.0"`, `= fmt.Sprintf("%d.%d", 68, 0)`, 1)},
			want: "other than a string literal",
		},
		{
			name: "the Go file does not parse",
			tree: floorTree{renderGo: "package report\n\nconst sidecarMinVersion = \n"},
			want: "cannot parse",
		},
		{
			name: "the Python assignment is commented out, text left in place",
			tree: floorTree{appPy: strings.Replace(
				floorPyAgreeing, "MIN_VERSION = (68, 0)", "# MIN_VERSION = (68, 0)", 1)},
			want: "no module-level assignment of MIN_VERSION",
		},
		{
			name: "the Python assignment moved inside a function",
			tree: floorTree{appPy: strings.Replace(
				floorPyAgreeing, "MIN_VERSION = (68, 0)", "def floor():\n    MIN_VERSION = (68, 0)", 1)},
			want: "at an indentation",
		},
		{
			name: "the Python floor comes from the environment",
			tree: floorTree{appPy: strings.Replace(
				floorPyAgreeing, "MIN_VERSION = (68, 0)", "MIN_VERSION = parse(os.environ['FLOOR'])", 1)},
			want: "other than a tuple of two integers",
		},
		{
			name: "the Python floor is assigned twice at module level",
			tree: floorTree{appPy: floorPyAgreeing + "\nMIN_VERSION = (69, 0)\n"},
			want: "assigns MIN_VERSION 2 times at module level",
		},
		{
			name: "the resolved pin is gone",
			tree: floorTree{requirements: "pydyf==0.11.0\n    # via weasyprint\n"},
			want: "a floor missing here is a floor nothing installs",
		},
		{
			name: "the source pin is gone",
			tree: floorTree{requirementsIn: "# nothing pinned here any more\n"},
			want: "a floor missing here is a floor the next regeneration drops",
		},
		{
			name: "the source pins the distribution twice",
			tree: floorTree{requirementsIn: floorPinInAgreeing + "weasyprint==68.1\n"},
			want: "that file is the source pip-compile reads",
		},
		{
			name: "the source floor moved under the resolved one",
			tree: floorTree{requirementsIn: strings.Replace(floorPinInAgreeing, "68.0", "67.9", 1)},
			want: "declarations disagree",
		},
		{
			name: "the resolved file is pinned twice",
			tree: floorTree{requirements: floorPinAgreeing + "weasyprint==68.1\n"},
			want: "that file is the resolved output pip-compile writes",
		},
		{
			name: "a workflow names the product next to a number",
			tree: floorTree{workflow: floorWorkflowClean + "      - run: echo weasyprint 68.0 or newer\n"},
			want: "names WeasyPrint next to a number",
		},
		{
			name: "a workflow compares against a tuple, naming the product elsewhere",
			tree: floorTree{workflow: floorWorkflowClean +
				"      - run: |\n          # the weasyprint floor\n          if got < (68, 0): raise SystemExit(1)\n"},
			want: "carries a two-integer tuple in a file that names WeasyPrint",
		},
		{
			name: "there is no workflow to read",
			tree: floorTree{noWorkflow: true},
			want: "holds no workflow file",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			renderGo, appPy, requirementsIn, requirements, workflows := writeFloorTree(t, tc.tree)
			err := runWeasyprintFloorCheck(renderGo, appPy, requirementsIn, requirements, workflows, io.Discard)
			if err == nil {
				t.Fatalf("runWeasyprintFloorCheck accepted the tree, want a refusal saying %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("refusal does not say %q:\n%v", tc.want, err)
			}
		})
	}
}

// TestRunWeasyprintFloorCheckLeavesAnUnrelatedTupleAlone pins the limit of assertion 4's second
// clause: the tuple only counts in a file that names the product, so an ordinary pair of numbers in
// a workflow that says nothing about WeasyPrint is not a floor.
func TestRunWeasyprintFloorCheckLeavesAnUnrelatedTupleAlone(t *testing.T) {
	tree := floorTree{workflow: floorWorkflowClean + "      - run: python -c 'print((3, 12))'\n"}
	renderGo, appPy, requirementsIn, requirements, workflows := writeFloorTree(t, tree)
	if err := runWeasyprintFloorCheck(renderGo, appPy, requirementsIn, requirements, workflows, io.Discard); err != nil {
		t.Fatalf("a tuple in a workflow that never names WeasyPrint was treated as a floor: %v", err)
	}
}
