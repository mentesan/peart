// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// assetFilterFixture is an engagement with findings on two assets, which is the shape every
// assertion here needs: "the list shows only this asset's findings" is equally true of a list that
// came back empty by accident, so every check names a finding that must be there beside one that
// must not.
type assetFilterFixture struct {
	engagementID          string
	assetID, otherAssetID string
	assetName             string
	onAsset, onOtherAsset string // display ids, which is what the rows carry
	// onOtherAssetSameSeverity shares its severity with onAsset on purpose. Without it, filtering by
	// that severity hides the other asset's findings all by itself, and a broken asset filter is
	// indistinguishable from a working one -- which is exactly how a dropped scope would go unnoticed.
	onOtherAssetSameSeverity string
}

func newAssetFilterFixture(t *testing.T, app *App) assetFilterFixture {
	t.Helper()
	ctx := context.Background()

	engagement, err := app.Store.CreateEngagement(ctx, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento com dois ativos",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	const assetName = "escopo.example.com"
	asset, err := app.Store.CreateAsset(ctx, engagement.ID, store.AssetInput{
		Name: assetName, Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	other, err := app.Store.CreateAsset(ctx, engagement.ID, store.AssetInput{
		Name: "fora-do-escopo.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset (other): %v", err)
	}

	create := func(assetID, title string, severity domain.Severity) string {
		t.Helper()
		f, err := app.Store.CreateFinding(ctx, engagement.ID, store.FindingInput{
			AssetID: assetID, Title: title, Severity: severity,
		}, &app.Demo.Admin.UserID)
		if err != nil {
			t.Fatalf("CreateFinding(%s): %v", title, err)
		}
		return f.DisplayID
	}
	// Different severities on the two assets, so the rollup assertions later can tell one asset's
	// distribution from the other's rather than from a coincidence.
	onAsset := create(asset.ID, "Achado no ativo em escopo", domain.SeverityHigh)
	create(asset.ID, "Segundo achado no ativo em escopo", domain.SeverityHigh)
	onOther := create(other.ID, "Achado no outro ativo", domain.SeverityLow)
	onOtherSame := create(other.ID, "Achado alta no outro ativo", domain.SeverityHigh)

	return assetFilterFixture{
		engagementID: engagement.ID, assetID: asset.ID, otherAssetID: other.ID,
		assetName: assetName, onAsset: onAsset, onOtherAsset: onOther,
		onOtherAssetSameSeverity: onOtherSame,
	}
}

// waitForRows waits until the rows on screen carry present and do not carry absent, and leaves the
// last set it read in got either way.
//
// The wait is on the list itself, which is the thing the assertions here are about (task
// FINDINGS-ROWS-WAIT-FOR-THEMSELVES). Waiting on the creation pane or on the asset chip, as this file
// did, waits on neighbours that arrive from their own requests: on 19/09 that left rows empty in two
// gate batches of five, and the assertion correctly reported reading nothing at all.
//
// Contains-and-excludes rather than an exact set, because that is what every assertion in this file
// states, and because an exact set would also be asserting an order none of them claims. Returning
// the last read instead of an error is deliberate, and is waitChipCodes' own design
// (finding_mapping_projection_test.go): the assertion that follows already says what it wanted and
// what it saw, which is how this defect was diagnosed with no instrumentation at all. A wait that
// failed on its own would replace that sentence with "waiting for function failed".
func waitForRows(present string, absent []string, got *[]string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(waitHelperLimit)
		for {
			var shown []string
			if err := chromedp.Evaluate(visibleDisplayIDsExpr, &shown).Do(ctx); err != nil {
				return err
			}
			*got = shown
			settled := contains(shown, present)
			for _, id := range absent {
				if contains(shown, id) {
					settled = false
				}
			}
			if settled || time.Now().After(deadline) {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	})
}

// visibleDisplayIDsExpr reads the display id of every finding row on screen, in either shape the
// screen has: the overview table it opens in, and the master-detail list it becomes once something
// is selected.
const visibleDisplayIDsExpr = `Array.from(
	document.querySelectorAll(".peart-findings-overview-row, .peart-findings-row"),
).map((row) => (row.querySelector(".peart-findings-row-id") ?? row.firstElementChild)?.textContent.trim())`

// assetChipExpr reads the scope chip: whether it is there and what it says.
const assetChipExpr = `(() => {
	const chip = document.querySelector(".peart-findings-asset-chip");
	if (!chip) return { present: false, name: "" };
	return { present: true, name: chip.querySelector(".peart-findings-asset-chip-name")?.textContent.trim() ?? "" };
})()`

type assetChip struct {
	Present bool   `json:"present"`
	Name    string `json:"name"`
}

// contains is local to this file: these tests assert membership in a small list of display ids.
func contains(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func sortedIDs(ids []string) []string {
	out := append([]string(nil), ids...)
	sort.Strings(out)
	return out
}

// TestFindingsListFiltersByAssetFromTheURL is the parameter's new meaning: ?asset= is scope, and
// scope filters. It used to open the creation pane, which is what ?test_case= means and now means
// alone.
func TestFindingsListFiltersByAssetFromTheURL(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newAssetFilterFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var rows []string
	var chip *assetChip
	var creating bool
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID+"&asset="+fx.assetID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		// The name arrives from its own request, so the chip is what settles last on this screen.
		chromedp.Poll(`(() => {
			const name = document.querySelector(".peart-findings-asset-chip-name");
			return !!name && name.textContent.trim() === "`+fx.assetName+`";
		})()`, nil),
		waitForRows(fx.onAsset, []string{fx.onOtherAsset}, &rows),
		chromedp.Evaluate(assetChipExpr, &chip),
		chromedp.Evaluate(`!!document.querySelector("peart-finding-create")`, &creating),
	); err != nil {
		var last []string
		_ = browserrun.Run(ctx, chromedp.Evaluate(visibleDisplayIDsExpr, &last))
		t.Fatalf("chromedp.Run: %v (rows on screen: %v)", err, last)
	}
	watcher.Assert(t)

	if !contains(rows, fx.onAsset) {
		t.Errorf("rows = %v, want the filtered asset's own finding %s among them: an empty list would "+
			"satisfy the exclusion below without the filter working", rows, fx.onAsset)
	}
	if contains(rows, fx.onOtherAsset) {
		t.Errorf("rows = %v, want the other asset's finding %s absent", rows, fx.onOtherAsset)
	}
	if chip == nil || !chip.Present {
		t.Fatal("no asset chip: a filter that changes what the screen lists may not be invisible")
	}
	if chip.Name != fx.assetName {
		t.Errorf("chip reads %q, want the asset's name %q -- an id identifies but does not inform",
			chip.Name, fx.assetName)
	}
	if creating {
		t.Error("the creation pane opened for ?asset= alone: that is what ?test_case= means")
	}
}

// TestFindingsListOpensCreationAndFiltersWithBothParameters is the link coverage-matrix.js actually
// generates: it carries asset and test_case together, and now gets both meanings instead of one.
func TestFindingsListOpensCreationAndFiltersWithBothParameters(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newAssetFilterFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var creating bool
	var rows []string
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID+
			"&asset="+fx.assetID+"&test_case=whatever"),
		chromedp.WaitVisible("peart-finding-create", chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector("peart-finding-create")`, &creating),
		chromedp.Poll(`!!document.querySelector(".peart-findings-asset-chip")`, nil),
		// The chip is a neighbour: it arrives from its own request and says nothing about the list.
		// This is the read that found rows empty twice in five gate batches.
		waitForRows(fx.onAsset, []string{fx.onOtherAsset}, &rows),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !creating {
		t.Error("the creation pane did not open although ?test_case= was present")
	}
	if !contains(rows, fx.onAsset) || contains(rows, fx.onOtherAsset) {
		t.Errorf("rows behind the creation pane = %v, want only the filtered asset's own (%s present, "+
			"%s absent)", rows, fx.onAsset, fx.onOtherAsset)
	}
}

// TestFindingsListClearsTheAssetChipAndTheParameter covers removing the scope: the list widens back
// to the engagement and the address stops carrying a filter that is no longer applied.
//
// replaceState rather than pushState, so the assertion is on history length as well: whoever arrived
// from the cockpit expects Back to return there, not to walk through states of this screen.
func TestFindingsListClearsTheAssetChipAndTheParameter(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newAssetFilterFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var historyBefore, historyAfter int
	var rows []string
	var url string
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID+"&asset="+fx.assetID),
		chromedp.WaitVisible(".peart-findings-asset-chip", chromedp.ByQuery),
		chromedp.Evaluate(`window.history.length`, &historyBefore),
		ClickWhenStill(".peart-findings-asset-chip-clear"),
		chromedp.Poll(`!document.querySelector(".peart-findings-asset-chip")`, nil),
		// The other asset's finding appearing is what says the list actually widened, rather than the
		// chip merely having been taken off a list that stayed filtered -- so that finding is what is
		// waited for, instead of a row count that would also be reached by three rows of this asset.
		waitForRows(fx.onOtherAsset, nil, &rows),
		chromedp.Evaluate(`window.location.search`, &url),
		chromedp.Evaluate(`window.history.length`, &historyAfter),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !contains(rows, fx.onOtherAsset) {
		t.Errorf("rows = %v, want the other asset's %s back: clearing the scope widens the list",
			rows, fx.onOtherAsset)
	}
	if strings.Contains(url, "asset=") {
		t.Errorf("the address still reads %q: a filter that is no longer applied may not survive in the "+
			"URL, or a reload would bring it back", url)
	}
	if historyAfter != historyBefore {
		t.Errorf("history length went from %d to %d: replaceState, not pushState -- Back belongs to "+
			"whoever sent the pentester here, not to states of this screen", historyBefore, historyAfter)
	}
}

// waitForSeverityFilterPressed waits for the screen's own evidence that a severity cut is in force:
// the button reports itself pressed, which is the state the list is filtered from.
//
// It exists because the assertion after it is "the number did not move", and there is no waiting
// positively for something that does not change: the 600ms sleep that used to stand here was a guess
// at how long the screen takes, so "did not move" meant "did not move within 600ms" rather than "did
// not move once the filter applied" (task WEBTEST-NO-BARE-CLICK, contract 8).
//
// The pressed state alone, and not also the rows reflecting the cut, because measured at this point
// the screen carries no rows at all -- this test reads the header, and the five severity badges here
// are the header's own chips. A row check would have been satisfied by that emptiness whatever the
// filter did, which is the shape of a wait that is green for the wrong reason.
func waitForSeverityFilterPressed(buttonSelector string) chromedp.Action {
	return chromedp.Poll(fmt.Sprintf(
		`document.querySelector(%q)?.getAttribute("aria-pressed") === "true"`, buttonSelector), nil)
}

// TestFindingsListKeepsTheAssetFilterAcrossOtherFilters is the quiet regression: the scope has to
// survive the filters chosen beside it, in both directions, and nothing on screen would say it had
// not.
func TestFindingsListKeepsTheAssetFilterAcrossOtherFilters(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newAssetFilterFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	severityButton := `#findings-header-filters button[aria-label$="High"], ` +
		`#findings-header-filters button[aria-label$="Alta"]`

	var afterOn, afterOff []string
	var chipStillThere bool
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID+"&asset="+fx.assetID),
		chromedp.WaitVisible(".peart-findings-asset-chip", chromedp.ByQuery),
		// Was four hundred milliseconds of sleeping on each side: a guess at how long the list takes to
		// re-filter, which is the same defect as waiting on a neighbour, only spelled as a delay.
		ClickWhenStill(severityButton),
		waitForRows(fx.onAsset, []string{fx.onOtherAsset, fx.onOtherAssetSameSeverity}, &afterOn),
		ClickWhenStill(severityButton),
		waitForRows(fx.onAsset, []string{fx.onOtherAsset, fx.onOtherAssetSameSeverity}, &afterOff),
		chromedp.Evaluate(`!!document.querySelector(".peart-findings-asset-chip")`, &chipStillThere),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !chipStillThere {
		t.Error("the asset chip vanished when a severity filter was toggled")
	}
	for _, step := range []struct {
		name string
		rows []string
	}{{"with the severity filter on", afterOn}, {"with it off again", afterOff}} {
		for _, unwanted := range []string{fx.onOtherAsset, fx.onOtherAssetSameSeverity} {
			if contains(step.rows, unwanted) {
				t.Errorf("%s: rows = %v, want the other asset's %s still absent -- the scope must survive "+
					"the filters chosen beside it", step.name, sortedIDs(step.rows), unwanted)
			}
		}
		if !contains(step.rows, fx.onAsset) {
			t.Errorf("%s: rows = %v, want the filtered asset's %s present: an empty list would satisfy "+
				"the check above for the wrong reason", step.name, sortedIDs(step.rows), fx.onAsset)
		}
	}
}

// headerRollupStateExpr reads the header's own count and the severity segments beside it.
const headerRollupStateExpr = `(() => {
	const header = document.getElementById("findings-header-filters");
	const metric = header?.querySelector(".peart-rollup-metric-value");
	return {
		count: metric ? metric.textContent.trim() : "",
		classes: Array.from(header?.querySelectorAll(".peart-sevbar-part") ?? [])
			.map((el) => el.className.replace("peart-sevbar-part ", "")).sort(),
	};
})()`

type headerRollupState struct {
	Count   string   `json:"count"`
	Classes []string `json:"classes"`
}

// TestFindingsHeaderRollupFollowsTheAssetAndNothingElse is the scope-versus-cut distinction, both
// halves in one test because they are one decision.
//
// The asset replaces the scope, so the count follows it: an engagement-wide number beside a chip
// saying the list is one asset's is a contradiction the pentester can see. Severity, class and state
// are cuts within that scope, so the count stays put as they are toggled -- it is what the list is
// read against, not a second readout of the list.
//
// The fixture's two assets carry different distributions on purpose, so the scoped count can never
// be mistaken for the engagement's by coincidence.
func TestFindingsHeaderRollupFollowsTheAssetAndNothingElse(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newAssetFilterFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	severityButton := `#findings-header-filters button[aria-label$="High"], ` +
		`#findings-header-filters button[aria-label$="Alta"]`

	var wholeEngagement, scoped, afterSeverityOn, afterClear *headerRollupState
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),

		// Unscoped first, as the oracle for what "the whole engagement" reads.
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.Poll(`(() => {
			const m = document.querySelector("#findings-header-filters .peart-rollup-metric-value");
			return !!m && m.textContent.trim() !== "";
		})()`, nil),
		chromedp.Evaluate(headerRollupStateExpr, &wholeEngagement),

		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID+"&asset="+fx.assetID),
		chromedp.WaitVisible(".peart-findings-asset-chip", chromedp.ByQuery),
		chromedp.Poll(`(() => {
			const m = document.querySelector("#findings-header-filters .peart-rollup-metric-value");
			return !!m && m.textContent.trim() === "2";
		})()`, nil),
		chromedp.Evaluate(headerRollupStateExpr, &scoped),

		// A cut within the scope: the number must not move -- read once the cut is in force, so that
		// is what it means.
		ClickWhenStill(severityButton),
		waitForSeverityFilterPressed(severityButton),
		chromedp.Evaluate(headerRollupStateExpr, &afterSeverityOn),

		// And removing the scope widens it back.
		ClickWhenStill(".peart-findings-asset-chip-clear"),
		chromedp.Poll(`(() => {
			const m = document.querySelector("#findings-header-filters .peart-rollup-metric-value");
			return !!m && m.textContent.trim() === "4";
		})()`, nil),
		chromedp.Evaluate(headerRollupStateExpr, &afterClear),
	); err != nil {
		var last *headerRollupState
		_ = browserrun.Run(ctx, chromedp.Evaluate(headerRollupStateExpr, &last))
		t.Fatalf("chromedp.Run: %v (header now: %+v)", err, last)
	}
	watcher.Assert(t)

	if wholeEngagement.Count != "4" {
		t.Fatalf("the unscoped header counts %q, want 4 -- the fixture's own four findings", wholeEngagement.Count)
	}
	if scoped.Count != "2" {
		t.Errorf("the scoped header counts %q, want 2: the asset replaces the scope, so the count is "+
			"that asset's", scoped.Count)
	}
	if scoped.Count == wholeEngagement.Count {
		t.Error("the scoped and unscoped counts are equal, so this fixture cannot tell one from the other")
	}
	// The bar follows too: the filtered asset is all high, the engagement also has a low.
	if len(scoped.Classes) != 1 || scoped.Classes[0] != "peart-sevbar-part--high" {
		t.Errorf("the scoped bar shows %v, want only the high segment", scoped.Classes)
	}
	if len(wholeEngagement.Classes) != 2 {
		t.Errorf("the unscoped bar shows %v, want both severities the engagement has", wholeEngagement.Classes)
	}

	if afterSeverityOn.Count != scoped.Count {
		t.Errorf("toggling a severity filter moved the count from %q to %q: severity is a cut within "+
			"the scope, and the count is what the list is read against", scoped.Count, afterSeverityOn.Count)
	}
	if len(afterSeverityOn.Classes) != len(scoped.Classes) {
		t.Errorf("toggling a severity filter changed the bar from %v to %v", scoped.Classes, afterSeverityOn.Classes)
	}

	if afterClear.Count != wholeEngagement.Count {
		t.Errorf("after removing the asset the header counts %q, want %q back", afterClear.Count, wholeEngagement.Count)
	}
}

