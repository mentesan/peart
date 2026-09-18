package webtest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// composeTabsFixture is a finding covering three techniques, which is what it takes to tell "the tab I
// opened stayed open" from "the tab at that position stayed selected": with three, unlinking the one
// in the middle moves every position after it.
type composeTabsFixture struct {
	engagementID string
	findingID    string
	otherID      string
	techniqueIDs []string
	externalIDs  []string
	stepID       string
	spareID      string
	spareExt     string
}

func newComposeTabsFixture(t *testing.T, app *App) composeTabsFixture {
	t.Helper()
	ctx := context.Background()
	base := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, base.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	if len(base.techniqueIDs) < 4 {
		t.Fatalf("the fixture step carries %d techniques; this case needs four", len(base.techniqueIDs))
	}

	content := store.FindingInput{
		AssetID: app.Demo.AssetID, Title: "Composed finding", Severity: domain.SeverityHigh,
		ExecutiveSummary: "Resumo.", TechnicalDescription: "Descrição.", Recommendation: "The pentester's own wording.",
	}
	findingID, err := app.Store.CreateFindingFromTechnique(ctx, app.Demo.EngagementID, app.Demo.AssetID,
		base.stepID, base.techniqueIDs[0], content, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}
	for _, techniqueID := range base.techniqueIDs[1:3] {
		if _, err := app.Store.LinkTechnique(ctx, findingID, techniqueID, base.stepID); err != nil {
			t.Fatalf("LinkTechnique: %v", err)
		}
	}
	// A second finding on two techniques, for the case that leaves this one: a finding with a single
	// technique has no tabs at all, so it could not show whether a selection survived the switch.
	otherID, err := app.Store.CreateFindingFromTechnique(ctx, app.Demo.EngagementID, app.Demo.AssetID,
		base.stepID, base.techniqueIDs[0], content, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique (the other finding): %v", err)
	}
	if _, err := app.Store.LinkTechnique(ctx, otherID, base.techniqueIDs[1], base.stepID); err != nil {
		t.Fatalf("LinkTechnique (the other finding): %v", err)
	}

	fx := composeTabsFixture{
		engagementID: app.Demo.EngagementID, findingID: findingID, otherID: otherID,
		techniqueIDs: base.techniqueIDs[:3], stepID: base.stepID, spareID: base.techniqueIDs[3],
	}
	for _, techniqueID := range append(append([]string{}, fx.techniqueIDs...), fx.spareID) {
		detail, err := app.Store.GetTechnique(ctx, techniqueID, "en")
		if err != nil {
			t.Fatalf("GetTechnique: %v", err)
		}
		if techniqueID == fx.spareID {
			fx.spareExt = detail.ExternalID
			continue
		}
		fx.externalIDs = append(fx.externalIDs, detail.ExternalID)
	}
	return fx
}

// selectedComposeTabExpr reads, from the screen, which tab of the recommendation field is the open one:
// its label and its position. Read off aria-selected, the same thing a screen reader answers with,
// never off the element's own state -- a selection that only the object agrees with is not a selection
// the pentester can see.
func selectedComposeTabExpr(findingID string) string {
	return fmt.Sprintf(`(() => {
		const tabs = Array.from(document.querySelectorAll('[id^="compose-%s-recommendation-"][role="tab"]'));
		const index = tabs.findIndex((tab) => tab.getAttribute("aria-selected") === "true");
		return JSON.stringify({
			label: index === -1 ? "" : tabs[index].textContent.trim(),
			index: index,
			tabs: tabs.length,
		});
	})()`, findingID)
}

type composeTabState struct {
	Label string `json:"label"`
	Index int    `json:"index"`
	Tabs  int    `json:"tabs"`
}

func readSelectedTab(t *testing.T, ctx context.Context, findingID string) composeTabState {
	t.Helper()
	var raw string
	if err := chromedp.Run(ctx, chromedp.Evaluate(selectedComposeTabExpr(findingID), &raw)); err != nil {
		t.Fatalf("read the selected tab: %v", err)
	}
	var state composeTabState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		t.Fatalf("decode the selected tab %q: %v", raw, err)
	}
	return state
}

