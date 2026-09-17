package webtest

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// installMappingFrameSampler records what the Mappings card shows on every animation frame: the
// finding the editor is on, whether the card is there, its chips and its compliance controls.
//
// Frames rather than a MutationObserver, because a frame is what gets painted. An observer callback
// can run between the host setting the new finding id and the editor re-rendering for it, a state no
// one ever sees, and "shown under the new finding" read there would blame the product for a
// microtask. Consecutive identical frames are folded into one sample with a count, so a window held
// open for seconds stays a short list.
const installMappingFrameSampler = `(() => {
	window.__peartFrames = [];
	window.__peartPhase = "";
	const sample = () => {
		const editor = document.querySelector("peart-finding-editor");
		const card = document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
		const frame = {
			phase: window.__peartPhase,
			finding: editor?.findingId ?? "",
			present: !!card,
			chips: card ? Array.from(card.querySelectorAll(".peart-finding-mapping-chip b"))
				.filter((b) => !b.closest(".peart-finding-mapping-excluded"))
				.map((b) => b.textContent.trim()) : [],
			controls: card ? Array.from(card.querySelectorAll(".peart-compliance-control-id"))
				.map((el) => el.textContent.trim()) : [],
		};
		const last = window.__peartFrames[window.__peartFrames.length - 1];
		const same = last && JSON.stringify({ ...last, frames: 0 }) === JSON.stringify({ ...frame, frames: 0 });
		if (same) last.frames++;
		else window.__peartFrames.push({ ...frame, frames: 1 });
		requestAnimationFrame(sample);
	};
	requestAnimationFrame(sample);
	return true;
})()`

type mappingFrame struct {
	Phase    string   `json:"phase"`
	Finding  string   `json:"finding"`
	Present  bool     `json:"present"`
	Chips    []string `json:"chips"`
	Controls []string `json:"controls"`
	Frames   int      `json:"frames"`
}

func setFramePhase(phase string) chromedp.Action {
	return chromedp.Evaluate(`window.__peartPhase = `+fmt.Sprintf("%q", phase), nil)
}

// framesShowingCard counts the painted frames of one phase in which the card was on screen for
// findingID. The window tests wait on this before judging anything: "no frame showed the wrong chips"
// is vacuous over frames that never showed the card.
func framesShowingCard(phase, findingID string) string {
	return fmt.Sprintf(`window.__peartFrames
		.filter((f) => f.phase === %q && f.finding === %q && f.present)
		.reduce((n, f) => n + f.frames, 0)`, phase, findingID)
}

func waitFramesShowingCard(phase, findingID string, atLeast int) chromedp.Action {
	return chromedp.Poll(fmt.Sprintf(`(%s) >= %d`, framesShowingCard(phase, findingID), atLeast), nil)
}

// nextPaint resolves after two animation frames, so whatever a response just queued has rendered.
func nextPaint() chromedp.Action {
	const twoFrames = `new Promise((resolve) =>
		requestAnimationFrame(() => requestAnimationFrame(() => resolve(true))))`
	return chromedp.Evaluate(twoFrames, nil,
		func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) })
}

// lastFrames is what a failed run reports: which step timed out says little, and the samples say
// what the card was doing while it waited.
func lastFrames(ctx context.Context) string {
	var raw string
	// Best effort on a run that already failed; an unreadable page leaves the message without it.
	_ = chromedp.Run(ctx, chromedp.Evaluate(`JSON.stringify((window.__peartFrames ?? []).slice(-8))`, &raw))
	return raw
}

// classificationHold pauses the editor's two classification reads of one finding -- its mapping
// union and its composed compliance controls -- at the network layer, for as long as a test needs
// the window between asking and answering to stay open. A slow server opens the same window for a
// few milliseconds; holding it makes the window the whole test, so an assertion inside it cannot
// pass by arriving late.
//
// It also records which GETs have finished, which is the settle signal the tests use once released:
// the answer having arrived, not the form having rendered.
type classificationHold struct {
	mu       sync.Mutex
	paused   []*fetch.EventRequestPaused
	released []network.RequestID
	urls     map[network.RequestID]string
	finished map[network.RequestID]bool
}

