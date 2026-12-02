// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The agreeing forms, written the two ways the tree actually writes them: four lines inside a fenced
// block on a page, and three inside a YAML comment. They have to compare equal, and the first
// extractor written for this population said they did not (task
// THE-DOCUMENTED-PROCEDURE-AGREES-WITH-ITSELF).
const (
	procedurePageBody = "# Verifying\n\n```\ncosign verify-blob \\\n" +
		"  --certificate-identity-regexp 'https://github.com/mentesan/peart/.*' \\\n" +
		"  --certificate-oidc-issuer https://token.actions.githubusercontent.com \\\n" +
		"  --bundle checksums.txt.bundle \\\n  checksums.txt\n```\n\n" +
		"And the image:\n\n```\ncosign verify \\\n" +
		"  --certificate-identity-regexp 'https://github.com/mentesan/peart/.*' \\\n" +
		"  --certificate-oidc-issuer https://token.actions.githubusercontent.com \\\n" +
		"  ghcr.io/mentesan/peart@<digest>\n```\n"

	procedureWorkflowBody = "name: release\njobs:\n  binaries:\n    steps:\n" +
		"      - name: Sign\n" +
		"        # Verify with:\n" +
		"        #   cosign verify-blob --certificate-identity-regexp " +
		"'https://github.com/mentesan/peart/.*' \\\n" +
		"        #     --certificate-oidc-issuer https://token.actions.githubusercontent.com \\\n" +
		"        #     --bundle checksums.txt.bundle checksums.txt\n" +
		"        run: cosign sign-blob --yes --bundle checksums.txt.bundle checksums.txt\n" +
		"      - name: Sign the image\n" +
		"        #   cosign verify --certificate-identity-regexp " +
		"'https://github.com/mentesan/peart/.*' \\\n" +
		"        #     --certificate-oidc-issuer https://token.actions.githubusercontent.com \\\n" +
		"        #     ghcr.io/mentesan/peart@<digest>\n" +
		"        run: cosign sign --yes ghcr.io/mentesan/peart@sha256:abc\n"

	// procedurePageDrifted is the same page with one flag changed back to the deprecated form, which
	// is the drift this guard exists to catch: one copy repaired, another left behind.
	procedurePageDrifted = "# Verifying\n\n```\ncosign verify-blob \\\n" +
		"  --certificate-identity-regexp 'https://github.com/mentesan/peart/.*' \\\n" +
		"  --certificate-oidc-issuer https://token.actions.githubusercontent.com \\\n" +
		"  --signature checksums.txt.sig --certificate checksums.txt.pem \\\n  checksums.txt\n```\n\n" +
		"And the image:\n\n```\ncosign verify \\\n" +
		"  --certificate-identity-regexp 'https://github.com/mentesan/peart/.*' \\\n" +
		"  --certificate-oidc-issuer https://token.actions.githubusercontent.com \\\n" +
		"  ghcr.io/mentesan/peart@<digest>\n```\n"

	// procedureDriftedCommand is the drifted page's blob command as the extractor normalises it, which
	// is what a declaration has to name.
	procedureDriftedCommand = "cosign verify-blob " +
		"--certificate-identity-regexp 'https://github.com/mentesan/peart/.*' " +
		"--certificate-oidc-issuer https://token.actions.githubusercontent.com " +
		"--signature checksums.txt.sig --certificate checksums.txt.pem checksums.txt"
)

// writeProcedureTree lays a case out on disk and returns the three paths the check takes. A nil
// entry for the variants file writes nothing, so "no declaration at all" is a case and not a blank
// file pretending to be one.
func writeProcedureTree(t *testing.T, pages map[string]string, workflows map[string]string,
	variants *string) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	handbook := filepath.Join(root, "handbook")
	flows := filepath.Join(root, "workflows")
	for dir, files := range map[string]map[string]string{handbook: pages, flows: workflows} {
		if files == nil {
			continue
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("make %s: %v", dir, err)
		}
		for name, body := range files {
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatalf("make %s: %v", filepath.Dir(path), err)
			}
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}
		}
	}
	declaration := filepath.Join(root, "variants")
	if variants != nil {
		// A declaration names the path the check reports, which here is inside the case's own temp
		// tree: the placeholder is what lets the case name the site without knowing that path.
		body := strings.ReplaceAll(*variants, "{{page}}",
			filepath.Join(handbook, "installation", "verifying.md"))
		if err := os.WriteFile(declaration, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", declaration, err)
		}
	}
	return handbook, flows, declaration
}

