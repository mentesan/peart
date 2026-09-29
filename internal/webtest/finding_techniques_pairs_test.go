// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/store"
)

// methodologyGET is what peart-finding-techniques asks for to know which (step, technique) pairs a
// link may name. On the findings screen it is the only component that asks: the cockpit and the
// engagement dashboard, the other two callers of api.getEngagementMethodology, are not mounted there.
// The URL carries no query, so the suffix is the whole path's end.
const methodologyGET = "/methodology"

// TestFindingTechniquesLoadsItsPairsOncePerMount is task STATE-THAT-RENDERS-IS-DECLARED's own proof
// for the second defect. _loadLinkPairs had two entrances -- connectedCallback and updated() when
// engagementId changed -- and on a first render both fire, because the property has only just been
// applied from the attribute. Every mount cost two GETs of the engagement's methodology and two of
// the technique list, in the editor and in the creation form alike. Nothing was visibly wrong, which
// is why it lasted.
//
// Counted per mount, and the mounts are counted out loud: opening a finding mounts this element once
// in the read-only view, and entering edit mode rebuilds it from a different template, which is a
// second mount and a second legitimate load. So the numbers asserted are one and then two, never
// "one per finding opened" -- a test that expected one after entering edit mode would be asking the
// element to remember across a rebuild, which it cannot and should not.
func TestFindingTechniquesLoadsItsPairsOncePerMount(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	requests := newRequestHold(ctx)

	var afterFirstMount, afterSecondMount int
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings screen",
			chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"select a finding, which mounts the section once", SelectFindingFromOverview("— low")},
		Step{"the techniques section is mounted",
			chromedp.WaitVisible("peart-finding-techniques", chromedp.ByQuery)},
		// The count means nothing until a load has actually finished: zero GETs and one GET look the
		// same to a test that counts too early.
		Step{"the pairs were asked for and answered", requests.waitGetsFinished(methodologyGET, 1)},
		// Nothing to wait for on the negative claim itself, so the page is given a round trip in which
		// a second load would have shown up.
		Step{"give a second load somewhere to show up", chromedp.Evaluate(
			`document.querySelector("peart-finding-techniques").updateComplete.then(() => true)`,
			nil, awaitPromise)},
		Step{"count the loads of the first mount", chromedp.ActionFunc(
			func(context.Context) error { afterFirstMount = requests.sentGets(methodologyGET); return nil })},
		Step{"enter edit mode, which rebuilds the section", ClickWhenStill(".peart-finding-edit")},
		Step{"the editor is on screen",
			chromedp.WaitVisible(`peart-finding-editor input[name="title"]`, chromedp.ByQuery)},
		Step{"the rebuilt section asked once more", requests.waitGetsFinished(methodologyGET, 2)},
		Step{"give a second load somewhere to show up", chromedp.Evaluate(
			`document.querySelector("peart-finding-techniques").updateComplete.then(() => true)`,
			nil, awaitPromise)},
		Step{"count the loads after the rebuild", chromedp.ActionFunc(
			func(context.Context) error { afterSecondMount = requests.sentGets(methodologyGET); return nil })},
	)
	watcher.Assert(t)

	if afterFirstMount != 1 {
		t.Errorf("%d GET(s) of the engagement's methodology for the first mount, want exactly 1: the pairs "+
			"are loaded from two entrances, and both fire on a first render", afterFirstMount)
	}
	if afterSecondMount != 2 {
		t.Errorf("%d GET(s) in total after edit mode rebuilt the section, want exactly 2 -- one per mount",
			afterSecondMount)
	}
}

// TestFindingTechniquesReloadsItsPairsWhenTheEngagementChanges is the other half of the same key: the
// load follows the engagement the pairs depend on, so it must still happen when that engagement really
// changes under a mounted element. Driven by assignment rather than by a gesture, because no screen
// changes this property today -- which is exactly why a guard could have silenced the real case
// without anyone noticing.
func TestFindingTechniquesReloadsItsPairsWhenTheEngagementChanges(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	other, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Outro engajamento para os pares",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	requests := newRequestHold(ctx)

	otherGET := "/engagements/" + other.ID + methodologyGET
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings screen",
			chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"open a finding in the editor", OpenFindingEditor("— low")},
		Step{"the techniques section is mounted",
			chromedp.WaitVisible("peart-finding-techniques", chromedp.ByQuery)},
		Step{"the first engagement's pairs were asked for",
			requests.waitGetsFinished(methodologyGET, 1)},
		Step{"hand the element another engagement", chromedp.Evaluate(fmt.Sprintf(
			`document.querySelector("peart-finding-techniques").engagementId = %q`, other.ID), nil)},
		Step{"the pairs are asked for again, for that engagement",
			requests.waitGetsFinished(otherGET, 1)},
	)
	watcher.Assert(t)

	if n := requests.sentGets(otherGET); n != 1 {
		t.Errorf("%d GET(s) of the new engagement's methodology, want exactly 1", n)
	}
}
