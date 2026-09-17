package webtest

import (
	"context"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// mappingChipCodesExpr reads the codes the Mappings card is showing. The card is found through the
// curation form it alone renders, rather than by position among the rail's cards: every rail card
// carries the same .peart-card.peart-finding-rail-card, so an index would silently start reading a
// different card the day one is added.
const mappingChipCodesExpr = `(() => {
	const card = document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
	if (!card) return null;
	return Array.from(card.querySelectorAll(".peart-finding-mapping-chip b"))
		// The excluded footer draws chips of the same class inside this same card (task
		// MAPPING-EXCLUSION). They are deliberately not part of what the finding is classified as, so
		// counting them here would make "excluded" indistinguishable from "still listed".
		.filter((b) => !b.closest(".peart-finding-mapping-excluded"))
		.map((b) => b.textContent.trim());
})()`

// mappingCardEmptyExpr answers whether that same card is showing its own "no mappings" sentence.
// Asked separately from the chip count because zero chips is also what a card that has not rendered
// yet reports, and this test has to tell "empty" from "not there".
const mappingCardEmptyExpr = `(() => {
	const card = document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
	if (!card) return null;
	return {
		present: true,
		empty: !!card.querySelector(".peart-card-empty"),
		chips: card.querySelectorAll(".peart-finding-mapping-chip").length,
	};
})()`

type mappingCardState struct {
	Present bool `json:"present"`
	Empty   bool `json:"empty"`
	Chips   int  `json:"chips"`
}

// mappingFixture is an engagement whose findings differ in exactly the way this defect hid behind:
// two findings on two different techniques, plus one on no technique at all.
type mappingFixture struct {
	engagementID string
	onA, onB     string // findings, each created from one technique
	onNone       string // a finding with no technique linked
	onBoth       string // a finding linking both techniques, for the unlink case
	techniqueA   string
	techniqueB   string
}

func newMappingFixture(t *testing.T, app *App) mappingFixture {
	t.Helper()
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	asset, err := app.Store.CreateAsset(ctx, app.Demo.EngagementID, store.AssetInput{
		Name: "mappings.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}

	// Two techniques whose mapping sets are not the same, checked rather than assumed: two techniques
	// that happen to carry identical codes could not tell a correct projection from the union of both,
	// which is the entire question here.
	techniqueA, techniqueB := f.techniqueIDs[0], ""
	codesOf := func(id string) []string {
		detail, err := app.Store.GetTechnique(ctx, id, "en")
		if err != nil {
			t.Fatalf("GetTechnique %s: %v", id, err)
		}
		var codes []string
		for _, m := range detail.Mappings {
			codes = append(codes, m.Framework+" "+m.Code)
		}
		sort.Strings(codes)
		return codes
	}
	for _, candidate := range f.techniqueIDs[1:] {
		if strings.Join(codesOf(candidate), ",") != strings.Join(codesOf(techniqueA), ",") {
			techniqueB = candidate
			break
		}
	}
	if techniqueB == "" {
		t.Fatalf("no two techniques in step %s carry different mappings; this fixture cannot tell a "+
			"finding's own mappings from the union of every finding visited", f.stepID)
	}

	create := func(title, techniqueID string) string {
		id, err := app.Store.CreateFindingFromTechnique(
			ctx, app.Demo.EngagementID, asset.ID, f.stepID, techniqueID,
			store.FindingInput{AssetID: asset.ID, Title: title, Severity: domain.SeverityHigh},
			&app.Demo.Admin.UserID,
		)
		if err != nil {
			t.Fatalf("CreateFindingFromTechnique(%s): %v", title, err)
		}
		return id
	}
	fx := mappingFixture{
		engagementID: app.Demo.EngagementID,
		onA:          create("Achado da tecnica A", techniqueA),
		onB:          create("Achado da tecnica B", techniqueB),
		onBoth:       create("Achado das duas tecnicas", techniqueA),
		techniqueA:   techniqueA,
		techniqueB:   techniqueB,
	}
	if _, err := app.Store.LinkTechnique(ctx, fx.onBoth, techniqueB, f.stepID); err != nil {
		t.Fatalf("LinkTechnique: %v", err)
	}
	plain, err := app.Store.CreateFinding(ctx, app.Demo.EngagementID, store.FindingInput{
		AssetID: asset.ID, Title: "Achado sem tecnica", Severity: domain.SeverityLow,
	}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	fx.onNone = plain.ID
	return fx
}

// openFindingForEditing selects a finding's row on the findings screen and puts it in edit mode,
// which is where the rail -- and so the Mappings card -- is rendered.
func openFindingForEditing(t *testing.T, app *App, findingID string) chromedp.Tasks {
	t.Helper()
	editorOn := `(() => {
		const editor = document.querySelector("peart-finding-editor");
		return !!editor && editor.findingId === "` + findingID + `" && editor.finding?.id === "` + findingID + `" &&
			editor._status === "ready"`
	return chromedp.Tasks{
		clickFindingRow(t, app, findingID),
		// Leaving a finding that is being edited is not immediate: the host awaits stopEditing() -- a
		// lock release and a re-read of that finding -- before it changes the selection, and for all
		// that time the finding being left sits in its read-only view with its own Editar button. A
		// click there re-opened the old finding for editing, its form satisfied the wait below, and the
		// card read afterwards was the old finding's. Measured under -race, where those two requests
		// are slow enough for the click to land between them. So the editor has to be on the new
		// finding, loaded and not editing, before the button is looked for.
		chromedp.Poll(editorOn+` && !editor.isEditing; })()`, nil),
		// Clicked still, because entering edit mode moves everything below it.
		ClickWhenStill(".peart-finding-edit"),
		// The Techniques card and the rail exist in the read-only view too, so waiting for either
		// unscoped would be satisfied in the layout being left; .peart-finding-form exists only while
		// editing, and it has to be this finding that is.
		chromedp.Poll(editorOn+` && editor.isEditing &&
			!!document.querySelector(".peart-finding-form .peart-finding-mapping-form"); })()`, nil),
	}
}

// sortedCodes is the comparison this file makes everywhere: the set of codes on screen, never how
// many there are. Two techniques can easily carry the same number of mappings, and a count would
// have been satisfied by the wrong finding's chips throughout the life of this defect.
func sortedCodes(codes []string) []string {
	out := append([]string(nil), codes...)
	sort.Strings(out)
	return out
}

func sameCodes(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// waitChipCodes reads the Mappings card until its chips are exactly want, and returns what they were
// when it gave up waiting. It is what the tests here wait on after a write, instead of the footer or
// another component's own count: those change one request earlier, so an assertion timed by them
// reads the card as it was before the write landed, and passes or fails with the machine's load
// (task MAPPINGS-CARD-WRITE-LANDS-AT-ONCE; the rule is in docs/browser-test-conventions.md).
func waitChipCodes(want []string, got *[]string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(10 * time.Second)
		for {
			var shown []string
			if err := chromedp.Evaluate(mappingChipCodesExpr, &shown).Do(ctx); err != nil {
				return err
			}
			*got = shown
			if sameCodes(sortedCodes(shown), sortedCodes(want)) || time.Now().After(deadline) {
				return nil
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
}

// TestFindingMappingsShowOnlyTheOpenFindingsOwnTechniques is the reported defect: the Mappings card
// accumulated every finding visited since the page loaded. A finding covering one technique was
// showing 22 chips, from techniques belonging to other rows of the list.
//
// The findings screen reuses one <peart-finding-editor> across selections, and the card's own
// projection flattened a cache keyed by technique id -- a cache that is legitimately shared, since a
// technique's mappings are a fact about the technique, not about any finding. What was wrong was
// reading all of it instead of the part this finding's links name.
//
// What the second finding should show is read from the product itself, on a page where it cannot be
// wrong: opened first, with nothing visited before it. That is Fabio's own manual reproduction, and
// it avoids restating the card's normalisation rules (CWE codes pass through, others gain their
// framework prefix) in a test that would then have to be kept in step with them forever.
func TestFindingMappingsShowOnlyTheOpenFindingsOwnTechniques(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	requests := watchClassificationRequests(ctx)
	// Each reading waits for that finding's own answer, counted across the whole run: the card is
	// emptied on every switch, so reading as soon as edit mode opens would read the empty card the
	// switch draws rather than the finding's classification.
	answered := func(findingID string, times int) chromedp.Tasks {
		return chromedp.Tasks{requests.waitGetsFinished("/findings/"+findingID+"/mappings", times), nextPaint()}
	}

	var wantForB, wantForA, gotForA, gotForB []string
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),

		// Uncontaminated readings: one finding per page load, nothing visited before it.
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onB),
		answered(fx.onB, 1),
		chromedp.Evaluate(mappingChipCodesExpr, &wantForB),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onA),
		answered(fx.onA, 1),
		chromedp.Evaluate(mappingChipCodesExpr, &wantForA),

		// And now the gesture that produced the report: two findings in one page, no reload between.
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onA),
		answered(fx.onA, 2),
		chromedp.Evaluate(mappingChipCodesExpr, &gotForA),
		openFindingForEditing(t, app, fx.onB),
		answered(fx.onB, 2),
		chromedp.Evaluate(mappingChipCodesExpr, &gotForB),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if len(wantForB) == 0 {
		t.Fatal("the second finding's own technique contributes no chips at all: this fixture cannot " +
			"tell a correct card from an empty one")
	}
	if sameCodes(sortedCodes(wantForA), sortedCodes(wantForB)) {
		t.Fatalf("both findings show the same codes (%v): this fixture cannot tell a finding's own "+
			"mappings from the union of every finding visited", sortedCodes(wantForA))
	}
	if got, want := sortedCodes(gotForA), sortedCodes(wantForA); !sameCodes(got, want) {
		t.Errorf("first finding opened shows %v, want %v", got, want)
	}
	if got, want := sortedCodes(gotForB), sortedCodes(wantForB); !sameCodes(got, want) {
		t.Errorf("after switching findings without a reload the card shows %v, want exactly %v -- the "+
			"previous finding's techniques are not this finding's mappings", got, want)
	}
}

// TestFindingMappingsCardIsEmptyForAFindingWithNoTechnique is the check Fabio made by hand, and the
// cheapest proof of the same defect: a finding that covers nothing has no inherited mappings, so the
// card has to say so no matter what was open before it.
func TestFindingMappingsCardIsEmptyForAFindingWithNoTechnique(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	requests := watchClassificationRequests(ctx)

	var afterTechniqueFinding []string
	var card *mappingCardState
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onA),
		requests.waitGetsFinished("/findings/"+fx.onA+"/mappings", 1),
		nextPaint(),
		chromedp.Evaluate(mappingChipCodesExpr, &afterTechniqueFinding),
		openFindingForEditing(t, app, fx.onNone),
		// The form being on screen says edit mode opened, not that this finding's classification
		// arrived, and an empty card is also what the switch itself draws before it does. Its own
		// answer is what this assertion is about, so the answer is what is waited for.
		requests.waitGetsFinished("/findings/"+fx.onNone+"/mappings", 1),
		nextPaint(),
		chromedp.Evaluate(mappingCardEmptyExpr, &card),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if len(afterTechniqueFinding) == 0 {
		t.Fatal("the finding opened first showed no chips: nothing would have been left over to leak")
	}
	if card == nil || !card.Present {
		t.Fatal("no Mappings card on the finding with no technique")
	}
	if card.Chips != 0 {
		t.Errorf("a finding covering no technique shows %d mapping chips, want none -- they belong to "+
			"the finding opened before it (%v)", card.Chips, sortedCodes(afterTechniqueFinding))
	}
	if !card.Empty {
		t.Error("the Mappings card is not showing its own empty sentence for a finding that has no mappings")
	}
}

// TestFindingMappingsDropWhenATechniqueIsUnlinked is why the cache is kept and the projection fixed,
// rather than the cache emptied on every finding change: emptying it would leave this case stale
// until the next page load, because nothing reloads a technique's own mappings when a link goes away.
func TestFindingMappingsDropWhenATechniqueIsUnlinked(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var wantForA, withBoth, afterUnlink []string
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onA),
		chromedp.Evaluate(mappingChipCodesExpr, &wantForA),

		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onBoth),
		chromedp.Evaluate(mappingChipCodesExpr, &withBoth),
		// The second chip is the second technique linked; removing it leaves the finding on technique A
		// alone, with no reload anywhere.
		ClickWhenStill(".peart-finding-form .peart-finding-tchip:nth-of-type(2) .peart-finding-tchip-remove"),
		chromedp.Poll(`document.querySelectorAll(".peart-finding-form .peart-finding-tchip").length === 1`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	// The chip count of the techniques card is another component's own state, and it drops a request
	// before this card is re-read: waiting on it and then reading the mappings reads them as they were
	// before the unlink landed. What this asserts is what it waits for.
	if err := chromedp.Run(ctx, waitChipCodes(wantForA, &afterUnlink)); err != nil {
		t.Fatalf("chromedp.Run (wait for the card to catch up): %v", err)
	}
	watcher.Assert(t)

	if len(withBoth) <= len(wantForA) {
		t.Fatalf("the two-technique finding shows %v and the one-technique finding %v: the second "+
			"technique adds nothing, so unlinking it could not be seen", sortedCodes(withBoth), sortedCodes(wantForA))
	}
	if got, want := sortedCodes(afterUnlink), sortedCodes(wantForA); !sameCodes(got, want) {
		t.Errorf("after unlinking the second technique the card shows %v, want exactly %v -- an unlinked "+
			"technique's mappings have to go with it, without a reload", got, want)
	}
}

// countMappingReads counts the requests that fetch a finding's classification, and separately the
// catalogue reads the card used to make one per linked technique. Both, because the point is not
// only that the new route is called once -- it is that assembling the card no longer walks the
// catalogue at all.
func countMappingReads(ctx context.Context) (unionReads, techniqueReads func() int) {
	var mu sync.Mutex
	union, techniques := 0, 0
	chromedp.ListenTarget(ctx, func(ev any) {
		sent, ok := ev.(*network.EventRequestWillBeSent)
		if !ok || sent.Request.Method != "GET" {
			return
		}
		path := sent.Request.URL
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(path, "/mappings"):
			union++
		case strings.Contains(path, "/techniques/"):
			techniques++
		}
	})
	return func() int { mu.Lock(); defer mu.Unlock(); return union },
		func() int { mu.Lock(); defer mu.Unlock(); return techniques }
}

