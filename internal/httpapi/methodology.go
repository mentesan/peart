// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"errors"
	"net/http"

	"github.com/mentesan/peart/internal/store"
)

// RegisterMethodologyRoutes registers the methodology catalogue's own read routes
// (GET /methodologies, GET /methodologies/{ref}), DELETE /methodologies/{ref} (METHODOLOGY-DELETE),
// plus the engagement-scoped pair that reads and sets which methodology an engagement has adopted
// (GET and PUT /engagements/{engagementId}/methodology). The catalogue routes are Authenticated(),
// not scoped to an engagement, the same "global to the installation" shape RegisterTechniqueRoutes'
// own GET /techniques already has, and the same authorization RegisterLibraryRoutes' own
// POST/PATCH /library/items already use for mutating a shared, cross-engagement catalogue a
// pentester authors day to day -- there is no admin-only create/update/clone route of this
// catalogue's own to mirror instead, store.CreateMethodology/UpdateMethodology/CloneMethodology
// having no HTTP surface yet. The engagement-scoped pair additionally requires requireEngagement,
// the same belonging check RegisterCoverageRoutes' own routes already apply.
func RegisterMethodologyRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /methodologies", Authenticated(), listMethodologiesHandler(st))
	r.HandleFunc("GET /methodologies/{ref}", Authenticated(), getMethodologyHandler(st))
	r.HandleFunc("DELETE /methodologies/{ref}", Authenticated(), deleteMethodologyHandler(st))
	r.HandleFunc("GET /engagements/{engagementId}/methodology", Authenticated(), getEngagementMethodologyHandler(st))
	r.HandleFunc("PUT /engagements/{engagementId}/methodology", Authenticated(), bindEngagementMethodologyHandler(st))
}

// ---------------------------------------------------------------------------------------------
// Response shapes
// ---------------------------------------------------------------------------------------------

// methodologyResponse is api/openapi.yaml's Methodology schema: a methodology's own header, no
// steps -- mirrors store.Methodology field for field. StepCount and TechniqueCount (task
// METHODOLOGIES-SCREEN-2) are ListMethodologies' own live counts, not carried by
// methodologyDetailResponse below, whose own Steps already let a caller derive them directly.
type methodologyResponse struct {
	ID             string `json:"id"`
	Slug           string `json:"slug"`
	Title          string `json:"title"`
	Version        string `json:"version"`
	Origin         string `json:"origin"`
	Edited         bool   `json:"edited"`
	StepCount      int    `json:"step_count"`
	TechniqueCount int    `json:"technique_count"`
}

// newMethodologyResponse converts m into the response shape GET /methodologies returns.
func newMethodologyResponse(m store.Methodology) methodologyResponse {
	return methodologyResponse{
		ID: m.ID, Slug: m.Slug, Title: m.Title, Version: m.Version, Origin: m.Origin, Edited: m.Edited,
		StepCount: m.StepCount, TechniqueCount: m.TechniqueCount,
	}
}

// methodologyListResponse is GET /methodologies' own envelope: every methodology the installation
// has, in the order store.ListMethodologies itself returns them -- never reordered here, the same
// unpaginated shape GET /techniques already uses for its own small catalogue.
type methodologyListResponse struct {
	Items []methodologyResponse `json:"items"`
}

// stepTechniqueResponse is api/openapi.yaml's StepTechnique schema: one technique linked to a
// methodology step, at its own position -- mirrors store.MethodologyStepTechniqueLink field for
// field. The technique's own seven translatable fields are never resolved here; that is
// GET /techniques/{ref}'s own job (HTTP-1).
type stepTechniqueResponse struct {
	TechniqueID string `json:"technique_id"`
	ExternalID  string `json:"external_id"`
	Position    int    `json:"position"`
}

// newStepTechniqueResponse converts l into the response shape a methodology step's own techniques
// list carries.
func newStepTechniqueResponse(l store.MethodologyStepTechniqueLink) stepTechniqueResponse {
	return stepTechniqueResponse{TechniqueID: l.TechniqueID, ExternalID: l.ExternalID, Position: l.Position}
}

// methodologyStepResponse is api/openapi.yaml's MethodologyStep schema: one step of a methodology's
// own detail, with its own technique links, in the order store.GetMethodology already returns them
// -- never reordered here.
type methodologyStepResponse struct {
	ID         string                  `json:"id"`
	Position   int                     `json:"position"`
	Title      string                  `json:"title"`
	Objective  string                  `json:"objective"`
	Origin     string                  `json:"origin"`
	Edited     bool                    `json:"edited"`
	Techniques []stepTechniqueResponse `json:"techniques"`
}

// newMethodologyStepResponse converts st into the response shape a methodology detail's own steps
// list carries.
func newMethodologyStepResponse(st store.MethodologyStep) methodologyStepResponse {
	techniques := make([]stepTechniqueResponse, len(st.Techniques))
	for i, l := range st.Techniques {
		techniques[i] = newStepTechniqueResponse(l)
	}
	return methodologyStepResponse{
		ID: st.ID, Position: st.Position, Title: st.Title, Objective: st.Objective,
		Origin: st.Origin, Edited: st.Edited, Techniques: techniques,
	}
}

