// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
)

// TestTextareaSizeModulePixelExactAndPerKey is task SIZE-MEM-1's own required proof for
// web/js/textarea-size.js, driven entirely through the module's own exported functions -- no native
// resize-handle drag, which a headless browser does not reproduce reliably (confirmed the hard way
// in task TABLE-POLISH's own zebra-hover check and task TEXTAREA-RESIZE's own control run). Checks
// the task's own three named assertions: pixel-exact (not snapped to a tier), per-finding (no
// cross-finding sharing), and the draft -> real id migration handoff.
func TestTextareaSizeModulePixelExactAndPerKey(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	type result struct {
		StyleForA       string `json:"styleForA"`
		StyleForB       string `json:"styleForB"`
		MigratedStyle   string `json:"migratedStyle"`
		OldKeyGoneAfter bool   `json:"oldKeyGoneAfter"`
	}
	const script = `(async () => {
		localStorage.clear();
		const m = await import("/js/textarea-size.js");

		// rememberHeightOnResize reads event.currentTarget.offsetHeight only -- a plain object
		// stands in for the real MouseEvent a mouseup listener would receive, exactly as much of it
		// as the function actually touches.
		m.rememberHeightOnResize({ currentTarget: { offsetHeight: 237 } }, "finding:aaa:technical_description");
		const styleForA = m.rememberedHeightStyle("finding:aaa:technical_description");

		// A different finding's own same field key must not see it: per-finding, not global.
		const styleForB = m.rememberedHeightStyle("finding:bbb:technical_description");

		// finding-create.js's own draft -> real id handoff.
		m.rememberHeightOnResize({ currentTarget: { offsetHeight: 199 } }, "finding:new:executive_summary");
		m.migrateTextareaSizes("finding:new", "finding:ccc");
		const migratedStyle = m.rememberedHeightStyle("finding:ccc:executive_summary");
		const oldKeyGoneAfter = m.rememberedHeightStyle("finding:new:executive_summary") === "";

		return { styleForA, styleForB, migratedStyle, oldKeyGoneAfter };
	})()`
	var r result
	if err := browserrun.Run(ctx,
		// /login.html, not "/": this test signs nobody in, and "/" mounts the identity element, which
		// redirects a session-less visitor to the login page. The module below was then imported into a
		// document that was navigating away, which CDP reports as "Inspected target navigated or
		// closed" -- an infrastructure-looking failure with an ordinary cause (task
		// BROWSER-WAITS-MATCH-ASSERTIONS). The login page is where that redirect lands, so it stays put,
		// and /js/textarea-size.js is served to any page alike.
		chromedp.Navigate(app.BaseURL()+"/login.html"),
		chromedp.WaitReady("body"),
		chromedp.Evaluate(script, &r, func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if r.StyleForA != "height: 237px;" {
		t.Errorf("rememberedHeightStyle after a 237px resize = %q, want %q", r.StyleForA, "height: 237px;")
	}
	if r.StyleForB != "" {
		t.Errorf("rememberedHeightStyle for a different finding's own same field = %q, want \"\" (no cross-finding sharing)", r.StyleForB)
	}
	if r.MigratedStyle != "height: 199px;" {
		t.Errorf("rememberedHeightStyle after migrateTextareaSizes(new -> ccc) = %q, want %q", r.MigratedStyle, "height: 199px;")
	}
	if !r.OldKeyGoneAfter {
		t.Error("finding:new:executive_summary is still set after migrateTextareaSizes, want it removed")
	}

	watcher.Assert(t)
}

// TestTextareaSizeAppliesExactPixelPerFindingOverBrowser is the real-DOM half of task SIZE-MEM-1's
// own proof: a height seeded directly into localStorage (the same effect a real drag would have had)
// renders as that exact pixel height on the one finding it names, and NOT on a different finding's
// own copy of the same field -- through the real render path (data-size-key, applyRememberedHeights),
// not the module in isolation. watcher.Assert below is what proves applyRememberedHeights' own CSSOM
// write (element.style.setProperty) never trips docs/security.md section 11's CSP (style-src 'self',
// no unsafe-inline): a naive style="..." attribute binding would have been silently dropped by the
// real browser's own CSP enforcement, not by anything this test asserts on directly, so exercising
// finding-editor.js's own real render() end to end is what this test checks that the sibling test
// above -- the module in isolation, no real page -- cannot.
func TestTextareaSizeAppliesExactPixelPerFindingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	findingA := app.Demo.FindingID[domain.SeverityHigh]
	findingB := app.Demo.FindingID[domain.SeverityLow]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var heightA, heightB string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		// LoginAs only sets a cookie (network.SetCookie), it never navigates -- localStorage is not
		// reachable at all on the browser's own starting about:blank page, so a real same-origin
		// navigation has to happen first before seeding it.
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitReady("body"),
		chromedp.Evaluate(`localStorage.setItem("peart:textarea-size:finding:`+findingA+`:technical_description", "222")`, nil),

		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingA),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		ClickWhenStill(`.peart-finding-edit`),
		chromedp.WaitVisible(`textarea[name="technical_description"]`, chromedp.ByQuery),
		chromedp.Evaluate(`getComputedStyle(document.querySelector('textarea[name="technical_description"]')).height`, &heightA),

		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingB),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		ClickWhenStill(`.peart-finding-edit`),
		chromedp.WaitVisible(`textarea[name="technical_description"]`, chromedp.ByQuery),
		chromedp.Evaluate(`getComputedStyle(document.querySelector('textarea[name="technical_description"]')).height`, &heightB),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if heightA != "222px" {
		t.Errorf("finding A's own technical_description height = %q, want %q (the remembered pixel value)", heightA, "222px")
	}
	if heightB == "222px" {
		t.Errorf("finding B's own technical_description height = %q, want it NOT to inherit finding A's own remembered size", heightB)
	}

	watcher.Assert(t)
}
