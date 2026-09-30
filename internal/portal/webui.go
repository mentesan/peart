// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"time"
)

// init registers .svg explicitly rather than trusting the host's own MIME table: http.FileServerFS
// resolves Content-Type from mime.TypeByExtension, which on Linux normally reads /etc/mime.types,
// something a minimal container image (this project's own Dockerfile included) may not ship at all.
// The Go standard library's own built-in fallback table (mime/type.go's builtinTypesLower) already
// carries ".svg" as of the toolchain this module currently builds with, confirmed by reading its
// source -- so this call is redundant against today's compiler in the ordinary case. Kept anyway,
// explicit rather than assumed: "the browser refuses a favicon served as text/plain" should not
// depend on an undocumented standard-library detail this codebase pins to no particular Go release.
// internal/httpapi carries its own identical init for the same reason, applied to its own binary --
// there is no shared init between the two surfaces to hang this on instead (ADR 0007).
func init() {
	if err := mime.AddExtensionType(".svg", "image/svg+xml"); err != nil {
		panic("portal: register .svg mime type: " + err.Error())
	}
}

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
	etags := staticETags(pages, localeCatalogs, tokensCSS)

	r.Handle("GET /tokens.css", Public(), revalidated(etags, http.HandlerFunc(
		func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			// ServeContent rather than a direct Write so the conditional request is answered by the
			// same standard-library code that answers it for the other two routes: one behaviour, not
			// a second hand-rolled comparison that can drift from it. The zero modtime is deliberate,
			// and is why the ETag has to exist -- ServeContent omits Last-Modified for it, leaving no
			// other validator.
			http.ServeContent(w, req, "tokens.css", time.Time{}, bytes.NewReader(tokensCSS))
		})))
	r.Handle("/locales/", Public(), revalidated(etags,
		http.StripPrefix("/locales/", http.FileServerFS(localeCatalogs))))
	r.Handle("/", Public(), revalidated(etags, http.FileServerFS(pages)))
}

// revalidated is the whole cache policy, in one place, wrapped around each of the three static
// routes: an ETag of the bytes that path serves, and Cache-Control: no-cache.
//
// no-cache does not mean "do not store", it means "revalidate before use", which is the right
// contract for a file whose name never changes (ADR 0014 rules out a build step, so there are no
// fingerprinted names here). The browser keeps the file, asks on every load, and gets a bodyless 304
// while the deployment is unchanged; a new deployment changes the bytes, changes the ETag, and it
// fetches again without anybody being told to hold a key while reloading.
//
// The 304 itself is not written here. Setting ETag on the ResponseWriter before delegating is what
// makes net/http's own checkPreconditions answer If-None-Match, for ServeContent and FileServerFS
// alike. A path with no entry -- a directory, a miss -- is served without a validator and therefore
// always in full, which is correct and merely less economical.
func revalidated(etags map[string]string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if etag, ok := etags[r.URL.Path]; ok {
			w.Header().Set("ETag", etag)
			w.Header().Set("Cache-Control", "no-cache")
		}
		next.ServeHTTP(w, r)
	})
}

// staticETags hashes every byte this surface serves statically, once at startup, and keys the
// result by the URL path it is served at.
//
// From the content and nothing else: a clock, a counter or a random value each breaks the 304
// without anybody noticing, because the header is still there and still looks right. The same build
// restarted answers the same value; one byte different answers another. Per file rather than one
// digest for the whole tree, so that changing a stylesheet does not make every module stale.
func staticETags(pages fs.FS, localeCatalogs fs.FS, tokensCSS []byte) map[string]string {
	etags := map[string]string{"/tokens.css": etagOf(tokensCSS)}
	collectETags(etags, pages, "/")
	collectETags(etags, localeCatalogs, "/locales/")
	// FileServerFS answers "/" out of index.html, so the two paths share one file and must share its
	// validator; without this the shell -- the one document every visit starts from -- is the only
	// asset with no ETag at all.
	if etag, ok := etags["/index.html"]; ok {
		etags["/"] = etag
	}
	return etags
}

// collectETags walks one embedded filesystem, hashing each file under the URL prefix it is served
// at. A file that cannot be read is skipped rather than fatal: it gets no validator and is served in
// full, which is the same safe degradation as a path with no entry.
func collectETags(into map[string]string, fsys fs.FS, prefix string) {
	_ = fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // a subtree that cannot be walked simply gets no validators
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil
		}
		into[path.Join(prefix, name)] = etagOf(data)
		return nil
	})
}

// etagOf returns a strong ETag for data: the quoted hex of a truncated SHA-256, short enough to
// read in a header and long enough that a collision is not a thing anybody has to think about.
func etagOf(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}
