package portal

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func newWebUITestMux(t *testing.T, pages fs.FS, tokensCSS []byte) http.Handler {
	t.Helper()
	r := NewRouter()
	RegisterWebUIRoutes(r, pages, tokensCSS)
	mux, err := r.Build(nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return mux
}

func TestWebUIServesEmbeddedIndex(t *testing.T) {
	pages := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<!doctype html><html><body>portal shell</body></html>")},
	}
	mux := newWebUITestMux(t, pages, []byte(":root{}"))

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != "<!doctype html><html><body>portal shell</body></html>" {
		t.Errorf("body = %q", rec.Body.String())
	}
}

// TestTokensCSSServedFromInjectedBytes is the property this file's own doc comment names directly:
// /tokens.css answers with exactly the bytes the caller passed in -- read, in production, out of
// the internal surface's own embedded web.FS (web.TokensCSS()) -- never a local copy this package
// maintains itself.
func TestTokensCSSServedFromInjectedBytes(t *testing.T) {
	pages := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("shell")}}
	sharedBytes := []byte(":root{--color-brand:#1d4ed8;}")
	mux := newWebUITestMux(t, pages, sharedBytes)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tokens.css", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != string(sharedBytes) {
		t.Errorf("body = %q, want %q", rec.Body.String(), sharedBytes)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/css; charset=utf-8" {
		t.Errorf("Content-Type = %q, want text/css; charset=utf-8", ct)
	}
}

func TestWebUIRoutesAreBothPublic(t *testing.T) {
	r := NewRouter()
	RegisterWebUIRoutes(r, fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("x")}}, []byte("x"))

	for _, pattern := range r.Patterns() {
		found := false
		for _, reg := range r.registrations {
			if reg.pattern == pattern {
				found = true
				if !reg.authz.AllowsAnonymous() {
					t.Errorf("route %q is not Public(), want it reachable with no session: the shell reveals nothing", pattern)
				}
			}
		}
		if !found {
			t.Fatalf("pattern %q missing from registrations", pattern)
		}
	}
}
