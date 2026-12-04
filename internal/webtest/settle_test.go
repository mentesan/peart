// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// installProbeControl puts a control of the test's own on the page, disabled, and enables it after a
// delay. Nothing in the product is driven here: what is under test is the helper, and a control whose
// whole life the test dictates is the only way to say exactly when it was clickable.
//
// The click is counted by the control itself, so "the gesture landed" is answered by the page rather
// than by the absence of an error -- a click on a disabled control raises none.
func installProbeControl(selector, tag, disableAttr string, enableAfterMs int) string {
	return fmt.Sprintf(`(() => {
		document.querySelector(%q)?.remove();
		window.__peartProbeClicks = 0;
		const probe = document.createElement(%q);
		probe.id = "peart-settle-probe";
		probe.textContent = "probe";
		probe.style.cssText = "position:fixed;top:10px;left:10px;width:120px;height:40px;z-index:99999";
		probe.setAttribute(%q, %q);
		probe.addEventListener("click", () => { window.__peartProbeClicks++; });
		document.body.appendChild(probe);
		setTimeout(() => probe.removeAttribute(%q), %d);
		return true;
	})()`, selector, tag, disableAttr, disabledValue(disableAttr), disableAttr, enableAfterMs)
}

// disabledValue is what each of the two forms of "not clickable" is written as.
func disabledValue(attr string) string {
	if attr == "aria-disabled" {
		return "true"
	}
	return ""
}

// TestClickWhenStillWaitsForADisabledControlToEnable is the proof the helper's new condition is worth
// having: with the control disabled, the old wait -- visible and holding still -- was satisfied at
// once and the click was swallowed by the browser without an error, so the run failed much later at
// something else. The probe counts its own clicks, and the count is read after the control has long
// been enabled: a click that never landed cannot be explained away as one that landed late.
//
// Both spellings are covered, since a control that is not a form element says it the other way.
func TestClickWhenStillWaitsForADisabledControlToEnable(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	tests := []struct {
		name, tag, attr string
	}{
		{name: "the disabled property", tag: "button", attr: "disabled"},
		{name: "aria-disabled", tag: "div", attr: "aria-disabled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()

			watcher := NewWatcher(ctx, t)

			const probe = "#peart-settle-probe"
			var installed bool
			var clicks int
			var stillDisabled bool
			if err := browserrun.Run(ctx,
				LoginAs(app.BaseURL(), app.Demo.Admin),
				chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
				chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
				chromedp.Evaluate(installProbeControl(probe, tt.tag, tt.attr, 1500), &installed),
				// Read before the click, so the case is known to have started in the state it is about.
				chromedp.Evaluate(fmt.Sprintf(`(() => {
					const el = document.querySelector(%q);
					return el.disabled === true || el.getAttribute("aria-disabled") === "true";
				})()`, probe), &stillDisabled),

				ClickWhenStill(probe),
				// No wait, on purpose: the probe's own listener increments this counter synchronously
				// while the click is dispatched. Measured across a frame as
				// {"immediately":1,"afterRender":1}, in both subtests.
				chromedp.Evaluate(`window.__peartProbeClicks`, &clicks),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			watcher.Assert(t)

			if !installed {
				t.Fatal("the probe control was never installed")
			}
			if !stillDisabled {
				t.Fatal("the probe was already enabled when the click started: this case never reached the " +
					"state it is about")
			}
			if clicks != 1 {
				t.Errorf("the probe recorded %d click(s), want 1: the helper clicked a control that was not "+
					"accepting clicks yet, and the browser swallowed the gesture", clicks)
			}
		})
	}
}

// withShortWaitHelperLimit lowers the shared limit for one test and puts it back afterwards, so the
// four proofs below cost seconds instead of eighty. What is under test is which sentence the helper
// gives up with, and that does not depend on the number; the number itself is asserted separately, as
// "sooner than the test's own deadline".
//
// Safe because Go runs a package's tests one at a time unless they ask otherwise, and none of these
// does: a parallel test would see the lowered limit.
func withShortWaitHelperLimit(t *testing.T, d time.Duration) {
	t.Helper()
	previous := waitHelperLimit
	waitHelperLimit = d
	t.Cleanup(func() { waitHelperLimit = previous })
}

