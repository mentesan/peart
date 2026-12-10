// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// manifestFile writes one throwaway manifest and returns its path.
func manifestFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "MANIFEST.md")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	return path
}

// litSHA and reactiveSHA are the integrity values the real tables carry for the two Lit packages.
// They sit on lines of their own because the value alone is 95 columns, so a row that spells one
// out inline cannot fit the limit.
const litSHA = "sha512-fycuvZg/hkpozL00lm1pEJH5nN/lr9ZXd6mJI2HSN4+Bzc+LDNdEApJ6HFbPkdFNHLvOplIIuJvxkS4XUxqirw=="

const reactiveSHA = "sha512-pbCDiVMnne1lYUIaYNN5wrwQXDtHaYtg7YEFPeW+hws6U47WeFvISGUWekPGKWOP1ygrs0ef0o1VJMk1exos5A=="

// manifestRow renders one table row in the shape both real manifests carry, with the backticks the
// name and the integrity cell wear. Composed rather than written out, so the fixture and the rows
// the fail-closed cases build below are the same shape read from one place.
func manifestRow(name, version, integrity string) string {
	return "| `" + name + "` | " + version + " | `" + integrity + "` |\n"
}

// oneTable is a manifest in the shape both real ones carry: prose, a heading, the header row, the
// separator, and the rows. Everything but the rows has to survive being read without contributing a
// package, which is the property the header and separator cases below measure.
var oneTable = `# Vendored front-end dependencies

Prose about why only these files, with a table-looking | pipe | in it.

## Lit 3.3.3 (BSD-3-Clause)

| npm package | version | integrity (npm registry ` + "`dist.integrity`" + `) |
|---|---|---|
` + manifestRow("lit", "3.3.3", litSHA) + manifestRow("@lit/reactive-element", "2.1.2", reactiveSHA)

func TestReadFrontendManifestReadsTheRowsAndNothingElse(t *testing.T) {
	got, err := readFrontendManifests([]string{manifestFile(t, oneTable)})
	if err != nil {
		t.Fatalf("readFrontendManifests: %v", err)
	}
	want := []string{"@lit/reactive-element 2.1.2", "lit 3.3.3"}
	if len(got) != len(want) {
		t.Fatalf("read %d package(s) (%v), want %d: the header row, the separator and the prose must"+
			" not contribute a package", len(got), got, len(want))
	}
	for i, w := range want {
		if got[i].String() != w {
			t.Errorf("package %d = %q, want %q", i, got[i].String(), w)
		}
	}
}

