// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"io/fs"
	"mime"
	"net/http"
)

// init registers .svg explicitly rather than trusting the host's own MIME table: http.FileServerFS
// resolves Content-Type from mime.TypeByExtension, which on Linux normally reads /etc/mime.types,
// something a minimal container image (this project's own Dockerfile included) may not ship at all.
// The Go standard library's own built-in fallback table (mime/type.go's builtinTypesLower) already
// carries ".svg" as of the toolchain this module currently builds with, confirmed by reading its
// source -- so this call is redundant against today's compiler in the ordinary case. Kept anyway,
// explicit rather than assumed: "the browser refuses a favicon served as text/plain" should not
// depend on an undocumented standard-library detail this codebase pins to no particular Go release.
//
// .woff2 and .woff (task DESIGN-1, the vendored IBM Plex files under web/fonts/) get the same
// explicit treatment for the same reason -- a minimal host's own mime.types is exactly as likely to
// be missing a font type as an image one, and a browser that receives a font with the wrong
// Content-Type simply fails to apply it, silently, with nothing in the console pointing at why.
func init() {
	if err := mime.AddExtensionType(".svg", "image/svg+xml"); err != nil {
		panic("httpapi: register .svg mime type: " + err.Error())
	}
	if err := mime.AddExtensionType(".woff2", "font/woff2"); err != nil {
		panic("httpapi: register .woff2 mime type: " + err.Error())
	}
	if err := mime.AddExtensionType(".woff", "font/woff"); err != nil {
		panic("httpapi: register .woff mime type: " + err.Error())
	}
}

// RegisterWebUIRoutes registers the internal surface's static page shell (task 8.1,
// docs/adr/0014-frontend-lit-sem-build.md): one HTML file per route, embedded with go:embed and
// carrying no data of its own -- each page fetches what it needs from the API once it has loaded.
// pages is the embedded filesystem (web.FS in production), taken as a parameter rather than
// imported directly so this package depends only on serving whatever fs.FS its caller supplies, the
// same dependency-injection shape every other Register*Routes function in this package already
// uses for a filesystem root or a key.
//
// The one registration handles every file pages holds -- http.FileServerFS resolves "/" to
// index.html and any other path to the matching embedded file -- and is Public(): the shell itself
// reveals nothing, and there is no session or login page yet for an authenticated gate to redirect
// an anonymous request to.
//
// localeCatalogs (locales.FS in production, task 9.5) is served separately, at /locales/, for
// web/js/i18n.js's own runtime to fetch: docs/prd.md section 16's interface catalogue, shared
// between this surface and the portal the same way tokens.css is, since both read the very same
// files, injected here rather than imported directly for the same reason pages is.
func RegisterWebUIRoutes(r *Router, pages fs.FS, localeCatalogs fs.FS) {
	r.Handle("/locales/", Public(), http.StripPrefix("/locales/", http.FileServerFS(localeCatalogs)))
	r.Handle("/", Public(), http.FileServerFS(pages))
}
