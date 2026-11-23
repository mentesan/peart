// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sourceFixture is a stand-in for configuration.md: three governed directories, in the install -d form
// the real page uses, including the aligned-columns spacing that form carries there.
const sourceFixture = `# Permissions

` + "```sh" + `
sudo install -d -o peart -g peart        -m 0700 /var/lib/peart/evidence
sudo install -d -o peart -g peart-portal -m 2770 /var/lib/peart/db
sudo install -d -o peart -g peart-work   -m 2750 /var/lib/peart/work
` + "```" + `
`

// modesTree writes a throwaway git repository holding the two source pages and the given handbook
// pages, because the check discovers pages through git ls-files -- a fixture that is not a repository
// would exercise a code path the guard never takes.
func modesTree(t *testing.T, sourceEN, sourcePT string, pages map[string]string) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string) string {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("mkdir for %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
		return full
	}
	en := write("handbook/installation/configuration.md", sourceEN)
	pt := write("handbook/installation/configuration.pt.md", sourcePT)
	for rel, body := range pages {
		write(rel, body)
	}
	// Every argument literal at the call site, and no variadic spread: gosec reads a spread as a
	// subprocess built from a variable and flags it, and the fix worth having is to stop building one
	// rather than to annotate the warning away. Measured: with the spread, G204 fires even when the
	// slice it spreads is a literal in this same function.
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
	return root, en, pt
}

// runInTree runs the check with the fixture as the working directory, which is what makes git ls-files
// see the fixture's pages and not this repository's.
func runInTree(t *testing.T, root, en, pt string) error {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	rel := func(p string) string {
		r, err := filepath.Rel(root, p)
		if err != nil {
			t.Fatalf("rel: %v", err)
		}
		return r
	}
	return runHandbookModesCheck(rel(en), rel(pt), handbookGlob)
}

// TestHandbookModesCheck covers the rule from both sides: the command it judges, and the four shapes
// the guard this replaces mistook for one.
func TestHandbookModesCheck(t *testing.T) {
	cases := []struct {
		name    string
		page    string
		wantErr []string
	}{
		{
			name: "a command that agrees with the install",
			page: "sudo chmod 2750 /var/lib/peart/work\n",
		},
		{
			name:    "a command that disagrees",
			page:    "sudo chmod 2770 /var/lib/peart/work\n",
			wantErr: []string{"zz.md:1", "/var/lib/peart/work", "2770", "2750"},
		},
		{
			name:    "an install -d with the wrong mode on another page",
			page:    "sudo install -d -o peart -g peart -m 0777 /var/lib/peart/evidence\n",
			wantErr: []string{"/var/lib/peart/evidence", "0777", "0700"},
		},
		{
			name: "the mode of a file inside a governed directory",
			page: "sudo chmod 0660 /var/lib/peart/db/peart.db\n",
		},
		{
			// The defect that made ADR numbers and a CVE year into directory modes.
			name: "an octal token that is not a mode",
			page: "See ADR 0004 for why /var/lib/peart/evidence is not shared.\n",
		},
		{
			// A path further away than the window, which is what let a path cited thirty lines later
			// judge a mode written before it.
			name: "a governed path too far from the mode to be its subject",
			page: "sudo chmod 0640 some other thing entirely here /var/lib/peart/evidence\n",
		},
		{
			name: "a mode asserted in prose with no command",
			page: "The evidence directory /var/lib/peart/evidence ends up as 0700 after the install.\n",
		},
		{
			// chmod on a find result: the path chmod governs is {} and not the directory named earlier.
			name: "a recursive chmod over files under a governed directory",
			page: "sudo find /var/lib/peart/work -type f -exec chmod 0640 {} +\n",
		},
		{
			name: "a path that is a prefix of a governed one is not it",
			page: "sudo chmod 0777 /var/lib/peart/workspace\n",
		},
		{
			name: "a mode in a sentence, with the path punctuated",
			page: "Run `chmod 2750 /var/lib/peart/work`, then restart.\n",
		},
		{
			name:    "the same sentence with the wrong mode still fails",
			page:    "Run `chmod 2755 /var/lib/peart/work`, then restart.\n",
			wantErr: []string{"/var/lib/peart/work", "2755", "2750"},
		},
		{
			// Task THE-GUARD-READS-PROSE-THE-WAY-PROSE-IS-WRITTEN. A command in prose wraps where the
			// column runs out, and nothing stops the wrap falling between the mode and the path it
			// governs: handbook/installation/upgrading.md:150 is written exactly this way in both
			// languages. Read line by line, the mode was found, the forward window ended with the
			// line, and the command was never judged. The line this names is the mode's, which is
			// where whoever reads the red starts looking.
			name:    "a wrapped command with the wrong mode",
			page:    "Narrow it with `sudo chmod 2770\n/var/lib/peart/work`, then restart.\n",
			wantErr: []string{"zz.md:1", "/var/lib/peart/work", "2770", "2750"},
		},
		{
			name: "a wrapped command that agrees with the install",
			page: "Narrow it with `sudo chmod 2750\n/var/lib/peart/work`, then restart.\n",
		},
		{
			// The other half of flattening, and the reason it uses flattenMarkdown rather than joining
			// every newline: a mode that ends one block and a governed path that opens the next are
			// two sentences, and a reader pairs neither. The block boundary is a NUL, strings.Fields
			// hands back a token carrying it, and no governed directory matches across it.
			name: "a mode and a path separated by a block boundary",
			page: "Set it with `sudo chmod 0777`.\n\n/var/lib/peart/evidence holds the originals.\n",
		},
		{
			name: "a mode at the end of a paragraph and a heading naming a governed path",
			page: "The old mode was `chmod 0777`\n## /var/lib/peart/evidence\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, en, pt := modesTree(t, sourceFixture, sourceFixture,
				map[string]string{"handbook/operations/zz.md": tc.page})
			err := runInTree(t, root, en, pt)
			if len(tc.wantErr) == 0 {
				if err != nil {
					t.Fatalf("runHandbookModesCheck = %v, want no error", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("runHandbookModesCheck = nil, want an error mentioning %v", tc.wantErr)
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the failure does not mention %q:\n%v", want, err)
				}
			}
		})
	}
}