// TestCockpitFindingsCounterLinksToTheSameNumber is the last piece: the cockpit's findings count
// leads to the findings list for that asset, and the two screens then show the same number.
//
// The equality is the point, not the href. A link to the right address that landed on a different
// count would mean the two rollups had drifted, which is precisely what scoping the findings header
// to its asset was for.
func TestCockpitFindingsCounterLinksToTheSameNumber(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	fx := newAssetFilterFixture(t, app)

	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, fx.engagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var href, cockpitCount, findingsCount string
	var headerIsLink bool
	if err := browserrun.Run(ctxB,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+fx.engagementID+"&asset="+fx.assetID),
		chromedp.WaitVisible(".peart-cockpit-head-rollup .peart-rollup-metric-link", chromedp.ByQuery),
		// The head renders before its own findings list has been read, so the link exists while the
		// count is still zero. Waited on the element's own loaded state rather than on the number, which
		// would be waiting for the answer this test is here to check.
		chromedp.Poll(`(() => {
			const cockpit = document.querySelector("peart-cockpit");
			return !!cockpit && cockpit._headFindings.length > 0;
		})()`, nil),
		chromedp.Evaluate(`(() => {
			const link = document.querySelector(".peart-cockpit-head-rollup .peart-rollup-metric-link");
			return link.getAttribute("href");
		})()`, &href),
		chromedp.Evaluate(`document.querySelector(".peart-cockpit-head-rollup .peart-rollup-metric-link")
			.textContent.trim()`, &cockpitCount),

		// Followed as a link, not navigated to by hand: what is asserted is where the anchor leads.
		ClickWhenStill(".peart-cockpit-head-rollup .peart-rollup-metric-link"),
		chromedp.WaitVisible(".peart-findings-asset-chip", chromedp.ByQuery),
		chromedp.Poll(`(() => {
			const m = document.querySelector("#findings-header-filters .peart-rollup-metric-value");
			return !!m && m.textContent.trim() !== "";
		})()`, nil),
		chromedp.Evaluate(`document.querySelector("#findings-header-filters .peart-rollup-metric-value")
			.textContent.trim()`, &findingsCount),
		// And the findings screen's own metric is a plain number: it would be linking to itself.
		chromedp.Evaluate(`!!document.querySelector("#findings-header-filters .peart-rollup-metric-link")`,
			&headerIsLink),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(href, "asset="+fx.assetID) || !strings.Contains(href, "engagement="+fx.engagementID) {
		t.Errorf("the counter links to %q, want this engagement and this asset", href)
	}
	if cockpitCount != "2" {
		t.Fatalf("the cockpit counts %q findings for this asset, want 2 -- without a known number there "+
			"is nothing for the other screen to match", cockpitCount)
	}
	if findingsCount != cockpitCount {
		t.Errorf("the cockpit says %q and the findings screen says %q: following the counter has to land "+
			"on the findings it counted", cockpitCount, findingsCount)
	}
	if headerIsLink {
		t.Error("the findings header's own metric is a link: on that screen it would point at itself, " +
			"which is why href is optional")
	}
}

