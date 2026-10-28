// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// testCasesPattern holds the one read this test is about: a framework's own test cases, with or
// without the include_inactive filter, which is the pair of questions that can be in flight at
// once.
func testCasesPattern() []*fetch.RequestPattern {
	return []*fetch.RequestPattern{{URLPattern: "*://*:*/api/v1/frameworks/*/test-cases*"}}
}

const testCasesLoadingSel = frameworkDrawerSel + ` p[data-loading="test-cases"]`

// loadingKeysSizeExpr reads how many test-case reads the component considers in flight. It is the
// synchronisation, never the assertion: the assertion below is about the indicator on screen, and
// this only answers "has the stale read been processed yet", which nothing in the DOM can say.
//
// It shrinks under both the correct and the broken implementation, which is what makes it usable
// as a barrier: keyed on the question the set goes from two entries to one, keyed on the framework
// id both reads collapse onto the same entry and it goes from one to zero.
const loadingKeysSizeExpr = `(document.querySelector("peart-framework-list")?._testCasesLoadingKeys?.size ?? -1)`

// TestTheTestCaseSpinnerFollowsTheQuestionNotTheFramework is task
// THE-SPINNER-FOLLOWS-THE-QUESTION-NOT-THE-FRAMEWORK.
//
// Toggling "show inactive" twice in quick succession leaves two reads of the same framework in
// flight asking different questions. The generation guard in _loadTestCases discards the stale
// answer, correctly, and its finally then releases the loading mark. Keyed on the framework id,
// that mark was shared by both reads, so the stale one released it while the current read was
// still out: the indicator left the screen over a table still showing the previous answer, which
// is the one moment it had something to say.
//
// Not a spinner that stays up too long. A spinner that leaves too early, which is the harder
// failure to notice, because the screen looks settled and is not.
func TestTheTestCaseSpinnerFollowsTheQuestionNotTheFramework(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	mustCreateContentTestFramework(t, app, "spinner")

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	// Opening the drawer loads the active-only list once. That read is let through before any
	// holding starts, so the two reads held below are exactly the two this test is about.
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		chromedp.Poll(`document.querySelector("peart-framework-list")?.textContent.includes("Content Test Framework")`, nil),
		clickFrameworkRowButton("Content Test Framework", "View"),
		chromedp.WaitVisible(frameworkDrawerSel+" table", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("open the framework drawer: %v", err)
	}

	checkbox := frameworkDrawerSel + ` input[type="checkbox"]`
	var keysWhileBothHeld, keysAfterStaleLanded int
	var loadingWhileBothHeld, loadingAfterStaleLanded int

	if err := browserrun.Run(ctx,
		hold.holdPatterns(testCasesPattern()),
		// Two toggles: the first asks for the inactive cases, the second takes the question back.
		// Both reads are held, so what is a few milliseconds against a real server is the whole
		// test here and an assertion inside the window cannot pass by arriving late.
		ClickWhenStill(checkbox),
		ClickWhenStill(checkbox),
		hold.waitPausedN(2),
		WaitFor("the indicator to be up while both reads are held", fmt.Sprintf(`(() => {
			const up = !!document.querySelector(%q);
			return {done: up, seen: {loading: up, keys: %s}};
		})()`, testCasesLoadingSel, loadingKeysSizeExpr)),
		chromedp.Evaluate(loadingKeysSizeExpr, &keysWhileBothHeld),
		chromedp.Evaluate(fmt.Sprintf(`document.querySelectorAll(%q).length`, testCasesLoadingSel),
			&loadingWhileBothHeld),
	); err != nil {
		t.Fatalf("hold both reads: %v", err)
	}

	if loadingWhileBothHeld != 1 {
		t.Fatalf("the indicator is on screen %d time(s) with both reads held, want 1: the premise of"+
			" this test is gone and the assertion below would pass for the wrong reason",
			loadingWhileBothHeld)
	}

	if err := browserrun.Run(ctx,
		// Only the first, which is the stale one: the second question is the one the checkbox now
		// shows, and it stays in flight.
		hold.releaseFirst(),
		hold.waitReleasedFinished(),
		// Barrier, not assertion: wait until the component has actually finished with the stale
		// read, so what is read next is the state after its finally ran rather than before it.
		WaitFor("the stale read to be processed by the component", fmt.Sprintf(`(() => {
			const keys = %s;
			return {done: keys >= 0 && keys < %d, seen: {keys, want: "fewer than %d"}};
		})()`, loadingKeysSizeExpr, keysWhileBothHeld, keysWhileBothHeld)),
		chromedp.Evaluate(loadingKeysSizeExpr, &keysAfterStaleLanded),
		chromedp.Evaluate(fmt.Sprintf(`document.querySelectorAll(%q).length`, testCasesLoadingSel),
			&loadingAfterStaleLanded),
	); err != nil {
		t.Fatalf("let the stale read land: %v", err)
	}

	if loadingAfterStaleLanded != 1 {
		t.Errorf("the indicator is on screen %d time(s) after the stale read landed, want 1: the"+
			" current read is still in flight and the table still shows the previous answer, so"+
			" removing the one sign that something is happening says the screen has settled when"+
			" it has not (loading keys left: %d)", loadingAfterStaleLanded, keysAfterStaleLanded)
	}

	// The current read lands: now the indicator is allowed to go, and the table is the answer to
	// the question the checkbox shows.
	if err := browserrun.Run(ctx,
		hold.release(),
		WaitFor("the indicator to leave once the current read lands", fmt.Sprintf(`(() => {
			const up = document.querySelectorAll(%q).length;
			return {done: up === 0, seen: {loading: up, keys: %s}};
		})()`, testCasesLoadingSel, loadingKeysSizeExpr)),
	); err != nil {
		t.Fatalf("let the current read land: %v", err)
	}

	watcher.Assert(t)
}
