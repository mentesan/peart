package webtest

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestEngagementDetailCloneButtonAdminOnlyOverBrowser is task CLONE-A2's own end-to-end proof: an
// admin session sees both Editar and Duplicar on the summary view, and clicking Duplicar reaches a
// real new engagement (POST /engagements/{id}/clone, CLONE-A1) and navigates to it; a pentester
// session, even a member of the source engagement, sees neither button, only the read-only links --
// closing the pre-existing gap where a pentester saw "Editar" and got a 403 on click, task
// CLONE-A2's own stated reason for gating both under the same condition.
func TestEngagementDetailCloneButtonAdminOnlyOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// findEditOrDuplicateExpr finds .peart-button--primary/--secondary buttons on the page whose own
	// text is exactly "Edit" or "Duplicate", excluding any button inside a <table> -- the assets
	// table's own per-row "Edit" (task CLONE-A2 never touches it) shares that exact label with the
	// summary's own Editar, the only two "Edit" buttons the demo engagement's single asset row can
	// ever produce here. Upload/Create asset are unrelated to task CLONE-A2's own scope (gating only
	// the summary's Editar/Duplicar) and are excluded by the text filter alone.
	const findEditOrDuplicateExpr = `Array.from(
		document.querySelectorAll("peart-engagement-detail .peart-button--primary, peart-engagement-detail .peart-button--secondary")
	).filter((b) => !b.closest("table")).map((b) => b.textContent.trim()).filter((text) => text === "Edit" || text === "Duplicate")`

	var pentesterButtons []string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Pentester),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		chromedp.WaitVisible(`a[href*="findings.html"]`, chromedp.ByQuery),
		chromedp.Evaluate(findEditOrDuplicateExpr, &pentesterButtons),
	); err != nil {
		t.Fatalf("chromedp.Run (pentester view): %v", err)
	}
	if len(pentesterButtons) != 0 {
		t.Errorf("pentester sees Edit/Duplicate buttons %v, want none", pentesterButtons)
	}

	var adminButtonTexts []string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		chromedp.WaitVisible(`a[href*="findings.html"]`, chromedp.ByQuery),
		// _loadSession() (engagement-detail.js) is fire-and-forget, not awaited by
		// connectedCallback -- the read links above render on the very first paint, independent of
		// it, so polling for "Duplicate" to actually appear is what waits for _isAdmin's own async
		// GET /session to resolve, not just for the page to exist yet.
		chromedp.Poll(findEditOrDuplicateExpr+`.includes("Duplicate")`, nil),
		chromedp.Evaluate(findEditOrDuplicateExpr, &adminButtonTexts),
	); err != nil {
		t.Fatalf("chromedp.Run (admin view): %v", err)
	}
	if len(adminButtonTexts) != 2 || adminButtonTexts[0] != "Edit" || adminButtonTexts[1] != "Duplicate" {
		t.Fatalf("admin summary buttons = %v, want [Edit Duplicate]", adminButtonTexts)
	}

	var urlAfterClone string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`Array.from(document.querySelectorAll("peart-engagement-detail .peart-button--secondary"))
			.find((b) => b.textContent.trim() === "Duplicate").click()`, nil),
		chromedp.WaitVisible(`a[href*="findings.html"]`, chromedp.ByQuery),
		chromedp.Location(&urlAfterClone),
	); err != nil {
		t.Fatalf("chromedp.Run (click Duplicate): %v", err)
	}
	if !containsAll(urlAfterClone, "/engagement.html?id=") {
		t.Fatalf("url after clone = %q, want an /engagement.html?id=... url", urlAfterClone)
	}
	if containsAll(urlAfterClone, app.Demo.EngagementID) {
		t.Fatalf("url after clone = %q, still names the source engagement, want a new id", urlAfterClone)
	}

	watcher.Assert(t)
}
