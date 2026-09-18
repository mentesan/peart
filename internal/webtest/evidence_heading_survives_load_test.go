package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
)

// evidenceReadPattern is the annotator's own list read, the request these tests hold open to keep the
// section in its loading state for as long as they need it.
func evidenceReadPattern() []*fetch.RequestPattern {
	return []*fetch.RequestPattern{{URLPattern: "*://*:*/api/v1/findings/*/evidence"}}
}

// stashHeadingExpr keeps the heading control this test is about, and puts the keyboard on it. Both
// readings afterwards are about this exact node: whether it is still the one in the document, and
// whether it still has focus.
const stashHeadingExpr = `(() => {
	const el = document.querySelector("` + evidenceHeadingToggle + `");
	if (!el) return false;
	window.__peartHeadingNode = el;
	el.focus();
	return document.activeElement === el;
})()`

// headingAfterLoadExpr answers the three questions that tell a surviving node from a rebuilt one.
// isConnected is what names the defect: a heading Lit threw away is still a perfectly good object in
// the stashed reference, it is simply no longer in the document.
const headingAfterLoadExpr = `(() => {
	const now = document.querySelector("` + evidenceHeadingToggle + `");
	return {
		same: window.__peartHeadingNode === now,
		connected: !!window.__peartHeadingNode && window.__peartHeadingNode.isConnected,
		focused: document.activeElement === now,
		items: document.querySelector("peart-evidence-annotator")._items.length,
		placeholders: document.querySelectorAll("peart-evidence-annotator peart-list-state[state=loading]").length,
	};
})()`

type headingAfterLoad struct {
	Same         bool `json:"same"`
	Connected    bool `json:"connected"`
	Focused      bool `json:"focused"`
	Items        int  `json:"items"`
	Placeholders int  `json:"placeholders"`
}

// TestEvidenceHeadingSurvivesTheLoad is task EVIDENCE-HEADING-SURVIVES-THE-LOAD's own proof: the
// heading and its disclosure are one node across the annotator's change of state, not a new node that
// merely matches the same selector.
//
// The annotator used to return three alternative templates, one per status, with the heading inside
// each. Lit reuses nodes within a template and discards the tree whole when the template itself
// changes, so every loading-to-ready transition rebuilt the control: focus put on it while the list
// was in flight was lost when the list arrived (the consequence that exists with no test to see it),
// and a browser test that had resolved that node clicked into nothing -- "Could not find node with
// given id" in the 32ef850 gate run.
//
// Identity, never the selector: two different nodes match the same selector, which is the defect
// itself. And the transition has to be real -- an annotator that never left loading would preserve
// the node for the wrong reason -- so the item count is read on both sides of it.
func TestEvidenceHeadingSurvivesTheLoad(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	findingID := app.Demo.FindingID[domain.SeverityCritical]
	app.SeedEvidence(t, findingID, "held1.png", 10, 10)
	app.SeedEvidence(t, findingID, "held2.png", 12, 12)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	// Reused rather than copied: watchClassificationRequests' own hold/release is generic, only its
	// name says classification (see this test's own report).
	hold := watchClassificationRequests(ctx)

	var stashed bool
	var itemsWhileLoading int
	var after headingAfterLoad
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings page",
			chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"the overview is there", chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery)},
		Step{"hold the evidence read", hold.holdPatterns(evidenceReadPattern())},
		Step{"open the finding for editing", OpenFindingForEditing(t, app, findingID)},
		Step{"the annotator asked for its list", hold.waitPausedN(1)},
		Step{"the section is loading",
			chromedp.Poll(`document.querySelector("peart-evidence-annotator")?._status === "loading"`, nil)},
		Step{"the heading is already on screen", chromedp.WaitVisible(evidenceHeadingToggle, chromedp.ByQuery)},
		Step{"the loading body is what is under the heading", chromedp.WaitVisible(
			"peart-evidence-annotator peart-list-state[state=loading]", chromedp.ByQuery)},
		Step{"nothing is listed yet", chromedp.Evaluate(
			`document.querySelector("peart-evidence-annotator")._items.length`, &itemsWhileLoading)},
		Step{"keep the heading node and focus it", chromedp.Evaluate(stashHeadingExpr, &stashed)},
		Step{"let the list through", hold.release()},
		Step{"the section is ready",
			chromedp.Poll(`document.querySelector("peart-evidence-annotator")._status === "ready"`, nil)},
		Step{"the list arrived", chromedp.Poll(
			`document.querySelector("peart-evidence-annotator")._items.length === 2`, nil)},
		Step{"the loading body is gone", chromedp.WaitNotPresent(
			"peart-evidence-annotator peart-list-state[state=loading]", chromedp.ByQuery)},
		Step{"read the heading again", chromedp.Evaluate(headingAfterLoadExpr, &after)},
	)
	watcher.Assert(t)

	if !stashed {
		t.Fatal("the heading control never took focus while the list was loading: this run never reached " +
			"the state it is about")
	}
	if itemsWhileLoading != 0 || after.Items != 2 || after.Placeholders != 0 {
		t.Fatalf("the annotator held %d item(s) while loading and %d after, with %d loading placeholder(s) "+
			"left: want 0 then 2 and none left, or the status change this test is about did not happen and "+
			"a surviving node proves nothing", itemsWhileLoading, after.Items, after.Placeholders)
	}
	if !after.Same {
		t.Error("the heading control after the load is a different node: the section was rebuilt around it")
	}
	if !after.Connected {
		t.Error("the heading control focused while loading is no longer in the document: anything holding " +
			"that node -- a test, an observer, the browser's own focus -- is holding a node that was thrown away")
	}
	if !after.Focused {
		t.Error("focus left the heading control when the list arrived, want it kept: the pentester who " +
			"reached it with Tab is put back at the top of the page by a request finishing")
	}
}

