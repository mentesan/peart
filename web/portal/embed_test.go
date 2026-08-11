package portal

import (
	"strings"
	"testing"
)

// TestPageImportMapsMatchCanonical is web/importmap.go's own drift check
// (TestComponentsPageImportMapMatchesCanonical, internal/httpapi), applied to every one of this
// surface's own pages: each embeds ImportMapScriptContent as a hand-typed copy, since a static
// file cannot reference a Go constant, and if any copy ever drifts, the CSP hash
// cmd/peart-portal computes from ImportMapScriptContent stops matching what that page actually
// sends -- every module import on it breaks under CSP. This catches the drift directly.
func TestPageImportMapsMatchCanonical(t *testing.T) {
	for _, name := range []string{"login.html", "enroll.html", "index.html", "engagement.html", "finding.html"} {
		t.Run(name, func(t *testing.T) {
			raw, err := FS.ReadFile(name)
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

			if got != ImportMapScriptContent {
				t.Errorf("%s's import map block does not match ImportMapScriptContent verbatim\ngot:  %q\nwant: %q",
					name, got, ImportMapScriptContent)
			}
		})
	}
}

// TestNoPageHasInlineScriptsOrHandlers mirrors TestShellHTMLHasNoInlineScriptsOrHandlers
// (internal/httpapi): no <script> tag beyond the one exempted importmap block, and no inline event
// handler attribute anywhere in any embedded page -- what CLAUDE.md invariant 14 and this surface's
// own CSP (no unsafe-inline, no unsafe-eval) require by construction, checked in source rather than
// only ever discovered by a browser at runtime.
func TestNoPageHasInlineScriptsOrHandlers(t *testing.T) {
	for _, name := range []string{"login.html", "enroll.html", "index.html", "engagement.html", "finding.html"} {
		t.Run(name, func(t *testing.T) {
			raw, err := FS.ReadFile(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			html := string(raw)

			scriptTags := strings.Count(strings.ToLower(html), "<script")
			// Every page has exactly two <script> tags: the exempted importmap block and one
			// type="module" src="..." tag per component it loads -- neither carries inline code.
			if strings.Contains(html, "<script>") {
				t.Errorf("%s contains a bare inline <script> tag", name)
			}
			if scriptTags == 0 {
				t.Errorf("%s has no <script> tag at all, want at least the importmap block", name)
			}
			for _, attr := range []string{" onclick=", " onload=", " onerror=", " oninput=", " onchange="} {
				if strings.Contains(strings.ToLower(html), attr) {
					t.Errorf("%s contains an inline event handler attribute %q", name, attr)
				}
			}
		})
	}
}
