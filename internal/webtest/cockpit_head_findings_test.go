// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// setFindingUpdatedAt pins each finding's updated_at through app.DB, the gap its own doc comment
// allows: no Store method sets updated_at to a chosen value, and the column has second precision, so
// findings created in the same second would otherwise fall back to the id tie-break and make any
// order assertion depend on random ids. Each finding gets one second more than the previous one, so
// the last id in ids ends up the most recently changed.
func setFindingUpdatedAt(t *testing.T, app *App, ids []string) {
	t.Helper()
	base := time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC)
	for i, id := range ids {
		stamp := base.Add(time.Duration(i) * time.Second).Format(time.RFC3339)
		if _, err := app.DB.ExecContext(
			context.Background(), `UPDATE finding SET updated_at = ? WHERE id = ?`, stamp, id,
		); err != nil {
			t.Fatalf("UPDATE finding.updated_at for %s: %v", id, err)
		}
	}
}

// cockpitHeadRailTitlesJS reads the rail's chip titles in DOM order, which is the order the pentester
// sees.
const cockpitHeadRailTitlesJS = `[...document.querySelectorAll(".peart-cockpit-head-finding-title")]` +
	`.map((el) => el.textContent.trim())`

// TestCockpitHeadFindingsRailScopedToAssetInUpdatedOrder is task COCKPIT-HEAD-FINDINGS' proof for the
// rail's content: it lists exactly the cockpit asset's own findings -- a finding on another asset of
// the same engagement never leaks in -- in most-recently-changed-first order, and the rollup's own
// "N FINDINGS" beside it is the same number as the chips.
//
// The updated_at order is a deliberate permutation of the seed's creation order, so it matches none
// of the other orders a broken implementation could produce: not display_id (the server's own default
// when sort is omitted), not severity, and not either of those reversed.
func TestCockpitHeadFindingsRailScopedToAssetInUpdatedOrder(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	// Created after the demo findings, so its updated_at is the newest in the engagement: if the
	// rail ever lost its asset scope, this is the chip that would show up first.
	other, err := app.Store.CreateAsset(ctx, app.Demo.EngagementID, store.AssetInput{
		Name: "head-rail-other.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	const otherTitle = "COCKPIT-HEAD-FINDINGS finding on another asset"
	if _, err := app.Store.CreateFinding(ctx, app.Demo.EngagementID, store.FindingInput{
		AssetID: other.ID, Title: otherTitle, Severity: domain.SeverityCritical,
	}, &app.Demo.Admin.UserID); err != nil {
		t.Fatalf("CreateFinding (other asset): %v", err)
	}

	// Oldest to newest. The rail must show the reverse.
	oldestFirst := []domain.Severity{
		domain.SeverityHigh, domain.SeverityLow, domain.SeverityCritical, domain.SeverityInfo, domain.SeverityMedium,
	}
	ids := make([]string, 0, len(oldestFirst))
	want := make([]string, len(oldestFirst))
	for i, severity := range oldestFirst {
		id := app.Demo.FindingID[severity]
		finding, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, id)
		if err != nil {
			t.Fatalf("GetFinding(%s): %v", severity, err)
		}
		ids = append(ids, id)
		want[len(oldestFirst)-1-i] = finding.Title
	}
	setFindingUpdatedAt(t, app, ids)

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	// Polled on "any chip at all", never on the expected count: the whole list is assigned at once,
	// so the first non-empty render is the final one, and a leaked chip then fails the assertions
	// below by name instead of turning into a poll timeout.
	var titles []string
	var railHTML string
	var rollupFindings string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.Poll(`document.querySelectorAll(".peart-cockpit-head-finding").length > 0`, nil),
		chromedp.Evaluate(cockpitHeadRailTitlesJS, &titles),
		chromedp.OuterHTML(".peart-cockpit-head-findings", &railHTML, chromedp.ByQuery),
		chromedp.Text(
			".peart-cockpit-head-rollup .peart-rollup-metric:nth-child(2) .peart-rollup-metric-value",
			&rollupFindings, chromedp.ByQuery,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if strings.Contains(railHTML, otherTitle) {
		t.Errorf("the rail shows a finding from another asset of the same engagement:\n%s", railHTML)
	}
	if !reflect.DeepEqual(titles, want) {
		t.Errorf("rail titles, in DOM order =\n  %q\nwant most recently changed first =\n  %q", titles, want)
	}
	if got := strings.TrimSpace(rollupFindings); got != "5" || len(titles) != 5 {
		t.Errorf("rollup reads %q findings and the rail holds %d chips, want both to be 5", got, len(titles))
	}
}

// TestCockpitHeadFindingsChipOpensDrawerWithNoTechniqueSelected is the rail's behavioural proof:
// clicking a chip opens the shared edit drawer on that very finding without leaving the cockpit, and
// closing the drawer refreshes the rail in place.
//
// Deliberately run with no technique selected -- the state the cockpit lands in, and the one the
// ticket's own plan missed: the edit drawer used to be mounted inside the execution panel, which
// renders only its placeholder until a technique is picked, so a chip click there set
// _editingFindingId and opened nothing.
//
// The refresh half renames a finding through the store while the drawer is open, the same "changed
// elsewhere" stand-in cockpit_technique_findings_test.go uses: after the close, the rail must carry
// the new title, and at the front, since the rename is now the most recent change on the asset.
func TestCockpitHeadFindingsChipOpensDrawerWithNoTechniqueSelected(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	newestID := app.Demo.FindingID[domain.SeverityMedium]
	setFindingUpdatedAt(t, app, []string{
		app.Demo.FindingID[domain.SeverityCritical], app.Demo.FindingID[domain.SeverityHigh],
		app.Demo.FindingID[domain.SeverityLow], app.Demo.FindingID[domain.SeverityInfo], newestID,
	})
	newest, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, newestID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var noTechniqueSelected bool
	var firstChipTitle string
	var editorFindingID string
	var heading string
	var urlWithDrawerOpen string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-cockpit-head-finding", chromedp.ByQuery),
		chromedp.Evaluate(
			`!!document.querySelector(".peart-cockpit-execution .peart-cockpit-placeholder")`, &noTechniqueSelected,
		),
		chromedp.Text(".peart-cockpit-head-finding .peart-cockpit-head-finding-title", &firstChipTitle, chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-head-finding"),
	); err != nil {
		t.Fatalf("chromedp.Run (reach the rail and click a chip): %v", err)
	}
	if !noTechniqueSelected {
		t.Fatal("precondition: the execution panel is not on its placeholder, so a technique is selected")
	}
	// Its own bounded wait, so the regression this test exists for fails by name rather than as the
	// whole browser context's deadline.
	if err := browserrun.Run(ctxB, WaitFor("the finding drawer to open from a rail chip", `({
		done: !!document.querySelector("dialog.peart-drawer--finding[open]"),
		seen: {openDrawers: document.querySelectorAll("dialog.peart-drawer[open]").length},
	})`)); err != nil {
		t.Fatalf("clicking a rail chip with no technique selected opened no drawer "+
			"(is the edit drawer mounted only inside the execution panel again?): %v", err)
	}
	if err := browserrun.Run(ctxB,
		chromedp.WaitVisible(
			`dialog.peart-drawer--finding[open] peart-finding-editor .peart-finding-title-row`, chromedp.ByQuery,
		),
		chromedp.AttributeValue(
			`dialog.peart-drawer--finding[open] peart-finding-editor`, "finding-id", &editorFindingID, nil,
			chromedp.ByQuery,
		),
		chromedp.Text(
			`dialog.peart-drawer--finding[open] peart-finding-editor .peart-finding-title-row`, &heading,
			chromedp.ByQuery,
		),
		chromedp.Location(&urlWithDrawerOpen),
	); err != nil {
		t.Fatalf("chromedp.Run (read the open drawer): %v", err)
	}
	if strings.TrimSpace(firstChipTitle) != newest.Title {
		t.Errorf("first chip = %q, want the most recently changed finding %q", firstChipTitle, newest.Title)
	}
	if editorFindingID != newestID {
		t.Errorf("drawer editor's finding-id = %q, want the clicked chip's %q", editorFindingID, newestID)
	}
	if !strings.Contains(heading, newest.Title) {
		t.Errorf("drawer heading = %q, want it to carry the clicked finding's title %q", heading, newest.Title)
	}
	if !strings.Contains(urlWithDrawerOpen, "/cockpit.html") {
		t.Errorf("opening a chip navigated away from the cockpit, to %q", urlWithDrawerOpen)
	}

	renamedID := app.Demo.FindingID[domain.SeverityInfo]
	current, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, renamedID)
	if err != nil {
		t.Fatalf("GetFinding (to rename): %v", err)
	}
	const renamedTitle = "COCKPIT-HEAD-FINDINGS renamed while the drawer was open"
	changed := inputFromFinding(current)
	changed.Title = renamedTitle
	if _, err := app.Store.UpdateFinding(ctx, app.Demo.EngagementID, renamedID, changed); err != nil {
		t.Fatalf("UpdateFinding: %v", err)
	}

	if err := browserrun.Run(ctxB,
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotPresent(`dialog.peart-drawer--finding[open]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (close the drawer): %v", err)
	}
	var titlesAfterClose []string
	if err := browserrun.Run(ctxB, WaitFor("the rail's first title to be the renamed one", `({
		done: document.querySelectorAll(".peart-cockpit-head-finding-title")[0]?.textContent.trim()
			=== "`+renamedTitle+`",
		seen: Array.from(document.querySelectorAll(".peart-cockpit-head-finding-title"))
			.map((el) => el.textContent.trim()),
	})`)); err != nil {
		_ = browserrun.Run(ctxB, chromedp.Evaluate(cockpitHeadRailTitlesJS, &titlesAfterClose)) // Diagnostics only.
		t.Fatalf("closing the drawer did not refresh the rail: want %q first, rail reads %q (%v)",
			renamedTitle, titlesAfterClose, err)
	}
	var urlAfterClose string
	if err := browserrun.Run(ctxB,
		chromedp.Evaluate(cockpitHeadRailTitlesJS, &titlesAfterClose),
		chromedp.Location(&urlAfterClose),
	); err != nil {
		t.Fatalf("chromedp.Run (read the refreshed rail): %v", err)
	}
	watcher.Assert(t)

	if len(titlesAfterClose) != 5 {
		t.Errorf("rail holds %d chips after the drawer closed, want 5: %q", len(titlesAfterClose), titlesAfterClose)
	}
	for _, title := range titlesAfterClose {
		if title == current.Title {
			t.Errorf("rail still shows the pre-rename title %q after the drawer closed", current.Title)
		}
	}
	if !strings.Contains(urlAfterClose, "/cockpit.html") {
		t.Errorf("closing the drawer left the cockpit, for %q", urlAfterClose)
	}
}

// TestCockpitHeadFindingsAbsentWithZeroFindings proves the empty case: an asset with no findings
// renders no rail at all -- absent from the DOM, not an empty or hidden container -- and the severity
// bar's own empty sentence is still what says so.
//
// The zero-findings DOM is the same before and after the head's own fetch, so waiting for it proves
// nothing about the loaded state. The test therefore drives the element's own load itself and awaits
// it, then checks: the assertion is made against the state after a real, completed list call.
func TestCockpitHeadFindingsAbsentWithZeroFindings(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)

	engagement, err := app.Store.CreateEngagement(ctx, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "COCKPIT-HEAD-FINDINGS zero findings",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	asset, err := app.Store.CreateAsset(ctx, engagement.ID, store.AssetInput{
		Name: "head-rail-empty.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	if err := app.Store.BindEngagementMethodology(ctx, engagement.ID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var railPresent bool
	var emptySentence string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+engagement.ID+"&asset="+asset.ID),
		chromedp.WaitVisible(".peart-cockpit-head-rollup", chromedp.ByQuery),
		chromedp.Evaluate(`(async () => {
			const cockpit = document.querySelector("peart-cockpit");
			await cockpit._loadFindingSeverities();
			await cockpit.updateComplete;
			return !!document.querySelector(".peart-cockpit-head-findings");
		})()`, &railPresent, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.Text(".peart-sevbar-empty", &emptySentence, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if railPresent {
		t.Error(".peart-cockpit-head-findings is in the DOM for an asset with zero findings, want it absent")
	}
	if strings.TrimSpace(emptySentence) == "" {
		t.Error("the severity bar's own empty sentence is gone")
	}
}
