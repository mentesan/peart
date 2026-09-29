// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"bytes"
	"io/fs"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/mentesan/peart/web/portal"
)

// TestTokensCSSMatchesEmbeddedFile is TokensCSS' own required proof: it returns the exact bytes
// FS carries for tokens.css, not a stale copy -- the property web/portal (task 8.14) depends on to
// serve the one asset this codebase shares between the two front-end surfaces.
func TestTokensCSSMatchesEmbeddedFile(t *testing.T) {
	want, err := FS.ReadFile("tokens.css")
	if err != nil {
		t.Fatalf("read tokens.css from FS: %v", err)
	}
	got := TokensCSS()
	if !bytes.Equal(got, want) {
		t.Errorf("TokensCSS() = %d bytes, want it identical to FS's own tokens.css (%d bytes)", len(got), len(want))
	}
}

// preU02Tokens is every custom property tokens.css declared before task U-02 added the elevation,
// interaction-state, focus-sizing, font-weight, title-step and pill-radius families. Task U-02 is
// purely additive (web/tokens.css's own doc comment on the task); every name here must keep
// existing, by this exact spelling, forever after -- a future task that renames or removes one
// would silently break every consumer that already references it, with no compile error to catch
// it, since a CSS custom property reference to a name that no longer exists just resolves to
// nothing rather than failing.
var preU02Tokens = []string{
	"--color-brand", "--color-text-on-brand",
	"--color-bg", "--color-surface", "--color-surface-raised", "--color-border",
	"--color-text", "--color-text-muted",
	"--color-focus-ring",
	"--color-severity-critical", "--color-severity-high", "--color-severity-medium",
	"--color-severity-low", "--color-severity-info",
	"--font-sans", "--font-mono",
	"--font-size-xs", "--font-size-sm", "--font-size-base", "--font-size-lg", "--font-size-xl",
	"--line-height-base",
	"--space-1", "--space-2", "--space-3", "--space-4", "--space-6", "--space-8",
	"--radius",
}

// u02Tokens is every custom property task U-02 itself adds, grouped the same way the task's own
// description grouped them: elevation, interaction states, focus sizing (paired with the
// pre-existing --color-focus-ring), font weight, one heading step past --font-size-xl, and two
// radius variants past the pre-existing --radius.
var u02Tokens = []string{
	"--shadow-sm", "--shadow-md", "--shadow-lg",
	"--color-hover", "--color-active", "--color-selected", "--color-disabled-text", "--color-disabled-bg",
	"--focus-ring-width", "--focus-ring-offset",
	"--font-weight-normal", "--font-weight-medium", "--font-weight-semibold",
	"--font-size-2xl", "--line-height-tight",
	"--radius-sm", "--radius-pill",
}

// u04Tokens is task U-04's own single addition: --color-brand-text, the brand blue's text role
// split out from --color-brand's fill role so a dark theme (the next task) can diverge the two
// without a single token trying to serve both.
var u04Tokens = []string{
	"--color-brand-text",
}

// u05Tokens is task U-05's own single addition: --color-info-bg, promoted from components.css's own
// #eff6ff literal so the dark theme block has a token to redefine instead of a value baked into a
// component's own stylesheet.
var u05Tokens = []string{
	"--color-info-bg",
}

// u07Tokens is task U-07's own single addition: --color-link-visited, since --color-brand-text
// already covers an unvisited content link's own color in both themes and does not need a token of
// its own here. The dark-theme coherence test (TestDarkThemeBlocksDeclareIdenticalTokens) is what
// enforces this token appearing in both dark blocks, not this list -- it derives its own expected
// set from the CSS itself rather than a second hardcoded list that could drift from this one.
var u07Tokens = []string{
	"--color-link-visited",
}

