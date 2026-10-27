// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// headerRollupExpr reads the findings header's own rollup: the count, the severity segments, and the
// width each one actually ended up with. Resolved width, not the style attribute: a CSSOM write
// leaves a style attribute too, so the attribute cannot tell the two routes apart -- what can is that
// this product's CSP (style-src 'self', no unsafe-inline) drops a `style=` binding Lit put in the
// markup, leaving the segment at the stylesheet's own 0%, while a CSSOM write takes effect.
const headerRollupExpr = `(() => {
	const header = document.getElementById("findings-header-filters");
	if (!header) return null;
	const metric = header.querySelector(".peart-rollup-metric-value");
	const parts = Array.from(header.querySelectorAll(".peart-sevbar-part"));
	return {
		present: !!metric,
		count: metric ? metric.textContent.trim() : "",
		label: header.querySelector(".peart-rollup-metric-label")?.textContent.trim() ?? "",
		partCount: parts.length,
		classes: parts.map((el) => el.className.replace("peart-sevbar-part ", "")),
		widths: parts.map((el) => getComputedStyle(el).width),
		appliedCount: parts.filter((el) => el.dataset.progressApplied !== undefined).length,
		emptySentence: header.querySelector(".peart-sevbar-empty")?.textContent.trim() ?? "",
	};
})()`

// headerRollup is what headerRollupExpr returns.
type headerRollup struct {
	Present       bool     `json:"present"`
	Count         string   `json:"count"`
	Label         string   `json:"label"`
	PartCount     int      `json:"partCount"`
	Classes       []string `json:"classes"`
	Widths        []string `json:"widths"`
	AppliedCount  int      `json:"appliedCount"`
	EmptySentence string   `json:"emptySentence"`
}

// headerRollupMetricExpr is where the header's own count lives, named once so the wait below and the
// reads that follow it cannot drift to different elements.
const headerRollupMetricExpr = `(document.querySelector("#findings-header-filters` +
	` .peart-rollup-metric-value")?.textContent.trim() ?? "")`

// waitForHeaderRollupExpr waits until the header's own scan has landed, which is a request of its own
// and finishes after the first page of the list.
//
// Shaped for WaitFor ({done, seen}) rather than spending a deadline inside the page (task
// THE-WAIT-OUTLIVES-THE-LOAD-THE-GATE-MAKES). An in-page budget is a number this file chose against
// a machine nobody measured, and when it runs out the page returns its last reading as though it
// were the answer, so the caller reports a product failure that did not happen. The budget belongs
// to the package, waitHelperLimit, and on giving up WaitFor says what it wanted and what it saw.
const waitForHeaderRollupExpr = `(() => {
	const text = ` + headerRollupMetricExpr + `;
	return {
		done: text !== "",
		seen: {metric: text, rows: document.querySelectorAll(".peart-findings-overview-row").length},
	};
})()`

// newRollupFixture gives an engagement whose findings are a known severity spread, so the bar has
// more than one segment and the count is a number this test chose rather than one the demo seed
// happens to carry.
type rollupFixture struct {
	engagementID string
	assetID      string
	findingIDs   map[domain.Severity]string
}

