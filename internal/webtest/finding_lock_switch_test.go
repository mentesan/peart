// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// lockRequestCounter counts the lock requests the page makes, by method, for one finding. The edit
// lock is a server-side resource, so what matters is what left the browser, not what the screen shows.
type lockRequestCounter struct {
	mu     sync.Mutex
	counts map[string]int
	suffix string
}

func countLockRequests(ctx context.Context, findingID string) *lockRequestCounter {
	return newRequestCounter(ctx, "/findings/"+findingID+"/lock")
}

// newRequestCounter counts requests by method for whatever path suffix it is given.
func newRequestCounter(ctx context.Context, suffix string) *lockRequestCounter {
	c := &lockRequestCounter{counts: map[string]int{}, suffix: suffix}
	chromedp.ListenTarget(ctx, func(ev any) {
		sent, ok := ev.(*network.EventRequestWillBeSent)
		if !ok || !strings.HasSuffix(sent.Request.URL, c.suffix) {
			return
		}
		c.mu.Lock()
		c.counts[sent.Request.Method]++
		c.mu.Unlock()
	})
	return c
}

func (c *lockRequestCounter) count(method string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[method]
}

// settleFor gives a request that should not happen the time to happen anyway, and returns the count
// either way: asserting "no second acquire" the instant after the click would also pass while the
// request was still being made.
func (c *lockRequestCounter) settleFor(method string, d time.Duration) chromedp.Action {
	return chromedp.ActionFunc(func(context.Context) error {
		time.Sleep(d)
		_ = c.count(method)
		return nil
	})
}

// lockHeldBy reports who holds findingID's lock right now, read from the store rather than the page:
// "" when it is free.
func lockHeldBy(t *testing.T, app *App, findingID string) string {
	t.Helper()
	lock, err := app.Store.GetLock(context.Background(), app.Demo.EngagementID, findingID)
	if errors.Is(err, store.ErrNotFound) {
		return ""
	}
	if err != nil {
		t.Fatalf("GetLock: %v", err)
	}
	return lock.UserID
}

