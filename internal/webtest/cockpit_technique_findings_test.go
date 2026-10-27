// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestCockpitTechniqueFindingsListScopedToTechnique is task COCKPIT-TECHNIQUE-FINDINGS' own required
// proof for the list half: the findings card lists exactly the selected technique's own findings
// (via finding_technique, the same source execution-rollup's own by_technique count is built from),
// a finding linked to a different technique never leaks in, and the duplicated standalone count/
// severity-tags summary this task removes is gone from the DOM, not merely hidden.
func TestCockpitTechniqueFindingsListScopedToTechnique(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	target := f.techniqueIDs[0]
	other := f.techniqueIDs[1]
	targetRow := cockpitTechniqueRowSelector(target)

	if _, err := app.Store.CreateFindingFromTechnique(
		ctx, app.Demo.EngagementID, app.Demo.AssetID, f.stepID, target,
		store.FindingInput{AssetID: app.Demo.AssetID, Title: "On target technique", Severity: domain.SeverityHigh},
		&app.Demo.Admin.UserID,
	); err != nil {
		t.Fatalf("CreateFindingFromTechnique (target): %v", err)
	}
	if _, err := app.Store.CreateFindingFromTechnique(
		ctx, app.Demo.EngagementID, app.Demo.AssetID, f.stepID, other,
		store.FindingInput{AssetID: app.Demo.AssetID, Title: "On a different technique", Severity: domain.SeverityLow},
		&app.Demo.Admin.UserID,
	); err != nil {
		t.Fatalf("CreateFindingFromTechnique (other): %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var cardHTML string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(targetRow, chromedp.ByQuery),
		ClickWhenStill(targetRow),
		chromedp.WaitVisible(".peart-cockpit-technique-finding", chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-cockpit-technique-finding-item").length === 1`, nil),
		chromedp.OuterHTML(".peart-cockpit-execution", &cardHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(cardHTML, "On target technique") {
		t.Errorf("findings card does not show the target technique's own finding:\n%s", cardHTML)
	}
	if strings.Contains(cardHTML, "On a different technique") {
		t.Errorf("findings card shows a finding linked to a different technique:\n%s", cardHTML)
	}
	if strings.Contains(cardHTML, "peart-cockpit-sevtags") ||
		strings.Contains(cardHTML, "peart-cockpit-technique-findings-count") {
		t.Errorf("the removed duplicate count/severity-tags summary is still in the DOM:\n%s", cardHTML)
	}
	// The step rollup card (untouched by this task, _renderStepRollup) must still be there, right
	// beside the findings card whose own duplicate of its number this task removed.
	if !strings.Contains(cardHTML, "peart-rollup-metric-value--finding") {
		t.Errorf("the step rollup card's own with-finding metric is gone:\n%s", cardHTML)
	}
}

// TestCockpitTechniqueFindingsRowOpensEditDrawerAndReloadsOnClose is the ticket's own central
// behavioural proof: clicking a row in the findings card opens the shared peart-finding-drawer in
// edit mode -- finding-id set, no creating attribute, peart-finding-create absent from the open
// dialog -- never a navigation to /finding.html, and closing the drawer (Escape, the same native
// <dialog> mechanics every other peart-finding-drawer consumer relies on) reloads the technique's
// own findings list, so a finding created elsewhere while the drawer was open appears without a
// manual page reload.
func TestCockpitTechniqueFindingsRowOpensEditDrawerAndReloadsOnClose(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	target := f.techniqueIDs[0]
	targetRow := cockpitTechniqueRowSelector(target)

	findingID, err := app.Store.CreateFindingFromTechnique(
		ctx, app.Demo.EngagementID, app.Demo.AssetID, f.stepID, target,
		store.FindingInput{AssetID: app.Demo.AssetID, Title: "First finding", Severity: domain.SeverityMedium},
		&app.Demo.Admin.UserID,
	)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var editorFindingID string
	var hasCreatePanel bool
	var startingURL string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(targetRow, chromedp.ByQuery),
		ClickWhenStill(targetRow),
		chromedp.WaitVisible(".peart-cockpit-technique-finding", chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-technique-finding"),
		chromedp.WaitVisible(`dialog.peart-drawer--finding[open] peart-finding-editor`, chromedp.ByQuery),
		chromedp.AttributeValue(
			`dialog.peart-drawer--finding[open] peart-finding-editor`, "finding-id", &editorFindingID, nil, chromedp.ByQuery,
		),
		chromedp.Evaluate(
			`!!document.querySelector("dialog.peart-drawer--finding[open] peart-finding-create")`, &hasCreatePanel,
		),
		chromedp.Location(&startingURL),
	); err != nil {
		t.Fatalf("chromedp.Run (open edit drawer): %v", err)
	}
	if editorFindingID != findingID {
		t.Errorf("editor's own finding-id = %q, want %q", editorFindingID, findingID)
	}
	if hasCreatePanel {
		t.Error("the open drawer still carries peart-finding-create -- it opened in creation, not edit, mode")
	}
	if !strings.Contains(startingURL, "/cockpit.html") {
		t.Errorf("opening a row navigated away from the cockpit, to %q", startingURL)
	}

	// A finding created elsewhere (another tab, in this test just the store directly) while the
	// drawer is open, then Escape to close it: the list must reflect it afterward with no manual
	// reload -- the "keep the list live" half of this task's own success criterion.
	const secondTitle = "Second finding, created while drawer open"
	secondID, err := app.Store.CreateFindingFromTechnique(
		ctx, app.Demo.EngagementID, app.Demo.AssetID, f.stepID, target,
		store.FindingInput{AssetID: app.Demo.AssetID, Title: secondTitle, Severity: domain.SeverityLow},
		&app.Demo.Admin.UserID,
	)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique (second): %v", err)
	}

	var listHTML string
	if err := browserrun.Run(ctxB,
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotPresent(`dialog.peart-drawer--finding[open]`, chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-cockpit-technique-finding-item").length === 2`, nil),
		chromedp.OuterHTML(".peart-cockpit-execution", &listHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (close and reload): %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(listHTML, secondTitle) {
		t.Errorf("findings list did not pick up %s after the drawer closed:\n%s", secondID, listHTML)
	}
}

// TestCockpitTechniqueFindingsDeleteStaysInCockpit proves the consequence of embedding the editor in
// place: finding-editor.js's own delete action defaults to navigating to /findings.html, which would
// abandon the cockpit entirely. The cockpit's own peart-finding-deleted listener must suppress that,
// close the drawer, and refresh both the findings list and the technique's own badge/status --
// deleting the technique's only finding reverts its coverage cell server side
// (revertCoverageIfLastFinding), so the badge must disappear along with the row.
func TestCockpitTechniqueFindingsDeleteStaysInCockpit(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	target := f.techniqueIDs[0]
	targetRow := cockpitTechniqueRowSelector(target)

	findingID, err := app.Store.CreateFindingFromTechnique(
		ctx, app.Demo.EngagementID, app.Demo.AssetID, f.stepID, target,
		store.FindingInput{AssetID: app.Demo.AssetID, Title: "To be deleted", Severity: domain.SeverityHigh},
		&app.Demo.Admin.UserID,
	)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var urlAfterDelete string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(targetRow, chromedp.ByQuery),
		chromedp.WaitVisible(targetRow+" .peart-cockpit-finding-badge", chromedp.ByQuery),
		ClickWhenStill(targetRow),
		chromedp.WaitVisible(".peart-cockpit-technique-finding", chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-technique-finding"),
		chromedp.WaitVisible(`dialog.peart-drawer--finding[open] .peart-finding-delete`, chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		ClickWhenStill(`dialog.peart-drawer--finding[open] .peart-finding-delete`),
		chromedp.WaitNotPresent(`dialog.peart-drawer--finding[open]`, chromedp.ByQuery),
		chromedp.Poll(`!document.querySelector(".peart-cockpit-technique-finding-item")`, nil),
		chromedp.Poll(fmt.Sprintf(`!document.querySelector(%q)`, targetRow+" .peart-cockpit-finding-badge"), nil),
		chromedp.Location(&urlAfterDelete),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(urlAfterDelete, "/cockpit.html") {
		t.Errorf(
			"deleting through the cockpit's own drawer navigated away, to %q, want it to stay on the cockpit",
			urlAfterDelete,
		)
	}

	_, err = app.Store.GetFinding(ctx, app.Demo.EngagementID, findingID)
	if !strings.Contains(fmt.Sprint(err), "not found") {
		t.Errorf("GetFinding after delete: err = %v, want a not-found error", err)
	}

	// finding_technique's own ON DELETE CASCADE (migrations/0021) is what actually drops the link the
	// badge counts -- DeleteFinding does not also call revertCoverageIfLastFinding the way
	// UnlinkTechnique does (that is a pre-existing, separate gap, not this task's to close), so the
	// coverage cell itself is expected to still read tested_with_finding here even though nothing
	// backs that claim any more; the badge disappearing (already asserted above, from the DOM) is
	// what _reloadCoverageAndRollup's own refresh in _onFindingDeleted actually keeps honest.
	_, byTechnique, err := app.Store.ExecutionFindingRollup(ctx, app.Demo.EngagementID, app.Demo.AssetID)
	if err != nil {
		t.Fatalf("ExecutionFindingRollup: %v", err)
	}
	if entry, ok := byTechnique[target]; ok && entry.Total != 0 {
		t.Errorf("by_technique[target] = %+v after deleting its only finding, want no entry or Total 0", entry)
	}
}

// TestCockpitBadgeFollowsAReloadOfCoverageAlone is task STATE-THAT-RENDERS-IS-DECLARED's own proof,
// and it exists because the test above cannot give it. That one deletes through the drawer, and
// closing the drawer sets _creatingFinding and _editingFindingId and reloads two lists, all declared
// state: the screen catches up whether or not the four maps are reactive, so it passes with them
// undeclared. Measured, not assumed -- see this task's report.
//
// So this is the caller the ticket is about: one that reloads coverage and the rollup and changes
// nothing else. With the maps declared, reassigning them schedules the render by itself. With them
// left out of static properties, nothing on screen moves and the badge keeps counting a finding that
// is gone.
func TestCockpitBadgeFollowsAReloadOfCoverageAlone(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	target := f.techniqueIDs[0]
	targetRow := cockpitTechniqueRowSelector(target)

	findingID, err := app.Store.CreateFindingFromTechnique(
		ctx, app.Demo.EngagementID, app.Demo.AssetID, f.stepID, target,
		store.FindingInput{AssetID: app.Demo.AssetID, Title: "Counted by the badge", Severity: domain.SeverityHigh},
		&app.Demo.Admin.UserID,
	)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var badgeGone bool
	RunSteps(ctxB, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the cockpit", chromedp.Navigate(
			app.BaseURL() + "/cockpit.html?engagement=" + app.Demo.EngagementID + "&asset=" + app.Demo.AssetID)},
		Step{"the technique is listed", chromedp.WaitVisible(targetRow, chromedp.ByQuery)},
		Step{"its badge counts the finding",
			chromedp.WaitVisible(targetRow+" .peart-cockpit-finding-badge", chromedp.ByQuery)},
		// Deleted on the server, with no gesture on the page: nothing here closes a drawer, switches a
		// technique or touches any other state, so the reload below is the only thing that can move the
		// badge.
		Step{"delete the finding on the server", chromedp.ActionFunc(func(context.Context) error {
			return app.Store.DeleteFinding(context.Background(), app.Demo.EngagementID, findingID, t.TempDir())
		})},
		Step{"reload coverage and the rollup, and nothing else", chromedp.Evaluate(
			`document.querySelector("peart-cockpit")._reloadCoverageAndRollup()`, nil, awaitPromise)},
		Step{"the badge follows the reload", WaitFor("the finding badge to go with the finding",
			fmt.Sprintf(`(() => {
			const badge = document.querySelector(%q);
			return {done: !badge, seen: {badge: badge ? badge.textContent.trim() : null}};
		})()`, targetRow+" .peart-cockpit-finding-badge"))},
		Step{"read the badge back", chromedp.Evaluate(
			fmt.Sprintf(`!document.querySelector(%q)`, targetRow+" .peart-cockpit-finding-badge"), &badgeGone)},
	)
	watcher.Assert(t)

	if !badgeGone {
		t.Error("the badge still counts a finding that no longer exists, after a reload that rebuilt the " +
			"four maps: reassigning them has to schedule the render, or a caller that changes nothing " +
			"else leaves the screen showing the previous numbers")
	}
}