func newRollupFixture(t *testing.T, app *App) rollupFixture {
	t.Helper()
	ctx := context.Background()

	engagement, err := app.Store.CreateEngagement(ctx, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento com contagem no cabeçalho",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	asset, err := app.Store.CreateAsset(ctx, engagement.ID, store.AssetInput{
		Name: "rollup.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}

	ids := map[domain.Severity]string{}
	// Two high and one low: a spread, and a count (3) no filter can reproduce by accident.
	for i, severity := range []domain.Severity{domain.SeverityHigh, domain.SeverityHigh, domain.SeverityLow} {
		finding, err := app.Store.CreateFinding(ctx, engagement.ID, store.FindingInput{
			AssetID: asset.ID, Title: "Achado " + string(rune('A'+i)), Severity: severity,
		}, &app.Demo.Admin.UserID)
		if err != nil {
			t.Fatalf("CreateFinding: %v", err)
		}
		ids[severity] = finding.ID
	}
	return rollupFixture{engagementID: engagement.ID, assetID: asset.ID, findingIDs: ids}
}

// TestFindingsHeaderShowsTheEngagementRollup is what this task adds: the findings screen says how
// many findings the engagement has and how they are spread, beside the state selector, in the same
// shape the cockpit head already uses -- and through the same code, so the two cannot drift.
func TestFindingsHeaderShowsTheEngagementRollup(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newRollupFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var rollup *headerRollup
	var paint []sevbarSegmentPaint
	var layout *rollupMetricLayout
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible("#findings-header-filters", chromedp.ByQuery),
		WaitFor("the header's own count to appear", waitForHeaderRollupExpr),
		chromedp.Evaluate(headerRollupExpr, &rollup),
		// The widths arrive through the CSSOM pass, so the bar is only fully on screen once the stamp
		// updated() leaves is there. Colour does not wait for that, but reading both from the same
		// settled moment is what keeps this from measuring a half-built header.
		chromedp.Poll(`document.getElementById("findings-header-filters")
			.querySelectorAll(".peart-sevbar-part[data-progress-applied]").length > 0`, nil),
		chromedp.Evaluate(sevbarPaintExpr, &paint),
		chromedp.Evaluate(rollupMetricLayoutExpr("#findings-header-filters"), &layout),
	); err != nil {
		t.Fatalf("chromedp.Run (open the findings screen): %v", err)
	}
	if rollup == nil || !rollup.Present {
		t.Fatal("no rollup in the findings header at all")
	}

	if rollup.Count != "3" {
		t.Errorf("the header counts %q findings, want 3 -- every finding of the engagement", rollup.Count)
	}
	if rollup.Label == "" {
		t.Error("the count carries no label")
	}
	// Two severities present, so two segments, in the order the counts are built.
	if rollup.PartCount != 2 {
		t.Fatalf("the bar has %d segments (%v), want two: two high findings and one low",
			rollup.PartCount, rollup.Classes)
	}
	wantClasses := []string{"peart-sevbar-part--high", "peart-sevbar-part--low"}
	for i, want := range wantClasses {
		if rollup.Classes[i] != want {
			t.Errorf("segment %d is %q, want %q", i, rollup.Classes[i], want)
		}
	}

	// Real widths, and by the only route the CSP allows.
	if rollup.AppliedCount != rollup.PartCount {
		t.Errorf("%d of %d segments carry an applied width: the bar is drawn at 0%% for the rest",
			rollup.AppliedCount, rollup.PartCount)
	}
	for i, width := range rollup.Widths {
		// Resolved to real pixels: a `style=` binding would have been dropped by the CSP and left the
		// segment at the stylesheet's own 0%, which is what this reads as "0px".
		if width == "" || strings.HasPrefix(width, "0px") {
			t.Errorf("segment %d resolves to width %q: its share never took effect, which is what a `style=` "+
				"binding looks like under this product's CSP", i, width)
		}
	}
	// The right class and the right width are not the bar being right. The fills were the one part
	// nothing here read, and they had been matching nothing since the rename that shared this bar with
	// the cockpit: both screens drew an empty outline and every assertion above still passed.
	assertSevbarSegmentsPainted(t, "findings header", paint)

	// One line, which is this screen's own reading of the same metric the cockpit stacks. There, three
	// metrics stand side by side and the stacking is what keeps them aligned; here there is one, and
	// two rows of header height buy nothing over "6 achados".
	//
	// Asserted as the boxes overlapping vertically rather than as identical tops: number and label are
	// different type sizes aligned on their shared baseline, so the smaller label's box legitimately
	// starts lower. Overlapping at all is what a stacked metric can never do.
	if layout == nil {
		t.Fatal("no metric in the findings header to measure")
	}
	if layout.LabelTop >= layout.ValueBottom {
		t.Errorf("the label's box starts at %.2f, at or below the number's bottom edge (%.2f): the metric is "+
			"still stacked, and this header has no second metric to stay aligned with",
			layout.LabelTop, layout.ValueBottom)
	}
	if layout.LabelLeft < layout.ValueRight {
		t.Errorf("the label starts at x=%.2f, not clear of the number's right edge (%.2f): on one line the "+
			"label follows the number, it does not sit under or over it", layout.LabelLeft, layout.ValueRight)
	}
	// Lowercase rather than none: the catalogue string is sentence-cased for the places that use it as
	// a heading, and beside a number it has to read as a sentence. Solved in presentation because the
	// alternative is a second catalogue key saying the same word in another case, in every locale.
	if layout.Transform != "lowercase" {
		t.Errorf("the label is cased by text-transform: %s, want lowercase -- after the number it reads as a "+
			"sentence, not as a small-caps column heading (%q)", layout.Transform, layout.LabelText)
	}
	if layout.Spacing != "normal" {
		t.Errorf("the label carries letter-spacing %s, want normal: that tracking belongs to the small-caps "+
			"label the cockpit keeps, and reads as gaps between letters here", layout.Spacing)
	}
	watcher.Assert(t)
}

