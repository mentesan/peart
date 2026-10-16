// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// gestureEffectInterval is how often the page is asked whether the gesture's effect landed, and
// gesturesPerDispatch is how many of those questions one dispatch gets before the next one. The
// product is the retry cadence, about a quarter second, which keeps a healthy run at one dispatch
// and a failing one under a hundred rather than two hundred.
const (
	gestureEffectInterval = 80 * time.Millisecond
	gestureEffectAsks     = 3
)

// keyboardGestureState is one dispatch's outcome: whether the target existed, and whether the event
// reached a capture-phase listener armed on it a moment earlier.
type keyboardGestureState struct {
	Present bool `json:"present"`
	Arrived bool `json:"arrived"`
}

// PressKeyUntil dispatches a synthetic keydown of key on target and waits until effect reports done,
// re-dispatching while it waits, for at most waitHelperLimit. effect is a JS expression evaluating to
// {done: boolean, seen: any}, the same shape WaitFor takes, and seen is what the failure carries.
//
// It waits for the effect and never for the event's arrival, and that distinction is the whole point.
// An event that arrives and produces nothing is exactly what the 2026-10-16 load arm measured: four
// identical failures with the component mounted, _assetName holding the typed name, and
// _showAssetForm still false after twenty seconds (task THE-GESTURE-SAYS-WHAT-IT-LEFT-BEHIND).
// Confirming arrival, which is what ClickWhenStill does for a click, would have called that a success.
//
// Arrival is still measured, because it is what tells the two remaining mechanisms apart on the next
// occurrence: dispatches that arrive and produce no effect point at the product, dispatches that never
// arrive point at the harness aiming at an element that is not the live one. The failure names both
// counts so that the next reader does not need another measuring round.
//
// Repetition is counted and reported, never absorbed. On success after more than one dispatch the
// count goes to the test log, because the belief that only the synthetic sequence loses the race (a
// human cannot press Enter inside a microtask of the previous keystroke) is an argument and not a
// measurement. A number appearing on an idle machine is what would falsify it.
//
// The gesture must be idempotent. This re-dispatches, so a handler that counts, appends or toggles
// would be exercised differently from how a person exercises it; the two callers here write one
// boolean property and are idempotent by construction.
func PressKeyUntil(t *testing.T, what, target, key, effect string) chromedp.Action {
	t.Helper()
	dispatch := fmt.Sprintf(`(() => {
		const el = document.querySelector(%s);
		if (!el) return { present: false, arrived: false };
		let arrived = false;
		const mark = () => { arrived = true; };
		el.addEventListener("keydown", mark, { capture: true });
		try {
			el.dispatchEvent(new KeyboardEvent("keydown", {
				key: %s, bubbles: true, cancelable: true,
			}));
		} finally {
			el.removeEventListener("keydown", mark, { capture: true });
		}
		return { present: true, arrived };
	})()`, strconv.Quote(target), strconv.Quote(key))

	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(waitHelperLimit)
		var dispatched, arrived, absent int
		last := json.RawMessage("null")
		for time.Now().Before(deadline) {
			var got keyboardGestureState
			if err := chromedp.Evaluate(dispatch, &got).Do(ctx); err != nil {
				return fmt.Errorf("webtest: %s: dispatching %s on %q: %w", what, key, target, err)
			}
			dispatched++
			switch {
			case !got.Present:
				absent++
			case got.Arrived:
				arrived++
			}
			for ask := 0; ask < gestureEffectAsks; ask++ {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(gestureEffectInterval):
				}
				var answer struct {
					Done bool            `json:"done"`
					Seen json.RawMessage `json:"seen"`
				}
				err := chromedp.Evaluate(effect, &answer, awaitPromiseInWaitFor).Do(ctx)
				if err != nil {
					if pageWasReplaced(err) {
						continue
					}
					return fmt.Errorf("webtest: %s: reading the effect of %s on %q: %w", what, key, target, err)
				}
				if len(answer.Seen) > 0 {
					last = answer.Seen
				}
				if answer.Done {
					if dispatched > 1 {
						t.Logf("webtest: %s landed after %d dispatches of %s on %q (%d arrived, %d found no"+
							" element); one is the healthy count, so this line is the measurement that says"+
							" repetition is real", what, dispatched, key, target, arrived, absent)
					}
					return nil
				}
			}
		}
		return fmt.Errorf("webtest: %s: %d dispatch(es) of %s on %q, %d arrived at the element and %d found"+
			" no element, and the effect never came within %s: last seen %s",
			what, dispatched, key, target, arrived, absent, waitHelperLimit, last)
	})
}
