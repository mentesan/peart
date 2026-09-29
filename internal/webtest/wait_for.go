// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// awaitPromiseInWaitFor makes every evaluation await a promise the expression may return. chromedp.Poll
// did this by itself, and several of the conditions converted to WaitFor are async -- they ask the API
// rather than the DOM. Harmless for an expression that returns a plain value.
func awaitPromiseInWaitFor(p *runtime.EvaluateParams) *runtime.EvaluateParams {
	return p.WithAwaitPromise(true)
}

// waitForInterval is the gap between two questions to the page. Explicit, and not chromedp.Poll's own
// requestAnimationFrame default: a wait that asks on every frame is asking about paint, and what these
// waits are about is an answer arriving -- usually from a request, which no number of frames brings
// closer.
const waitForInterval = 100 * time.Millisecond

// WaitFor waits until expr reports done, asking from the Go side every waitForInterval, for at most
// waitHelperLimit. expr is a JS expression that evaluates to {done: boolean, seen: any}. On giving up
// it returns an error naming what, the limit, and the last seen value as JSON.
//
// Asked from here rather than run in the page, which is the difference that matters and the reason
// chromedp.Poll cannot do this job: Poll runs inside an execution context and dies with it, so a wait
// for anything a navigation produces fails with "Inspected target navigated or closed" instead of
// waiting (docs/browser-test-conventions.md). Here, an evaluation that fails because the document is
// being replaced is a reason to ask again -- pageWasReplaced names those errors -- and any other error
// is the test's answer, returned at once with what in it rather than after the whole limit.
//
// seen is what the wait was looking at when it gave up, and it is the whole point: a wait that can
// only say "it never became true" sends the next reader to instrument the page by hand, which is the
// work this package has spent several tasks removing. Give it the state that tells the ways of failing
// apart -- draftCreationSteps hands back nine fields, and it was that dump that found a product defect
// nobody had a hypothesis for.
//
// The limit is waitHelperLimit, the package's own, never a number of this caller's choosing: how long
// a wait may hold a test is a rule of the package (see that variable's own comment), and fourteen
// private deadlines had already grown around chromedp's own per-poll timeout option before this
// existed. The guard in the Makefile is what keeps a fifteenth from appearing.
func WaitFor(what, expr string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(waitHelperLimit)
		answered := false
		last := json.RawMessage("null")
		for time.Now().Before(deadline) {
			var got struct {
				Done bool            `json:"done"`
				Seen json.RawMessage `json:"seen"`
			}
			err := chromedp.Evaluate(expr, &got, awaitPromiseInWaitFor).Do(ctx)
			switch {
			case err == nil:
				answered = true
				if len(got.Seen) > 0 {
					last = got.Seen
				}
				if got.Done {
					return nil
				}
			case pageWasReplaced(err):
				// The document went away under the question: that would be the answer changing, not a
				// failure. Carried because the contract asks for it, and reported as unproven: no
				// evaluation across a page-initiated navigation has ever failed here, asking every
				// millisecond as well as every tenth of a second, five runs each. chromedp.Evaluate
				// resolves the new execution context itself, so what tore chromedp.Poll down never
				// reaches this caller. If an evaluation had failed and this branch had not matched it,
				// the default below would have returned it and the navigation test would be red -- it is
				// green, so nothing failed at all (task WAITS-GIVE-UP-SAYING-WHAT-THEY-SAW).
			default:
				return fmt.Errorf("webtest: waiting for %s: %w", what, err)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(waitForInterval):
			}
		}
		if !answered {
			return fmt.Errorf("webtest: waiting for %s gave up after %s: no evaluation ever answered",
				what, waitHelperLimit)
		}
		return fmt.Errorf("webtest: waiting for %s gave up after %s: last seen %s", what, waitHelperLimit, last)
	})
}
