// SPDX-License-Identifier: AGPL-3.0-only

// Package techniques parses PEART's own technique catalogue files (schema: peart.techniques/v1,
// catalogs/techniques/*.yaml), a sibling format to internal/framework's own checklist catalogues
// (schema: peart.framework/v1) rather than a variant of it: a technique is a testing procedure --
// objective, requirements, step-by-step procedure, secure behavior, evidence to collect, safety
// notes and remediation guidance -- that maps onto one or more checklist entries (WSTG, ASVS) and
// CWE weaknesses, instead of being a checklist entry itself.
//
// A technique file carries one locale. Its id, title, applies_to, references and mappings are the
// frozen spine: identical, byte for byte, across every sibling file translating the same
// (family, version) pair -- only seven fields (objective, requirements, procedure, secure_behavior,
// evidence, safety, remediation) actually vary by locale. integrity_test.go enforces this, and every
// other structural guarantee a catalogue author can rely on, against the checked-in files
// themselves; this package's own Load does no more than parse and check the schema tag, on purpose --
// deeper validation belongs to a test that runs once against known content, not to every process
// that loads it at runtime.
package techniques

// File is the parsed form of one techniques catalogue file. Every field mirrors the file's own
// top-level YAML keys exactly, the same tag-is-the-contract convention
// internal/framework.Catalogue's own doc comment describes for framework catalogues.
type File struct {
	// Schema names the format version this file was written against. Load refuses any file whose
	// Schema is not exactly SupportedSchema.
	Schema string `yaml:"schema"`
	// Family groups every locale of the same technique set under one stable identifier -- the same
	// role internal/framework.Catalogue.Family plays for framework catalogues.
	Family string `yaml:"family"`
	// Version is the technique set's own version, shared by every locale that translates it.
	Version string `yaml:"version"`
	// Locale is the BCP 47 language tag this file's seven translatable fields are written in.
	Locale string `yaml:"locale"`
	// Name is the human-readable title of the technique set as a whole, shown wherever an
	// installation lists which technique sets it has available.
	Name string `yaml:"name"`
	// Source records this file's own provenance and licensing, when it is not an original PEART
	// work.
	Source Source `yaml:"source,omitempty"`
	// Techniques is every technique this file defines, in file order.
	Techniques []Technique `yaml:"techniques"`
}

// Source is File.Source: provenance of a technique file's content and mapping targets.
type Source struct {
	// License is the SPDX identifier of the license this file's own content is published under.
	License string `yaml:"license,omitempty"`
	// Attribution credits the origin of any content or mapping codes this file derives from an
	// external source, as free text.
	Attribution string `yaml:"attribution,omitempty"`
	// Updated is the date this file was last revised, as its own author wrote it -- a plain string,
	// never parsed or validated against a clock.
	Updated string `yaml:"updated,omitempty"`
}

// Technique is one entry of File.Techniques. ID, Title, AppliesTo, References and Mappings are the
// frozen spine (identical across every locale translating the same technique); Objective,
// Requirements, Procedure, SecureBehavior, Evidence, Safety and Remediation are the seven fields a
// sibling locale file is free to translate.
type Technique struct {
	// ID is this technique's own stable identifier, unique within its file and identical across
	// every locale of the same (Family, Version).
	ID string `yaml:"id"`
	// Title is this technique's own short name, frozen across locales.
	Title string `yaml:"title"`
	// AppliesTo lists which asset kinds this technique is relevant to, each one of "web",
	// "rest_api" or "graphql", frozen across locales.
	AppliesTo []string `yaml:"applies_to"`
	// Keywords lists acronyms and synonyms this technique is also known by, absent from both its
	// own ID and Title (e.g. "XSS", "IDOR", "SQLi" -- task TECHNIQUE-KEYWORDS), frozen across
	// locales like every other spine field: an acronym does not translate, and where a locale does
	// have a useful synonym of its own, that synonym lives in the same shared list rather than a
	// second, per-locale one. Optional in the catalogue file; absent means no keyword authored for
	// this technique, not an error -- most techniques' own title or id already gives a search
	// enough to match on.
	Keywords []string `yaml:"keywords,omitempty"`
	// References lists further reading this technique points to, frozen across locales.
	References []Reference `yaml:"references,omitempty"`
	// Mappings lists the checklist entries and weaknesses this technique corresponds to, frozen
	// across locales.
	Mappings []Mapping `yaml:"mappings,omitempty"`

	// Objective states, in one or two sentences, what this technique determines about the target.
	Objective string `yaml:"objective"`
	// Requirements lists what a tester needs in hand before starting this technique.
	Requirements []string `yaml:"requirements,omitempty"`
	// Procedure lists this technique's own ordered testing steps.
	Procedure []string `yaml:"procedure,omitempty"`
	// SecureBehavior describes what the target does when it is not vulnerable to this technique.
	SecureBehavior string `yaml:"secure_behavior"`
	// Evidence lists what a tester should capture while performing this technique.
	Evidence []string `yaml:"evidence,omitempty"`
	// Safety notes constraints a tester must respect while performing this technique, to avoid
	// unintended damage or disruption.
	Safety string `yaml:"safety"`
	// Remediation describes how to fix a target found vulnerable to this technique.
	Remediation string `yaml:"remediation"`
}

// Reference is one entry of Technique.References: a link to further reading.
type Reference struct {
	// Title is this reference's own short name.
	Title string `yaml:"title"`
	// Publisher names who produced this reference, when known.
	Publisher string `yaml:"publisher,omitempty"`
	// Type classifies this reference, e.g. "guide", "standard" or "rfc".
	Type string `yaml:"type,omitempty"`
	// URL is where this reference can be read.
	URL string `yaml:"url"`
}

// Mapping is one entry of Technique.Mappings: a checklist entry or weakness this technique
// corresponds to. A WSTG or ASVS mapping carries Framework, ID and Version, and leaves Title empty
// -- the title is resolved from the matching framework catalogue instead of being duplicated here.
// A CWE mapping carries Framework, ID and Title, and leaves Version empty: CWE has no version of its
// own to name.
type Mapping struct {
	// Framework names which system this mapping references: "WSTG", "ASVS", "APISEC" or "CWE".
	Framework string `yaml:"framework"`
	// ID is the referenced entry's own identifier within Framework.
	ID string `yaml:"id"`
	// Version is the referenced framework catalogue's own version. Empty for a CWE mapping.
	Version string `yaml:"version,omitempty"`
	// Title is the referenced entry's own title. Empty for a WSTG or ASVS mapping, where the title
	// is resolved from the matching framework catalogue instead.
	Title string `yaml:"title,omitempty"`
}
