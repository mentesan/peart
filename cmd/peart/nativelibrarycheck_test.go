// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFile puts one throwaway declarant on disk and returns its path.
func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

const (
	// goodDockerfile is the shape the real one carries: the install and the cache removal on one
	// logical line, joined by backslash, with the trailing `&& rm -rf` that must not be read as
	// package names.
	goodDockerfile = `FROM python:3.12-slim

RUN apt-get update && apt-get install --no-install-recommends -y \
        libpango-1.0-0 \
        libharfbuzz0b \
    && rm -rf /var/lib/apt/lists/*
`
	// goodWorkflow writes the same list on one line inside a run block, with a shell comment the
	// reader has to drop before it counts anything.
	goodWorkflow = `name: ci
on: push
jobs:
  render:
    runs-on: ubuntu-latest
    steps:
      - name: Native libraries
        run: |
          # apt-get install libmentioned-in-a-comment0
          sudo apt-get update
          sudo apt-get install -y --no-install-recommends \
            libpango-1.0-0 libharfbuzz0b
`
	// goodPage writes it in a fenced code block, with a package named in prose outside the fence
	// that must not be read, and a second interpreter package the extras file declares out.
	goodPage = "# Prerequisites\n\nProse naming libprose-only0 that nobody runs.\n\n```\n" +
		"sudo apt-get install --no-install-recommends \\\n" +
		"    python3 \\\n" +
		"    libpango-1.0-0 libharfbuzz0b\n```\n"
)

// tree writes one whole set of declarants and returns the paths runNativeLibraryCheck takes.
func tree(t *testing.T, dockerfile, workflow, page string) (string, string, []string) {
	t.Helper()
	dir := t.TempDir()
	d := writeFile(t, dir, "Dockerfile", dockerfile)
	workflows := filepath.Join(dir, "workflows")
	writeFile(t, workflows, "ci.yml", workflow)
	p := writeFile(t, dir, "page.md", page)
	return d, workflows, []string{p}
}

func TestNativeLibraryCheckReadsAllThreeFormsAndAgrees(t *testing.T) {
	d, w, pages := tree(t, goodDockerfile, goodWorkflow, goodPage)
	extras := writeFile(t, t.TempDir(), ".extras", "python3\tthe host install needs the interpreter\n")
	var out strings.Builder
	if err := runNativeLibraryCheck(d, w, extras, pages, &out); err != nil {
		t.Fatalf("runNativeLibraryCheck: %v", err)
	}
	got := out.String()
	for _, want := range []string{
		"3 declarant(s) agree on 2 native library package(s): libharfbuzz0b libpango-1.0-0",
		"1 declared outside the set",
		"outside the set by declaration",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("census does not contain %q:\n%s", want, got)
		}
	}
	// The counts are the part that distinguishes reading from not reading, so they are asserted and
	// not only the colour: prose outside the fence and a package inside a shell comment are the two
	// things a text sweep would have counted.
	if strings.Contains(got, "libprose-only0") || strings.Contains(got, "libmentioned-in-a-comment0") {
		t.Errorf("a package outside a code fence or inside a comment was counted:\n%s", got)
	}
}

func TestNativeLibraryCheckRefusesDisagreement(t *testing.T) {
	tests := []struct {
		name       string
		dockerfile string
		workflow   string
		page       string
		want       []string
	}{
		{
			name:       "a package the workflow installs and the others do not",
			dockerfile: goodDockerfile,
			workflow:   strings.Replace(goodWorkflow, "libharfbuzz0b", "libharfbuzz0b libmadeup0", 1),
			page:       goodPage,
			want: []string{
				"do not name the same set", "cannot know which of them is wrong",
				"does not name: libmadeup0", "Dockerfile", "ci.yml", "page.md",
			},
		},
		{
			name:       "a package the Dockerfile stopped installing",
			dockerfile: strings.Replace(goodDockerfile, "        libharfbuzz0b \\\n", "", 1),
			workflow:   goodWorkflow,
			page:       goodPage,
			want:       []string{"do not name the same set", "does not name: libharfbuzz0b", "Dockerfile"},
		},
		{
			name:       "a package only the page installs",
			dockerfile: goodDockerfile,
			workflow:   goodWorkflow,
			page:       strings.Replace(goodPage, "libharfbuzz0b\n", "libharfbuzz0b libextra0\n", 1),
			want:       []string{"do not name the same set", "does not name: libextra0", "page.md"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, w, pages := tree(t, tt.dockerfile, tt.workflow, tt.page)
			extras := writeFile(t, t.TempDir(), ".extras", "python3\tthe host needs the interpreter\n")
			err := runNativeLibraryCheck(d, w, extras, pages, &strings.Builder{})
			if err == nil {
				t.Fatal("the declarants disagree and the check passed")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("refusal does not mention %q:\n%v", want, err)
				}
			}
			// It names both sets and decides neither: the message must not tell anybody which list
			// to believe, because that is intent and no sweep holds the evidence for it.
			for _, forbidden := range []string{"is correct", "is right", "should be"} {
				if strings.Contains(err.Error(), forbidden) {
					t.Errorf("refusal decides which list is right (%q):\n%v", forbidden, err)
				}
			}
		})
	}
}