// TestTokensCSSDeclaresRequiredTokens is task U-02's own required proof, extended by U-04, covering
// both directions: every token that already existed is still declared by its exact name (stability,
// so a later task cannot silently rename or drop one out from under every consumer that already
// references it), and every token a task adds is now present (an empty implementation of the task
// that introduced a given group fails every case in it). A name is checked as "<name>:" rather than
// a bare substring, because several pairs here would otherwise give a false pass on each other --
// "--radius" is itself a prefix of "--radius-sm" and "--radius-pill", and "--color-brand" a prefix
// of "--color-brand-text", but the same trap would resurface silently the next time a name is added
// that happens to prefix another.
func TestTokensCSSDeclaresRequiredTokens(t *testing.T) {
	css := string(TokensCSS())

	groups := []struct {
		label  string
		tokens []string
	}{
		{"pre-existing", preU02Tokens},
		{"new in U-02", u02Tokens},
		{"new in U-04", u04Tokens},
		{"new in U-05", u05Tokens},
		{"new in U-07", u07Tokens},
	}

	tests := make([]struct{ group, name string }, 0)
	for _, g := range groups {
		for _, name := range g.tokens {
			tests = append(tests, struct{ group, name string }{g.label, name})
		}
	}

	for _, tt := range tests {
		t.Run(tt.group+"/"+tt.name, func(t *testing.T) {
			if !strings.Contains(css, tt.name+":") {
				t.Errorf("tokens.css does not declare %s (%s)", tt.name, tt.group)
			}
		})
	}
}

// interfaceCSSFiles is every stylesheet task U-04 requires to never use --color-brand as a text
// color again, read through the same embed mechanism the running app itself serves them from -- not
// a copy on disk a test could drift from what actually ships. portal/components.css and
// portal/shell.css come from web/portal's own FS (a distinct embed.FS, ADR 0007's "nenhum código
// compartilhado entre as duas superfícies além dos tokens"), not this package's FS.
var interfaceCSSFiles = map[string]func() ([]byte, error){
	"components.css":        func() ([]byte, error) { return FS.ReadFile("components.css") },
	"portal/components.css": func() ([]byte, error) { return portal.FS.ReadFile("components.css") },
	"portal/shell.css":      func() ([]byte, error) { return portal.FS.ReadFile("shell.css") },
}

// TestNoTextColorUsesBrandFill is task U-04's other required proof, and the invariant the whole
// task exists to establish: brand blue used as a text color must always go through
// --color-brand-text, never the bare --color-brand fill token, because the dark theme task right
// after this one gives the two different values and any survivor here would pick the wrong one.
//
// Each line is trimmed and matched by prefix, not a bare substring search, for two collisions a
// plain strings.Contains would miss: "color: var(--color-brand)" is itself a suffix of
// "border-color: var(--color-brand)", "border-top-color: var(--color-brand)" and
// "border-bottom-color: var(--color-brand)" -- all three legitimately still use the fill token and
// must not be flagged, and a prefix check on the trimmed line is what tells "color:" the property
// apart from "...-color:" the tail of a different property. The closing parenthesis in the prefix
// itself is what keeps this from also matching "color: var(--color-brand-text)" -- --color-brand is
// a prefix of --color-brand-text, the same collision TestTokensCSSDeclaresRequiredTokens' own
// name+":" check exists to avoid on the token-declaration side.
func TestNoTextColorUsesBrandFill(t *testing.T) {
	const forbidden = "color: var(--color-brand)"
	for name, read := range interfaceCSSFiles {
		t.Run(name, func(t *testing.T) {
			data, err := read()
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			for _, line := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), forbidden) {
					t.Errorf("%s still uses %q for text color; it must use --color-brand-text instead", name, forbidden)
				}
			}
		})
	}
}

