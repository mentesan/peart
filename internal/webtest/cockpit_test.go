// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// cockpitFixture is every test below's shared starting point: the bundled execution plane imported
// (App.New's own store.Migrate, unlike runMigrate/HTTP-5, never imports it -- App.Store's own doc
// comment is why this file needs its own setup rather than relying on seedDemo), and one methodology
// step of the bundled catalogue with at least three techniques, so a test has enough rows to give
// each of not_tested, tested_no_finding and tested_with_finding its own technique. Binding the
// methodology to the demo engagement is left to each test to do (or not do) on purpose:
// TestCockpitShowsBindUIWhenNoMethodologyBound is the one test that proves the empty state, and
// nothing else here should accidentally pass because of it.
type cockpitFixture struct {
	methodologyID string
	stepID        string
	stepTitles    []string // Position order, the same order the store itself returns.
	techniqueIDs  []string // >= 3 technique ids from stepID, in position order.
}

func setupCockpitFixture(t *testing.T, app *App) cockpitFixture {
	t.Helper()
	ctx := context.Background()
	if _, _, err := store.ImportBundledExecutionPlane(ctx, app.Store); err != nil {
		t.Fatalf("ImportBundledExecutionPlane: %v", err)
	}
	// Named explicitly (task WSTG-METHODOLOGY added a second bundled methodology, owasp-wstg, which
	// sorts before peart-web-baseline in ListMethodologies' own ORDER BY slug): every test in this
	// file that builds on this fixture was written against the baseline's own 11-step shape, not
	// "whichever bundled methodology happens to sort first."
	detail, err := app.Store.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}

	var stepID string
	var techniqueIDs []string
	for _, s := range detail.Steps {
		if len(s.Techniques) >= 3 {
			stepID = s.ID
			for _, link := range s.Techniques {
				techniqueIDs = append(techniqueIDs, link.TechniqueID)
			}
			break
		}
	}
	if stepID == "" {
		t.Fatalf("no step with >= 3 techniques found in %+v", detail)
	}

	stepTitles := make([]string, len(detail.Steps))
	for i, s := range detail.Steps {
		stepTitles[i] = s.Title
	}

	return cockpitFixture{
		methodologyID: detail.ID, stepID: stepID, stepTitles: stepTitles, techniqueIDs: techniqueIDs,
	}
}

// TestCockpitNavigatorRendersStepsInExecutionOrderWithStatusAndBadge is UI-1's own central
// acceptance line: steps render in the store's own execution order (position), never alphabetical,
// and each technique's status dot and finding-count badge reflect the real execution_coverage state
// -- not_tested by default (no row at all), tested_no_finding (SetExecutionCoverage), and
// tested_with_finding with a badge of 1 (CreateFindingFromTechnique, which both writes the finding
// and marks the coverage row in the same transaction).
func TestCockpitNavigatorRendersStepsInExecutionOrderWithStatusAndBadge(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)

	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	notTested, noFinding, withFinding := f.techniqueIDs[0], f.techniqueIDs[1], f.techniqueIDs[2]

	if _, err := app.Store.SetExecutionCoverage(
		ctx, app.Demo.EngagementID, app.Demo.AssetID, f.stepID, noFinding,
		store.ExecutionCoverageInput{Status: domain.CoverageTestedNoFinding}, &app.Demo.Admin.UserID,
	); err != nil {
		t.Fatalf("SetExecutionCoverage: %v", err)
	}
	if _, err := app.Store.CreateFindingFromTechnique(
		ctx, app.Demo.EngagementID, app.Demo.AssetID, f.stepID, withFinding,
		store.FindingInput{AssetID: app.Demo.AssetID, Title: "Cockpit webtest finding", Severity: domain.SeverityHigh},
		&app.Demo.Admin.UserID,
	); err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	// row matches this test's own techniqueID against cockpit.js's own data-technique-id attribute
	// (cockpit.js's _renderTechnique), never by position or text.
	row := func(techniqueID string) string {
		return `.peart-cockpit-technique[data-technique-id="` + techniqueID + `"] `
	}

	var renderedStepTitles []string
	var dotNotTested, dotNoFinding, dotWithFinding string
	var badge string
	var badgeOnNotTested, badgeOnNoFinding bool
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(row(notTested), chromedp.ByQuery),
		chromedp.Evaluate(
			`Array.from(document.querySelectorAll(".peart-cockpit-step-title")).map((el) => el.textContent)`,
			&renderedStepTitles,
		),
		chromedp.AttributeValue(row(notTested)+".peart-cockpit-status-dot", "class", &dotNotTested, nil, chromedp.ByQuery),
		chromedp.AttributeValue(row(noFinding)+".peart-cockpit-status-dot", "class", &dotNoFinding, nil, chromedp.ByQuery),
		chromedp.AttributeValue(
			row(withFinding)+".peart-cockpit-status-dot", "class", &dotWithFinding, nil, chromedp.ByQuery,
		),
		chromedp.Evaluate(
			`document.querySelector('`+row(notTested)+`.peart-cockpit-finding-badge') !== null`, &badgeOnNotTested,
		),
		chromedp.Evaluate(
			`document.querySelector('`+row(noFinding)+`.peart-cockpit-finding-badge') !== null`, &badgeOnNoFinding,
		),
		chromedp.Text(row(withFinding)+".peart-cockpit-finding-badge", &badge, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if len(renderedStepTitles) != len(f.stepTitles) {
		t.Fatalf("rendered %d step titles, want %d: %v", len(renderedStepTitles), len(f.stepTitles), renderedStepTitles)
	}
	for i, want := range f.stepTitles {
		if renderedStepTitles[i] != want {
			t.Fatalf("step titles = %v, want execution order (position) %v -- never alphabetical",
				renderedStepTitles, f.stepTitles)
		}
	}

	if !strings.Contains(dotNotTested, "peart-cockpit-status-dot--not_tested") {
		t.Errorf("not_tested technique's own dot class = %q, want the not_tested modifier", dotNotTested)
	}
	if !strings.Contains(dotNoFinding, "peart-cockpit-status-dot--tested_no_finding") {
		t.Errorf("tested_no_finding technique's own dot class = %q, want the tested_no_finding modifier", dotNoFinding)
	}
	if !strings.Contains(dotWithFinding, "peart-cockpit-status-dot--tested_with_finding") {
		t.Errorf("tested_with_finding technique's own dot class = %q, want the tested_with_finding modifier", dotWithFinding)
	}
	if badgeOnNotTested {
		t.Error("not_tested technique shows a finding badge, want none (zero findings)")
	}
	if badgeOnNoFinding {
		t.Error("tested_no_finding technique shows a finding badge, want none (zero findings)")
	}
	if strings.TrimSpace(badge) != "1" {
		t.Errorf("tested_with_finding technique's own badge = %q, want %q", badge, "1")
	}
	watcher.Assert(t)
}

// TestCockpitSelectingTechniqueUpdatesURLAndAriaCurrent is the navigator's own selection contract
// UI-2/UI-3 will build on: a click writes step and technique into the URL (a real history entry, not
// a re-fetch) and marks that row aria-current, without reloading the page.
// cockpitRendered waits for the cockpit to have finished the update it has pending, which is what
// paints whatever a gesture or a load just changed.
//
// Local to this file on purpose: two uses do not make a package helper, and the two here are about
// this element in particular.
func cockpitRendered() chromedp.Action {
	return chromedp.Evaluate(
		`document.querySelector("peart-cockpit").updateComplete.then(() => true)`, nil, awaitPromise)
}

func TestCockpitSelectingTechniqueUpdatesURLAndAriaCurrent(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	target := f.techniqueIDs[0]

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	targetRow := `.peart-cockpit-technique[data-technique-id="` + target + `"]`

	var ariaCurrent, currentURL string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(targetRow, chromedp.ByQuery),
		ClickWhenStill(targetRow),
		// The click sets a reactive property and Lit paints aria-current on its next update, so the
		// attribute is written by that render and not by the click (task READS-WAIT-FOR-THE-EFFECT;
		// measured below in cockpitSelectionIsPaintedByTheRender). Reading without waiting for the
		// update read the value from before the click -- "false", the message this test failed with
		// twice in five gate batches.
		//
		// The wait is the render finishing, not the attribute's own value: waiting for "true" would
		// make the assertion below unable to fail, turning a real defect into a mute timeout.
		cockpitRendered(),
		chromedp.AttributeValue(targetRow, "aria-current", &ariaCurrent, nil, chromedp.ByQuery),
		chromedp.Location(&currentURL),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if ariaCurrent != "true" {
		t.Errorf("aria-current after clicking the row = %q, want %q", ariaCurrent, "true")
	}
	if !strings.Contains(currentURL, "step="+f.stepID) || !strings.Contains(currentURL, "technique="+target) {
		t.Errorf("location after clicking = %q, want step and technique both set", currentURL)
	}
	watcher.Assert(t)
}

