package webtest

import (
	"context"
	"net/url"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/store"
)

// cloneEngagementViaUI is task DUPLICATE-DISCARD's own shared setup: clicks the real "Duplicate"
// button on sourceID's settings drawer (task ENGAGEMENT-EDIT-DRAWER-RESET moved it there from the
// edit drawer's own summary view, which no longer renders by default -- reused here rather than
// creating the clone directly through app.Store, so the resulting page is in the exact state a real
// user's "cancelar não cancela" bug report started from) and waits for the fresh clone's own edit
// form to render, returning the clone's id parsed straight from the resulting URL. The caller must
// already be logged in and ctx must not yet be navigated anywhere that lacks the settings drawer's
// own Duplicate button.
func cloneEngagementViaUI(t *testing.T, ctx context.Context, baseURL, sourceID string) string {
	t.Helper()
	var urlAfterClone string
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/engagement.html?id="+sourceID),
		chromedp.WaitVisible(`a[href*="findings.html"]`, chromedp.ByQuery),
		OpenEngagementSettings(),
		chromedp.Poll(`Array.from(document.querySelectorAll("peart-engagement-detail .peart-button--secondary"))
			.some((b) => b.textContent.trim() === "Duplicate")`, nil),
		chromedp.Evaluate(`Array.from(document.querySelectorAll("peart-engagement-detail .peart-button--secondary"))
			.find((b) => b.textContent.trim() === "Duplicate").click()`, nil),
		// Duplicate navigates the browser itself, to the clone's own page with edit=1. That page is
		// the dashboard now (task ENGAGEMENT-DASH-1), so the editing surface has to be opened again
		// on the other side -- and the wait for clonedFrom is what makes sure this reopens the
		// drawer on the clone's page rather than on the source page it is still standing on.
		WaitForLocationContaining("clonedFrom="),
		OpenEngagementEdit(),
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		chromedp.Location(&urlAfterClone),
	); err != nil {
		t.Fatalf("chromedp.Run (clone via UI): %v", err)
	}
	parsed, err := url.Parse(urlAfterClone)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", urlAfterClone, err)
	}
	cloneID := parsed.Query().Get("id")
	if cloneID == "" || cloneID == sourceID {
		t.Fatalf("url after clone = %q, want a new engagement id", urlAfterClone)
	}
	return cloneID
}

// cancelOrDiscardButtonSel is the one button next to Save in .peart-form-heading-row -- "Dispensar"
// normally, "Descartar duplicata" while this._clonedFromId is set -- regardless of which text or
// class it currently renders with, so a single selector covers both states these tests check.
const cancelOrDiscardButtonSel = `peart-engagement-detail .peart-form-heading-row button:nth-of-type(2)`

// TestEngagementDetailDiscardDuplicateOverBrowser is task DUPLICATE-DISCARD's own required proof for
// the bug it fixes: on a freshly cloned engagement's own edit form, clicking "Descartar duplicata"
// (after confirming the native dialog) purges the clone -- reusing the same
// POST /engagements/{id}/purge internal/webtest/engagement_purge_test.go already covers -- and
// returns to the source engagement, instead of leaving the clone orphaned the way plain "Dispensar"
// used to.
func TestEngagementDetailDiscardDuplicateOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin)); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}
	cloneID := cloneEngagementViaUI(t, ctx, app.BaseURL(), app.Demo.EngagementID)

	var buttonText string
	if err := chromedp.Run(ctx, chromedp.Text(cancelOrDiscardButtonSel, &buttonText, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (read button text): %v", err)
	}
	if buttonText != "Discard duplicate" {
		t.Fatalf("cancel button on a fresh clone = %q, want %q", buttonText, "Discard duplicate")
	}

	var urlAfterDiscard string
	if err := chromedp.Run(ctx,
		// window.confirm blocks chromedp's own event loop until answered -- the same override
		// internal/webtest/client_edit_test.go's own delete flow already uses, not a real dialog
		// listener, since chromedp never gets control back until this resolves it.
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Click(cancelOrDiscardButtonSel, chromedp.ByQuery),
		// Not a[href*="findings.html"] any more: task ENGAGEMENT-DASH-1 put that link on the
		// dashboard too, so it is already present on the clone's own page and the wait resolved
		// before the discard had navigated anywhere, leaving Location reading the URL we came from.
		WaitForLocationContaining("id="+app.Demo.EngagementID),
		chromedp.Location(&urlAfterDiscard),
	); err != nil {
		t.Fatalf("chromedp.Run (discard): %v", err)
	}
	wantURL := app.BaseURL() + "/engagement.html?id=" + app.Demo.EngagementID
	if urlAfterDiscard != wantURL {
		t.Errorf("url after discard = %q, want %q (the source engagement)", urlAfterDiscard, wantURL)
	}

	if _, err := app.Store.GetEngagement(context.Background(), cloneID); err == nil {
		t.Error("GetEngagement still finds the discarded clone, want it gone")
	}

	watcher.Assert(t)
}

