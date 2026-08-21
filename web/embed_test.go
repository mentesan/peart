package web

import (
	"bytes"
	"strings"
	"testing"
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

// TestTokensCSSDeclaresRequiredTokens is task U-02's own required proof, covering both directions:
// every token that already existed is still declared by its exact name (stability, so a later task
// cannot silently rename or drop one out from under every consumer that already references it), and
// every token this task adds is now present (an empty implementation of this task fails every case
// in u02Tokens below). A name is checked as "<name>:" rather than a bare substring, because several
// pairs here would otherwise give a false pass on each other -- "--radius" is itself a prefix of
// "--radius-sm" and "--radius-pill", and "--color-focus-ring" of nothing else here today, but the
// same trap would resurface silently the next time a name is added that happens to prefix another.
func TestTokensCSSDeclaresRequiredTokens(t *testing.T) {
	css := string(TokensCSS())

	tests := make([]struct{ group, name string }, 0, len(preU02Tokens)+len(u02Tokens))
	for _, name := range preU02Tokens {
		tests = append(tests, struct{ group, name string }{"pre-existing", name})
	}
	for _, name := range u02Tokens {
		tests = append(tests, struct{ group, name string }{"new in U-02", name})
	}

	for _, tt := range tests {
		t.Run(tt.group+"/"+tt.name, func(t *testing.T) {
			if !strings.Contains(css, tt.name+":") {
				t.Errorf("tokens.css does not declare %s (%s)", tt.name, tt.group)
			}
		})
	}
}
