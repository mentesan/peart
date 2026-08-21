package web

import (
	"bytes"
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
