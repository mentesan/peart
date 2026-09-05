package webtest

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestCloneEngagementOpensInEditWithImportPreselectedOverBrowser is task CLONE-B2b's own end-to-end
// proof: clicking Duplicate on a real engagement with a real finding lands on the clone with the
// duplicate notice showing and <peart-import-findings> already pointed at the source --
// CLONE-B2a's own picker, findings and all.
//
// Task HYGIENE-TESTS found that task ENGAGEMENT-DASH-2 had cost this its own "no extra click"
// promise without anyone noticing: engagement.html mounts peart-engagement-dashboard now, not
// peart-engagement-detail directly, and that dashboard mounts the detail element lazily, inside one
// of three drawers, only on a click -- so a fresh clone's own ?edit=1&clonedFrom=<source id>
// (_cloneEngagement, engagement-detail.js, unchanged since CLONE-B2b) had nobody left to read it.
// HYGIENE-TESTS could only make this test itself green again by simulating the clicks a person was
// now forced to make by hand; it flagged the gap as its own follow-up rather than fix it, since
// HYGIENE-TESTS's own restriction was "no product behavior change".
//
// Task CLONE-EDIT-AUTOOPEN is that follow-up, and this test's own second half now asserts what it
// used to simulate: the "edit" drawer -- where the clone notice renders
// (peart-engagement-detail#_renderEditSection) and where CLONE-B2b's own commit message says the
// real priority always was ("the title and dates can be fixed before anything else") -- opens on
// its own, with no click, the moment the clone's own landing page loads
// (PeartEngagementDashboard#_openDrawerFromURL). <peart-import-findings> stays in "settings", a
// drawer away: CLONE-B2b's own preselection was never about being the first pixel on screen, it
// already reads the same clonedFrom out of the same URL whenever peart-engagement-detail mounts,
// auto-opened or by hand, so it is already correctly primed by the time a person opens "settings"
// next -- this test's own final act, unchanged, still simulates reaching it, since "settings" itself
// is not what auto-opens.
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

	ctx, cancel := newBrowserContext(context.Background())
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

	// Duplicate lives in the settings drawer's own view (task ENGAGEMENT-EDIT-DRAWER-RESET moved it
	// there from the edit drawer's own summary, which no longer renders by default -- the edit
	// drawer now opens straight into the form, every time), mounted only once that drawer is opened.
	// dialog[data-section="settings"][open] is the drawer's own open state (a native <dialog>,
	// showModal() reflects it); waiting on it before polling for Duplicate is what actually waits for
	// peart-engagement-detail to have mounted, not merely for the click to have been dispatched.
	if err := chromedp.Run(ctx,
		chromedp.Click(`[data-drawer="settings"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`dialog[data-section="settings"][open]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open source settings drawer): %v", err)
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

	// The clone's own landing page carries edit=1&clonedFrom=... in its URL, and task
	// CLONE-EDIT-AUTOOPEN's own point is that nothing needs clicking here any more:
	// PeartEngagementDashboard#_openDrawerFromURL reads it and opens the "edit" drawer by itself. No
	// click on [data-drawer="edit"] anywhere in this block -- that is exactly what changed.
	var noticeText string
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`a[href*="findings.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`dialog[data-section="edit"][open] input[name="title"]`, chromedp.ByQuery),
		chromedp.Text(`.peart-clone-notice`, &noticeText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (clone landing, auto-opened): %v", err)
	}
	if !containsAll(noticeText, "duplicate") {
		t.Errorf("clone notice text = %q, want it to mention the duplicate", noticeText)
	}

	// <peart-import-findings> lives in "settings", a drawer away from "edit" -- task
	// CLONE-EDIT-AUTOOPEN's own deliberate choice, reading CLONE-B2b's own commit message: edit=1's
	// whole point was the title and dates fixed "before anything else", so that is the one drawer
	// that opens on its own, and reaching settings next is still one real click, the same click
	// task ENGAGEMENT-DASH-2 already asked for reaching any of its three drawers. What "no extra
	// click needed" still means is that the picker is already pointed at the source and the finding
	// is already listed the moment this drawer opens -- nobody has to go select it.
	// showModal() makes the rest of the page inert while "edit" is open, so its own Settings trigger
	// -- outside that dialog, in the dashboard's hero header -- cannot be clicked until "edit" closes
	// first.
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

// TestEngagementDashboardAutoOpensEditDrawerFromURLOverBrowser is task CLONE-EDIT-AUTOOPEN's own
// direct proof for PeartEngagementDashboard#_openDrawerFromURL, table-driven since the mechanism
// itself -- read the URL once at load, open "edit" or don't -- has no real per-case setup to repeat.
//
// edit=1 and clonedFrom are proven to open the drawer independently, not only together the way
// _cloneEngagement's own navigation always sends them: a direct link naming only one is still a
// deliberate ask this honors, on its own terms, the same way the code itself carries no combined
// check for both. A pentester gets the identical auto-open a bare edit=1 case, proving the mechanism
// itself carries no role check: the edit permission gate that matters is inside the drawer's own
// content (peart-engagement-detail's admin-gated Edit/Duplicate buttons in _renderSummary, and
// PATCH /engagements' own AdminOnly() server-side, both already proven by
// TestEngagementDetailCloneButtonAdminOnlyOverBrowser and
// TestUpdateEngagementForbiddenForPentesterRegardlessOfMembership), not by whether the drawer opens.
func TestEngagementDashboardAutoOpensEditDrawerFromURLOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	engagement, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "CLONE-EDIT-AUTOOPEN target", Status: domain.EngagementInProgress,
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	other, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "CLONE-EDIT-AUTOOPEN other", Status: domain.EngagementInProgress,
	})
	if err != nil {
		t.Fatalf("CreateEngagement (other): %v", err)
	}
	// docs/security.md section 3.4's own scope: a pentester sees only the engagements they are a
	// member of (requireEngagement/CanSeeEngagement, internal/httpapi/engagement.go), 404
	// indistinguishably from a nonexistent id otherwise -- correct, negation-by-default behavior a
	// fresh CreateEngagement never grants on its own, and exactly what a first attempt at this test
	// hit before this line existed.
	if _, err := app.Store.SetEngagementMembers(ctx0, engagement.ID, []string{app.Demo.Pentester.UserID}); err != nil {
		t.Fatalf("SetEngagementMembers: %v", err)
	}

	tests := []struct {
		name     string
		user     DemoUser
		query    string
		wantOpen bool
	}{
		{"edit=1 alone opens the edit drawer", app.Demo.Admin, "&edit=1", true},
		{"clonedFrom alone also opens it", app.Demo.Admin, "&clonedFrom=" + other.ID, true},
		{"neither param leaves the dashboard static", app.Demo.Admin, "", false},
		{"a pentester gets the same auto-open; the edit gate is inside the drawer, not the mechanism",
			app.Demo.Pentester, "&edit=1", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Each case its own browser context, not a shared tab across cases: this is a fresh
			// LoginAs (a different user, in the pentester case) reaching engagement.html, one of the
			// pages LoginAs's own doc comment warns loses its race against peart-header-identity's
			// own GET /auth/session in practice -- TestNavSidebarItemsAndAdminGateOverBrowser already
			// isolates its own per-role reads the same way, for the same reason.
			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()

			watcher := NewWatcher(ctx, t)

			var editOpen bool
			if err := chromedp.Run(ctx,
				LoginAs(app.BaseURL(), tt.user),
				chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+engagement.ID+tt.query),
				chromedp.WaitVisible(`a[href*="findings.html"]`, chromedp.ByQuery),
				// _openDrawerFromURL runs inside _load, itself never awaited by connectedCallback, and
				// chains two of its own updateComplete waits before showModal(); this gives that room
				// to settle rather than reading the dialog's own open state mid-transition.
				chromedp.Sleep(500*time.Millisecond),
				chromedp.Evaluate(`!!document.querySelector('dialog[data-section="edit"][open]')`, &editOpen),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			watcher.Assert(t)

			if editOpen != tt.wantOpen {
				t.Errorf("edit drawer open = %v, want %v", editOpen, tt.wantOpen)
			}
		})
	}
}
