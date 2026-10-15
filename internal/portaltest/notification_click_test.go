// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webtest"
)

// TestActingOnANotificationMarksItSeen is task ACTING-ON-A-NOTIFICATION-COUNTS-AS-READING-IT's own
// proof. The bell kept showing 1 after someone had opened the notification and read the report: the
// item is an <a> inside the component, so clicking it failed the "outside" test that closes the
// panel, the browser navigated, and the watermark was never written. The one gesture that proves
// reading was the only one that did not record it.
//
// What proves it is the return trip, not the click. Reading the badge on the same page would pass
// with nothing written at all, because the component is still in memory holding the new state; only
// a fresh load re-reads localStorage, which is where the watermark lives.
func TestActingOnANotificationMarksItSeen(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	mustInsertNotification(t, app.DB, "notif-click-finding", store.NotificationTypeFindingPublished,
		tenant.EngagementID, tenant.ClientID, tenant.PublishedFindingID, severityPtr("high"), "2026-01-01T00:00:00Z")
	mustInsertNotification(t, app.DB, "notif-click-report", store.NotificationTypeReportReady,
		tenant.EngagementID, tenant.ClientID, tenant.ReleasedReportID, nil, "2026-06-01T00:00:00Z")

	ctx, watcher := newBrowserContext(t)

	var loaded int
	var badgeBefore bool
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.WaitVisible(".peart-notifications-bell", chromedp.ByQuery),
		chromedp.Evaluate(notificationsLoadedExpr(2), &loaded, awaitPromise),
		chromedp.Evaluate(badgePresentExpr(true), &badgeBefore, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}
	if loaded != 2 {
		t.Fatalf("the panel holds %d notification(s), want the 2 inserted: the badge is about them", loaded)
	}
	if !badgeBefore {
		t.Fatal("the badge is absent before anything was read, want it present")
	}

	// Open the bell and follow the newest item, which is what a reader does.
	var landed string
	if err := browserrun.Run(ctx,
		webtest.ClickWhenStill(".peart-notifications-bell"),
		chromedp.WaitVisible(".peart-notifications-panel", chromedp.ByQuery),
		webtest.ClickWhenStill(".peart-notifications-list a"),
		webtest.WaitFor("the page the notification points at", `(() => ({
			done: window.location.pathname === "/engagement.html"
				|| window.location.pathname === "/finding.html",
			seen: {at: window.location.href},
		}))()`),
		chromedp.Location(&landed),
	); err != nil {
		t.Fatalf("chromedp.Run (follow the notification): %v", err)
	}
	if !strings.Contains(landed, ".html?id=") {
		t.Fatalf("the notification led to %q, which names nothing: the rest of this test would be"+
			" measuring a page that never loaded", landed)
	}

	// Back to the portal, freshly loaded. This is the assertion: the watermark was written before
	// the navigation, so the badge does not come back.
	var loadedAgain int
	var badgeAfter bool
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(".peart-notifications-bell", chromedp.ByQuery),
		// The same two rows come back from the server, so "no badge" only means the watermark
		// survived once they are back: read before that, it is the empty list talking.
		chromedp.Evaluate(notificationsLoadedExpr(2), &loadedAgain, awaitPromise),
		chromedp.Evaluate(badgePresentExpr(false), &badgeAfter, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (back to the portal): %v", err)
	}
	if loadedAgain != 2 {
		t.Fatalf("the panel holds %d notification(s) after the return, want the same 2: an absent"+
			" badge over an empty list proves nothing", loadedAgain)
	}
	if badgeAfter {
		t.Error("the badge is back after the reader opened the notification and read it: acting on a" +
			" notification is the strongest evidence of reading there is, and it was the one gesture" +
			" that did not record it")
	}
	watcher.Assert(t)
}

// TestClickingOutsideTheNotificationPanelStillMarksSeen is criterion 3. It is one of the two paths
// that already worked, and it is asserted here rather than assumed because the hook this task adds
// sits on the list, inside the component, and the outside-click path turns on the component NOT
// containing the click target.
func TestClickingOutsideTheNotificationPanelStillMarksSeen(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	mustInsertNotification(t, app.DB, "notif-outside", store.NotificationTypeReportReady,
		tenant.EngagementID, tenant.ClientID, tenant.ReleasedReportID, nil, "2026-06-01T00:00:00Z")

	ctx, watcher := newBrowserContext(t)

	var loaded int
	var badgeAfter bool
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.WaitVisible(".peart-notifications-bell", chromedp.ByQuery),
		chromedp.Evaluate(notificationsLoadedExpr(1), &loaded, awaitPromise),
		webtest.ClickWhenStill(".peart-notifications-bell"),
		chromedp.WaitVisible(".peart-notifications-panel", chromedp.ByQuery),
		// Somewhere that is not the component: the page heading.
		webtest.ClickWhenStill("main"),
		webtest.WaitFor("the panel closed by the outside click", `(() => ({
			done: !document.querySelector(".peart-notifications-panel"),
			seen: {panelStillOpen: !!document.querySelector(".peart-notifications-panel")},
		}))()`),
		chromedp.Reload(),
		chromedp.WaitVisible(".peart-notifications-bell", chromedp.ByQuery),
		chromedp.Evaluate(notificationsLoadedExpr(1), &loaded, awaitPromise),
		chromedp.Evaluate(badgePresentExpr(false), &badgeAfter, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (click outside the panel): %v", err)
	}
	if loaded != 1 {
		t.Fatalf("the panel holds %d notification(s) after the reload, want 1", loaded)
	}
	if badgeAfter {
		t.Error("the badge is back after the panel was closed by a click outside it: this path worked" +
			" before this task and has to keep working")
	}
	watcher.Assert(t)
}