// methodologyDetailResponse is api/openapi.yaml's MethodologyDetail schema: the header plus every
// step, in the order store.GetMethodology returns them -- never reordered here. Both
// GET /methodologies/{ref} and GET /engagements/{engagementId}/methodology return this shape, so
// the cockpit's own step -> technique tree builds identically from either call.
type methodologyDetailResponse struct {
	ID      string                    `json:"id"`
	Slug    string                    `json:"slug"`
	Title   string                    `json:"title"`
	Version string                    `json:"version"`
	Origin  string                    `json:"origin"`
	Edited  bool                      `json:"edited"`
	Steps   []methodologyStepResponse `json:"steps"`
}

// newMethodologyDetailResponse converts d into the response shape GET /methodologies/{ref} and
// GET /engagements/{engagementId}/methodology both return.
func newMethodologyDetailResponse(d store.MethodologyDetail) methodologyDetailResponse {
	steps := make([]methodologyStepResponse, len(d.Steps))
	for i, st := range d.Steps {
		steps[i] = newMethodologyStepResponse(st)
	}
	return methodologyDetailResponse{
		ID: d.ID, Slug: d.Slug, Title: d.Title, Version: d.Version, Origin: d.Origin, Edited: d.Edited, Steps: steps,
	}
}

// bindMethodologyBody is PUT /engagements/{engagementId}/methodology's own request body.
type bindMethodologyBody struct {
	MethodologyID string `json:"methodology_id"`
}

// ---------------------------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------------------------

// listMethodologiesHandler serves GET /methodologies: the whole methodology catalogue,
// summarised, in store order.
func listMethodologiesHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		methodologies, err := st.ListMethodologies(r.Context())
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		items := make([]methodologyResponse, len(methodologies))
		for i, m := range methodologies {
			items[i] = newMethodologyResponse(m)
		}
		writeJSON(w, http.StatusOK, methodologyListResponse{Items: items})
	}
}

// getMethodologyHandler serves GET /methodologies/{ref}: one methodology's full detail, ref being
// either its own id or its slug, resolved together by store.GetMethodology. A slug matching more
// than one version becomes a 409 (store.ErrMethodologyAmbiguousRef, mapped in storeErrorProblem)
// naming the id as the way to disambiguate; a ref that resolves to nothing becomes a 404, the same
// store.ErrNotFound mapping every other catalogue lookup in this package already gets.
func getMethodologyHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		detail, err := st.GetMethodology(r.Context(), r.PathValue("ref"))
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newMethodologyDetailResponse(detail))
	}
}

// deleteMethodologyHandler serves DELETE /methodologies/{ref}: removes a user-authored methodology,
// ref being either its own id or its slug, resolved by store.DeleteMethodology the same way
// getMethodologyHandler resolves ref for a read. Refused with a 409 naming the reason when ref does
// not name a "user"-origin methodology (store.ErrMethodologyNotDeletable) or when an engagement has
// adopted it, or one of its steps is still referenced by execution coverage or a finding
// (store.ErrMethodologyInUse) -- both mapped by storeErrorProblem; a ref that resolves to nothing
// is a 404 via store.ErrNotFound, the same mapping every other catalogue lookup already gets.
func deleteMethodologyHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		if err := st.DeleteMethodology(r.Context(), r.PathValue("ref")); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// getEngagementMethodologyHandler serves GET /engagements/{engagementId}/methodology: the
// methodology engagementId has adopted, in full detail -- one call for the cockpit to build its own
// step -> technique tree from, rather than a header it would then have to resolve into detail
// itself. Composes store.GetEngagementMethodology (the header actually bound) with
// store.GetMethodology (that header's own steps and links), since the store has no single method
// that already does both. An engagement with nothing bound is a 404 naming that specifically, not
// the generic "no such resource" storeErrorProblem gives every other not-found: requireEngagement
// has already confirmed the engagement itself exists and is visible to actor by the time
// GetEngagementMethodology's own ErrNotFound can only mean "nothing bound yet."
func getEngagementMethodologyHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		engagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		bound, err := st.GetEngagementMethodology(r.Context(), engagementID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				WriteProblem(w, NotFound("no methodology bound to this engagement"))
				return
			}
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		detail, err := st.GetMethodology(r.Context(), bound.ID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newMethodologyDetailResponse(detail))
	}
}

// bindEngagementMethodologyHandler serves PUT /engagements/{engagementId}/methodology: adopts
// body.MethodologyID as engagementId's own methodology, replacing whatever was bound before
// (store.BindEngagementMethodology's own upsert semantics -- one methodology per engagement), and
// returns the newly bound methodology in the same full-detail shape
// getEngagementMethodologyHandler returns. A missing or unknown methodology_id is refused before
// any store call for the former (ValidationFailed) and via storeErrorProblem's own
// store.ErrNotFound mapping for the latter.
func bindEngagementMethodologyHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		engagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body bindMethodologyBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		if body.MethodologyID == "" {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "methodology_id", Code: "required", Message: "methodology_id is required"},
			}))
			return
		}

		if err := st.BindEngagementMethodology(r.Context(), engagementID, body.MethodologyID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		detail, err := st.GetMethodology(r.Context(), body.MethodologyID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newMethodologyDetailResponse(detail))
	}
}