// darkThemeTokenNames returns the sorted set of custom property names declared inside the CSS block
// that opens right after startMarker, up to that block's own closing "}". This is safe without a
// real CSS parser only because every declaration in a dark-theme block here is a plain custom
// property with no braces of its own -- the first "}" after startMarker really is the block's own
// close, never a nested rule's.
func darkThemeTokenNames(t *testing.T, css, startMarker string) []string {
	t.Helper()
	i := strings.Index(css, startMarker)
	if i == -1 {
		t.Fatalf("tokens.css does not contain %q", startMarker)
	}
	rest := css[i+len(startMarker):]
	end := strings.Index(rest, "}")
	if end == -1 {
		t.Fatalf("no closing brace found for the block opened by %q", startMarker)
	}
	block := rest[:end]

	var names []string
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "--") {
			continue
		}
		colon := strings.Index(line, ":")
		if colon == -1 {
			continue
		}
		names = append(names, strings.TrimSpace(line[:colon]))
	}
	sort.Strings(names)
	return names
}

// TestDarkThemeBlocksDeclareIdenticalTokens is task U-05's own required coherence proof: the
// automatic block (@media (prefers-color-scheme: dark)'s own :root:not([data-theme="light"])) and
// the selector-ready block (:root[data-theme="dark"]) must declare exactly the same set of token
// names, or a future explicit theme switch would disagree with what the OS preference already shows
// -- the most likely way for the two to drift apart is a later edit that touches one block and
// forgets the other, which is exactly what this test exists to catch.
func TestDarkThemeBlocksDeclareIdenticalTokens(t *testing.T) {
	css := string(TokensCSS())
	media := darkThemeTokenNames(t, css, `:root:not([data-theme="light"]) {`)
	attribute := darkThemeTokenNames(t, css, `:root[data-theme="dark"] {`)

	if len(media) == 0 {
		t.Fatal("no tokens found in the prefers-color-scheme dark block")
	}
	if !reflect.DeepEqual(media, attribute) {
		t.Errorf("dark theme blocks declare different tokens:\n  prefers-color-scheme: %v\n  data-theme=\"dark\":    %v",
			media, attribute)
	}
}

// eff6ffCheckFiles is every stylesheet task U-05 requires to no longer carry the raw #eff6ff
// literal: the dark theme depends on that background being a token (--color-info-bg) it can
// redefine, not a value baked into a component's own CSS. Read through each file's own real embed
// mechanism, the same reasoning interfaceCSSFiles above already follows. tokens.css is the one
// exception, handled separately below: it is where --color-info-bg's own value has to live.
var eff6ffCheckFiles = map[string]func() ([]byte, error){
	"shell.css":             func() ([]byte, error) { return FS.ReadFile("shell.css") },
	"components.css":        func() ([]byte, error) { return FS.ReadFile("components.css") },
	"portal/components.css": func() ([]byte, error) { return portal.FS.ReadFile("components.css") },
	"portal/shell.css":      func() ([]byte, error) { return portal.FS.ReadFile("shell.css") },
}

// TestNoEff6ffLiteralRemains is task U-05's other required proof: the raw hex literal must not
// survive anywhere in the interface CSS once --color-info-bg exists to name it.
func TestNoEff6ffLiteralRemains(t *testing.T) {
	for name, read := range eff6ffCheckFiles {
		t.Run(name, func(t *testing.T) {
			data, err := read()
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			if strings.Contains(strings.ToLower(string(data)), "#eff6ff") {
				t.Errorf("%s still contains the #eff6ff literal; it must use var(--color-info-bg) instead", name)
			}
		})
	}
}

// TestEff6ffOnlyOnTokenDefinition is tokens.css's own version of the same proof, adjusted for the
// one place the literal is supposed to exist: --color-info-bg's own declaration. The task's file
// list for "no #eff6ff anywhere" names tokens.css alongside the others, which taken literally would
// contradict the very first step of this task (declaring --color-info-bg: #eff6ff there) -- this
// keeps the spirit of that check (nothing hardcodes the color a second time, e.g. inside the dark
// block by mistake) without asserting something the task's own first step makes impossible.
func TestEff6ffOnlyOnTokenDefinition(t *testing.T) {
	data, err := FS.ReadFile("tokens.css")
	if err != nil {
		t.Fatalf("read tokens.css: %v", err)
	}

	var offenders []string
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.Contains(strings.ToLower(trimmed), "#eff6ff") {
			continue
		}
		if strings.HasPrefix(trimmed, "--color-info-bg:") {
			continue
		}
		offenders = append(offenders, trimmed)
	}
	if len(offenders) > 0 {
		t.Errorf("tokens.css contains #eff6ff outside --color-info-bg's own declaration: %v", offenders)
	}
}