// installStuckProbe puts on the page a control of the test's own that will never satisfy
// ClickWhenStill, in one of the ways a real control fails to: never there, never sized, never
// enabled, never still. Each case has to fail for a reason the other three do not produce, which is
// why they are four different targets and not one target read four ways.
const (
	stuckProbeSel = "#peart-stuck-probe"

	// Never appended: the selector matches nothing at all.
	stuckAbsent = `(() => { document.querySelector("#peart-stuck-probe")?.remove(); return true; })()`

	// There, enabled, but laid out with no box: nothing to aim a click at.
	stuckSizeless = `(() => {
		document.querySelector("#peart-stuck-probe")?.remove();
		const el = document.createElement("button");
		el.id = "peart-stuck-probe";
		el.style.cssText = "position:fixed;top:10px;left:10px;width:0;height:0;padding:0;border:0;overflow:hidden";
		document.body.appendChild(el);
		return true;
	})()`

	// There and sized, and refusing clicks forever: the door BROWSER-WAITS-MATCH-ASSERTIONS found.
	stuckDisabled = `(() => {
		document.querySelector("#peart-stuck-probe")?.remove();
		const el = document.createElement("button");
		el.id = "peart-stuck-probe";
		el.textContent = "stuck";
		el.disabled = true;
		el.style.cssText = "position:fixed;top:10px;left:10px;width:120px;height:40px";
		document.body.appendChild(el);
		return true;
	})()`

	// There and then not there: the one history a single last sample cannot tell from "never there",
	// and the one this case exists to separate (task
	// THE-FAILED-CREATION-AND-ITS-DRAFT-DECIDE-THEIR-ORDER).
	//
	// Removed when the wait has looked at it once, never after a delay on the clock: the probe records
	// the box it saw under the selector, so this watches for that record and takes the element away
	// immediately after it appears. A timeout would race the first sample under load, and the sample
	// before the removal is the whole case -- without it this is the "never there" case wearing
	// another name.
	stuckVanishing = `(() => {
		document.querySelector("#peart-stuck-probe")?.remove();
		const el = document.createElement("button");
		el.id = "peart-stuck-probe";
		el.textContent = "stuck";
		el.style.cssText = "position:fixed;top:10px;left:10px;width:120px;height:40px";
		document.body.appendChild(el);
		const watch = setInterval(() => {
			if ((window.__peartStillPos || {})["#peart-stuck-probe"] !== undefined) {
				clearInterval(watch);
				el.remove();
			}
		}, 10);
		return true;
	})()`

	// There, sized, enabled, and never in the same place twice: the mechanism itself, held open.
	stuckMoving = `(() => {
		document.querySelector("#peart-stuck-probe")?.remove();
		const el = document.createElement("button");
		el.id = "peart-stuck-probe";
		el.textContent = "stuck";
		el.style.cssText = "position:fixed;top:10px;left:10px;width:120px;height:40px";
		document.body.appendChild(el);
		let n = 0;
		setInterval(() => { n += 17; el.style.top = (10 + (n % 300)) + "px"; }, 30);
		return true;
	})()`
)

