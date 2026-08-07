// Package web embeds PEART's own static front-end: one HTML shell per route, its layout
// stylesheet, tokens.css (the one file the internal surface and the client portal both build on,
// docs/adr/0014-frontend-lit-sem-build.md), the vendored Lit runtime and PEART's own component base
// class. It holds no handler logic of its own -- internal/httpapi mounts FS onto routes and applies
// its own security headers; this package only carries the bytes and the few constants
// (ImportMapJSON) that have to stay byte-for-byte in sync between what a page embeds and what that
// header allows.
package web

import "embed"

// FS is every file this package embeds, rooted at web/. It is never served directly to a client:
// http.FileServerFS(FS) resolves a request path against it the same way it would against a real
// directory, index.html included for a request to "/".
//
//go:embed index.html components.html findings.html finding.html coverage.html shell.css tokens.css components.css js vendor
var FS embed.FS
