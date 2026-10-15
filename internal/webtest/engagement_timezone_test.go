// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestEngagementTimezoneIsChosenNotTyped is criterion 5 of task
// THE-WINDOW-SAYS-WHICH-CLOCK-IT-MEANS: the field was a free-text input, and the label it holds is
// what the report prints beside the test window, so a typo there is a document that says one hour
// and means another.
//
// The zone used is Pacific/Chatham, which is nobody's local zone and has a 45-minute offset: a
// select accidentally built from the browser's own single zone would not contain it.
func TestEngagementTimezoneIsChosenNotTyped(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seed := context.Background()

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	const zone = "Pacific/Chatham"
	const field = `peart-engagement-detail select[name="timezone"]`

	var offered int
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementEdit(),
		// A select, not an input: the field used to be free text and the point of the task is that
		// it is chosen from the browser's own IANA list.
		chromedp.WaitVisible(field, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll('`+field+` option').length`, &offered),
	); err != nil {
		t.Fatalf("chromedp.Run (open the form): %v", err)
	}
	if offered < 100 {
		t.Fatalf("the picker offers %d zone(s): that is not the IANA list, so this test would be"+
			" measuring a hand-kept copy of it", offered)
	}

	if err := browserrun.Run(ctx,
		selectOptionByText(field, zone),
		ClickWhenStill(`peart-engagement-detail form button[type="submit"]`),
		WaitFor("the save to come back", `(() => {
			const el = document.querySelector("peart-engagement-detail");
			const error = el?.querySelector(".peart-setup-error");
			const editing = !!el?.querySelector('select[name="timezone"]');
			return {done: !editing && !error, seen: {editing, error: error?.textContent ?? null}};
		})()`),
	); err != nil {
		t.Fatalf("chromedp.Run (choose and save): %v", err)
	}

	// The server is the witness: a select that looked right over a request that sent something else
	// is the failure this is written against.
	stored, err := app.Store.GetEngagement(seed, app.Demo.EngagementID)
	if err != nil {
		t.Fatalf("GetEngagement: %v", err)
	}
	if stored.Timezone != zone {
		t.Errorf("stored timezone = %q, want %q", stored.Timezone, zone)
	}

	watcher.Assert(t)
}
