// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"encoding/json"
	"strings"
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
// the rows a resolved card draws, each KPI's aria-busy, and -- task
// THE-CLIENT-SEGMENT-SAYS-PENDING-NOT-ABSENT -- the two places that name the client.
//
// The trail is read as its own element children rather than as text because the assertion is about
// how many segments there are and which separator precedes the title, and a flattened string answers
// neither. Separators are tagged instead of filtered here so the Go side can ask both questions of
// one reading; .peart-crumbs-sep also exists in the hero chip row, which is why the query is scoped
// to the nav. The meta line is null when the element is absent, which is a different fact from an
// empty one: no client part and no window part means the span is never rendered.
const dashboardCardStateExpr = `(() => {
  const cards = [...document.querySelectorAll("section.peart-card")].map((card) => ({
    title: (card.querySelector(".peart-card-head h3")?.textContent ?? "").trim(),
    loading: card.querySelector(".peart-card-body .peart-card-loading") !== null,
    emptyStates: card.querySelectorAll(".peart-card-empty-state").length,
    emptyTexts: card.querySelectorAll(".peart-card-empty").length,
    rows: card.querySelectorAll(".peart-card-row").length,
  }));
  const meta = document.querySelector(".peart-hero-meta");
  return JSON.stringify({
    cards: cards,
    emptyStates: document.querySelectorAll(".peart-card-empty-state").length,
    emptyTexts: document.querySelectorAll(".peart-card-empty").length,
    sevtiles: document.querySelectorAll(".peart-sevtiles").length,
    kpiBusy: [...document.querySelectorAll(".peart-kpi")].map((k) => k.getAttribute("aria-busy")),
    crumbs: [...(document.querySelector("nav.peart-crumbs")?.children ?? [])].map((el) => ({
      sep: el.classList.contains("peart-crumbs-sep"),
      text: (el.textContent ?? "").replace(/\s+/g, " ").trim(),
    })),
    heroMeta: meta === null ? null : (meta.textContent ?? "").replace(/\s+/g, " ").trim(),
  });
})()`

// dashboardPendingMark is the mark a figure wears while its own read is in flight, PENDING_MARK in
// web/js/components/engagement-dashboard.js. Written here as the escape rather than the character so
// that what the assertion compares is unambiguous in a diff.
const dashboardPendingMark = "\u2026"

type dashboardCard struct {
	Title       string `json:"title"`
	Loading     bool   `json:"loading"`
	EmptyStates int    `json:"emptyStates"`
	EmptyTexts  int    `json:"emptyTexts"`
	Rows        int    `json:"rows"`
}

type dashboardCrumb struct {
	Sep  bool   `json:"sep"`
	Text string `json:"text"`
}

type dashboardCardState struct {
	Cards       []dashboardCard  `json:"cards"`
	EmptyStates int              `json:"emptyStates"`
	EmptyTexts  int              `json:"emptyTexts"`
	Sevtiles    int              `json:"sevtiles"`
	KpiBusy     []string         `json:"kpiBusy"`
	Crumbs      []dashboardCrumb `json:"crumbs"`
	// HeroMeta is a pointer so that "the span is not there" stays distinct from "the span is there and
	// says nothing", which is the whole difference the client half of this file asserts about.
	HeroMeta *string `json:"heroMeta"`
}

// crumbLabels is the trail's segments without the separators between them.
func (s dashboardCardState) crumbLabels() []string {
	labels := make([]string, 0, len(s.Crumbs))
	for _, crumb := range s.Crumbs {
		if !crumb.Sep {
			labels = append(labels, crumb.Text)
		}
	}
	return labels
}

