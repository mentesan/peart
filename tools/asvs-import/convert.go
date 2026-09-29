// SPDX-License-Identifier: AGPL-3.0-only

// Command asvs-import converts an official OWASP Application Security Verification Standard
// release into a PEART framework catalogue (docs/framework-format.md). It runs offline, on a
// contributor's own machine, against a file the contributor already downloaded from an OWASP ASVS
// GitHub release -- it never fetches anything itself, and it is not imported by any package under
// cmd/ or internal/, so it never ships in a PEART binary.
//
// Input is the release's own "..._en.json" asset (for example
// OWASP_Application_Security_Verification_Standard_5.0.0_en.json from
// https://github.com/OWASP/ASVS/releases), whose three level structure -- Requirements (chapters),
// each with Items (sections), each with Items (requirements) -- already matches ASVS's own
// published organisation and needs no re-sorting to stay deterministic: every level in that JSON is
// a plain array, which encoding/json preserves in file order.
package main

import (
	"encoding/json"
	"fmt"

	"github.com/mentesan/peart/internal/framework"
)

// sourceURL and licence are fixed facts about the ASVS project, not read from the input file: the
// release JSON names neither.
const (
	sourceURL   = "https://owasp.org/www-project-application-security-verification-standard/"
	licence     = "CC-BY-SA-4.0"
	attribution = "Derived from the OWASP Application Security Verification Standard, licensed under CC BY-SA 4.0."
	family      = "owasp-asvs"
	converterID = "tools/asvs-import"
)

// asvsDocument is the shape of an official ASVS "..._en.json" release asset. Field names and
// casing mirror the source exactly; this is a parser for someone else's format, not PEART's own.
type asvsDocument struct {
	Name         string        `json:"Name"`
	Version      string        `json:"Version"`
	Description  string        `json:"Description"`
	Requirements []asvsChapter `json:"Requirements"`
}

type asvsChapter struct {
	Shortcode string        `json:"Shortcode"`
	Name      string        `json:"Name"`
	Items     []asvsSection `json:"Items"`
}

type asvsSection struct {
	Shortcode string            `json:"Shortcode"`
	Name      string            `json:"Name"`
	Items     []asvsRequirement `json:"Items"`
}

type asvsRequirement struct {
	Shortcode   string `json:"Shortcode"`
	Description string `json:"Description"`
	L           string `json:"L"`
}

// options are the facts about the run Convert cannot recover from the input file itself.
type options struct {
	locale    string
	retrieved string
}

// Convert parses data as an official ASVS release JSON and produces the equivalent
// framework.Catalogue. It is a pure function of data and opts -- no clock, no filesystem, no
// environment -- which is what makes the determinism this tool exists for possible to test at all:
// two calls with the same arguments always produce an identical Catalogue, and therefore, through
// framework.Export, identical bytes.
//
// ASVS's own three level hierarchy (chapter, section, requirement) is one level deeper than
// PEART's own category-and-tests shape; docs/framework-format.md section 9's own answer for this --
// "achatando o nível intermediário no nome da categoria" -- is applied here by keying each PEART
// category on the ASVS section (the more specific of the two grouping levels, and the level whose
// Shortcode, like "V1.1", is ASVS's own stable identifier for it) and folding the chapter name into
// the category name for context.
//
// Every requirement's Shortcode (its stable identifier, e.g. "V1.1.1") becomes the test case code,
// unaltered, per docs/framework-format.md section 3. ASVS publishes no separate short title for a
// requirement, only its one requirement sentence, so that sentence becomes the test title as-is,
// and the requirement's verification level (L: "1", "2" or "3") becomes the description, the one
// piece of ASVS-specific context this format has nowhere else to put.
func Convert(data []byte, opts options) (*framework.Catalogue, error) {
	var doc asvsDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("asvs-import: parse source JSON: %w", err)
	}
	if doc.Version == "" {
		return nil, fmt.Errorf("asvs-import: source JSON has no Version field")
	}

	cat := &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: family, Version: doc.Version, Locale: opts.locale,
		Name: "OWASP Application Security Verification Standard " + doc.Version, Description: doc.Description,
		Source: framework.Source{
			URL: sourceURL, License: licence, Attribution: attribution,
			Retrieved: opts.retrieved, Converter: converterID,
		},
		SuggestedAssetKinds: []string{"web_app", "api"},
	}

	for _, chapter := range doc.Requirements {
		for _, section := range chapter.Items {
			category := framework.Category{
				Code: section.Shortcode,
				Name: chapter.Name + " — " + section.Name,
			}
			for _, req := range section.Items {
				description := ""
				if req.L != "" {
					description = "ASVS Level " + req.L + "."
				}
				category.Tests = append(category.Tests, framework.TestCase{
					Code: req.Shortcode, Title: req.Description, Description: description,
				})
			}
			cat.Categories = append(cat.Categories, category)
		}
	}

	return cat, nil
}
