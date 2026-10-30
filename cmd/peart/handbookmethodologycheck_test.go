// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// methodologyTree writes a throwaway git repository holding the given handbook pages, because the
// check discovers pages through git ls-files: a fixture that is not a repository would exercise a
// code path the guard never takes.
func methodologyTree(t *testing.T, pages map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range pages {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("mkdir for %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	// Every argument literal at the call site and no variadic spread, the same reason
	// handbookmodescheck_test.go gives: gosec reads a spread as a subprocess built from a variable.
	runGit := func(cmd *exec.Cmd) {
		t.Helper()
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", cmd.Args, err, out)
		}
	}
	runGit(exec.Command("git", "init", "-q"))
	runGit(exec.Command("git", "add", "-A"))
	runGit(exec.Command("git", "-c", "user.email=t@example.invalid", "-c", "user.name=t",
		"commit", "-qm", "fixture"))
	return root
}

// runMethodologyInTree runs the check with the fixture as the working directory, which is what
// makes git ls-files see the fixture's pages and not this repository's.
func runMethodologyInTree(t *testing.T, root string) error {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	return runHandbookMethodologyCheck(handbookMethodologyGlob)
}

// TestHandbookMethodologyCheck covers both refused forms and, in the cases that want no error, the
// sentences a guard written as a proximity test would have refused. Those are not decoration: the
// page this guard protects is the one that distinguishes methodology from framework, and it names
// both concepts in one sentence to do it.
func TestHandbookMethodologyCheck(t *testing.T) {
	cases := []struct {
		name    string
		page    string
		wantErr []string
	}{
		{
			name: "the engagement adopts one methodology",
			page: "# P\n\nAn engagement binds at most one methodology, and the cockpit runs its steps.\n",
		},
		{
			name: "the fused term in English",
			page: "# P\n\nTechniques and methodology frameworks live in a catalogue.\n",
			wantErr: []string{
				"zz.md:3", "methodology frameworks", "fused into one term",
			},
		},
		{
			name:    "the fused term in Portuguese",
			page:    "# P\n\nTecnicas e frameworks de metodologia vivem num catalogo.\n",
			wantErr: []string{"zz.md:3", "frameworks de metodologia", "fused into one term"},
		},
		{
			name:    "the fused term as a hyphenated compound",
			page:    "# P\n\nThe methodology-framework is imported once.\n",
			wantErr: []string{"methodology-framework"},
		},
		{
			// Two of the ten occurrences in the handbook were written this way, and a line-based
			// search found neither.
			name:    "the fused term broken by a line wrap",
			page:    "# P\n\nAn engagement adopts one or more methodology\nframeworks for the scope.\n",
			wantErr: []string{"zz.md:3", "methodology frameworks"},
		},
		{
			// And two more were written with emphasis inside the term, which is why the markers are
			// flattened before matching.
			name:    "the fused term wearing emphasis",
			page:    "# P\n\nEle carrega os **frameworks** de metodologia adotados.\n",
			wantErr: []string{"frameworks de metodologia"},
		},
		{
			name:    "the plural adoption claim in English",
			page:    "# P\n\nAn engagement adopts one or more methodologies for the scope.\n",
			wantErr: []string{"zz.md:3", "adopts one or more methodolog", "more than one methodology adopted"},
		},
		{
			name:    "the plural adoption claim in Portuguese",
			page:    "# P\n\nUm engajamento adota mais de uma metodologia.\n",
			wantErr: []string{"adota mais de uma metodologia"},
		},
		{
			name:    "the plural adoption claim with the product's own verb",
			page:    "# P\n\nAn engagement binds several methodologies at once.\n",
			wantErr: []string{"binds several methodolog"},
		},
		{
			// Criterion 4. Both concepts in one sentence, adjacent, to tell them apart.
			name: "a sentence distinguishing the two concepts",
			page: "# P\n\nA methodology is not a framework: an engagement adopts more than one framework" +
				" when the scope needs it, and binds a single methodology.\n",
		},
		{
			name: "the same distinction in Portuguese",
			page: "# P\n\nMetodologia nao e framework: o engajamento adota varios frameworks e vincula" +
				" uma metodologia.\n",
		},
		{
			// The quantifier governs assets, not methodology, and this sentence is in the handbook.
			name: "a plural quantifier governing another noun",
			page: "# P\n\nA test window, with a methodology and one or more **assets** in scope.\n",
		},
		{
			// Without the block boundary the heading joins the paragraph under it and reads as the
			// fused term on a page that is correct.
			name: "a heading whose next paragraph opens with the other word",
			page: "# P\n\n## Methodology\n\nFrameworks are listed below.\n",
		},
		{
			name: "two list items that only read as one claim when joined",
			page: "# P\n\n- Bind a methodology.\n- One or more frameworks, as the scope needs.\n",
		},
		{
			name: "the bare plural noun, deliberately out of reach",
			page: "# P\n\nEngagements adopt methodologies from the shared catalogue.\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := methodologyTree(t, map[string]string{"handbook/zz.md": tc.page})
			err := runMethodologyInTree(t, root)
			if len(tc.wantErr) == 0 {
				if err != nil {
					t.Fatalf("want no finding, got: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("want a finding, got none")
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the message does not contain %q:\n%v", want, err)
				}
			}
		})
	}
}

// TestHandbookMethodologyCheckRefusesAnEmptySweep is the fence under every case above: a check that
// read no page at all would report a clean handbook for any handbook whatsoever.
func TestHandbookMethodologyCheckRefusesAnEmptySweep(t *testing.T) {
	root := methodologyTree(t, map[string]string{"README.md": "An engagement adopts one or more methodologies.\n"})
	err := runMethodologyInTree(t, root)
	if err == nil {
		t.Fatal("a sweep that matched no page passed, so nothing was judged and nobody was told")
	}
	if !strings.Contains(err.Error(), "matched no page") {
		t.Errorf("the message does not say the sweep was empty:\n%v", err)
	}
}