// TestClickWhenStillSaysWhatItSawWhenItGivesUp is task
// DRAWER-CLICKS-SETTLE-AND-WAITS-NAME-THEMSELVES' own contract 1, for the click.
//
// With a hundred call sites going through this helper, "the test timed out" is the report this whole
// line of work exists to stop producing: it names the gesture after the one that failed and costs the
// full sixty seconds to say it. Each of the four ways a target refuses to be clicked now ends in its
// own sentence, with the selector in it, inside the helper's own limit.
//
// The four cases are four different targets on purpose. Written against one target read four ways,
// they would be one proof repeated, and a helper that collapsed all four states into a single message
// would still pass.
func TestClickWhenStillSaysWhatItSawWhenItGivesUp(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const limit = 2 * time.Second
	tests := []struct {
		name    string
		install string
		// want is the phrase only this case produces; absent are phrases belonging to the others, so a
		// message that lost its case is caught rather than passing on a shared prefix.
		want   string
		absent []string
	}{
		{
			name:    "no element ever matches",
			install: stuckAbsent,
			want:    "no element ever matched that selector",
			absent:  []string{"never had a box", "refusing clicks", "never held still", "was gone by the end"},
		},
		{
			name:    "the element has no box to aim at",
			install: stuckSizeless,
			want:    "never had a box to click",
			absent:  []string{"no element ever matched", "refusing clicks", "never held still", "was gone by the end"},
		},
		{
			name:    "the element refuses clicks",
			install: stuckDisabled,
			want:    "refusing clicks the whole time",
			absent:  []string{"no element ever matched", "never had a box", "never held still", "was gone by the end"},
		},
		{
			name:    "the element never stops moving",
			install: stuckMoving,
			want:    "never held still",
			absent:  []string{"no element ever matched", "never had a box", "refusing clicks", "was gone by the end"},
		},
		{
			// The fifth state is the same "absent" the first case produces, reached by the other
			// history: this one has to say the element was there, and the first one has to keep saying
			// it never was, or the pair proves nothing.
			name:    "the element matched and was then removed",
			install: stuckVanishing,
			want:    "was gone by the end",
			absent: []string{"no element ever matched", "never had a box", "refusing clicks",
				"never held still"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withShortWaitHelperLimit(t, limit)

			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()

			var installed bool
			if err := browserrun.Run(ctx,
				LoginAs(app.BaseURL(), app.Demo.Admin),
				chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
				chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
				chromedp.Evaluate(tt.install, &installed),
			); err != nil {
				t.Fatalf("chromedp.Run (set the target up): %v", err)
			}
			if !installed {
				t.Fatal("the probe was never installed: this case never reached the state it is about")
			}

			began := time.Now()
			err := browserrun.Run(ctx, ClickWhenStill(stuckProbeSel))
			took := time.Since(began)

			if err == nil {
				t.Fatal("ClickWhenStill returned with no error against a target that can never be clicked")
			}
			if !strings.Contains(err.Error(), "ClickWhenStill") || !strings.Contains(err.Error(), stuckProbeSel) {
				t.Errorf("error = %q, want it to name the helper and the selector", err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to say %q", err, tt.want)
			}
			for _, other := range tt.absent {
				if strings.Contains(err.Error(), other) {
					t.Errorf("error = %q, want it NOT to say %q: that belongs to another case, so this message "+
						"does not tell them apart", err, other)
				}
			}
			// The point of the limit: the helper loses the race to the test's own deadline, so the
			// report is about the click and not about whatever would have come after it.
			if took >= BrowserTestTimeout {
				t.Errorf("gave up after %s, want well inside the test's own %s deadline", took, BrowserTestTimeout)
			}
			if took > limit+5*time.Second {
				t.Errorf("gave up after %s, want about its own limit of %s", took, limit)
			}
		})
	}
}

// TestWaitForDocumentLangSaysWhatItSawWhenItGivesUp is contract 1 for the other wait that used to
// ride the test deadline: a locale that never arrives now names itself, the locale it wanted and the
// one still on the page, instead of costing sixty seconds and reporting whatever came next.
func TestWaitForDocumentLangSaysWhatItSawWhenItGivesUp(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const limit = 2 * time.Second
	withShortWaitHelperLimit(t, limit)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open a page): %v", err)
	}

	began := time.Now()
	// A locale this installation does not have, so the wait is one nothing can satisfy -- the state a
	// reload that never lands leaves the page in.
	err := browserrun.Run(ctx, WaitForDocumentLang("zz-ZZ"))
	took := time.Since(began)

	if err == nil {
		t.Fatal("WaitForDocumentLang returned with no error for a locale the page will never carry")
	}
	if !strings.Contains(err.Error(), "WaitForDocumentLang") || !strings.Contains(err.Error(), "zz-ZZ") {
		t.Errorf("error = %q, want it to name the helper and the locale it waited for", err)
	}
	if !strings.Contains(err.Error(), `lang="en"`) {
		t.Errorf("error = %q, want it to report the locale the document still carries", err)
	}
	if took >= BrowserTestTimeout {
		t.Errorf("gave up after %s, want well inside the test's own %s deadline", took, BrowserTestTimeout)
	}
	if took > limit+5*time.Second {
		t.Errorf("gave up after %s, want about its own limit of %s", took, limit)
	}
}

// coveredProbeSel and coverSel are a button and something laid exactly over it: the target is there,
// sized, enabled and perfectly still, which is every condition waitUntilStill checks, and the click
// still cannot reach it.
const (
	coveredProbeSel = "#peart-covered-probe"
	coverSel        = "#peart-cover"
)

