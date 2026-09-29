// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"math"
	"strconv"
	"strings"
	"testing"
)

// aaContrastMinimum is WCAG 2.2's own 1.4.3 threshold for normal-size text: 4.5:1. A content link is
// prose-sized, never the large-text exception (3:1), so this is the one number every check below
// compares against.
const aaContrastMinimum = 4.5

// tokenValues extracts every "--name: value;" declaration inside the block startMarker opens, the
// same "stop at the first top-level }" extraction darkThemeTokenNames (embed_test.go) already uses
// for names alone -- this is its sibling for values, since a contrast check needs the hex a token
// actually resolves to, not merely that the token exists.
func tokenValues(t *testing.T, css, startMarker string) map[string]string {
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

	values := make(map[string]string)
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "--") {
			continue
		}
		colon := strings.Index(line, ":")
		if colon == -1 {
			continue
		}
		name := strings.TrimSpace(line[:colon])
		value := strings.TrimSpace(strings.TrimSuffix(line[colon+1:], ";"))
		values[name] = value
	}
	return values
}

// hexToRGB parses a "#rrggbb" token value into its three channels, 0-255. t.Fatal on anything else
// (a var() reference, an rgb()/hsl() function, a bare CSS keyword): every token this file checks is
// declared as a literal hex, and a check that silently skipped a non-hex value would stop meaning
// anything the moment one drifted to a different notation.
func hexToRGB(t *testing.T, hex string) (r, g, b float64) {
	t.Helper()
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) != 6 {
		t.Fatalf("value %q is not a 6-digit hex color", hex)
	}
	channel := func(s string) float64 {
		v, err := strconv.ParseUint(s, 16, 8)
		if err != nil {
			t.Fatalf("value %q is not a 6-digit hex color: %v", hex, err)
		}
		return float64(v)
	}
	return channel(hex[0:2]), channel(hex[2:4]), channel(hex[4:6])
}

// srgbChannelToLinear and relativeLuminance implement WCAG 2's own contrast formula
// (https://www.w3.org/TR/WCAG21/#dfn-relative-luminance) -- the same math
// internal/webtest/editor_adjust7_test.go already established for a computed-style check; this is
// the hex-literal-input sibling a static token check needs, since there is no live page to read
// getComputedStyle from here.
func srgbChannelToLinear(c float64) float64 {
	c = c / 255
	if c <= 0.03928 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func relativeLuminance(r, g, b float64) float64 {
	return 0.2126*srgbChannelToLinear(r) + 0.7152*srgbChannelToLinear(g) + 0.0722*srgbChannelToLinear(b)
}

func contrastRatio(r1, g1, b1, r2, g2, b2 float64) float64 {
	l1 := relativeLuminance(r1, g1, b1)
	l2 := relativeLuminance(r2, g2, b2)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

// TestVisitedContentLinkMeetsAAInBothThemes is task VISITED-LINK-TEAL's own required gate:
// --color-link-visited against every surface a content link (.peart-content-link, shell.css) can
// actually render on -- --color-bg, --color-surface and --color-surface-raised, all three, since a
// value that only clears the lightest of the three would fail the moment a link happened to sit on
// one of the others -- must clear WCAG AA (4.5:1) in both the light :root and both dark blocks alike
// (task U-05's own TestDarkThemeBlocksDeclareIdenticalTokens already guarantees the two dark blocks
// agree on token names; this checks the value each actually carries).
func TestVisitedContentLinkMeetsAAInBothThemes(t *testing.T) {
	css := string(TokensCSS())

	themes := []struct {
		name   string
		marker string
	}{
		{"light", ":root {"},
		{"dark (prefers-color-scheme)", `:root:not([data-theme="light"]) {`},
		{"dark (data-theme attribute)", `:root[data-theme="dark"] {`},
	}
	backgrounds := []string{"--color-bg", "--color-surface", "--color-surface-raised"}

	for _, theme := range themes {
		t.Run(theme.name, func(t *testing.T) {
			values := tokenValues(t, css, theme.marker)
			linkHex, ok := values["--color-link-visited"]
			if !ok {
				t.Fatalf("--color-link-visited not declared in the %s block", theme.name)
			}
			lr, lg, lb := hexToRGB(t, linkHex)

			for _, bg := range backgrounds {
				bgHex, ok := values[bg]
				if !ok {
					t.Fatalf("%s not declared in the %s block", bg, theme.name)
				}
				br, bg2, bb := hexToRGB(t, bgHex)
				ratio := contrastRatio(lr, lg, lb, br, bg2, bb)
				if ratio < aaContrastMinimum {
					t.Errorf("--color-link-visited (%s) vs %s (%s) = %.2f:1, want >= %.1f:1",
						linkHex, bg, bgHex, ratio, aaContrastMinimum)
				}
			}
		})
	}
}

// TestVisitedContentLinkDistinctFromUnvisited is the ticket's own "não colapsar visitado e
// não-visitado na mesma cor": --color-link-visited must never equal --color-brand-text (the
// unvisited content link's own color, tokens.css's own doc comment on --color-link-visited), in
// either theme -- a value chosen purely to clear the AA gate above, with no floor on how close it
// may drift to the unvisited color, would satisfy that check while making the two indistinguishable.
func TestVisitedContentLinkDistinctFromUnvisited(t *testing.T) {
	css := string(TokensCSS())

	themes := []struct {
		name   string
		marker string
	}{
		{"light", ":root {"},
		{"dark (prefers-color-scheme)", `:root:not([data-theme="light"]) {`},
		{"dark (data-theme attribute)", `:root[data-theme="dark"] {`},
	}

	for _, theme := range themes {
		t.Run(theme.name, func(t *testing.T) {
			values := tokenValues(t, css, theme.marker)
			visited, ok := values["--color-link-visited"]
			if !ok {
				t.Fatalf("--color-link-visited not declared in the %s block", theme.name)
			}
			unvisited, ok := values["--color-brand-text"]
			if !ok {
				t.Fatalf("--color-brand-text not declared in the %s block", theme.name)
			}
			if strings.EqualFold(visited, unvisited) {
				t.Errorf("--color-link-visited (%s) equals --color-brand-text (%s) in the %s theme; "+
					"a visited content link would be indistinguishable from an unvisited one",
					visited, unvisited, theme.name)
			}
		})
	}
}