// TestFindingsHeaderRollupIgnoresTheFilters is the scope decision made explicit: the number is
// context about the engagement, not a readout of the current filter. Filtering by one severity in
// particular would leave a bar of one solid colour, which says nothing at all.
func TestFindingsHeaderRollupIgnoresTheFilters(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newRollupFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var before, after headerRollup
	var lowClicked int
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible("#findings-header-filters", chromedp.ByQuery),
		WaitFor("the header's own count to appear", waitForHeaderRollupExpr),
		chromedp.Evaluate(headerRollupExpr, &before),
		// The list loads separately from the header, and nothing above waits for it: the header's
		// own count lands first, from its own request, and the rows arrive after. Clicking a filter
		// while the unfiltered load is still in flight is therefore something this test could do by
		// accident, and that is a race between two loads rather than the thing it means to measure.
		//
		// This wait went in as a measurement, and the measurement closed against it (task
		// THE-FILTER-SURVIVES-THE-LOAD-IN-FLIGHT, step 1 then step 2). With the generation guard
		// removed from findings-list.js, this test passes and only TestTheFilterSurvivesAListLoadInFlight
		// fails. So the wait closes the window rather than exposing what is behind it, and this test
		// no longer detects the defect that revealed it. The guard is proved over there, by a test
		// that holds the list read open at the network layer instead of hoping to catch it in flight.
		//
		// Removing this wait would not give that coverage back. It would give back a test whose
		// outcome depends on which of two loads lands first, which is what it was.
		WaitFor("the three unfiltered findings on screen before any filter is applied", `(() => {
			const rows = document.querySelectorAll(".peart-findings-overview-row").length;
			return {done: rows === 3, seen: {rows: rows, metric: `+headerRollupMetricExpr+`}};
		})()`),
		// Filter down to Low alone: one of the three findings, and one severity.
		// With no severity chosen every severity shows, and clicking one narrows to it -- so one click
		// on Low is the whole filter, not four clicks turning the others off.
		//
		// The click and the wait are two steps on purpose. low.click() dispatches on the element, so
		// it cannot land anywhere else and needs no settling; how long the filtered list takes to come
		// back is contention-dependent, and that is the package's wait to own and not a number spent
		// inside the page. The five-second budget that used to live here returned its last reading as
		// though it were the answer, which made the gate report "the filter never took effect" on
		// runs where the filter had taken effect, just not within five seconds of the load the gate
		// itself creates (task THE-WAIT-OUTLIVES-THE-LOAD-THE-GATE-MAKES).
		chromedp.Evaluate(`(() => {
			const buttons = Array.from(document.querySelectorAll("#findings-header-filters button"));
			const low = buttons.find(
				(button) => button.querySelector("peart-severity-badge")?.getAttribute("severity") === "low");
			if (!low) return -1;
			low.click();
			return 1;
		})()`, &lowClicked),
		WaitFor("the list to narrow to the one low finding", `(() => {
			const rows = document.querySelectorAll(".peart-findings-overview-row").length;
			const lowOnScreen = Array.from(
				document.querySelectorAll("#findings-header-filters button"),
			).some((button) => button.querySelector("peart-severity-badge")?.getAttribute("severity") === "low");
			return {done: rows === 1, seen: {rows: rows, lowButtonOnScreen: lowOnScreen}};
		})()`),
		chromedp.Evaluate(headerRollupExpr, &after),
	); err != nil {
		t.Fatalf("chromedp.Run (filter down to one severity): %v", err)
	}
	if lowClicked != 1 {
		t.Fatal("no Low button in the findings header to filter with: the filter this test depends on is " +
			"not on the screen at all")
	}

	if after.Count != before.Count {
		t.Errorf("the header count went from %q to %q when a filter was applied: it counts the engagement, "+
			"not the current filter", before.Count, after.Count)
	}
	if after.PartCount != before.PartCount || strings.Join(after.Classes, ",") != strings.Join(before.Classes, ",") {
		t.Errorf("the severity bar went from %v to %v under a severity filter: filtered to one severity it "+
			"would be one solid block, which is exactly what it must not become",
			before.Classes, after.Classes)
	}

	// Applying a filter alone never re-scans, so a scan that wrongly carried the filters would go
	// unnoticed above: the header would simply still be showing the unfiltered numbers it loaded with.
	// Creating a finding while the filter is on is what makes the scan run again, and that is where a
	// filtered scan would show itself -- as a count of the filtered subset instead of the engagement.
	var afterCreate string
	if err := browserrun.Run(ctx,
		OpenFindingCreate(),
		chromedp.WaitVisible(`peart-finding-create input[name="title"]`, chromedp.ByQuery),
		chromedp.SendKeys(`peart-finding-create input[name="title"]`, "Criado com filtro ativo", chromedp.ByQuery),
		PickSeverity("peart-finding-create", "critical"),
		SubmitFinding(),
		// Waits for the header to stop reading what it read before the create, then reports whatever
		// it settled on. Not "waits for 4": the assertion below compares it against what the server
		// actually holds, so a flake in the creation itself is reported as a flake in the creation
		// rather than blamed on the header. The wait is the package's, for the reason written above
		// the filter click.
		WaitFor("the header to rescan after a finding was created under the filter", `(() => {
			const text = `+headerRollupMetricExpr+`;
			return {done: text !== "" && text !== "3", seen: {metric: text}};
		})()`),
		chromedp.Evaluate(headerRollupMetricExpr, &afterCreate),
	); err != nil {
		t.Fatalf("chromedp.Run (create a finding while filtered): %v", err)
	}

	stored, err := app.Store.ListFindings(context.Background(), fx.engagementID, store.FindingFilter{}, "", "", 100)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(stored) < 4 {
		t.Fatalf("the engagement holds %d findings after one was created, want at least 4", len(stored))
	}
	if afterCreate != strconv.Itoa(len(stored)) {
		t.Errorf("with a Low filter on, the header rescanned to %q while the engagement holds %d findings: "+
			"the scan behind the count must not carry the screen's filters", afterCreate, len(stored))
	}
	watcher.Assert(t)
}

