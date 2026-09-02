package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/store"
)

// clientDeleteButtonExpr finds the "Delete" button inside whichever peart-client-list row's own
// text contains clientDisplayName -- the same "find the row by its own text, then the button inside
// it" idiom TestDeleteLastActiveAdminShowsSpecificMessageOverBrowser's own deleteButtonExpr already
// establishes for peart-user-list.
func clientDeleteButtonExpr(clientDisplayName string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll("peart-client-list table tbody tr"))
		.find((tr) => tr.textContent.includes(%q))
		.querySelector(".peart-client-delete")`, clientDisplayName)
}

// TestToastAdoptionAcrossSurfacesOverBrowser is task TOAST-2's own end-to-end proof, representative
// assertions rather than one per adopted action (the task's own instruction): a <form> save
// (engagement edit, engagement-detail.js) and a <form> create (client, client-list.js -- task
// BROWSER-SUITE-GREEN's own replacement for the original engagement-create representative, see
// phase 2's own comment for why) each raise a success toast; a delete with no <form> (client,
// client-list.js) raises one too; and that same delete, attempted against a client that still has an
// engagement -- store.ErrClientHasEngagements, a real, deterministic server refusal, not a simulated
// one -- raises an error toast instead, the "ação sem formulário" error path this task also
// requires. Every phase navigates to a fresh page right before its own action (phase 3 revisits
// /clients.html even though phase 2 is already there, for the same reason), which discards whatever
// toast the previous phase raised, and phase 4's own same-page click on a second row's Delete button
// clears .peart-toaster's own pointer-events: none gap without help -- five consecutive clean runs
// confirmed this table never puts that button under the toast's own card the way
// TestReportReleaseAndWithdraw's own short table does.
func TestToastAdoptionAcrossSurfacesOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	deletable, err := app.Store.CreateClient(ctx0, store.ClientInput{
		LegalName: "Removable Ltda.", DisplayName: "Removable Co", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	demoClient, err := app.Store.GetClient(ctx0, app.Demo.ClientID)
	if err != nil {
		t.Fatalf("GetClient: %v", err)
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Phase 1: a <form> save (engagement edit) raises a success toast.
	//
	// task BROWSER-SUITE-GREEN: the Edit button only exists once engagement.html's own "edit" drawer
	// is open (peart-engagement-detail lazily mounts on OpenEngagementEdit(), same as every other
	// test in this package that reaches it) -- waiting on it bare, before ever opening the drawer,
	// waited out the full BrowserTestTimeout deterministically. This test's own comment borrowed
	// engagement_narrative_inherit_test.go's selector reasoning but not its OpenEngagementEdit()
	// call; that file's own three call sites already show the complete, correct sequence.
	var saveToastText string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementEdit(),
		// The Edit button is the first .peart-button--primary in document order (the same reasoning
		// engagement_narrative_inherit_test.go's own editButtonSel comment already gives).
		chromedp.WaitVisible(`peart-engagement-detail button.peart-button--primary`, chromedp.ByQuery),
		chromedp.Click(`peart-engagement-detail button.peart-button--primary`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		chromedp.Click(`.peart-admin-create-form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
		chromedp.Text(".peart-toast--success .peart-toast-message", &saveToastText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (engagement save toast): %v", err)
	}
	if saveToastText == "" {
		t.Error("save toast has no message")
	}

	// Phase 2: a <form> create raises a success toast.
	//
	// task BROWSER-SUITE-GREEN: this used to create an engagement (PeartEngagementPanel's own inline
	// form, retired). Its replacement, the Painel's own create dialog (portfolio-dashboard.js's
	// _submitCreate), redirects to the new engagement's own page immediately on success -- and a
	// real race this diagnosis found: even after making notify() awaitable and awaiting it fully
	// (including peart-toaster's own updateComplete) before the redirect, the toast still never had
	// a real window to be seen in, by a person or by chromedp, because the whole page it was on is
	// gone a moment later regardless. _submitCreate no longer calls notify() at all for that reason
	// -- the destination page itself is the confirmation, the same "navigates away immediately"
	// reasoning _cloneEngagement/_purgeEngagement/_discardDuplicate (engagement-detail.js) already
	// apply to their own redirects, and TestNavCreateClientAndEngagementOverBrowser (nav_test.go)
	// already never checked for a toast here either.
	//
	// peart-client-list's own create drawer (client-list.js, task CLIENTS-REDESIGN's own replacement
	// for the original always-open inline form) is what this phase uses instead: it raises the
	// identical common.createdToast and, unlike engagement creation, reloads its own list in place
	// rather than navigating away, so the toast is actually observable -- a real representative of
	// "form create," not a stand-in chosen just to make the test pass.
	var createToastText string
	if err := chromedp.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible(`peart-client-list .peart-list-toolbar button.peart-button--primary`, chromedp.ByQuery),
		chromedp.Click(`peart-client-list .peart-list-toolbar button.peart-button--primary`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="display_name"]`, chromedp.ByQuery),
		setInputValue(`input[name="display_name"]`, "TOAST-2 proof client"),
		setInputValue(`input[name="legal_name"]`, "TOAST-2 proof client Ltda."),
		chromedp.Click(`peart-client-list .peart-drawer-foot button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
		chromedp.Text(".peart-toast--success .peart-toast-message", &createToastText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (client create toast): %v", err)
	}
	if createToastText == "" {
		t.Error("create toast has no message")
	}

	// Phase 3: a delete with no <form> (client) raises a success toast.
	var deleteToastText string
	if err := chromedp.Run(ctx,
		// A fresh navigation, not just reusing the page phase 2 already has open: peart-toaster's own
		// _toasts is an array (more than one can stack on screen at once, a success toast dismissing
		// itself only after DISMISS_MS), so without this a stale, still-visible phase 2 "created" toast
		// -- first in document order -- could satisfy the .peart-toast--success selector below before
		// this phase's own "removed" toast ever appears, silently reading the wrong message rather
		// than failing outright (deleteToastText's own check is only for non-empty, not content).
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible(`peart-client-list table`, chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Evaluate(clientDeleteButtonExpr(deletable.DisplayName)+`.click()`, nil),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
		chromedp.Text(".peart-toast--success .peart-toast-message", &deleteToastText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (client delete toast): %v", err)
	}
	if deleteToastText == "" {
		t.Error("delete toast has no message")
	}

	// Phase 4: that same delete, against a client that still has an engagement, raises an error
	// toast (store.ErrClientHasEngagements) -- the "sem formulário" failure path.
	var errorToastText string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(clientDeleteButtonExpr(demoClient.DisplayName)+`.click()`, nil),
		chromedp.WaitVisible(".peart-toast--error", chromedp.ByQuery),
		chromedp.Text(".peart-toast--error .peart-toast-message", &errorToastText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (client delete failure toast): %v", err)
	}
	if errorToastText == "" {
		t.Error("error toast has no message")
	}

	watcher.Assert(t)
}
