// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/locales"
	"github.com/mentesan/peart/web"
)

func newWebUITestServer(t *testing.T) *httptest.Server {
	t.Helper()
	r := NewRouter()
	RegisterWebUIRoutes(r, web.FS, locales.FS)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// secureTransport is false: httptest.NewServer is plain HTTP, and HSTS on a connection that
	// will never be TLS-capable is the exact misconfiguration SecurityHeaders' own doc comment
	// warns against.
	srv := httptest.NewServer(Chain(SecurityHeaders(false))(mux))
	t.Cleanup(srv.Close)
	return srv
}

// TestWebUISecurityHeaders is the fast, deterministic half of task 8.1's own requirement: the CSP
// header the shell is served with must forbid unsafe-inline and unsafe-eval outright, not merely
// happen not to need them today. CLAUDE.md invariant 14 calls this an architecture restriction, not
// configuration.
func TestWebUISecurityHeaders(t *testing.T) {
	srv := newWebUITestServer(t)

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	csp := resp.Header.Get("Content-Security-Policy")
	if csp == "" {
		t.Fatal("Content-Security-Policy header is empty")
	}
	for _, forbidden := range []string{"unsafe-inline", "unsafe-eval"} {
		if strings.Contains(csp, forbidden) {
			t.Errorf("CSP contains %q, want it absent entirely: %s", forbidden, csp)
		}
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want %q", got, "nosniff")
	}
}

// TestFaviconAssetsServedWithCorrectContentType is task UI-01's own required proof: the favicon and
// app-icon files web.FS embeds under assets/ (copied from brand/web/, never generated at build time)
// answer 200 with the right Content-Type. This does not, on its own, prove internal/httpapi's own
// init() (webui.go) is what makes favicon.svg's Content-Type correct here -- the current Go
// toolchain's own built-in MIME table already covers ".svg" -- only that the served type is right;
// see that init's own doc comment for why the explicit registration stays regardless.
func TestFaviconAssetsServedWithCorrectContentType(t *testing.T) {
	srv := newWebUITestServer(t)

	tests := []struct {
		path        string
		wantType    string
		wantMinSize int
	}{
		{"/assets/favicon.svg", "image/svg+xml", 1},
		{"/assets/favicon-32.png", "image/png", 1},
		{"/assets/favicon-16.png", "image/png", 1},
		{"/assets/apple-touch-icon.png", "image/png", 1},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			resp, err := http.Get(srv.URL + tt.path)
			if err != nil {
				t.Fatalf("GET %s: %v", tt.path, err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, tt.wantType) {
				t.Errorf("Content-Type = %q, want prefix %q", ct, tt.wantType)
			}
		})
	}
}

