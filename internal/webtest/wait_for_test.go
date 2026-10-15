// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestWaitForGivesUpSayingWhatItSaw is the reason this helper exists. A wait that can only report
// "waiting for function failed: timeout" names neither what it wanted nor what was there, and the next
// reader has to instrument the page by hand to find out -- work this package has spent several tasks
// removing from its failures.
func TestWaitForGivesUpSayingWhatItSaw(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const limit = 2 * time.Second
	withShortWaitHelperLimit(t, limit)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	began := time.Now()
	err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		WaitFor("the impossible condition", `({done: false, seen: {rows: 7, state: "still loading"}})`),
	)
	took := time.Since(began)

	if err == nil {
		t.Fatal("WaitFor returned no error for a condition that is never true")
	}
	msg := err.Error()
	for _, want := range []string{"waiting for", "the impossible condition", limit.String(), "last seen",
		`"rows":7`, `"state":"still loading"`} {
		if !strings.Contains(msg, want) {
			t.Errorf("error = %q, want it to contain %q: the sentence has to name what was waited for and "+
				"what was on screen when it gave up", msg, want)
		}
	}
	// Its own limit, not the test's: riding the test deadline is what made these failures cost sixty
	// seconds and name the gesture after the one that failed.
	if took >= BrowserTestTimeout {
		t.Errorf("WaitFor took %s, want it to give up within its own limit of %s", took, limit)
	}
}

// TestWaitForSurvivesTheDocumentBeingReplaced holds a wait across a navigation the page starts on its
// own, with the condition only true in the document that arrives. That is the case chromedp.Poll
// cannot do: Poll runs inside an execution context and dies with it.
//
// What this does not prove, said out loud: that WaitFor's own retry on a replaced document does
// anything. Removing that retry leaves this test passing, five runs out of five, asking every
// millisecond as well as every tenth of a second -- chromedp.Evaluate resolves the new context itself
// and never hands the failure up. The retry is carried because the contract asks for it, not because
// anything here reaches it; see WaitFor's own comment.
func TestWaitForSurvivesTheDocumentBeingReplaced(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	// Navigation started by the page itself, from inside the waited expression's own first answer, so
	// the questions that follow land while the document is being torn down and replaced.
	const navigateThenAsk = `(() => {
		if (!window.__peartWaitForNavigated) {
			window.__peartWaitForNavigated = true;
			location.href = "/engagements.html";
		}
		return {done: location.pathname.endsWith("/engagements.html"), seen: location.pathname};
	})()`

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible("a.peart-skip-link", chromedp.ByQuery),
		WaitFor("the engagements page the page navigated itself to", navigateThenAsk),
	); err != nil {
		t.Fatalf("WaitFor across a navigation the page started: %v", err)
	}

	var where string
	if err := browserrun.Run(ctx, chromedp.Location(&where)); err != nil {
		t.Fatalf("reading the location back: %v", err)
	}
	if !strings.Contains(where, "/engagements.html") {
		t.Fatalf("the browser is at %q, so the navigation this test is about never happened", where)
	}
}

// TestWaitForReturnsARealErrorAtOnce separates "not true yet" from "this expression is broken". A
// typo in a waited expression used to cost the whole limit and then report a timeout, which reads as
// a slow page rather than as the mistake it is.
func TestWaitForReturnsARealErrorAtOnce(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const limit = 5 * time.Second
	withShortWaitHelperLimit(t, limit)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	began := time.Now()
	err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		WaitFor("a condition whose expression throws", `(() => { throw new Error("boom"); })()`),
	)
	took := time.Since(began)

	if err == nil {
		t.Fatal("WaitFor returned no error for an expression that throws")
	}
	msg := err.Error()
	if !strings.Contains(msg, "a condition whose expression throws") || !strings.Contains(msg, "boom") {
		t.Errorf("error = %q, want it to name the wait and carry the page's own message", msg)
	}
	if strings.Contains(msg, "gave up after") {
		t.Errorf("error = %q, want the broken expression reported as itself, not as a wait that expired", msg)
	}
	if took >= limit {
		t.Errorf("WaitFor took %s for an expression that throws on the first try, want it back well within "+
			"the limit of %s", took, limit)
	}
}
