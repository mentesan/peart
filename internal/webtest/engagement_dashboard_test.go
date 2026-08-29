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
		// The client's name is its own request too, and the crumb renders the segments it has: without
		// waiting, this reads a trail that is correct but not yet complete.
		chromedp.Poll(`document.querySelector(".peart-crumbs").textContent.includes("Acme")`, nil),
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
		OpenEngagementEdit(),
		// By its own text, not by position: the editing surface re-renders as its secondary loads
		// resolve, and "the first button in there" is only stable once they have. Edit itself is one
		// of those -- it renders only once _loadSession answers administrator -- so this waits for it
		// to exist before reaching for it.
		chromedp.Poll(`Array.from(document.querySelectorAll(".peart-drawer[open] peart-engagement-detail button"))
			.some((b) => b.textContent.trim() === "Edit")`, nil),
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

// TestEngagementDrawersAreFocusedAndFitTheirPanel is task ENGAGEMENT-DASH-2's own proof. Three
// things have to hold at once: each trigger opens its own drawer and not the others; each drawer
// shows only its own section of the editing surface (the metadata form is not in the assets drawer,
// the danger zone is not in the metadata one); and the form inside fits, which is the regression
// this fixes -- the new-asset form used to run past the panel's right edge, because this stylesheet
// sets no box-sizing and a full-width control is really 100% plus its own padding.
func TestEngagementDrawersAreFocusedAndFitTheirPanel(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-kpis", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open dashboard): %v", err)
	}

	// contentOf reports what one drawer holds, and whether it fits: which sections rendered, and
	// whether its own body scrolls sideways.
	contentOf := func(t *testing.T, section string) (fields string, overflows bool, openDrawers int) {
		t.Helper()
		var state struct {
			Fields      string `json:"fields"`
			Overflows   bool   `json:"overflows"`
			OpenDrawers int    `json:"openDrawers"`
		}
		if err := chromedp.Run(ctx,
			OpenEngagementDrawer(section),
			chromedp.Evaluate(`(() => {
				const drawer = document.querySelector("dialog.peart-drawer[open]");
				const body = drawer.querySelector(".peart-drawer-body");
				return {
					fields: Array.from(drawer.querySelectorAll("input[name], textarea[name], .peart-danger-zone"))
						.map((el) => el.getAttribute("name") ?? "danger-zone").join(","),
					overflows: body.scrollWidth > body.clientWidth + 1,
					openDrawers: document.querySelectorAll("dialog.peart-drawer[open]").length,
				};
			})()`, &state),
		); err != nil {
			t.Fatalf("chromedp.Run (read %s drawer): %v", section, err)
		}
		return state.Fields, state.Overflows, state.OpenDrawers
	}

	assetFields, assetOverflow, openCount := contentOf(t, "assets")
	if !strings.Contains(assetFields, "name") {
		t.Errorf("assets drawer fields = %q, want the new-asset form in it", assetFields)
	}
	if strings.Contains(assetFields, "danger-zone") || strings.Contains(assetFields, "title") {
		t.Errorf("assets drawer fields = %q, want only the asset material", assetFields)
	}
	if assetOverflow {
		t.Error("the assets drawer's own body scrolls sideways: the form does not fit the panel")
	}
	if openCount != 1 {
		t.Errorf("open drawers = %d, want exactly the one that was asked for", openCount)
	}

	// Closing before the next one, since these are three dialogs over the same surface and only one
	// is ever meant to be modal at a time.
	if err := chromedp.Run(ctx, chromedp.Click(`dialog.peart-drawer[open] .peart-drawer-close`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`dialog.peart-drawer[open]`, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (close assets drawer): %v", err)
	}

	// The danger zone appears only once _loadSession resolves and says administrator, which is
	// fire-and-forget inside the editing surface -- so this waits for it rather than reading whatever
	// the first paint after opening happened to hold.
	if err := chromedp.Run(ctx,
		OpenEngagementSettings(),
		chromedp.Poll(`document.querySelector("dialog.peart-drawer[open] .peart-danger-zone") !== null`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (wait for the danger zone): %v", err)
	}
	settingsFields, settingsOverflow, _ := contentOf(t, "settings")
	if !strings.Contains(settingsFields, "danger-zone") {
		t.Errorf("settings drawer = %q, want the danger zone in it", settingsFields)
	}
	if settingsOverflow {
		t.Error("the settings drawer's own body scrolls sideways")
	}

	watcher.Assert(t)
}
