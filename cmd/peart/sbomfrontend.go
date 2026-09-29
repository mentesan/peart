// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
)

// vendoredFrontendComponents lists every package vendored under web/vendor/, kept in sync by hand
// with web/vendor/MANIFEST.md's own table -- the two other places a fixed front-end dependency
// version is recorded, alongside go.mod's own comments for every Go dependency. cyclonedx-gomod (the
// tool `make sbom` otherwise relies on) only scans Go modules, so it has no way to see these files at
// all; sbom-merge-frontend is the second step of `make sbom` that folds them in as CycloneDX
// components too, so the SBOM published with a release lists a vendored npm package the same way it
// lists a Go module.
var vendoredFrontendComponents = []sbomComponent{
	{Name: "lit", Version: "3.3.3", PURL: "pkg:npm/lit@3.3.3", License: "BSD-3-Clause"},
	{Name: "lit-html", Version: "3.3.3", PURL: "pkg:npm/lit-html@3.3.3", License: "BSD-3-Clause"},
	{Name: "lit-element", Version: "4.2.2", PURL: "pkg:npm/lit-element@4.2.2", License: "BSD-3-Clause"},
	{
		Name: "@lit/reactive-element", Version: "2.1.2",
		PURL: "pkg:npm/%40lit/reactive-element@2.1.2", License: "BSD-3-Clause",
	},
	{Name: "qrcode-generator", Version: "2.0.4", PURL: "pkg:npm/qrcode-generator@2.0.4", License: "MIT"},
}

// sbomComponent is the minimal CycloneDX 1.5 component shape sbom-merge-frontend writes: enough to
// name a package, its fixed version and its license, matching what cyclonedx-gomod itself already
// emits for a Go dependency. BOMRef is the component's own purl, the same convention cyclonedx-gomod
// uses, so a duplicate merge (running `make sbom` twice against the same file) recognizes an entry
// already present instead of appending it again.
type sbomComponent struct {
	Name    string
	Version string
	PURL    string
	License string
}

// cycloneLicense is CycloneDX 1.5's own nested shape for a single SPDX license identifier.
type cycloneLicense struct {
	License struct {
		ID string `json:"id"`
	} `json:"license"`
}

// cycloneComponent is CycloneDX 1.5's own component object, the wire shape sbomComponent marshals to.
type cycloneComponent struct {
	Type     string           `json:"type"`
	BOMRef   string           `json:"bom-ref"`
	Name     string           `json:"name"`
	Version  string           `json:"version"`
	PURL     string           `json:"purl"`
	Licenses []cycloneLicense `json:"licenses"`
}

// MarshalJSON writes c in CycloneDX 1.5's own component shape rather than sbomComponent's Go field
// names, so the merged file stays a well-formed CycloneDX document a consumer of the SBOM (or a
// second run of cyclonedx-gomod against it) can parse without knowing this codebase invented the
// intermediate type.
func (c sbomComponent) MarshalJSON() ([]byte, error) {
	wire := cycloneComponent{
		Type: "library", BOMRef: c.PURL, Name: c.Name, Version: c.Version, PURL: c.PURL,
	}
	wire.Licenses = []cycloneLicense{{}}
	wire.Licenses[0].License.ID = c.License
	return json.Marshal(wire)
}

// cmdSbomMergeFrontend parses the sbom-merge-frontend subcommand's flags, reads the CycloneDX
// document -sbom names, and overwrites it in place with mergeFrontendComponents' result. It runs as
// the Makefile's own second step of `make sbom`, right after cyclonedx-gomod produces the file the
// first step scans from go.mod alone.
func cmdSbomMergeFrontend(args []string) int {
	fs := flag.NewFlagSet("sbom-merge-frontend", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	sbomPath := fs.String("sbom", "sbom.json", "path to the CycloneDX document cyclonedx-gomod produced, overwritten in place")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	data, err := os.ReadFile(*sbomPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sbom-merge-frontend: %v\n", err)
		return 2
	}

	merged, err := mergeFrontendComponents(data, vendoredFrontendComponents)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sbom-merge-frontend: %v\n", err)
		return 2
	}

	// Task SECURITY-MAKE-CHECK, gosec G306: 0o600, not 0o644 -- the SBOM is meant to be published
	// with each release (this file's own package doc), not itself sensitive, but there is no
	// reason for world-readable at the point this tool writes it, and tightening it costs nothing.
	if err := os.WriteFile(*sbomPath, merged, 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "sbom-merge-frontend: %v\n", err)
		return 2
	}
	return 0
}

// mergeFrontendComponents adds every component in extra to sbomJSON's own "components" array,
// skipping any whose bom-ref is already present -- so running `make sbom` twice, or against a file
// some future version of cyclonedx-gomod already populated with the same purl, stays idempotent
// instead of appending a duplicate. Every other field of the document is round-tripped unchanged: the
// document is decoded generically, as map[string]any, deliberately, so this command never needs to
// know or reproduce the rest of CycloneDX's own schema.
func mergeFrontendComponents(sbomJSON []byte, extra []sbomComponent) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(sbomJSON, &doc); err != nil {
		return nil, fmt.Errorf("parse SBOM: %w", err)
	}

	existing, _ := doc["components"].([]any)
	present := make(map[string]bool, len(existing))
	for _, c := range existing {
		if m, ok := c.(map[string]any); ok {
			if ref, ok := m["bom-ref"].(string); ok {
				present[ref] = true
			}
		}
	}

	for _, c := range extra {
		if present[c.PURL] {
			continue
		}
		encoded, err := json.Marshal(c)
		if err != nil {
			return nil, fmt.Errorf("encode component %s: %w", c.Name, err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			return nil, fmt.Errorf("decode component %s: %w", c.Name, err)
		}
		existing = append(existing, decoded)
	}
	doc["components"] = existing

	return json.MarshalIndent(doc, "", "  ")
}
