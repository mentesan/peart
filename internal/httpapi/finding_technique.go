// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"errors"
	"net/http"

	"github.com/mentesan/peart/internal/store"
)

// RegisterFindingTechniqueRoutes registers the three routes over a finding's own technique links
// (task FINAL-2), in the flat /findings/{findingId} shape every other route that addresses a finding
// by its own id already uses, and Authenticated() like them: linking a technique is part of writing
// up a finding, which is a pentester's work, not an administrator's.
//
// The rules live in internal/store (task FINAL-1) -- what a link does to coverage, what happens to
// the order when one is removed, when a cell reverts. These handlers parse, check the request's own
// fields, call it, and turn its errors into problems.
func RegisterFindingTechniqueRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /findings/{findingId}/techniques", Authenticated(), listFindingTechniquesHandler(st))
	r.HandleFunc("POST /findings/{findingId}/techniques", Authenticated(), linkFindingTechniqueHandler(st))
	r.HandleFunc("DELETE /findings/{findingId}/techniques/{techniqueId}", Authenticated(),
		unlinkFindingTechniqueHandler(st))
}

// findingTechniqueResponse is one link as the API returns it: which technique, under which step, and
// where in the finding's own order. The technique's and the step's own names come along because a
// caller rendering the list would otherwise have to fetch each of them separately to show anything.
type findingTechniqueResponse struct {
	ID                  string `json:"id"`
	TechniqueID         string `json:"technique_id"`
	TechniqueExternalID string `json:"technique_external_id"`
	TechniqueTitle      string `json:"technique_title"`
	MethodologyStepID   string `json:"methodology_step_id"`
	StepTitle           string `json:"step_title"`
	StepPosition        int    `json:"step_position"`
	Position            int    `json:"position"`
}

func newFindingTechniqueResponse(l store.FindingTechnique) findingTechniqueResponse {
	return findingTechniqueResponse{
		ID: l.ID, TechniqueID: l.TechniqueID, TechniqueExternalID: l.TechniqueExternalID,
		TechniqueTitle: l.TechniqueTitle, MethodologyStepID: l.MethodologyStepID,
		StepTitle: l.StepTitle, StepPosition: l.StepPosition, Position: l.Position,
	}
}

func listFindingTechniquesHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		findingID := r.PathValue("findingId")
		if _, err := requireFinding(r.Context(), st, actor, findingID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		links, err := st.ListFindingTechniques(r.Context(), findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		items := make([]findingTechniqueResponse, 0, len(links))
		for _, l := range links {
			items = append(items, newFindingTechniqueResponse(l))
		}
		writeJSON(w, http.StatusOK, items)
	}
}

// linkFindingTechniqueBody is POST .../techniques' own request: which technique, and under which
// step of the engagement's methodology it was run.
type linkFindingTechniqueBody struct {
	TechniqueID       string `json:"technique_id"`
	MethodologyStepID string `json:"methodology_step_id"`
}

func (b linkFindingTechniqueBody) validate() []FieldError {
	var errs []FieldError
	if b.TechniqueID == "" {
		errs = append(errs, FieldError{Field: "technique_id", Code: "required", Message: "technique_id is required"})
	}
	if b.MethodologyStepID == "" {
		errs = append(errs, FieldError{
			Field: "methodology_step_id", Code: "required", Message: "methodology_step_id is required",
		})
	}
	return errs
}

func linkFindingTechniqueHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		findingID := r.PathValue("findingId")
		f, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body linkFindingTechniqueBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		if errs := body.validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		// The pair has to be one the methodology actually has, whatever the interface offered: a link
		// names a coverage cell, and a cell the plan does not contain is a row nobody could explain.
		valid, err := st.EngagementStepHasTechnique(r.Context(), f.EngagementID, body.MethodologyStepID, body.TechniqueID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		if !valid {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{{
				Field: "technique_id", Code: "invalid",
				Message: "the technique is not part of that methodology step in this engagement",
			}}))
			return
		}

		link, err := st.LinkTechnique(r.Context(), findingID, body.TechniqueID, body.MethodologyStepID)
		if errors.Is(err, store.ErrAlreadyLinked) {
			WriteProblem(w, Conflict("this finding already links that technique under that step"))
			return
		}
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		// The stored link carries ids only; the response promises the technique's and step's names
		// too, so it is read back the same way the list route reads it rather than assembled here
		// from a second source that could describe them differently.
		links, err := st.ListFindingTechniques(r.Context(), findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		for _, l := range links {
			if l.ID == link.ID {
				writeJSON(w, http.StatusCreated, newFindingTechniqueResponse(l))
				return
			}
		}
		writeJSON(w, http.StatusCreated, newFindingTechniqueResponse(link))
	}
}

func unlinkFindingTechniqueHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		findingID := r.PathValue("findingId")
		if _, err := requireFinding(r.Context(), st, actor, findingID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		// The step is a required query parameter, not an optional one: the same technique can be
		// linked under two steps, so a technique alone does not name a link.
		methodologyStepID := r.URL.Query().Get("methodology_step_id")
		if methodologyStepID == "" {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{{
				Field: "methodology_step_id", Code: "required", Message: "methodology_step_id is required",
			}}))
			return
		}

		if err := st.UnlinkTechnique(r.Context(), findingID, r.PathValue("techniqueId"), methodologyStepID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
