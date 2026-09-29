// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/store"
)

func TestListAuditEventsRouteReturnsRecordedEvents(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	e := mustCreateTestEngagement(t, st)

	actor := "some-user"
	if _, err := st.RecordAuditEvent(context.Background(), store.AuditEventInput{
		Surface: store.AuditSurfaceInternal, ActorUserID: &actor, Action: "engagement.created",
		SubjectType: "engagement", SubjectID: e.ID, EngagementID: &e.ID, EngagementCode: &e.Code,
		Detail: map[string]any{"count": 1},
	}); err != nil {
		t.Fatalf("RecordAuditEvent: %v", err)
	}

	rec := doRequest(t, mux, http.MethodGet, "/audit-events", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[auditEventResponse]](t, rec)
	found := false
	for _, ev := range page.Items {
		if ev.SubjectID == e.ID {
			found = true
			if ev.Action != "engagement.created" {
				t.Errorf("Action = %q, want %q", ev.Action, "engagement.created")
			}
			if ev.ActorUserID == nil || *ev.ActorUserID != actor {
				t.Errorf("ActorUserID = %v, want a pointer to %q", ev.ActorUserID, actor)
			}
			if ev.Detail["count"] != float64(1) {
				t.Errorf("Detail[count] = %v, want 1", ev.Detail["count"])
			}
		}
	}
	if !found {
		t.Fatalf("items = %+v, missing the just-recorded event", page.Items)
	}
}

func TestListAuditEventsRouteFiltersByEngagement(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	e1 := mustCreateTestEngagement(t, st)
	e2 := mustCreateTestEngagement(t, st)

	if _, err := st.RecordAuditEvent(context.Background(), store.AuditEventInput{
		Surface: store.AuditSurfaceInternal, Action: "a", EngagementID: &e1.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordAuditEvent(context.Background(), store.AuditEventInput{
		Surface: store.AuditSurfaceInternal, Action: "b", EngagementID: &e2.ID,
	}); err != nil {
		t.Fatal(err)
	}

	rec := doRequest(t, mux, http.MethodGet, "/audit-events?engagement_id="+e1.ID, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	page := decodeBody[Page[auditEventResponse]](t, rec)
	if len(page.Items) != 1 || page.Items[0].Action != "a" {
		t.Errorf("items = %+v, want just event \"a\"", page.Items)
	}
}

// TestListAuditEventsRouteOmitsInternalOnlyFields confirms client_id, ip and user_agent never
// reach the response body: CLAUDE.md invariant 12 and store.AuditEvent's own doc comment both keep
// those internal-only, and auditEventResponse simply has no field to carry them even by accident.
func TestListAuditEventsRouteOmitsInternalOnlyFields(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	clientID := "client-1"
	if _, err := st.RecordAuditEvent(context.Background(), store.AuditEventInput{
		Surface: store.AuditSurfaceInternal, Action: "z", ClientID: &clientID,
		IP: "203.0.113.1", UserAgent: "curl/8.0",
	}); err != nil {
		t.Fatal(err)
	}

	rec := doRequest(t, mux, http.MethodGet, "/audit-events", &admin, nil)
	body := rec.Body.String()
	for _, leaked := range []string{"client_id", "203.0.113.1", "curl/8.0"} {
		if strings.Contains(body, leaked) {
			t.Errorf("response body contains %q, want it never serialized", leaked)
		}
	}
}

func TestAuditEventsRouteForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodGet, "/audit-events", &pentester, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: the audit trail is admin only", rec.Code)
	}
}

func TestAuditEventsRouteRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/audit-events", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 with no Actor in context", rec.Code)
	}
}
