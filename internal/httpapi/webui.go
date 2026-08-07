package httpapi

import (
	"io/fs"
	"net/http"
)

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
func RegisterWebUIRoutes(r *Router, pages fs.FS) {
	r.Handle("/", Public(), http.FileServerFS(pages))
}