// installCoveredProbe is the Cancel button measured by task CLICK-LANDS-ON-ITS-TARGET, reduced to its
// mechanism: a target that holds still under something else. The target counts its own clicks, so
// "the click did not arrive" is answered by the page and not inferred from the helper.
const installCoveredProbe = `(() => {
	document.querySelector("#peart-covered-probe")?.remove();
	document.querySelector("#peart-cover")?.remove();
	window.__peartCoveredClicks = 0;
	const target = document.createElement("button");
	target.id = "peart-covered-probe";
	target.textContent = "covered";
	target.style.cssText = "position:fixed;top:60px;left:60px;width:140px;height:40px;z-index:99998";
	target.addEventListener("click", () => { window.__peartCoveredClicks++; });
	const cover = document.createElement("div");
	cover.id = "peart-cover";
	cover.style.cssText = "position:fixed;top:40px;left:40px;width:200px;height:90px;z-index:99999;background:#8883";
	document.body.append(target, cover);
	return true;
})()`

// TestClickWhenStillFailsWhenTheClickLandsOnSomethingElse is task CLICK-LANDS-ON-ITS-TARGET's own
// proof. Every condition the helper used to check is satisfied, and the gesture still goes to the
// cover: before this, that returned no error at all, and the test that depended on it carried on
// green over a click that never happened.
func TestClickWhenStillFailsWhenTheClickLandsOnSomethingElse(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	var installed bool
	var topAtCentre string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(installCoveredProbe, &installed),
		// Read before the click, so the case is known to be the one it is about: the cover, not the
		// target, is what sits at the point the mouse will be aimed at.
		chromedp.Evaluate(`(() => {
			const r = document.querySelector("#peart-covered-probe").getBoundingClientRect();
			return document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)?.id ?? "";
		})()`, &topAtCentre),
	); err != nil {
		t.Fatalf("chromedp.Run (set the target up): %v", err)
	}
	if !installed || topAtCentre != "peart-cover" {
		t.Fatalf("the probe was not set up as a covered target (topmost at its centre: %q): this run never "+
			"reached the state it is about", topAtCentre)
	}

	err := browserrun.Run(ctx, ClickWhenStill(coveredProbeSel))

	var clicks int
	if readErr := browserrun.Run(ctx, chromedp.Evaluate(`window.__peartCoveredClicks`, &clicks)); readErr != nil {
		t.Fatalf("reading the target's own click count: %v", readErr)
	}
	if clicks != 0 {
		t.Fatalf("the target counted %d click(s): the cover did not cover it, so this proves nothing", clicks)
	}
	if err == nil {
		t.Fatal("ClickWhenStill returned no error, and the target never received the click: the gesture " +
			"landed on the cover in silence, which is exactly the green-over-nothing this check exists to stop")
	}
	msg := err.Error()
	for _, want := range []string{"ClickWhenStill", coveredProbeSel, "clicked and missed", "peart-cover"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error = %q, want it to contain %q: it has to name the helper, the target, and what "+
				"received the click instead", msg, want)
		}
	}
	for _, other := range []string{"no element ever matched", "never had a box", "refusing clicks",
		"never held still", "was gone by the end"} {
		if strings.Contains(msg, other) {
			t.Errorf("error = %q, want it NOT to say %q: that sentence belongs to a target that was never "+
				"clicked, and this one was", msg, other)
		}
	}
}

// installLabelledCheckbox is the arrival a hit test would call a miss. The checkbox's own centre is
// covered by a sibling inside the same <label>, which is how a styled checkbox is usually built: the
// mouse lands on the sibling, the label activates the input, and the input receives a click of its
// own. import_findings_test.go's select-all is this shape.
const installLabelledCheckbox = `(() => {
	document.querySelector("#peart-label-probe")?.remove();
	const label = document.createElement("label");
	label.id = "peart-label-probe";
	label.style.cssText = "position:fixed;top:60px;left:60px;width:160px;height:40px;z-index:99999;display:block";
	const box = document.createElement("input");
	box.type = "checkbox";
	box.id = "peart-check-probe";
	box.style.cssText = "position:absolute;top:10px;left:10px;width:20px;height:20px;margin:0";
	const face = document.createElement("span");
	face.id = "peart-check-face";
	face.style.cssText = "position:absolute;top:0;left:0;width:40px;height:40px;z-index:1;background:#4443";
	label.append(box, face);
	document.body.append(label);
	return true;
})()`