// TestFindingsHeaderCountsAFindingOnceAcrossTechniques is the trap _loadHeaderRollup's own doc
// comment names: the execution rollup's by_severity buckets are per technique, so a finding linked to
// two techniques sits in two of them, and a count summed from there is a number nobody can reconcile
// with the list right beside it. Counting the findings themselves is what keeps it reconcilable.
func TestFindingsHeaderCountsAFindingOnceAcrossTechniques(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newRollupFixture(t, app)
	ctx := context.Background()

	if _, _, err := store.ImportBundledExecutionPlane(ctx, app.Store); err != nil {
		t.Fatalf("ImportBundledExecutionPlane: %v", err)
	}
	methodology, err := app.Store.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	var stepID string
	var techniqueIDs []string
	for _, step := range methodology.Steps {
		if len(step.Techniques) >= 2 {
			stepID = step.ID
			techniqueIDs = []string{step.Techniques[0].TechniqueID, step.Techniques[1].TechniqueID}
			break
		}
	}
	if len(techniqueIDs) != 2 {
		t.Fatal("no step with two techniques in the bundled methodology")
	}
	// One of the fixture's own findings, linked to two techniques: one finding, two rollup buckets.
	linked := fx.findingIDs[domain.SeverityLow]
	for _, techniqueID := range techniqueIDs {
		if _, err := app.Store.LinkTechnique(ctx, linked, techniqueID, stepID); err != nil {
			t.Fatalf("LinkTechnique: %v", err)
		}
	}

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	var rollup *headerRollup
	if err := browserrun.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible("#findings-header-filters", chromedp.ByQuery),
		WaitFor("the header's own count to appear", waitForHeaderRollupExpr),
		chromedp.Evaluate(headerRollupExpr, &rollup),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if rollup == nil {
		t.Fatal("no rollup in the header")
	}
	if rollup.Count != "3" {
		t.Errorf("the header counts %q findings, want 3: the one linked to two techniques must be counted "+
			"once, not once per technique", rollup.Count)
	}
	// And the bar agrees: still two segments, not a low counted twice.
	if rollup.PartCount != 2 {
		t.Errorf("the bar has %d segments (%v), want two", rollup.PartCount, rollup.Classes)
	}
	watcher.Assert(t)
}

