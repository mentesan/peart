// SPDX-License-Identifier: AGPL-3.0-only

// Command wstg-import converts an official OWASP Web Security Testing Guide checklist into a PEART
// framework catalogue (docs/framework-format.md). It runs offline, on a contributor's own machine,
// against a file the contributor already downloaded from the OWASP wstg GitHub repository -- it
// never fetches anything itself, and it is not imported by any package under cmd/ or internal/, so
// it never ships in a PEART binary.
//
// Input is checklists/checklist.json from https://github.com/OWASP/wstg, chosen over the
// repository's own checklist.md or checklist.xlsx: both carry the identical content, but a
// structured, already machine readable source needs no Markdown table or spreadsheet cell parsing
// that could misread a merged cell or a formatting quirk differently between runs.
package main

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/mentesan/peart/internal/framework"
)

// sourceURL and licence are fixed facts about the WSTG project, not read from the input file: the
// checklist JSON names neither, and, unlike the ASVS release JSON (tools/asvs-import), it carries
// no version of its own either -- checklist.json lives at the tip of the repository's default
// branch, not inside a tagged release archive, so the version has to be told to this tool, not
// read from what it is given.
const (
	sourceURL   = "https://owasp.org/www-project-web-security-testing-guide/"
	licence     = "CC-BY-SA-4.0"
	attribution = "Derived from the OWASP Web Security Testing Guide, licensed under CC BY-SA 4.0."
	family      = "owasp-wstg"
	converterID = "tools/wstg-import"
)

// wstgDocument is the shape of the official checklists/checklist.json. categories is a JSON
// object keyed by category display name -- see Convert's own doc comment for why that key order is
// not what this tool uses to decide output order.
type wstgDocument struct {
	Categories map[string]wstgCategory `json:"categories"`
}

type wstgCategory struct {
	ID    string     `json:"id"`
	Tests []wstgTest `json:"tests"`
}

type wstgTest struct {
	Name       string   `json:"name"`
	ID         string   `json:"id"`
	Reference  string   `json:"reference"`
	Objectives []string `json:"objectives"`
}

// options are the facts about the run Convert cannot recover from the input file itself.
type options struct {
	locale    string
	version   string
	retrieved string
}

// Convert parses data as the official WSTG checklist.json and produces the equivalent
// framework.Catalogue. It is a pure function of data and opts -- no clock, no filesystem, no
// environment.
//
// checklist.json's own top level "categories" field is a JSON *object*, keyed by category name
// ("Information Gathering", "Authentication Testing", ...), and Go's encoding/json decodes a JSON
// object into a map, which iterates in randomised order by design. Sorting is therefore mandatory
// here, not a style choice: without it, docs/framework-format.md section 6's own determinism
// requirement ("rodar de novo... produz um arquivo byte a byte idêntico") would fail on roughly
// every other run. Categories are sorted by their own id (e.g. "WSTG-INFO"), the one stable,
// source-provided key every category carries -- not by display name, which is prose the source
// could reword between releases, and not by the source file's own incidental key order, which nothing
// in the JSON format or this tool guarantees is stable. Within a category, tests is a JSON array,
// which encoding/json preserves in file order, needing no sort of its own.
func Convert(data []byte, opts options) (*framework.Catalogue, error) {
	var doc wstgDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("wstg-import: parse source JSON: %w", err)
	}
	if len(doc.Categories) == 0 {
		return nil, fmt.Errorf("wstg-import: source JSON has no categories")
	}
	if opts.version == "" {
		return nil, fmt.Errorf("wstg-import: -version is required: checklist.json does not carry one itself")
	}

	names := make([]string, 0, len(doc.Categories))
	for name := range doc.Categories {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		return doc.Categories[names[i]].ID < doc.Categories[names[j]].ID
	})

	cat := &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: family, Version: opts.version, Locale: opts.locale,
		Name: "OWASP Web Security Testing Guide " + opts.version,
		Source: framework.Source{
			URL: sourceURL, License: licence, Attribution: attribution,
			Retrieved: opts.retrieved, Converter: converterID,
		},
		SuggestedAssetKinds: []string{"web_app", "api"},
	}

	for _, name := range names {
		source := doc.Categories[name]
		category := framework.Category{Code: source.ID, Name: name}
		for _, test := range source.Tests {
			category.Tests = append(category.Tests, framework.TestCase{
				Code: test.ID, Title: test.Name, Description: testDescription(test),
			})
		}
		cat.Categories = append(cat.Categories, category)
	}

	return cat, nil
}

// testDescription joins a test's own objectives into one restricted-Markdown field, with the
// official WSTG page for that test appended as a real Markdown link (internal/content's restricted
// renderer allows an https destination, CLAUDE.md invariant 13's "nada de referência externa no
// HTML entregue ao renderizador" is about a fetched resource, an image or a stylesheet, not a
// clickable link a reader follows themselves): a pentester working from the catalogue has the full
// guide one click away. Stored as plain text here either way, escaped only at whichever output
// context renders it.
func testDescription(test wstgTest) string {
	description := ""
	for i, objective := range test.Objectives {
		if i > 0 {
			description += "\n"
		}
		description += "- " + objective
	}
	if test.Reference != "" {
		if description != "" {
			description += "\n\n"
		}
		description += "[WSTG reference](" + test.Reference + ")"
	}
	return description
}
