// SPDX-License-Identifier: AGPL-3.0-only

package browserrun

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// sleeper is an action that takes a known amount of time and succeeds, so the trail in the error has
// something real to carry and the test can tell "the ninth stalled" from "the eight before it did".
type sleeper time.Duration

func (s sleeper) Do(ctx context.Context) error {
	select {
	case <-time.After(time.Duration(s)):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// staller never returns until the context is done, which is what a wait for a selector that never
// appears does, without needing a browser to do it.
type staller struct{}

func (staller) Do(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

// TestRunNamesTheActionInFlight is criteria 1 and 2 of task
// THE-ACTION-IN-FLIGHT-NAMES-ITSELF-AT-THE-DEADLINE, in the shape
// TestClickWhenStillSaysWhatItSawWhenItGivesUp established: a block of several actions where the one
// that hangs is neither the first nor the last, under a short deadline, asserting on what the
// failure says rather than that it happened.
//
// No browser here, and that is deliberate: chromedp.Run against a context with no allocator never
// reaches the actions at all, so this drives Run's own loop through the same ActionFunc the real
// path uses, with the executor supplied by the enclosing chromedp.Run in production and irrelevant
// to actions that only watch the clock.
func TestRunNamesTheActionInFlight(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	err := runLoop(ctx,
		sleeper(10*time.Millisecond),
		sleeper(10*time.Millisecond),
		staller{},
		sleeper(10*time.Millisecond),
	)
	if err == nil {
		t.Fatal("the block finished, so the stalling action did not stall and nothing below is measured")
	}

	// The position, one-based, and the total: this is the datum the family has been missing.
	if !strings.Contains(err.Error(), "action 3 of 4") {
		t.Errorf("the error does not name the position and total:\n%v", err)
	}
	// The Go type, which is what tells a Navigate from a WaitVisible in a block of fifteen.
	if !strings.Contains(err.Error(), "browserrun.staller") {
		t.Errorf("the error does not name the type of the action in flight:\n%v", err)
	}
	// A time in flight compatible with the deadline: the action was still running when it blew, so
	// it has to read as most of the 300ms rather than as a few.
	if !strings.Contains(err.Error(), "failed after 2") && !strings.Contains(err.Error(), "failed after 3") {
		t.Errorf("the error does not carry a time in flight compatible with the 300ms deadline:\n%v", err)
	}
	// The trail, which is what separates "the third stalled" from "the two before it were slow".
	if !strings.Contains(err.Error(), "completed before it:") {
		t.Errorf("the error carries no trail of the actions that finished:\n%v", err)
	}
	if !strings.Contains(err.Error(), "1 browserrun.sleeper") {
		t.Errorf("the trail does not name the completed actions:\n%v", err)
	}

	// Criterion 2: wrapped, never replaced. Everything that reads the cause still reads it.
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("errors.Is(err, context.DeadlineExceeded) is false, so the wrapping lost the cause:\n%v", err)
	}
}

// TestRunReturnsNilWhenEveryActionSucceeds is the fence: an instrumentation that failed clean blocks
// would be worse than no instrumentation.
func TestRunReturnsNilWhenEveryActionSucceeds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := runLoop(ctx, sleeper(time.Millisecond), sleeper(time.Millisecond)); err != nil {
		t.Errorf("runLoop = %v, want nil", err)
	}
}

// TestTheTrailIsTrimmed pins the limit, so one failure stays one readable line even in a block of
// fifteen, and says how many it dropped rather than quietly showing fewer.
func TestTheTrailIsTrimmed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()

	actions := make([]chromedp.Action, 0, trailLimit+3)
	for i := 0; i < trailLimit+2; i++ {
		actions = append(actions, sleeper(time.Millisecond))
	}
	actions = append(actions, staller{})

	err := runLoop(ctx, actions...)
	if err == nil {
		t.Fatal("the block finished, so nothing below is measured")
	}
	if !strings.Contains(err.Error(), "2 earlier omitted") {
		t.Errorf("the trail does not say how many it dropped:\n%v", err)
	}
}

// runLoop is Run's own loop without the chromedp.Run wrapper around it, which is what lets these
// tests drive it with no browser and no allocator. The wrapper is what supplies the executor in
// production, and it is exercised by every browser test in the three suites; what is worth testing
// here is the accounting, and that is this.
func runLoop(ctx context.Context, actions ...chromedp.Action) error {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return runActions(ctx, actions)
	}).Do(ctx)
}
