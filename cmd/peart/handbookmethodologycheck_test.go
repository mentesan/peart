// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// methodologyTree writes a throwaway git repository holding the given pages, because the check
// discovers pages through git ls-files: a fixture that is not a repository would exercise a code
// path the guard never takes.
//
// A benign README.md is written unless the caller supplies one, because the page set names it and
// a pattern matching nothing is a failure of its own. Every case here would otherwise fail on the
// missing front page rather than on what it is about.
func methodologyTree(t *testing.T, pages map[string]string) string {
	t.Helper()
	with := map[string]string{"README.md": "# PEART\n\nAn engagement binds one methodology.\n"}
	for rel, body := range pages {
		with[rel] = body
	}
	return methodologyTreeExactly(t, with)
}

// methodologyTreeExactly writes the given pages and nothing else, which is what a case about a
// missing page needs: methodologyTree would put the front page back under it.
func methodologyTreeExactly(t *testing.T, pages map[string]string) string {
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
	return runHandbookMethodologyCheck(handbookMethodologyPages)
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

// TestHandbookMethodologyCheckJudgesTheFrontPage is why the page set names README.md. The sentence
// planted here is the one the real README carried, with both layers at once, and the guard passed
// over it for as long as its reach stopped at the handbook.
func TestHandbookMethodologyCheckJudgesTheFrontPage(t *testing.T) {
	root := methodologyTree(t, map[string]string{
		"handbook/zz.md": "# P\n\nAn engagement binds at most one methodology.\n",
		"README.md":      "# PEART\n\n- Engajamentos com multiplos ativos e multiplos frameworks de metodologia\n",
	})
	err := runMethodologyInTree(t, root)
	if err == nil {
		t.Fatal("the front page said it and nothing refused")
	}
	for _, want := range []string{"README.md:3", "frameworks de metodologia"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the message does not contain %q:\n%v", want, err)
		}
	}
}

// TestHandbookMethodologyCheckLeavesTheGuardsOwnDescriptionAlone is the other half of the page set,
// and it is the half a pattern would get wrong. CLAUDE.md describes this guard, so it names the
// fused term on purpose and inside a denial, which is the one shape the guard cannot read. Widening
// the set to every Markdown file in the tree makes the guard condemn its own documentation.
func TestHandbookMethodologyCheckLeavesTheGuardsOwnDescriptionAlone(t *testing.T) {
	root := methodologyTree(t, map[string]string{
		"handbook/zz.md": "# P\n\nAn engagement binds at most one methodology.\n",
		"CLAUDE.md": "# Conventions\n\nNenhuma pagina diz que um engajamento adota um ou mais" +
			" frameworks de metodologia, nem adota mais de uma metodologia.\n",
	})
	if err := runMethodologyInTree(t, root); err != nil {
		t.Fatalf("the page that documents this guard was judged by it: %v", err)
	}
}

// TestHandbookMethodologyCheckRefusesAPatternThatMatchesNothing is the fence under every case above.
// A pattern is resolved on its own so that losing one is a failure naming it: a set that quietly
// dropped README.md would leave the front page unjudged and still report a clean tree, in the same
// silence as the reach defect it was widened to fix.
func TestHandbookMethodologyCheckRefusesAPatternThatMatchesNothing(t *testing.T) {
	cases := []struct {
		name  string
		pages map[string]string
		want  string
	}{
		{
			name:  "the front page gone from the tree",
			pages: map[string]string{"handbook/zz.md": "# P\n"},
			want:  "README.md",
		},
		{
			name:  "the handbook gone from the tree",
			pages: map[string]string{"notes.md": "# P\n"},
			want:  "handbook/*.md",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := methodologyTreeExactly(t, tc.pages)
			err := runMethodologyInTree(t, root)
			if err == nil {
				t.Fatal("a pattern matched no page and the guard passed, judging less than it claims")
			}
			if !strings.Contains(err.Error(), "matched no page") {
				t.Errorf("the message does not say the pattern was empty:\n%v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the message does not name %q:\n%v", tc.want, err)
			}
		})
	}
}