// TestEngagementDetailSavingClonedEngagementClearsDiscardContextOverBrowser is task
// DUPLICATE-DISCARD's own required proof that a first successful save commits the clone: the cancel
// button must revert to a plain "Dispensar" and the engagement must still exist afterward, so a later
// cancel from that same engagement never purges anything again.
func TestEngagementDetailSavingClonedEngagementClearsDiscardContextOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := chromedp.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin)); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}
	cloneID := cloneEngagementViaUI(t, ctx, app.BaseURL(), app.Demo.EngagementID)

	const newTitle = "Clone renomeado e salvo"
	if err := chromedp.Run(ctx,
		OpenEngagementEdit(),
		setInputValue(`peart-engagement-detail input[name="title"]`, newTitle),
		chromedp.Click(`peart-engagement-detail form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitReady(`peart-engagement-detail h2`, chromedp.ByQuery),
		chromedp.Poll(headingContainsTextExpr(newTitle), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (save): %v", err)
	}

	// Reopen editing: the drawer was never closed since the save above, so OpenEngagementEdit's own
	// idempotent guard (it clicks its trigger only when the dialog is closed) makes this call a
	// no-op -- task ENGAGEMENT-EDIT-DRAWER-RESET's own resetForReopen() never runs, and what is on
	// screen is exactly what the successful save above left: the summary, its own first button now
	// unambiguously "Edit" (task ENGAGEMENT-EDIT-DRAWER-RESET also moved "Duplicate" out of the
	// summary, into settings, so no second .peart-button--primary-adjacent button competes for it).
	var buttonText string
	if err := chromedp.Run(ctx,
		OpenEngagementEdit(),
		chromedp.Click(`peart-engagement-detail button`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-engagement-detail input[name="title"]`, chromedp.ByQuery),
		chromedp.Text(cancelOrDiscardButtonSel, &buttonText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (reopen edit): %v", err)
	}
	if buttonText != "Dismiss" {
		t.Errorf("cancel button after saving a clone = %q, want %q, not still Discard duplicate", buttonText, "Dismiss")
	}

	if _, err := app.Store.GetEngagement(context.Background(), cloneID); err != nil {
		t.Errorf("GetEngagement(%q) after saving = %v, want the engagement to still exist", cloneID, err)
	}

	watcher.Assert(t)
}

// TestEngagementDetailNormalEditCancelDoesNotPurgeOverBrowser is the regression proof: an engagement
// with no clonedFrom context (the overwhelming majority of edits, not a fresh clone) must keep the
// plain "Dispensar" behavior exactly as it always worked -- leave edit mode, no server call at all.
func TestEngagementDetailNormalEditCancelDoesNotPurgeOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	target, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento comum, edição normal",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Task ENGAGEMENT-EDIT-DRAWER-RESET: the drawer opens straight into the form now, so there is no
	// summary "Edit" button to click through first -- OpenEngagementEdit's own wait already means
	// the title input is on screen.
	var buttonText string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+target.ID),
		OpenEngagementEdit(),
		chromedp.WaitVisible(`peart-engagement-detail input[name="title"]`, chromedp.ByQuery),
		chromedp.Text(cancelOrDiscardButtonSel, &buttonText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open edit): %v", err)
	}
	if buttonText != "Dismiss" {
		t.Fatalf("cancel button on a normal edit = %q, want %q", buttonText, "Dismiss")
	}

	// The drawer is never closed here, only Dismissed from inside (leaving edit mode, per this
	// test's own point): OpenEngagementEdit's own idempotent guard makes the second call below a
	// no-op, so resetForReopen() never runs and the form stays gone exactly as Dismiss left it --
	// this is not the "close, then reopen" case task ENGAGEMENT-EDIT-DRAWER-RESET's own reset
	// targets, and this assertion is unaffected by it.
	if err := chromedp.Run(ctx,
		chromedp.Click(cancelOrDiscardButtonSel, chromedp.ByQuery),
		OpenEngagementEdit(),
		chromedp.WaitNotPresent(`peart-engagement-detail input[name="title"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (dismiss): %v", err)
	}

	if _, err := app.Store.GetEngagement(context.Background(), target.ID); err != nil {
		t.Errorf("GetEngagement(%q) after a plain dismiss = %v, want the engagement untouched", target.ID, err)
	}

	watcher.Assert(t)
}