func TestNativeLibraryCheckFailsClosed(t *testing.T) {
	good := "python3\tthe host install needs the interpreter\n"
	tests := []struct {
		name       string
		dockerfile string
		workflow   string
		page       string
		extras     string
		absent     string
		want       string
	}{
		{
			name:   "a declarant that is not there",
			absent: "dockerfile",
			want:   "read",
		},
		{
			// Measured, and not the refusal predicted for it: dropping the backslash after -y leaves
			// the install invocation on a line of its own with its arguments on the next, so what
			// this check reads is an invocation naming nothing, never no invocation at all. The two
			// refusals are both fail-closed and they say different things; this is the one that fires.
			name:       "a Dockerfile whose continuation line was broken",
			dockerfile: strings.Replace(goodDockerfile, "-y \\\n", "-y\n", 1),
			want:       "name no package at all",
		},
		{
			name:       "a Dockerfile that sets its own escape character",
			dockerfile: "# escape=`\n" + goodDockerfile,
			want:       "escape character",
		},
		{
			name: "a page with no code fence at all",
			page: "# Prerequisites\n\nProse saying sudo apt-get install libpango-1.0-0 and no fence.\n",
			want: "declares no install invocation this check can read",
		},
		{
			name:     "an install invocation that names no package",
			page:     "# Prerequisites\n\n```\nsudo apt-get install --no-install-recommends\n```\n",
			want:     "name no package at all",
			absent:   "",
			workflow: goodWorkflow,
		},
		{
			name: "a token that is neither a flag nor a package name",
			page: "# Prerequisites\n\n```\nsudo apt-get install libpango-1.0-0 $PACKAGES\n```\n",
			want: "neither a flag nor a Debian package name",
		},
		{
			name:   "a workflow directory with no file in it",
			absent: "workflows",
			want:   "no workflow file was read",
		},
		{
			name:     "a workflow tree where nothing installs anything",
			workflow: strings.Replace(goodWorkflow, "sudo apt-get install", "sudo true install", 1),
			want:     "installs a package, where one used to",
		},
		{
			name:   "a declared package no declarant installs",
			extras: "python3\tthe interpreter\nlibneveranywhere0\tnobody installs this\n",
			want:   "A declaration that corresponds to nothing forgives nothing",
		},
		{
			name:   "a declaration with no reason",
			extras: "python3\n",
			want:   "A declaration without a reason is a suppression",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dockerfile, workflow, page := tt.dockerfile, tt.workflow, tt.page
			if dockerfile == "" {
				dockerfile = goodDockerfile
			}
			if workflow == "" {
				workflow = goodWorkflow
			}
			if page == "" {
				page = goodPage
			}
			d, w, pages := tree(t, dockerfile, workflow, page)
			extras := writeFile(t, t.TempDir(), ".extras", tt.extras)
			if tt.extras == "" {
				extras = writeFile(t, t.TempDir(), ".extras", good)
			}
			switch tt.absent {
			case "dockerfile":
				d = filepath.Join(t.TempDir(), "absent", "Dockerfile")
			case "workflows":
				w = filepath.Join(t.TempDir(), "empty-workflows")
				if err := os.MkdirAll(w, 0o700); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
			}
			err := runNativeLibraryCheck(d, w, extras, pages, &strings.Builder{})
			if err == nil {
				t.Fatal("the input could not be read and the check passed, which is the empty set" +
					" agreeing with the empty set")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("refusal does not mention %q:\n%v", tt.want, err)
			}
		})
	}
}

// TestNativeLibraryCheckRefusesASingleDeclarant measures this check's own failure mode, the one
// site-address-check wrote down first: a guard over one declarant is satisfied by the very thing it
// judges, and would stay green for ever.
func TestNativeLibraryCheckRefusesASingleDeclarant(t *testing.T) {
	dir := t.TempDir()
	d := writeFile(t, dir, "Dockerfile", goodDockerfile)
	workflows := filepath.Join(dir, "workflows")
	writeFile(t, workflows, "ci.yml", goodWorkflow)
	extras := writeFile(t, t.TempDir(), ".extras", "")
	// No pages, and a workflow tree is still a declarant, so two remain: that passes.
	if err := runNativeLibraryCheck(d, workflows, extras, nil, &strings.Builder{}); err != nil {
		t.Fatalf("two declarants and a disagreement-free tree: %v", err)
	}
	// With the workflow half removed there is one left, and one is not a comparison.
	bare := filepath.Join(dir, "no-workflows")
	if err := os.MkdirAll(bare, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, bare, "other.yml", "name: other\non: push\njobs:\n  x:\n    steps:\n      - run: true\n")
	err := runNativeLibraryCheck(d, bare, extras, nil, &strings.Builder{})
	if err == nil {
		t.Fatal("a single declarant was compared with itself and passed")
	}
	if !strings.Contains(err.Error(), "installs a package, where one used to") {
		t.Errorf("refusal does not name the vanished declarant:\n%v", err)
	}
}

// TestNativeLibraryCheckReadsThisTree is the case that fails when a real declarant moves, and the
// one that proves the paths this subcommand defaults to are the paths the tree has.
func TestNativeLibraryCheckReadsThisTree(t *testing.T) {
	var out strings.Builder
	pages := make([]string, 0, len(nativeLibraryPages))
	for _, p := range nativeLibraryPages {
		pages = append(pages, filepath.Join("../..", p))
	}
	err := runNativeLibraryCheck(
		filepath.Join("../..", nativeLibraryDockerfile),
		filepath.Join("../..", nativeLibraryWorkflows),
		filepath.Join("../..", nativeLibraryExtras),
		pages, &out)
	if err != nil {
		t.Fatalf("this tree's own declarants: %v", err)
	}
	for _, want := range []string{
		"libpango-1.0-0", "libpangoft2-1.0-0", "libharfbuzz0b", "libharfbuzz-subset0",
		"fonts-dejavu-core", "prerequisites.md", "prerequisites.pt.md", "ci.yml", "Dockerfile",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the census of this tree does not mention %q:\n%s", want, out.String())
		}
	}
}
