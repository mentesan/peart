// SPDX-License-Identifier: AGPL-3.0-only

package framework

// SupportedSchema is the only value Catalogue.Schema is ever accepted with. A file naming any
// other value is refused with this one named as what is actually supported (docs/framework-format.md
// section 5, step 4: "valor desconhecido é recusado com a versão suportada, e não ignorado").
const SupportedSchema = "peart.framework/v1"

// Catalogue is the parsed, validated form of one framework catalogue file. Every field mirrors
// docs/framework-format.md section 2's field table exactly; the yaml tags on this type and its
// children are this package's one authoritative mapping between the file format and Go, used by
// both Import (decode) and Export (encode), so the two can never drift apart on field names.
type Catalogue struct {
	Schema              string     `yaml:"schema"`
	Family              string     `yaml:"family"`
	Version             string     `yaml:"version"`
	Locale              string     `yaml:"locale"`
	Name                string     `yaml:"name"`
	Description         string     `yaml:"description,omitempty"`
	Source              Source     `yaml:"source,omitempty"`
	SuggestedAssetKinds []string   `yaml:"suggested_asset_kinds,omitempty"`
	Categories          []Category `yaml:"categories"`
}

// Source is Catalogue.Source: provenance of a catalogue derived from an external methodology.
// Every field is optional in the file (docs/framework-format.md section 2's table), and Attribution
// becomes conditionally required by Import once License is set to a licence that demands it (see
// requiresAttribution in import.go).
type Source struct {
	URL         string `yaml:"url,omitempty"`
	License     string `yaml:"license,omitempty"`
	Attribution string `yaml:"attribution,omitempty"`
	// Retrieved is the conversion date, as the file's own author wrote it -- kept as a plain
	// string, not parsed into a date, since this package only ever displays it (docs/framework-format.md
	// section 1: never a value this package computes or validates against a clock) and a
	// contributor's own dated string round trips through Export unchanged either way.
	Retrieved string `yaml:"retrieved,omitempty"`
	// Converter names which script under tools/ produced the file, for provenance -- never
	// executed or resolved by this package.
	Converter string `yaml:"converter,omitempty"`
}

// Category is one entry of Catalogue.Categories: a named group of related TestCase entries. Code
// is unique within the catalogue (checked by Import, see validateUniqueCodes).
type Category struct {
	Code  string     `yaml:"code"`
	Name  string     `yaml:"name"`
	Tests []TestCase `yaml:"tests"`
}

// TestCase is one entry of Category.Tests. Code is docs/framework-format.md section 3's contract: a
// stable identifier, unique across the whole catalogue (not merely within its own category), that
// a published finding and a coverage row reference and that never changes or gets reused once the
// catalogue is adopted by an engagement.
//
// Title and Description are restricted Markdown, the same content format and the same output
// escaping as anywhere else in this codebase (docs/security.md section 4.1: stored raw, never
// escaped on input). They eventually render into the coverage annex delivered to the client, which
// is why docs/framework-format.md calls this out explicitly even though this package itself does
// nothing special with either field beyond the same encoding checks every content field gets
// (see validateFieldSizes in import.go).
type TestCase struct {
	Code        string `yaml:"code"`
	Title       string `yaml:"title"`
	Description string `yaml:"description,omitempty"`
}
