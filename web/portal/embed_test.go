// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"io/fs"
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

// TestEveryPageLinksFavicon is task UI-01's own required guard: every embedded page must declare the
// favicon in its own <head>, the same "a document that cannot silently drift" spirit
// TestSecurityVerificationCitesOnlyRealTests already gives docs/security-verification.md, applied
// here to a future page that forgets the four <link> tags every page under web/portal/ carries
// today. Mirrors internal/httpapi's own TestEveryShellPageLinksFavicon.
func TestEveryPageLinksFavicon(t *testing.T) {
	const wantLink = `<link rel="icon" href="/assets/favicon.svg" type="image/svg+xml">`
	for _, name := range []string{"login.html", "enroll.html", "index.html", "engagement.html", "finding.html"} {
		t.Run(name, func(t *testing.T) {
			raw, err := FS.ReadFile(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			if !strings.Contains(string(raw), wantLink) {
				t.Errorf("%s does not contain %s", name, wantLink)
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

// extractBracedBlock mirrors web/embed_test.go's own helper of the same name: the content between
// the first "{" after startMarker and its own matching "}", counting nested braces so this stays
// correct even if a future rule here nests one. Not shared across packages as a common helper --
// ADR 0007's own "nenhum código compartilhado entre as duas superfícies" already rules that out for
// this front-end pair, and a ~20-line helper does not earn a shared package for two call sites.
func extractBracedBlock(t *testing.T, css, startMarker string) string {
	t.Helper()
	i := strings.Index(css, startMarker)
	if i == -1 {
		t.Fatalf("components.css does not contain %q", startMarker)
	}
	rest := css[i+len(startMarker):]
	open := strings.Index(rest, "{")
	if open == -1 {
		t.Fatalf("no opening brace found after %q", startMarker)
	}
	depth := 1
	for j, c := range rest[open+1:] {
		switch c {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return rest[open+1 : open+1+j]
			}
		}
	}
	t.Fatalf("no matching closing brace found for the block opened by %q", startMarker)
	return ""
}

// TestEvidenceLinkUsesThemedColor is task U-08's own required proof: the portal's own non-image
// evidence link (.peart-evidence-list a, finding-detail.js's own _renderEvidence) must use the
// themed brand color, not the browser's own unvisited-link default, which reads poorly against the
// dark theme this stylesheet already inherits from tokens.css.
func TestEvidenceLinkUsesThemedColor(t *testing.T) {
	data, err := FS.ReadFile("components.css")
	if err != nil {
		t.Fatalf("read components.css: %v", err)
	}
	rule := extractBracedBlock(t, string(data), ".peart-evidence-list a")
	if !strings.Contains(rule, "color: var(--color-brand-text)") {
		t.Errorf(".peart-evidence-list a does not set color: var(--color-brand-text):\n%s", rule)
	}
}

// TestFormErrorParagraphOnlyDefinedInBase mirrors the internal surface's own test of the same name
// (web/embed_test.go): task U-12's portal twin of U-10, BaseElement.formError (js/base.js) is the
// single place that may write `class="peart-setup-error"` into a template, so role="alert" is
// guaranteed wherever that class appears -- login-form.js and enroll-form.js's own two error
// paragraphs included. See web/embed_test.go's own rider comment on its twin: renaming the class,
// or changing how the attribute is written, requires updating both surfaces' copies together.
func TestFormErrorParagraphOnlyDefinedInBase(t *testing.T) {
	const literal = `class="peart-setup-error`
	const definingFile = "js/base.js"

	var offenders []string
	err := fs.WalkDir(FS, "js", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".js") {
			return nil
		}
		data, err := FS.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), literal) && path != definingFile {
			offenders = append(offenders, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk js/: %v", err)
	}

	if len(offenders) > 0 {
		t.Errorf("%s appears outside %s, in: %v -- route the error paragraph through this.formError(...) instead",
			literal, definingFile, offenders)
	}

	// The helper itself must still actually be there -- an empty implementation of this task (the
	// literal removed everywhere and never reintroduced in base.js either) would otherwise pass the
	// check above vacuously.
	baseData, err := FS.ReadFile(definingFile)
	if err != nil {
		t.Fatalf("read %s: %v", definingFile, err)
	}
	if !strings.Contains(string(baseData), literal) {
		t.Errorf("%s does not define %s at all", definingFile, literal)
	}
}