// TestFindingMappingsCardCostsOneRequest is a budget, asserted rather than assumed. Opening a
// finding covering two techniques used to cost three reads for this one card -- one per technique,
// plus the assembling this side did with them -- and that per-technique shape is what let a cache
// keyed by technique leak one finding's chips into another. One request now answers the whole card,
// and no catalogue read is part of drawing it.
func TestFindingMappingsCardCostsOneRequest(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	unionReads, techniqueReads := countMappingReads(ctx)

	var codes []string
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onBoth),
		// Settled before counting: the chips are the card's own last word, so their arrival is what
		// says every request this card makes has been made.
		chromedp.Poll(`(() => {
			const card = document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
			return !!card && card.querySelectorAll(
				".peart-finding-mapping-chips:not(.peart-finding-mapping-excluded *) .peart-finding-mapping-chip",
			).length > 0;
		})()`, nil),
		chromedp.Evaluate(mappingChipCodesExpr, &codes),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if len(codes) == 0 {
		t.Fatal("the card drew no chips: a budget over a card that rendered nothing proves nothing")
	}
	if got := unionReads(); got != 1 {
		t.Errorf("opening a finding covering two techniques made %d reads of its classification, want 1: "+
			"the server answers the union, and the card asks once", got)
	}
	if got := techniqueReads(); got != 0 {
		t.Errorf("drawing the card made %d catalogue reads, want 0: assembling the union here, technique "+
			"by technique, is exactly what this route replaced", got)
	}
}

