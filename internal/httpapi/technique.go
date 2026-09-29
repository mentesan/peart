// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"

	"github.com/mentesan/peart/internal/store"
)

// RegisterTechniqueRoutes registers the technique catalogue's own read routes: GET /techniques
// (the summary list) and GET /techniques/{ref} (full detail, ref being a technique's own id or
// external_id). Both are Authenticated(), not AdminOnly(): like the library
// (RegisterLibraryRoutes), the technique catalogue is a pentester's own work input, not
// installation configuration, and neither route is scoped to an engagement -- it is global to the
// installation, the same "catalogue, not engagement data" shape RegisterFrameworkRoutes' own
// GET /frameworks already has.
func RegisterTechniqueRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /techniques", Authenticated(), listTechniquesHandler(st))
	r.HandleFunc("GET /techniques/{ref}", Authenticated(), getTechniqueHandler(st))
}

// ---------------------------------------------------------------------------------------------
// Response shapes
// ---------------------------------------------------------------------------------------------

// techniqueSummaryResponse is api/openapi.yaml's TechniqueSummary schema: the frozen-spine fields a
// library listing needs, mirroring store.TechniqueSummary field for field.
type techniqueSummaryResponse struct {
	ID         string   `json:"id"`
	ExternalID string   `json:"external_id"`
	Title      string   `json:"title"`
	AppliesTo  []string `json:"applies_to"`
	Keywords   []string `json:"keywords"`
}

// newTechniqueSummaryResponse converts t into the response shape GET /techniques returns.
func newTechniqueSummaryResponse(t store.TechniqueSummary) techniqueSummaryResponse {
	appliesTo := t.AppliesTo
	if appliesTo == nil {
		appliesTo = []string{}
	}
	keywords := t.Keywords
	if keywords == nil {
		keywords = []string{}
	}
	return techniqueSummaryResponse{
		ID: t.ID, ExternalID: t.ExternalID, Title: t.Title, AppliesTo: appliesTo, Keywords: keywords,
	}
}

// techniqueListResponse is GET /techniques' own envelope: every technique the installation has, in
// the order store.ListTechniques itself returns them -- never reordered here. The catalogue is
// small enough (docs/framework-format.md section 2's own "de cem a trezentas entradas" ballpark, and
// technique sets are smaller still) that this list is never paginated, unlike
// GET /engagements/{id}/findings and the other Page[T]-shaped routes.
type techniqueListResponse struct {
	Items []techniqueSummaryResponse `json:"items"`
}

// ---------------------------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------------------------

// listTechniquesHandler serves GET /techniques: the whole technique catalogue, summarised, in
// store order. locale is accepted and passed straight through to store.ListTechniques, which
// itself ignores it for this listing (the frozen spine does not vary by locale) -- this handler
// does not reimplement or second-guess that.
func listTechniquesHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		locale := r.URL.Query().Get("locale")
		techniques, err := st.ListTechniques(r.Context(), locale)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		items := make([]techniqueSummaryResponse, len(techniques))
		for i, t := range techniques {
			items[i] = newTechniqueSummaryResponse(t)
		}
		writeJSON(w, http.StatusOK, techniqueListResponse{Items: items})
	}
}

// getTechniqueHandler serves GET /techniques/{ref}: one technique's full detail, ref being either
// its own id or its external_id, resolved together by store.GetTechnique. The response is
// store.TechniqueDetail itself, whose own JSON tags (including served_locale) are api/openapi.yaml's
// Technique schema -- no separate DTO exists to keep in sync with it. A ref that resolves to
// nothing becomes a 404 through storeErrorProblem, the same mapping store.ErrNotFound gets
// everywhere else in this package.
func getTechniqueHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		locale := r.URL.Query().Get("locale")
		detail, err := st.GetTechnique(r.Context(), r.PathValue("ref"), locale)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, detail)
	}
}
