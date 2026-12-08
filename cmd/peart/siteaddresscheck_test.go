// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// writeSiteAddressTree writes files into a temporary directory and returns their paths in the order
// given, which is the order `git ls-files` would hand the check.
func writeSiteAddressTree(t *testing.T, files [][2]string) []string {
	t.Helper()
	dir := t.TempDir()
	paths := make([]string, 0, len(files))
	for _, f := range files {
		p := filepath.Join(dir, f[0])
		if err := os.WriteFile(p, []byte(f[1]), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
		paths = append(paths, p)
	}
	return paths
}

// The three declarations as this tree writes them, each in the form its own recogniser requires.
const (
	agreeingMkdocs   = "site_name: PEART\nsite_url: https://docs.example.org/\nrepo_url: https://github.com/x/y\n"
	agreeingMakefile = "SITE_STAMP_URL ?= https://docs.example.org/version.json\n"
	agreeingMarkdown = "Read [docs.example.org](https://docs.example.org/), or the\n" +
		"[release page](https://github.com/x/y/releases) for binaries.\n"
)

// TestSiteAddressCheckAgreesWhenEveryDeclarantDoes is the green case, and it asserts the census
// rather than only the exit: the numbers on that line are what a later reader uses to notice that a
// recogniser stopped matching, so a green line without them would say less than it looks like.
func TestSiteAddressCheckAgreesWhenEveryDeclarantDoes(t *testing.T) {
	paths := writeSiteAddressTree(t, [][2]string{
		{"mkdocs.yml", agreeingMkdocs},
		{"Makefile", agreeingMakefile},
		{"README.md", agreeingMarkdown},
	})
	var out strings.Builder
	if err := judgeSiteAddress(paths, siteAddressForms, &out); err != nil {
		t.Fatalf("judgeSiteAddress() = %v, want nil", err)
	}
	for _, want := range []string{
		"3 declaration(s) in 3 file(s) agree on https://docs.example.org",
		"mkdocs site_url, 1 declaration(s) in 1 file(s)",
		"Makefile SITE_STAMP_URL, 1 declaration(s) in 1 file(s)",
		"self-titled Markdown link, 1 declaration(s) in 1 file(s)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("the green line does not carry %q: %q", want, out.String())
		}
	}
	if strings.Contains(out.String(), "github.com") {
		t.Fatalf("a link whose text is prose was read as a declaration of the address: %q", out.String())
	}
}

// TestSiteAddressCheckRefusesTwoDifferentAddressesWhicheverMoved is the property the task asks for
// in both directions: the check has no preferred declarant, so each of the three is made to move
// alone and the refusal has to name the pair and both values every time.
//
// Naming both is what makes the red actionable. Which address is right is a judgement about which
// edit was finished, and a message that printed one of them would be choosing for the reader.
func TestSiteAddressCheckRefusesTwoDifferentAddressesWhicheverMoved(t *testing.T) {
	const moved = "https://handbook.example.net"
	cases := []struct {
		name      string
		files     [][2]string
		wantFile  string
		wantMoved string
	}{
		{
			name: "mkdocs moved alone",
			files: [][2]string{
				{"mkdocs.yml", "site_url: " + moved + "/\n"},
				{"Makefile", agreeingMakefile},
				{"README.md", agreeingMarkdown},
			},
			wantFile:  "mkdocs.yml",
			wantMoved: moved + "/",
		},
		{
			name: "the Makefile moved alone",
			files: [][2]string{
				{"mkdocs.yml", agreeingMkdocs},
				{"Makefile", "SITE_STAMP_URL ?= " + moved + "/version.json\n"},
				{"README.md", agreeingMarkdown},
			},
			wantFile:  "Makefile",
			wantMoved: moved + "/version.json",
		},
		{
			name: "the prose moved alone",
			files: [][2]string{
				{"mkdocs.yml", agreeingMkdocs},
				{"Makefile", agreeingMakefile},
				{"README.md", "Read [handbook.example.net](" + moved + "/) for the handbook.\n"},
			},
			wantFile:  "README.md",
			wantMoved: moved + "/",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			paths := writeSiteAddressTree(t, tc.files)
			err := judgeSiteAddress(paths, siteAddressForms, &strings.Builder{})
			if err == nil {
				t.Fatal("judgeSiteAddress() = nil, want a refusal")
			}
			for _, want := range []string{
				"2 different addresses are declared",
				"https://docs.example.org",
				moved,
				tc.wantFile,
				tc.wantMoved,
			} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("the refusal does not name %q: %v", want, err)
				}
			}
		})
	}
}

