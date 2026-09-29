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
