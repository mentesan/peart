// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// declare records one client declaration straight through the store, with an explicit instant.
//
// Through the store and not the portal route: this suite is the internal surface, and what is under
// test is what the pentester sees once a declaration exists, not how it got there.
func declare(t *testing.T, app *App, findingID string, state store.ClientFixState, when time.Time) {
	t.Helper()
	if _, err := app.Store.DeclareClientFix(context.Background(), store.ClientFixDeclarationInput{
		FindingID: findingID, State: state, Note: "note that must not reach the list",
		DeclaredBy: "portal-user-acme", DeclaredByLabel: "Cliente Acme",
	}, when); err != nil {
		t.Fatalf("DeclareClientFix: %v", err)
	}
}

// declarationMarks is what the list rows show about declarations, keyed by the finding's display id.
type declarationMarks struct {
	Marks map[string]string `json:"marks"`
	Rows  int               `json:"rows"`
}

// readMarks reads one mark per findings row: its state class and its letter, or "" where there is no
// mark at all. Keyed by display id so an assertion names the finding and not a row number.
func readMarks(ctx context.Context, t *testing.T) declarationMarks {
	t.Helper()
	var got declarationMarks
	expr := `(() => {
		const marks = {};
		// The overview table, which is what findings.html renders: the card rows are another mode of the
		// same component and not the one this page shows.
		const rows = document.querySelectorAll("peart-findings-list .peart-findings-overview-row");
		for (const row of rows) {
			const id = row.querySelector("td")?.textContent?.trim() ?? "?";
			const mark = row.querySelector(".peart-declaration-mark");
			if (!mark) { marks[id] = ""; continue; }
			const state = [...mark.classList]
				.map((c) => c.replace("peart-declaration-mark--", ""))
				.filter((c) => c !== "peart-declaration-mark")
				.join(",");
			marks[id] = state + ":" + mark.textContent.trim();
		}
		return { marks, rows: rows.length };
	})()`
	if err := browserrun.Run(ctx, chromedp.Evaluate(expr, &got)); err != nil {
		t.Fatalf("read the declaration marks: %v", err)
	}
	return got
}

// TestFindingsListMarksEachDeclarationState is criterion 4: one finding per state plus one with none,
// and the four have to be told apart from the list alone.
func TestFindingsListMarksEachDeclarationState(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	when := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	states := map[domain.Severity]store.ClientFixState{
		domain.SeverityCritical: store.ClientFixFixed,
		domain.SeverityHigh:     store.ClientFixMitigated,
		domain.SeverityMedium:   store.ClientFixWithdrawn,
	}
	for severity, state := range states {
		declare(t, app, app.Demo.FindingID[severity], state, when)
	}
	// SeverityLow is left alone on purpose: without a finding that carries no declaration, a mark drawn
	// on every row would pass this test.

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(`peart-findings-list .peart-findings-overview-row`, chromedp.ByQuery),
		WaitFor("every seeded finding to be on the list", `({
			done: document.querySelectorAll("peart-findings-list .peart-findings-overview-row").length >= 5,
			seen: {rows: document.querySelectorAll("peart-findings-list .peart-findings-overview-row").length},
		})`),
	); err != nil {
		t.Fatalf("open the findings list: %v", err)
	}

	got := readMarks(ctx, t)
	seen := map[string]int{}
	for _, mark := range got.Marks {
		seen[mark]++
	}
	if len(seen) < 4 {
		t.Errorf("the %d rows produced only %d distinct marks (%v): three declaration states and no"+
			" declaration have to be four different things on this list, or the pentester opens the"+
			" finding to find out which", got.Rows, len(seen), seen)
	}
	var blank, withState int
	for _, mark := range got.Marks {
		if mark == "" {
			blank++
			continue
		}
		withState++
	}
	if blank == 0 {
		t.Error("every row carries a mark, so a mark says nothing: the finding nobody declared about" +
			" must have none")
	}
	if withState != len(states) {
		t.Errorf("%d rows carry a mark and %d declarations were made", withState, len(states))
	}
	for _, state := range []string{"fixed", "mitigated", "withdrawn"} {
		found := false
		for _, mark := range got.Marks {
			if len(mark) > len(state) && mark[:len(state)] == state {
				found = true
			}
		}
		if !found {
			t.Errorf("no row carries the %q mark, so that state is indistinguishable: %v", state, got.Marks)
		}
	}
}

