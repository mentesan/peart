// SPDX-License-Identifier: AGPL-3.0-only

package methodologies

import "testing"

func TestLoad(t *testing.T) {
	files, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("Load returned no methodology files")
	}
	for _, f := range files {
		if f.Schema != SupportedSchema {
			t.Errorf("%s: schema = %q, want %q", f.Methodology.Slug, f.Schema, SupportedSchema)
		}
		if f.Methodology.Slug == "" {
			t.Errorf("file with family %q has an empty methodology slug", f.Family)
		}
		if len(f.Methodology.Steps) == 0 {
			t.Errorf("%s: no steps", f.Methodology.Slug)
		}
		seen := make(map[int]bool, len(f.Methodology.Steps))
		for _, step := range f.Methodology.Steps {
			if step.Title == "" {
				t.Errorf("%s: step at position %d has no title", f.Methodology.Slug, step.Position)
			}
			if seen[step.Position] {
				t.Errorf("%s: position %d appears more than once", f.Methodology.Slug, step.Position)
			}
			seen[step.Position] = true
		}
	}
}
