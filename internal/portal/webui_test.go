// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	webportal "github.com/mentesan/peart/web/portal"
)

// portalPages is every HTML page web/portal's own embed.go carries, one per route -- kept in one
// place so the structural checks below always cover the same set, rather than each accumulating its
// own copy that silently falls behind as a new page is added (task TOTP-PORTAL's own account.html).
var portalPages = []string{
	"login.html", "enroll.html", "index.html", "engagement.html", "finding.html", "account.html",
}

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

// TestFaviconAssetsServedWithCorrectContentType is task UI-01's own required proof for this surface:
// the favicon and app-icon files web/portal's own FS embeds under assets/ (copied from brand/web/)
// answer 200 with the right Content-Type, served through this package's real router against the real
// embedded FS -- not a fstest.MapFS fixture, since the property under test is what go:embed actually
// packed in and what mime.TypeByExtension actually resolves for it. This does not, on its own, prove
// this package's own init() (webui.go) is what makes favicon.svg's Content-Type correct here -- the
// current Go toolchain's own built-in MIME table already covers ".svg" -- only that the served type
// is right; see that init's own doc comment for why the explicit registration stays regardless.
func TestFaviconAssetsServedWithCorrectContentType(t *testing.T) {
	mux := newWebUITestMux(t, webportal.FS, []byte(":root{}"), fstest.MapFS{})

	tests := []struct {
		path     string
		wantType string
	}{
		{"/assets/favicon.svg", "image/svg+xml"},
		{"/assets/favicon-32.png", "image/png"},
		{"/assets/favicon-16.png", "image/png"},
		{"/assets/apple-touch-icon.png", "image/png"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, tt.wantType) {
				t.Errorf("Content-Type = %q, want prefix %q", ct, tt.wantType)
			}
		})
	}
}

// TestWordmarkServedWithCorrectContentType is task UI-02's own required proof for this surface: the
// white wordmark web/portal's own FS embeds under assets/ (copied from brand/web/) answers 200 with
// Content-Type image/png -- what every page's own header <img> now points to instead of the literal
// text "PEART".
func TestWordmarkServedWithCorrectContentType(t *testing.T) {
	mux := newWebUITestMux(t, webportal.FS, []byte(":root{}"), fstest.MapFS{})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/peart-wordmark-white.png", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Errorf("Content-Type = %q, want prefix %q", ct, "image/png")
	}
}

// TestEveryPageHeaderShowsWordmark is the guard task UI-02 asks for: every embedded page's own
// header must show the white wordmark image, alt="PEART" for the accessible name the <h1> used to
// carry as plain text. Mirrors internal/httpapi's own TestEveryShellPageHeaderShowsWordmark.
func TestEveryPageHeaderShowsWordmark(t *testing.T) {
	const wantImg = `<img src="/assets/peart-wordmark-white.png" alt="PEART">`
	for _, name := range portalPages {
		t.Run(name, func(t *testing.T) {
			raw, err := webportal.FS.ReadFile(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			if !strings.Contains(string(raw), wantImg) {
				t.Errorf("%s does not contain %s", name, wantImg)
			}
		})
	}
}

// TestLoginIllustrationNotServedOrReferenced is task UI-03's own scope guard for this surface: the
// login illustration is internal-surface-only (a calmer client-facing portal is the point), so
// web/portal's own embedded FS never carries the file at all, and no portal page references it.
func TestLoginIllustrationNotServedOrReferenced(t *testing.T) {
	mux := newWebUITestMux(t, webportal.FS, []byte(":root{}"), fstest.MapFS{})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/peart-login-illustration.png", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404: the portal must never embed the internal-only illustration", rec.Code)
	}

	for _, name := range portalPages {
		t.Run(name, func(t *testing.T) {
			raw, err := webportal.FS.ReadFile(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			if strings.Contains(string(raw), "peart-login-illustration.png") {
				t.Errorf("%s references the internal-only login illustration", name)
			}
		})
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