func watchClassificationRequests(ctx context.Context) *classificationHold {
	h := &classificationHold{urls: map[network.RequestID]string{}, finished: map[network.RequestID]bool{}}
	chromedp.ListenTarget(ctx, func(ev any) {
		h.mu.Lock()
		defer h.mu.Unlock()
		switch e := ev.(type) {
		case *fetch.EventRequestPaused:
			h.paused = append(h.paused, e)
		case *network.EventRequestWillBeSent:
			if e.Request.Method == "GET" {
				h.urls[e.RequestID] = e.Request.URL
			}
		case *network.EventLoadingFinished:
			h.finished[e.RequestID] = true
		case *network.EventLoadingFailed:
			h.finished[e.RequestID] = true
		}
	})
	return h
}

func classificationPatterns(findingID string) []*fetch.RequestPattern {
	return []*fetch.RequestPattern{
		{URLPattern: "*/api/v1/findings/" + findingID + "/mappings"},
		{URLPattern: "*/api/v1/findings/" + findingID + "/compliance-controls"},
	}
}

// hold starts pausing findingID's two classification reads.
func (h *classificationHold) hold(findingID string) chromedp.Action {
	return h.holdPatterns(classificationPatterns(findingID))
}

func (h *classificationHold) holdPatterns(patterns []*fetch.RequestPattern) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return fetch.Enable().WithPatterns(patterns).Do(ctx)
	})
}

// waitPaused waits until both reads are actually being held. Without it a test could release before
// the editor asked, and the window it claims to observe would never have opened.
func (h *classificationHold) waitPaused() chromedp.Action {
	return h.waitPausedN(2)
}

func (h *classificationHold) waitPausedN(want int) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(30 * time.Second)
		for {
			h.mu.Lock()
			n := len(h.paused)
			h.mu.Unlock()
			if n >= want {
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("the page never made the reads this test holds: %d held, want %d", n, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

// release lets every held read through and stops intercepting.
func (h *classificationHold) release() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		h.mu.Lock()
		paused := h.paused
		h.paused = nil
		h.mu.Unlock()
		for _, p := range paused {
			if err := fetch.ContinueRequest(p.RequestID).Do(ctx); err != nil {
				return fmt.Errorf("continue %s: %w", p.Request.URL, err)
			}
			h.mu.Lock()
			h.released = append(h.released, p.NetworkID)
			h.mu.Unlock()
		}
		return fetch.Disable().Do(ctx)
	})
}

// fail answers every held read with a network error and stops intercepting.
func (h *classificationHold) fail() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		h.mu.Lock()
		paused := h.paused
		h.paused = nil
		h.mu.Unlock()
		for _, p := range paused {
			if err := fetch.FailRequest(p.RequestID, network.ErrorReasonFailed).Do(ctx); err != nil {
				return fmt.Errorf("fail %s: %w", p.Request.URL, err)
			}
			h.mu.Lock()
			h.released = append(h.released, p.NetworkID)
			h.mu.Unlock()
		}
		return fetch.Disable().Do(ctx)
	})
}

