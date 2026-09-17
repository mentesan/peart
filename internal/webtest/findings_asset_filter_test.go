package webtest

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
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
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID+"&asset="+fx.assetID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		// The name arrives from its own request, so the chip is what settles last on this screen.
		chromedp.Poll(`(() => {
			const name = document.querySelector(".peart-findings-asset-chip-name");
			return !!name && name.textContent.trim() === "`+fx.assetName+`";
		})()`, nil),
		chromedp.Evaluate(visibleDisplayIDsExpr, &rows),
		chromedp.Evaluate(assetChipExpr, &chip),
		chromedp.Evaluate(`!!document.querySelector("peart-finding-create")`, &creating),
	); err != nil {
		var last []string
		_ = chromedp.Run(ctx, chromedp.Evaluate(visibleDisplayIDsExpr, &last))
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
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID+
			"&asset="+fx.assetID+"&test_case=whatever"),
		chromedp.WaitVisible("peart-finding-create", chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector("peart-finding-create")`, &creating),
		chromedp.Poll(`!!document.querySelector(".peart-findings-asset-chip")`, nil),
		chromedp.Evaluate(visibleDisplayIDsExpr, &rows),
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
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID+"&asset="+fx.assetID),
		chromedp.WaitVisible(".peart-findings-asset-chip", chromedp.ByQuery),
		chromedp.Evaluate(`window.history.length`, &historyBefore),
		ClickWhenStill(".peart-findings-asset-chip-clear"),
		chromedp.Poll(`!document.querySelector(".peart-findings-asset-chip")`, nil),
		// The other asset's finding appearing is what says the list actually widened, rather than the
		// chip merely having been taken off a list that stayed filtered.
		chromedp.Poll(`Array.from(document.querySelectorAll(".peart-findings-overview-row, .peart-findings-row"))
			.length >= 3`, nil),
		chromedp.Evaluate(visibleDisplayIDsExpr, &rows),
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
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID+"&asset="+fx.assetID),
		chromedp.WaitVisible(".peart-findings-asset-chip", chromedp.ByQuery),
		ClickWhenStill(severityButton),
		chromedp.Sleep(400*1000*1000),
		chromedp.Evaluate(visibleDisplayIDsExpr, &afterOn),
		ClickWhenStill(severityButton),
		chromedp.Sleep(400*1000*1000),
		chromedp.Evaluate(visibleDisplayIDsExpr, &afterOff),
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
