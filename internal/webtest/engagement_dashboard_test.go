// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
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

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var state dashboardState
	if err := browserrun.Run(ctx,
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
	//
	// No summary-then-click-Edit step any more (task ENGAGEMENT-EDIT-DRAWER-RESET): the edit drawer's
	// own default is the form itself, every open, so OpenEngagementEdit's own wait for
	// peart-engagement-detail's h2/h3 already means the title input is on screen too.
	const newTitle = "Renomeado pelo drawer"
	var headingAfterSave string
	if err := browserrun.Run(ctx,
		OpenEngagementEdit(),
		chromedp.WaitVisible(`.peart-drawer[open] input[name="title"]`, chromedp.ByQuery),
		setInputValue(`.peart-drawer[open] input[name="title"]`, newTitle),
		ClickWhenStill(`.peart-drawer[open] form button[type="submit"]`),
		WaitFor("the drawer's heading to carry the new title", `({
			done: document.querySelector(".peart-drawer[open] peart-engagement-detail h2")
				?.textContent.trim() === "`+newTitle+`",
			seen: document.querySelector(".peart-drawer[open] peart-engagement-detail h2")
				?.textContent?.trim() ?? null,
		})`),
		chromedp.Text(`.peart-drawer[open] peart-engagement-detail h2`, &headingAfterSave, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (edit through the settings drawer): %v", err)
	}
	if strings.TrimSpace(headingAfterSave) != newTitle {
		t.Errorf("heading after saving through the drawer = %q, want %q", headingAfterSave, newTitle)
	}

	watcher.Assert(t)
}

// TestEngagementDashboardHeroCompactedToOneMetaLine is task DASHBOARD-HERO-COMPACT's own proof: the
// hero used to stack the title, a .peart-hero-sub line (client, and the test window when set), and
// the .peart-hero-chips badge line -- three lines where two carry the same weight of information.
// Client folds into the chip row's own leading segment now, so .peart-hero-sub no longer exists at
// all and every one of title/client/status/methodology/locale/asset-count still reads off the single
// remaining .peart-hero-chips line.
func TestEngagementDashboardHeroCompactedToOneMetaLine(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var subLineCount int
	var chipsLineCount int
	var chipsText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-hero-chips", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-hero-chips").textContent.includes("Acme")`, nil),
		// The poll above is the client read landing, and the asset count below is a different read.
		// Since task NO-CARD-CLAIMS-EMPTY-BEFORE-ITS-READ-ANSWERS the chip carries a pending mark
		// until the assets read answers, instead of the zero the constructor used to supply, so
		// waiting for "Acme" stopped covering the count the assertion reads. This waits for the field
		// and for the render that follows it, never for the text the assertion reads: the sibling
		// above says it in its own words, wait for what the assertion depends on and never for the
		// assertion itself.
		WaitFor("the dashboard's own assets read to answer and render", `(async () => {
		  const el = document.querySelector("peart-engagement-dashboard");
		  if (!el || el._assets === undefined) return { done: false, seen: "the assets read is outstanding" };
		  await el.updateComplete;
		  return { done: true, seen: "the assets read answered" };
		})()`),
		chromedp.Evaluate(`document.querySelectorAll(".peart-hero-sub").length`, &subLineCount),
		chromedp.Evaluate(`document.querySelectorAll(".peart-hero-chips").length`, &chipsLineCount),
		chromedp.Text(".peart-hero-chips", &chipsText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if subLineCount != 0 {
		t.Errorf(".peart-hero-sub still exists (%d found), want it folded into .peart-hero-chips", subLineCount)
	}
	if chipsLineCount != 1 {
		t.Errorf("len(.peart-hero-chips) = %d, want 1 (client, status, methodology, locale, and asset count on one line)",
			chipsLineCount)
	}
	chipsText = strings.Join(strings.Fields(chipsText), " ")
	for _, want := range []string{"Acme", "In progress", "pt-BR", "asset"} {
		if !strings.Contains(chipsText, want) {
			t.Errorf("hero chip line = %q, want it to contain %q", chipsText, want)
		}
	}
}

// TestEngagementEditDrawerResetsOnReopenOverBrowser is task ENGAGEMENT-EDIT-DRAWER-RESET's own
// required proof: every open of the edit drawer lands on the same state (the form, admin's own new
// default), regardless of how many times it was opened and closed before, and text typed but never
// saved in one opening never leaks into the next. Before this task, the drawer's underlying
// peart-engagement-detail stayed mounted across opens (by design, for instant reopening) but also
// carried its own _editing flag and uncontrolled form fields forward unreset, so the very first open
// showed the summary and every open after it showed whatever was left on screen -- typed title
// included -- when it was last closed.
func TestEngagementEditDrawerResetsOnReopenOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const titleSel = `peart-engagement-detail input[name="title"]`
	const untypedJunk = "Rascunho não salvo, nunca deveria sobreviver a um reopen"

	var originalTitle string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		// First open already lands on the form (the admin default this same task establishes) --
		// covered on its own by TestEngagementDetailCloneButtonAdminOnlyOverBrowser; what this test
		// is really after starts once that form has something typed into it, closed, and reopened.
		OpenEngagementEdit(),
		chromedp.WaitVisible(titleSel, chromedp.ByQuery),
		chromedp.Value(titleSel, &originalTitle, chromedp.ByQuery),
		setInputValue(titleSel, untypedJunk),
		ClickWhenStill(`dialog[data-section="edit"] .peart-drawer-close`),
		chromedp.WaitNotPresent(`dialog[data-section="edit"][open]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open, type, close): %v", err)
	}
	if originalTitle == "" {
		t.Fatal("original title read as empty, fixture assumption broken")
	}

	var titleAfterReopen string
	if err := browserrun.Run(ctx,
		OpenEngagementEdit(),
		chromedp.WaitVisible(titleSel, chromedp.ByQuery),
		chromedp.Value(titleSel, &titleAfterReopen, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (reopen): %v", err)
	}
	watcher.Assert(t)

	// The core bug: the drawer used to reopen showing whatever was left, form or summary alike.
	// Reopening on the form at all is necessary but not sufficient -- the value check right after is
	// what actually proves the unsaved text was discarded, not merely that the same dirty <input> is
	// still there, now hidden behind a passing element-exists check.
	if titleAfterReopen == untypedJunk {
		t.Error("reopened form still shows the unsaved, never-submitted title -- it leaked across a close/reopen")
	}
	if titleAfterReopen != originalTitle {
		t.Errorf("title after reopen = %q, want the engagement's own saved title %q", titleAfterReopen, originalTitle)
	}

	// Do it again: the fix has to hold on the second reopen too, not just reset a one-shot flag the
	// first reopen already consumed.
	if err := browserrun.Run(ctx,
		setInputValue(titleSel, untypedJunk),
		ClickWhenStill(`dialog[data-section="edit"] .peart-drawer-close`),
		chromedp.WaitNotPresent(`dialog[data-section="edit"][open]`, chromedp.ByQuery),
		OpenEngagementEdit(),
		chromedp.WaitVisible(titleSel, chromedp.ByQuery),
		chromedp.Value(titleSel, &titleAfterReopen, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (second type, close, reopen): %v", err)
	}
	if titleAfterReopen != originalTitle {
		t.Errorf("title after second reopen = %q, want %q", titleAfterReopen, originalTitle)
	}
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

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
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
		if err := browserrun.Run(ctx,
			OpenEngagementDrawer(section),
			// The drawer's own heading is up before the session answers, and since task
			// THE-CONTROL-ASKS-WHAT-THE-ROUTE-REQUIRES (etapa 2) the creation form waits for that
			// answer the same way the import, clone and danger-zone blocks already did. Reading
			// without this found an empty form for an administrator, one render too early.
			waitForEngagementDetailRole(),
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
	if err := browserrun.Run(ctx, ClickWhenStill(`dialog.peart-drawer[open] .peart-drawer-close`),
		chromedp.WaitNotPresent(`dialog.peart-drawer[open]`, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (close assets drawer): %v", err)
	}

	// The danger zone appears only once _loadSession resolves and says administrator, which is
	// fire-and-forget inside the editing surface -- so this waits for it rather than reading whatever
	// the first paint after opening happened to hold.
	if err := browserrun.Run(ctx,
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