// newDeclarationCount reads the engagement screen's count of declarations this browser has not seen.
func newDeclarationCount(ctx context.Context, t *testing.T) string {
	t.Helper()
	var text string
	expr := `(() => {
		const p = document.querySelector("peart-engagement-dashboard .peart-declaration-new");
		return p ? p.textContent.replace(/\s+/g, " ").trim() : "";
	})()`
	if err := browserrun.Run(ctx, chromedp.Evaluate(expr, &text)); err != nil {
		t.Fatalf("read the new-declaration count: %v", err)
	}
	return text
}

// TestEngagementCountsOnlyUnseenDeclarations is criterion 5, and it is one sequence on purpose: full,
// then zero after looking, then one again when a new declaration arrives. Each step alone would pass
// against an implementation that got the other two wrong.
func TestEngagementCountsOnlyUnseenDeclarations(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	first := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	declare(t, app, app.Demo.FindingID[domain.SeverityCritical], store.ClientFixFixed, first)
	declare(t, app, app.Demo.FindingID[domain.SeverityHigh], store.ClientFixMitigated, first)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	engagementURL := app.BaseURL() + "/engagement.html?id=" + app.Demo.EngagementID
	openEngagement := chromedp.Tasks{
		chromedp.Navigate(engagementURL),
		chromedp.WaitVisible(`peart-engagement-dashboard .peart-hero-chips`, chromedp.ByQuery),
		// The findings KPI, which the dashboard draws from the same list the count is computed from.
		// Waiting on the chips instead was enough when this test ran alone and not when it ran in the
		// suite: three chips are on screen before the findings come back, so the assertion read a
		// count that had not been computed yet. Wait for the thing the assertion depends on, and never
		// for the assertion itself.
		WaitFor("the dashboard to finish collecting its findings", `((() => {
			// The findings KPI by its own label, not by position: there are four KPI tiles and the
			// first one is coverage, which reads an em dash until its own read comes back. Picking by
			// index was how this wait came to be satisfied before the findings existed.
			const tile = [...document.querySelectorAll("peart-engagement-dashboard .peart-kpi")]
				.find((k) => k.querySelector(".peart-kpi-label")?.textContent?.trim() === "Findings");
			const value = tile?.querySelector(".peart-kpi-value")?.textContent?.trim() ?? "";
			return { done: Number(value) >= 5, seen: { findingsKpi: value || "(none)" } };
		})())`),
	}

	// One: nothing has been looked at, so both declarations are new.
	if err := browserrun.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin), openEngagement); err != nil {
		t.Fatalf("open the engagement: %v", err)
	}
	full := newDeclarationCount(ctx, t)
	if full == "" {
		t.Fatal("the engagement screen shows no unseen-declaration count with two declarations and an" +
			" empty watermark")
	}
	if !containsDigit(full, "2") {
		t.Errorf("the count reads %q, want it to say 2", full)
	}

	// Two: opening the findings list is what counts as having looked.
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(`peart-findings-list .peart-findings-overview-row`, chromedp.ByQuery),
		WaitFor("the watermark to be written", `({
			done: !!window.localStorage.getItem("peart.declarations.seen." + new URLSearchParams(
				location.search).get("engagement")),
			seen: {keys: Object.keys(window.localStorage)},
		})`),
		openEngagement,
	); err != nil {
		t.Fatalf("look at the findings list and come back: %v", err)
	}
	if after := newDeclarationCount(ctx, t); after != "" {
		t.Errorf("the count is still on screen after the findings list was opened: %q. Looking at the"+
			" list is what the watermark records, and nothing is unseen any more", after)
	}

	// Three: a declaration newer than the watermark is new again.
	declare(t, app, app.Demo.FindingID[domain.SeverityLow], store.ClientFixFixed,
		time.Date(2026, 4, 2, 9, 0, 0, 0, time.UTC))
	if err := browserrun.Run(ctx, openEngagement); err != nil {
		t.Fatalf("reopen the engagement: %v", err)
	}
	again := newDeclarationCount(ctx, t)
	if again == "" {
		t.Fatal("a declaration newer than the watermark produced no count: the mark is being treated" +
			" as 'seen everything' rather than as an instant")
	}
	if !containsDigit(again, "1") {
		t.Errorf("the count reads %q after one new declaration, want it to say 1", again)
	}
}

// containsDigit reports whether text carries the given number as a standalone token.
func containsDigit(text, want string) bool {
	for i := 0; i+len(want) <= len(text); i++ {
		if text[i:i+len(want)] != want {
			continue
		}
		beforeOK := i == 0 || text[i-1] < '0' || text[i-1] > '9'
		after := i + len(want)
		afterOK := after == len(text) || text[after] < '0' || text[after] > '9'
		if beforeOK && afterOK {
			return true
		}
	}
	return false
}
