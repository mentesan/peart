// SPDX-License-Identifier: AGPL-3.0-only

// Package methodologies parses PEART's own methodology catalogue files (schema:
// peart.methodology/v1, catalogs/methodologies/*.yaml), a sibling format to internal/techniques'
// own technique catalogues: a methodology is an ordered sequence of steps, each naming the
// techniques it runs by their own external_id (internal/techniques.Technique.ID), rather than
// carrying any technique content itself.
//
// A methodology file carries one methodology, in one locale. This package's own Load does no more
// than parse and check the schema tag, the same restraint internal/techniques.Load already applies
// for the same reason: deeper validation -- does every referenced external_id actually resolve to a
// technique the installation has imported -- belongs to the importer that has a database connection
// to check against (internal/store.ImportBundledMethodologies), not to every process that loads
// this file at runtime.
package methodologies

// File is the parsed form of one methodology catalogue file. Every field mirrors the file's own
// top-level YAML keys exactly, the same tag-is-the-contract convention internal/framework.Catalogue
// and internal/techniques.File already follow.
type File struct {
	// Schema names the format version this file was written against. Load refuses any file whose
	// Schema is not exactly SupportedSchema.
	Schema string `yaml:"schema"`
	// Family groups every locale of the same methodology under one stable identifier -- the same
	// role internal/framework.Catalogue.Family and internal/techniques.File.Family play for their
	// own formats. Today's only file is English-only; Family exists so a sibling locale file can
	// join it later without a schema change.
	Family string `yaml:"family"`
	// Version is this methodology set's own version, shared by every locale that translates it.
	Version string `yaml:"version"`
	// Locale is the BCP 47 language tag this file's methodology text is written in.
	Locale string `yaml:"locale"`
	// Name is the human-readable name of the methodology set as a whole.
	Name string `yaml:"name"`
	// Source records this file's own provenance and licensing, when it is not an original PEART
	// work.
	Source Source `yaml:"source,omitempty"`
	// Methodology is the one methodology this file defines.
	Methodology Methodology `yaml:"methodology"`
}

// Source is File.Source: provenance of a methodology file's content, the same shape
// internal/techniques.Source and internal/framework.Source already use.
type Source struct {
	// License is the SPDX identifier of the license this file's own content is published under.
	License string `yaml:"license,omitempty"`
	// Attribution credits the origin of any content this file derives from an external source.
	Attribution string `yaml:"attribution,omitempty"`
	// Updated is the date this file was last revised, as its own author wrote it -- a plain string,
	// never parsed or validated against a clock.
	Updated string `yaml:"updated,omitempty"`
}

// Methodology is File.Methodology: an ordered testing plan, identified by Slug and Version --
// store.Methodology's own identity pair (idx_methodology_slug_version).
type Methodology struct {
	// Slug is this methodology's own short identifier, unique together with Version.
	Slug string `yaml:"slug"`
	// Title is this methodology's own display name.
	Title string `yaml:"title"`
	// Version is this methodology's own version.
	Version string `yaml:"version"`
	// Steps is this methodology's own ordered sequence of phases.
	Steps []Step `yaml:"steps"`
}

// Step is one entry of Methodology.Steps: a named phase of the methodology, naming the techniques
// it runs by their own external_id, in order. Techniques may be empty: a step with no listed
// techniques is a valid, empty phase of the methodology, not an error.
type Step struct {
	// Position is this step's own place in the methodology, unique within it.
	Position int `yaml:"position"`
	// Title is this step's own display name.
	Title string `yaml:"title"`
	// Objective states, in one or two sentences, what this step establishes about the target.
	Objective string `yaml:"objective"`
	// Techniques lists, in order, the external_id of every technique this step runs.
	Techniques []string `yaml:"techniques,omitempty"`
}