// TestSiteAddressCheckRefusesWhatItCouldNotMeasure covers the directions in which a sweep can
// report an agreement it never made. Each one is a way of reading nothing, and reading nothing is
// what this check may never call agreement.
func TestSiteAddressCheckRefusesWhatItCouldNotMeasure(t *testing.T) {
	cases := []struct {
		name  string
		files [][2]string
		forms []siteAddressForm
		want  string
	}{
		{
			name:  "no form to recognise anything with",
			files: [][2]string{{"mkdocs.yml", agreeingMkdocs}, {"Makefile", agreeingMakefile}},
			forms: nil,
			want:  "no form was given",
		},
		{
			name:  "a form whose domain holds no file",
			files: [][2]string{{"mkdocs.yml", agreeingMkdocs}, {"README.md", agreeingMarkdown}},
			forms: siteAddressForms,
			want:  "no file in this tree is in the domain of the Makefile SITE_STAMP_URL form",
		},
		{
			name: "a form that matches nothing where it used to",
			files: [][2]string{
				{"mkdocs.yml", "site_name: PEART\n"},
				{"Makefile", agreeingMakefile},
				{"README.md", agreeingMarkdown},
			},
			forms: siteAddressForms,
			want:  "the mkdocs site_url form matched nothing in 1 file(s) of its domain",
		},
		{
			name:  "one declarant left, which cannot be compared with anything",
			files: [][2]string{{"mkdocs.yml", agreeingMkdocs}},
			forms: siteAddressForms[:1],
			want:  "only 1 file(s) declare the site's address",
		},
		{
			name:  "a declaration that is not an address",
			files: [][2]string{{"mkdocs.yml", "site_url: /handbook/\n"}, {"Makefile", agreeingMakefile}},
			forms: siteAddressForms,
			want:  "carries no address to compare",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			paths := writeSiteAddressTree(t, tc.files)
			err := judgeSiteAddress(paths, tc.forms, &strings.Builder{})
			if err == nil {
				t.Fatal("judgeSiteAddress() = nil, want a refusal")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("the refusal does not say %q: %v", tc.want, err)
			}
		})
	}
}

// TestSiteAddressPathListRefusesAnEmptySweep holds the half that runs before any file is read: the
// list arrives on stdin, and an empty one is the sweep being broken rather than a tree in which
// everybody agrees.
func TestSiteAddressPathListRefusesAnEmptySweep(t *testing.T) {
	cases := []struct {
		name           string
		in             string
		zeroTerminated bool
		wantPaths      []string
		wantErr        string
	}{
		{name: "nothing at all", in: "", wantErr: "no paths arrived on stdin"},
		{name: "only blank lines", in: "\n  \n\n", wantErr: "no paths arrived on stdin"},
		{name: "one path per line", in: "mkdocs.yml\nREADME.md\n", wantPaths: []string{"mkdocs.yml", "README.md"}},
		{
			name:           "NUL separated, as git ls-files -z writes them",
			in:             "mkdocs.yml\x00README.md\x00",
			zeroTerminated: true,
			wantPaths:      []string{"mkdocs.yml", "README.md"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			paths, err := readSiteAddressPaths(strings.NewReader(tc.in), tc.zeroTerminated)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("readSiteAddressPaths() = %v, %v, want an error saying %q", paths, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("readSiteAddressPaths() = %v, want nil", err)
			}
			if strings.Join(paths, "|") != strings.Join(tc.wantPaths, "|") {
				t.Fatalf("readSiteAddressPaths() = %v, want %v", paths, tc.wantPaths)
			}
		})
	}
}

// TestSelfTitledLinkRecogniserReadsOnlyDeclarations is the recogniser whose domain is prose, where a
// false positive is a red somebody has to argue with. The form it requires is narrow on purpose:
// the visible text begins with the host the link points at, which is how a page states an address
// rather than merely linking somewhere.
func TestSelfTitledLinkRecogniserReadsOnlyDeclarations(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		found []string
	}{
		{name: "the bare host as its own text", text: "[docs.example.org](https://docs.example.org/)",
			found: []string{"https://docs.example.org/"}},
		{name: "host and path as its own text", text: "[docs.example.org/pt/](https://docs.example.org/pt/)",
			found: []string{"https://docs.example.org/pt/"}},
		{name: "prose as the text", text: "[the handbook](https://docs.example.org/)", found: nil},
		{name: "a repository link", text: "[releases](https://github.com/x/y/releases)", found: nil},
		{name: "another host named in the text", text: "[docs.example.org](https://evil.example/)", found: nil},
		{name: "a relative link", text: "[installation](installation/direct/)", found: nil},
		{name: "an inline code span, not a link", text: "`https://docs.example.org/`", found: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, m := range findSelfTitledLinks(tc.text) {
				got = append(got, m.raw)
			}
			if strings.Join(got, "|") != strings.Join(tc.found, "|") {
				t.Fatalf("findSelfTitledLinks(%q) = %v, want %v", tc.text, got, tc.found)
			}
		})
	}
}

// proseLinkTree is the three agreeing declarations plus one line of prose carrying the link under
// test, which is how this tree writes a link to a page of the site.
func proseLinkTree(t *testing.T, prose string) []string {
	t.Helper()
	return writeSiteAddressTree(t, [][2]string{
		{"mkdocs.yml", agreeingMkdocs},
		{"Makefile", agreeingMakefile},
		{"README.md", agreeingMarkdown + prose},
	})
}