func TestDocumentedProcedureCheck(t *testing.T) {
	agreeingPages := map[string]string{
		"installation/verifying.md": procedurePageBody,
		"security/sdlc.md":          procedurePageBody,
	}
	agreeingWorkflows := map[string]string{"release.yml": procedureWorkflowBody}

	declaredDrift := "{{page}}\t" + procedureDriftedCommand +
		"\tthe page that teaches what the old form looked like, kept on purpose\n"
	emptyReason := "{{page}}\t" + procedureDriftedCommand + "\t\n"
	deadDeclaration := "{{page}}\tcosign verify-blob --gone\ta command no" +
		" page carries any more\n"

	for _, tc := range []struct {
		name        string
		pages       map[string]string
		workflows   map[string]string
		variants    *string
		wantRefusal bool
		wantSaid    []string
		why         string
	}{
		{
			name: "the two foldings of the same command agree", pages: agreeingPages,
			workflows: agreeingWorkflows,
			wantSaid:  []string{"3 file(s)", "verify-blob: 3 site(s)", "verify: 3 site(s)"},
			why: "a command folded over three lines in a YAML comment and four in a page is one" +
				" command, and a fixed-size window said otherwise",
		},
		{
			name: "one page drifted",
			pages: map[string]string{
				"installation/verifying.md": procedurePageDrifted,
				"security/sdlc.md":          procedurePageBody,
			},
			workflows: agreeingWorkflows, wantRefusal: true,
			wantSaid: []string{
				"do not agree", "2 different forms", "installation/verifying.md:4",
				"security/sdlc.md:4", "--signature checksums.txt.sig", "--bundle checksums.txt.bundle",
				"SAME thing, never whether",
			},
			why: "the red has to name the file, the line and both forms, and say that what it" +
				" compared was equality and not correctness",
		},
		{
			name: "empty directories", pages: map[string]string{}, workflows: map[string]string{},
			wantRefusal: true, wantSaid: []string{"read no page"},
			why: "a sweep over nothing cannot report that the procedure agrees with itself",
		},
		{
			name: "directories that do not exist", wantRefusal: true, wantSaid: []string{"read no page"},
			why: "a path that moved must refuse rather than report a green over zero files",
		},
		{
			name:  "a group with no site at all",
			pages: map[string]string{"installation/verifying.md": "# Verifying\n\nNothing here.\n"},
			workflows: map[string]string{
				"release.yml": "name: release\njobs:\n  binaries:\n    steps:\n      - run: true\n",
			},
			wantRefusal: true, wantSaid: []string{"no site documents", "cosign verify-blob"},
			why: "agreement reported over zero copies of a command is the shape action-pin-check" +
				" refuses, one group at a time",
		},
		{
			name: "a declared variant", pages: map[string]string{
				"installation/verifying.md": procedurePageDrifted,
				"security/sdlc.md":          procedurePageBody,
			},
			workflows: agreeingWorkflows, variants: &declaredDrift,
			wantSaid: []string{"1 declared variant(s)"},
			why:      "a deliberate difference is declared in a versioned file, never excepted in code",
		},
		{
			name: "an undeclared variant at the same site", pages: map[string]string{
				"installation/verifying.md": procedurePageDrifted,
				"security/sdlc.md":          procedurePageBody,
			},
			workflows: agreeingWorkflows, variants: &deadDeclaration, wantRefusal: true,
			wantSaid: []string{"do not agree", "outlived what it forgave"},
			why: "the declaration covers one exact command at one exact path, and a different" +
				" difference at that same path is not covered",
		},
		{
			name: "a declaration with no reason", pages: agreeingPages, workflows: agreeingWorkflows,
			variants: &emptyReason, wantRefusal: true,
			wantSaid: []string{"empty field", "reason is the"},
			why:      "a declaration whose reason nobody wrote is an exception with extra steps",
		},
		{
			name: "a declaration that forgives nothing", pages: agreeingPages,
			workflows: agreeingWorkflows, variants: &deadDeclaration, wantRefusal: true,
			wantSaid: []string{"outlived what it forgave"},
			why:      "the declaration only shrinks, which is the symmetry .line-length-allow lacks",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handbook, workflows, variants := writeProcedureTree(t, tc.pages, tc.workflows, tc.variants)
			var out bytes.Buffer
			err := runDocumentedProcedureCheck(handbook, workflows, variants, &out)
			said := out.String()
			if err != nil {
				said += err.Error()
			}
			if (err != nil) != tc.wantRefusal {
				t.Fatalf("refused = %t, want %t: %s\n%s", err != nil, tc.wantRefusal, tc.why, said)
			}
			for _, want := range tc.wantSaid {
				if !strings.Contains(said, want) {
					t.Errorf("the output never says %q: %s\n%s", want, tc.why, said)
				}
			}
		})
	}
}

// TestDocumentedProcedureGroupsDoNotOverlap is the separation between the two heads, which matters
// because one is a prefix of the other: a verify-blob site counted as a verify site would make the
// image group's forms disagree for a reason that is not in any file.
func TestDocumentedProcedureGroupsDoNotOverlap(t *testing.T) {
	for _, tc := range []struct {
		line string
		want string
		ok   bool
	}{
		{line: "cosign verify-blob \\", want: "verify-blob", ok: true},
		{line: "cosign verify \\", want: "verify", ok: true},
		{line: "  #   cosign verify-blob --bundle x y", want: "verify-blob", ok: true},
		{line: "cosign verify-bundle x", ok: false},
		{line: "cosign sign-blob --bundle x y", ok: false},
		{line: "run: cosign verify ghcr.io/x@sha256:abc", ok: false},
	} {
		t.Run(tc.line, func(t *testing.T) {
			group, ok := procedureGroupOf(stripCommentMarker(tc.line))
			if ok != tc.ok {
				t.Fatalf("matched = %t, want %t (group %q)", ok, tc.ok, group.name)
			}
			if ok && group.name != tc.want {
				t.Errorf("group = %q, want %q", group.name, tc.want)
			}
		})
	}
}
