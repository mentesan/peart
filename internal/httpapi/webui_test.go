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
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/web"
)

func newWebUITestServer(t *testing.T) *httptest.Server {
	t.Helper()
	r := NewRouter()
	RegisterWebUIRoutes(r, web.FS)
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

// inlineHandlerAttr matches an HTML attribute of the "on<event>=" shape (onclick=, onload=, and so
// on): the exact thing a CSP without unsafe-inline refuses to execute, and the exact thing this test
// confirms the shell's own source never contains in the first place, independent of what a browser
// would or would not have caught.
var inlineHandlerAttr = regexp.MustCompile(`(?i)\son[a-z]+\s*=`)

// TestShellHTMLHasNoInlineScriptsOrHandlers checks the embedded source directly: no <script> tag and
// no inline event handler attribute anywhere, the two things docs/adr/0014's own task text names by
// name ("nenhum manipulador de evento inline, nenhum <script> embutido").
func TestShellHTMLHasNoInlineScriptsOrHandlers(t *testing.T) {
	raw, err := web.FS.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	html := string(raw)

	if strings.Contains(strings.ToLower(html), "<script") {
		t.Error("index.html contains a <script> tag, want none: task 8.1 ships no JavaScript yet")
	}
	if loc := inlineHandlerAttr.FindString(html); loc != "" {
		t.Errorf("index.html contains an inline event handler attribute: %q", loc)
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
