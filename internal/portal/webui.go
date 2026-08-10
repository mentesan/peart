package portal

import (
	"io/fs"
	"net/http"
)

// RegisterWebUIRoutes registers the portal's static page shell (task 8.14,
// docs/adr/0014-frontend-lit-sem-build.md): one HTML file per route, embedded with go:embed and
// carrying no data of its own -- each page fetches what it needs from the API once it has loaded.
// pages is the embedded filesystem (webportal's own FS in production), taken as a parameter rather
// than imported directly, the same dependency-injection shape internal/httpapi.RegisterWebUIRoutes
// already uses for its own pages argument: this package stays decoupled from the web module.
//
// tokensCSS is served separately, at /tokens.css, from a byte slice the caller reads out of the
// internal surface's own embedded web.FS (web.TokensCSS()) -- the one asset the task's own
// acceptance line authorizes this surface to share, byte for byte, with the internal one ("nada
// compartilhado além dos tokens CSS"). It is not part of pages: go:embed cannot reach outside its
// own package directory to pick up web/tokens.css directly, and copying its text by hand here would
// be exactly the kind of silent-drift risk that line exists to prevent.
//
// localeCatalogs (locales.FS in production, task 9.5) is served separately, at /locales/, for
// web/portal/js/i18n.js's own runtime to fetch: docs/prd.md section 16's interface catalogue,
// shared between this surface and the internal one the same way tokens.css is, since both read the
// very same files, injected here rather than imported directly for the same reason pages is.
//
// All three routes are Public(): the shell itself reveals nothing, and a protected page's own
// bootstrapping script is what redirects an unauthenticated visitor to the login page, not a
// server-side gate on the static file.
func RegisterWebUIRoutes(r *Router, pages fs.FS, tokensCSS []byte, localeCatalogs fs.FS) {
	r.HandleFunc("GET /tokens.css", Public(), func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(tokensCSS)
	})
	r.Handle("/locales/", Public(), http.StripPrefix("/locales/", http.FileServerFS(localeCatalogs)))
	r.Handle("/", Public(), http.FileServerFS(pages))
}
