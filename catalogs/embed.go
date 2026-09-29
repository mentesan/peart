// SPDX-License-Identifier: AGPL-3.0-only

// Package catalogs embeds the framework catalogue files this directory ships, docs/framework-format.md
// section 8's own repository layout: one hand-written seed catalogue under this project's own
// Apache-2.0 licence, plus catalogues derived from official OWASP sources, each carrying its own
// source.license and source.attribution (docs/framework-format.md section 7, LICENSE-CATALOGS).
//
// Embedding these, rather than reading them from disk the way cmd/peart seed's own -catalog flag
// still does, is what makes them reachable from a real installation at all: the container image
// (Dockerfile) only ever copies the compiled binaries and the empty data directories into the final
// distroless stage, never this source directory, so a file read against a relative "catalogs/..."
// path exists only when a process happens to run from inside a checked out source tree. Embedding
// travels with the binary itself, Docker or bare metal alike -- internal/httpapi's own
// GET /frameworks/bundled and POST /frameworks/bundled (task 12.2) are what an administrator
// actually reaches this through, one click, no shell access to the host or the container required.
//
// This package holds no logic of its own: internal/framework.Import is what parses and validates
// what this package only carries as bytes, the same split every other embedded-asset package in
// this codebase (locales, migrations, web) keeps.
package catalogs

import "embed"

//go:embed *.yaml
var FS embed.FS

// TechniquesFS embeds this project's technique catalogue files (schema: peart.techniques/v1,
// docs/framework-format.md's own sibling format for testing techniques rather than framework
// checklists), one sibling file per locale under techniques/ -- catalogs/techniques/*.yaml. They
// live in their own subdirectory specifically so FS's own "*.yaml" pattern above, which is not
// recursive, never captures them: FS is scoped to framework catalogues alone, and a technique file
// parses against a different schema and a different Go type (internal/techniques.File, not
// internal/framework.Catalogue), so the two embeds -- and the two directories -- have to stay apart.
//
//go:embed techniques/*.yaml
var TechniquesFS embed.FS

// MethodologiesFS embeds this project's methodology catalogue files (schema: peart.methodology/v1),
// under their own methodologies/ subdirectory for the same reason TechniquesFS lives under
// techniques/: FS's own "*.yaml" pattern is not recursive, so it never captures these, and a
// methodology file parses against yet another schema and Go type
// (internal/methodologies.File, not internal/framework.Catalogue or internal/techniques.File). A
// methodology references techniques by external_id (docs/data-model.md's own "plano de execução"
// section) rather than embedding their content, so importing one requires the techniques catalogue
// to already be imported first.
//
//go:embed methodologies/*.yaml
var MethodologiesFS embed.FS

// CrosswalksFS embeds this project's compliance-framework crosswalk files (task COMPLIANCE-NIST-SLICE,
// the CWE -> NIST SP 800-53 rev5 crosswalk being the first one), under their own crosswalks/
// subdirectory for the same reason TechniquesFS and MethodologiesFS live under their own: FS's own
// "*.yaml" pattern above is not recursive, so it never captures these, and a crosswalk file parses
// against yet another schema and Go type (internal/compliance's own). Unlike the techniques and
// methodologies catalogues, a crosswalk is never authored content of its own -- it relates one closed,
// external identifier space (CWE) to another (a framework's own control ids), curated and frozen with
// the DPO, never generated or re-derived by this codebase.
//
//go:embed crosswalks/*.yaml
var CrosswalksFS embed.FS
