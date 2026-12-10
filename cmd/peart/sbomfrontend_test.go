// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMergeFrontendComponents(t *testing.T) {
	lit := sbomComponent{Name: "lit", Version: "3.3.3", PURL: "pkg:npm/lit@3.3.3", License: "BSD-3-Clause"}

	tests := []struct {
		name    string
		sbom    string
		extra   []sbomComponent
		wantErr bool
		check   func(t *testing.T, doc map[string]any)
	}{
		{
			name:  "appends to an existing components array",
			sbom:  `{"bomFormat":"CycloneDX","components":[{"type":"library","bom-ref":"pkg:golang/example","name":"example"}]}`,
			extra: []sbomComponent{lit},
			check: func(t *testing.T, doc map[string]any) {
				comps := doc["components"].([]any)
				if len(comps) != 2 {
					t.Fatalf("components = %d, want 2", len(comps))
				}
				assertHasComponent(t, comps, "pkg:npm/lit@3.3.3", "lit", "3.3.3")
			},
		},
		{
			name:  "creates the components array when the document has none",
			sbom:  `{"bomFormat":"CycloneDX"}`,
			extra: []sbomComponent{lit},
			check: func(t *testing.T, doc map[string]any) {
				comps := doc["components"].([]any)
				if len(comps) != 1 {
					t.Fatalf("components = %d, want 1", len(comps))
				}
				assertHasComponent(t, comps, "pkg:npm/lit@3.3.3", "lit", "3.3.3")
			},
		},
		{
			name:  "is idempotent: a bom-ref already present is not duplicated",
			sbom:  `{"components":[{"type":"library","bom-ref":"pkg:npm/lit@3.3.3","name":"lit","version":"3.3.3"}]}`,
			extra: []sbomComponent{lit},
			check: func(t *testing.T, doc map[string]any) {
				comps := doc["components"].([]any)
				if len(comps) != 1 {
					t.Fatalf("components = %d, want 1 (no duplicate)", len(comps))
				}
			},
		},
		{
			name:    "invalid JSON fails instead of silently producing an empty document",
			sbom:    `not json`,
			extra:   []sbomComponent{lit},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			merged, err := mergeFrontendComponents([]byte(tt.sbom), tt.extra)
			if tt.wantErr {
				if err == nil {
					t.Fatal("mergeFrontendComponents: want error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("mergeFrontendComponents: %v", err)
			}

			var doc map[string]any
			if err := json.Unmarshal(merged, &doc); err != nil {
				t.Fatalf("result is not valid JSON: %v", err)
			}
			tt.check(t, doc)
		})
	}
}

func assertHasComponent(t *testing.T, comps []any, bomRef, name, version string) {
	t.Helper()
	for _, c := range comps {
		m, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if m["bom-ref"] == bomRef {
			if m["name"] != name {
				t.Errorf("component %s: name = %v, want %q", bomRef, m["name"], name)
			}
			if m["version"] != version {
				t.Errorf("component %s: version = %v, want %q", bomRef, m["version"], version)
			}
			licenses, ok := m["licenses"].([]any)
			if !ok || len(licenses) == 0 {
				t.Errorf("component %s: missing licenses", bomRef)
			}
			return
		}
	}
	t.Errorf("component %s not found in %v", bomRef, comps)
}

// TestCmdSbomMergeFrontendOverwritesFileInPlace exercises cmdSbomMergeFrontend itself, the process-
// level half fsck_test.go's own split leaves untested by mergeFrontendComponents alone: reading
// -sbom, merging, and writing the result back to the same path.
func TestCmdSbomMergeFrontendOverwritesFileInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sbom.json")
	if err := os.WriteFile(path, []byte(`{"bomFormat":"CycloneDX"}`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if code := cmdSbomMergeFrontend([]string{"-sbom", path}); code != 0 {
		t.Fatalf("cmdSbomMergeFrontend: exit code %d, want 0", code)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("result is not valid JSON: %v", err)
	}
	comps, ok := doc["components"].([]any)
	if !ok || len(comps) != len(vendoredFrontendComponents) {
		t.Fatalf("components = %v, want %d entries", doc["components"], len(vendoredFrontendComponents))
	}
}

func TestCmdSbomMergeFrontendMissingFile(t *testing.T) {
	code := cmdSbomMergeFrontend([]string{"-sbom", filepath.Join(t.TempDir(), "missing.json")})
	if code != 2 {
		t.Fatalf("cmdSbomMergeFrontend: exit code %d, want 2", code)
	}
}

// TestVendoredFrontendComponentsAgreeWithTheManifests is the half that was missing while that list
// was kept in sync by hand. A front-end version had two declarants, this list and the MANIFEST.md
// table each surface carries, and nothing compared them: the list decides what the published SBOM
// says a release contains, and the manifest decides what a reviewer reads, so a bump that moved one
// and not the other would publish an SBOM naming a version the tree does not vendor.
//
// Name and version only. The licence stays this list's own declaration, because the tables do not
// record it -- the section heading above each one does, for a whole family of packages at once, and
// attributing a per-section licence to a per-row component is a guess rather than a reading.
func TestVendoredFrontendComponentsAgreeWithTheManifests(t *testing.T) {
	declared, err := readFrontendManifests(manifestsOfThisTree())
	if err != nil {
		t.Fatalf("read the vendor manifests: %v", err)
	}
	inManifests := make(map[string]string, len(declared))
	for _, p := range declared {
		inManifests[p.Name] = p.Version
	}
	inList := make(map[string]string, len(vendoredFrontendComponents))
	for _, c := range vendoredFrontendComponents {
		inList[c.Name] = c.Version
	}
	for name, version := range inManifests {
		switch listed, found := inList[name]; {
		case !found:
			t.Errorf("the manifests declare %s %s and vendoredFrontendComponents does not name it, so"+
				" the published SBOM would omit a package the tree vendors", name, version)
		case listed != version:
			t.Errorf("%s is %s in the manifests and %s in vendoredFrontendComponents", name, version, listed)
		}
	}
	for name, version := range inList {
		if _, found := inManifests[name]; !found {
			t.Errorf("vendoredFrontendComponents names %s %s and no manifest declares it, so the"+
				" published SBOM would claim a package the tree does not vendor", name, version)
		}
	}
	// The purl is the other thing the SBOM carries, and the scoped name is where it goes wrong: an
	// unencoded scope is a component a vulnerability scanner cannot resolve.
	for _, p := range declared {
		for _, c := range vendoredFrontendComponents {
			if c.Name == p.Name && c.PURL != p.PURL() {
				t.Errorf("%s purl = %q in vendoredFrontendComponents, and %q from the manifest",
					p.Name, c.PURL, p.PURL())
			}
		}
	}
}
