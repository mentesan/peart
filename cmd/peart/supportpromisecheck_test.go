// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// promiseTree writes a throwaway git repository holding the given pages, because the check
// discovers pages through git ls-files: a fixture that is not a repository would exercise a code
// path the guard never takes.
//
// A declarant stating the promise once is written unless the caller supplies one, so that every
// case about a swept page fails on what it is about rather than on the second assertion. A benign
// page under each swept pattern comes with it for the same reason: a pattern matching nothing is a
// refusal of its own, and every case would otherwise fail on that instead.
func promiseTree(t *testing.T, pages map[string]string) string {
	t.Helper()
	with := map[string]string{
		"SECURITY.md": "# Security\n\n## Supported versions\n\nOnly the latest released version" +
			" receives security fixes.\n",
		"handbook/benign.md": "# H\n\nKeep your installation current.\n",
		"docs/benign.md":     "# D\n\nThe design notes say nothing about versions.\n",
	}
	for rel, body := range pages {
		with[rel] = body
	}
	return promiseTreeExactly(t, with)
}

// promiseTreeExactly writes the given pages and nothing else, which is what a case about a missing
// declarant or an unmatched pattern needs: promiseTree would put the declarant back under it.
func promiseTreeExactly(t *testing.T, pages map[string]string) string {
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

// runPromiseInTree runs the check with the fixture as the working directory, which is what makes
// git ls-files see the fixture's pages and not this repository's.
func runPromiseInTree(t *testing.T, root, pages, declarant string) error {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	return runSupportPromiseCheck(io.Discard, pages, declarant)
}

// TestSupportPromiseCheckSweep covers the first assertion: a swept page restating the promise, in
// each of the three known wordings and in the shapes a line-based search misses, against pages
// that talk about the same subject without making the promise.
func TestSupportPromiseCheckSweep(t *testing.T) {
	cases := []struct {
		name    string
		page    string
		wantErr []string
	}{
		{
			name: "the page tells the reader what to do and links the policy",
			page: "# Releases\n\n## Supported versions\n\nKeep your installation on the latest" +
				" released version. Which versions a security fix reaches is policy, and the policy" +
				" has one home.\n",
		},
		{
			name: "the Portuguese page says the same without the promise",
			page: "# Releases\n\n## Versões suportadas\n\nMantenha a instalação na última versão" +
				" lançada. Quais versões uma correção de segurança alcança é política.\n",
		},
		{
			name: "the English promise",
			page: "# R\n\nOnly the latest released version receives security fixes.\n",
			wantErr: []string{
				"zz.md:3", "receives security fixes", "wording: receives security fixes",
				"states which versions receive a security fix",
			},
		},
		{
			// The wording that survived a whole task: the census that was meant to find it searched
			// four phrases, and this is none of them.
			name: "the Portuguese promise",
			page: "# R\n\nEnquanto o projeto está antes do 1.0, só a última versão lançada recebe" +
				" correção de segurança.\n",
			wantErr: []string{"zz.md:3", "recebe correção de segurança"},
		},
		{
			name:    "the Portuguese promise in the plural",
			page:    "# R\n\nSó a última versão lançada ganha correções de segurança.\n",
			wantErr: []string{"zz.md:3", "wording: correções de segurança"},
		},
		{
			name:    "the promise broken by a line wrap",
			page:    "# R\n\nThe latest released version receives security\nfixes, and no other.\n",
			wantErr: []string{"zz.md:3", "receives security fixes"},
		},
		{
			name:    "the promise wearing emphasis",
			page:    "# R\n\nA última versão lançada **recebe** correção de segurança.\n",
			wantErr: []string{"zz.md:3", "recebe correção de segurança"},
		},
		{
			// The block boundary is why this passes: a heading and the paragraph under it do not
			// join into a phrase that neither of them writes.
			name: "a heading ending where the next paragraph begins",
			page: "# R\n\n## What a release receives\n\nSecurity fixes reach the latest version" +
				" only when the policy says so.\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := promiseTree(t, map[string]string{"handbook/zz.md": tc.page})
			err := runPromiseInTree(t, root, supportPromisePages, supportPromiseDeclarant)
			if len(tc.wantErr) == 0 {
				if err != nil {
					t.Fatalf("want no error, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("want an error, got none")
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error does not mention %q:\n%v", want, err)
				}
			}
		})
	}
}

// TestSupportPromiseCheckSweepsDocsToo proves the second swept directory is reached. docs/ is in
// the set because the promise is the kind of sentence that moves to a design note when a page is
// cleared of it, and a guard that swept only the handbook would report that move as clean.
func TestSupportPromiseCheckSweepsDocsToo(t *testing.T) {
	root := promiseTree(t, map[string]string{
		"handbook/zz.md": "# R\n\nKeep your installation current.\n",
		"docs/zz.md":     "# D\n\nOnly the latest released version receives security fixes.\n",
	})
	err := runPromiseInTree(t, root, supportPromisePages, supportPromiseDeclarant)
	if err == nil {
		t.Fatal("want an error for the promise restated under docs/, got none")
	}
	if !strings.Contains(err.Error(), "docs/zz.md:3") {
		t.Errorf("error does not name the page and line:\n%v", err)
	}
}

// TestSupportPromiseCheckDeclarant covers the second assertion, which is what makes "one
// declarant" mean one rather than at most one.
func TestSupportPromiseCheckDeclarant(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantErr []string
	}{
		{
			name: "stated once",
			body: "# Security\n\nOnly the latest released version receives security fixes.\n",
		},
		{
			name:    "stated nowhere",
			body:    "# Security\n\nReport a vulnerability by email.\n",
			wantErr: []string{"states the support window 0 time(s)", "exactly once"},
		},
		{
			name: "stated twice",
			body: "# Security\n\nOnly the latest released version receives security fixes.\n\nThe" +
				" latest release receives security fixes and earlier ones do not.\n",
			wantErr: []string{"states the support window 2 time(s)"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := promiseTreeExactly(t, map[string]string{
				"SECURITY.md":    tc.body,
				"handbook/zz.md": "# R\n\nKeep your installation current.\n",
				"docs/zz.md":     "# D\n\nThe design notes say nothing about versions.\n",
			})
			err := runPromiseInTree(t, root, supportPromisePages, supportPromiseDeclarant)
			if len(tc.wantErr) == 0 {
				if err != nil {
					t.Fatalf("want no error, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("want an error, got none")
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error does not mention %q:\n%v", want, err)
				}
			}
		})
	}
}

// TestSupportPromiseCheckFailsClosed covers every way of reading nothing and calling it agreement.
// A sweep that matched no page, a declarant named by nobody, a declarant that cannot be read, and
// a pattern set holding only the declarant all have to be refusals, because "the promise appears
// nowhere" is exactly what this guard cannot conclude by accident.
func TestSupportPromiseCheckFailsClosed(t *testing.T) {
	cases := []struct {
		name      string
		pages     string
		declarant string
		files     map[string]string
		wantErr   string
	}{
		{
			name:      "no pattern at all",
			pages:     "   ",
			declarant: supportPromiseDeclarant,
			files:     map[string]string{"handbook/zz.md": "# R\n"},
			wantErr:   "the page set is empty",
		},
		{
			name:      "a pattern matching no page",
			pages:     "handbook/*.md docs/*.md",
			declarant: supportPromiseDeclarant,
			files:     map[string]string{"handbook/zz.md": "# R\n"},
			wantErr:   "matched no page",
		},
		{
			name:      "no declarant named",
			pages:     "handbook/*.md",
			declarant: "  ",
			files:     map[string]string{"handbook/zz.md": "# R\n"},
			wantErr:   "no declarant is named",
		},
		{
			name:      "a declarant that is not there",
			pages:     "handbook/*.md",
			declarant: "GONE.md",
			files:     map[string]string{"handbook/zz.md": "# R\n"},
			wantErr:   "read the declarant GONE.md",
		},
		{
			name:      "every matched page is the declarant",
			pages:     "SECURITY.md",
			declarant: "SECURITY.md",
			files: map[string]string{
				"SECURITY.md": "# S\n\nOnly the latest released version receives security fixes.\n",
			},
			wantErr: "nothing was swept",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := promiseTreeExactly(t, tc.files)
			err := runPromiseInTree(t, root, tc.pages, tc.declarant)
			if err == nil {
				t.Fatal("want an error, got none")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error does not mention %q:\n%v", tc.wantErr, err)
			}
		})
	}
}