// extractBracedBlock returns the content between the first "{" after startMarker and its own
// matching "}", counting nested braces as it goes. This is what darkThemeTokenNames' own simpler
// "stop at the first }" trick cannot do for prefers-reduced-motion's own @media block: that block
// holds nested selector rules, each with braces of its own, so the outer block's real close is not
// the first "}" encountered.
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

// TestReducedMotionBlockNeutralizesAnimations is task U-06's own required proof. extractBracedBlock
// itself already fails clearly if the @media (prefers-reduced-motion: reduce) block is missing
// entirely; the two subtests below check that, inside it, the two animations this task targets get
// the specific treatment the task calls for -- not a blanket "* { animation: none }" that would
// pass this test while doing the wrong thing for .peart-field--highlight, whose pulse needs a
// static replacement, not simply no replacement. The spinner (peart-spin) is deliberately not
// checked here: components.css's own comment on the block documents why it keeps animating.
func TestReducedMotionBlockNeutralizesAnimations(t *testing.T) {
	data, err := FS.ReadFile("components.css")
	if err != nil {
		t.Fatalf("read components.css: %v", err)
	}
	css := string(data)

	block := extractBracedBlock(t, css, "@media (prefers-reduced-motion: reduce)")

	t.Run("elevation transition neutralized", func(t *testing.T) {
		rule := extractBracedBlock(t, block, ".peart-evidence-thumb")
		if !strings.Contains(rule, "transition: none") {
			t.Errorf(".peart-evidence-thumb's own reduced-motion rule does not set transition: none:\n%s", rule)
		}
	})

	t.Run("field highlight pulse gets a static replacement", func(t *testing.T) {
		rule := extractBracedBlock(t, block, ".peart-field--highlight input")
		if !strings.Contains(rule, "animation: none") {
			t.Errorf(".peart-field--highlight's own reduced-motion rule does not disable the pulse animation:\n%s", rule)
		}
		if !strings.Contains(rule, "box-shadow:") || strings.Contains(rule, "box-shadow: none") {
			t.Errorf(".peart-field--highlight's own reduced-motion rule does not apply a static highlight box-shadow:\n%s", rule)
		}
	})
}