// TestClickWhenStillAcceptsAClickThatArrivesThroughItsLabel is the other side of the same contract:
// the check is about the target receiving the click, not about the target being topmost at the point.
// Written against the helper that would have got this wrong, a hit test on the point, it fails.
func TestClickWhenStillAcceptsAClickThatArrivesThroughItsLabel(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var installed, checkedBefore, checkedAfter bool
	var topAtCentre string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(installLabelledCheckbox, &installed),
		chromedp.Evaluate(`(() => {
			const r = document.querySelector("#peart-check-probe").getBoundingClientRect();
			return document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)?.id ?? "";
		})()`, &topAtCentre),
		chromedp.Evaluate(`document.querySelector("#peart-check-probe").checked`, &checkedBefore),
		ClickWhenStill("#peart-check-probe"),
		chromedp.Evaluate(`document.querySelector("#peart-check-probe").checked`, &checkedAfter),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !installed || topAtCentre != "peart-check-face" {
		t.Fatalf("the checkbox's centre is not covered by its sibling (topmost there: %q): this run never "+
			"reached the state it is about", topAtCentre)
	}
	if checkedBefore {
		t.Fatal("the checkbox started checked, so a change of state could not be told from none")
	}
	if !checkedAfter {
		t.Error("the checkbox did not change state: the click never reached it, through its label or at all")
	}
}

// movingProbeSel is a target that leaves the point the click was aimed at, after the wait has
// already found it still. The backdrop is not decoration: without it the release lands on whatever
// findings.html has at that point, and a link there would navigate, which clickAndConfirm reads as a
// click that did something and accepts.
const movingProbeSel = "#peart-moving-probe"

// installMovingProbe is the reflow of task THE-MISSED-CLICK-SAYS-WHETHER-IT-MOVED reduced to its
// mechanism: a target that is there, sized, enabled and perfectly still until the gesture starts, and
// somewhere else by the time the gesture finishes.
//
// It moves on mousedown, which is a deliberate simplification and the reason it is deterministic. On
// the runner the target moves because a neighbouring card's own read landed between chromedp's box
// model request and its mouse event, two round trips with a network answer's worth of room between
// them; waiting for that window from the page would be racing it. Moving on mousedown puts the move
// inside the gesture instead, so the release lands elsewhere and no click event ever reaches the
// target. What the instrument under test reads is the same in both: the target's box at the moment of
// failure is not the box the wait last saw.
const installMovingProbe = `(() => {
	document.querySelector("#peart-moving-probe")?.remove();
	document.querySelector("#peart-moving-backdrop")?.remove();
	window.__peartMovingClicks = 0;
	const backdrop = document.createElement("div");
	backdrop.id = "peart-moving-backdrop";
	backdrop.style.cssText = "position:fixed;top:0;left:0;right:0;bottom:0;z-index:99990";
	const target = document.createElement("button");
	target.id = "peart-moving-probe";
	target.textContent = "moving";
	target.style.cssText = "position:fixed;top:60px;left:60px;width:140px;height:40px;z-index:99998";
	target.addEventListener("click", () => { window.__peartMovingClicks++; });
	target.addEventListener("mousedown", () => { target.style.top = "420px"; });
	document.body.append(backdrop, target);
	return true;
})()`

// boxNow reads one element's box the way settle.go's own probes do, so a value this test asserts on
// is the same string the helper would have produced.
func boxNow(sel string) string {
	return fmt.Sprintf(`(() => {
		const el = document.querySelector(%q);
		if (!el) return "";
		const r = el.getBoundingClientRect();
		return [r.top, r.left, r.width, r.height].map(Math.round).join(":");
	})()`, sel)
}

// stillPosFor reads what the stillness wait last recorded for one selector, which is the other half
// of what the refusal has to name.
func stillPosFor(sel string) string {
	return fmt.Sprintf(`(window.__peartStillPos || {})[%q] ?? ""`, sel)
}

