// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
)

// TestLeavingThePageReleasesTheLock is task LOCK-RELEASED-ON-LEAVE's own point, and the defect a
// consultant feels most: closing the tab or walking to another screen while editing left the lock
// standing for the whole fifteen-minute TTL, with no colleague able to edit that finding and nothing
// anywhere saying why.
//
// It is also the proof that the request really goes out. The release is a DELETE carrying
// X-CSRF-Token, sent with fetch keepalive from pagehide, and whether this browser sends it under
// those conditions is an assumption until a test navigates away and reads the lock from the server.
func TestLeavingThePageReleasesTheLock(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID[domain.SeverityCritical]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings screen", chromedp.Navigate(
			app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"the overview is there", chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery)},
		Step{"open the finding for editing", OpenFindingForEditing(t, app, findingID)},
	)
	if holder := lockHeldBy(t, app, findingID); holder != app.Demo.Admin.UserID {
		t.Fatalf("the lock is held by %q, want the editing admin: this run never reached the state it "+
			"is about", holder)
	}

	RunSteps(ctx, t,
		Step{"walk away to another screen", chromedp.Navigate(app.BaseURL() + "/index.html")},
		Step{"the other screen is up", chromedp.WaitVisible(".app-sidebar-wordmark", chromedp.ByQuery)},
	)
	watcher.Assert(t)

	if holder := waitLockFree(t, app, findingID); holder != "" {
		t.Errorf("the lock is still held by %q after leaving the page: a colleague cannot edit that "+
			"finding until the TTL expires, and nothing on their screen says why", holder)
	}
	requireSecondSessionCanEdit(t, app, findingID)
}

// TestComingBackFromTheBackForwardCacheDoesNotPretendToHoldTheLock is contract 4. A page restored
// from that cache comes back exactly as it left, including an editor that believed it was editing --
// except the lock was released on the way out.
//
// The choice here is to leave edit mode rather than reacquire: the draft is untouched, since it
// lives in the element's own state that the cache restored with it, and clicking Editar again takes
// the lock through the path that already knows how to show a conflict. Reacquiring on restore would
// fire a request nobody asked for and would have to resolve a conflict with the user not looking.
//
// The two events are dispatched by the test, with persisted true, because a real back/forward cache
// restore cannot be forced from here.
func TestComingBackFromTheBackForwardCacheDoesNotPretendToHoldTheLock(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID[domain.SeverityCritical]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const editorState = `(() => {
		const editor = document.querySelector("peart-finding-editor");
		return JSON.stringify({ editing: editor._editing, lockHeld: editor._lockHeld });
	})()`
	var whileEditing, afterRestore string
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings screen", chromedp.Navigate(
			app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"the overview is there", chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery)},
		Step{"open the finding for editing", OpenFindingForEditing(t, app, findingID)},
		Step{"read the editor while it edits", chromedp.Evaluate(editorState, &whileEditing)},

		Step{"the page goes into the back/forward cache", chromedp.Evaluate(
			`window.dispatchEvent(new PageTransitionEvent("pagehide", { persisted: true }))`, nil)},
		Step{"and comes back from it", chromedp.Evaluate(
			`window.dispatchEvent(new PageTransitionEvent("pageshow", { persisted: true }))`, nil)},
		Step{"the editor rendered the restore", chromedp.Evaluate(
			`document.querySelector("peart-finding-editor").updateComplete.then(() => true)`, nil, awaitPromise)},
		Step{"read the editor after the restore", chromedp.Evaluate(editorState, &afterRestore)},
	)
	watcher.Assert(t)

	if whileEditing != `{"editing":true,"lockHeld":true}` {
		t.Fatalf("before the cache round trip the editor was %s, want it editing with the lock: this run "+
			"never reached the state it is about", whileEditing)
	}
	if afterRestore != `{"editing":false,"lockHeld":false}` {
		t.Errorf("after coming back the editor is %s, want it out of edit mode and holding nothing: it "+
			"released the lock on the way out, and editing on without one is how two people end up "+
			"writing the same finding", afterRestore)
	}
}

// TestStayingOnThePageKeepsTheLock is contract 5, and the case that would be worst to get wrong: the
// unsaved-work guard asks whether to leave, the consultant says no, and they are still editing. A
// lock released at that point would be released out from under someone who never left.
//
// The order is what guarantees it, and the test pins the order rather than the implementation:
// beforeunload runs first and is where the guard cancels, pagehide only runs when the page is
// actually going. Dispatching beforeunload alone is exactly the sequence a cancelled navigation
// produces.
func TestStayingOnThePageKeepsTheLock(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID[domain.SeverityCritical]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var guarded bool
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings screen", chromedp.Navigate(
			app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"the overview is there", chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery)},
		Step{"open the finding for editing", OpenFindingForEditing(t, app, findingID)},
		Step{"type something and leave it unsaved", chromedp.Evaluate(`(async () => {
			const input = document.querySelector(`+"`peart-finding-editor input[name=\"title\"]`"+`);
			input.value = input.value + " rascunho";
			input.dispatchEvent(new Event("input", { bubbles: true }));
			await document.querySelector("peart-finding-editor").updateComplete;
			return true;
		})()`, nil, awaitPromise)},
		// The guard is asked, and says the page must not go: a cancelled navigation stops here and
		// never reaches pagehide.
		Step{"the guard holds the exit", chromedp.Evaluate(`(() => {
			const event = new Event("beforeunload", { cancelable: true });
			window.dispatchEvent(event);
			return event.defaultPrevented;
		})()`, &guarded)},
	)
	watcher.Assert(t)

	if !guarded {
		t.Fatal("the unsaved-work guard did not hold the exit, so this run never reached the state it " +
			"is about: with nothing dirty there is nothing for the lock to survive")
	}
	if holder := lockHeldBy(t, app, findingID); holder != app.Demo.Admin.UserID {
		t.Errorf("the lock is held by %q after the exit was cancelled, want the editor still holding "+
			"it: a consultant who chose to stay is still editing", holder)
	}
}

// TestUnmountingTheEditorReleasesTheLock is contract 4's unmount half.
//
// The unmount is reachable without navigating -- closing the detail pane takes the element off the
// screen -- but that gesture goes through stopEditing first, which releases the lock on its own, so
// it would never exercise disconnectedCallback's release. The element is therefore removed from the
// document directly: that is the one way to reach exactly this path, and it is also the shape the
// path exists for, a host that drops the editor without anyone having left edit mode.
func TestUnmountingTheEditorReleasesTheLock(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID[domain.SeverityCritical]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings screen", chromedp.Navigate(
			app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"the overview is there", chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery)},
		Step{"open the finding for editing", OpenFindingForEditing(t, app, findingID)},
	)
	if holder := lockHeldBy(t, app, findingID); holder != app.Demo.Admin.UserID {
		t.Fatalf("the lock is held by %q, want the editing admin: this run never reached the state it "+
			"is about", holder)
	}

	RunSteps(ctx, t,
		Step{"take the editor off the document", chromedp.Evaluate(
			`document.querySelector("peart-finding-editor").remove()`, nil)},
		Step{"it is gone", chromedp.WaitNotPresent("peart-finding-editor", chromedp.ByQuery)},
	)
	watcher.Assert(t)

	if holder := waitLockFree(t, app, findingID); holder != "" {
		t.Errorf("the lock is still held by %q after the editor was unmounted: an element that is not "+
			"on screen is not editing anything", holder)
	}
}