// TestFindingsHeaderRollupFollowsTheSetChanging is the other half of "stable context": stable
// against filters, not against reality. Creating a finding has to move the number without the page
// reloading.
func TestFindingsHeaderRollupFollowsTheSetChanging(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newRollupFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var landed, afterCreate string
	var navigations int
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible("#findings-header-filters", chromedp.ByQuery),
		WaitFor("the header's own count to appear", waitForHeaderRollupExpr),
		chromedp.Evaluate(headerRollupMetricExpr, &landed),
		// A marker on the window: if the page reloads, it is gone, and "updated without reloading"
		// stops being a claim this test is making on faith.
		chromedp.Evaluate(`(() => { window.__rollupPageMarker = 1; return 1; })()`, &navigations),
		OpenFindingCreate(),
		chromedp.WaitVisible(`peart-finding-create input[name="title"]`, chromedp.ByQuery),
		chromedp.SendKeys(`peart-finding-create input[name="title"]`, "Quarto achado", chromedp.ByQuery),
		// The package's own helpers: a severity is required, and the real submit is not the first
		// button[type=submit] on the page -- see SubmitFinding's own doc comment for that history.
		PickSeverity("peart-finding-create", "medium"),
		SubmitFinding(),
		// Waits for the header to stop reading what it read before the create, then reads whatever it
		// settled on. Not "waits for 4": the assertion below compares it against what the server
		// actually holds, so the double submit this form is known to produce is reported as the count
		// it really is rather than as a header that overcounted.
		WaitFor("the header to stop reading the count it had before the create", `(() => {
			const metric = document.querySelector("#findings-header-filters .peart-rollup-metric-value")
				?.textContent.trim() ?? "";
			return {done: metric !== "3", seen: {metric: metric}};
		})()`),
		chromedp.Evaluate(`document.querySelector("#findings-header-filters .peart-rollup-metric-value")
			?.textContent.trim() ?? ""`, &afterCreate),
		chromedp.Evaluate(`window.__rollupPageMarker ?? 0`, &navigations),
	); err != nil {
		t.Fatalf("chromedp.Run (create a finding and watch the header): %v", err)
	}
	if landed != "3" {
		t.Fatalf("the header started at %q, want 3", landed)
	}

	stored, err := app.Store.ListFindings(context.Background(), fx.engagementID, store.FindingFilter{}, "", "", 100)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	// Compared against what the server holds rather than against a hardcoded 4. The creation form
	// intermittently submits twice -- measured: two POST /findings in two of six runs, leaving two
	// findings with the same title -- which is a defect of its own and not of this header. Asserting
	// a literal here would make this test fail for that bug instead of for the one thing it is about:
	// that the header follows the set it is counting.
	if len(stored) < 4 {
		t.Fatalf("the engagement holds %d findings after one was created through the form, want at least 4: "+
			"the creation this test depends on never landed", len(stored))
	}
	if afterCreate != strconv.Itoa(len(stored)) {
		t.Errorf("the header reads %q while the engagement holds %d findings: creating has to revalidate the "+
			"count, and it has to land on the real one", afterCreate, len(stored))
	}
	if navigations != 1 {
		t.Error("the page reloaded during the creation; the count has to follow the set without one")
	}
	watcher.Assert(t)
}

