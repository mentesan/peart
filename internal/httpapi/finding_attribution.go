// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"

	"github.com/mentesan/peart/internal/store"
)

// RegisterFindingAttributionRoutes registers the two reads of the attribution statistic: the
// caller's own under /auth, beside the other routes that answer about whoever is asking, and the
// installation-wide one at the top level, beside /portfolio/dashboard, the other cross-engagement
// aggregate.
//
// Two routes rather than one with a parameter, and that is the point: each declares its
// authorization statically and neither handler decides anything about role. A single route that
// read "whose statistics?" from a query string would put the role decision inside the handler,
// which is the shape the 2026-10-14 pentest found twice.
func RegisterFindingAttributionRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /auth/finding-stats", Authenticated(), ownFindingAttributionHandler(st))
	r.HandleFunc("GET /finding-stats", AdminOnly(), allFindingAttributionHandler(st))
}

// findingAttributionResponse is one account's record as the API returns it.
type findingAttributionResponse struct {
	UserID      string                         `json:"user_id"`
	DisplayName string                         `json:"display_name"`
	IsActive    bool                           `json:"is_active"`
	Counts      []findingAttributionCountEntry `json:"counts"`
}

type findingAttributionCountEntry struct {
	Class    string `json:"class"`
	Severity string `json:"severity"`
	Count    int    `json:"count"`
}

// allFindingAttributionResponse wraps the list rather than returning a bare array, so the shape has
// somewhere to grow without becoming a different response.
type allFindingAttributionResponse struct {
	Accounts []findingAttributionResponse `json:"accounts"`
}

func newFindingAttributionResponse(a store.FindingAttribution) findingAttributionResponse {
	counts := make([]findingAttributionCountEntry, 0, len(a.Counts))
	for _, c := range a.Counts {
		counts = append(counts, findingAttributionCountEntry{
			Class: c.Class, Severity: c.Severity, Count: c.Count,
		})
	}
	return findingAttributionResponse{
		UserID:      a.UserID,
		DisplayName: a.DisplayName,
		IsActive:    a.IsActive,
		Counts:      counts,
	}
}

// ownFindingAttributionHandler answers for the account that is asking, and takes the account id
// from the session's own Actor, never from the request: a route that let the caller name the
// account would be an admin route with a different declaration.
func ownFindingAttributionHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		stats, err := st.FindingAttributionForUser(r.Context(), actor.UserID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newFindingAttributionResponse(stats))
	}
}

// allFindingAttributionHandler answers for every internal account that has a record.
func allFindingAttributionHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}
		all, err := st.FindingAttributionForAllAccounts(r.Context())
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		accounts := make([]findingAttributionResponse, 0, len(all))
		for _, a := range all {
			accounts = append(accounts, newFindingAttributionResponse(a))
		}
		writeJSON(w, http.StatusOK, allFindingAttributionResponse{Accounts: accounts})
	}
}