// waitLockFree polls the store until findingID's lock is gone, and reports who still holds it if it
// never is -- the defect this task fixes, named, instead of a test that times out somewhere else.
func waitLockFree(t *testing.T, app *App, findingID string) string {
	t.Helper()
	deadline := time.Now().Add(waitHelperLimit)
	for {
		holder := lockHeldBy(t, app, findingID)
		if holder == "" || time.Now().After(deadline) {
			return holder
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// requireSecondSessionCanEdit is criterion 3 of task LOCK-LEFT-BEHIND-ON-SWITCH, and the shape the
// defect takes for a real user: another pentester in the same installation opens the finding that was
// left and is told someone else is editing it, for the whole TTL, while nobody is.
func requireSecondSessionCanEdit(t *testing.T, app *App, findingID string) {
	t.Helper()
	_, err := app.Store.AcquireLock(
		context.Background(), app.Demo.EngagementID, findingID, app.Demo.Pentester.UserID, time.Minute)
	if err != nil {
		t.Errorf("a second session cannot edit the finding that was left: %v", err)
	}
}

// openAndEdit opens a finding from the findings screen and starts editing it, which takes its lock.
func openAndEdit(t *testing.T, app *App, findingID string) chromedp.Tasks {
	t.Helper()
	return chromedp.Tasks{
		clickFindingRow(t, app, findingID),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-finding-save", chromedp.ByQuery),
	}
}

// TestEditIsRefusedWhileTheFindingIsBeingLeft covers the first half of the fix, the cause: while the
// host is resolving the edit of the finding being left -- a release request, and a save before it if
// there is a draft -- that finding is still on screen with its own Editar button. Clicking it took a
// lock on a finding the application was already leaving, and nothing released it.
//
// The release is held at the network layer, so the window lasts as long as the test needs instead of
// the milliseconds a click has to hit by luck. What is asserted is the request that must not be made:
// exactly one acquire for the whole run, the one that started the edit.
func TestEditIsRefusedWhileTheFindingIsBeingLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	left := app.Demo.FindingID[domain.SeverityHigh]
	next := app.Demo.FindingID[domain.SeverityLow]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)
	locks := countLockRequests(ctx, left)

	var disabledWhileLeaving bool
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openAndEdit(t, app, left),
		chromedp.ActionFunc(func(context.Context) error {
			if holder := lockHeldBy(t, app, left); holder != app.Demo.Admin.UserID {
				t.Fatalf("lock holder after starting to edit = %q, want the admin: the window this test is "+
					"about never opened", holder)
			}
			return nil
		}),

		hold.holdPatterns([]*fetch.RequestPattern{{URLPattern: "*/api/v1/findings/" + left + "/lock*"}}),
		clickFindingRow(t, app, next),
		hold.waitPausedN(1),
		// The click the defect came in through, now that the switch is under way and stuck.
		chromedp.Evaluate(`(() => {
			const button = document.querySelector(".peart-finding-edit");
			if (!button) return false;
			button.click();
			return button.disabled;
		})()`, &disabledWhileLeaving),
		// And the same refusal for the entrances that do not go through that button: the editor starts
		// editing from its own auto-edit path and from a refused publish, neither of which a disabled
		// button stops.
		// Not awaited: the acquire this must not make would be held by the interception above, so waiting
		// on the call would hang instead of reporting the request it made.
		chromedp.Evaluate(`(() => { document.querySelector("peart-finding-editor")._startEditing(); return true; })()`,
			nil),
		locks.settleFor("POST", 500*time.Millisecond),

		hold.release(),
		hold.waitReleasedFinished(),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !disabledWhileLeaving {
		t.Error("the Editar button of the finding being left is still enabled during the switch")
	}
	if got := locks.count("POST"); got != 1 {
		t.Errorf("%d acquire requests for the finding being left, want 1 -- the edit that started this "+
			"test. A second one is a lock taken on a finding the application was already leaving", got)
	}
	if holder := waitLockFree(t, app, left); holder != "" {
		t.Errorf("the finding left is still locked by %q after the switch", holder)
	}
	requireSecondSessionCanEdit(t, app, left)
}

// TestSwitchingReleasesALockStillInHand covers the second half, the net: the host resolved the edit
// and its release failed, so the lock is still on the server when the id changes. willUpdate used to
// assume there was nothing left to release and dropped it, leaving the finding locked for the whole
// TTL.
//
// The failure is produced at the network layer, on the release stopEditing makes, which is the same
// thing a dropped connection does. The assertions are the server's: the lock was held, it is gone
// afterwards, and another session can take it.
func TestSwitchingReleasesALockStillInHand(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	left := app.Demo.FindingID[domain.SeverityHigh]
	next := app.Demo.FindingID[domain.SeverityLow]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	var heldBeforeSwitch, switchedTo string
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openAndEdit(t, app, left),
		chromedp.ActionFunc(func(context.Context) error {
			heldBeforeSwitch = lockHeldBy(t, app, left)
			return nil
		}),

		// The release stopEditing is about to make fails, the way a dropped connection makes it fail.
		hold.holdPatterns([]*fetch.RequestPattern{{URLPattern: "*/api/v1/findings/" + left + "/lock*"}}),
		clickFindingRow(t, app, next),
		hold.waitPausedN(1),
		hold.fail(),
		// The switch itself must go through regardless: the release is not on its critical path.
		chromedp.Poll(`document.querySelector("peart-finding-editor")?.findingId === "`+next+`"`, nil),
		chromedp.Evaluate(`document.querySelector("peart-finding-editor").findingId`, &switchedTo),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if heldBeforeSwitch != app.Demo.Admin.UserID {
		t.Fatalf("lock holder before the switch = %q, want the admin: a lock that was never held cannot "+
			"prove it was released", heldBeforeSwitch)
	}
	if switchedTo != next {
		t.Errorf("the editor is on %q after the switch, want %q", switchedTo, next)
	}
	if holder := waitLockFree(t, app, left); holder != "" {
		t.Errorf("the finding left is still locked by %q, after a release that failed: the switch has to "+
			"try again, since nothing else will before the TTL", holder)
	}
	requireSecondSessionCanEdit(t, app, left)
}

// TestSwitchingWithoutEditingMakesNoLockRequest is the other side of the same rule, and the guard on
// blocking the affordance too widely: a finding that was only read holds nothing, so leaving it must
// not send a release, and the Editar button of the finding arrived at has to work straight away.
func TestSwitchingWithoutEditingMakesNoLockRequest(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	left := app.Demo.FindingID[domain.SeverityHigh]
	next := app.Demo.FindingID[domain.SeverityLow]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	leftLocks := countLockRequests(ctx, left)

	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		clickFindingRow(t, app, left),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		clickFindingRow(t, app, next),
		chromedp.Poll(`document.querySelector("peart-finding-editor")?.findingId === "`+next+`"`, nil),
		// Editing the finding arrived at is the proof the refusal did not outlast the switch.
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-finding-save", chromedp.ByQuery),
		leftLocks.settleFor("DELETE", 300*time.Millisecond),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	for _, method := range []string{"POST", "DELETE"} {
		if got := leftLocks.count(method); got != 0 {
			t.Errorf("%d %s requests on the lock of a finding that was only read, want none", got, method)
		}
	}
	if holder := lockHeldBy(t, app, next); holder != app.Demo.Admin.UserID {
		t.Errorf("lock holder of the finding arrived at = %q, want the admin: editing it right after the "+
			"switch has to work", holder)
	}
	if holder := lockHeldBy(t, app, left); holder != "" {
		t.Errorf("the finding that was only read is locked by %q", holder)
	}
}

// TestEditingTheFindingArrivedAtWorksAfterEditingTheOneLeft is the guard against refusing too widely:
// the refusal lasts exactly as long as the switch, so editing the finding arrived at -- right after
// having edited the one left -- works, and takes its lock.
func TestEditingTheFindingArrivedAtWorksAfterEditingTheOneLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	left := app.Demo.FindingID[domain.SeverityHigh]
	next := app.Demo.FindingID[domain.SeverityLow]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var editDisabledAfterSwitch string
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		openAndEdit(t, app, left),
		clickFindingRow(t, app, next),
		chromedp.Poll(`document.querySelector("peart-finding-editor")?.findingId === "`+next+`"`, nil),
		// Waited for by name and then read back, rather than polled against a deadline of its own: a
		// refusal that outlasts the switch leaves this button disabled forever, and what has to come
		// out of that is the button's state, not that some function never became true. WaitFor gives
		// up saying exactly that, and the read below keeps the assertion that follows unchanged.
		WaitFor("the Editar button of the finding arrived at to stop refusing", `(() => {
			const button = document.querySelector(".peart-finding-edit");
			return {
				done: !!button && button.disabled === false,
				seen: {disabled: button ? button.disabled : "no button"},
			};
		})()`),
		chromedp.Evaluate(`String(document.querySelector(".peart-finding-edit")?.disabled ?? "no button")`,
			&editDisabledAfterSwitch),
	); err != nil {
		t.Fatalf("chromedp.Run (edit, switch, read the button): %v", err)
	}
	// Asserted before editing the finding arrived at, so a refusal that outlasted the switch is reported
	// here rather than as the edit below never starting.
	if editDisabledAfterSwitch != "false" {
		t.Fatalf("the Editar button of the finding arrived at is disabled=%s after the switch, want false: "+
			"the refusal has to end when the switch does", editDisabledAfterSwitch)
	}

	if err := browserrun.Run(ctx, openAndEdit(t, app, next)); err != nil {
		t.Fatalf("chromedp.Run (edit the finding arrived at): %v", err)
	}
	watcher.Assert(t)

	if holder := lockHeldBy(t, app, next); holder != app.Demo.Admin.UserID {
		t.Errorf("lock holder of the finding arrived at = %q, want the admin: the refusal has to end with "+
			"the switch", holder)
	}
	if holder := waitLockFree(t, app, left); holder != "" {
		t.Errorf("the finding left is still locked by %q", holder)
	}
}

// lockRequestSummary is only used when a case fails, to say what the page actually asked for.
func (c *lockRequestCounter) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return fmt.Sprintf("%v on %s", c.counts, c.suffix)
}