// sevbarPaintExpr reads, for every severity segment on the page, the fill it actually ended up with
// and the fill its own severity token resolves to on that same page. Shared with cockpit_test.go:
// both screens render this bar through severity-rollup.js, and the rules that colour it are one set.
//
// The token is resolved through a probe element rather than compared against a hexadecimal literal.
// A literal would pin the test to today's palette, so the next deliberate adjustment would show up as
// a failure with nothing actually lost; and it would be wrong in one of the two themes anyway, since
// var(--color-severity-*) is what the stylesheet names, not a colour. Reading the probe's computed
// backgroundColor also normalises both sides into the same rgb() spelling, which is the only way the
// comparison means anything.
const sevbarPaintExpr = `(() => {
	const probe = document.createElement("span");
	document.body.appendChild(probe);
	const resolve = (severity) => {
		probe.style.setProperty("background-color", "var(--color-severity-" + severity + ")");
		return getComputedStyle(probe).backgroundColor;
	};
	const parts = Array.from(document.querySelectorAll(".peart-sevbar-part")).map((el) => {
		const severity = (el.className.match(/peart-sevbar-part--([a-z]+)/) || [])[1] || "";
		return {
			severity: severity,
			background: getComputedStyle(el).backgroundColor,
			token: severity ? resolve(severity) : "",
		};
	});
	probe.remove();
	return parts;
})()`

// sevbarSegmentPaint is one segment as sevbarPaintExpr reports it.
type sevbarSegmentPaint struct {
	Severity   string `json:"severity"`
	Background string `json:"background"`
	Token      string `json:"token"`
}

// assertSevbarSegmentsPainted is the check neither screen's own test was making: the segments carried
// the right classes and the right widths, so a rename that left the colour rules behind under their
// old names passed both suites while the bar rendered as an empty outline.
func assertSevbarSegmentsPainted(t *testing.T, screen string, parts []sevbarSegmentPaint) {
	t.Helper()
	if len(parts) == 0 {
		t.Fatalf("no severity segments on the %s at all: nothing to say about their colour", screen)
	}
	for i, part := range parts {
		if part.Severity == "" {
			t.Errorf("segment %d on the %s carries no severity modifier class", i, screen)
			continue
		}
		if part.Background == "rgba(0, 0, 0, 0)" || part.Background == "transparent" {
			t.Errorf("the %s segment on the %s has no fill at all (%s): the bar renders as an empty outline",
				part.Severity, screen, part.Background)
			continue
		}
		if part.Background != part.Token {
			t.Errorf("the %s segment on the %s is filled %s, want %s -- what --color-severity-%s resolves to "+
				"on this same page", part.Severity, screen, part.Background, part.Token, part.Severity)
		}
	}
}

// rollupMetricLayoutExpr measures one metric's number against its own label: where each box sits,
// and how the label is being cased. Shared with cockpit_test.go, because the two screens have to
// prove opposite things about the same markup -- one line here, stacked there.
func rollupMetricLayoutExpr(scope string) string {
	return `(() => {
		const metric = document.querySelector("` + scope + ` .peart-rollup-metric");
		if (!metric) return null;
		const value = metric.querySelector(".peart-rollup-metric-value");
		const label = metric.querySelector(".peart-rollup-metric-label");
		if (!value || !label) return null;
		const v = value.getBoundingClientRect();
		const l = label.getBoundingClientRect();
		const style = getComputedStyle(label);
		return {
			valueTop: v.top, valueBottom: v.bottom, valueRight: v.right, valueLeft: v.left,
			labelTop: l.top, labelBottom: l.bottom, labelLeft: l.left,
			labelText: label.textContent.trim(),
			textTransform: style.textTransform,
			letterSpacing: style.letterSpacing,
		};
	})()`
}

// rollupMetricLayout is what rollupMetricLayoutExpr returns.
type rollupMetricLayout struct {
	ValueTop    float64 `json:"valueTop"`
	ValueBottom float64 `json:"valueBottom"`
	ValueRight  float64 `json:"valueRight"`
	ValueLeft   float64 `json:"valueLeft"`
	LabelTop    float64 `json:"labelTop"`
	LabelBottom float64 `json:"labelBottom"`
	LabelLeft   float64 `json:"labelLeft"`
	LabelText   string  `json:"labelText"`
	Transform   string  `json:"textTransform"`
	Spacing     string  `json:"letterSpacing"`
}
