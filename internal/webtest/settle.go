package webtest

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/chromedp/chromedp"
)

// waitHelperLimit is how long any wait helper in this package may hold a test before giving up and
// saying what it saw.
//
// One value for the three of them (this, WaitForDocumentLang and WaitForLocationContaining, which
// already used exactly this number) because the rule being set is not about clicking or about
// navigating: it is "a wait says what it was waiting for, and does it before the test's own deadline
// turns the report into a bare timeout". A second number would only invite a third.
//
// Comfortably under BrowserTestTimeout, which stays at sixty seconds: the helper has to lose the race
// to the test deadline, or the report goes back to naming the gesture after the one that failed. And
// comfortably over anything a settling control legitimately takes, so this narrows the diagnosis
// without ever deciding a test (task DRAWER-CLICKS-SETTLE-AND-WAITS-NAME-THEMSELVES).
//
// One value for every wait in this package, and the comment above meant it: a second number invited a
// third within days, so 5s, 8s, 10s, 15s and 30s deadlines that had grown in six files now read this
// one (task WEBTEST-NO-BARE-CLICK). Waits that keep their own shape keep it -- waitForRows and
// waitChipCodes still hand the last reading back to the assertion rather than failing for themselves,
// which is how their failures name what was on screen. What is shared is the number, because how long
// a wait may hold a test is a rule of the package and not of each helper.
//
// A var rather than a const because the proofs that a helper gives up saying what it saw shorten it
// and put it back with t.Cleanup, which costs two seconds instead of twenty. That is safe only while
// no test in this package calls t.Parallel(): the day one does, this becomes a data race, and the
// limit has to be threaded through instead of reached for.
var waitHelperLimit = 20 * time.Second

// clickSettleInterval is the gap between two questions about the same element, never a stand-in for
// one. Explicit because chromedp polls on requestAnimationFrame by default, and two frames sixteen
// milliseconds apart both fall inside the network wait whose response is what moves the element.
const clickSettleInterval = 100 * time.Millisecond

// settleState is what one look at the target found. The four states are the four reasons a click
// would be lost, and each of them fails with its own sentence: which one it was is the whole
// diagnostic value of this helper.
type settleState struct {
	State    string `json:"state"`
	Box      string `json:"box"`
	Previous string `json:"previous"`
}

// ClickWhenStill clicks the element sel names, but only once it has held the same position and size
// for two consecutive samples a tenth of a second apart.
//
// It exists because chromedp's own Click reads the element's box model and then dispatches a mouse
// event at those coordinates, as two separate round trips: anything that reflows the page in between
// sends the click to whatever now occupies that point, and the gesture is lost in silence. The test
// then fails at whatever it waited for next, sixty seconds later, naming a deadline instead of the
// click that never landed -- which is how this arrived, as three "flaky" browser tests around the
// Techniques card, and how task DIALOG-TRIGGER-CLICK-LANDS later measured it directly: the mouse
// event arrived, on the drawer body, at the point the trigger had occupied a moment earlier.
//
// Waiting for the element to be visible is not protection, because on these screens it is visible in
// the layout that precedes the one the test means to act on. The Techniques card is rendered by the
// read-only finding view as well as by the editing one, so its own "link a technique" button is
// already there, two hundred pixels lower, while the editor is still switching; the cockpit's own
// "create finding" button sits under a findings list that is still loading. Both were measured
// moving between the wait and the click.
//
// Two identical samples is a settled state and not a timed guess: it cannot be true while the
// element is still moving, and it becomes true as soon as it stops. A disabled control is the same
// pathology arriving by another door (task BROWSER-WAITS-MATCH-ASSERTIONS): it is visible and
// perfectly still, so a wait on visibility alone is satisfied at once, and the browser swallows the
// click without an error. Both spellings are refused -- the `disabled` property, and
// aria-disabled="true" for controls that are not form elements.
//
// When the target never settles, this says which of the four things it saw last, in its own name,
// within waitHelperLimit. That is a narrowing of the diagnosis and never a weakened assertion: an
// element that never settles, never appears or never enables still fails the test, only sooner and
// by its own selector instead of by the deadline of whatever came next.
func ClickWhenStill(sel string) chromedp.Tasks {
	return chromedp.Tasks{waitUntilStill(sel), chromedp.Click(sel, chromedp.ByQuery)}
}

// waitUntilStill is ClickWhenStill's own wait, split out so the click stays one line and the failure
// has one place to be written.
func waitUntilStill(sel string) chromedp.Action {
	quoted := strconv.Quote(sel)
	probe := `(() => {
	  const seen = (window.__peartStillPos = window.__peartStillPos || {});
	  const el = document.querySelector(` + quoted + `);
	  if (!el) { delete seen[` + quoted + `]; return JSON.stringify({ state: "absent" }); }
	  if (el.disabled === true || el.getAttribute("aria-disabled") === "true") {
	    delete seen[` + quoted + `];
	    return JSON.stringify({ state: "disabled" });
	  }
	  const r = el.getBoundingClientRect();
	  const now = [r.top, r.left, r.width, r.height].map(Math.round).join(":");
	  if (r.width === 0 || r.height === 0) {
	    delete seen[` + quoted + `];
	    return JSON.stringify({ state: "sizeless", box: now });
	  }
	  const was = seen[` + quoted + `];
	  seen[` + quoted + `] = now;
	  return JSON.stringify({ state: was === now ? "still" : "moving", box: now, previous: was ?? "(first look)" });
	})()`

	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(waitHelperLimit)
		var last settleState
		for time.Now().Before(deadline) {
			var raw string
			if err := chromedp.Evaluate(probe, &raw).Do(ctx); err == nil {
				if err := json.Unmarshal([]byte(raw), &last); err != nil {
					return fmt.Errorf("webtest: ClickWhenStill(%s): unreadable probe answer %q: %w", quoted, raw, err)
				}
				if last.State == "still" {
					return nil
				}
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(clickSettleInterval):
			}
		}
		return fmt.Errorf("webtest: ClickWhenStill(%s) gave up after %s: %s", quoted, waitHelperLimit, last.describe())
	})
}

// describe is the sentence that tells this failure from the other three. Each names the state by a
// word none of the others use, so a run's log can be grepped for one of them.
func (s settleState) describe() string {
	switch s.State {
	case "absent":
		return "no element ever matched that selector, so the click had no target at all"
	case "disabled":
		return "the element was there and refusing clicks the whole time (disabled, or aria-disabled=\"true\"): " +
			"the browser would have swallowed the gesture without an error"
	case "sizeless":
		return fmt.Sprintf("the element matched but never had a box to click: %s (top:left:width:height)", s.Box)
	case "moving":
		return fmt.Sprintf("the element never held still: last box %s, the one before it %s -- clicking would "+
			"have dispatched at coordinates the element had already left", s.Box, s.Previous)
	default:
		return "the page never answered the question at all, so nothing is known about the element"
	}
}
