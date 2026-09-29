// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// mustInsertNotification inserts a notification row directly: task NOTIFICATIONS-1's own
// insertNotification (internal/store) is unexported, reachable only from inside Publish and
// ReleaseGeneratedReport's own transactions, so a test here that only cares about the read side
// builds the fixture row by hand -- the same "raw insert for a shape nothing in this package
// creates yet" convention isolation_test.go's own buildTenant already uses for a portal account
// and a report.
func mustInsertNotification(
	t *testing.T, db *sql.DB, id, notifType, engagementID, clientID, subjectID string, severity *string, occurredAt string,
) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), `
		INSERT INTO notification (id, type, engagement_id, client_id, subject_id, severity, occurred_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, notifType, engagementID, clientID, subjectID, severity, occurredAt,
	)
	if err != nil {
		t.Fatalf("insert notification: %v", err)
	}
}

func severityPtr(s domain.Severity) *string {
	v := string(s)
	return &v
}

// ---------------------------------------------------------------------------------------------
// ReadService.ListNotifications
// ---------------------------------------------------------------------------------------------

// TestListNotificationsScopedToClient is the ticket's own required isolation proof: client A's
// list must never contain a row belonging to client B, the security boundary this whole route
// exists inside.
func TestListNotificationsScopedToClient(t *testing.T) {
	st, db, read := newTestReadFixture(t)
	clientA := mustCreateTestClient(t, st, "Acme")
	clientB := mustCreateTestClient(t, st, "Beta")
	engA := mustCreateTestEngagement(t, st, clientA.ID, nil)
	engB := mustCreateTestEngagement(t, st, clientB.ID, nil)

	mustInsertNotification(t, db, "notif-a", store.NotificationTypeFindingPublished, engA.ID, clientA.ID, "finding-a",
		severityPtr(domain.SeverityCritical), "2026-01-01T00:00:00Z")
	mustInsertNotification(t, db, "notif-b", store.NotificationTypeFindingPublished, engB.ID, clientB.ID, "finding-b",
		severityPtr(domain.SeverityCritical), "2026-01-01T00:00:00Z")

	gotA, err := read.ListNotifications(context.Background(), testActor(clientA.ID))
	if err != nil {
		t.Fatalf("ListNotifications(A): %v", err)
	}
	if len(gotA) != 1 || gotA[0].ID != "notif-a" {
		t.Fatalf("ListNotifications(A) = %+v, want exactly notif-a", gotA)
	}

	gotB, err := read.ListNotifications(context.Background(), testActor(clientB.ID))
	if err != nil {
		t.Fatalf("ListNotifications(B): %v", err)
	}
	if len(gotB) != 1 || gotB[0].ID != "notif-b" {
		t.Fatalf("ListNotifications(B) = %+v, want exactly notif-b", gotB)
	}
}

func TestListNotificationsEmptyForClientWithNone(t *testing.T) {
	st, _, read := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")

	got, err := read.ListNotifications(context.Background(), testActor(client.ID))
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("ListNotifications = %+v, want empty", got)
	}
}

// TestListNotificationsOrderedNewestFirst inserts three rows out of chronological order and
// confirms ListNotifications still returns them newest occurred_at first.
func TestListNotificationsOrderedNewestFirst(t *testing.T) {
	st, db, read := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	eng := mustCreateTestEngagement(t, st, client.ID, nil)

	mustInsertNotification(t, db, "middle", store.NotificationTypeReportReady, eng.ID, client.ID,
		"report-1", nil, "2026-06-01T00:00:00Z")
	mustInsertNotification(t, db, "oldest", store.NotificationTypeReportReady, eng.ID, client.ID,
		"report-2", nil, "2026-01-01T00:00:00Z")
	mustInsertNotification(t, db, "newest", store.NotificationTypeReportReady, eng.ID, client.ID,
		"report-3", nil, "2026-12-01T00:00:00Z")

	got, err := read.ListNotifications(context.Background(), testActor(client.ID))
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("ListNotifications = %+v, want 3 rows", got)
	}
	wantOrder := []string{"newest", "middle", "oldest"}
	for i, want := range wantOrder {
		if got[i].ID != want {
			t.Errorf("position %d = %q, want %q (order = %v)", i, got[i].ID, want, ids(got))
		}
	}
}

func ids(ns []PortalNotification) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = n.ID
	}
	return out
}

// TestListNotificationsReportReadyHasNilSeverityAndDisplayID is the ticket's own required
// report_ready case: no severity of its own, and no finding to resolve a display_id from.
func TestListNotificationsReportReadyHasNilSeverityAndDisplayID(t *testing.T) {
	st, db, read := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	eng := mustCreateTestEngagement(t, st, client.ID, nil)
	mustInsertNotification(t, db, "notif-1", store.NotificationTypeReportReady, eng.ID, client.ID,
		"report-1", nil, "2026-01-01T00:00:00Z")

	got, err := read.ListNotifications(context.Background(), testActor(client.ID))
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("ListNotifications = %+v, want 1 row", got)
	}
	if got[0].Type != store.NotificationTypeReportReady {
		t.Errorf("Type = %q, want %q", got[0].Type, store.NotificationTypeReportReady)
	}
	if got[0].Severity != nil {
		t.Errorf("Severity = %v, want nil for report_ready", *got[0].Severity)
	}
	if got[0].DisplayID != nil {
		t.Errorf("DisplayID = %v, want nil for report_ready", *got[0].DisplayID)
	}
	if got[0].Code != eng.Code {
		t.Errorf("Code = %q, want the engagement's own %q", got[0].Code, eng.Code)
	}
	if got[0].SubjectID != "report-1" {
		t.Errorf("SubjectID = %q, want report-1", got[0].SubjectID)
	}
}

// TestListNotificationsFindingPublishedResolvesDisplayIDAndCode is the mirror case: a
// finding_published row resolves both the engagement's code and the finding's own display_id by
// join, and keeps the severity frozen onto the row at publish time.
func TestListNotificationsFindingPublishedResolvesDisplayIDAndCode(t *testing.T) {
	st, db, read := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	eng := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, eng.ID)
	finding := mustCreatePublishedFinding(t, st, eng.ID, asset.ID, func(in *store.FindingInput) {
		in.Severity = domain.SeverityCritical
	})
	mustInsertNotification(t, db, "notif-1", store.NotificationTypeFindingPublished, eng.ID, client.ID, finding.ID,
		severityPtr(domain.SeverityCritical), "2026-01-01T00:00:00Z")

	got, err := read.ListNotifications(context.Background(), testActor(client.ID))
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("ListNotifications = %+v, want 1 row", got)
	}
	if got[0].Code != eng.Code {
		t.Errorf("Code = %q, want %q", got[0].Code, eng.Code)
	}
	if got[0].DisplayID == nil || *got[0].DisplayID != finding.DisplayID {
		t.Errorf("DisplayID = %v, want %q", got[0].DisplayID, finding.DisplayID)
	}
	if got[0].Severity == nil || *got[0].Severity != string(domain.SeverityCritical) {
		t.Errorf("Severity = %v, want %q", got[0].Severity, domain.SeverityCritical)
	}
	if got[0].SubjectID != finding.ID {
		t.Errorf("SubjectID = %q, want the finding id %q", got[0].SubjectID, finding.ID)
	}
}

// TestListNotificationsFindingPublishedSurvivesFindingDeletion proves the notification row is not
// erased, and degrades its own DisplayID to nil instead of erroring, when the finding it names no
// longer exists -- notification carries no foreign key to finding, on purpose (migrations/
// 0028_notification.sql's own comment). The row is removed by a raw DELETE, not
// store.DeleteFinding: that method refuses to delete a finding once published ("achado publicado é
// a evidência entregue ao cliente"), so the only way a finding_published row's own finding could
// ever actually go missing today is an engagement purge -- which cascades the notification row
// away too, the opposite of what this test needs to exercise -- or exactly this kind of direct
// manipulation. Worth proving anyway: an INNER JOIN here, instead of the LEFT JOIN the code
// actually uses, would make this scenario error the whole list instead of just one field.
func TestListNotificationsFindingPublishedSurvivesFindingDeletion(t *testing.T) {
	st, db, read := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	eng := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, eng.ID)
	finding := mustCreatePublishedFinding(t, st, eng.ID, asset.ID, nil)
	mustInsertNotification(t, db, "notif-1", store.NotificationTypeFindingPublished, eng.ID, client.ID, finding.ID,
		severityPtr(domain.SeverityHigh), "2026-01-01T00:00:00Z")

	if _, err := db.ExecContext(context.Background(), `DELETE FROM finding WHERE id = ?`, finding.ID); err != nil {
		t.Fatalf("raw delete finding: %v", err)
	}

	got, err := read.ListNotifications(context.Background(), testActor(client.ID))
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("ListNotifications = %+v, want the row to survive the finding's own deletion", got)
	}
	if got[0].DisplayID != nil {
		t.Errorf("DisplayID = %v, want nil once the finding no longer exists", *got[0].DisplayID)
	}
}

// ---------------------------------------------------------------------------------------------
// GET /notifications (HTTP)
// ---------------------------------------------------------------------------------------------

func TestListNotificationsRequiresSession(t *testing.T) {
	h := newPortalTestHarness(t)
	rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodGet, "/notifications", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestListNotificationsOverHTTPIsolatedByClient is the same isolation proof as
// TestListNotificationsScopedToClient, exercised through the real route and a real session cookie
// rather than calling ReadService directly -- the shape TestGetEngagementNotFoundForOtherClientsEngagement
// already establishes for a different resource in this file.
func TestListNotificationsOverHTTPIsolatedByClient(t *testing.T) {
	h := newPortalTestHarness(t)
	fxA := h.newFixture(t, "acme")
	fxB := h.newFixture(t, "beta")

	mustInsertNotification(t, h.db, "notif-a", store.NotificationTypeReportReady, fxA.engagement.ID, fxA.client.ID,
		"report-a", nil, "2026-01-01T00:00:00Z")
	mustInsertNotification(t, h.db, "notif-b", store.NotificationTypeReportReady, fxB.engagement.ID, fxB.client.ID,
		"report-b", nil, "2026-01-01T00:00:00Z")

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/notifications", fxA.cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out []portalNotificationResponse
	decodeBody(t, rec, &out)
	if len(out) != 1 || out[0].ID != "notif-a" {
		t.Fatalf("client A's own notifications = %+v, want exactly notif-a, never client B's", out)
	}
}

// TestListNotificationsResponseHasNoContentField is the ticket's own required proof, at the wire
// level: decoding into a generic map and checking the exact key set catches an extra field a typed
// struct's own json tags could otherwise silently carry without this test noticing.
func TestListNotificationsResponseHasNoContentField(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	asset := fx.asset
	finding := mustCreatePublishedFinding(t, h.st, fx.engagement.ID, asset.ID, func(in *store.FindingInput) {
		in.Severity = domain.SeverityCritical
	})
	mustInsertNotification(t, h.db, "notif-1", store.NotificationTypeFindingPublished, fx.engagement.ID, fx.client.ID,
		finding.ID, severityPtr(domain.SeverityCritical), "2026-01-01T00:00:00Z")

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/notifications", fx.cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out []map[string]any
	decodeBody(t, rec, &out)
	if len(out) != 1 {
		t.Fatalf("response = %+v, want exactly one item", out)
	}
	wantKeys := map[string]bool{
		"id": true, "type": true, "engagement_id": true, "code": true,
		"subject_id": true, "display_id": true, "severity": true, "occurred_at": true,
	}
	if len(out[0]) != len(wantKeys) {
		t.Fatalf("response item has %d keys %v, want exactly %v", len(out[0]), keysOf(out[0]), wantKeys)
	}
	for k := range out[0] {
		if !wantKeys[k] {
			t.Errorf("response item has unexpected key %q -- possible content leak", k)
		}
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
