// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// notificationRow is a raw, test-only read of one notification row -- there is no exported list
// method yet (task NOTIFICATIONS-2's own portal-facing read, not this task's), so tests query the
// table directly, the same convention other store tests use for a table with no reader of its own
// yet (e.g. engagement_test.go's own countRows).
type notificationRow struct {
	Type         string
	EngagementID string
	ClientID     string
	SubjectID    string
	Severity     *string
	OccurredAt   string
}

func queryNotifications(t *testing.T, s *Store, engagementID string) []notificationRow {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT type, engagement_id, client_id, subject_id, severity, occurred_at
		FROM notification WHERE engagement_id = ? ORDER BY occurred_at, id`, engagementID)
	if err != nil {
		t.Fatalf("query notification: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var out []notificationRow
	for rows.Next() {
		var r notificationRow
		if err := rows.Scan(&r.Type, &r.EngagementID, &r.ClientID, &r.SubjectID, &r.Severity, &r.OccurredAt); err != nil {
			t.Fatalf("scan notification: %v", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate notification rows: %v", err)
	}
	return out
}

// ---------------------------------------------------------------------------------------------
// Publish -> finding_published
// ---------------------------------------------------------------------------------------------

// TestPublishNotifiesOnlyForConfiguredSeverities is the ticket's own first required case: with the
// default [critical, high], publishing a critical or high finding inserts a row with the right
// effective severity, and publishing a medium, low or info finding inserts nothing at all.
func TestPublishNotifiesOnlyForConfiguredSeverities(t *testing.T) {
	tests := []struct {
		severity     domain.Severity
		wantNotified bool
	}{
		{domain.SeverityCritical, true},
		{domain.SeverityHigh, true},
		{domain.SeverityMedium, false},
		{domain.SeverityLow, false},
		{domain.SeverityInfo, false},
	}
	defaultList := []domain.Severity{domain.SeverityCritical, domain.SeverityHigh}

	for _, tt := range tests {
		t.Run(string(tt.severity), func(t *testing.T) {
			ctx := context.Background()
			s := newTestStoreWithSchema(t)
			c := mustCreateClient(t, s)
			e := mustCreateEngagement(t, s, c.ID)
			a := mustCreateAsset(t, s, e.ID)
			in := completeFindingInput(a.ID)
			in.Severity = tt.severity
			f, err := s.CreateFinding(ctx, e.ID, in, nil)
			if err != nil {
				t.Fatalf("CreateFinding: %v", err)
			}

			if _, err := s.Publish(ctx, e.ID, f.ID, "", nil, defaultList...); err != nil {
				t.Fatalf("Publish: %v", err)
			}

			rows := queryNotifications(t, s, e.ID)
			if tt.wantNotified {
				if len(rows) != 1 {
					t.Fatalf("notification rows = %d, want 1 for severity %s", len(rows), tt.severity)
				}
				if rows[0].Type != NotificationTypeFindingPublished {
					t.Errorf("Type = %q, want %q", rows[0].Type, NotificationTypeFindingPublished)
				}
				if rows[0].Severity == nil || *rows[0].Severity != string(tt.severity) {
					t.Errorf("Severity = %v, want %q", rows[0].Severity, tt.severity)
				}
				if rows[0].SubjectID != f.ID {
					t.Errorf("SubjectID = %q, want the finding id %q", rows[0].SubjectID, f.ID)
				}
				if rows[0].ClientID != c.ID {
					t.Errorf("ClientID = %q, want %q", rows[0].ClientID, c.ID)
				}
			} else if len(rows) != 0 {
				t.Errorf("notification rows = %d, want 0 for severity %s (not in the notify list)", len(rows), tt.severity)
			}
		})
	}
}

// TestPublishNotificationUsesAdjustedSeverityUpward is the ticket's own second required case: a
// finding authored as medium but negotiated up to critical must notify, because the client sees
// the adjusted severity, never the original one.
func TestPublishNotificationUsesAdjustedSeverityUpward(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	in := completeFindingInput(a.ID)
	in.Severity = domain.SeverityMedium
	f, err := s.CreateFinding(ctx, e.ID, in, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := s.SetSeverityAdjustment(ctx, e.ID, f.ID, domain.SeverityCritical, "negotiated up", nil); err != nil {
		t.Fatalf("SetSeverityAdjustment: %v", err)
	}

	if _, err := s.Publish(ctx, e.ID, f.ID, "", nil, domain.SeverityCritical, domain.SeverityHigh); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	rows := queryNotifications(t, s, e.ID)
	if len(rows) != 1 {
		t.Fatalf("notification rows = %d, want 1: the effective (adjusted) severity is critical, in the list", len(rows))
	}
	if rows[0].Severity == nil || *rows[0].Severity != string(domain.SeverityCritical) {
		t.Errorf("Severity = %v, want %q (adjusted, not the authored medium)", rows[0].Severity, domain.SeverityCritical)
	}
}

// TestPublishNotificationUsesAdjustedSeverityDownward is the inverse: a finding authored as
// critical but negotiated down to low must not notify, for the same "the client sees the adjusted
// value" reason.
func TestPublishNotificationUsesAdjustedSeverityDownward(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	in := completeFindingInput(a.ID)
	in.Severity = domain.SeverityCritical
	f, err := s.CreateFinding(ctx, e.ID, in, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := s.SetSeverityAdjustment(ctx, e.ID, f.ID, domain.SeverityLow, "negotiated down", nil); err != nil {
		t.Fatalf("SetSeverityAdjustment: %v", err)
	}

	if _, err := s.Publish(ctx, e.ID, f.ID, "", nil, domain.SeverityCritical, domain.SeverityHigh); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	rows := queryNotifications(t, s, e.ID)
	if len(rows) != 0 {
		t.Errorf("notification rows = %d, want 0: the effective (adjusted) severity is low, not in the list", len(rows))
	}
}

// TestPublishNotifiesWithCustomSeverityList proves Publish's own trigger obeys whatever list it is
// given, not a hardcoded [critical, high]: passed medium alone, a medium-severity publish notifies
// and a high-severity one, no longer in the (custom) list, does not.
func TestPublishNotifiesWithCustomSeverityList(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	mediumIn := completeFindingInput(a.ID)
	mediumIn.Severity = domain.SeverityMedium
	mediumFinding, err := s.CreateFinding(ctx, e.ID, mediumIn, nil)
	if err != nil {
		t.Fatalf("CreateFinding (medium): %v", err)
	}
	highIn := completeFindingInput(a.ID)
	highIn.Severity = domain.SeverityHigh
	highFinding, err := s.CreateFinding(ctx, e.ID, highIn, nil)
	if err != nil {
		t.Fatalf("CreateFinding (high): %v", err)
	}

	customList := []domain.Severity{domain.SeverityMedium}
	if _, err := s.Publish(ctx, e.ID, mediumFinding.ID, "", nil, customList...); err != nil {
		t.Fatalf("Publish (medium): %v", err)
	}
	if _, err := s.Publish(ctx, e.ID, highFinding.ID, "", nil, customList...); err != nil {
		t.Fatalf("Publish (high): %v", err)
	}

	rows := queryNotifications(t, s, e.ID)
	if len(rows) != 1 {
		t.Fatalf("notification rows = %d, want exactly 1 (the medium publish)", len(rows))
	}
	if rows[0].SubjectID != mediumFinding.ID {
		t.Errorf("SubjectID = %q, want the medium finding %q", rows[0].SubjectID, mediumFinding.ID)
	}
}

// TestPublishWithNoSeveritiesArgumentNeverNotifies is the backward-compatible default every
// pre-existing caller of Publish relies on (RegisterPublishRoutes' own doc comment): omitting the
// variadic argument entirely must never notify, whatever the finding's own severity.
func TestPublishWithNoSeveritiesArgumentNeverNotifies(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID) // Severity: critical

	if _, err := s.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	if rows := queryNotifications(t, s, e.ID); len(rows) != 0 {
		t.Errorf("notification rows = %d, want 0: no severities list was passed at all", len(rows))
	}
}

// TestPublishUnchangedRepublishDoesNotNotifyAgain proves a second Publish call that finds the
// content hash unchanged (Created false) does not insert a second notification: nothing new
// exists for the client to be told about.
func TestPublishUnchangedRepublishDoesNotNotifyAgain(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID) // Severity: critical
	list := []domain.Severity{domain.SeverityCritical, domain.SeverityHigh}

	if _, err := s.Publish(ctx, e.ID, f.ID, "", nil, list...); err != nil {
		t.Fatalf("Publish (first): %v", err)
	}
	result, err := s.Publish(ctx, e.ID, f.ID, "", nil, list...)
	if err != nil {
		t.Fatalf("Publish (second): %v", err)
	}
	if result.Created {
		t.Fatal("test setup broken: second publish reports Created = true, want an unchanged no-op")
	}

	if rows := queryNotifications(t, s, e.ID); len(rows) != 1 {
		t.Errorf("notification rows = %d, want exactly 1 (the unchanged republish must not add a second)", len(rows))
	}
}

// TestPublishNotificationAtomicWithRollback is the ticket's own required atomicity proof: forcing
// a failure inside Publish's own transaction, after finding_revision and finding.
// published_revision_id have already been written, must roll back all of it -- including any
// notification row -- leaving nothing behind. Orphaning the engagement's own client_id (bypassing
// foreign key enforcement just for that one raw setup statement, on a dedicated connection closed
// immediately afterward so the toggle never leaks into the pool) makes insertNotification's own
// INSERT -- the last statement Publish's transaction runs -- fail on notification.client_id's own
// foreign key, exactly the "late failure erases an early success" shape
// TestCloneEngagementIsAtomicOnFailure already established for a different table.
func TestPublishNotificationAtomicWithRollback(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID) // Severity: critical

	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatalf("PRAGMA foreign_keys = OFF: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM client WHERE id = ?`, c.ID); err != nil {
		t.Fatalf("orphan engagement's own client_id: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		t.Fatalf("PRAGMA foreign_keys = ON: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close dedicated connection: %v", err)
	}

	beforeRevisions := countRows(t, s, `SELECT count(*) FROM finding_revision`)

	_, err = s.Publish(ctx, e.ID, f.ID, "", nil, domain.SeverityCritical, domain.SeverityHigh)
	if err == nil {
		t.Fatal("Publish against an orphaned client = nil error, want a foreign key failure on notification.client_id")
	}

	afterRevisions := countRows(t, s, `SELECT count(*) FROM finding_revision`)
	if afterRevisions != beforeRevisions {
		t.Errorf("finding_revision count = %d after a failed publish, want unchanged %d", afterRevisions, beforeRevisions)
	}
	if rows := queryNotifications(t, s, e.ID); len(rows) != 0 {
		t.Errorf("notification rows = %d after a failed publish, want 0: nothing must survive a rollback", len(rows))
	}

	var publishedRevisionID *string
	err = s.db.QueryRowContext(ctx,
		`SELECT published_revision_id FROM finding WHERE id = ?`, f.ID,
	).Scan(&publishedRevisionID)
	if err != nil {
		t.Fatalf("query finding: %v", err)
	}
	if publishedRevisionID != nil {
		t.Errorf("published_revision_id = %v after a failed publish, want NULL", publishedRevisionID)
	}
}