// excludedRowExpr reads the card's own "N excluded" footer: whether it is there, whether it is open,
// and which codes it holds.
const excludedRowExpr = `(() => {
	const card = document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
	const row = card?.querySelector(".peart-finding-mapping-excluded");
	if (!row) return { present: false, open: false, summary: "", codes: [] };
	return {
		present: true,
		open: row.open,
		summary: row.querySelector("summary")?.textContent.trim() ?? "",
		codes: Array.from(row.querySelectorAll(".peart-finding-mapping-chip b")).map((b) => b.textContent.trim()),
	};
})()`

type excludedRow struct {
	Present bool     `json:"present"`
	Open    bool     `json:"open"`
	Summary string   `json:"summary"`
	Codes   []string `json:"codes"`
}

// TestFindingMappingExcludeAndRestoreOverBrowser is the screen half of task MAPPING-EXCLUSION: an
// inherited code that does not describe the finding leaves the list, stays visible and reversible in
// the card's own footer, and survives a reload -- in both directions.
//
// The invisible half is what this guards hardest. An exclusion changes what the client's report will
// say; a change to the deliverable that shows up nowhere is the defect this product has already paid
// for more than once, so "gone from the list" and "present in the footer" are asserted together,
// never one without the other.
func TestFindingMappingExcludeAndRestoreOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	open := chromedp.Tasks{
		chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onA),
	}

	var before, afterExclude, afterReload, afterRestore, afterRestoreReload []string
	var row, rowAfterReload excludedRow
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		open,
		chromedp.Poll(`(() => {
			const card = document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
			return !!card && card.querySelectorAll(
				".peart-finding-mapping-chips:not(.peart-finding-mapping-excluded *) .peart-finding-mapping-chip",
			).length > 0;
		})()`, nil),
		chromedp.Evaluate(mappingChipCodesExpr, &before),
	); err != nil {
		t.Fatalf("chromedp.Run (open the finding): %v", err)
	}

	if len(before) < 2 {
		t.Fatalf("the finding shows %v: this test needs more than one inherited code, so that excluding "+
			"one leaves something behind to tell an exclusion from an empty card", before)
	}
	// Known here and not inside the run, which is why the run is split: what every wait below waits for
	// is this list, the one the assertions read.
	excludedCode := before[0]
	wantWithout := sortedCodes(before[1:])

	if err := chromedp.Run(ctx,
		// Exclude the first inherited chip. Clicked, not driven through the API: the affordance being
		// reachable on the chip is half of what this test is about.
		ClickWhenStill(".peart-finding-form .peart-finding-mapping-chip .peart-finding-mapping-exclude"),
		waitChipCodes(wantWithout, &afterExclude),
		chromedp.Evaluate(excludedRowExpr, &row),

		// It is the finding's own state, not this page's: a reload has to find it still excluded.
		open,
		waitChipCodes(wantWithout, &afterReload),
		chromedp.Evaluate(excludedRowExpr, &rowAfterReload),

		// And back: opening the footer and restoring puts the code in the list again.
		chromedp.Evaluate(`document.querySelector(".peart-finding-mapping-excluded").open = true`, nil),
		ClickWhenStill(".peart-finding-mapping-excluded .peart-finding-mapping-restore"),
		waitChipCodes(before, &afterRestore),
		open,
		waitChipCodes(before, &afterRestoreReload),
	); err != nil {
		t.Fatalf("chromedp.Run (exclude, reload, restore): %v", err)
	}
	watcher.Assert(t)

	if got := sortedCodes(afterExclude); !sameCodes(got, wantWithout) {
		t.Errorf("after excluding %s the list shows %v, want %v", excludedCode, got, wantWithout)
	}
	if !row.Present {
		t.Fatal("nothing says the code was excluded: an exclusion changes the report and may never be " +
			"invisible")
	}
	if row.Open {
		t.Error("the excluded footer opened by itself, want it closed: it costs one line until asked for")
	}
	if !strings.Contains(row.Summary, "1") {
		t.Errorf("the footer reads %q, want it to count the one excluded code", row.Summary)
	}
	if len(row.Codes) != 1 || row.Codes[0] != excludedCode {
		t.Errorf("the footer holds %v, want exactly the excluded %s", row.Codes, excludedCode)
	}

	if got := sortedCodes(afterReload); !sameCodes(got, wantWithout) {
		t.Errorf("after a reload the list shows %v, want %v: the exclusion belongs to the finding, not "+
			"to the page", got, wantWithout)
	}
	if !rowAfterReload.Present || len(rowAfterReload.Codes) != 1 || rowAfterReload.Codes[0] != excludedCode {
		t.Errorf("after a reload the footer holds %+v, want the one excluded %s", rowAfterReload, excludedCode)
	}

	if got := sortedCodes(afterRestore); !sameCodes(got, sortedCodes(before)) {
		t.Errorf("after restoring, the list shows %v, want the original %v", got, sortedCodes(before))
	}
	if got := sortedCodes(afterRestoreReload); !sameCodes(got, sortedCodes(before)) {
		t.Errorf("after restoring and reloading, the list shows %v, want the original %v -- restoring has "+
			"to be as durable as excluding", got, sortedCodes(before))
	}
}
