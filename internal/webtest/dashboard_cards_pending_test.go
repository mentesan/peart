// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// dashboardPanelReadPatterns is every read peart-engagement-dashboard's own panels make, as hold
// patterns. The engagement read itself is deliberately absent: holding it leaves _status at
// "loading", the cards never render at all, and there would be nothing to assert about them.
//
// Six patterns, five requests. The methodology read is issued only after the assets read answers
// (_loadCoverage awaits listAssets and then getEngagementMethodology), so with assets held it is
// never sent, and its card shows a loading body because its field never left undefined rather than
// because the network is holding it. Both are the same fact for this test: the read has not answered.
func dashboardPanelReadPatterns(engagementID, clientID string) []*fetch.RequestPattern {
	paths := []string{
		"/api/v1/clients/" + clientID,
		"/api/v1/engagements/" + engagementID + "/assets",
		"/api/v1/engagements/" + engagementID + "/methodology",
		"/api/v1/engagements/" + engagementID + "/findings",
		"/api/v1/engagements/" + engagementID + "/reports",
		"/api/v1/engagements/" + engagementID + "/members",
	}
	patterns := make([]*fetch.RequestPattern, 0, len(paths))
	for _, path := range paths {
		patterns = append(patterns, &fetch.RequestPattern{URLPattern: "*://*:*" + path + "*"})
	}
	return patterns
}

// dashboardCardStateExpr reads, in one evaluation, everything that tells "I do not know yet" from "I
// know there is nothing" across the whole panel: the five cards with their own bodies, the two shapes
// an empty card body takes, the severity tiles that are the findings card's own way of claiming zero,
// the rows a resolved card draws, and each KPI's aria-busy.
const dashboardCardStateExpr = `(() => {
  const cards = [...document.querySelectorAll("section.peart-card")].map((card) => ({
    title: (card.querySelector(".peart-card-head h3")?.textContent ?? "").trim(),
    loading: card.querySelector(".peart-card-body .peart-card-loading") !== null,
    emptyStates: card.querySelectorAll(".peart-card-empty-state").length,
    emptyTexts: card.querySelectorAll(".peart-card-empty").length,
    rows: card.querySelectorAll(".peart-card-row").length,
  }));
  return JSON.stringify({
    cards: cards,
    emptyStates: document.querySelectorAll(".peart-card-empty-state").length,
    emptyTexts: document.querySelectorAll(".peart-card-empty").length,
    sevtiles: document.querySelectorAll(".peart-sevtiles").length,
    kpiBusy: [...document.querySelectorAll(".peart-kpi")].map((k) => k.getAttribute("aria-busy")),
  });
})()`

type dashboardCard struct {
	Title       string `json:"title"`
	Loading     bool   `json:"loading"`
	EmptyStates int    `json:"emptyStates"`
	EmptyTexts  int    `json:"emptyTexts"`
	Rows        int    `json:"rows"`
}

type dashboardCardState struct {
	Cards       []dashboardCard `json:"cards"`
	EmptyStates int             `json:"emptyStates"`
	EmptyTexts  int             `json:"emptyTexts"`
	Sevtiles    int             `json:"sevtiles"`
	KpiBusy     []string        `json:"kpiBusy"`
}

// waitForDashboardCards waits until the panel has rendered its five cards, which is the first moment
// there is anything to assert about what they claim.
func waitForDashboardCards() chromedp.Action {
	return WaitFor("the engagement dashboard to render its five cards", `(() => {
	  const n = document.querySelectorAll("section.peart-card").length;
	  return { done: n === 5, seen: n };
	})()`)
}

