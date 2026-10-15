// SPDX-License-Identifier: AGPL-3.0-only

// Package browserrun runs a block of chromedp actions and, when one of them fails, says which.
//
// It exists because of what a deadline failure in this repository's browser suites looks like
// without it: `chromedp.Run: context deadline exceeded`, pointing at the t.Fatalf that covers a
// block of five to fifteen actions. Twenty-two such failures across fifteen distinct test names in
// thirteen of a hundred and fifty stored gate logs, and three tasks that attacked the family by
// hypothesis, because the one datum that would separate the hypotheses -- which action was in
// flight -- was never recorded. This package records it. It does not fix anything, and the next
// occurrence is still red; it just names the action (task
// THE-ACTION-IN-FLIGHT-NAMES-ITSELF-AT-THE-DEADLINE).
//
// A leaf package, importing chromedp and the standard library and nothing of this project, on the
// model of internal/browserprofile and for the same reason: internal/webtest imports
// internal/httpapi, and the five browser tests of internal/httpapi are in package httpapi rather
// than package httpapi_test, so a helper living in internal/webtest would be a cycle for those
// five.
package browserrun

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

// trailLimit is how many completed actions the error carries. Enough to tell "action 9 stalled for
// 58s" from "the eight before it spent 58s between them", which is the distinction the whole thing
// is for, and few enough that one failure stays one readable line.
const trailLimit = 6

// Run runs actions in order against ctx, exactly as chromedp.Run does, and returns the first error
// with the failing action named.
//
// Same semantics as chromedp.Run: one context, no new deadline, no limit of its own, nothing
// retried. This is instrumentation, and an action behaves here as it behaves there.
//
// The loop lives inside a single chromedp.ActionFunc handed to chromedp.Run, and that shape is the
// one thing about this function that is not free to change. chromedp.Run does not execute actions
// against the context it is given: it ensures the target first and then runs them against
// cdp.WithExecutor(ctx, target). A loop calling a.Do(ctx) on the raw context has no executor and
// fails on the first action. Inside the ActionFunc, the context the loop receives already carries
// it.
func Run(ctx context.Context, actions ...chromedp.Action) error {
	return chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		return runActions(ctx, actions)
	}))
}

// runActions is the accounting half, separate from the wrapper so a test can drive it with no
// browser and no allocator: chromedp.Run against a context with no allocator never reaches the
// actions at all, so a test going through Run would measure the allocator and not this.
//
// ctx here is the one the ActionFunc received, which already carries the executor.
func runActions(ctx context.Context, actions []chromedp.Action) error {
	trail := make([]string, 0, len(actions))
	for i, action := range actions {
		began := time.Now()
		err := action.Do(ctx)
		took := time.Since(began)
		if err != nil {
			return fmt.Errorf("action %d of %d (%T) failed after %s%s: %w",
				i+1, len(actions), action, round(took), completed(trail), err)
		}
		trail = append(trail, fmt.Sprintf("%d %T %s", i+1, action, round(took)))
	}
	return nil
}

// completed renders the trail of actions that already finished, newest last, trimmed to trailLimit
// and saying so when it trimmed. Empty when the first action is the one that failed, because "after
// nothing" is noise.
func completed(trail []string) string {
	if len(trail) == 0 {
		return ""
	}
	shown, omitted := trail, 0
	if len(trail) > trailLimit {
		omitted = len(trail) - trailLimit
		shown = trail[len(trail)-trailLimit:]
	}
	prefix := "; completed before it: "
	if omitted > 0 {
		prefix = fmt.Sprintf("; completed before it (%d earlier omitted): ", omitted)
	}
	return prefix + strings.Join(shown, ", ")
}

// round keeps the durations readable: a deadline failure is measured in seconds and a fast action in
// milliseconds, and neither is served by nanoseconds.
func round(d time.Duration) time.Duration {
	if d >= time.Second {
		return d.Round(10 * time.Millisecond)
	}
	return d.Round(time.Millisecond)
}