// TestComposeTabSurvivesAnAnnounceAndANewLink covers the two ways the selection used to be thrown
// away: an announce that changes nothing, and a link added beside the one being read. The tab is
// opened by clicking it, and read back from the screen.
func TestComposeTabSurvivesAnAnnounceAndANewLink(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newComposeTabsFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		OpenFindingForEditing(t, app, fx.findingID),
		ClickWhenStill("#compose-"+fx.findingID+"-recommendation-2"),
	); err != nil {
		t.Fatalf("chromedp.Run (open the second technique's tab): %v", err)
	}

	opened := readSelectedTab(t, ctx, fx.findingID)
	if opened.Index != 2 || opened.Tabs != 3 {
		t.Fatalf("after clicking, the open tab is %+v, want the third of three: the case never reached the "+
			"state it is about", opened)
	}

	// An announce that changes nothing: the element re-reads its own links and announces them, which is
	// what it does after every write, and what used to close this tab.
	//
	// Waited for at the document, where the announce actually lands, and not by this element's own
	// updateComplete: the re-read is a request, so the promise resolves long before the event arrives,
	// and the reading after it would be of a tab nothing had touched yet -- green for the wrong reason.
	var announced bool
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`(() => {
			window.__composeAnnounces = 0;
			document.addEventListener("peart-finding-techniques-changed", () => { window.__composeAnnounces++; });
			return true;
		})()`, nil),
		chromedp.Evaluate(`document.querySelector("peart-finding-techniques")._loadLinks()`, nil),
		chromedp.Evaluate(`(async () => {
			const deadline = Date.now() + 5000;
			while (window.__composeAnnounces === 0 && Date.now() < deadline) {
				await new Promise((r) => setTimeout(r, 20));
			}
			await document.querySelector("peart-finding-editor").updateComplete;
			return window.__composeAnnounces > 0;
		})()`, &announced, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (announce again): %v", err)
	}
	if !announced {
		t.Fatal("the techniques element never announced again: the case about surviving an announce never " +
			"reached one")
	}
	afterAnnounce := readSelectedTab(t, ctx, fx.findingID)
	if afterAnnounce != opened {
		t.Errorf("an announce that changed no link moved the open tab from %+v to %+v", opened, afterAnnounce)
	}

	// A new link, added the way a pentester adds one.
	if err := chromedp.Run(ctx,
		ClickWhenStill(".peart-finding-form .peart-finding-technique-add-toggle"),
		chromedp.Poll(`(() => {
			const select = document.querySelector(".peart-finding-form select[name='link_technique']");
			return !!select && Array.from(select.options).some((o) => o.value.startsWith("`+fx.spareID+`:"));
		})()`, nil),
		chromedp.Evaluate(`(() => {
			const select = document.querySelector(".peart-finding-form select[name='link_technique']");
			select.value = Array.from(select.options).find((o) => o.value.startsWith("`+fx.spareID+`:")).value;
			select.dispatchEvent(new Event("change", { bubbles: true }));
		})()`, nil),
		chromedp.Click(".peart-finding-form .peart-finding-technique-add button", chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-finding-form .peart-finding-tchip").length === 4`, nil),
		chromedp.Evaluate(`document.querySelector("peart-finding-editor").updateComplete.then(() => true)`,
			nil, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (link a fourth technique): %v", err)
	}
	afterLink := readSelectedTab(t, ctx, fx.findingID)
	if afterLink.Label != opened.Label {
		t.Errorf("linking another technique moved the open tab from %q to %q", opened.Label, afterLink.Label)
	}
	if afterLink.Tabs != 4 {
		t.Errorf("the strip shows %d tabs after the fourth link, want 4", afterLink.Tabs)
	}
	watcher.Assert(t)
}

// TestComposeTabFollowsItsTechniqueThroughAnUnlink is the pair of cases position cannot tell apart:
// unlinking the technique being read falls back to the finding's own content, and unlinking another
// one leaves the same technique's tab open even though its position moved.
func TestComposeTabFollowsItsTechniqueThroughAnUnlink(t *testing.T) {
	RequireChrome(t)

	tests := []struct {
		name       string
		openTab    int // position in the strip: 1 and 2 are the second and third techniques
		unlinkChip int // which chip is removed, 1-based, one per link in the same order as the tabs
		wantLabel  func(fx composeTabsFixture) string
	}{
		{
			name: "the technique being read is unlinked",
			// Its own tab is gone, so the field falls back to the finding's own content.
			openTab: 1, unlinkChip: 2,
			wantLabel: func(composeTabsFixture) string { return "" },
		},
		{
			name: "another technique is unlinked and the positions move",
			// The third technique's tab stays open although it is the second one now.
			openTab: 2, unlinkChip: 2,
			wantLabel: func(fx composeTabsFixture) string { return fx.externalIDs[2] },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := New(t)
			fx := newComposeTabsFixture(t, app)

			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()
			watcher := NewWatcher(ctx, t)

			if err := chromedp.Run(ctx,
				chromedp.EmulateViewport(1440, 900),
				LoginAs(app.BaseURL(), app.Demo.Admin),
				chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
				chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
				OpenFindingForEditing(t, app, fx.findingID),
				ClickWhenStill(fmt.Sprintf("#compose-%s-recommendation-%d", fx.findingID, tt.openTab)),
			); err != nil {
				t.Fatalf("chromedp.Run (open a reference tab): %v", err)
			}
			opened := readSelectedTab(t, ctx, fx.findingID)
			if opened.Index != tt.openTab {
				t.Fatalf("the open tab is %+v, want position %d", opened, tt.openTab)
			}

			if err := chromedp.Run(ctx,
				ClickWhenStill(fmt.Sprintf(
					".peart-finding-form .peart-finding-tchip:nth-of-type(%d) .peart-finding-tchip-remove", tt.unlinkChip)),
				chromedp.Poll(`document.querySelectorAll(".peart-finding-form .peart-finding-tchip").length === 2`, nil),
				chromedp.Evaluate(`document.querySelector("peart-finding-editor").updateComplete.then(() => true)`,
					nil, awaitPromise),
			); err != nil {
				t.Fatalf("chromedp.Run (unlink): %v", err)
			}

			after := readSelectedTab(t, ctx, fx.findingID)
			want := tt.wantLabel(fx)
			if want == "" {
				if after.Index != 0 {
					t.Errorf("after unlinking the technique being read the open tab is %+v, want the finding's "+
						"own content, the first one", after)
				}
			} else {
				if after.Index == 0 || !strings.Contains(after.Label, want) {
					t.Errorf("after unlinking another technique the open tab is %+v, want the one naming %q: the "+
						"selection follows its technique, not a position", after, want)
				}
			}
			watcher.Assert(t)
		})
	}
}

// TestComposeTabSelectionDiesWithTheFinding is the boundary on the other side: the tabs of the finding
// arrived at have nothing to do with the tabs of the one left.
func TestComposeTabSelectionDiesWithTheFinding(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newComposeTabsFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		OpenFindingForEditing(t, app, fx.findingID),
		ClickWhenStill("#compose-"+fx.findingID+"-recommendation-1"),
	); err != nil {
		t.Fatalf("chromedp.Run (open a reference tab): %v", err)
	}
	if opened := readSelectedTab(t, ctx, fx.findingID); opened.Index != 1 {
		t.Fatalf("the open tab is %+v, want the second: the case never reached the state it is about", opened)
	}

	if err := chromedp.Run(ctx, OpenFindingForEditing(t, app, fx.otherID)); err != nil {
		t.Fatalf("chromedp.Run (switch findings): %v", err)
	}
	after := readSelectedTab(t, ctx, fx.otherID)
	if after.Index != 0 {
		t.Errorf("the finding arrived at opens with %+v selected, want its own content, the first tab", after)
	}
	watcher.Assert(t)
}