func TestFrontendPackagePURL(t *testing.T) {
	tests := []struct {
		name string
		pkg  frontendPackage
		want string
	}{
		{
			name: "an unscoped package",
			pkg:  frontendPackage{Name: "lit", Version: "3.3.3"},
			want: "pkg:npm/lit@3.3.3",
		},
		{
			// The scope is a purl namespace and its @ is percent-encoded. OSV does not resolve the
			// unencoded form, so getting this wrong is a package silently never asked about.
			name: "a scoped package encodes the scope's own at sign",
			pkg:  frontendPackage{Name: "@lit/reactive-element", Version: "2.1.2"},
			want: "pkg:npm/%40lit/reactive-element@2.1.2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.pkg.PURL(); got != tt.want {
				t.Errorf("PURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReadFrontendManifestsKeepsOnePairAndNamesEveryDeclarant(t *testing.T) {
	first := manifestFile(t, oneTable)
	second := manifestFile(t, oneTable)
	got, err := readFrontendManifests([]string{first, second})
	if err != nil {
		t.Fatalf("readFrontendManifests: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("read %d package(s) (%v), want 2: the same pair in both trees is one package", len(got), got)
	}
	for _, p := range got {
		if len(p.Sources) != 2 || p.Sources[0] != first || p.Sources[1] != second {
			t.Errorf("%s sources = %v, want both manifests in the order read", p, p.Sources)
		}
	}
}

func TestReadFrontendManifestsFailsClosed(t *testing.T) {
	row := func(name, version string) string { return manifestRow(name, version, litSHA) }
	tests := []struct {
		name string
		// body is written to a throwaway manifest unless path is set.
		body string
		path string
		none bool
		// withGood reads body alongside a manifest that does parse, which is the shape that makes
		// the per-file refusal the only thing in the way: with rows coming from the other file, the
		// inventory is not empty, so the refusal over the whole set never fires.
		withGood bool
		want     string
	}{
		{
			name: "no manifest named at all",
			none: true,
			want: "no manifest was named",
		},
		{
			name: "a manifest that is not there",
			path: filepath.Join(t.TempDir(), "absent", "MANIFEST.md"),
			want: "read vendor manifest",
		},
		{
			name: "a manifest in which no row matched",
			body: "# Vendored front-end dependencies\n\nProse, a | pipe | or two, and no table.\n",
			want: "declares no vendored package",
		},
		{
			name: "a manifest holding only the header and the separator",
			body: "| npm package | version | integrity |\n|---|---|---|\n",
			want: "declares no vendored package",
		},
		{
			name:     "one manifest goes blank beside one that parses",
			body:     "# Vendored front-end dependencies\n\nProse and no table at all.\n",
			withGood: true,
			want:     "declares no vendored package",
		},
		{
			name: "a row whose name cell is not an npm package name",
			body: row("Lit The Umbrella Package", "3.3.3"),
			want: "is not an npm package name",
		},
		{
			name: "a row whose version cell is not a version",
			body: row("lit", "latest"),
			want: "is not a version for lit",
		},
		{
			name: "the same package at two versions in one manifest",
			body: row("lit", "3.3.3") + row("lit", "3.4.0"),
			want: "does not say which version is vendored",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var paths []string
			switch {
			case tt.none:
				paths = nil
			case tt.withGood:
				paths = []string{manifestFile(t, oneTable), manifestFile(t, tt.body)}
			case tt.path != "":
				paths = []string{tt.path}
			default:
				paths = []string{manifestFile(t, tt.body)}
			}
			got, err := readFrontendManifests(paths)
			if err == nil {
				t.Fatalf("read %v with no error, and reading nothing must not pass as an inventory", got)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to mention %q", err, tt.want)
			}
		})
	}
}

// TestReadFrontendManifestsReadsThisTree is the one case that runs against the files the gate would
// read, so the recogniser is measured against the real shape rather than only against fixtures of
// it. The versions are written out because this test is also the record of what the two manifests
// declare today: a bump that changes them fails here and is read next to the manifest diff.
func TestReadFrontendManifestsReadsThisTree(t *testing.T) {
	got, err := readFrontendManifests(manifestsOfThisTree())
	if err != nil {
		t.Fatalf("readFrontendManifests over this tree: %v", err)
	}
	want := map[string]string{
		"@lit/reactive-element": "2.1.2",
		"lit":                   "3.3.3",
		"lit-element":           "4.2.2",
		"lit-html":              "3.3.3",
		"qrcode-generator":      "2.0.4",
	}
	if len(got) != len(want) {
		t.Fatalf("read %d package(s) (%v), want %d", len(got), got, len(want))
	}
	for _, p := range got {
		version, named := want[p.Name]
		if !named {
			t.Errorf("read %s, which no manifest of this tree was expected to declare", p)
			continue
		}
		if p.Version != version {
			t.Errorf("%s is at %s, want %s", p.Name, p.Version, version)
		}
		if len(p.Sources) == 0 {
			t.Errorf("%s names no manifest as its source", p)
		}
	}
}

// manifestsOfThisTree resolves frontendManifestPaths from the package directory a test runs in.
// The paths themselves are repository-relative because every caller of the gate runs from the
// repository root; prefixing here keeps that the one declaration of where the manifests live,
// rather than a second copy of the two paths inside the tests that read them.
func manifestsOfThisTree() []string {
	paths := make([]string, 0, len(frontendManifestPaths))
	for _, p := range frontendManifestPaths {
		paths = append(paths, filepath.Join("../..", p))
	}
	return paths
}
