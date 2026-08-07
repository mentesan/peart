// Package web embeds PEART's own static front-end: one HTML shell per route, its layout
// stylesheet, and tokens.css, the one file the internal surface and the client portal both build
// on (docs/adr/0014-frontend-lit-sem-build.md). It holds no logic of its own -- internal/httpapi
// mounts FS onto routes and applies its own security headers; this package only carries the bytes.
package web

import "embed"

// FS is every file this package embeds, rooted at web/. It is never served directly to a client:
// http.FileServerFS(FS) resolves a request path against it the same way it would against a real
// directory, index.html included for a request to "/".
//
//go:embed index.html shell.css tokens.css
var FS embed.FS
