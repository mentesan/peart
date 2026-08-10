package portal

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func newWebUITestMux(t *testing.T, pages fs.FS, tokensCSS []byte, localeCatalogs fs.FS) http.Handler {
	t.Helper()
	r := NewRouter()
	RegisterWebUIRoutes(r, pages, tokensCSS, localeCatalogs)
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
	mux := newWebUITestMux(t, pages, []byte(":root{}"), fstest.MapFS{})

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
	mux := newWebUITestMux(t, pages, sharedBytes, fstest.MapFS{})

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

// TestLocaleCatalogsServedFromInjectedFS is task 9.5's own proof for this surface: /locales/*.json
// answers from whatever fs.FS the caller injected -- locales.FS in production -- the same
// dependency-injection shape tokensCSS and pages already use.
func TestLocaleCatalogsServedFromInjectedFS(t *testing.T) {
	pages := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("shell")}}
	localeCatalogs := fstest.MapFS{"en.json": &fstest.MapFile{Data: []byte(`{"k":"v"}`)}}
	mux := newWebUITestMux(t, pages, []byte("x"), localeCatalogs)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/locales/en.json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != `{"k":"v"}` {
		t.Errorf("body = %q, want the injected catalogue bytes", rec.Body.String())
	}
}

func TestWebUIRoutesAreAllPublic(t *testing.T) {
	r := NewRouter()
	RegisterWebUIRoutes(r,
		fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("x")}},
		[]byte("x"),
		fstest.MapFS{"en.json": &fstest.MapFile{Data: []byte("{}")}},
	)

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