// TestMissedClickSaysWhetherTheTargetMoved is task THE-MISSED-CLICK-SAYS-WHETHER-IT-MOVED's own
// contract. Both cases are a click that never reached its target, and before this they ended in the
// same sentence: the receiver was named and nothing said whether the target was still where the wait
// had seen it. A receiver that changes between runs of the same test, which is how this arrived, is
// the signature of the second case, and the first sentence sent whoever read it looking for an
// overlay that was not there.
//
// Two targets and not one read twice: a helper that always reported the same cause would satisfy a
// single case, and that is exactly the mutation this test has to reprove.
func TestMissedClickSaysWhetherTheTargetMoved(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	tests := []struct {
		name    string
		install string
		sel     string
		clicks  string
		// wantMoved says which of the two the case is, which decides both the sentence it must carry
		// and whether the two boxes must differ.
		wantMoved bool
		want      []string
		absent    []string
	}{
		{
			name:      "something static covers the target",
			install:   installCoveredProbe,
			sel:       coveredProbeSel,
			clicks:    "window.__peartCoveredClicks",
			wantMoved: false,
			want:      []string{"the target did not move", "something is over the target at that point"},
			absent:    []string{"the target moved after the wait looked at it"},
		},
		{
			name:      "the target leaves the point the click was aimed at",
			install:   installMovingProbe,
			sel:       movingProbeSel,
			clicks:    "window.__peartMovingClicks",
			wantMoved: true,
			want: []string{"the target moved after the wait looked at it",
				"the click went to coordinates the element had already left"},
			absent: []string{"the target did not move", "something is over the target at that point"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()

			var installed bool
			var topAtCentre, boxBefore string
			if err := browserrun.Run(ctx,
				LoginAs(app.BaseURL(), app.Demo.Admin),
				chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
				chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
				chromedp.Evaluate(tt.install, &installed),
				// Read before the click, so each case is known to have started as the one it is about:
				// the moving target is topmost at its own centre, and the covered one is not.
				chromedp.Evaluate(fmt.Sprintf(`(() => {
					const r = document.querySelector(%q).getBoundingClientRect();
					return document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)?.id ?? "";
				})()`, tt.sel), &topAtCentre),
				chromedp.Evaluate(boxNow(tt.sel), &boxBefore),
			); err != nil {
				t.Fatalf("chromedp.Run (set the target up): %v", err)
			}
			if !installed {
				t.Fatal("the probe was never installed: this case never reached the state it is about")
			}
			coveredAtStart := topAtCentre != strings.TrimPrefix(tt.sel, "#")
			if coveredAtStart == tt.wantMoved {
				t.Fatalf("topmost at the target's centre is %q, which is the wrong starting state for this "+
					"case: a moving target has to start uncovered, and a covered one covered", topAtCentre)
			}

			err := browserrun.Run(ctx, ClickWhenStill(tt.sel))

			var clicks int
			var boxAfter, stillSaw string
			if readErr := browserrun.Run(ctx,
				chromedp.Evaluate(tt.clicks, &clicks),
				chromedp.Evaluate(boxNow(tt.sel), &boxAfter),
				chromedp.Evaluate(stillPosFor(tt.sel), &stillSaw),
			); readErr != nil {
				t.Fatalf("reading the target's own state after the click: %v", readErr)
			}
			if clicks != 0 {
				t.Fatalf("the target counted %d click(s), so the gesture arrived and this case proves "+
					"nothing about a click that did not", clicks)
			}
			if err == nil {
				t.Fatal("ClickWhenStill returned no error over a click that never reached its target")
			}
			msg := err.Error()

			// The state the case is about, measured and not assumed: the box the wait saw differs from
			// the box at failure in one case and not in the other. Without this, a helper that reported
			// "it moved" whenever it felt like it could still satisfy the phrase assertions below.
			if moved := boxAfter != stillSaw; moved != tt.wantMoved {
				t.Fatalf("the wait last saw %q and the box after the failure is %q (moved=%v), want moved=%v: "+
					"this run is not the case it is about", stillSaw, boxAfter, moved, tt.wantMoved)
			}
			if boxBefore != stillSaw {
				t.Errorf("the wait recorded %q but the target's box before the click was %q: the reading the "+
					"refusal names is not the one the wait took", stillSaw, boxBefore)
			}

			if !strings.Contains(msg, "ClickWhenStill") || !strings.Contains(msg, tt.sel) {
				t.Errorf("error = %q, want it to name the helper and the selector", msg)
			}
			if !strings.Contains(msg, "clicked and missed") {
				t.Errorf("error = %q, want it to keep saying %q: both causes are the same failure", msg,
					"clicked and missed")
			}
			for _, want := range tt.want {
				if !strings.Contains(msg, want) {
					t.Errorf("error = %q, want it to say %q", msg, want)
				}
			}
			for _, other := range tt.absent {
				if strings.Contains(msg, other) {
					t.Errorf("error = %q, want it NOT to say %q: that sentence belongs to the other cause, so "+
						"this message does not tell them apart", msg, other)
				}
			}
			// Criterion 2, and the reason it is asserted on values rather than on a phrase: the sentence
			// has to carry the two readings someone would compare by hand.
			if !strings.Contains(msg, stillSaw) {
				t.Errorf("error = %q, want it to name %q, the box the wait last saw", msg, stillSaw)
			}
			if !strings.Contains(msg, boxAfter) {
				t.Errorf("error = %q, want it to name %q, the box at the moment of failure", msg, boxAfter)
			}
		})
	}
}