// waitReleasedFinished waits until every released read has been answered.
func (h *classificationHold) waitReleasedFinished() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(30 * time.Second)
		for {
			h.mu.Lock()
			done := len(h.released) > 0
			for _, id := range h.released {
				done = done && h.finished[id]
			}
			h.mu.Unlock()
			if done {
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("the released classification reads never finished")
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

// waitGetsFinished waits until count GETs whose URL ends in suffix have been answered.
func (h *classificationHold) waitGetsFinished(suffix string, count int) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(30 * time.Second)
		for {
			h.mu.Lock()
			n := 0
			for id, url := range h.urls {
				if strings.HasSuffix(url, suffix) && h.finished[id] {
					n++
				}
			}
			h.mu.Unlock()
			if n >= count {
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("%d finished GETs ending in %s, want %d", n, suffix, count)
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

func readFrames(frames *[]mappingFrame) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		var raw string
		if err := chromedp.Evaluate(`JSON.stringify(window.__peartFrames)`, &raw).Do(ctx); err != nil {
			return err
		}
		return json.Unmarshal([]byte(raw), frames)
	})
}

// TestFindingMappingsCardNeverShowsThePreviousFindingWhileTheNextLoads is the window itself: between
// switching findings and the new finding's classification arriving, the card kept drawing the finding
// just left. A finding with no technique showed chips and a compliance control that were not its own.
//
// The second finding's two reads are held, and every painted frame is sampled, so the assertion is
// made inside the window rather than after it. The second finding is the one with no technique: it has
// no chip and no control of its own, so anything the card shows under it is foreign, with no oracle
// needed to tell which.
func TestFindingMappingsCardNeverShowsThePreviousFindingWhileTheNextLoads(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := watchClassificationRequests(ctx)

	var before mappingFrame
	var frames []mappingFrame
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(installMappingFrameSampler, nil),
		openFindingForEditing(t, app, fx.onA),
		waitFramesShowingCardWith(fx.onA),
		chromedp.Evaluate(`window.__peartFrames[window.__peartFrames.length - 1]`, &before),

		setFramePhase("held"),
		hold.hold(fx.onNone),
		openFindingForEditing(t, app, fx.onNone),
		hold.waitPaused(),
		waitFramesShowingCard("held", fx.onNone, 10),

		setFramePhase("released"),
		hold.release(),
		hold.waitReleasedFinished(),
		nextPaint(),
		waitFramesShowingCard("released", fx.onNone, 3),
		readFrames(&frames),
	); err != nil {
		t.Fatalf("chromedp.Run: %v (frames sampled: %s)", err, lastFrames(ctx))
	}
	watcher.Assert(t)

	if len(before.Chips) == 0 || len(before.Controls) == 0 {
		t.Fatalf("the finding opened first shows chips %v and controls %v: with nothing on the card, "+
			"nothing could be left over to leak", before.Chips, before.Controls)
	}
	assertNoForeignFrames(t, frames, fx.onNone, before)
}

// waitFramesShowingCardWith waits for a painted frame of findingID's card carrying both chips and
// controls -- the first finding's own classification fully arrived, so there is something to leak.
func waitFramesShowingCardWith(findingID string) chromedp.Action {
	return chromedp.Poll(fmt.Sprintf(`window.__peartFrames.some((f) =>
		f.finding === %q && f.present && f.chips.length > 0 && f.controls.length > 0)`, findingID), nil)
}

func assertNoForeignFrames(t *testing.T, frames []mappingFrame, findingID string, left mappingFrame) {
	t.Helper()
	for _, f := range frames {
		if f.Finding != findingID || !f.Present {
			continue
		}
		if len(f.Chips) > 0 || len(f.Controls) > 0 {
			t.Errorf("phase %q: %d frame(s) under the finding with no technique showed chips %v and controls "+
				"%v, want none -- the finding left showed %v and %v", f.Phase, f.Frames, f.Chips, f.Controls,
				left.Chips, left.Controls)
		}
	}
}

// TestFindingMappingsCardIgnoresAnAnswerForTheFindingAlreadyLeft is the other door into the same
// window: the first finding's reads are still in flight when the pentester moves on, and they answer
// afterwards. Emptying the card on the switch is undone the moment that late answer lands, unless the
// loader recognises it as describing a finding no longer open.
//
// The second finding's own reads are let through and waited for before the first finding's are
// released, so the late answer is the last thing to arrive and nothing after it could paper over it.
func TestFindingMappingsCardIgnoresAnAnswerForTheFindingAlreadyLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)
	ctx := context.Background()

	// What the late answer carries, read from the store the route itself calls: if the first finding
	// had no chips or controls, its answer landing on the wrong finding would look like nothing at all.
	union, err := app.Store.FindingMappingUnion(ctx, fx.engagementID, fx.onA)
	if err != nil {
		t.Fatalf("FindingMappingUnion: %v", err)
	}
	controls, err := app.Store.ComposedNISTControls(ctx, fx.engagementID, fx.onA)
	if err != nil {
		t.Fatalf("ComposedNISTControls: %v", err)
	}
	if len(union) == 0 || len(controls) == 0 {
		t.Fatalf("the first finding has %d mappings and %d controls: its late answer would be "+
			"indistinguishable from an empty one", len(union), len(controls))
	}
	var left mappingFrame
	for _, m := range union {
		left.Chips = append(left.Chips, m.Code)
	}
	for _, c := range controls {
		left.Controls = append(left.Controls, c.ControlID)
	}

	bctx, cancel := newBrowserContext(ctx)
	defer cancel()
	bctx, cancel = context.WithTimeout(bctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(bctx, t)
	hold := watchClassificationRequests(bctx)

	var frames []mappingFrame
	if err := chromedp.Run(bctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(installMappingFrameSampler, nil),
		hold.hold(fx.onA),
		openFindingForEditing(t, app, fx.onA),
		hold.waitPaused(),

		setFramePhase("switched"),
		openFindingForEditing(t, app, fx.onNone),
		hold.waitGetsFinished("/findings/"+fx.onNone+"/mappings", 1),
		hold.waitGetsFinished("/findings/"+fx.onNone+"/compliance-controls", 1),
		nextPaint(),
		waitFramesShowingCard("switched", fx.onNone, 3),

		setFramePhase("late"),
		hold.release(),
		hold.waitReleasedFinished(),
		nextPaint(),
		waitFramesShowingCard("late", fx.onNone, 10),
		readFrames(&frames),
	); err != nil {
		t.Fatalf("chromedp.Run: %v (frames sampled: %s)", err, lastFrames(bctx))
	}
	watcher.Assert(t)

	assertNoForeignFrames(t, frames, fx.onNone, left)
}