// TestSupportPromiseFormsUsable proves the two shapes that would leave an assertion unable to
// fail: no wording to sweep for, and no wording the declarant is required to state. Neither is
// reachable through the flags, which is why they are asserted against the list directly.
func TestSupportPromiseFormsUsable(t *testing.T) {
	if err := supportPromiseFormsUsable(supportPromiseForms); err != nil {
		t.Fatalf("the declared forms are unusable: %v", err)
	}
	if err := supportPromiseFormsUsable(nil); err == nil {
		t.Error("want a refusal with no wording declared, got none")
	} else if !strings.Contains(err.Error(), "no wording is declared") {
		t.Errorf("unexpected refusal: %v", err)
	}
	noneInDeclarant := []promiseForm{}
	for _, f := range supportPromiseForms {
		if !f.inDeclarant {
			noneInDeclarant = append(noneInDeclarant, f)
		}
	}
	if len(noneInDeclarant) == 0 {
		t.Fatal("every declared wording is the declarant's, so this case cannot be built")
	}
	if err := supportPromiseFormsUsable(noneInDeclarant); err == nil {
		t.Error("want a refusal with no declarant wording, got none")
	} else if !strings.Contains(err.Error(), "no wording is marked as the declarant's") {
		t.Errorf("unexpected refusal: %v", err)
	}
}
