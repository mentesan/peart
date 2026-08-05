package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestRecordAuditEventDefaultsAndRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	actor := "user-1"
	recorded, err := s.RecordAuditEvent(ctx, AuditEventInput{
		Surface:      AuditSurfaceInternal,
		ActorUserID:  &actor,
		Action:       "engagement.created",
		SubjectType:  "engagement",
		SubjectID:    e.ID,
		EngagementID: &e.ID,
		Detail:       map[string]any{"count": 1},
	})
	if err != nil {
		t.Fatalf("RecordAuditEvent: %v", err)
	}
	if recorded.ID == "" {
		t.Fatal("RecordAuditEvent returned an empty id")
	}
	if recorded.ActorKind != AuditActorSystem {
		t.Errorf("ActorKind = %q, want the default %q", recorded.ActorKind, AuditActorSystem)
	}
	if recorded.Result != AuditResultSuccess {
		t.Errorf("Result = %q, want the default %q", recorded.Result, AuditResultSuccess)
	}

	list, err := s.ListAuditEvents(ctx, AuditEventFilter{EngagementID: e.ID})
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("ListAuditEvents = %d, want 1", len(list))
	}
	got := list[0]
	if got.Action != "engagement.created" || got.SubjectID != e.ID {
		t.Errorf("listed event = %+v, want action engagement.created for subject %s", got, e.ID)
	}
	if got.Detail["count"] != float64(1) { // JSON numbers decode as float64
		t.Errorf("Detail[count] = %v, want 1", got.Detail["count"])
	}
}

func TestRecordAuditEventEmptyDetailRoundTripsAsEmptyMap(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	_, err := s.RecordAuditEvent(ctx, AuditEventInput{
		Surface: AuditSurfaceSystem, Action: "app_setting.no_detail",
	})
	if err != nil {
		t.Fatalf("RecordAuditEvent: %v", err)
	}

	if n := countRows(t, s, `SELECT count(*) FROM audit_event WHERE detail = '{}'`); n != 1 {
		t.Errorf("rows with detail = '{}' = %d, want 1: a nil Detail must still write valid JSON, not NULL", n)
	}
}

func TestListAuditEventsFilterByEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)

	if _, err := s.RecordAuditEvent(ctx, AuditEventInput{Surface: AuditSurfaceInternal, Action: "a", EngagementID: &e1.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordAuditEvent(ctx, AuditEventInput{Surface: AuditSurfaceInternal, Action: "b", EngagementID: &e2.ID}); err != nil {
		t.Fatal(err)
	}

	list, err := s.ListAuditEvents(ctx, AuditEventFilter{EngagementID: e1.ID})
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	if len(list) != 1 || list[0].Action != "a" {
		t.Errorf("ListAuditEvents(engagement filter) = %+v, want just event \"a\"", list)
	}
}

// TestAuditEventSurvivesEngagementAndClientPurge is the test the task asks for explicitly:
// engagement_id, engagement_code and client_id carry no foreign key, precisely so that an audit
// record naming an engagement or a client outlives both being deleted. This exercises the real
// deletion paths, DeleteEngagement and DeleteClient, not a direct DELETE FROM engagement that would
// prove less: if either column were a real foreign key, ON DELETE CASCADE would take the audit row
// down with it, and ON DELETE RESTRICT would block the very deletion this test performs.
func TestAuditEventSurvivesEngagementAndClientPurge(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	recorded, err := s.RecordAuditEvent(ctx, AuditEventInput{
		Surface:        AuditSurfaceInternal,
		Action:         "engagement.purged",
		SubjectType:    "engagement",
		SubjectID:      e.ID,
		EngagementID:   &e.ID,
		EngagementCode: &e.Code,
		ClientID:       &c.ID,
	})
	if err != nil {
		t.Fatalf("RecordAuditEvent: %v", err)
	}

	if err := s.DeleteEngagement(ctx, e.ID); err != nil {
		t.Fatalf("DeleteEngagement: %v", err)
	}
	if err := s.DeleteClient(ctx, c.ID); err != nil {
		t.Fatalf("DeleteClient: %v", err)
	}

	// Both referenced rows are now gone.
	if _, err := s.GetEngagement(ctx, e.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("engagement still exists after DeleteEngagement: %v", err)
	}
	if _, err := s.GetClient(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("client still exists after DeleteClient: %v", err)
	}

	var engagementID, engagementCode, clientID string
	err = s.db.QueryRowContext(ctx,
		`SELECT engagement_id, engagement_code, client_id FROM audit_event WHERE id = ?`, recorded.ID,
	).Scan(&engagementID, &engagementCode, &clientID)
	if err != nil {
		t.Fatalf("the audit event itself did not survive the purge: %v", err)
	}
	if engagementID != e.ID {
		t.Errorf("engagement_id = %q after purge, want the original %q", engagementID, e.ID)
	}
	if engagementCode != e.Code {
		t.Errorf("engagement_code = %q after purge, want the original %q", engagementCode, e.Code)
	}
	if clientID != c.ID {
		t.Errorf("client_id = %q after purge, want the original %q", clientID, c.ID)
	}
}

// TestAuditEventNeverUpdatedOrDeleted is what the task asks to verify explicitly: no function in
// this package updates or deletes an audit_event row, and the package exposes none that could.
// There being no RemoveAuditEvent or similar exported method is a property of the source itself,
// not something a test observes; what this test checks mechanically is that no source file issues
// UPDATE or DELETE against the table, the same check retest_test.go runs for finding_revision and
// verification_status.
func TestAuditEventNeverUpdatedOrDeleted(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		lower := strings.ToLower(string(raw))
		if strings.Contains(lower, "update audit_event") {
			t.Errorf("%s issues an UPDATE against audit_event", name)
		}
		if strings.Contains(lower, "delete from audit_event") {
			t.Errorf("%s issues a DELETE against audit_event", name)
		}
	}
}