// TestCockpitAutoSelectsSingleAssetWhenNoneInURL proves the cockpit's own default for the same dead
// end coverage-matrix.js once had (no &asset= anywhere, since every link into this page only ever
// knows the engagement): the demo engagement has exactly one asset, so this expects the cockpit to
// pick it silently and reflect that choice into the URL, rather than stall on an asset picker.
func TestCockpitAutoSelectsSingleAssetWhenNoneInURL(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var currentURL string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		// No &asset= anywhere in this URL.
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-cockpit-step", chromedp.ByQuery),
		chromedp.Location(&currentURL),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(currentURL, "asset="+app.Demo.AssetID) {
		t.Errorf("location after auto-selecting the only asset = %q, want asset=%s reflected in it",
			currentURL, app.Demo.AssetID)
	}
	watcher.Assert(t)
}

// TestCockpitShowsBindUIWhenNoMethodologyBound is UI-1's own required empty state: an engagement
// with the execution plane imported but no methodology bound yet shows a clear title and a working
// bind action -- list, pick, bind, and the navigator actually appears afterward, not just the
// picker's own success message.
func TestCockpitShowsBindUIWhenNoMethodologyBound(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	f := setupCockpitFixture(t, app) // Imports the plane; deliberately does not bind it.

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var optionsCount int
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-cockpit-bind-select", chromedp.ByQuery),
		chromedp.Evaluate(
			`document.querySelectorAll(".peart-cockpit-bind-select option[value]:not([value=''])").length`, &optionsCount,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (empty state): %v", err)
	}
	if optionsCount == 0 {
		t.Fatal("bind select has no methodology options, want at least the bundled one")
	}

	// Selected by value (the methodology id the fixture already knows), not by the option's own
	// display text: the catalogue's own title is content this test has no reason to hardcode a
	// second, guessable copy of.
	if err := browserrun.Run(ctx,
		chromedp.SetValue(".peart-cockpit-bind-select", f.methodologyID, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-cockpit-bind-select")
			.dispatchEvent(new Event("change", { bubbles: true }))`, nil),
		ClickWhenStill(".peart-cockpit-bind .peart-button--primary"),
		chromedp.WaitVisible(".peart-cockpit-step", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (bind and reload): %v", err)
	}

	bound, err := app.Store.GetEngagementMethodology(context.Background(), app.Demo.EngagementID)
	if err != nil {
		t.Fatalf("GetEngagementMethodology after binding through the UI: %v", err)
	}
	if bound.ID != f.methodologyID {
		t.Errorf("bound methodology id = %q, want %q", bound.ID, f.methodologyID)
	}
	watcher.Assert(t)
}

// cockpitTechniqueRowSelector matches a technique's own data-technique-id attribute
// (cockpit.js's _renderTechnique), the same convention every cockpit webtest already uses.
func cockpitTechniqueRowSelector(techniqueID string) string {
	return `.peart-cockpit-technique[data-technique-id="` + techniqueID + `"]`
}

// TestCockpitDetailPaneShowsSelectedTechniqueAndSwapsOnClick is UI-2's own central acceptance line:
// clicking a technique populates .peart-cockpit-detail with that technique's real title, objective
// and at least one mapping chip -- fetched from app.Store.GetTechnique, never a hardcoded string, so
// this proves the pane against the bundled catalogue's own actual content -- and clicking a second
// technique swaps the pane to the second one's own content, the visible half of the sequence guard
// cockpit.js's own _loadTechniqueDetail uses to discard a response a later click has already
// superseded.
func TestCockpitDetailPaneShowsSelectedTechniqueAndSwapsOnClick(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	first, second := f.techniqueIDs[0], f.techniqueIDs[1]
	firstDetail, err := app.Store.GetTechnique(ctx, first, "en")
	if err != nil {
		t.Fatalf("GetTechnique(first): %v", err)
	}
	secondDetail, err := app.Store.GetTechnique(ctx, second, "en")
	if err != nil {
		t.Fatalf("GetTechnique(second): %v", err)
	}
	if len(firstDetail.References) == 0 {
		// Not a fixture contrivance: every technique in the bundled catalogue carries at least one
		// reference (catalogs/techniques/peart-techniques-1.0-en.yaml), so this failing would mean
		// the catalogue itself changed underneath this test, worth knowing loudly rather than
		// silently skipping the anchor assertion below.
		t.Fatalf("fixture's first technique %s has no references, expected the bundled catalogue to carry one", first)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var titleAfterFirst, objectiveAfterFirst string
	var mappingChipCount, referenceAnchorCount int
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(cockpitTechniqueRowSelector(first), chromedp.ByQuery),
		ClickWhenStill(cockpitTechniqueRowSelector(first)),
		chromedp.WaitVisible(".peart-cockpit-detail-title", chromedp.ByQuery),
		chromedp.Text(".peart-cockpit-detail-title", &titleAfterFirst, chromedp.ByQuery),
		chromedp.Text(
			`.peart-cockpit-detail-section[data-section="objective"] p`, &objectiveAfterFirst, chromedp.ByQuery,
		),
		chromedp.Evaluate(
			`document.querySelectorAll(
				'.peart-cockpit-detail-section[data-section="mappings"] .peart-cockpit-detail-chip'
			).length`,
			&mappingChipCount,
		),
		chromedp.Evaluate(
			`document.querySelectorAll('.peart-cockpit-detail-reference-list a[target="_blank"]').length`,
			&referenceAnchorCount,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (select first): %v", err)
	}

	if strings.TrimSpace(titleAfterFirst) != firstDetail.Title {
		t.Errorf("detail title after selecting the first technique = %q, want %q", titleAfterFirst, firstDetail.Title)
	}
	if strings.TrimSpace(objectiveAfterFirst) != firstDetail.Objective {
		t.Errorf("detail objective after selecting the first technique = %q, want %q",
			objectiveAfterFirst, firstDetail.Objective)
	}
	if len(firstDetail.Mappings) > 0 && mappingChipCount == 0 {
		t.Error("detail pane shows no mapping chips, want at least one")
	}
	if referenceAnchorCount == 0 {
		t.Error("detail pane shows no reference anchor, want at least one (safeHref must accept a real https URL)")
	}

	var titleAfterSecond string
	if err := browserrun.Run(ctxB,
		ClickWhenStill(cockpitTechniqueRowSelector(second)),
		chromedp.Poll(
			fmt.Sprintf(`document.querySelector(".peart-cockpit-detail-title")?.textContent.trim() === %q`,
				secondDetail.Title),
			nil,
		),
		chromedp.Text(".peart-cockpit-detail-title", &titleAfterSecond, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (select second): %v", err)
	}
	if strings.TrimSpace(titleAfterSecond) != secondDetail.Title {
		t.Errorf("detail title after selecting the second technique = %q, want %q", titleAfterSecond, secondDetail.Title)
	}
	watcher.Assert(t)
}

// TestCockpitDetailPaneLoadsFromDeepLink is UI-2's own deep-link acceptance line: a URL that already
// names a technique in ?step=&technique= (a bookmark, a shared link, a reload) must render the
// detail pane already populated by the time it first becomes visible, never the idle placeholder
// waiting for a fresh click that never comes.
func TestCockpitDetailPaneLoadsFromDeepLink(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	target := f.techniqueIDs[0]
	detail, err := app.Store.GetTechnique(ctx, target, "en")
	if err != nil {
		t.Fatalf("GetTechnique: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	deepLink := app.BaseURL() + "/cockpit.html?engagement=" + app.Demo.EngagementID + "&asset=" + app.Demo.AssetID +
		"&step=" + f.stepID + "&technique=" + target

	var title string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(deepLink),
		chromedp.WaitVisible(".peart-cockpit-detail-title", chromedp.ByQuery),
		chromedp.Text(".peart-cockpit-detail-title", &title, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if strings.TrimSpace(title) != detail.Title {
		t.Errorf("detail title from a deep link = %q, want %q", title, detail.Title)
	}
	watcher.Assert(t)
}

// TestCockpitDetailPaneResyncsOnPopState is the proof for the handler UI-2 adds to close a gap UI-1
// left open: without it, the browser's own back button moves the URL and the navigator's own
// aria-current highlight (a plain reactive property, cheap to keep in sync) while leaving the center
// pane showing whichever technique was last fetched -- silently wrong, not merely stale.
func TestCockpitDetailPaneResyncsOnPopState(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	first, second := f.techniqueIDs[0], f.techniqueIDs[1]
	firstDetail, err := app.Store.GetTechnique(ctx, first, "en")
	if err != nil {
		t.Fatalf("GetTechnique(first): %v", err)
	}
	secondDetail, err := app.Store.GetTechnique(ctx, second, "en")
	if err != nil {
		t.Fatalf("GetTechnique(second): %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	titleIs := func(want string) string {
		return fmt.Sprintf(`document.querySelector(".peart-cockpit-detail-title")?.textContent.trim() === %q`, want)
	}

	var titleAfterBack, ariaCurrentAfterBack string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(cockpitTechniqueRowSelector(first), chromedp.ByQuery),
		ClickWhenStill(cockpitTechniqueRowSelector(first)),
		chromedp.Poll(titleIs(firstDetail.Title), nil),
		ClickWhenStill(cockpitTechniqueRowSelector(second)),
		chromedp.Poll(titleIs(secondDetail.Title), nil),
		chromedp.NavigateBack(),
		chromedp.Poll(titleIs(firstDetail.Title), nil),
		chromedp.Text(".peart-cockpit-detail-title", &titleAfterBack, chromedp.ByQuery),
		chromedp.AttributeValue(
			cockpitTechniqueRowSelector(first), "aria-current", &ariaCurrentAfterBack, nil, chromedp.ByQuery,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if strings.TrimSpace(titleAfterBack) != firstDetail.Title {
		t.Errorf("detail title after browser back = %q, want %q (the first technique)", titleAfterBack, firstDetail.Title)
	}
	if ariaCurrentAfterBack != "true" {
		t.Errorf("aria-current on the first technique's row after browser back = %q, want %q", ariaCurrentAfterBack, "true")
	}
	watcher.Assert(t)
}

// cockpitStatusDotClassPoll polls until row's own status dot carries the CSS modifier for status,
// the same signal the navigator's own dots already expose (UI-1's own convention).
func cockpitStatusDotClassPoll(row, status string) string {
	return fmt.Sprintf(
		`document.querySelector(%q)?.className.includes("peart-cockpit-status-dot--%s")`,
		row+" .peart-cockpit-status-dot", status,
	)
}

// TestCockpitExecutionCommitsStatusWithoutReasonImmediately is UI-3's own fast-path acceptance
// line: clicking tested_no_finding in the segmented control writes the coverage row on click, with
// no separate save step. The navigator's own dot for that technique reflects the low-severity fill
// immediately (execution_coverage-derived, UI-1's own contract) and its own step progress bar rises
// -- both read from _coverageByKey, merged in place, so neither needs a page reload -- and the
// write actually reached the store, not just the in-memory map.
func TestCockpitExecutionCommitsStatusWithoutReasonImmediately(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	target := f.techniqueIDs[0]
	targetRow := cockpitTechniqueRowSelector(target)

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var progressPct string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(targetRow, chromedp.ByQuery),
		ClickWhenStill(targetRow),
		chromedp.WaitVisible(`.peart-cockpit-status-option[data-status="tested_no_finding"]`, chromedp.ByQuery),
		ClickWhenStill(`.peart-cockpit-status-option[data-status="tested_no_finding"]`),
		chromedp.Poll(cockpitStatusDotClassPoll(targetRow, "tested_no_finding"), nil),
		chromedp.AttributeValue(
			`.peart-cockpit-step[data-step-id="`+f.stepID+`"] .peart-cockpit-progress-bar`,
			"data-progress-pct", &progressPct, nil, chromedp.ByQuery,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if progressPct == "0" || progressPct == "" {
		t.Errorf("step progress-bar data-progress-pct = %q, want it above 0 after marking one technique tested", progressPct)
	}

	rows, err := app.Store.GetExecutionCoverage(ctx, app.Demo.EngagementID, app.Demo.AssetID)
	if err != nil {
		t.Fatalf("GetExecutionCoverage: %v", err)
	}
	var found bool
	for _, row := range rows {
		if row.MethodologyStepID == f.stepID && row.TechniqueID == target {
			found = true
			if row.Status != domain.CoverageTestedNoFinding {
				t.Errorf("persisted status = %q, want %q", row.Status, domain.CoverageTestedNoFinding)
			}
		}
	}
	if !found {
		t.Fatal("no execution_coverage row found for the marked technique")
	}
	watcher.Assert(t)
}

// TestCockpitExecutionRequiresReasonForNotApplicable is UI-3's own required-reason acceptance line:
// selecting not_applicable reveals the reason field; saving with it empty is refused in the field
// itself (the local guard, never even reaching the server), and saving with a reason filled in
// persists both the status and the reason, reflected by the navigator's own dashed-outline dot.
func TestCockpitExecutionRequiresReasonForNotApplicable(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	target := f.techniqueIDs[1]
	targetRow := cockpitTechniqueRowSelector(target)
	const reasonText = "Out of scope for this asset."

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var reasonErrorText string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(targetRow, chromedp.ByQuery),
		ClickWhenStill(targetRow),
		chromedp.WaitVisible(`.peart-cockpit-status-option[data-status="not_applicable"]`, chromedp.ByQuery),
		ClickWhenStill(`.peart-cockpit-status-option[data-status="not_applicable"]`),
		chromedp.WaitVisible("#peart-cockpit-reason-input", chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-reason .peart-button--primary"),
		chromedp.WaitVisible("#peart-cockpit-reason-error", chromedp.ByQuery),
		chromedp.Text("#peart-cockpit-reason-error", &reasonErrorText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (save without reason): %v", err)
	}
	if strings.TrimSpace(reasonErrorText) != "A reason is required for this status." {
		t.Errorf("reason error text = %q, want the local-guard message", reasonErrorText)
	}

	if err := browserrun.Run(ctxB,
		chromedp.SendKeys("#peart-cockpit-reason-input", reasonText, chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-reason .peart-button--primary"),
		chromedp.Poll(cockpitStatusDotClassPoll(targetRow, "not_applicable"), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (fill reason and save): %v", err)
	}

	rows, err := app.Store.GetExecutionCoverage(ctx, app.Demo.EngagementID, app.Demo.AssetID)
	if err != nil {
		t.Fatalf("GetExecutionCoverage: %v", err)
	}
	var found bool
	for _, row := range rows {
		if row.MethodologyStepID == f.stepID && row.TechniqueID == target {
			found = true
			if row.Status != domain.CoverageNotApplicable {
				t.Errorf("persisted status = %q, want %q", row.Status, domain.CoverageNotApplicable)
			}
			if row.Reason != reasonText {
				t.Errorf("persisted reason = %q, want %q", row.Reason, reasonText)
			}
		}
	}
	if !found {
		t.Fatal("no execution_coverage row found for the marked technique")
	}
	watcher.Assert(t)
}

// TestCockpitCreateFindingFromTechniquePrefillsAndReflectsInCoverage is UI-4's central acceptance
// line, carried onto the frame task FINAL-4 gave it: "Criar achado desta técnica" opens the shared
// finding drawer in creation -- the same drawer the findings list and the deep link open, not a
// half-screen form of the cockpit's own any more -- pre-filled from
// app.Store.BuildFindingDefaultsFromTechnique, never a literal string, resolved in the engagement's
// own report locale. Submitting writes a finding linked to the technique with both origin ids set,
// in the same transaction that flips the (asset, step, technique) coverage row to
// tested_with_finding, reflected with no reload by the navigator's own dot and finding-count badge.
func TestCockpitCreateFindingFromTechniquePrefillsAndReflectsInCoverage(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	target := f.techniqueIDs[0]
	targetRow := cockpitTechniqueRowSelector(target)

	engagement, err := app.Store.GetEngagement(ctx, app.Demo.EngagementID)
	if err != nil {
		t.Fatalf("GetEngagement: %v", err)
	}
	defaults, err := app.Store.BuildFindingDefaultsFromTechnique(ctx, target, engagement.ReportLocale)
	if err != nil {
		t.Fatalf("BuildFindingDefaultsFromTechnique: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	const drawer = "dialog.peart-drawer--finding[open] peart-finding-create"
	const titleInput = drawer + ` input[name="title"]`

	var prefilledTitle string
	var quickCaptureFormCount int
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(targetRow, chromedp.ByQuery),
		ClickWhenStill(targetRow),
		chromedp.WaitVisible(".peart-cockpit-finding-open", chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-finding-open"),
		// The defaults arrive after the form renders, so the field existing is not the same as the
		// field being pre-filled: this waits for the value itself.
		chromedp.Poll(fmt.Sprintf(`document.querySelector(%q)?.value === %q`, titleInput, defaults.Title), nil),
		chromedp.Value(titleInput, &prefilledTitle, chromedp.ByQuery),
		// The half-screen form this replaced must be gone, not merely unused.
		chromedp.Evaluate(`document.querySelectorAll(".peart-cockpit-finding-form").length`, &quickCaptureFormCount),
	); err != nil {
		t.Fatalf("chromedp.Run (open the drawer): %v", err)
	}
	if prefilledTitle != defaults.Title {
		t.Errorf("pre-filled title = %q, want %q (app.Store.BuildFindingDefaultsFromTechnique)",
			prefilledTitle, defaults.Title)
	}
	if quickCaptureFormCount != 0 {
		t.Errorf("the cockpit still renders %d quick-capture form(s); creation happens in the shared drawer now",
			quickCaptureFormCount)
	}

	var badge string
	var listedTitle string
	if err := browserrun.Run(ctxB,
		// The severity pill control (task EDITOR-RAIL-UNIFY); the hidden input under it is what the
		// form submits, so what reaches the server is unchanged.
		PickSeverity(drawer, string(domain.SeverityMedium)),
		// SubmitFinding, not a `drawer + " form button[type=submit]"` selector (task HYGIENE-2): this
		// page also carries peart-library-item-dialog's own <form>, whose "Create item" submit used to
		// be the first match in document order -- a deterministic wrong click, not the load-dependent
		// flake it looked like.
		SubmitFinding(),
		chromedp.Poll(cockpitStatusDotClassPoll(targetRow, "tested_with_finding"), nil),
		chromedp.Text(targetRow+" .peart-cockpit-finding-badge", &badge, chromedp.ByQuery),
		// The ephemeral "open in editor" link is gone (task COCKPIT-TECHNIQUE-FINDINGS): the created
		// finding now shows as a real row in the findings card's own list, the same list every other
		// finding on this technique appears in, not a one-time link that vanished on reload.
		chromedp.WaitVisible(".peart-cockpit-technique-finding", chromedp.ByQuery),
		chromedp.Text(".peart-cockpit-technique-finding-title", &listedTitle, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (pick severity and create): %v", err)
	}
	if strings.TrimSpace(badge) != "1" {
		t.Errorf("finding-count badge after creating = %q, want %q", badge, "1")
	}
	if strings.TrimSpace(listedTitle) != defaults.Title {
		t.Errorf("findings list row title = %q, want the created finding's own title %q", listedTitle, defaults.Title)
	}

	// technique_id (task COCKPIT-TECHNIQUE-FINDINGS' own store.FindingFilter.TechniqueID) is what the
	// list itself is built from; using it here too, rather than scraping an id out of the DOM, is what
	// proves the row just asserted above and the finding this then inspects are the same one.
	listed, err := app.Store.ListFindings(ctx, app.Demo.EngagementID, store.FindingFilter{TechniqueID: target}, "", "", 10)
	if err != nil {
		t.Fatalf("ListFindings(TechniqueID): %v", err)
	}
	if len(listed) != 1 {
		t.Fatalf("ListFindings(TechniqueID: %s) = %+v, want exactly 1", target, listed)
	}
	findingID := listed[0].ID

	finding, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding(%s): %v", findingID, err)
	}
	if finding.OriginTechniqueID == nil || *finding.OriginTechniqueID != target {
		t.Errorf("finding.OriginTechniqueID = %v, want %q", finding.OriginTechniqueID, target)
	}
	if finding.OriginStepID == nil || *finding.OriginStepID != f.stepID {
		t.Errorf("finding.OriginStepID = %v, want %q", finding.OriginStepID, f.stepID)
	}
	// The frozen snapshot this used to assert is a live link now (task FINAL-1): what the finding
	// records is which technique it covers, not what that technique said on the day.
	links, err := app.Store.ListFindingTechniques(ctx, findingID)
	if err != nil {
		t.Fatalf("ListFindingTechniques(%s): %v", findingID, err)
	}
	if len(links) != 1 || links[0].TechniqueID != target || links[0].MethodologyStepID != f.stepID {
		t.Errorf("links = %+v, want the technique and step it was created from", links)
	}
	if finding.Severity != domain.SeverityMedium {
		t.Errorf("finding.Severity = %q, want %q", finding.Severity, domain.SeverityMedium)
	}

	rows, err := app.Store.GetExecutionCoverage(ctx, app.Demo.EngagementID, app.Demo.AssetID)
	if err != nil {
		t.Fatalf("GetExecutionCoverage: %v", err)
	}
	var found bool
	for _, row := range rows {
		if row.MethodologyStepID == f.stepID && row.TechniqueID == target {
			found = true
			if row.Status != domain.CoverageTestedWithFinding {
				t.Errorf("persisted coverage status = %q, want %q", row.Status, domain.CoverageTestedWithFinding)
			}
		}
	}
	if !found {
		t.Fatal("no execution_coverage row found for the technique a finding was just created from")
	}
	watcher.Assert(t)
}

// The severity-required acceptance line UI-4 carried here is gone with the form it belonged to
// (task FINAL-4). It proved a local guard in the cockpit's own quick-capture, where severity had no
// value until one was picked; the full create form opens with a real default (medium) and every
// other severity rule is the server's, covered by internal/httpapi's own finding tests. Nothing
// this repository still ships is left unproven by its removal.

// TestCockpitFixedShellScrollsInsideEachPanelOverBrowser is task FINAL-5a's own acceptance line: the
// cockpit is a screen, not a document. The bundled methodology has far more steps than fit on one
// screen, and before this the navigator simply made the page taller -- the execution panel ended up
// below the fold, kilometres under the technique it belonged to, and the page grew a scrollbar that
// moved all three panels at once.
//
// Three things together are what "fixed shell" means, and each is asserted separately because each
// can break on its own: the page itself does not scroll, the cockpit's own box ends inside the
// viewport, and the navigator scrolls within itself -- proven by actually moving it, not merely by
// comparing two numbers a stale layout could also satisfy.
func TestCockpitFixedShellScrollsInsideEachPanelOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var documentOverflow, navigatorOverflow, cockpitBottomOverflow float64
	var navigatorScrolledTo float64
	if err := browserrun.Run(ctxB,
		// A desktop viewport on purpose: the fixed shell is desktop behaviour, and below the shared
		// 900px breakpoint the page deliberately goes back to being a document.
		chromedp.EmulateViewport(1280, 800),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-cockpit-navigator", chromedp.ByQuery),
		chromedp.Evaluate(`document.documentElement.scrollHeight - window.innerHeight`, &documentOverflow),
		chromedp.Evaluate(`(() => {
			const nav = document.querySelector(".peart-cockpit-navigator");
			return nav.scrollHeight - nav.clientHeight;
		})()`, &navigatorOverflow),
		chromedp.Evaluate(`document.querySelector(".peart-cockpit").getBoundingClientRect().bottom - window.innerHeight`,
			&cockpitBottomOverflow),
		chromedp.Evaluate(`(() => {
			const nav = document.querySelector(".peart-cockpit-navigator");
			nav.scrollTop = 200;
			return nav.scrollTop;
		})()`, &navigatorScrolledTo),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	// A pixel of slack throughout: sub-pixel layout rounding is not a broken shell.
	if documentOverflow > 1 {
		t.Errorf("document scrolls %.0fpx past the viewport; the cockpit page must not grow one", documentOverflow)
	}
	if cockpitBottomOverflow > 1 {
		t.Errorf("the cockpit's own box ends %.0fpx below the viewport; it must fit the screen it is on",
			cockpitBottomOverflow)
	}
	if navigatorOverflow <= 0 {
		t.Fatalf("the navigator has no overflow of its own (%.0fpx): the fixture is not tall enough to prove anything",
			navigatorOverflow)
	}
	if navigatorScrolledTo <= 0 {
		t.Errorf("the navigator did not scroll inside itself (scrollTop = %.0f after asking for 200)",
			navigatorScrolledTo)
	}
}

// TestCockpitVisualStructureOverBrowser is task FINAL-5b's own acceptance line, reduced to what can
// be asserted rather than looked at: the head carries the trail and a severity bar whose segments
// are the real distribution of the asset's own findings, each pane carries a sticky head, and the
// execution rail is three cards.
//
// The severity bar is the part worth a test of its own. It is the one number on this screen that
// could have been drawn to look informative without being true, and it is counted from the findings
// list -- each finding once, at its effective severity -- rather than summed out of the execution
// rollup, where a finding linked to two techniques sits in two buckets.
func TestCockpitVisualStructureOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	// A dedicated asset, so the seeded demo findings (on the demo asset) cannot be what the bar
	// happens to show: everything counted below was created here.
	asset, err := app.Store.CreateAsset(ctx, app.Demo.EngagementID, store.AssetInput{
		Name: "cockpit-5b.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	target := f.techniqueIDs[0]
	var firstFindingID string
	for _, severity := range []domain.Severity{domain.SeverityHigh, domain.SeverityHigh, domain.SeverityLow} {
		id, err := app.Store.CreateFindingFromTechnique(
			ctx, app.Demo.EngagementID, asset.ID, f.stepID, target,
			store.FindingInput{AssetID: asset.ID, Title: "Cockpit 5b " + string(severity), Severity: severity},
			&app.Demo.Admin.UserID,
		)
		if err != nil {
			t.Fatalf("CreateFindingFromTechnique: %v", err)
		}
		if firstFindingID == "" {
			firstFindingID = id
		}
	}
	// One of the three covers a second technique as well (task FINAL-1's own multivínculo), which is
	// what makes this fixture able to tell the two possible sources apart: the execution rollup now
	// holds four finding-technique rows for three findings, so a severity bar summed out of it would
	// report four and give every segment the wrong share. The assertions below are the real three.
	if _, err := app.Store.LinkTechnique(ctx, firstFindingID, f.techniqueIDs[1], f.stepID); err != nil {
		t.Fatalf("LinkTechnique: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var crumbText string
	var stickyHeads, cardCount int
	var severityShares []float64
	var severityClasses []string
	var paint []sevbarSegmentPaint
	var layout *rollupMetricLayout
	if err := browserrun.Run(ctxB,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+asset.ID),
		chromedp.WaitVisible(cockpitTechniqueRowSelector(target), chromedp.ByQuery),
		chromedp.WaitVisible(".peart-cockpit-head .peart-crumbs", chromedp.ByQuery),
		chromedp.Text(".peart-cockpit-head .peart-crumbs", &crumbText, chromedp.ByQuery),
		// The bar's own segments, once the CSSOM pass has applied them -- data-progress-applied is
		// what updated() stamps, so polling on it waits for the real thing rather than for a frame.
		chromedp.Poll(`document.querySelectorAll(".peart-sevbar-part[data-progress-applied]").length > 0`, nil),
		chromedp.Evaluate(`Array.from(document.querySelectorAll(".peart-sevbar-part"))
			.map((el) => parseFloat(el.style.width))`, &severityShares),
		chromedp.Evaluate(`Array.from(document.querySelectorAll(".peart-sevbar-part"))
			.map((el) => el.className.replace("peart-sevbar-part ", ""))`, &severityClasses),
		chromedp.Evaluate(sevbarPaintExpr, &paint),
		chromedp.Evaluate(rollupMetricLayoutExpr(".peart-cockpit-head"), &layout),
		chromedp.Evaluate(`Array.from(document.querySelectorAll(".peart-cockpit-pane-head"))
			.filter((el) => getComputedStyle(el).position === "sticky").length`, &stickyHeads),
		ClickWhenStill(cockpitTechniqueRowSelector(target)),
		chromedp.WaitVisible(".peart-cockpit-execution .peart-card", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-cockpit-execution .peart-card").length`, &cardCount),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(crumbText, "Cockpit") {
		t.Errorf("breadcrumb = %q, want it to end on the cockpit itself", crumbText)
	}
	if stickyHeads != 3 {
		t.Errorf("%d sticky pane heads, want 3 -- one per scrolling panel", stickyHeads)
	}
	if cardCount != 3 {
		t.Errorf("%d cards in the execution rail, want 3 (coverage, findings, step rollup)", cardCount)
	}
	// Two high and one low, and nothing else: the seeded demo findings belong to another asset.
	wantShares := []float64{67, 33}
	wantClasses := []string{"peart-sevbar-part--high", "peart-sevbar-part--low"}
	if len(severityShares) != len(wantShares) {
		t.Fatalf("severity bar has %d segments (%v, %v), want %d for two high and one low",
			len(severityShares), severityClasses, severityShares, len(wantShares))
	}
	for i := range wantShares {
		if severityClasses[i] != wantClasses[i] {
			t.Errorf("segment %d class = %q, want %q", i, severityClasses[i], wantClasses[i])
		}
		if severityShares[i] != wantShares[i] {
			t.Errorf("segment %d width = %.0f%%, want %.0f%% (its real share of three findings)",
				i, severityShares[i], wantShares[i])
		}
	}
	// Class and width are not the bar being right, and their being right is exactly how the fills went
	// missing unnoticed: the rules that colour these segments kept a name naming this screen after the
	// bar stopped belonging only to it, so they matched nothing and this head drew an empty outline
	// too -- visible only after a reload forced past the stylesheet the browser was still holding.
	assertSevbarSegmentsPainted(t, "cockpit head", paint)

	// Stacked, and staying that way. The findings header reads the same metric on one line, which is
	// right there and wrong here: three metrics stand side by side in this head, and their numbers
	// share a row and their labels another only because each one stacks. The rule that gave the header
	// its single line is scoped to the header's own container; this is what says so.
	if layout == nil {
		t.Fatal("no metric in the cockpit head to measure")
	}
	if layout.LabelTop < layout.ValueBottom {
		t.Errorf("the label's box starts at %.2f, overlapping the number's own line (bottom %.2f): this head's "+
			"metrics are stacked, and three of them side by side depend on it", layout.LabelTop, layout.ValueBottom)
	}
	if layout.LabelLeft != layout.ValueLeft {
		t.Errorf("the label starts at x=%.2f and the number at x=%.2f: stacked, the two share a left edge",
			layout.LabelLeft, layout.ValueLeft)
	}
	if layout.Transform != "uppercase" {
		t.Errorf("the cockpit label's text-transform = %q, want uppercase: the small-caps label is this head's "+
			"own reading, and nothing the findings header needed may reach it", layout.Transform)
	}
}

// techniqueIDByExternalID returns the store-generated technique id and its own step id for
// externalID, scanning every step of detail -- so a test can address a specific, real bundled
// technique (e.g. TECH-CSRF-001) by its own catalogue-stable external id, never a store-generated
// ULID hardcoded in the test.
func techniqueIDByExternalID(detail store.MethodologyDetail, externalID string) (techniqueID, stepID string, ok bool) {
	for _, step := range detail.Steps {
		for _, link := range step.Techniques {
			if link.ExternalID == externalID {
				return link.TechniqueID, step.ID, true
			}
		}
	}
	return "", "", false
}

// TestCockpitTechniqueFilterNarrowsListAndPreservesSelection is task COCKPIT-TECHNIQUE-FILTER's own
// required end-to-end proof, against three real bundled techniques: TECH-CSRF-001 ("Cross-Site
// Request Forgery Testing") and TECH-INPV-002 ("Cross-Site Scripting Context Testing") sit in two
// different methodology steps and both match "cross" (case-insensitively) by title; TECH-SSRF-001
// matches "ssrf" by its own external_id, not its title ("Server-Side Request Forgery Testing"),
// proving the search index really does cover external_id and not just title. A filter that matches
// nothing shows the panel's own empty state; clearing the filter restores every step and technique;
// selecting a technique before it gets filtered out keeps its own detail open and its own row
// aria-current once the filter is cleared again -- the filter is a lens over the list, never a
// second source of truth for what is selected.
func TestCockpitTechniqueFilterNarrowsListAndPreservesSelection(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	if _, _, err := store.ImportBundledExecutionPlane(ctx, app.Store); err != nil {
		t.Fatalf("ImportBundledExecutionPlane: %v", err)
	}
	// Named explicitly (task WSTG-METHODOLOGY added a second bundled methodology, owasp-wstg, which
	// sorts before peart-web-baseline in ListMethodologies' own ORDER BY slug): this test's own
	// fixture assumption below (TECH-CSRF-001 and TECH-INPV-002 in different steps) was verified
	// against the baseline's own step shape, not "whichever bundled methodology sorts first."
	detail, err := app.Store.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, detail.ID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	csrfID, csrfStepID, ok := techniqueIDByExternalID(detail, "TECH-CSRF-001")
	if !ok {
		t.Fatal("TECH-CSRF-001 not found in the bundled methodology")
	}
	xssID, xssStepID, ok := techniqueIDByExternalID(detail, "TECH-INPV-002")
	if !ok {
		t.Fatal("TECH-INPV-002 not found in the bundled methodology")
	}
	ssrfID, _, ok := techniqueIDByExternalID(detail, "TECH-SSRF-001")
	if !ok {
		t.Fatal("TECH-SSRF-001 not found in the bundled methodology")
	}
	if csrfStepID == xssStepID {
		t.Fatal("fixture assumption broken: TECH-CSRF-001 and TECH-INPV-002 must be in different steps " +
			"for this test to prove a whole step disappears/reappears with the filter")
	}

	totalTechniques := 0
	for _, step := range detail.Steps {
		totalTechniques += len(step.Techniques)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctxB, t)

	row := func(techniqueID string) string {
		return `.peart-cockpit-technique[data-technique-id="` + techniqueID + `"]`
	}
	const filterInput = `.peart-cockpit-navigator .peart-list-toolbar-search`

	stepCount := func(stepID string) string {
		return `.peart-cockpit-step[data-step-id="` + stepID + `"] .peart-cockpit-step-count`
	}

	var ariaLabel string
	var detailTitleWhileHiddenByFilter string
	var ssrfAbsentDuringCross bool
	var csrfAbsentDuringSSRF, xssAbsentDuringSSRF bool
	var visibleAfterCross int
	var emptyStateText string
	var techniqueCountOnEmptyFilter int
	var visibleAfterClear int
	var csrfAriaCurrentAfterClear string
	var csrfStepCountBefore, csrfStepCountDuringFilter string

	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(row(csrfID), chromedp.ByQuery),
		chromedp.AttributeValue(filterInput, "aria-label", &ariaLabel, nil, chromedp.ByQuery),
		chromedp.Text(stepCount(csrfStepID), &csrfStepCountBefore, chromedp.ByQuery),

		// Select TECH-CSRF-001 before ever filtering, so later steps can prove selection survives
		// being hidden by the filter.
		ClickWhenStill(row(csrfID)),
		chromedp.WaitVisible(".peart-cockpit-detail-title", chromedp.ByQuery),

		// "CROSS" (uppercase, case-insensitive) must match both TECH-CSRF-001 and TECH-INPV-002, in
		// their own two different steps, and must not match TECH-SSRF-001 at all. The step's own
		// "x/y" rollup must read exactly as it did before filtering -- the filter is a navigation
		// lens over which rows render, never a recount of the step it narrows.
		setInputValue(filterInput, "CROSS"),
		chromedp.WaitVisible(row(csrfID), chromedp.ByQuery),
		chromedp.WaitVisible(row(xssID), chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-cockpit-technique").length`, &visibleAfterCross),
		chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q) === null`, row(ssrfID)), &ssrfAbsentDuringCross),
		chromedp.Text(stepCount(csrfStepID), &csrfStepCountDuringFilter, chromedp.ByQuery),

		// "ssrf" matches TECH-SSRF-001 by external_id alone (its title has no "ssrf" substring),
		// hides TECH-CSRF-001's own row and step -- the selected technique disappears from the list
		// entirely, proving the filter never mutates selection state on its own.
		setInputValue(filterInput, "ssrf"),
		chromedp.WaitVisible(row(ssrfID), chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q) === null`, row(csrfID)), &csrfAbsentDuringSSRF),
		chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q) === null`, row(xssID)), &xssAbsentDuringSSRF),
		// The detail pane is untouched by the filter: still showing TECH-CSRF-001's own title even
		// though its row is no longer in the navigator at all.
		chromedp.Text(".peart-cockpit-detail-title", &detailTitleWhileHiddenByFilter, chromedp.ByQuery),

		// A filter matching nothing shows the panel's own empty state, not a blank list.
		setInputValue(filterInput, "zzz-nothing-matches-zzz"),
		chromedp.WaitVisible(".peart-cockpit-navigator .peart-cockpit-placeholder", chromedp.ByQuery),
		chromedp.Text(".peart-cockpit-navigator .peart-cockpit-placeholder", &emptyStateText, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-cockpit-technique").length`, &techniqueCountOnEmptyFilter),

		// Clearing the filter restores the full list, and TECH-CSRF-001's own row is aria-current
		// again -- the selection made before any filtering survived the whole round trip.
		setInputValue(filterInput, ""),
		chromedp.WaitVisible(row(csrfID), chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-cockpit-technique").length`, &visibleAfterClear),
		chromedp.AttributeValue(row(csrfID), "aria-current", &csrfAriaCurrentAfterClear, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if strings.TrimSpace(ariaLabel) == "" {
		t.Error("the filter input has no aria-label, want an accessible name")
	}
	if !strings.Contains(detailTitleWhileHiddenByFilter, "Cross-Site Request Forgery") {
		t.Errorf(
			"detail title = %q, want TECH-CSRF-001's own title, unaffected by later filtering", detailTitleWhileHiddenByFilter,
		)
	}
	// >= 2, not == 2: the bundled catalogue has at least one other "Cross-..." technique title
	// (TECH-CLNT-005, "Cross-Origin Web Messaging") that legitimately matches too -- this asserts the
	// two named techniques are among the matches (WaitVisible above already proved that), not that
	// they are the only ones, which would make this test brittle against unrelated catalogue edits.
	if visibleAfterCross < 2 {
		t.Errorf(`visible technique rows while filtering "CROSS" = %d, want at least 2 (CSRF and XSS)`, visibleAfterCross)
	}
	if !ssrfAbsentDuringCross {
		t.Error(`TECH-SSRF-001's own row is present while filtering "CROSS", want it absent`)
	}
	if csrfStepCountDuringFilter != csrfStepCountBefore {
		t.Errorf(
			`TECH-CSRF-001's own step rollup while filtering "CROSS" = %q, want it unchanged from %q -- `+
				"the filter must never recount a step, only narrow which rows render",
			csrfStepCountDuringFilter, csrfStepCountBefore,
		)
	}
	if !csrfAbsentDuringSSRF {
		t.Error(`TECH-CSRF-001's own row is present while filtering "ssrf", want it absent (and hence unclickable)`)
	}
	if !xssAbsentDuringSSRF {
		t.Error(`TECH-INPV-002's own row is present while filtering "ssrf", want it absent`)
	}
	if strings.TrimSpace(emptyStateText) == "" {
		t.Error("no empty-state text shown for a filter that matches nothing")
	}
	if techniqueCountOnEmptyFilter != 0 {
		t.Errorf("technique rows shown for a filter that matches nothing = %d, want 0", techniqueCountOnEmptyFilter)
	}
	if visibleAfterClear != totalTechniques {
		t.Errorf(
			"visible technique rows after clearing the filter = %d, want the full %d", visibleAfterClear, totalTechniques,
		)
	}
	if csrfAriaCurrentAfterClear != "true" {
		t.Errorf(
			"TECH-CSRF-001's own aria-current after clearing the filter = %q, want %q -- selection must survive filtering",
			csrfAriaCurrentAfterClear, "true",
		)
	}
}

// TestCockpitTechniqueFilterMatchesCatalogueKeywords is task TECHNIQUE-KEYWORDS' own required
// browser proof: the acronyms a pentester actually types -- "xss", "idor", "sqli" -- are nowhere in
// TECH-INPV-002's own id or title ("Cross-Site Scripting Context Testing"), TECH-AUTHZ-001's
// ("Horizontal Object Authorization Testing") or TECH-INPV-001's ("SQL Injection Testing"), so only a
// catalogue-authored keyword makes them findable. "xss" also matches TECH-CLNT-001 through its own
// "DOM XSS" keyword, proving the match is keyword-driven, not a coincidence of one technique's own
// title. "ssrf" still works (TECH-SSRF-001's own external_id, task COCKPIT-TECHNIQUE-FILTER), proving
// this task only added a fourth field to the search haystack, never touched the other three.
func TestCockpitTechniqueFilterMatchesCatalogueKeywords(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	if _, _, err := store.ImportBundledExecutionPlane(ctx, app.Store); err != nil {
		t.Fatalf("ImportBundledExecutionPlane: %v", err)
	}
	// Named explicitly -- see TestCockpitTechniqueFilterNarrowsListAndPreservesSelection's own
	// comment on why this is "peart-web-baseline," not ListMethodologies' own first entry.
	detail, err := app.Store.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, detail.ID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	xssID, _, ok := techniqueIDByExternalID(detail, "TECH-INPV-002")
	if !ok {
		t.Fatal("TECH-INPV-002 not found in the bundled methodology")
	}
	domXSSID, _, ok := techniqueIDByExternalID(detail, "TECH-CLNT-001")
	if !ok {
		t.Fatal("TECH-CLNT-001 not found in the bundled methodology")
	}
	idorID, _, ok := techniqueIDByExternalID(detail, "TECH-AUTHZ-001")
	if !ok {
		t.Fatal("TECH-AUTHZ-001 not found in the bundled methodology")
	}
	sqliID, _, ok := techniqueIDByExternalID(detail, "TECH-INPV-001")
	if !ok {
		t.Fatal("TECH-INPV-001 not found in the bundled methodology")
	}
	ssrfID, _, ok := techniqueIDByExternalID(detail, "TECH-SSRF-001")
	if !ok {
		t.Fatal("TECH-SSRF-001 not found in the bundled methodology")
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctxB, t)

	row := func(techniqueID string) string {
		return `.peart-cockpit-technique[data-technique-id="` + techniqueID + `"]`
	}
	const filterInput = `.peart-cockpit-navigator .peart-list-toolbar-search`

	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(row(xssID), chromedp.ByQuery),

		setInputValue(filterInput, "xss"),
		chromedp.WaitVisible(row(xssID), chromedp.ByQuery),
		chromedp.WaitVisible(row(domXSSID), chromedp.ByQuery),

		setInputValue(filterInput, "idor"),
		chromedp.WaitVisible(row(idorID), chromedp.ByQuery),

		setInputValue(filterInput, "sqli"),
		chromedp.WaitVisible(row(sqliID), chromedp.ByQuery),

		setInputValue(filterInput, "ssrf"),
		chromedp.WaitVisible(row(ssrfID), chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)
}

// TestCockpitHeadCombinesStatusLocaleAndMethodologyOnOneLine is task COCKPIT-HEAD-COMPACT's own
// acceptance line: the engagement status, the report locale, and the adopted methodology's name all
// render inside a single .peart-cockpit-head-sub element (there used to be two, one of them carrying
// only the methodology), and the report locale reads as a human name (REPORT_LOCALE_LABELS, e.g.
// "Português (Brasil)" for the demo engagement's own "pt-BR") rather than the raw code a <code>
// element used to wrap.
func TestCockpitHeadCombinesStatusLocaleAndMethodologyOnOneLine(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	bound, err := app.Store.GetMethodology(ctx, f.methodologyID)
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var subLineCount int
	var lineText string
	var hasCode bool
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-cockpit-head-methodology", chromedp.ByQuery),
		// The methodology and the engagement are two requests, and this header draws a segment from
		// each: waiting for the methodology says nothing about the engagement, whose locale is what
		// the assertions below read. That is how this test failed -- the head line was already there,
		// carrying the methodology and nothing else yet.
		chromedp.Poll(`!!document.querySelector("peart-cockpit")?._engagement`, nil),
		cockpitRendered(),
		chromedp.Evaluate(`document.querySelectorAll(".peart-cockpit-head-sub").length`, &subLineCount),
		chromedp.Text(".peart-cockpit-head-sub", &lineText, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-cockpit-head-sub code") !== null`, &hasCode),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if subLineCount != 1 {
		t.Errorf("len(.peart-cockpit-head-sub) = %d, want 1 (status, locale, and methodology on one line)", subLineCount)
	}
	if hasCode {
		t.Error(".peart-cockpit-head-sub still renders a <code> element, want the report locale's human name only")
	}
	// The demo engagement's own report_locale is "pt-BR" (internal/webtest/seed.go); its human name
	// is REPORT_LOCALE_LABELS' own value, not the raw code.
	if !strings.Contains(lineText, "Português (Brasil)") {
		t.Errorf("head line = %q, want it to contain the report locale's human name %q", lineText, "Português (Brasil)")
	}
	if strings.Contains(lineText, "pt-BR") {
		t.Errorf("head line = %q, want no raw locale code", lineText)
	}
	if !strings.Contains(lineText, bound.Title) {
		t.Errorf("head line = %q, want it to also contain the methodology title %q", lineText, bound.Title)
	}
	watcher.Assert(t)
}

// TestCockpitHeadShowsBoundMethodologyNameWithoutCustomBadge is task COCKPIT-METHODOLOGY-NAME's own
// central acceptance line: once an engagement has adopted a methodology, the cockpit's own head
// names it -- .peart-cockpit-head-methodology carries its title -- and, since the bundled baseline
// is system-origin and unedited, carries no "Custom" badge next to it. The bind <select> this name
// replaces is confirmed gone in TestCockpitShowsBindUIWhenNoMethodologyBound's own opposite state;
// this is what proves the working state actually names what it used to only offer through that
// picker.
func TestCockpitHeadShowsBoundMethodologyNameWithoutCustomBadge(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	bound, err := app.Store.GetMethodology(ctx, f.methodologyID)
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var nameText string
	var badgeExists bool
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-cockpit-head-methodology", chromedp.ByQuery),
		chromedp.Text(".peart-cockpit-head-methodology", &nameText, chromedp.ByQuery),
		chromedp.Evaluate(
			`document.querySelector(".peart-cockpit-head-methodology .peart-role-badge") !== null`, &badgeExists,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if strings.TrimSpace(nameText) != bound.Title {
		t.Errorf("methodology name = %q, want %q", strings.TrimSpace(nameText), bound.Title)
	}
	if badgeExists {
		t.Error("Custom badge shown for a system-origin, unedited methodology, want none")
	}
	watcher.Assert(t)
}

// TestCockpitHeadShowsCustomBadgeForUserOriginMethodology proves the first of the two conditions
// this task's own badge draws on: a methodology this installation authored itself (Origin "user",
// store.CreateMethodology's own contract) reads as "Custom" in the cockpit head, not just as a bare
// name indistinguishable from a stock catalogue entry.
func TestCockpitHeadShowsCustomBadgeForUserOriginMethodology(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	created, err := app.Store.CreateMethodology(ctx, store.MethodologyInput{
		Slug: "cockpit-webtest-custom", Title: "Cockpit Webtest Custom Methodology", Version: "1.0",
	})
	if err != nil {
		t.Fatalf("CreateMethodology: %v", err)
	}
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, created.ID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var nameText, badgeText string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-cockpit-head-methodology", chromedp.ByQuery),
		chromedp.Text(".peart-cockpit-head-methodology", &nameText, chromedp.ByQuery),
		chromedp.Text(".peart-cockpit-head-methodology .peart-role-badge", &badgeText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(nameText, created.Title) {
		t.Errorf("methodology name = %q, want it to contain %q", nameText, created.Title)
	}
	if strings.TrimSpace(badgeText) == "" {
		t.Error("Custom badge is empty or missing for a user-origin methodology")
	}
	watcher.Assert(t)
}

// TestCockpitHeadShowsCustomBadgeForEditedMethodology proves the second of the two conditions: a
// system-origin methodology an installation has since modified in place (methodology.edited) reads
// as "Custom" too, even though its own origin is still "system" -- a bench running its own edited
// copy of the stock baseline is not running the stock baseline any more, and the cockpit says so.
// methodology.edited has no store method of its own to set (task 15.7's own scope stopped at
// methodology_step); flipped directly through app.DB, the same "Store has no method for this yet"
// gap App.DB's own doc comment names, mirroring internal/store's own
// TestImportBundledMethodologiesEditedIsPreserved fixture setup for the identical column.
func TestCockpitHeadShowsCustomBadgeForEditedMethodology(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	if _, err := app.DB.ExecContext(ctx,
		`UPDATE methodology SET edited = 1 WHERE id = ?`, f.methodologyID,
	); err != nil {
		t.Fatalf("mark methodology edited: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var badgeText string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-cockpit-head-methodology", chromedp.ByQuery),
		chromedp.Text(".peart-cockpit-head-methodology .peart-role-badge", &badgeText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if strings.TrimSpace(badgeText) == "" {
		t.Error("Custom badge is empty or missing for a system-origin methodology edited in place")
	}
	watcher.Assert(t)
}

// TestCockpitHeadShowsNoMethodologyNameWhenUnbound closes the loop the other three tests open: while
// an engagement has nothing bound, the cockpit shows the bind flow (TestCockpitShowsBindUIWhenNoMethodologyBound),
// and never a stale or empty methodology name where one would otherwise appear -- .peart-cockpit-
// head-methodology (only ever rendered from _renderShell, itself only reached once a methodology has
// loaded) simply does not exist in the DOM yet.
func TestCockpitHeadShowsNoMethodologyNameWhenUnbound(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	setupCockpitFixture(t, app) // Imports the plane; deliberately does not bind it.

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var nameElementExists bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-cockpit-bind-select", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-cockpit-head-methodology") !== null`, &nameElementExists),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if nameElementExists {
		t.Error(".peart-cockpit-head-methodology is present while unbound, want it absent (never an empty name)")
	}
	watcher.Assert(t)
}

// methodologyListPattern is the collection read the bind picker offers from. The collection alone:
// /methodologies/{ref} is the detail route, which this screen reaches by another path and which
// holding here would not be about.
func methodologyListPattern() []*fetch.RequestPattern {
	return []*fetch.RequestPattern{{URLPattern: "*://*:*/api/v1/methodologies"}}
}

// cockpitBindStateExpr reads the two things that tell "there is nothing to bind" from "I do not know
// yet": whether the picker is on screen at all, how many real options it carries, and which state the
// screen is showing instead.
const cockpitBindStateExpr = `(() => {
	const select = document.querySelector(".peart-cockpit-bind-select");
	return {
		selectPresent: !!select,
		options: select
			? select.querySelectorAll("option[value]:not([value=''])").length : 0,
		listStates: Array.from(document.querySelectorAll("peart-list-state"))
			.map((el) => el.getAttribute("state")),
	};
})()`

type cockpitBindState struct {
	SelectPresent bool     `json:"selectPresent"`
	Options       int      `json:"options"`
	ListStates    []string `json:"listStates"`
}

// TestCockpitBindPickerWaitsForWhatItCanOffer is task
// TITLES-AND-OPTIONS-RENDER-WHEN-THEY-ARRIVE, for the cockpit.
//
// The bind screen used to be drawn the moment the methodology read came back 404, before the list of
// what could be bound had arrived, so for a moment it offered a picker with nothing in it: absence
// presented as an answer while it was still ignorance, which is the mistake
// COMPLIANCE-CHECKLIST-DOES-NOT-CLAIM-COMPLETENESS corrected on the compliance card. Here it also
// made the test flaky, reading zero options twice in five gate batches.
//
// Held on the network, so what was a race is a fixed state.
func TestCockpitBindPickerWaitsForWhatItCanOffer(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	setupCockpitFixture(t, app) // Imports the plane; deliberately does not bind it.

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	var whileHeld, afterRelease cockpitBindState
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"hold the methodology list", hold.holdPatterns(methodologyListPattern())},
		Step{"open the cockpit on an asset with nothing bound", chromedp.Navigate(
			app.BaseURL() + "/cockpit.html?engagement=" + app.Demo.EngagementID + "&asset=" + app.Demo.AssetID)},
		Step{"the screen asked what it could bind", hold.waitPausedN(1)},
		// Waited for the screen to have settled on something -- any state, or the picker -- and never
		// for the loading state this asserts: waiting for the assertion's own subject would turn a
		// cockpit that drew the picker too early into a mute timeout instead of the sentence below.
		Step{"the screen settled on something", chromedp.Poll(
			`!!document.querySelector("peart-cockpit peart-list-state, .peart-cockpit-bind-select")`, nil)},
		Step{"read the screen while the list is held", chromedp.Evaluate(cockpitBindStateExpr, &whileHeld)},

		Step{"let the list through", hold.release()},
		Step{"the picker arrives", chromedp.WaitVisible(".peart-cockpit-bind-select", chromedp.ByQuery)},
		Step{"it carries what can be bound", chromedp.Poll(
			`document.querySelectorAll(".peart-cockpit-bind-select option[value]:not([value=''])").length > 0`, nil)},
		Step{"read the screen once it knows", chromedp.Evaluate(cockpitBindStateExpr, &afterRelease)},
	)
	watcher.Assert(t)

	if whileHeld.SelectPresent {
		t.Errorf("the bind picker is on screen while the list of what can be bound is still in flight, "+
			"carrying %d option(s): an empty picker reads as \"nothing to bind\", which is not what is "+
			"known yet", whileHeld.Options)
	}
	if !containsString(whileHeld.ListStates, "loading") {
		t.Errorf("states on screen while the list is held = %v, want a loading one among them: this state "+
			"has to be one a reader and a test can tell from an empty picker", whileHeld.ListStates)
	}
	if !afterRelease.SelectPresent || afterRelease.Options == 0 {
		t.Errorf("once the list arrived the picker carries %d option(s) (present=%v), want the bundled "+
			"methodology among them", afterRelease.Options, afterRelease.SelectPresent)
	}
}

// TestCockpitBindPickerFailsWhenTheListFails is the other branch, unchanged by this task: a list that
// cannot be read is an error state, not an empty picker.
func TestCockpitBindPickerFailsWhenTheListFails(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	setupCockpitFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	var state cockpitBindState
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"hold the methodology list", hold.holdPatterns(methodologyListPattern())},
		Step{"open the cockpit on an asset with nothing bound", chromedp.Navigate(
			app.BaseURL() + "/cockpit.html?engagement=" + app.Demo.EngagementID + "&asset=" + app.Demo.AssetID)},
		Step{"the screen asked what it could bind", hold.waitPausedN(1)},
		Step{"fail the list outright", hold.fail()},
		Step{"the screen says so", chromedp.WaitVisible(
			"peart-cockpit peart-list-state[state=error]", chromedp.ByQuery)},
		Step{"read the screen", chromedp.Evaluate(cockpitBindStateExpr, &state)},
	)
	watcher.Assert(t)

	if state.SelectPresent {
		t.Error("the bind picker is on screen after the list of what can be bound failed, so it offers " +
			"nothing while looking like it knows")
	}
	if !containsString(state.ListStates, "error") {
		t.Errorf("states on screen = %v, want the error one: a list that cannot be read is not an empty "+
			"list", state.ListStates)
	}
}

// containsString is this file's own membership check for the state names read out of the page.
func containsString(haystack []string, want string) bool {
	for _, s := range haystack {
		if s == want {
			return true
		}
	}
	return false
}

// TestCockpitSelectionIsPaintedByTheRenderNotByTheClick is the deterministic proof behind the wait
// added to TestCockpitSelectingTechniqueUpdatesURLAndAriaCurrent (task READS-WAIT-FOR-THE-EFFECT).
//
// No request is involved: _selectTechnique sets two reactive properties and writes the URL, all
// synchronously, and Lit paints aria-current on its next update. So the mechanism is not a race with
// the network and cannot be held open on it -- it is shown here instead by reading the attribute
// twice inside one evaluation, on either side of that update.
//
// The URL is asserted in the same reading, and for the opposite reason: pushState happens inside the
// click's own handler, so it is already true before any render.
func TestCockpitSelectionIsPaintedByTheRenderNotByTheClick(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	target := f.techniqueIDs[0]

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	targetRow := `.peart-cockpit-technique[data-technique-id="` + target + `"]`
	var raw string
	var reading struct {
		Before   string `json:"before"`
		After    string `json:"after"`
		URLAfter string `json:"urlAfter"`
	}
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(targetRow, chromedp.ByQuery),
		chromedp.Evaluate(`(async () => {
			const row = document.querySelector(`+"`"+targetRow+"`"+`);
			row.click();
			// Read before yielding: the handler has run, so the URL is already written, and the
			// attribute still holds whatever the last render painted.
			const before = row.getAttribute("aria-current");
			const urlAfter = window.location.search;
			await document.querySelector("peart-cockpit").updateComplete;
			return JSON.stringify({
				before, after: row.getAttribute("aria-current"), urlAfter,
			});
		})()`, &raw, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if err := json.Unmarshal([]byte(raw), &reading); err != nil {
		t.Fatalf("unmarshal the reading %q: %v", raw, err)
	}

	if reading.Before != "false" {
		t.Errorf("aria-current immediately after the click = %q, want %q: if the click already painted "+
			"it, the wait this proof justifies would be unnecessary", reading.Before, "false")
	}
	if reading.After != "true" {
		t.Errorf("aria-current after the update = %q, want %q", reading.After, "true")
	}
	if !strings.Contains(reading.URLAfter, "technique="+target) {
		t.Errorf("the URL right after the click = %q, want the technique already in it: pushState runs "+
			"inside the handler, so this one needs no render", reading.URLAfter)
	}
}

// TestCockpitHeadLocaleWaitsForItsOwnRequest is the deterministic proof behind the wait added to
// TestCockpitHeadCombinesStatusLocaleAndMethodologyOnOneLine (task READS-WAIT-FOR-THE-EFFECT).
//
// The head draws one segment from the methodology and another from the engagement, each from its own
// request. Held on the network, what used to be a race becomes a fixed state: the methodology
// segment is on screen, the wait the test used to make is satisfied, and the locale the assertions
// read is not there yet. Released, it arrives.
func TestCockpitHeadLocaleWaitsForItsOwnRequest(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)
	hold := newRequestHold(ctxB)
	engagementRead := []*fetch.RequestPattern{
		{URLPattern: "*://*:*/api/v1/engagements/" + app.Demo.EngagementID},
	}

	var whileHeld, afterRelease string
	RunSteps(ctxB, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"hold the engagement read", hold.holdPatterns(engagementRead)},
		Step{"open the cockpit", chromedp.Navigate(
			app.BaseURL() + "/cockpit.html?engagement=" + app.Demo.EngagementID + "&asset=" + app.Demo.AssetID)},
		Step{"the page asked for the engagement", hold.waitPausedN(1)},
		// Exactly the wait this test used to make, and it is satisfied while the locale is still in
		// flight -- which is the defect, held still.
		Step{"the methodology segment is on screen", chromedp.WaitVisible(
			".peart-cockpit-head-methodology", chromedp.ByQuery)},
		Step{"read the head line", chromedp.Text(".peart-cockpit-head-sub", &whileHeld, chromedp.ByQuery)},

		Step{"let the engagement through", hold.release()},
		Step{"the engagement landed", chromedp.Poll(
			`!!document.querySelector("peart-cockpit")?._engagement`, nil)},
		Step{"the head rendered it", cockpitRendered()},
		Step{"read the head line again", chromedp.Text(".peart-cockpit-head-sub", &afterRelease, chromedp.ByQuery)},
	)
	watcher.Assert(t)

	if strings.Contains(whileHeld, "Português (Brasil)") {
		t.Fatalf("the locale was already on screen while its own request was held (%q): this run never "+
			"reached the state it is about", whileHeld)
	}
	if !strings.Contains(afterRelease, "Português (Brasil)") {
		t.Errorf("after the engagement arrived the head line is %q, want the report locale's human name "+
			"in it", afterRelease)
	}
}