// TestContentLinksUseThemedColors is task U-07's own required proof, narrowed by task
// LINK-CONSISTENCY: every <a> in .app-content must use the themed tokens, not fall through to the
// browser's own unvisited/visited defaults, which read poorly against a dark background. Checked as
// full rule prefixes ("<selector> {" and the exact declaration line trimmed), not a loose substring
// search, so this cannot be satisfied by, say, a `.app-content a` rule that exists but sets the wrong
// property, or a coincidental appearance of the var() call somewhere unrelated.
func TestContentLinksUseThemedColors(t *testing.T) {
	data, err := FS.ReadFile("shell.css")
	if err != nil {
		t.Fatalf("read shell.css: %v", err)
	}
	css := string(data)

	t.Run("no unscoped visited rule remains", func(t *testing.T) {
		// The root cause task LINK-CONSISTENCY fixed: an unscoped ".app-content a:visited" painted
		// every nav/action <a> in .app-content purple, breadcrumbs and row actions included, not only
		// the one real prose link it was written for. This is the direct regression guard -- every
		// other subtest here checks that the replacement rules exist and say the right thing, but none
		// of them would notice this exact string coming back elsewhere in the file.
		if strings.Contains(css, ".app-content a:visited") {
			t.Error("shell.css still declares the unscoped .app-content a:visited rule task " +
				"LINK-CONSISTENCY removed -- every nav/action <a> in .app-content would read visited-purple again")
		}
	})

	t.Run("unvisited base rule", func(t *testing.T) {
		// ".app-content a" is deliberately the marker, not a more specific one -- Index finds the
		// leftmost occurrence, which is the base rule as long as it precedes every other rule that
		// also starts with this text (.app-content a.peart-action-link, .app-content a.peart-button)
		// in source order, which it does.
		rule := extractBracedBlock(t, css, ".app-content a")
		if !strings.Contains(rule, "color: var(--color-brand-text)") {
			t.Errorf(".app-content a does not set color: var(--color-brand-text):\n%s", rule)
		}
	})

	t.Run("prose content link visited", func(t *testing.T) {
		// .peart-content-link is the narrow, opt-in target for a real prose/citation link (cockpit.js's
		// own external technique references) -- the only <a> in .app-content allowed to read
		// visited-purple, task LINK-CONSISTENCY's whole point being that nothing else does.
		rule := extractBracedBlock(t, css, ".app-content .peart-content-link:visited")
		if !strings.Contains(rule, "color: var(--color-link-visited)") {
			t.Errorf(".app-content .peart-content-link:visited does not set color: var(--color-link-visited):\n%s", rule)
		}
	})

	t.Run("action link never reads visited", func(t *testing.T) {
		// .peart-action-link (breadcrumbs, Painel row actions) groups :link and :visited under one
		// declaration block sharing the same color -- there is no separate ":visited" rule for this
		// class to diverge in, which is itself the proof it never turns purple.
		rule := extractBracedBlock(t, css, ".app-content a.peart-action-link,")
		if !strings.Contains(rule, "color: var(--color-brand-text)") {
			t.Errorf(".app-content a.peart-action-link does not set color: var(--color-brand-text):\n%s", rule)
		}
		if strings.Contains(rule, "var(--color-link-visited)") {
			t.Errorf(".app-content a.peart-action-link reads the visited-link color:\n%s", rule)
		}
	})

	t.Run("button-shaped link never reads visited", func(t *testing.T) {
		// Same shape as the action-link case: .peart-button and .peart-button--primary/--danger each
		// group :link and :visited under one shared declaration block.
		base := extractBracedBlock(t, css, ".app-content a.peart-button,")
		if !strings.Contains(base, "color: var(--color-text)") {
			t.Errorf(".app-content a.peart-button does not set color: var(--color-text):\n%s", base)
		}
		filled := extractBracedBlock(t, css, ".app-content a.peart-button--primary,")
		if !strings.Contains(filled, "color: var(--color-text-on-brand)") {
			t.Errorf(".app-content a.peart-button--primary does not set color: var(--color-text-on-brand):\n%s", filled)
		}
		if strings.Contains(base, "var(--color-link-visited)") || strings.Contains(filled, "var(--color-link-visited)") {
			t.Errorf("a button-shaped link reads the visited-link color: base=%q filled=%q", base, filled)
		}
	})
}

// TestFormErrorParagraphOnlyDefinedInBase is task U-10's own required proof: BaseElement.formError
// (web/js/base.js) is the single place that may write `class="peart-setup-error"` into a template,
// so role="alert" is guaranteed wherever that class appears. Every .js file under js/ is read
// through FS itself, not off disk directly, for the same reason every other test in this file
// does -- what a running server actually serves is what gets checked. A component that reintroduces
// the literal directly (instead of calling this.formError(...)) fails this test immediately, with no
// need to remember to check by hand the next time a form is added.
//
// U-12 rider: this test couples to the literal form `class="peart-setup-error` of the helper in
// base.js. Renaming the class, or changing how the attribute is written, requires updating this
// test in the same commit -- and, since U-12, the portal's own mirror in web/portal/embed_test.go
// (TestFormErrorParagraphOnlyDefinedInBase), which asserts the identical thing for its own surface.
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
