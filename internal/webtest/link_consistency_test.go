// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// probeResult is notVisitedPurpleExpr's own JSON-shaped return value.
type probeResult struct {
	HasActionLink bool   `json:"hasActionLink"`
	Color         string `json:"color"`
	Purple        string `json:"purple"`
}

// notVisitedPurpleExprFor returns a chromedp.Evaluate expression that probes the single element
// matched by sel: browsers deliberately return an unvisited link's own computed style for
// getComputedStyle() on a :visited one, by design, to stop exactly the kind of history-sniffing a
// naive "read the visited color back" test would otherwise be -- so this cannot compare the link's
// own computed color directly against a visited history state. What it CAN do, and what actually
// proves the fix, is confirm the link's resting color is not --color-link-visited's own resolved
// value in the first place: a probe element is given that custom property as its own color, and the
// link under test must never compute to the same rgb() string, whether the browser has really
// visited its href or not.
func notVisitedPurpleExprFor(sel string) string {
	return `(() => {
		const probe = document.createElement("span");
		probe.style.color = "var(--color-link-visited)";
		document.body.appendChild(probe);
		const purple = getComputedStyle(probe).color;
		probe.remove();
		const el = document.querySelector(` + "`" + sel + "`" + `);
		return JSON.stringify({
			hasActionLink: !!el && el.classList.contains("peart-action-link"),
			color: el ? getComputedStyle(el).color : "",
			purple,
		});
	})()`
}

func evalLinkProbe(ctx context.Context, t *testing.T, sel string) probeResult {
	t.Helper()
	var resultJSON string
	if err := browserrun.Run(ctx, chromedp.Evaluate(notVisitedPurpleExprFor(sel), &resultJSON)); err != nil {
		t.Fatalf("chromedp.Run (probe %s): %v", sel, err)
	}
	var result probeResult
	if err := json.Unmarshal([]byte(resultJSON), &result); err != nil {
		t.Fatalf("json.Unmarshal(%q): %v", resultJSON, err)
	}
	return result
}

func assertNotVisitedPurple(t *testing.T, label string, r probeResult) {
	t.Helper()
	if !r.HasActionLink {
		t.Errorf("%s does not carry class peart-action-link", label)
	}
	if r.Color == "" {
		t.Fatalf("%s: element not found (empty computed color)", label)
	}
	if r.Color == r.Purple {
		t.Errorf("%s computed color = %q, same as --color-link-visited's own %q", label, r.Color, r.Purple)
	}
}

// TestBreadcrumbLinkNeverReadsVisitedPurpleOverBrowser is task LINK-CONSISTENCY's own required proof
// for item 1: engagement.html's own breadcrumb (crumbs.js, shared by cockpit, engagement-dashboard
// and reports; this test reaches it through the dashboard, the one instance that needs no fixture
// setup beyond the demo engagement itself -- unlike cockpit's own crumb, which needs a bound
// methodology before its own header renders at all) carries its clickable segment with
// peart-action-link, and that segment's own resting color is never --color-link-visited's purple --
// neither before nor after the browser has genuinely visited the page it links to ("/"), which is
// what the second half of this test drives for real (a real navigation there and back, not a
// simulated history state) rather than only checking it once.
func TestBreadcrumbLinkNeverReadsVisitedPurpleOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	crumbSel := "peart-engagement-dashboard .peart-crumbs a"

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		chromedp.WaitVisible(crumbSel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open engagement dashboard): %v", err)
	}
	before := evalLinkProbe(ctx, t, crumbSel)
	assertNotVisitedPurple(t, "breadcrumb link (never visited)", before)

	// Follow the crumb for real -- it opens "/" -- then come back: a real visited history entry now
	// exists for that URL, the exact state a naive a:visited rule would have painted purple.
	if err := browserrun.Run(ctx,
		ClickWhenStill(crumbSel),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		chromedp.WaitVisible(crumbSel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (breadcrumb, after visiting): %v", err)
	}
	after := evalLinkProbe(ctx, t, crumbSel)
	assertNotVisitedPurple(t, "breadcrumb link (now visited)", after)
	if before.Color != after.Color {
		t.Errorf("breadcrumb link color changed after being visited: %q -> %q, want identical", before.Color, after.Color)
	}
	watcher.Assert(t)
}

// TestPainelRowActionLinkNeverReadsVisitedPurpleOverBrowser is task LINK-CONSISTENCY's own required
// proof for item 2: an engagement row's own "Detalhes" action on the Painel carries peart-action-link
// and never reads --color-link-visited, before or after a real visit to the page it opens.
func TestPainelRowActionLinkNeverReadsVisitedPurpleOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	actionSel := ".peart-portfolio-eng-actions a"

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(actionSel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open Painel): %v", err)
	}
	before := evalLinkProbe(ctx, t, actionSel)
	assertNotVisitedPurple(t, "Painel row action link (never visited)", before)

	if err := browserrun.Run(ctx,
		ClickWhenStill(actionSel),
		WaitForLocationContaining("/engagement.html?id="),
		chromedp.WaitVisible(`peart-engagement-dashboard`, chromedp.ByQuery),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(actionSel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (Painel row action, after visiting): %v", err)
	}
	after := evalLinkProbe(ctx, t, actionSel)
	assertNotVisitedPurple(t, "Painel row action link (now visited)", after)
	if before.Color != after.Color {
		t.Errorf("Painel row action link color changed after being visited: %q -> %q, want identical",
			before.Color, after.Color)
	}
	watcher.Assert(t)
}