// TestFindingMappingsCardIgnoresAFailureForTheFindingAlreadyLeft is the same late arrival as above,
// failing instead of answering. A failed read empties the card and clears its key so the next announce
// retries; landing on the finding now open, it would blank a card that had already drawn that
// finding's own classification, and the cleared key would leave it blank until the links changed.
//
// So the finding moved to is one with chips and a control of its own, and every frame after the late
// failure has to still show them.
func TestFindingMappingsCardIgnoresAFailureForTheFindingAlreadyLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := watchClassificationRequests(ctx)

	var frames []mappingFrame
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(installMappingFrameSampler, nil),
		hold.hold(fx.onA),
		openFindingForEditing(t, app, fx.onA),
		hold.waitPaused(),

		openFindingForEditing(t, app, fx.onBoth),
		waitFramesShowingCardWith(fx.onBoth),

		setFramePhase("late"),
		hold.fail(),
		hold.waitReleasedFinished(),
		nextPaint(),
		waitFramesShowingCard("late", fx.onBoth, 10),
		readFrames(&frames),
	); err != nil {
		t.Fatalf("chromedp.Run: %v (frames sampled: %s)", err, lastFrames(ctx))
	}
	watcher.Assert(t)

	for _, f := range frames {
		if f.Phase != "late" || f.Finding != fx.onBoth {
			continue
		}
		if !f.Present || len(f.Chips) == 0 || len(f.Controls) == 0 {
			t.Errorf("%d frame(s) after the finding left failed its reads showed the open finding's card "+
				"present=%v with chips %v and controls %v, want its own classification still drawn",
				f.Frames, f.Present, f.Chips, f.Controls)
		}
	}
}

// TestFindingMappingsCardReloadsWhenReturningBeforeTheNextFindingAnnounced is why the switch clears
// the two keys along with the card. Leaving a finding and coming back to it before the finding in
// between ever announced its links leaves the key still naming the first finding and its links;
// the returning announce carries exactly those, and a key that survived the switch would deduplicate
// it into the card the switch had just emptied -- empty for a finding that has mappings, until
// something changed its links.
//
// The finding in between has its link read held, so it never announces while it is open.
func TestFindingMappingsCardReloadsWhenReturningBeforeTheNextFindingAnnounced(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := watchClassificationRequests(ctx)

	var first, returned []string
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(installMappingFrameSampler, nil),
		openFindingForEditing(t, app, fx.onA),
		waitFramesShowingCardWith(fx.onA),
		chromedp.Evaluate(mappingChipCodesExpr, &first),

		hold.holdPatterns([]*fetch.RequestPattern{{URLPattern: "*/api/v1/findings/" + fx.onB + "/techniques"}}),
		clickFindingRow(t, app, fx.onB),
		hold.waitPausedN(1),
		openFindingForEditing(t, app, fx.onA),
		pollUntilChips(&returned),
	); err != nil {
		t.Fatalf("chromedp.Run: %v (frames sampled: %s)", err, lastFrames(ctx))
	}
	watcher.Assert(t)

	if len(first) == 0 {
		t.Fatal("the finding showed no chips the first time: an empty card on return would prove nothing")
	}
	if got, want := sortedCodes(returned), sortedCodes(first); !sameCodes(got, want) {
		t.Errorf("returning to the finding before the one in between announced shows %v, want %v as it "+
			"showed the first time", got, want)
	}
}

