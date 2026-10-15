// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// installMappingCardObserver records what the Mappings card says about itself on every mutation of
// the editor's subtree: the chips above, and the codes in the excluded footer, read in the same
// evaluation so a sample is always one state of one render, never two reads of two.
//
// A MutationObserver rather than a poll: every render the card does is a mutation, so the observer
// sees each state the card was actually in, including one that lasts a single frame.
const installMappingCardObserver = `(() => {
	window.__peartCardSamples = [];
	const card = () => document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
	const codes = (root, selector) => Array.from(root.querySelectorAll(selector)).map((b) => b.textContent.trim());
	const read = () => {
		const c = card();
		if (!c) return null;
		return {
			chips: Array.from(c.querySelectorAll(".peart-finding-mapping-chip b"))
				.filter((b) => !b.closest(".peart-finding-mapping-excluded"))
				.map((b) => b.textContent.trim()),
			excluded: codes(c, ".peart-finding-mapping-excluded .peart-finding-mapping-chip b"),
		};
	};
	const record = () => {
		const sample = read();
		if (sample) window.__peartCardSamples.push(sample);
	};
	record();
	new MutationObserver(record).observe(document.querySelector("peart-finding-editor"), {
		childList: true, subtree: true, characterData: true, attributes: true,
	});
	return true;
})()`

const readMappingCardSamplesExpr = `window.__peartCardSamples`

type mappingCardSample struct {
	Chips    []string `json:"chips"`
	Excluded []string `json:"excluded"`
}

// bothLists returns the codes a sample shows as classified and as excluded at the same time -- the
// contradiction this task removes.
func (s mappingCardSample) bothLists() []string {
	in := make(map[string]bool, len(s.Excluded))
	for _, code := range s.Excluded {
		in[code] = true
	}
	var both []string
	for _, code := range s.Chips {
		if in[code] {
			both = append(both, code)
		}
	}
	return both
}

// TestExcludingAMappingNeverShowsItInBothLists is the defect itself: the write's own answer carried
// the exclusions alone, so applying it moved the code into the footer while the chips -- which come
// from the union, one request later -- still listed it. For that round trip the card said the finding
// both is and is not classified by that code, which is the one thing this card exists to answer.
//
// Every render between the click and the settled card is inspected, not only the last one: the final
// state was already right before this task.
func TestExcludingAMappingNeverShowsItInBothLists(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var before, afterExclude []string
	var installed bool
	var samples []mappingCardSample
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onA),
		chromedp.Poll(`(() => {
			const card = document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
			return !!card && card.querySelectorAll(".peart-finding-mapping-chip").length > 0;
		})()`, nil),
		chromedp.Evaluate(mappingChipCodesExpr, &before),
		chromedp.Evaluate(installMappingCardObserver, &installed),
	); err != nil {
		t.Fatalf("chromedp.Run (open the finding): %v", err)
	}
	if !installed {
		t.Fatal("the card observer was never installed")
	}
	if len(before) < 2 {
		t.Fatalf("the finding shows %v: this test needs more than one code, so the card still has "+
			"something to show once one is excluded", before)
	}
	wantWithout := sortedCodes(before[1:])

	if err := browserrun.Run(ctx,
		ClickWhenStill(".peart-finding-form .peart-finding-mapping-chip .peart-finding-mapping-exclude"),
		waitChipCodes(wantWithout, &afterExclude),
		chromedp.Evaluate(readMappingCardSamplesExpr, &samples),
	); err != nil {
		t.Fatalf("chromedp.Run (exclude): %v", err)
	}
	watcher.Assert(t)

	if got := sortedCodes(afterExclude); !sameCodes(got, wantWithout) {
		t.Fatalf("after excluding %s the card shows %v, want %v: the write never landed, so the states "+
			"in between prove nothing", before[0], got, wantWithout)
	}
	if len(samples) < 2 {
		t.Fatalf("%d card states recorded: the observer saw no change, so it would have missed a "+
			"contradictory one too", len(samples))
	}
	for i, sample := range samples {
		if both := sample.bothLists(); len(both) > 0 {
			t.Errorf("card state %d of %d lists %v as classified and as excluded at the same time: chips %v, "+
				"excluded %v", i+1, len(samples), both, sample.Chips, sample.Excluded)
		}
	}
}

