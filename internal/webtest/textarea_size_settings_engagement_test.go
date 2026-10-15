// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestTextareaSizeSettingsNarrativePersistsPerFieldOverBrowser is task SIZE-MEM-2's own proof for
// installation-settings.js: a height seeded directly into localStorage under one field's own
// "settings-narrative:<field>" key renders on exactly that field's own textarea after a reload, and
// not on a sibling field's -- per-field, not one size shared across the whole section, same
// isolation task SIZE-MEM-1 already proved per-finding.
func TestTextareaSizeSettingsNarrativePersistsPerFieldOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var confidentialityHeight, reportOpeningHeight string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/settings.html"),
		chromedp.WaitVisible(`peart-installation-settings`, chromedp.ByQuery),
		chromedp.Evaluate(`localStorage.setItem("peart:textarea-size:settings-narrative:confidentiality_text", "175")`, nil),

		// Reload: the seeded value must survive a fresh render, not just persist within one session.
		// SETTINGS-RESTYLE-1 made the narrative-defaults section a plain, always-open one -- the field
		// is already in the DOM, no <summary> disclosure to open first.
		chromedp.Navigate(app.BaseURL()+"/settings.html"),
		chromedp.WaitVisible(`#default-confidentiality-text`, chromedp.ByQuery),
		chromedp.Evaluate(`getComputedStyle(document.querySelector("#default-confidentiality-text")).height`, &confidentialityHeight),
		chromedp.Evaluate(`getComputedStyle(document.querySelector("#default-report-opening-text")).height`, &reportOpeningHeight),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if confidentialityHeight != "175px" {
		t.Errorf("confidentiality_text height = %q, want %q (the remembered pixel value)", confidentialityHeight, "175px")
	}
	if reportOpeningHeight == "175px" {
		t.Errorf("report_opening_text height = %q, want it NOT to inherit confidentiality_text's own remembered size", reportOpeningHeight)
	}

	watcher.Assert(t)
}

// TestTextareaSizeEngagementNarrativeDoesNotShareAcrossEngagementsOverBrowser is task SIZE-MEM-2's
// own proof for engagement-detail.js: a height seeded for engagement A's own scope_text renders on
// A's own edit form and not on engagement B's, keyed by engagement id, the same per-finding isolation
// SIZE-MEM-1 already proved, now for engagement-scoped fields.
func TestTextareaSizeEngagementNarrativeDoesNotShareAcrossEngagementsOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	engagementB, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "SIZE-MEM-2 engagement B", Status: domain.EngagementInProgress,
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	engagementA := app.Demo.EngagementID

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var heightA, heightB string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitReady("body"),
		chromedp.Evaluate(`localStorage.setItem("peart:textarea-size:engagement:`+engagementA+`:scope_text", "233")`, nil),

		// task BROWSER-SUITE-GREEN: scope_text's own edit form has lived inside engagement.html's
		// "edit" drawer since the drawer redesign (task 12.x), lazily mounting peart-engagement-detail
		// only once opened -- a bare button.peart-button--primary before OpenEngagementEdit() waited
		// on an element that did not exist yet at all, deterministically, not a load-dependent flake.
		// This test predates that redesign and was never updated; OpenEngagementEdit() is the
		// established way every other test in this package already opens the identical drawer. Task
		// ENGAGEMENT-EDIT-DRAWER-RESET: no click into a summary "Edit" button either any more -- the
		// drawer opens straight into the form, so OpenEngagementEdit's own wait already means the
		// scope_text field is on screen.
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+engagementA),
		OpenEngagementEdit(),
		chromedp.WaitVisible(`textarea[name="scope_text"]`, chromedp.ByQuery),
		// Lit's own updated() lifecycle hook -- what actually applies the remembered height through
		// the CSSOM -- runs a microtask after the element itself is already visible to WaitVisible
		// above, so a bare read right after it can race and observe the pre-apply default height.
		// Polling for the real value is what waits out that gap.
		WaitFor("the remembered height to be applied to the scope textarea", `({
			done: getComputedStyle(document.querySelector('textarea[name="scope_text"]')).height === "233px",
			seen: getComputedStyle(document.querySelector('textarea[name="scope_text"]')).height,
		})`),
		chromedp.Evaluate(`getComputedStyle(document.querySelector('textarea[name="scope_text"]')).height`, &heightA),

		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+engagementB.ID),
		OpenEngagementEdit(),
		chromedp.WaitVisible(`textarea[name="scope_text"]`, chromedp.ByQuery),
		chromedp.Evaluate(`getComputedStyle(document.querySelector('textarea[name="scope_text"]')).height`, &heightB),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if heightA != "233px" {
		t.Errorf("engagement A's own scope_text height = %q, want %q (the remembered pixel value)", heightA, "233px")
	}
	if heightB == "233px" {
		t.Errorf("engagement B's own scope_text height = %q, want it NOT to inherit engagement A's own remembered size", heightB)
	}

	watcher.Assert(t)
}
