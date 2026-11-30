// SPDX-License-Identifier: AGPL-3.0-only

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
	"github.com/mentesan/peart/internal/browserrun"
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

// mappingCardEmptyExpr answers whether the Mappings half of that same card is showing its own "no
// mappings" sentence. Asked separately from the chip count because zero chips is also what a card
// that has not rendered yet reports, and this test has to tell "empty" from "not there".
//
// The half matters because the card has two of them. .peart-card-empty is the house's general class
// for an empty-state paragraph, and renderComplianceSection draws one of its own inside this same
// <section> whenever the finding derives no compliance control -- in either of its two branches, "no
// crosswalk match" and "no controls" (web/js/components/finding-rail.js). Unscoped, this field
// answered for whichever half happened to be empty: task THE-CARD-READING-WAITS-FOR-THE-CARD
// measured a card holding another finding's seven codes reporting empty=true, and left the
// assertion that trusted it standing until this one.
//
// The one fact about the template the scope rests on: both paragraphs the Mappings half can draw --
// "no mappings", and the "not while creating" note over the curation form -- are rendered straight
// into .peart-card-body, while the compliance half's lives inside the .peart-compliance-section div
// that function wraps its own output in. If the Mappings half ever gains a wrapper of its own, this
// stops finding its sentence, and TestFindingMappingsCardIsEmptyForAFindingWithNoTechnique goes red
// naming it rather than this drifting quietly.
const mappingCardEmptyExpr = `(() => {
	const card = document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
	if (!card) return null;
	return {
		present: true,
		empty: !!card.querySelector(".peart-card-body > .peart-card-empty"),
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
	return chromedp.Tasks{
		OpenFindingForEditing(t, app, findingID),
		// The Techniques card and the rail exist in the read-only view too, so waiting for either
		// unscoped would be satisfied in the layout being left; .peart-finding-form exists only while
		// editing, and this file's own cases read the card inside it.
		chromedp.Poll(`(() => {
			const editor = document.querySelector("peart-finding-editor");
			return !!editor && editor.findingId === "`+findingID+`" && editor.isEditing &&
				!!document.querySelector(".peart-finding-form .peart-finding-mapping-form");
		})()`, nil),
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
		deadline := time.Now().Add(waitHelperLimit)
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

// waitMappingChipsDrawn waits until the Mappings card is showing codes for the finding now open. It
// is the wait for the two readings that learn what a finding shows and so cannot name a set to
// compare against, and it is as close to the asserted state as such a reading can get: the codes
// arrive with that finding's own classification read, which is the request the assertion's state
// comes from. Anything that lands earlier -- the form being on screen, that GET finishing -- is a
// signal the emptied card already satisfies, and the switch empties the card.
//
// Chips and not "chips or the card's own empty sentence", although the two findings read here do have
// mappings and so could not legitimately be empty. When this was written, mappingCardEmptyExpr's empty
// answered for either half of the card, so accepting it would have let a wait for this finding's
// classification be satisfied by the compliance half's placeholder; task
// THE-EMPTY-SENTENCE-BELONGS-TO-ONE-HALF scoped that field to the Mappings half. The wait stays on
// chips regardless, because chips are the state the assertion reads.
//
// Through WaitFor, so that a card which never draws them gives up naming what it saw -- both halves
// of the card's state, so that "no card", "showing a placeholder" and "drew the wrong thing" read
// differently -- instead of expiring on the whole run's deadline with nothing to read.
func waitMappingChipsDrawn(findingID string) chromedp.Action {
	return WaitFor("the Mappings card to have drawn finding "+findingID+"'s own codes", `(() => {
		const card = `+mappingCardEmptyExpr+`;
		const codes = `+mappingChipCodesExpr+`;
		return { done: !!card && card.present && !!codes && codes.length > 0, seen: { card, codes } };
	})()`)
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
//
// Every reading here waits for the state its assertion reads, and none for the classification GET
// finishing: that request is one step before the chips exist, and the switch empties the card, so the
// reading landed on the emptied card whenever the render lost the race -- which is how this test went
// red on 27/11 reporting `shows []` (docs/browser-test-conventions.md, "Espere pelo sinal que você vai
// afirmar"). The two readings that know their expected set wait for it with waitChipCodes; the two
// that learn it wait for the card to be showing codes.
//
// And the switch itself is held rather than raced: the finding being opened has its classification
// paused, which turns the window the report came from into the whole hold, so what the card shows
// inside it is read instead of being hoped for.
func TestFindingMappingsShowOnlyTheOpenFindingsOwnTechniques(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	openFresh := func(findingID string) chromedp.Tasks {
		return chromedp.Tasks{
			chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + fx.engagementID),
			chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
			openFindingForEditing(t, app, findingID),
		}
	}

	// Uncontaminated readings: one finding per page load, nothing visited before it.
	var wantForB, wantForA []string
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		openFresh(fx.onB),
		waitMappingChipsDrawn(fx.onB),
		chromedp.Evaluate(mappingChipCodesExpr, &wantForB),
		openFresh(fx.onA),
		waitMappingChipsDrawn(fx.onA),
		chromedp.Evaluate(mappingChipCodesExpr, &wantForA),
	); err != nil {
		t.Fatalf("chromedp.Run (what each finding shows on a page of its own): %v", err)
	}

	// Known out here, which is why the run is split in two: what the readings below wait for is these
	// two lists, the ones their assertions compare against.
	if len(wantForB) == 0 {
		t.Fatal("the second finding's own technique contributes no chips at all: this fixture cannot " +
			"tell a correct card from an empty one")
	}
	if sameCodes(sortedCodes(wantForA), sortedCodes(wantForB)) {
		t.Fatalf("both findings show the same codes (%v): this fixture cannot tell a finding's own "+
			"mappings from the union of every finding visited", sortedCodes(wantForA))
	}

	// And now the gesture that produced the report: two findings in one page, no reload between.
	var gotForA, gotForB, heldCodes []string
	var heldCard *mappingCardState
	if err := browserrun.Run(ctx,
		openFresh(fx.onA),
		waitChipCodes(wantForA, &gotForA),

		// The finding switched to has its classification held, so the window between the switch and its
		// answer is the whole hold and the reading inside it is not a race. Two evaluations in a row are
		// safe for the same reason: nothing can land on the card while the answer is paused.
		hold.hold(fx.onB),
		openFindingForEditing(t, app, fx.onB),
		hold.waitPaused(),
		chromedp.Evaluate(mappingCardEmptyExpr, &heldCard),
		chromedp.Evaluate(mappingChipCodesExpr, &heldCodes),

		hold.release(),
		hold.waitReleasedFinished(),
		waitChipCodes(wantForB, &gotForB),
	); err != nil {
		t.Fatalf("chromedp.Run (two findings in one page, no reload between): %v", err)
	}
	watcher.Assert(t)

	if got, want := sortedCodes(gotForA), sortedCodes(wantForA); !sameCodes(got, want) {
		t.Errorf("first finding opened shows %v, want %v", got, want)
	}
	// Present first, because "no codes on screen" is also what an absent card reports.
	if heldCard == nil || !heldCard.Present {
		t.Fatal("no Mappings card while the finding switched to had its classification held")
	}
	if len(heldCodes) != 0 {
		t.Errorf("while the finding switched to had its classification held the card showed %v, want no "+
			"codes at all -- the finding left showed %v, and those are not this finding's mappings",
			sortedCodes(heldCodes), sortedCodes(wantForA))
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
	requests := newRequestHold(ctx)

	var afterTechniqueFinding []string
	var card *mappingCardState
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onA),
		// The chips are the asserted state here, and they are drawn a render after this finding's
		// classification answers, so timing the reading by that request plus two frames waits for a
		// moment one step too early. Two frames covered the difference on a free machine and did not
		// cover it on the runner, which is the measurement task THE-CARD-READING-WAITS-FOR-THE-CARD made
		// on the sibling test. The chips themselves are the signal, so they are what is waited for.
		waitMappingChipsDrawn(fx.onA),
		chromedp.Evaluate(mappingChipCodesExpr, &afterTechniqueFinding),
		openFindingForEditing(t, app, fx.onNone),
		// The one reading in this file that waits for the request and not for the card, and the only one
		// that can. What is asserted is the absence of mappings, and the card is also empty while this
		// finding's answer is in flight, because the switch clears the entries: both states draw the same
		// node, so no wait over the DOM tells "empty because this finding has none" from "empty because
		// the switch cleared it and the answer has not come back". A wait the second state satisfies is
		// no wait at all. The only signal that turns "not known yet" into "this finding has none" is this
		// finding's own classification having answered.
		//
		// Waiting for the request is wrong wherever the asserted state changes with it, because the
		// render comes after; it is the only right thing where the asserted state does not change with it
		// (docs/browser-test-conventions.md, "Espere pelo sinal que você vai afirmar"). The two frames
		// stay because the answer does queue a render, and reading before it would be reading the DOM of
		// before the answer, which only happens to look the same.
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
	// "Its own" is the Mappings half's, which is what mappingCardEmptyExpr now answers for: before task
	// THE-EMPTY-SENTENCE-BELONGS-TO-ONE-HALF this same line was satisfied by the compliance half's
	// placeholder, so it said "its own" and measured "some empty sentence somewhere in this card".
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
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onA),
		// openFindingForEditing lands one step before the chips: it returns with edit mode open and the
		// curation form on screen, and this finding's classification is still in flight then. Both
		// readings below learn the set they will be compared against, so neither can name one, and the
		// wait is waitMappingChipsDrawn, for the card to be showing codes at all.
		waitMappingChipsDrawn(fx.onA),
		chromedp.Evaluate(mappingChipCodesExpr, &wantForA),

		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onBoth),
		// This is the reading that measured the window: on 30/11 it fell into it, and the fixture guard
		// below reported that the two-technique finding shows [] while the one-technique finding showed
		// seven codes (task THE-LAST-FOUR-CARD-READS-WAIT).
		waitMappingChipsDrawn(fx.onBoth),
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
	if err := browserrun.Run(ctx, waitChipCodes(wantForA, &afterUnlink)); err != nil {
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
	if err := browserrun.Run(ctx,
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
	if err := browserrun.Run(ctx,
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

	if err := browserrun.Run(ctx,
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

// TestMappingCardEmptySentenceBelongsToTheMappingsHalf is what mappingCardEmptyExpr's empty field
// means, on the one card in this front-end whose <section> holds two halves that can each be empty
// on their own.
//
// The state asserted is the one the unscoped field got wrong: the Mappings half showing a chip while
// the compliance half shows its own "no controls" paragraph. Task
// THE-CARD-READING-WAITS-FOR-THE-CARD measured that as empty=true on a card carrying another
// finding's seven codes, which is how an assertion reading "its own empty sentence" came to be
// satisfied by the neighbouring half.
//
// The other direction -- a finding with no mappings at all answering empty=true -- is
// TestFindingMappingsCardIsEmptyForAFindingWithNoTechnique's own last assertion, above, and is not
// repeated here.
func TestMappingCardEmptySentenceBelongsToTheMappingsHalf(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)
	ctx := context.Background()

	// A CWE no crosswalk carries: the chip exists and derives no control, which is the combination
	// this test needs. Checked against the store below rather than trusted, because a crosswalk that
	// one day names it would turn this case into the one it exists to tell apart.
	const unmatchedCWE = "CWE-999999"

	assets, err := app.Store.ListAssets(ctx, fx.engagementID)
	if err != nil {
		t.Fatalf("ListAssets: %v", err)
	}
	if len(assets) == 0 {
		t.Fatal("the fixture engagement has no asset to hang a finding on")
	}
	withChip, err := app.Store.CreateFinding(ctx, fx.engagementID, store.FindingInput{
		AssetID: assets[0].ID, Title: "Achado com chip e sem controle", Severity: domain.SeverityLow,
	}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := app.Store.SetFindingMappings(ctx, fx.engagementID, withChip.ID,
		[]domain.FindingMapping{{Taxonomy: "cwe", Code: unmatchedCWE, Label: "Sem travessia"}}); err != nil {
		t.Fatalf("SetFindingMappings: %v", err)
	}

	// Both preconditions read from the store the two routes themselves call, so the reading below
	// cannot be green over a card that could not have shown what it is asked about.
	union, err := app.Store.FindingMappingUnion(ctx, fx.engagementID, withChip.ID)
	if err != nil {
		t.Fatalf("FindingMappingUnion: %v", err)
	}
	if len(union) == 0 {
		t.Fatal("the finding carries no mapping: with nothing in the Mappings half, empty=true would be " +
			"the right answer and this case could not tell the halves apart")
	}
	controls, err := app.Store.ComposedNISTControls(ctx, fx.engagementID, withChip.ID)
	if err != nil {
		t.Fatalf("ComposedNISTControls: %v", err)
	}
	if len(controls) != 0 {
		t.Fatalf("%s now derives %d compliance control(s): this case needs the compliance half empty while "+
			"the Mappings half has a chip, and a crosswalk has started matching that code", unmatchedCWE,
			len(controls))
	}

	bctx, cancel := newBrowserContext(ctx)
	defer cancel()
	bctx, cancel = context.WithTimeout(bctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(bctx, t)

	var card *mappingCardState
	if err := browserrun.Run(bctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, withChip.ID),
		waitMappingChipsDrawn(withChip.ID),
		// The confounder has to be on screen before the reading, or a green here would only mean the
		// compliance half had not rendered yet -- which is the state this test exists to be read
		// against. Waited for as a precondition and never as the asserted state: what is asserted is
		// the Mappings half's own answer.
		WaitFor("the compliance half to be showing its own empty-state paragraph", `(() => {
			const section = document.querySelector(".peart-finding-form .peart-compliance-section");
			const empty = section?.querySelector(".peart-card-empty");
			return { done: !!empty, seen: { section: !!section, text: empty?.textContent.trim() ?? null } };
		})()`),
		chromedp.Evaluate(mappingCardEmptyExpr, &card),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if card == nil || !card.Present {
		t.Fatal("no Mappings card on the finding this test built")
	}
	if card.Chips == 0 {
		t.Fatal("the card drew no chip: the store says the finding has one, so this reading cannot tell " +
			"the halves apart")
	}
	if card.Empty {
		t.Errorf("the card reports its Mappings half empty while drawing %d chip(s): the empty sentence it "+
			"found belongs to the compliance half, which has no control to show for %s", card.Chips,
			unmatchedCWE)
	}
}
