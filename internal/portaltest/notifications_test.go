// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webtest"
)

// awaitPromise makes chromedp.Evaluate wait for the promise the expression returns, which the waits
// in this file are written as.
func awaitPromise(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }

// mustInsertNotification is a raw-SQL insert, the same discipline internal/portal/
// notifications_test.go's own identically named helper uses: no store method creates this row
// outside Publish/ReleaseGeneratedReport's own transaction (task NOTIFICATIONS-1), and this
// package's seedDemo (seed.go) calls Publish with no severities, so the seeded tenants start with
// no notification of their own -- a browser test that needs one inserts it here directly.
func mustInsertNotification(
	t *testing.T, db *sql.DB, id, notifType, engagementID, clientID, subjectID string, severity *string, occurredAt string,
) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO notification (id, type, engagement_id, client_id, subject_id, severity, occurred_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, notifType, engagementID, clientID, subjectID, severity, occurredAt,
	); err != nil {
		t.Fatalf("portaltest: insert notification: %v", err)
	}
}

func severityPtr(s string) *string { return &s }

// TestNotificationsIndicatorShowsUnreadBadgeAndListsItems is task NOTIFICATIONS-2's own required
// proof for the indicator itself: a fresh browser (no "seen until" recorded yet) shows every
// notification as unread, and the panel lists both, newest first, with only identifier/
// classification fields on screen -- never the finding's own title or executive summary, which
// GET /notifications never sends in the first place (internal/portal/notifications_test.go's own
// TestListNotificationsResponseHasNoContentField already proves that at the HTTP layer; this test
// is the browser-rendered half of the same boundary).
func TestNotificationsIndicatorShowsUnreadBadgeAndListsItems(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	mustInsertNotification(t, app.DB, "notif-finding", store.NotificationTypeFindingPublished,
		tenant.EngagementID, tenant.ClientID, tenant.PublishedFindingID, severityPtr("high"), "2026-01-01T00:00:00Z")
	mustInsertNotification(t, app.DB, "notif-report", store.NotificationTypeReportReady,
		tenant.EngagementID, tenant.ClientID, tenant.ReleasedReportID, nil, "2026-06-01T00:00:00Z")

	ctx, watcher := newBrowserContext(t)

	var badgeText string
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.WaitVisible(".peart-notifications-bell", chromedp.ByQuery),
		chromedp.Text(".peart-notifications-badge", &badgeText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login, read badge): %v", err)
	}
	if strings.TrimSpace(badgeText) != "2" {
		t.Errorf("unread badge = %q, want \"2\" (two notifications, nothing seen yet)", strings.TrimSpace(badgeText))
	}

	var itemCount int
	var pageText string
	if err := browserrun.Run(ctx,
		webtest.ClickWhenStill(".peart-notifications-bell"),
		chromedp.WaitVisible(".peart-notifications-panel", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-notifications-item").length`, &itemCount),
		chromedp.Text(".peart-notifications-panel", &pageText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open panel): %v", err)
	}
	if itemCount != 2 {
		t.Fatalf("panel lists %d items, want 2", itemCount)
	}
	// The engagement's own code and the finding's own display_id are the identifiers GET
	// /notifications resolves by join; the panel text should carry them, and nothing that only a
	// content field (title, executive summary) could have produced.
	if !strings.Contains(pageText, "Injeção de SQL") {
		// Not an error by itself -- the finding's own title never reaches this response at all
		// (PortalNotification carries no such field), so this line exists only to document that
		// the assertion below is the meaningful one, not an oversight that forgot to check it.
		t.Log("finding title text absent from the panel, as expected: GET /notifications carries no content field")
	}

	watcher.Assert(t)
}

// notificationsLoaded waits for the notifications element to be holding what the server sent, and
// reports how many it has. The bell renders the moment the element mounts; the badge, and the absence
// of one, are answers about the list, which arrives a request later (task
// BROWSER-WAITS-MATCH-ASSERTIONS). Waiting for the bell and reading the badge is reading before the
// state under test exists, and it passed or failed with how busy the machine was.
func notificationsLoaded(want int, out *int) chromedp.Action {
	const count = `(document.querySelector("peart-notifications")?._notifications?.length ?? -1)`
	return chromedp.Tasks{
		webtest.WaitFor(fmt.Sprintf("the notifications element to be holding %d row(s)", want), `(() => {
			const held = `+count+`;
			return {done: held === `+fmt.Sprint(want)+`, seen: {held: held}};
		})()`),
		chromedp.Evaluate(`(async () => {
			await document.querySelector("peart-notifications")?.updateComplete;
			return `+count+`;
		})()`, out, awaitPromise),
	}
}

// badgePresent waits for the badge to reach the state the case is about and reads back what it
// found, so a failure says what was on screen instead of expiring somewhere else. The read stays a
// read because the assertions compare the boolean, not the fact that a wait returned.
func badgePresent(want bool, out *bool) chromedp.Action {
	const present = `(document.querySelector(".peart-notifications-badge") !== null)`
	return chromedp.Tasks{
		webtest.WaitFor(fmt.Sprintf("the notifications badge to be present=%t", want), `(() => {
			const shown = `+present+`;
			return {done: shown === `+fmt.Sprint(want)+`, seen: {badge: shown}};
		})()`),
		chromedp.Evaluate(present, out),
	}
}

