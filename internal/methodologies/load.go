// SPDX-License-Identifier: AGPL-3.0-only

package methodologies

import (
	"fmt"
	"io/fs"
	"sort"

	"github.com/mentesan/peart/catalogs"
	"gopkg.in/yaml.v3"
)

// SupportedSchema is the only value File.Schema is accepted with.
const SupportedSchema = "peart.methodology/v1"

// Load parses every catalogs/methodologies/*.yaml file embedded in catalogs.MethodologiesFS into a
// File, checking only that each file's own Schema equals SupportedSchema. Sorted by file name, so
// the result never depends on directory iteration order, which fs.ReadDir makes no promise about
// across platforms -- the same reasoning internal/techniques.Load and
// internal/httpapi.parseBundledCatalogues already follow for their own embedded file sets.
func Load() ([]File, error) {
	entries, err := fs.ReadDir(catalogs.MethodologiesFS, "methodologies")
	if err != nil {
		return nil, fmt.Errorf("methodologies: read methodologies directory: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	files := make([]File, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := fs.ReadFile(catalogs.MethodologiesFS, "methodologies/"+entry.Name())
		if err != nil {
			return nil, fmt.Errorf("methodologies: read %s: %w", entry.Name(), err)
		}
		var f File
		if err := yaml.Unmarshal(data, &f); err != nil {
			return nil, fmt.Errorf("methodologies: parse %s: %w", entry.Name(), err)
		}
		if f.Schema != SupportedSchema {
			return nil, fmt.Errorf("methodologies: %s: unsupported schema %q, want %q", entry.Name(), f.Schema, SupportedSchema)
		}
		files = append(files, f)
	}
	return files, nil
}