// TestSiteLinkAssertionRefusesALinkNobodyDeclared is the second assertion, and the table is built
// around its two boundaries. One is what counts as the site: the declared host, a subdomain of it
// and another port are in, while a host that merely ends in the declared one without the dot is
// out, which is the suffix bug this rule is written to avoid. The other is what counts as agreement:
// the origin, so a scheme downgrade on the right host is a refusal and not a pass.
func TestSiteLinkAssertionRefusesALinkNobodyDeclared(t *testing.T) {
	cases := []struct {
		name    string
		prose   string
		refuses bool
		wants   []string
	}{
		{
			name:    "the declared host, downgraded to http",
			prose:   "Read [Direct install](http://docs.example.org/installation/direct/) first.\n",
			refuses: true,
			wants: []string{"an address nobody declared", "README.md:",
				"http://docs.example.org", "https://docs.example.org"},
		},
		{
			name:    "a subdomain of the declared host",
			prose:   "Read [Direct install](https://handbook.docs.example.org/install/) first.\n",
			refuses: true,
			wants:   []string{"an address nobody declared", "https://handbook.docs.example.org"},
		},
		{
			name:    "the declared host on another port",
			prose:   "Read [Direct install](https://docs.example.org:8443/install/) first.\n",
			refuses: true,
			wants:   []string{"an address nobody declared", "https://docs.example.org:8443"},
		},
		{
			name:    "a host that ends in the declared one without the dot",
			prose:   "Read [somewhere else](https://notdocs.example.org/install/) first.\n",
			refuses: false,
		},
		{
			name:    "another host entirely",
			prose:   "Read the [releases page](https://github.com/x/y/releases) first.\n",
			refuses: false,
		},
		{
			name:    "the declared address, written in prose",
			prose:   "Read [Direct install](https://docs.example.org/installation/direct/) first.\n",
			refuses: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out strings.Builder
			err := judgeSiteAddress(proseLinkTree(t, c.prose), siteAddressForms, &out)
			if !c.refuses {
				if err != nil {
					t.Fatalf("this link is not this assertion's business, and it spoke: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("a link nobody declared passed:\n%s", out.String())
			}
			for _, want := range c.wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not say %q:\n%v", want, err)
				}
			}
			if !regexp.MustCompile(`README\.md:\d+`).MatchString(err.Error()) {
				t.Errorf("the refusal names no line, so nobody can find the link:\n%v", err)
			}
		})
	}
}

// TestSiteLinkAssertionRefusesWhatItCouldNotMeasure covers the two ways this assertion can read
// nothing and call that agreement. Both go through judgeSiteLinks directly, because neither is
// reachable through a tree that satisfies the first assertion: the declarations are themselves
// links to the site, so a tree that passes the first always carries at least one.
func TestSiteLinkAssertionRefusesWhatItCouldNotMeasure(t *testing.T) {
	t.Run("not one file carries a link to the site", func(t *testing.T) {
		paths := writeSiteAddressTree(t, [][2]string{
			{"a.txt", "this file names no address at all\n"},
			{"b.txt", "and neither does this one\n"},
		})
		_, err := judgeSiteLinks(paths, "https://docs.example.org")
		if err == nil {
			t.Fatal("a sweep that found no link reported agreement it never measured")
		}
		if !strings.Contains(err.Error(), "recogniser is broken") {
			t.Errorf("the refusal does not say the recogniser is what broke:\n%v", err)
		}
	})
	t.Run("the declared address carries no host", func(t *testing.T) {
		paths := writeSiteAddressTree(t, [][2]string{{"a.md", agreeingMarkdown}})
		_, err := judgeSiteLinks(paths, "not-an-origin")
		if err == nil {
			t.Fatal("an address with no host left this assertion with nothing to compare against")
		}
		if !strings.Contains(err.Error(), "no host to compare links against") {
			t.Errorf("the refusal does not name what is missing:\n%v", err)
		}
	})
}

// TestSiteAddressCheckReadsThisTree runs both assertions over the repository itself, through the
// same domain the Makefile target gives them: `git ls-files`, and never a directory walk, because a
// walk would read the untracked files this check is not responsible for, including the gate's own
// logs, which quote both a declared and a mutated address by the time anybody runs this.
func TestSiteAddressCheckReadsThisTree(t *testing.T) {
	const root = "../.."
	// Every argument a literal, so this needs no gosec exemption to say what it obviously is.
	listed, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Fatalf("list this tree's files: %v", err)
	}
	var paths []string
	for _, p := range strings.Split(string(listed), "\x00") {
		if p != "" {
			paths = append(paths, filepath.Join(root, p))
		}
	}
	if len(paths) == 0 {
		t.Fatal("git listed no file, so this case would judge nothing")
	}
	var out strings.Builder
	if err := judgeSiteAddress(paths, siteAddressForms, &out); err != nil {
		t.Fatalf("this tree does not satisfy both assertions: %v", err)
	}
	for _, want := range []string{"declaration(s) in", "link(s) to the site in"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the green output is missing %q, so one assertion did not report:\n%s", want, out.String())
		}
	}
}