// TestExcludingTwiceInARowWritesOnce covers what pays for the card changing only once the read comes
// back: with nothing moving on screen meanwhile, the affordance has to say it is working and refuse a
// second gesture. Measured in requests, since a button that merely looks disabled while a second PUT
// leaves the browser would still write twice.
func TestExcludingTwiceInARowWritesOnce(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)
	writes := newRequestCounter(ctx, "/findings/"+fx.onA+"/mappings/exclusions")

	var before []string
	var busy bool
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onA),
		chromedp.Poll(`(() => {
			const card = document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
			return !!card && card.querySelectorAll(".peart-finding-mapping-chip").length > 0;
		})()`, nil),
		chromedp.Evaluate(mappingChipCodesExpr, &before),

		// Held so the write is still in flight when the second click lands, which is the whole case.
		hold.holdPatterns([]*fetch.RequestPattern{
			{URLPattern: "*/api/v1/findings/" + fx.onA + "/mappings/exclusions"},
		}),
		ClickWhenStill(".peart-finding-form .peart-finding-mapping-chip .peart-finding-mapping-exclude"),
		hold.waitPausedN(1),
		chromedp.Evaluate(`(() => {
			const button = document.querySelector(
				".peart-finding-form .peart-finding-mapping-chip .peart-finding-mapping-exclude");
			if (!button) return false;
			button.click();
			// And the same refusal for what a disabled button does not stop: the handler reached directly,
			// which is what a second gesture on a stale render, or any caller of this element, does. Not
			// awaited -- the write it must not make is being held, so waiting would hang.
			const editor = document.querySelector("peart-finding-editor");
			const entry = editor._mappingEntries[0];
			editor._onExcludeMapping(entry.taxonomy, entry.code);
			return button.disabled;
		})()`, &busy),
		writes.settleFor("PUT", 500*time.Millisecond),
		hold.release(),
		hold.waitReleasedFinished(),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if len(before) == 0 {
		t.Fatal("the card shows no chip: there was nothing to exclude")
	}
	if !busy {
		t.Error("the exclude affordance gives no sign that the write is running")
	}
	if got := writes.count("PUT"); got != 1 {
		t.Errorf("%d exclusion writes for two clicks, want 1", got)
	}
}

// mappingCurationErrorExpr reads the card's own error line.
const mappingCurationErrorExpr = `(() => {
	const card = document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
	return card?.querySelector(".peart-field-error")?.textContent.trim() ?? "";
})()`

// TestAFailedExclusionLeavesTheCardAsItWas is the other half of not applying the write's own answer:
// a write that never happened may not leave a trace on either list. The failure is produced at the
// network layer, the way a dropped connection produces it.
func TestAFailedExclusionLeavesTheCardAsItWas(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	var before, after []string
	var row excludedRow
	var errorText string
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openFindingForEditing(t, app, fx.onA),
		chromedp.Poll(`(() => {
			const card = document.querySelector(".peart-finding-form .peart-finding-mapping-form")?.closest(".peart-card");
			return !!card && card.querySelectorAll(".peart-finding-mapping-chip").length > 0;
		})()`, nil),
		chromedp.Evaluate(mappingChipCodesExpr, &before),

		hold.holdPatterns([]*fetch.RequestPattern{
			{URLPattern: "*/api/v1/findings/" + fx.onA + "/mappings/exclusions"},
		}),
		ClickWhenStill(".peart-finding-form .peart-finding-mapping-chip .peart-finding-mapping-exclude"),
		hold.waitPausedN(1),
		hold.fail(),
		// The message is the card's own answer to the failure, and it arrives after the write returns.
		chromedp.Poll(mappingCurationErrorExpr+` !== ""`, nil),
		chromedp.Evaluate(mappingChipCodesExpr, &after),
		chromedp.Evaluate(excludedRowExpr, &row),
		chromedp.Evaluate(mappingCurationErrorExpr, &errorText),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if got, want := sortedCodes(after), sortedCodes(before); !sameCodes(got, want) {
		t.Errorf("after a write that failed the card shows %v, want the %v it showed before the click",
			got, want)
	}
	if row.Present {
		t.Errorf("the excluded footer holds %v after a write that failed, want no footer at all", row.Codes)
	}
	if errorText == "" {
		t.Error("a write that failed says nothing on the card")
	}
}
