// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
)

// publishControlExpr reads whatever publish control is on screen, in either host: the label it
// shows, whether it refuses the click, the reason beside it, and whether the dialog is open.
const publishControlExpr = `(() => {
	const button = document.querySelector(".peart-findings-publish-trigger")
		?? document.querySelector(".peart-finding-publish-trigger");
	const dialog = document.querySelector(".peart-finding-publish-dialog");
	return {
		label: button?.textContent.trim() ?? "",
		inert: button?.disabled === true,
		reason: document.querySelector(".peart-finding-publish-reason")?.textContent.trim() ?? "",
		dialogOpen: dialog?.open === true,
	};
})()`

type publishControl struct {
	Label      string `json:"label"`
	Inert      bool   `json:"inert"`
	Reason     string `json:"reason"`
	DialogOpen bool   `json:"dialogOpen"`
}

// clickPublishControl clicks whichever of the two triggers is on screen, through the element rather
// than a selector wait, because a disabled button receives no click and the point of two of these
// cases is that nothing happens.
const clickPublishControl = `(() => {
	const button = document.querySelector(".peart-findings-publish-trigger")
		?? document.querySelector(".peart-finding-publish-trigger");
	if (!button) return false;
	button.click();
	return true;
})()`

// publishedFindingWithNothingPending leaves a finding in the state the whole task turns on: the
// client has it, byte for byte, and there is nothing to send.
func publishedFindingWithNothingPending(t *testing.T, app *App) string {
	t.Helper()
	findingID := app.Demo.FindingID[domain.SeverityLow]
	if _, err := app.Store.Publish(context.Background(), app.Demo.EngagementID, findingID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	return findingID
}

// openListDetail selects the finding in the findings list, which is the host that draws its own
// footer trigger and mounts peart-finding-publish with no-trigger.
func openListDetail(t *testing.T, app *App, findingID string) chromedp.Tasks {
	t.Helper()
	return chromedp.Tasks{
		chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		clickFindingRow(t, app, findingID),
		WaitFor("the detail footer to carry a publish control", `((() => {
			const button = document.querySelector(".peart-findings-publish-trigger");
			return { done: !!button, seen: { present: !!button } };
		})())`),
	}
}

// TestThePublishControlRefusesWhatTheClientAlreadyHas is criterion 1, in the list host: the control
// does not open the dialog, and the reason is readable on screen rather than hidden in a tooltip.
// Against the code before this task the dialog opened and the warning about an irreversible action
// was the first thing the pentester read, only to be told at the end that nothing had changed.
func TestThePublishControlRefusesWhatTheClientAlreadyHas(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := publishedFindingWithNothingPending(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var state publishControl
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		openListDetail(t, app, findingID),
		chromedp.Evaluate(clickPublishControl, nil),
		chromedp.Evaluate(publishControlExpr, &state),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if state.DialogOpen {
		t.Error("the dialog opened for a finding the client already has, unchanged")
	}
	if !state.Inert {
		t.Error("the control still offers to publish a finding with nothing pending")
	}
	if state.Reason == "" {
		t.Error("the control is inert and says nothing: a control that refuses without explaining" +
			" teaches less than the one it replaced")
	}
}

// TestThePublishControlNamesWhichPublicationItIs is criteria 2 and 3 together, and together is the
// point: one case alone would pass with a fixed label. A draft is an initial publication; a
// published finding with pending changes is changes on top of what the client holds.
func TestThePublishControlNamesWhichPublicationItIs(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	draftID := app.Demo.FindingID[domain.SeverityHigh]
	pendingID := app.Demo.FindingID[domain.SeverityLow]
	if _, err := app.Store.Publish(ctx, app.Demo.EngagementID, pendingID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	current, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, pendingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	changed := inputFromFinding(current)
	changed.Title = "Título alterado, pendente de publicação"
	if _, err := app.Store.UpdateFinding(ctx, app.Demo.EngagementID, pendingID, changed); err != nil {
		t.Fatalf("UpdateFinding: %v", err)
	}

	// Collected across the two subtests, which run in sequence, and compared at the end: the
	// distinction is between the two labels, so neither case can judge it alone.
	labels := map[string]string{}
	for _, tt := range []struct {
		name      string
		findingID string
	}{
		{"a draft the client has never seen", draftID},
		{"a published finding with changes on top", pendingID},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			bctx, cancel = context.WithTimeout(bctx, BrowserTestTimeout)
			defer cancel()
			watcher := NewWatcher(bctx, t)

			var state publishControl
			if err := browserrun.Run(bctx,
				chromedp.EmulateViewport(1440, 900),
				LoginAs(app.BaseURL(), app.Demo.Admin),
				openListDetail(t, app, tt.findingID),
				chromedp.Evaluate(clickPublishControl, nil),
				WaitFor("the publish dialog to open", `((() => {
					const open = document.querySelector(".peart-finding-publish-dialog")?.open === true;
					return { done: open, seen: { open } };
				})())`),
				chromedp.Evaluate(publishControlExpr, &state),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			watcher.Assert(t)

			if state.Inert {
				t.Fatal("the control refuses a finding that does have something to publish")
			}
			labels[tt.name] = state.Label
		})
	}

	draftLabel := labels["a draft the client has never seen"]
	pendingLabel := labels["a published finding with changes on top"]
	if draftLabel == "" || pendingLabel == "" {
		t.Fatalf("one of the two cases never read a label: %q and %q", draftLabel, pendingLabel)
	}
	if draftLabel == pendingLabel {
		t.Errorf("both cases read %q: the label has to tell an initial publication from changes on"+
			" top of what the client already holds", draftLabel)
	}
}

// TestEditingAPublishedFindingGivesThePublishControlBack is the criterion that separates this task
// from a trap. A control that goes inert and then keeps reading the state it read once is worse
// than the always-available one it replaced: the pentester edits, the edit is real, and the only
// way out is a page reload nobody told them to do.
//
// Nothing is reloaded here. The edit goes through the editor on screen, the autosave writes it, and
// the control has to come back on its own.
func TestEditingAPublishedFindingGivesThePublishControlBack(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := publishedFindingWithNothingPending(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var before, after publishControl
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		openListDetail(t, app, findingID),
		chromedp.Evaluate(publishControlExpr, &before),

		OpenFindingForEditing(t, app, findingID),
		typeIntoExecutiveSummary("uma correção que o cliente ainda não tem"),
		WaitFor("the autosave to land and the row to learn the new state", `((() => {
			const editor = document.querySelector("peart-finding-editor");
			const state = { dirty: editor?.isDirty, publication: editor?.finding?.publication_state };
			return {
				done: state.dirty === false && state.publication === "published_with_pending_changes",
				seen: state,
			};
		})())`),
		WaitFor("the publish control to come back without a reload", `((() => {
			const button = document.querySelector(".peart-findings-publish-trigger");
			const seen = { inert: button?.disabled, label: button?.textContent.trim() };
			return { done: button != null && button.disabled === false, seen };
		})())`),
		chromedp.Evaluate(publishControlExpr, &after),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !before.Inert {
		t.Fatal("the control was already offering to publish before the edit: this test never" +
			" reached the state it is about")
	}
	if after.Inert {
		t.Error("the control is still inert after an edit that created pending changes: it is" +
			" reading a state it read once, which is the trap this criterion exists for")
	}
	if after.Reason != "" {
		t.Errorf("the reason %q is still on screen after the edit gave the control something to do", after.Reason)
	}
}

// TestThePublishControlFollowsTheSameRuleInTheDrawer is criterion 5: the drawer is the other host,
// with its own arrangement, and a pentester who publishes from there sees the same criterion. The
// two cases are the two ends of the rule, nothing to publish and something to publish, which is
// what would diverge first if the two hosts decided separately.
//
// The cockpit needs a bound methodology before it renders anything, and its head rail is ordered by
// updated_at, so the preamble is the one cockpit_head_findings_test.go already established rather
// than a second guess at it.
func TestThePublishControlFollowsTheSameRuleInTheDrawer(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	setFindingUpdatedAt(t, app, []string{
		app.Demo.FindingID[domain.SeverityCritical], app.Demo.FindingID[domain.SeverityHigh],
		app.Demo.FindingID[domain.SeverityInfo], app.Demo.FindingID[domain.SeverityMedium],
		app.Demo.FindingID[domain.SeverityLow],
	})
	settled := publishedFindingWithNothingPending(t, app)

	titleOf := func(id string) string {
		finding, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, id)
		if err != nil {
			t.Fatalf("GetFinding(%s): %v", id, err)
		}
		return finding.Title
	}

	for _, tt := range []struct {
		name      string
		title     string
		wantInert bool
	}{
		{"nothing the client has not got", titleOf(settled), true},
		{"a draft the client has never seen", titleOf(app.Demo.FindingID[domain.SeverityHigh]), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			bctx, cancel = context.WithTimeout(bctx, BrowserTestTimeout)
			defer cancel()
			watcher := NewWatcher(bctx, t)

			var state publishControl
			if err := browserrun.Run(bctx,
				chromedp.EmulateViewport(1440, 900),
				LoginAs(app.BaseURL(), app.Demo.Admin),
				chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+
					"&asset="+app.Demo.AssetID),
				chromedp.WaitVisible(".peart-cockpit-head-finding", chromedp.ByQuery),
				ClickFoundSeeing("the head rail chip for "+tt.title,
					`Array.from(document.querySelectorAll(".peart-cockpit-head-finding")).find(
						(el) => el.textContent.includes(`+jsString(tt.title)+`))`,
					RowTextsExpr(".peart-cockpit-head-finding")),
				WaitFor("the drawer to mount its own publish control", `((() => {
					const button = document.querySelector(".peart-finding-publish-trigger");
					const editor = document.querySelector("peart-finding-editor");
					const seen = { button: !!button, state: editor?.finding?.publication_state };
					return { done: !!button && !!seen.state, seen };
				})())`),
				chromedp.Evaluate(publishControlExpr, &state),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			watcher.Assert(t)

			if state.Inert != tt.wantInert {
				t.Errorf("the control is inert = %v, want %v, with label %q and reason %q."+
					" Both hosts have to show one criterion, not two that happen to agree today.",
					state.Inert, tt.wantInert, state.Label, state.Reason)
			}
			if tt.wantInert && state.Reason == "" {
				t.Error("inert in this host too, and silent about why")
			}
		})
	}
}