// TestNoDashboardCardClaimsEmptyBeforeItsReadAnswers is task
// NO-CARD-CLAIMS-EMPTY-BEFORE-ITS-READ-ANSWERS' own proof, and it is one navigation rather than one
// per card: with the panel reads held, the window between the first paint and an answer is the whole
// test instead of a few milliseconds, so a single reading inside it cannot pass by arriving late.
//
// What it asserts while held is the absence of every shape a claim of emptiness takes on this page,
// not the presence of a particular sentence: .peart-card-empty-state for the scope and methodology
// cards, .peart-card-empty for the reports and team cards, and .peart-sevtiles for the findings card,
// whose way of claiming nothing is five zeros rather than a sentence.
func TestNoDashboardCardClaimsEmptyBeforeItsReadAnswers(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin)); err != nil {
		t.Fatalf("chromedp.Run (log in): %v", err)
	}
	hold := newRequestHold(ctx)

	var held, released string
	if err := browserrun.Run(ctx,
		hold.holdPatterns(dashboardPanelReadPatterns(app.Demo.EngagementID, app.Demo.ClientID)),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		waitForDashboardCards(),
		hold.waitPausedN(5),
		chromedp.Evaluate(dashboardCardStateExpr, &held),
	); err != nil {
		t.Fatalf("chromedp.Run (read the panel with its reads held): %v", err)
	}

	whileHeld := decodeDashboardCardState(t, held)
	if len(whileHeld.Cards) != 5 {
		t.Fatalf("cards on screen = %d, want 5: %s", len(whileHeld.Cards), held)
	}
	for _, card := range whileHeld.Cards {
		if !card.Loading {
			t.Errorf("card %q shows no loading body while its read is held: %+v", card.Title, card)
		}
	}
	if whileHeld.EmptyStates != 0 {
		t.Errorf(".peart-card-empty-state count = %d while the reads are held, want 0: %s",
			whileHeld.EmptyStates, held)
	}
	if whileHeld.EmptyTexts != 0 {
		t.Errorf(".peart-card-empty count = %d while the reads are held, want 0: %s",
			whileHeld.EmptyTexts, held)
	}
	if whileHeld.Sevtiles != 0 {
		t.Errorf("severity tiles = %d while the findings read is held, want 0: the tiles are five "+
			"zeros, which is the findings card claiming it has nothing", whileHeld.Sevtiles)
	}
	for i, busy := range whileHeld.KpiBusy {
		if busy != "true" {
			t.Errorf("KPI %d has aria-busy=%q while its reads are held, want \"true\"", i, busy)
		}
	}

	if err := browserrun.Run(ctx,
		hold.release(),
		hold.waitReleasedFinished(),
		WaitFor("every card to answer with what its read brought", `(() => {
		  const cards = [...document.querySelectorAll("section.peart-card")];
		  const loading = cards.filter(
		    (c) => c.querySelector(".peart-card-body .peart-card-loading") !== null,
		  ).length;
		  const rows = document.querySelectorAll(".peart-card-row").length;
		  const sevtiles = document.querySelectorAll(".peart-sevtiles").length;
		  return { done: loading === 0 && rows > 0 && sevtiles === 1,
		    seen: { loading: loading, rows: rows, sevtiles: sevtiles } };
		})()`),
		chromedp.Evaluate(dashboardCardStateExpr, &released),
	); err != nil {
		t.Fatalf("chromedp.Run (release the reads and read the panel again): %v", err)
	}

	afterRelease := decodeDashboardCardState(t, released)
	for _, card := range afterRelease.Cards {
		if card.Loading {
			t.Errorf("card %q still shows a loading body after its read answered: %+v", card.Title, card)
		}
	}
	if afterRelease.Sevtiles != 1 {
		t.Errorf("severity tiles after release = %d, want 1", afterRelease.Sevtiles)
	}
	for i, busy := range afterRelease.KpiBusy {
		if busy != "false" {
			t.Errorf("KPI %d has aria-busy=%q after its reads answered, want \"false\"", i, busy)
		}
	}
	// The demo fixture has an asset, so the scope card is the one card whose resolved body is rows
	// rather than an empty state, and it is the card the measured layout shift came from.
	scope := afterRelease.Cards[0]
	if scope.Rows == 0 || scope.EmptyStates != 0 {
		t.Errorf("the scope card after release = %+v, want rows and no empty state", scope)
	}

	watcher.Assert(t)
}

// TestTheScopeCardShowsEmptyWhenItsOwnReadFails is the other half of the contract: a read that failed
// is a read that answered. The card shows what it knows, which is nothing, and never a loading body
// that would wait for an answer already given.
func TestTheScopeCardShowsEmptyWhenItsOwnReadFails(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin)); err != nil {
		t.Fatalf("chromedp.Run (log in): %v", err)
	}
	hold := newRequestHold(ctx)

	assetsOnly := []*fetch.RequestPattern{
		{URLPattern: "*://*:*/api/v1/engagements/" + app.Demo.EngagementID + "/assets*"},
	}
	var state string
	if err := browserrun.Run(ctx,
		hold.holdPatterns(assetsOnly),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		waitForDashboardCards(),
		hold.waitPausedN(1),
		hold.fail(),
		WaitFor("the scope card to say it has nothing", `(() => {
		  const scope = document.querySelectorAll("section.peart-card")[0];
		  const loading = scope?.querySelector(".peart-card-body .peart-card-loading") !== null;
		  const empty = (scope?.querySelectorAll(".peart-card-empty-state").length ?? 0) > 0;
		  return { done: empty && !loading, seen: { empty: empty, loading: loading } };
		})()`),
		chromedp.Evaluate(dashboardCardStateExpr, &state),
	); err != nil {
		t.Fatalf("chromedp.Run (fail the assets read): %v", err)
	}

	got := decodeDashboardCardState(t, state)
	scope := got.Cards[0]
	if scope.Loading {
		t.Errorf("the scope card still shows a loading body after its read failed: %+v", scope)
	}
	if scope.EmptyStates == 0 {
		t.Errorf("the scope card shows no empty state after its read failed: %+v", scope)
	}

	watcher.Assert(t)
}

func decodeDashboardCardState(t *testing.T, raw string) dashboardCardState {
	t.Helper()
	var got dashboardCardState
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("unreadable panel state %q: %v", raw, err)
	}
	return got
}
