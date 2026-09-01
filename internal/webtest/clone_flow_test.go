package webtest

import (
	"context"
	"net/url"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestCloneEngagementOpensInEditWithImportPreselectedOverBrowser is task CLONE-B2b's own end-to-end
// proof: clicking Duplicate on a real engagement with a real finding lands on the clone with the
// duplicate notice showing and <peart-import-findings> already pointed at the source --
// CLONE-B2a's own picker, findings and all -- once the edit drawer is open.
//
// Task HYGIENE-TESTS reconciled the "once the edit drawer is open" half of that sentence: task
// ENGAGEMENT-DASH-2 turned engagement.html from peart-engagement-detail itself into
// peart-engagement-dashboard, a read-only overview that mounts peart-engagement-detail lazily,
// inside one of three drawers, "never on page load" (that component's own doc comment, a deliberate
// choice -- most visits here are someone reading the overview and leaving, so paying for the
// engagement/assets/installation-defaults/clone-candidates fetch on every visit regardless would be
// wasted work). The same task split what was one edit surface into three: Duplicate and the clone
// notice live in the "edit" drawer, but <peart-import-findings> moved into "settings", alongside
// report images and the danger zone -- two drawers, not one, for what this test's own name still
// calls "in edit with import preselected".
//
// Neither engagement-dashboard.js nor engagement-detail.js reads edit=1/clonedFrom from the URL to
// open a drawer on its own; only a click on "Edit" or "Settings" does. That silently cost the clone
// flow its own "no extra click" promise -- CLONE-B2a's own url params still carry the right
// information (this test still confirms that), but nothing acts on them until a person (or this
// test) opens the drawers by hand: "edit" on the source page to reach Duplicate at all, then "edit"
// again on the clone's own landing page for the notice, then "settings" there too for the import
// picker. Fixing that gap is a product change (auto-opening the right drawer when the URL says to),
// which is not this task's to make -- HYGIENE-TESTS's own scope is the test suite, not behavior -- so
// it is flagged here rather than carried silently, and belongs to its own follow-up ticket.
func TestCloneEngagementOpensInEditWithImportPreselectedOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	source, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "CLONE-B2b source", Status: domain.EngagementInProgress,
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	asset, err := app.Store.CreateAsset(ctx0, source.ID, store.AssetInput{
		Name: "CLONE-B2b asset", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	if _, err := app.Store.CreateFinding(ctx0, source.ID, store.FindingInput{
		AssetID: asset.ID, Title: "CLONE-B2b carried-over finding", Severity: domain.SeverityHigh,
	}, nil); err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Without opening the edit drawer, an ordinary visit shows only the read-only overview:
	// peart-engagement-detail has not mounted at all yet (task ENGAGEMENT-DASH-2's own "never on
	// page load"), so neither its edit form nor the clone notice it would carry can be on screen.
	// input[name="title"] is unique to that element's own edit section (_renderEditSection) -- the
	// new-asset form elsewhere on the dashboard shares .peart-admin-create-form but uses name="name".
	var editFormVisible, noticeVisible bool
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+source.ID),
		chromedp.WaitVisible(`a[href*="findings.html"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('input[name="title"]') !== null`, &editFormVisible),
		chromedp.Evaluate(`document.querySelector(".peart-clone-notice") !== null`, &noticeVisible),
	); err != nil {
		t.Fatalf("chromedp.Run (plain visit): %v", err)
	}
	if editFormVisible {
		t.Error("a plain visit has a title input visible, want the edit drawer to still be unopened")
	}
	if noticeVisible {
		t.Error("a plain visit shows the clone notice, want none")
	}

	// Duplicate lives in the edit drawer's own summary view, mounted only once that drawer is
	// opened. dialog[data-section="edit"][open] is the drawer's own open state (a native <dialog>,
	// showModal() reflects it); waiting on it before polling for Duplicate is what actually waits for
	// peart-engagement-detail to have mounted, not merely for the click to have been dispatched.
	if err := chromedp.Run(ctx,
		chromedp.Click(`[data-drawer="edit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`dialog[data-section="edit"][open]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open source edit drawer): %v", err)
	}

	// Click Duplicate inside the now-open drawer. Polling is still needed even with the drawer open:
	// peart-engagement-detail's own _isAdmin gate (GET /auth/session) is what actually reveals the
	// button, and that races the drawer's own open animation.
	var urlAfterClone string
	if err := chromedp.Run(ctx,
		chromedp.Poll(`Array.from(document.querySelectorAll(".peart-button--secondary")).some((b) => b.textContent.trim() === "Duplicate")`, nil),
		chromedp.Evaluate(`Array.from(document.querySelectorAll(".peart-button--secondary"))
			.find((b) => b.textContent.trim() === "Duplicate").click()`, nil),
		// A successful clone navigates the whole page away (window.location.href), which tears down
		// the execution context a DOM-side wait polls in -- WaitForLocationContaining is the Go-side
		// wait this repository already uses to survive that, rather than a chromedp.WaitVisible that
		// would race the navigation. edit=1, not just /engagement.html?id=, because the source page
		// being polled from is already at the latter: waiting on a substring the source URL itself
		// already contains would resolve before the click's own navigation ever fires.
		WaitForLocationContaining("edit=1"),
		chromedp.Location(&urlAfterClone),
	); err != nil {
		t.Fatalf("chromedp.Run (click Duplicate): %v", err)
	}
	parsed, err := url.Parse(urlAfterClone)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", urlAfterClone, err)
	}
	q := parsed.Query()
	if q.Get("edit") != "1" {
		t.Errorf("clone url edit param = %q, want %q", q.Get("edit"), "1")
	}
	if q.Get("clonedFrom") != source.ID {
		t.Errorf("clone url clonedFrom param = %q, want %q", q.Get("clonedFrom"), source.ID)
	}
	cloneID := q.Get("id")
	if cloneID == "" || cloneID == source.ID {
		t.Fatalf("clone url id param = %q, want a new engagement id", cloneID)
	}

	// The clone's own landing page carries edit=1&clonedFrom=... in its URL, but -- the gap this
	// task's own doc comment flags -- nothing on the dashboard reads those params to open a drawer by
	// itself. Opening it here is what CLONE-B2b's own constructor logic (openInEditOnLoad,
	// _clonedFromId, both read from this same URL) actually needs to run at all.
	var noticeText string
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`a[href*="findings.html"]`, chromedp.ByQuery),
		chromedp.Click(`[data-drawer="edit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`dialog[data-section="edit"][open] input[name="title"]`, chromedp.ByQuery),
		chromedp.Text(`.peart-clone-notice`, &noticeText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (clone landing): %v", err)
	}
	if !containsAll(noticeText, "duplicate") {
		t.Errorf("clone notice text = %q, want it to mention the duplicate", noticeText)
	}

	// <peart-import-findings> should already have the source preselected, with its own finding
	// already listed -- no extra click needed once the drawer holding it is open. That drawer is
	// "settings", not "edit": task ENGAGEMENT-DASH-2 moved the import picker into
	// _renderSettingsSection, alongside report images and the danger zone, a different drawer from
	// the one Duplicate and the clone notice live in. showModal() makes the rest of the page inert
	// while "edit" is open, so its own Settings trigger -- outside that dialog, in the dashboard's
	// hero header -- cannot be clicked until "edit" closes first.
	var preselected string
	var findingListed bool
	if err := chromedp.Run(ctx,
		chromedp.Click(`dialog[data-section="edit"][open] .peart-drawer-close`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`dialog[data-section="edit"][open]`, chromedp.ByQuery),
		chromedp.Click(`[data-drawer="settings"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`dialog[data-section="settings"][open] .peart-import-findings-fieldset`, chromedp.ByQuery),
		chromedp.Value(`#import-findings-source`, &preselected, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-import-findings-list").textContent.includes("CLONE-B2b carried-over finding")`, &findingListed),
	); err != nil {
		t.Fatalf("chromedp.Run (import-findings preselected): %v", err)
	}
	if preselected != source.ID {
		t.Errorf("preselected source = %q, want %q", preselected, source.ID)
	}
	if !findingListed {
		t.Error("import-findings checkbox list does not show the source's own finding")
	}

	watcher.Assert(t)
}