// TestHandbookModesCheckSourcesMustAgree is contract 5: the two language pages are one source, and a
// reader following either has to end up with the same installation.
func TestHandbookModesCheckSourcesMustAgree(t *testing.T) {
	t.Run("a mode that differs between the languages", func(t *testing.T) {
		drifted := strings.Replace(sourceFixture, "-m 2750 /var/lib/peart/work",
			"-m 2770 /var/lib/peart/work", 1)
		root, en, pt := modesTree(t, sourceFixture, drifted, map[string]string{
			"handbook/operations/zz.md": "nothing here\n",
		})
		err := runInTree(t, root, en, pt)
		if err == nil {
			t.Fatal("the two sources install different modes for the same directory and the check passed")
		}
		for _, want := range []string{"do not install the same thing", "/var/lib/peart/work", "2750", "2770"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("the failure does not mention %q:\n%v", want, err)
			}
		}
	})

	t.Run("a directory only one language installs", func(t *testing.T) {
		shorter := strings.Replace(sourceFixture,
			"sudo install -d -o peart -g peart-work   -m 2750 /var/lib/peart/work\n", "", 1)
		root, en, pt := modesTree(t, sourceFixture, shorter, map[string]string{
			"handbook/operations/zz.md": "nothing here\n",
		})
		err := runInTree(t, root, en, pt)
		if err == nil {
			t.Fatal("one source installs a directory the other does not and the check passed")
		}
		if !strings.Contains(err.Error(), "only by the English page") {
			t.Errorf("the failure does not say which page the pair is missing from:\n%v", err)
		}
	})
}

// TestHandbookModesCheckFailsClosed covers every way the check could end up with nothing to judge.
// Nothing to judge is not the same as nothing wrong.
func TestHandbookModesCheckFailsClosed(t *testing.T) {
	cases := []struct {
		name     string
		sourceEN string
		sourcePT string
		wantErr  string
	}{
		{
			name:     "the English source has no install -d line",
			sourceEN: "# Permissions\n\nNothing installs anything here.\n",
			sourcePT: sourceFixture,
			wantErr:  "yielded no 'sudo install -d",
		},
		{
			name:     "the Portuguese source has no install -d line",
			sourceEN: sourceFixture,
			sourcePT: "# Permissoes\n\nNada aqui.\n",
			wantErr:  "yielded no 'sudo install -d",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, en, pt := modesTree(t, tc.sourceEN, tc.sourcePT, map[string]string{
				"handbook/operations/zz.md": "sudo chmod 0777 /var/lib/peart/evidence\n",
			})
			err := runInTree(t, root, en, pt)
			if err == nil {
				t.Fatalf("the source yields nothing and the check passed, over a page that states 0777")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("the failure does not mention %q:\n%v", tc.wantErr, err)
			}
		})
	}

	t.Run("the source page is gone", func(t *testing.T) {
		root, en, pt := modesTree(t, sourceFixture, sourceFixture, map[string]string{
			"handbook/operations/zz.md": "nothing\n",
		})
		if err := os.Remove(en); err != nil {
			t.Fatalf("remove the source: %v", err)
		}
		err := runInTree(t, root, en, pt)
		if err == nil || !strings.Contains(err.Error(), "is missing") {
			t.Errorf("runHandbookModesCheck = %v, want it to say the source is missing", err)
		}
	})

	t.Run("no handbook page matches", func(t *testing.T) {
		root, en, pt := modesTree(t, sourceFixture, sourceFixture, nil)
		cwd, _ := os.Getwd()
		if err := os.Chdir(root); err != nil {
			t.Fatalf("chdir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chdir(cwd) })
		err := runHandbookModesCheck(
			"handbook/installation/configuration.md", "handbook/installation/configuration.pt.md",
			"handbook/nothing-here/*.md")
		if err == nil || !strings.Contains(err.Error(), "matched no page") {
			t.Errorf("runHandbookModesCheck = %v, want it to refuse an empty sweep", err)
		}
		_ = en
		_ = pt
	})
}

// TestHandbookModesCheckAgainstTheRealHandbook is the check run where it will actually run: this
// repository's own source pages and all its handbook pages, which is the half a fixture cannot cover.
func TestHandbookModesCheckAgainstTheRealHandbook(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(filepath.Join("..", "..")); err != nil {
		t.Fatalf("chdir to the repository root: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	if err := runHandbookModesCheck(sourcePageEN, sourcePagePT, handbookGlob); err != nil {
		t.Errorf("the committed handbook states a mode the committed install does not create: %v", err)
	}
}
