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
