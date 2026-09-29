// SPDX-License-Identifier: AGPL-3.0-only

// Package web embeds PEART's own static front-end: one HTML shell per route, its layout
// stylesheet, tokens.css (the one file the internal surface and the client portal both build on,
// docs/adr/0014-frontend-lit-sem-build.md), the vendored Lit runtime, PEART's own component base
// class, the assets/ subset of brand/web/ (favicon and app-icon) every page links to, and the
// vendored IBM Plex Sans/Mono woff2 files under fonts/ the internal surface's own shell.css
// declares via @font-face (task DESIGN-1) -- fonts/OFL.txt carries their license, required to
// accompany the font files under the SIL Open Font License 1.1. It holds no handler logic of its
// own -- internal/httpapi mounts FS onto routes and applies its own security headers; this package
// only carries the bytes and the few constants (ImportMapJSON) that have to stay byte-for-byte in
// sync between what a page embeds and what that header allows.
package web

import "embed"

// FS is every file this package embeds, rooted at web/. It is never served directly to a client:
// http.FileServerFS(FS) resolves a request path against it the same way it would against a real
// directory, index.html included for a request to "/".
//
//go:embed index.html login.html enroll.html components.html findings.html finding.html coverage.html
//go:embed clients.html users.html profile.html frameworks.html library.html engagement.html
//go:embed reports.html kit.html settings.html cockpit.html methodologies.html
//go:embed shell.css tokens.css components.css js vendor assets fonts
var FS embed.FS

// TokensCSS returns tokens.css's own bytes, embedded once in FS above. web/portal (task 8.14)
// reads it through this function, at server startup, to serve /tokens.css on its own origin from
// the exact same bytes -- true sharing, not a hand-copied duplicate that could drift -- the one
// asset docs/adr/0014-frontend-lit-sem-build.md and tokens.css's own header comment name as shared
// between the internal surface and the client portal ("nada compartilhado além dos tokens CSS").
// The go:embed directive above guarantees tokens.css exists in FS at compile time, so the error
// path here is unreachable in practice; it panics rather than returning an error a caller would
// have no sensible way to recover from.
func TokensCSS() []byte {
	data, err := FS.ReadFile("tokens.css")
	if err != nil {
		panic("web: tokens.css missing from the embedded FS: " + err.Error())
	}
	return data
}