// pollUntilChips reads the Mappings card until it shows chips, or gives up after a while and keeps
// the last reading, so a card that stays empty is reported by what it showed rather than as a timeout.
func pollUntilChips(got *[]string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(10 * time.Second)
		for {
			var shown []string
			if err := chromedp.Evaluate(mappingChipCodesExpr, &shown).Do(ctx); err != nil {
				return err
			}
			*got = shown
			if len(shown) > 0 || time.Now().After(deadline) {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
}

// TestFindingMappingsCardStaysFilledWhileALinkChangeLoads is the other half of the rule: a link
// change on the same finding is not a change of subject. The card keeps what it has until the new
// answer replaces it, because what it has is still this finding's, one instant behind. Emptying it
// there would flash "no mappings" over a finding that has them.
//
// The reads the link change causes are held, so a card emptied on every key change would sit empty
// for the whole hold and be seen in many frames, not one.
func TestFindingMappingsCardStaysFilledWhileALinkChangeLoads(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := watchClassificationRequests(ctx)

	var before, after []string
	var frames []mappingFrame
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(installMappingFrameSampler, nil),
		openFindingForEditing(t, app, fx.onA),
		waitFramesShowingCardWith(fx.onA),
		chromedp.Evaluate(mappingChipCodesExpr, &before),

		ClickWhenStill(".peart-finding-form .peart-finding-technique-add-toggle"),
		chromedp.Poll(`(() => {
			const select = document.querySelector(".peart-finding-form select[name='link_technique']");
			return !!select && Array.from(select.options).some((o) => o.value.startsWith("`+fx.techniqueB+`:"));
		})()`, nil),
		chromedp.Evaluate(`(() => {
			const select = document.querySelector(".peart-finding-form select[name='link_technique']");
			select.value = Array.from(select.options).find((o) => o.value.startsWith("`+fx.techniqueB+`:")).value;
			select.dispatchEvent(new Event("change", { bubbles: true }));
		})()`, nil),

		setFramePhase("held"),
		hold.hold(fx.onA),
		chromedp.Click(".peart-finding-form .peart-finding-technique-add button", chromedp.ByQuery),
		hold.waitPaused(),
		waitFramesShowingCard("held", fx.onA, 10),

		setFramePhase("released"),
		hold.release(),
		hold.waitReleasedFinished(),
		nextPaint(),
		waitFramesShowingCard("released", fx.onA, 3),
		chromedp.Evaluate(mappingChipCodesExpr, &after),
		readFrames(&frames),
	); err != nil {
		t.Fatalf("chromedp.Run: %v (frames sampled: %s)", err, lastFrames(ctx))
	}
	watcher.Assert(t)

	if len(after) <= len(before) {
		t.Fatalf("linking the second technique took the card from %v to %v: the link change produced no new "+
			"answer, so there was no window to stay filled through", sortedCodes(before), sortedCodes(after))
	}
	for _, f := range frames {
		if f.Phase == "" || f.Finding != fx.onA {
			continue
		}
		if !f.Present || len(f.Chips) == 0 || len(f.Controls) == 0 {
			t.Errorf("phase %q: %d frame(s) showed the card present=%v with chips %v and controls %v while a "+
				"link change on the same finding loaded, want it still filled", f.Phase, f.Frames, f.Present,
				f.Chips, f.Controls)
		}
	}
}

// complianceControlsExpr reads the control ids the Mappings card's compliance section shows.
const complianceControlsExpr = `(() => {
	const card = document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
	if (!card) return null;
	return Array.from(card.querySelectorAll(".peart-compliance-control-id")).map((el) => el.textContent.trim());
})()`

// TestExcludingAMappingUpdatesComplianceWithoutAReload is what deriving compliance from the
// classification was for, checked on the screen: excluding a CWE removes the control it derived, in
// the same card, without a reload. The chips were re-read after the exclusion and the controls were
// not, because the compliance read was keyed on the links alone -- true when it was written, false
// once derivation started reading the union.
//
// The finding carries two derived controls from two different CWEs: one inherited, which is
// excluded, and one curated, which stays. A card that went empty, or a read that failed, would
// remove both, so "the excluded CWE's control is gone" cannot pass by the section emptying.
//
// Which CWE to exclude, and what should remain, come from the store the route calls rather than from
// the crosswalk restated here.
func TestExcludingAMappingUpdatesComplianceWithoutAReload(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)
	ctx := context.Background()

	if _, err := app.Store.SetFindingMappings(ctx, fx.engagementID, fx.onA, []domain.FindingMapping{
		{Taxonomy: "cwe", Code: "CWE-79", Label: "Cross-site Scripting"},
	}); err != nil {
		t.Fatalf("SetFindingMappings: %v", err)
	}
	controlIDs := func() []string {
		controls, err := app.Store.ComposedNISTControls(ctx, fx.engagementID, fx.onA)
		if err != nil {
			t.Fatalf("ComposedNISTControls: %v", err)
		}
		var ids []string
		for _, c := range controls {
			ids = append(ids, c.ControlID)
		}
		sort.Strings(ids)
		return ids
	}
	wantBefore := controlIDs()
	union, err := app.Store.FindingMappingUnion(ctx, fx.engagementID, fx.onA)
	if err != nil {
		t.Fatalf("FindingMappingUnion: %v", err)
	}
	var excluded string
	var wantAfter []string
	for _, m := range union {
		if m.Taxonomy != "cwe" || m.Origin != store.MappingOriginTechnique {
			continue
		}
		if _, err := app.Store.SetFindingMappingExclusions(ctx, fx.engagementID, fx.onA,
			[]store.MappingKey{{Taxonomy: "cwe", Code: m.Code}}); err != nil {
			t.Fatalf("SetFindingMappingExclusions: %v", err)
		}
		after := controlIDs()
		if _, err := app.Store.SetFindingMappingExclusions(ctx, fx.engagementID, fx.onA, nil); err != nil {
			t.Fatalf("SetFindingMappingExclusions (reset): %v", err)
		}
		if len(after) > 0 && !sameCodes(after, wantBefore) {
			excluded, wantAfter = m.Code, after
			break
		}
	}
	if excluded == "" {
		t.Fatalf("no inherited CWE of the finding changes its controls %v when excluded while leaving one: "+
			"this fixture cannot tell an updated section from an emptied one", wantBefore)
	}

	bctx, cancel := newBrowserContext(ctx)
	defer cancel()
	bctx, cancel = context.WithTimeout(bctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(bctx, t)

	var shownBefore, shownAfter []string
	var samePage bool
	if err := chromedp.Run(bctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onA),
		chromedp.Poll(fmt.Sprintf(`(() => {
			const ids = %s;
			return !!ids && ids.length === %d;
		})()`, complianceControlsExpr, len(wantBefore)), nil),
		chromedp.Evaluate(complianceControlsExpr, &shownBefore),
		// A reload would take this marker with it.
		chromedp.Evaluate(`window.__peartSamePage = true`, nil),

		ClickWhenStill(`.peart-finding-form .peart-finding-mapping-exclude[aria-label$=": `+excluded+`"]`),
		chromedp.Poll(`!!document.querySelector(".peart-finding-form .peart-finding-mapping-excluded")`, nil),
		pollUntilControls(wantAfter, &shownAfter),
		chromedp.Evaluate(`window.__peartSamePage === true`, &samePage),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if got := sortedCodes(shownBefore); !sameCodes(got, wantBefore) {
		t.Fatalf("before excluding, the section shows %v, want %v", got, wantBefore)
	}
	if got := sortedCodes(shownAfter); !sameCodes(got, wantAfter) {
		t.Errorf("after excluding %s the compliance section shows %v, want %v -- the control it derived "+
			"is still on screen although the classification no longer carries that CWE", excluded, got, wantAfter)
	}
	if !samePage {
		t.Error("the page reloaded: the section has to follow the exclusion on its own")
	}
}

// pollUntilControls reads the compliance section until it shows want, or gives up after a while and
// keeps whatever it last showed. It never fails by itself: a section that does not update is the
// defect under test, and it is reported with what was on screen rather than as a timeout.
func pollUntilControls(want []string, got *[]string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(10 * time.Second)
		for {
			var shown []string
			if err := chromedp.Evaluate(complianceControlsExpr, &shown).Do(ctx); err != nil {
				return err
			}
			*got = shown
			if sameCodes(sortedCodes(shown), want) || time.Now().After(deadline) {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
}
