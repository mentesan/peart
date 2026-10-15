// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// setPrefersColorScheme is DARK-CONTROLS's own shorthand for emulation.SetEmulatedMedia's own
// prefers-color-scheme feature, the only one every test in this file ever needs.
func setPrefersColorScheme(value string) chromedp.Action {
	return emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{
		{Name: "prefers-color-scheme", Value: value},
	})
}

// TestColorSchemeFollowsThemeOverBrowser is task DARK-CONTROLS's own required proof that
// web/tokens.css now declares color-scheme per theme: without it, native control chrome (select
// popups, the date input's own spin buttons/calendar icon, scrollbars) stays light regardless of
// every other token being dark. Checked both ways, in the same tab, since a fixed value that just
// happened to match one theme would not prove it actually tracks prefers-color-scheme at all.
func TestColorSchemeFollowsThemeOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var darkColorScheme string
	if err := browserrun.Run(ctx,
		setPrefersColorScheme("dark"),
		chromedp.Navigate(app.BaseURL()+"/login.html"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		chromedp.Evaluate(`getComputedStyle(document.documentElement).colorScheme`, &darkColorScheme),
	); err != nil {
		t.Fatalf("chromedp.Run (dark): %v", err)
	}
	if darkColorScheme != "dark" {
		t.Errorf("colorScheme under prefers-color-scheme=dark = %q, want %q", darkColorScheme, "dark")
	}

	var lightColorScheme string
	if err := browserrun.Run(ctx,
		setPrefersColorScheme("light"),
		chromedp.Evaluate(`getComputedStyle(document.documentElement).colorScheme`, &lightColorScheme),
	); err != nil {
		t.Fatalf("chromedp.Run (light): %v", err)
	}
	if lightColorScheme != "light" {
		t.Errorf("colorScheme under prefers-color-scheme=light = %q, want %q", lightColorScheme, "light")
	}

	watcher.Assert(t)
}

// TestCoverageControlsMatchThemedFieldBackgroundInDarkOverBrowser is task DARK-CONTROLS's own
// required proof for MUDANÇA 2: under the dark theme, the Coverage screen's own bulk-apply select
// and a per-row select must resolve to the same background-color as an ordinary themed .peart-field
// control, not the browser's own light default that a duplicated, background-less rule used to leave
// them with. A relative comparison against a freshly built .peart-field probe (removed right after
// reading it) is what this asserts, rather than a hardcoded hex string -- the same
// getComputedStyle().backgroundColor call, in the same document, is guaranteed to format both sides
// identically regardless of which literal color token value is currently in effect.
func TestCoverageControlsMatchThemedFieldBackgroundInDarkOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seedCoverageFixture(t, app, app.Demo.EngagementID)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	type colors struct {
		Probe string `json:"probeColor"`
		Bulk  string `json:"bulkColor"`
		Row   string `json:"rowColor"`
	}
	var got colors
	if err := browserrun.Run(ctx,
		setPrefersColorScheme("dark"),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/coverage.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-coverage-category", chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const probe = document.createElement("label");
			probe.className = "peart-field";
			const input = document.createElement("input");
			probe.appendChild(input);
			document.body.appendChild(probe);
			const probeColor = getComputedStyle(input).backgroundColor;
			probe.remove();
			const bulkColor = getComputedStyle(document.querySelector(".peart-coverage-bulk select")).backgroundColor;
			const rowColor = getComputedStyle(document.querySelector(".peart-coverage-row select")).backgroundColor;
			return { probeColor, bulkColor, rowColor };
		})()`, &got),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	for name, color := range map[string]string{"bulk": got.Bulk, "row": got.Row} {
		if color == "" || color == "rgb(255, 255, 255)" || color == "rgba(0, 0, 0, 0)" {
			t.Errorf("%s control background-color = %q, must not be the browser's own light/transparent default", name, color)
		}
	}
	if got.Bulk != got.Probe {
		t.Errorf("bulk select background-color = %q, want %q (matching a themed .peart-field control)", got.Bulk, got.Probe)
	}
	if got.Row != got.Probe {
		t.Errorf("row select background-color = %q, want %q (matching a themed .peart-field control)", got.Row, got.Probe)
	}

	watcher.Assert(t)
}
