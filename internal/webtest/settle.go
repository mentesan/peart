package webtest

import (
	"strconv"
	"time"

	"github.com/chromedp/chromedp"
)

// ClickWhenStill clicks the element sel names, but only once it has held the same position and size
// for two consecutive samples a tenth of a second apart.
//
// It exists because chromedp's own Click reads the element's box model and then dispatches a mouse
// event at those coordinates, as two separate round trips: anything that reflows the page in between
// sends the click to whatever now occupies that point, and the gesture is lost in silence. The test
// then fails at whatever it waited for next, sixty seconds later, naming a deadline instead of the
// click that never landed -- which is how this arrived, as three "flaky" browser tests around the
// Techniques card.
//
// Waiting for the element to be visible is not protection, because on these screens it is visible in
// the layout that precedes the one the test means to act on. The Techniques card is rendered by the
// read-only finding view as well as by the editing one, so its own "link a technique" button is
// already there, two hundred pixels lower, while the editor is still switching; the cockpit's own
// "create finding" button sits under a findings list that is still loading. Both were measured
// moving between the wait and the click.
//
// Two identical samples is a settled state and not a timed guess: it cannot be true while the
// element is still moving, and it becomes true as soon as it stops. The interval is explicit because
// chromedp polls on requestAnimationFrame by default, and two frames sixteen milliseconds apart both
// fall inside the network wait whose response is what moves the element.
//
// A disabled control is the same patology arriving by another door (task
// BROWSER-WAITS-MATCH-ASSERTIONS): it is visible and perfectly still, so the wait is satisfied at
// once, and the browser swallows the click without an error. The failure then surfaces thirty seconds
// later at whatever came next, naming a deadline instead of the gesture that never happened. Both
// forms are refused here -- the `disabled` property, and aria-disabled="true" for the controls that
// are not form elements -- and the memo of the last position is dropped with them, so a control that
// becomes enabled still has to hold still for two samples before being clicked.
//
// This is a narrowing, never a weakened assertion: an element that never settles, never appears or
// never enables still fails on the enclosing context's own deadline exactly as before.
func ClickWhenStill(sel string) chromedp.Tasks {
	quoted := strconv.Quote(sel)
	still := `(() => {
	  const seen = (window.__peartStillPos = window.__peartStillPos || {});
	  const el = document.querySelector(` + quoted + `);
	  if (!el) { delete seen[` + quoted + `]; return false; }
	  if (el.disabled === true || el.getAttribute("aria-disabled") === "true") {
	    delete seen[` + quoted + `];
	    return false;
	  }
	  const r = el.getBoundingClientRect();
	  if (r.width === 0 || r.height === 0) { delete seen[` + quoted + `]; return false; }
	  const now = [r.top, r.left, r.width, r.height].map(Math.round).join(":");
	  const was = seen[` + quoted + `];
	  seen[` + quoted + `] = now;
	  return was === now;
	})()`
	return chromedp.Tasks{
		chromedp.Poll(still, nil, chromedp.WithPollingInterval(100*time.Millisecond)),
		chromedp.Click(sel, chromedp.ByQuery),
	}
}