// TestWaitForRowsGivesUpSayingWhatWasOnScreen is contract 2's own proof: when the list never becomes
// what the assertion is about, the assertion still gets the last set that was on screen, so it fails
// with its own sentence instead of the wait failing with "waiting for function failed" and naming
// nothing.
//
// The row asked for is one no fixture creates, so the wait is one the page can never satisfy -- the
// state an empty or wrongly filtered list would leave it in.
func TestWaitForRowsGivesUpSayingWhatWasOnScreen(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newAssetFilterFixture(t, app)

	withShortWaitHelperLimit(t, 2*time.Second)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	var rows []string
	began := time.Now()
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		waitForRows("2026-999-99", nil, &rows),
	); err != nil {
		t.Fatalf("chromedp.Run: %v -- the wait must return what it saw, never an error of its own", err)
	}
	took := time.Since(began)

	if len(rows) == 0 {
		t.Fatal("the wait gave up leaving nothing behind: the assertion after it would then report an " +
			"empty list, which is exactly the misreading this task exists to stop")
	}
	if !contains(rows, fx.onAsset) {
		t.Errorf("rows left behind = %v, want the rows that really were on screen, %s among them",
			rows, fx.onAsset)
	}
	if took >= BrowserTestTimeout {
		t.Errorf("gave up after %s, want inside its own limit rather than the test's %s", took, BrowserTestTimeout)
	}
}