// crumbSeps is the separators alone, in order, which is what says whether the title is a step down
// into a client ("--" in the source, an em dash on screen) or into the engagement list ("/").
func (s dashboardCardState) crumbSeps() []string {
	seps := make([]string, 0, len(s.Crumbs))
	for _, crumb := range s.Crumbs {
		if crumb.Sep {
			seps = append(seps, crumb.Text)
		}
	}
	return seps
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
//
// The client is the exception to that shape and the subject task
// THE-CLIENT-SEGMENT-SAYS-PENDING-NOT-ABSENT added here: its absence has no element of its own to
// look for, it is a missing trail segment and a missing half of the meta line, so the assertion is
// the positive one -- the segment is there wearing the pending mark -- and the name arrives in its
// place once the read answers.
func TestNoDashboardCardClaimsEmptyBeforeItsReadAnswers(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	// Read from the fixture rather than repeating its literal: the assertion is that the trail shows
	// the client the seed created, and a copy of the name here would keep passing if the seed changed.
	demoClient, err := app.Store.GetClient(context.Background(), app.Demo.ClientID)
	if err != nil {
		t.Fatalf("read the demo client: %v", err)
	}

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
	if labels := whileHeld.crumbLabels(); len(labels) != 3 || labels[1] != dashboardPendingMark {
		t.Errorf("trail segments while the client read is held = %q, want three with the pending mark "+
			"%q in the middle: a read in flight is a name that is coming, not a client that is not there",
			labels, dashboardPendingMark)
	}
	if seps := whileHeld.crumbSeps(); len(seps) != 2 || seps[1] != "\u2014" {
		t.Errorf("trail separators while the client read is held = %q, want the second to be the em "+
			"dash the trail uses when there is a client", seps)
	}
	if whileHeld.HeroMeta == nil {
		t.Errorf("the hero meta line is absent while the client read is held, want the client label " +
			"with the pending mark")
	} else if want := ": " + dashboardPendingMark; !strings.HasSuffix(*whileHeld.HeroMeta, want) {
		t.Errorf("the hero meta line while the client read is held = %q, want it to end in %q",
			*whileHeld.HeroMeta, want)
	}
	if whileHeld.HeroMeta != nil && strings.Contains(*whileHeld.HeroMeta, demoClient.DisplayName) {
		t.Errorf("the hero meta line names the client %q before its read answered: %q",
			demoClient.DisplayName, *whileHeld.HeroMeta)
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
	if labels := afterRelease.crumbLabels(); len(labels) != 3 || labels[1] != demoClient.DisplayName {
		t.Errorf("trail segments after the client read answered = %q, want three with %q in the middle",
			labels, demoClient.DisplayName)
	}
	if afterRelease.HeroMeta == nil {
		t.Errorf("the hero meta line is absent after the client read answered, want it to name %q",
			demoClient.DisplayName)
	} else if want := ": " + demoClient.DisplayName; !strings.HasSuffix(*afterRelease.HeroMeta, want) {
		t.Errorf("the hero meta line after the client read answered = %q, want it to end in %q",
			*afterRelease.HeroMeta, want)
	}

	watcher.Assert(t)
}

// TestTheScopeCardShowsEmptyWhenItsOwnReadFails is the other half of the contract: a read that failed
// is a read that answered. The card shows what it knows, which is nothing, and never a loading body
// that would wait for an answer already given.
//
// Task THE-CLIENT-SEGMENT-SAYS-PENDING-NOT-ABSENT gave the client read the same treatment here
// instead of in a process of its own, because the fact under test is identical and because what the
// panel does with a client that failed to load must stay exactly what it did before that task: no
// trail segment, the slash separator, and no client half on the meta line. The name predates the
// second subject; the scope card is still the first thing it reads.
func TestTheScopeCardShowsEmptyWhenItsOwnReadFails(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	demoClient, err := app.Store.GetClient(context.Background(), app.Demo.ClientID)
	if err != nil {
		t.Fatalf("read the demo client: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin)); err != nil {
		t.Fatalf("chromedp.Run (log in): %v", err)
	}
	hold := newRequestHold(ctx)

	failed := []*fetch.RequestPattern{
		{URLPattern: "*://*:*/api/v1/engagements/" + app.Demo.EngagementID + "/assets*"},
		{URLPattern: "*://*:*/api/v1/clients/" + app.Demo.ClientID + "*"},
	}
	var state string
	if err := browserrun.Run(ctx,
		hold.holdPatterns(failed),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		waitForDashboardCards(),
		hold.waitPausedN(2),
		hold.fail(),
		// Three trail children is the shape of a trail with no client: the engagements link, one
		// separator, the title. Waiting for it rather than for the scope card alone is what keeps the
		// client assertions below from reading a render that has not happened yet -- the two failures
		// land in two separate catch blocks.
		WaitFor("the scope card to say it has nothing and the trail to drop the client", `(() => {
		  const scope = document.querySelectorAll("section.peart-card")[0];
		  const loading = scope?.querySelector(".peart-card-body .peart-card-loading") !== null;
		  const empty = (scope?.querySelectorAll(".peart-card-empty-state").length ?? 0) > 0;
		  const crumbs = document.querySelectorAll("nav.peart-crumbs > *").length;
		  return { done: empty && !loading && crumbs === 3,
		    seen: { empty: empty, loading: loading, crumbs: crumbs } };
		})()`),
		chromedp.Evaluate(dashboardCardStateExpr, &state),
	); err != nil {
		t.Fatalf("chromedp.Run (fail the assets and client reads): %v", err)
	}

	got := decodeDashboardCardState(t, state)
	scope := got.Cards[0]
	if scope.Loading {
		t.Errorf("the scope card still shows a loading body after its read failed: %+v", scope)
	}
	if scope.EmptyStates == 0 {
		t.Errorf("the scope card shows no empty state after its read failed: %+v", scope)
	}
	if labels := got.crumbLabels(); len(labels) != 2 {
		t.Errorf("trail segments after the client read failed = %q, want two: no client segment at all, "+
			"which is what a read that answered \"no client\" has always shown", labels)
	}
	if seps := got.crumbSeps(); len(seps) != 1 || seps[0] != "/" {
		t.Errorf("trail separators after the client read failed = %q, want the single slash", seps)
	}
	for _, label := range got.crumbLabels() {
		if label == dashboardPendingMark {
			t.Errorf("the trail still wears the pending mark after the client read failed: %q",
				got.crumbLabels())
		}
	}
	if got.HeroMeta != nil {
		t.Errorf("the hero meta line = %q after the client read failed, want the span to be absent: the "+
			"client was its only part and %q is not a client", *got.HeroMeta, demoClient.DisplayName)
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