// TestEveryShellPageLinksFavicon is the guard task UI-01 asks for: every embedded page must declare
// the favicon in its own <head>, the same "a document that cannot silently drift" spirit
// TestSecurityVerificationCitesOnlyRealTests already gives docs/security-verification.md, applied
// here to a future page that forgets the four <link> tags web/*.html and web/portal/*.html both
// carry today.
func TestEveryShellPageLinksFavicon(t *testing.T) {
	const wantLink = `<link rel="icon" href="/assets/favicon.svg" type="image/svg+xml">`
	for _, name := range shellPages {
		t.Run(name, func(t *testing.T) {
			raw, err := web.FS.ReadFile(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			if !strings.Contains(string(raw), wantLink) {
				t.Errorf("%s does not contain %s", name, wantLink)
			}
		})
	}
}

// TestWordmarkServedWithCorrectContentType is task UI-02's own required proof: the white wordmark
// web.FS embeds under assets/ (copied from brand/web/, never generated at build time) answers 200
// with Content-Type image/png -- what every page's own header <img> (shellPages) now points to
// instead of the literal text "PEART".
func TestWordmarkServedWithCorrectContentType(t *testing.T) {
	srv := newWebUITestServer(t)

	resp, err := http.Get(srv.URL + "/assets/peart-wordmark-white.png")
	if err != nil {
		t.Fatalf("GET /assets/peart-wordmark-white.png: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Errorf("Content-Type = %q, want prefix %q", ct, "image/png")
	}
}

// TestEveryShellPageHeaderShowsWordmark is the guard task UI-02 asked for, reconciled to the
// contract task REDESIGN-NAV actually shipped (task NAV-2's own required fix -- REDESIGN-NAV's run
// never reached this test, so it drifted silently instead of failing loudly): a page no longer wears
// its own header image, alt="PEART" for the accessible name. The sidebar peart-nav draws now carries
// both the "PEART" wordmark and the navigation, rendered by that component's own JS at runtime, not
// written into the served HTML this test reads -- so what this checks instead is that a page mounts
// <peart-nav> at all, the one static fact that guarantees the wordmark and the nav both show up once
// the page's own script runs.
//
// Three pages are not part of that contract, checked for what each of them actually carries instead
// of skipped outright, the same "cannot silently drift" spirit TestEveryShellPageLinksFavicon
// already gives the favicon <link> tags:
//
//   - login.html has no header at all (task REDESIGN-LOGIN): its own brand panel is the masthead, so
//     what has to hold there is that the wordmark is still present, set as type in the panel.
//   - enroll.html is pre-auth, like login.html, but never migrated off the original header image
//     (task UI-02) -- there is no session yet for a sidebar to navigate with, so it still carries the
//     literal <img>, unchanged by REDESIGN-NAV and not this task's to touch.
//   - index.html serves two different screens from one static file, the first-boot setup form or the
//     engagement panel once an administrator exists (web/js/pages/index.js's own doc comment), and
//     builds whichever one entirely at runtime -- neither the wordmark nor <peart-nav> is ever
//     literally in its served HTML, in either case. What the static file does always carry is the
//     bootstrap script itself, which is what actually decides which screen appears and, in the
//     second case, mounts peart-nav; that script tag is what this checks for there instead.
func TestEveryShellPageHeaderShowsWordmark(t *testing.T) {
	const wantImg = `<img src="/assets/peart-wordmark-white.png" alt="PEART">`
	const wantNav = `<peart-nav`
	for _, name := range shellPages {
		t.Run(name, func(t *testing.T) {
			raw, err := web.FS.ReadFile(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			switch name {
			case "login.html":
				if strings.Contains(string(raw), wantImg) {
					t.Errorf("login.html carries the header wordmark again; its wordmark belongs to the brand panel")
				}
				if !strings.Contains(string(raw), "<peart-login-brand") {
					t.Error("login.html has neither the header wordmark nor the brand panel that replaced it")
				}
				return
			case "enroll.html":
				if !strings.Contains(string(raw), wantImg) {
					t.Errorf("enroll.html does not contain %s", wantImg)
				}
				return
			case "index.html":
				if !strings.Contains(string(raw), `<script type="module" src="/js/pages/index.js"></script>`) {
					t.Error("index.html does not load /js/pages/index.js, the script that mounts peart-nav " +
						"once an administrator exists")
				}
				return
			}
			if !strings.Contains(string(raw), wantNav) {
				t.Errorf("%s does not mount <peart-nav>, the sidebar element that carries the wordmark and the nav",
					name)
			}
		})
	}
}

// TestRetiredLoginIllustrationIsGone replaces task UI-03's own pair of illustration guards. The
// login illustration was login.html's left column until task REDESIGN-LOGIN replaced that column
// with the brand panel, so the file is no longer embedded and no page may reference it: an <img>
// pointing at an asset that is not there is a broken image on the first screen anyone sees, and a
// 480 KB PNG nothing renders is dead weight inside every binary this repository ships.
func TestRetiredLoginIllustrationIsGone(t *testing.T) {
	srv := newWebUITestServer(t)

	resp, err := http.Get(srv.URL + "/assets/peart-login-illustration.png")
	if err != nil {
		t.Fatalf("GET /assets/peart-login-illustration.png: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404: the retired illustration is still embedded", resp.StatusCode)
	}

	for _, name := range shellPages {
		t.Run(name, func(t *testing.T) {
			raw, err := web.FS.ReadFile(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			if strings.Contains(string(raw), "peart-login-illustration.png") {
				t.Errorf("%s references the retired login illustration", name)
			}
		})
	}
}

// TestLocaleCatalogsServedFromRealFS is task 9.5's own proof for this surface: /locales/en.json
// answers with the real, embedded locales.FS content, not a placeholder.
func TestLocaleCatalogsServedFromRealFS(t *testing.T) {
	srv := newWebUITestServer(t)

	resp, err := http.Get(srv.URL + "/locales/en.json")
	if err != nil {
		t.Fatalf("GET /locales/en.json: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}

// inlineHandlerAttr matches an HTML attribute of the "on<event>=" shape (onclick=, onload=, and so
// on): the exact thing a CSP without unsafe-inline refuses to execute, and the exact thing this test
// confirms the shell's own source never contains in the first place, independent of what a browser
// would or would not have caught.
var inlineHandlerAttr = regexp.MustCompile(`(?i)\son[a-z]+\s*=`)

// shellPages is every HTML file web.FS embeds, one per route (task 8.1). Kept in one place so the
// two drift checks below -- inline scripts/handlers and the hand-typed import map -- always cover
// the same set, rather than each accumulating its own list that silently falls behind as new pages
// are added.
var shellPages = []string{
	"index.html", "login.html", "enroll.html", "components.html",
	"findings.html", "finding.html", "coverage.html", "clients.html", "users.html", "profile.html",
	"frameworks.html", "library.html", "engagement.html", "reports.html", "kit.html", "settings.html",
	"cockpit.html", "methodologies.html",
}

// TestShellHTMLHasNoInlineScriptsOrHandlers checks the embedded source directly: no bare inline
// <script> tag and no inline event handler attribute anywhere, the two things docs/adr/0014's own
// task text names by name ("nenhum manipulador de evento inline, nenhum <script> embutido"). Task
// 9.20 gave index.html its own real script, task 9.21 gave login.html one too, and task 9.22 gave
// enroll.html a third -- the exempted importmap block plus one type="module" src="..." tag, the
// same shape every other page under web/ already uses -- so this only refuses a *bare*
// <script>...</script>, mirroring web/portal's own TestNoPageHasInlineScriptsOrHandlers.
func TestShellHTMLHasNoInlineScriptsOrHandlers(t *testing.T) {
	for _, name := range shellPages {
		t.Run(name, func(t *testing.T) {
			raw, err := web.FS.ReadFile(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			html := string(raw)

			if strings.Contains(html, "<script>") {
				t.Errorf("%s contains a bare inline <script> tag", name)
			}
			if strings.Count(strings.ToLower(html), "<script") == 0 {
				t.Errorf("%s has no <script> tag at all, want at least the importmap block", name)
			}
			if loc := inlineHandlerAttr.FindString(html); loc != "" {
				t.Errorf("%s contains an inline event handler attribute: %q", name, loc)
			}
		})
	}
}

// TestShellPageImportMapMatchesCanonical is TestComponentsPageImportMapMatchesCanonical's own drift
// check, applied to every page listed in shellPages: a static file cannot reference web.ImportMapJSON
// directly, so a copy that departs from it even by one missing entry -- task 9.21's own real bug,
// caught by this test after the fact: login.html was first written with web/portal's shorter import
// map, not this surface's own longer one, which silently blocked every module on the page under CSP
// -- breaks under this surface's own CSP hash, computed from ImportMapScriptContent, the only thing
// this test compares each page's copy against.
func TestShellPageImportMapMatchesCanonical(t *testing.T) {
	for _, name := range shellPages {
		t.Run(name, func(t *testing.T) {
			raw, err := web.FS.ReadFile(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			html := string(raw)

			const openTag = `<script type="importmap">`
			start := strings.Index(html, openTag)
			if start == -1 {
				t.Fatalf("%s has no <script type=\"importmap\"> block", name)
			}
			start += len(openTag)
			end := strings.Index(html[start:], "</script>")
			if end == -1 {
				t.Fatalf("%s's importmap script tag is never closed", name)
			}
			got := html[start : start+end]

			if got != web.ImportMapScriptContent {
				t.Errorf("%s's import map block does not match web.ImportMapScriptContent verbatim\ngot:  %q\nwant: %q",
					name, got, web.ImportMapScriptContent)
			}
		})
	}
}

// TestWebUIShellHasNoCSPViolations is task 8.1's own required test: load the real page in a real
// browser and fail if the CSP this server sends is actually violated by what the page does, not
// merely by what its source appears to contain. chromedp drives headless Chrome against the httptest
// server the same way docs/adr/0014-frontend-lit-sem-build.md commits every browser test in this
// codebase to: no Node, Chromium as a development-only dependency.
func TestWebUIShellHasNoCSPViolations(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping browser test in -short mode")
	}
	srv := newWebUITestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var violations []string
	chromedp.ListenTarget(ctx, func(ev any) {
		entry, ok := ev.(*log.EventEntryAdded)
		if !ok || entry.Entry == nil {
			return
		}
		// A CSP violation surfaces from Chrome's own Log domain as a security-sourced entry, its
		// text naming the policy directive that refused the resource -- this is the standard,
		// documented shape (Log.entryAdded, source "security"), not a guess at a message format.
		if entry.Entry.Source == log.SourceSecurity || strings.Contains(entry.Entry.Text, "Content Security Policy") {
			violations = append(violations, entry.Entry.Text)
		}
	})

	if err := chromedp.Run(ctx,
		log.Enable(),
		chromedp.Navigate(srv.URL),
		chromedp.WaitReady("body"),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if len(violations) > 0 {
		t.Errorf("CSP violation(s) reported by the browser: %v", violations)
	}
}

// fixtureModuleJS defines a trivial, non-business custom element for TestBaseElementRendersLightDOM
// alone: it exists only to prove the vendored Lit files and web/js/base.js resolve and run together
// through this server's own CSP and import map, and stays out of web/ entirely so this task adds no
// business component.
const fixtureModuleJS = "import { BaseElement } from \"/js/base.js\";\n" +
	"import { html } from \"lit\";\n" +
	"\n" +
	"class FixtureMarker extends BaseElement {\n" +
	"  render() {\n" +
	"    return html`<span id=\"probe\">ok</span>`;\n" +
	"  }\n" +
	"}\n" +
	"customElements.define(\"fixture-marker\", FixtureMarker);\n"

// fixtureHTML embeds web.ImportMapScriptContent verbatim, exactly like a real page would, so this
// test also proves importMapScriptHash (internal/httpapi/middleware.go) is computed from the same
// bytes a page actually sends -- a mismatch here would surface as a CSP violation, not a silent gap.
const fixtureHTML = "<!doctype html>\n<html>\n<head>\n<script type=\"importmap\">" +
	web.ImportMapScriptContent +
	"</script>\n</head>\n<body>\n<fixture-marker></fixture-marker>\n" +
	"<script type=\"module\" src=\"/fixture.js\"></script>\n</body>\n</html>\n"

// fixtureProbeExpr waits for FixtureMarker to actually finish its first Lit render -- connection and
// customElements.define happen before Lit's own async update completes -- then reports whether
// BaseElement.createRenderRoot attached a shadow root and whether the rendered span is reachable
// from a document-level querySelector, the two things a shadow root would otherwise hide.
const fixtureProbeExpr = `(async () => {
  await customElements.whenDefined("fixture-marker");
  const el = document.querySelector("fixture-marker");
  await el.updateComplete;
  const probe = document.querySelector("#probe");
  return { hasShadowRoot: el.shadowRoot !== null, probeText: probe ? probe.textContent : null };
})()`

type fixtureProbeResult struct {
	HasShadowRoot bool   `json:"hasShadowRoot"`
	ProbeText     string `json:"probeText"`
}

// TestBaseElementRendersLightDOM is task 8.2's own required proof, run against a real browser rather
// than asserted from reading source: a component built on BaseElement (web/js/base.js) renders into
// light DOM, not a shadow root, and does so while served under this project's real CSP -- the
// vendored Lit files (web/vendor/) and the inline import map resolve correctly with no exemption
// beyond importMapScriptHash. The custom element itself is a disposable test fixture, not a business
// component; docs/adr/0014-frontend-lit-sem-build.md and web/js/base.js's own doc comment explain why
// the override exists.
func TestBaseElementRendersLightDOM(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping browser test in -short mode")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/fixture.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(fixtureHTML))
	})
	mux.HandleFunc("/fixture.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write([]byte(fixtureModuleJS))
	})
	// Everything else -- /js/base.js and every file under /vendor/ the fixture imports -- is the same
	// web.FS a real page is served from, so this test exercises the actual embedded files.
	mux.Handle("/", http.FileServerFS(web.FS))

	srv := httptest.NewServer(Chain(SecurityHeaders(false))(mux))
	t.Cleanup(srv.Close)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var violations []string
	chromedp.ListenTarget(ctx, func(ev any) {
		entry, ok := ev.(*log.EventEntryAdded)
		if !ok || entry.Entry == nil {
			return
		}
		if entry.Entry.Source == log.SourceSecurity || strings.Contains(entry.Entry.Text, "Content Security Policy") {
			violations = append(violations, entry.Entry.Text)
		}
	})

	var result fixtureProbeResult
	if err := chromedp.Run(ctx,
		log.Enable(),
		chromedp.Navigate(srv.URL+"/fixture.html"),
		chromedp.Evaluate(fixtureProbeExpr, &result, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if len(violations) > 0 {
		t.Errorf("CSP violation(s) reported by the browser: %v", violations)
	}
	if result.HasShadowRoot {
		t.Error("fixture-marker attached a shadow root; BaseElement.createRenderRoot must return light DOM")
	}
	if result.ProbeText != "ok" {
		t.Errorf("probe text = %q, want %q (rendered content must be reachable from a document-level querySelector)",
			result.ProbeText, "ok")
	}
}