// TestEvidenceHeadingIsThereInEveryState is the other half of the same contract: what the pentester
// sees must not change. The heading stays present and the disclosure keeps working while the list
// loads, when the read fails, and once it is there -- the section keeps its name even when there is
// nothing under it.
func TestEvidenceHeadingIsThereInEveryState(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	findingID := app.Demo.FindingID[domain.SeverityCritical]
	otherID := app.Demo.FindingID[domain.SeverityHigh]
	app.SeedEvidence(t, findingID, "state1.png", 10, 10)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := watchClassificationRequests(ctx)

	// One reading per state, taken the same way: the control's label, and what it says after being
	// clicked twice. A heading that vanished in a state, or a disclosure that stopped answering there,
	// fails on the state that lost it and names it.
	var loading, ready, failed disclosureReading
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings page",
			chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"the overview is there", chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery)},
		Step{"hold the evidence read", hold.holdPatterns(evidenceReadPattern())},
		Step{"open the finding for editing", OpenFindingForEditing(t, app, findingID)},
		Step{"the annotator asked for its list", hold.waitPausedN(1)},
		Step{"the section is loading",
			chromedp.Poll(`document.querySelector("peart-evidence-annotator")?._status === "loading"`, nil)},
		Step{"exercise the disclosure while loading", readDisclosure(&loading)},
		Step{"let the list through", hold.release()},
		Step{"the section is ready",
			chromedp.Poll(`document.querySelector("peart-evidence-annotator")._status === "ready"`, nil)},
		Step{"exercise the disclosure once ready", readDisclosure(&ready)},
		Step{"block the next read", chromedp.ActionFunc(func(ctx context.Context) error {
			return network.SetBlockedURLs().WithURLPatterns(
				[]*network.BlockPattern{{URLPattern: "*://*:*/api/v1/findings/*/evidence", Block: true}}).Do(ctx)
		})},
		Step{"point the annotator at another finding", chromedp.Evaluate(
			`document.querySelector("peart-evidence-annotator").findingId = "`+otherID+`"`, nil)},
		Step{"the read failed",
			chromedp.Poll(`document.querySelector("peart-evidence-annotator")._status === "error"`, nil)},
		Step{"exercise the disclosure after the failure", readDisclosure(&failed)},
	)
	watcher.Assert(t)

	for _, tc := range []struct {
		state string
		got   disclosureReading
	}{
		{"loading", loading},
		{"ready", ready},
		{"error", failed},
	} {
		if tc.got.Label == "" {
			t.Errorf("%s: the evidence heading has no label, want the section named even with nothing under it",
				tc.state)
		}
		if tc.got.Before == tc.got.After {
			t.Errorf("%s: the disclosure says %q before and after being clicked, want it to change",
				tc.state, tc.got.Before)
		}
		if tc.got.Restored != tc.got.Before {
			t.Errorf("%s: clicking the disclosure twice left it at %q, want it back at %q",
				tc.state, tc.got.Restored, tc.got.Before)
		}
	}
}

// disclosureReading is one state's answer: the control's label, and what it reported before, after,
// and after a second click.
type disclosureReading struct {
	Label    string `json:"label"`
	Before   string `json:"before"`
	After    string `json:"after"`
	Restored string `json:"restored"`
}

// readDisclosure clicks the heading control twice and reports what it said at each point. Clicked
// through ClickWhenStill, so a control still settling is waited for rather than clicked at, and the
// wait after each click is for the state to actually change rather than for a moment to pass.
func readDisclosure(into *disclosureReading) chromedp.Action {
	const stateExpr = `(() => {
		const el = document.querySelector("` + evidenceHeadingToggle + `");
		return el ? el.getAttribute("aria-expanded") : "";
	})()`
	const labelExpr = `(() => {
		const el = document.querySelector("` + evidenceHeadingToggle + `");
		return el ? el.textContent.trim() : "";
	})()`
	return chromedp.ActionFunc(func(ctx context.Context) error {
		if err := chromedp.Run(ctx,
			chromedp.Evaluate(labelExpr, &into.Label),
			chromedp.Evaluate(stateExpr, &into.Before),
		); err != nil {
			return err
		}
		// Said here rather than left to the click: with no heading in this state, ClickWhenStill would
		// wait out its full timeout and report a control that never settled, which is a different
		// defect from a section that lost its name.
		if into.Label == "" {
			return fmt.Errorf("no evidence heading on screen in this state: nothing to exercise")
		}
		// Built after the first reading, never before it: the expression is about the value that was
		// actually there.
		says := func(op string) string {
			return fmt.Sprintf(`(() => {
				const el = document.querySelector(%q);
				return !!el && el.getAttribute("aria-expanded") %s %q;
			})()`, evidenceHeadingToggle, op, into.Before)
		}
		return chromedp.Run(ctx,
			ClickWhenStill(evidenceHeadingToggle),
			chromedp.Poll(says("!=="), nil),
			chromedp.Evaluate(stateExpr, &into.After),
			ClickWhenStill(evidenceHeadingToggle),
			chromedp.Poll(says("==="), nil),
			chromedp.Evaluate(stateExpr, &into.Restored),
		)
	})
}