// ---------------------------------------------------------------------------------------------
// ReleaseGeneratedReport -> report_ready
// ---------------------------------------------------------------------------------------------

// TestReleaseGeneratedReportNotifiesWithNilSeverity is the ticket's own third required case: a
// released report inserts a report_ready row with severity NULL, unconditionally -- there is no
// severity list to check against for a report.
func TestReleaseGeneratedReportNotifiesWithNilSeverity(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)

	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	// Mere finalization (generation) must not notify: this is not yet "vira visível ao cliente."
	if rows := queryNotifications(t, s, e.ID); len(rows) != 0 {
		t.Fatalf("notification rows after finalize (not released) = %d, want 0", len(rows))
	}

	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	rows := queryNotifications(t, s, e.ID)
	if len(rows) != 1 {
		t.Fatalf("notification rows = %d, want 1", len(rows))
	}
	if rows[0].Type != NotificationTypeReportReady {
		t.Errorf("Type = %q, want %q", rows[0].Type, NotificationTypeReportReady)
	}
	if rows[0].Severity != nil {
		t.Errorf("Severity = %v, want NULL for a report", *rows[0].Severity)
	}
	if rows[0].SubjectID != r.ID {
		t.Errorf("SubjectID = %q, want the report id %q", rows[0].SubjectID, r.ID)
	}
	if rows[0].ClientID != c.ID {
		t.Errorf("ClientID = %q, want %q", rows[0].ClientID, c.ID)
	}
}

// TestReleaseGeneratedReportNotifiesAgainOnRerelease proves a re-release after withdrawal -- the
// report becoming visible to the client for a second time -- notifies again: WithdrawGeneratedReport
// hid it, so becoming visible again is exactly the event this trigger exists for.
func TestReleaseGeneratedReportNotifiesAgainOnRerelease(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)

	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport (first): %v", err)
	}
	if _, err := s.WithdrawGeneratedReport(ctx, e.ID, r.ID, nil); err != nil {
		t.Fatalf("WithdrawGeneratedReport: %v", err)
	}
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport (second): %v", err)
	}

	if rows := queryNotifications(t, s, e.ID); len(rows) != 2 {
		t.Errorf("notification rows = %d, want 2 (one per release)", len(rows))
	}
}
