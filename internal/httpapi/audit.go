// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"

	"github.com/mentesan/peart/internal/store"
)

// RegisterAuditRoutes registers task 9.18's second route: GET /audit-events, api/openapi.yaml's
// read path onto the append-only trail. AdminOnly(): the spec tags this route "admin" and grants it
// to no other role.
func RegisterAuditRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /audit-events", AdminOnly(), listAuditEventsHandler(st))
}

// auditEventResponse is api/openapi.yaml's AuditEvent schema. client_id, ip and user_agent are
// deliberately absent: CLAUDE.md's invariant 12 and store.AuditEvent's own doc comment both treat
// those as internal-only, never serialized to a client.
type auditEventResponse struct {
	ID             string         `json:"id"`
	OccurredAt     string         `json:"occurred_at"`
	Surface        string         `json:"surface"`
	ActorUserID    *string        `json:"actor_user_id"`
	ActorKind      string         `json:"actor_kind"`
	ActorLabel     string         `json:"actor_label"`
	Action         string         `json:"action"`
	SubjectType    string         `json:"subject_type"`
	SubjectID      string         `json:"subject_id"`
	EngagementID   *string        `json:"engagement_id"`
	EngagementCode *string        `json:"engagement_code"`
	Result         string         `json:"result"`
	Detail         map[string]any `json:"detail"`
}

func newAuditEventResponse(e store.AuditEvent) auditEventResponse {
	detail := e.Detail
	if detail == nil {
		detail = map[string]any{}
	}
	return auditEventResponse{
		ID: e.ID, OccurredAt: e.OccurredAt, Surface: string(e.Surface),
		ActorUserID: e.ActorUserID, ActorKind: string(e.ActorKind), ActorLabel: e.ActorLabel,
		Action: e.Action, SubjectType: e.SubjectType, SubjectID: e.SubjectID,
		EngagementID: e.EngagementID, EngagementCode: e.EngagementCode,
		Result: string(e.Result), Detail: detail,
	}
}

func listAuditEventsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		q := r.URL.Query()
		limit := ParseLimit(q.Get("limit"))
		after, err := DecodeCursor(q.Get("cursor"))
		if err != nil {
			WriteProblem(w, ValidationFailed("invalid cursor", nil))
			return
		}

		filter := store.AuditEventFilter{
			EngagementID: q.Get("engagement_id"),
			ActorUserID:  q.Get("actor_user_id"),
			Action:       q.Get("action"),
			Since:        q.Get("since"),
		}
		events, err := st.ListAuditEvents(r.Context(), filter, after, limit+1)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		page := NewPage(events, limit, func(e store.AuditEvent) string { return e.ID })
		items := make([]auditEventResponse, len(page.Items))
		for i, e := range page.Items {
			items[i] = newAuditEventResponse(e)
		}
		writeJSON(w, http.StatusOK, Page[auditEventResponse]{Items: items, NextCursor: page.NextCursor})
	}
}
