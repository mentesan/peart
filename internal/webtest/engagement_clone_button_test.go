// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestEngagementDetailCloneButtonAdminOnlyOverBrowser is task CLONE-A2's own end-to-end proof,
// updated for task ENGAGEMENT-EDIT-DRAWER-RESET's own two relocations: the edit drawer now opens
// straight into the edit form for an admin (no more summary "Editar" button to find and click), and
// "Duplicate" moved out of that summary into the settings drawer (the summary itself no longer
// renders by default, so it needed a permanent, reachable home). An admin's "edit" open lands on the
// form directly, and their "settings" open shows Duplicate, which reaches a real new engagement
// (POST /engagements/{id}/clone, CLONE-A1) and navigates to it. A pentester session, even a member of
// the source engagement, gets neither: their own "edit" open still shows only the read-only summary
// (not the form -- proving _loadSession's own admin gate on the edit drawer's new default actually
// holds, the same "sees Editar, gets a 403 on click" confusion task CLONE-A2 originally closed, now
// guarded against a second time for the form itself, not just the button that used to lead to it),
// and their "settings" open shows no Duplicate button at all.
func TestEngagementDetailCloneButtonAdminOnlyOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// findDuplicateExpr finds any button on the page whose own text is exactly "Duplicate" -- unlike
	// the retired findEditOrDuplicateExpr this replaces, there is no longer a same-labelled "Edit" to
	// tell apart from the assets table's own per-row Edit, since Duplicate alone is what moved to
	// settings and Edit itself has no button of its own to find any more (the edit drawer's own
	// default is the form directly, admin or not reaching it).
	const findDuplicateExpr = `Array.from(document.querySelectorAll("peart-engagement-detail button"))
		.map((b) => b.textContent.trim()).filter((text) => text === "Duplicate")`

	// Pentester: the "edit" drawer's own new default (task ENGAGEMENT-EDIT-DRAWER-RESET) is admin-
	// gated (_loadSession, engagement-detail.js) -- a pentester who opens it still lands on the
	// read-only summary, never the form, on first open and on every reopen (resetForReopen's own
	// admin gate, exercised by the close-then-reopen below, distinct from connectedCallback's
	// first-open one just above it) -- and the settings drawer shows no Duplicate button at all.
	// Both edit-drawer checks run, and the edit dialog is explicitly closed, before settings is ever
	// opened: showModal() makes the rest of the page inert while a dialog is open (the same
	// constraint clone_flow_test.go's own TestCloneEngagementOpensInEditWithImportPreselectedOverBrowser
	// already documents), so a real click on "edit"'s own close button would never land once
	// "settings" had already opened on top of it.
	var pentesterHasTitleInput, pentesterHasTitleInputOnReopen bool
	var pentesterDuplicateButtons []string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Pentester),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementEdit(),
		// The summary's own read-only links (Findings/Execution/Reports) render on the very first
		// paint, independent of _loadSession's own async admin check -- waiting on one of them is
		// what actually waits for peart-engagement-detail to have mounted and rendered at all, not
		// merely for the drawer's own open animation.
		chromedp.WaitVisible(`peart-engagement-detail a[href*="findings.html"]`, chromedp.ByQuery),
		// A negative assertion has nothing to poll for, so it needs its own settle time instead: the
		// admin gate this proves lives inside _loadSession's own async GET /session round trip, which
		// this drawer's own first paint (waited for above) does not depend on and so does not wait
		// out. Fast against a local test server, but a bare read right after the paint above would
		// pass trivially whether or not the gate exists, simply by outrunning the fetch that would
		// prove it wrong -- this mutation-verified failure mode is exactly why this sleep is here
		// rather than trusted away, the same reasoning clone_flow_test.go's own
		// TestEngagementDashboardAutoOpensEditDrawerFromURLOverBrowser already gives its own wait.
		chromedp.Sleep(500*time.Millisecond),
		chromedp.Evaluate(`document.querySelector('peart-engagement-detail input[name="title"]') !== null`,
			&pentesterHasTitleInput),
		// _isAdmin is already known by now (settled during the first open above), so resetForReopen's
		// own gate check is synchronous here -- no second settle sleep needed.
		ClickWhenStill(`dialog[data-section="edit"] .peart-drawer-close`),
		chromedp.WaitNotPresent(`dialog[data-section="edit"][open]`, chromedp.ByQuery),
		OpenEngagementEdit(),
		chromedp.WaitVisible(`peart-engagement-detail a[href*="findings.html"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('peart-engagement-detail input[name="title"]') !== null`,
			&pentesterHasTitleInputOnReopen),
		ClickWhenStill(`dialog[data-section="edit"] .peart-drawer-close`),
		chromedp.WaitNotPresent(`dialog[data-section="edit"][open]`, chromedp.ByQuery),
		OpenEngagementSettings(),
		chromedp.Evaluate(findDuplicateExpr, &pentesterDuplicateButtons),
	); err != nil {
		t.Fatalf("chromedp.Run (pentester view): %v", err)
	}
	if pentesterHasTitleInput {
		t.Error("pentester's own edit drawer shows the edit form, want the read-only summary")
	}
	if pentesterHasTitleInputOnReopen {
		t.Error("pentester's own edit drawer shows the edit form on reopen, want the read-only summary")
	}
	if len(pentesterDuplicateButtons) != 0 {
		t.Errorf("pentester sees a Duplicate button %v in settings, want none", pentesterDuplicateButtons)
	}

	// Admin: "edit" opens straight into the form (the new default), and "settings" carries Duplicate.
	var adminHasTitleInput bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementEdit(),
		chromedp.WaitVisible(`peart-engagement-detail input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('peart-engagement-detail input[name="title"]') !== null`,
			&adminHasTitleInput),
		OpenEngagementSettings(),
		// _loadSession() (engagement-detail.js) is fire-and-forget, not awaited by connectedCallback,
		// so polling for Duplicate to actually appear is what waits for _isAdmin's own async
		// GET /session to resolve, not just for the drawer to exist yet.
		chromedp.Poll(findDuplicateExpr+`.length > 0`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (admin view): %v", err)
	}
	if !adminHasTitleInput {
		t.Fatal("admin's own edit drawer does not show the edit form")
	}

	var urlAfterClone string
	if err := browserrun.Run(ctx,
		ClickFoundSeeing("the Duplicate button in the engagement detail",
			ButtonTextExpr("peart-engagement-detail button", "Duplicate"),
			RowTextsExpr("peart-engagement-detail button")),
		// Duplicate navigates the browser itself, to the clone's own page with edit=1. That page is
		// the dashboard now (task ENGAGEMENT-DASH-1), so the editing surface has to be opened again
		// on the other side -- and the wait for clonedFrom is what makes sure this reopens the
		// drawer on the clone's page rather than on the source page it is still standing on.
		WaitForLocationContaining("clonedFrom="),
		OpenEngagementEdit(),
		// input[name="title"] only exists once the clone's own edit=1 page has navigated to and
		// rendered its edit form (engagement-detail.js), so waiting on it guarantees the navigation
		// actually completed first, before Location below reads the resulting URL.
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		chromedp.Location(&urlAfterClone),
	); err != nil {
		t.Fatalf("chromedp.Run (click Duplicate): %v", err)
	}
	if !containsAll(urlAfterClone, "/engagement.html?id=") {
		t.Fatalf("url after clone = %q, want an /engagement.html?id=... url", urlAfterClone)
	}
	// A plain substring check against app.Demo.EngagementID would false-positive here: task CLONE-B2b
	// added clonedFrom=<source id> to this same URL, so the source id is legitimately present
	// whenever the clone succeeds -- parsing the query string and comparing the id parameter alone is
	// what the test actually means by "still names the source engagement."
	parsed, err := url.Parse(urlAfterClone)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", urlAfterClone, err)
	}
	if parsed.Query().Get("id") == app.Demo.EngagementID {
		t.Fatalf("url after clone = %q, still names the source engagement, want a new id", urlAfterClone)
	}

	watcher.Assert(t)
}