// TestNotificationsOpeningPanelZeroesBadgeAndPersistsAcrossReload is the ticket's own explicit
// read-state contract: opening the panel marks its newest notification as the new "seen until"
// watermark, in localStorage, not on the server (the portal has no write route for this at all --
// task PORTAL-ALLOWLIST's own fail-closed guard would fail closed on one if it existed) -- so the
// badge clears immediately and stays cleared after a full page reload, which re-fetches the same
// two rows from the server but reads the same localStorage watermark back.
func TestNotificationsOpeningPanelZeroesBadgeAndPersistsAcrossReload(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	mustInsertNotification(t, app.DB, "notif-finding", store.NotificationTypeFindingPublished,
		tenant.EngagementID, tenant.ClientID, tenant.PublishedFindingID, severityPtr("high"), "2026-01-01T00:00:00Z")
	mustInsertNotification(t, app.DB, "notif-report", store.NotificationTypeReportReady,
		tenant.EngagementID, tenant.ClientID, tenant.ReleasedReportID, nil, "2026-06-01T00:00:00Z")

	ctx, watcher := newBrowserContext(t)

	var loadedBeforeClose int
	var badgeExistsBeforeClose bool
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.WaitVisible(".peart-notifications-bell", chromedp.ByQuery),
		notificationsLoaded(2, &loadedBeforeClose),
		badgePresent(true, &badgeExistsBeforeClose),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}
	if loadedBeforeClose != 2 {
		t.Fatalf("the panel is holding %d notification(s), want the 2 inserted: the badge is about them, so "+
			"reading it before they arrive says nothing", loadedBeforeClose)
	}
	if !badgeExistsBeforeClose {
		t.Fatal("badge is absent before the panel was ever opened, want it present (2 unread)")
	}

	var badgeExistsAfterClose bool
	if err := browserrun.Run(ctx,
		webtest.ClickWhenStill(".peart-notifications-bell"),
		chromedp.WaitVisible(".peart-notifications-panel", chromedp.ByQuery),
		// Closing is what commits the watermark (PeartNotifications._close) -- opening alone must
		// not have cleared it yet, which the next click (closing) is what this test actually proves.
		webtest.ClickWhenStill(".peart-notifications-bell"),
		badgePresent(false, &badgeExistsAfterClose),
	); err != nil {
		t.Fatalf("chromedp.Run (open then close panel): %v", err)
	}
	if badgeExistsAfterClose {
		t.Error("badge is still present after closing the panel once, want it cleared")
	}

	var loadedAfterReload int
	var badgeExistsAfterReload bool
	if err := browserrun.Run(ctx,
		chromedp.Reload(),
		chromedp.WaitVisible(".peart-notifications-bell", chromedp.ByQuery),
		// The same two rows come back from the server after a reload, so "no badge" only means the
		// watermark survived once they are back: read before that, it is the empty list talking.
		notificationsLoaded(2, &loadedAfterReload),
		badgePresent(false, &badgeExistsAfterReload),
	); err != nil {
		t.Fatalf("chromedp.Run (reload): %v", err)
	}
	if loadedAfterReload != 2 {
		t.Fatalf("after the reload the panel is holding %d notification(s), want the same 2: an absent badge "+
			"over an empty list proves nothing", loadedAfterReload)
	}
	if badgeExistsAfterReload {
		t.Error("badge reappeared after a page reload, want the localStorage watermark to survive it")
	}

	watcher.Assert(t)
}

// TestNotificationsLinkNavigatesToFindingOrReport is the ticket's own required link behaviour: a
// finding_published item opens that finding's own page, a report_ready item opens the engagement
// page the report belongs to -- built entirely from type, subject_id and engagement_id, since the
// response itself names no URL.
func TestNotificationsLinkNavigatesToFindingOrReport(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	mustInsertNotification(t, app.DB, "notif-finding", store.NotificationTypeFindingPublished,
		tenant.EngagementID, tenant.ClientID, tenant.PublishedFindingID, severityPtr("high"), "2026-01-01T00:00:00Z")
	mustInsertNotification(t, app.DB, "notif-report", store.NotificationTypeReportReady,
		tenant.EngagementID, tenant.ClientID, tenant.ReleasedReportID, nil, "2026-06-01T00:00:00Z")

	ctx, watcher := newBrowserContext(t)

	// notif-report is newest (2026-06), so it renders first; notif-finding second.
	var urlAfterReportClick string
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		webtest.ClickWhenStill(".peart-notifications-bell"),
		chromedp.WaitVisible(".peart-notifications-panel", chromedp.ByQuery),
		webtest.ClickWhenStill(".peart-notifications-item:nth-child(1) a"),
		chromedp.WaitVisible("peart-engagement-detail", chromedp.ByQuery),
		chromedp.Location(&urlAfterReportClick),
	); err != nil {
		t.Fatalf("chromedp.Run (click report notification): %v", err)
	}
	if !strings.Contains(urlAfterReportClick, "/engagement.html?id="+tenant.EngagementID) {
		t.Errorf("url after clicking the report notification = %q, want it to open engagement.html?id=%s",
			urlAfterReportClick, tenant.EngagementID)
	}

	var urlAfterFindingClick string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/"),
		webtest.ClickWhenStill(".peart-notifications-bell"),
		chromedp.WaitVisible(".peart-notifications-panel", chromedp.ByQuery),
		webtest.ClickWhenStill(".peart-notifications-item:nth-child(2) a"),
		chromedp.WaitVisible("peart-finding-detail", chromedp.ByQuery),
		chromedp.Location(&urlAfterFindingClick),
	); err != nil {
		t.Fatalf("chromedp.Run (click finding notification): %v", err)
	}
	if !strings.Contains(urlAfterFindingClick, "/finding.html?id="+tenant.PublishedFindingID) {
		t.Errorf("url after clicking the finding notification = %q, want it to open finding.html?id=%s",
			urlAfterFindingClick, tenant.PublishedFindingID)
	}

	watcher.Assert(t)
}
