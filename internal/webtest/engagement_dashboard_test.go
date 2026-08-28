package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// dashboardState is what one read of the rendered dashboard tells us, so a single evaluate answers
// every assertion below instead of a round trip per number.
type dashboardState struct {
	Crumb        string `json:"crumb"`
	Heading      string `json:"heading"`
	Status       string `json:"status"`
	KPILabels    string `json:"kpiLabels"`
	FindingCount string `json:"findingCount"`
	AssetCount   string `json:"assetCount"`
	Severities   string `json:"severities"`
	CockpitHref  string `json:"cockpitHref"`
	FindingsHref string `json:"findingsHref"`
	ReportsHref  string `json:"reportsHref"`
	DrawerOpen   bool   `json:"drawerOpen"`
}

// TestEngagementDashboardShowsRealCountsAndOpensSettings is task ENGAGEMENT-DASH-1's own proof.
// /engagement.html is an overview now, not the editing surface: what has to hold is that every
// number on it comes from the engagement's own data (the demo seed has one asset and five findings,
// one of each severity) rather than from a placeholder, that each card leads to the screen that owns
// its subject, and that the editing surface -- unchanged, and still the only way to edit -- is one
// click away in the Settings drawer.
func TestEngagementDashboardShowsRealCountsAndOpensSettings(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var state dashboardState
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-kpis", chromedp.ByQuery),
		// The findings and asset counts arrive from their own requests, after the engagement itself:
		// poll for the seeded five rather than reading whatever the first paint happened to hold.
		chromedp.Poll(`document.querySelectorAll(".peart-sevtile").length === 5`, nil),
		chromedp.Poll(`document.querySelectorAll(".peart-kpi")[1].querySelector(".peart-kpi-value")
			.textContent.trim() === "5"`, nil),
		// Assets arrive on their own request, after the findings do, so this waits for the seeded one
		// rather than reading whichever paint happened to be current.
		chromedp.Poll(`document.querySelectorAll(".peart-kpi")[2].querySelector(".peart-kpi-value")
			.textContent.trim() === "1"`, nil),
		chromedp.Evaluate(`(() => {
			const kpis = Array.from(document.querySelectorAll(".peart-kpi"));
			const value = (i) => kpis[i].querySelector(".peart-kpi-value").textContent.trim();
			const href = (sel) => document.querySelector(sel)?.getAttribute("href") ?? "";
			return {
				crumb: document.querySelector(".peart-crumbs").textContent.replace(/\s+/g, " ").trim(),
				heading: document.querySelector(".peart-hero h2").textContent.trim(),
				status: document.querySelector(".peart-hero .peart-status-badge").textContent.trim(),
				kpiLabels: kpis.map((k) => k.querySelector(".peart-kpi-label").textContent.trim()).join("|"),
				findingCount: value(1),
				assetCount: value(2),
				severities: Array.from(document.querySelectorAll(".peart-sevtile"))
					.map((tile) => tile.querySelector(".peart-sevtile-count").textContent.trim()).join(","),
				cockpitHref: href(".peart-hero-cta a"),
				findingsHref: href(".peart-card-grid a[href*='findings.html']"),
				reportsHref: href(".peart-card-grid a[href*='reports.html']"),
				drawerOpen: !!document.querySelector("dialog.peart-drawer[open]"),
			};
		})()`, &state),
	); err != nil {
		t.Fatalf("chromedp.Run (read dashboard): %v", err)
	}

	if !strings.Contains(state.Crumb, "Acme") || !strings.Contains(state.Crumb, "Teste de intrusão de demonstração") {
		t.Errorf("breadcrumb = %q, want the client and the engagement in it", state.Crumb)
	}
	if state.Heading != "Teste de intrusão de demonstração" {
		t.Errorf("hero heading = %q", state.Heading)
	}
	if state.Status != "In progress" {
		t.Errorf("status chip = %q, want the engagement's own status", state.Status)
	}
	if state.FindingCount != "5" {
		t.Errorf("findings KPI = %q, want the seeded 5", state.FindingCount)
	}
	if state.AssetCount != "1" {
		t.Errorf("assets KPI = %q, want the seeded 1", state.AssetCount)
	}
	// One finding of each severity, in the fixed critical..info order the tiles render in: counted
	// per finding, which is what makes this differ from summing the execution rollup's own
	// by-technique buckets, where a finding on two techniques would appear twice.
	if state.Severities != "1,1,1,1,1" {
		t.Errorf("severity tiles = %q, want one finding at each of the five severities", state.Severities)
	}
	for _, want := range []struct{ name, href, contains string }{
		{"cockpit", state.CockpitHref, "/cockpit.html?engagement=" + app.Demo.EngagementID},
		{"findings", state.FindingsHref, "/findings.html?engagement=" + app.Demo.EngagementID},
		{"reports", state.ReportsHref, "/reports.html?engagement=" + app.Demo.EngagementID},
	} {
		if !strings.Contains(want.href, want.contains) {
			t.Errorf("%s link = %q, want it to point at %q", want.name, want.href, want.contains)
		}
	}
	if state.DrawerOpen {
		t.Error("the settings drawer is open before anyone asked for it; this screen opens on the overview")
	}

	// The editing surface still exists, still edits, and is where the drawer says it is. The save
	// itself is asserted inside the drawer, on the surface that performed it: that this screen's own
	// hero would then show the new title is a fact about a fresh page load, which
	// TestEngagementDetailEditAndPersistOverBrowser already proves for the same edit.
	const newTitle = "Renomeado pelo drawer"
	var headingAfterSave string
	if err := chromedp.Run(ctx,
		OpenEngagementSettings(),
		// By its own text, not by position: the editing surface re-renders as its secondary loads
		// resolve, and "the first button in there" is only stable once they have.
		chromedp.Evaluate(`Array.from(document.querySelectorAll(".peart-drawer[open] peart-engagement-detail button"))
			.find((b) => b.textContent.trim() === "Edit").click()`, nil),
		chromedp.WaitVisible(`.peart-drawer[open] input[name="title"]`, chromedp.ByQuery),
		setInputValue(`.peart-drawer[open] input[name="title"]`, newTitle),
		chromedp.Click(`.peart-drawer[open] form button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-drawer[open] peart-engagement-detail h2")
			?.textContent.trim() === "`+newTitle+`"`, nil, chromedp.WithPollingTimeout(30*time.Second)),
		chromedp.Text(`.peart-drawer[open] peart-engagement-detail h2`, &headingAfterSave, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (edit through the settings drawer): %v", err)
	}
	if strings.TrimSpace(headingAfterSave) != newTitle {
		t.Errorf("heading after saving through the drawer = %q, want %q", headingAfterSave, newTitle)
	}

	watcher.Assert(t)
}
