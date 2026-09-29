// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"

	"github.com/mentesan/peart/internal/store"
)

// RegisterFindingFromTechniqueRoutes registers the two routes for creating a finding directly from
// a technique the engagement's own adopted methodology names: POST creates it, GET
// .../defaults reads the fields a "new finding" form can pre-fill from the same technique before
// the pentester submits the POST. Both are Authenticated() plus requireEngagement, the same scoping
// RegisterFindingRoutes and RegisterCoverageRoutes already apply to every engagement-scoped route.
func RegisterFindingFromTechniqueRoutes(r *Router, st *store.Store) {
	r.HandleFunc("POST /engagements/{engagementId}/findings/from-technique",
		Authenticated(), createFindingFromTechniqueHandler(st))
	r.HandleFunc("GET /engagements/{engagementId}/findings/from-technique/defaults",
		Authenticated(), findingFromTechniqueDefaultsHandler(st))
}

// findingFromTechniqueBody is POST .../findings/from-technique's own request body: findingBody
// (finding.go), embedded so its JSON fields and its own toInput() are reused unchanged, plus the
// two fields findingBody has no room for -- which methodology step and which technique this
// finding comes from.
type findingFromTechniqueBody struct {
	findingBody
	MethodologyStepID string `json:"methodology_step_id"`
	TechniqueID       string `json:"technique_id"`
}

// createFindingFromTechniqueHandler serves POST .../findings/from-technique: creates a finding
// through store.CreateFindingFromTechnique, which resolves the engagement's own report_locale,
// links the technique as the finding's primary one, sets origin_technique_id and origin_step_id
// as the record of where it was born, and marks the
// (asset, step, technique) row tested_with_finding in execution_coverage, all in one transaction --
// no reason is required for that write, tested_with_finding being one of the two statuses
// requireReasonForStatus never asks one for. The store method returns only the new finding's own
// id; this handler reads it back with the same GetFinding call GET /findings/{findingId} uses
// before building the response, so the 201 body is the same full Finding shape every other create
// route already returns, the two origin ids included.
func createFindingFromTechniqueHandler(st *store.Store) http.HandlerFunc {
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

		var body findingFromTechniqueBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		in := body.toInput()
		// validateFindingInput already flags an empty asset_id; methodology_step_id and
		// technique_id are this route's own two fields, checked here rather than duplicating
		// asset_id's own message a second time.
		errs := validateFindingInput(in)
		if body.MethodologyStepID == "" {
			errs = append(errs, FieldError{
				Field: "methodology_step_id", Code: "required", Message: "methodology_step_id is required",
			})
		}
		if body.TechniqueID == "" {
			errs = append(errs, FieldError{Field: "technique_id", Code: "required", Message: "technique_id is required"})
		}
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		userID := actor.UserID
		findingID, err := st.CreateFindingFromTechnique(
			r.Context(), engagementID, body.AssetID, body.MethodologyStepID, body.TechniqueID, in, &userID,
		)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		f, err := st.GetFinding(r.Context(), engagementID, findingID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		resp, err := newFindingResponse(r.Context(), st, f)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, resp)
	}
}

// findingDefaultsResponse is GET .../findings/from-technique/defaults' own response:
// store.BuildFindingDefaultsFromTechnique's own four populated FindingInput fields, nothing else --
// severity, asset and the rest have no technique-derived default, so this route does not carry
// them at all rather than send them as always-empty.
type findingDefaultsResponse struct {
	Title                string `json:"title"`
	TechnicalDescription string `json:"technical_description"`
	Recommendation       string `json:"recommendation"`
	ReferencesNote       string `json:"references_note"`
}

// newFindingDefaultsResponse converts in into the response shape GET .../defaults returns.
func newFindingDefaultsResponse(in store.FindingInput) findingDefaultsResponse {
	return findingDefaultsResponse{
		Title: in.Title, TechnicalDescription: in.TechnicalDescription,
		Recommendation: in.Recommendation, ReferencesNote: in.ReferencesNote,
	}
}

// findingFromTechniqueDefaultsHandler serves GET .../findings/from-technique/defaults: the fields
// a "new finding" form can pre-fill from technique_ref, resolved in the engagement's own
// report_locale (requireEngagement's own store.Engagement.ReportLocale) so what the pentester sees
// matches what CreateFindingFromTechnique would fill the new finding with if the form were
// submitted unchanged. technique_ref is required, refused with a field-level 422 before the store
// is ever called; a ref that resolves to no technique is a 404, the same store.ErrNotFound mapping
// every other technique lookup in this package already gets.
func findingFromTechniqueDefaultsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		engagementID := r.PathValue("engagementId")
		engagement, err := requireEngagement(r.Context(), st, actor, engagementID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		ref := r.URL.Query().Get("technique_ref")
		if ref == "" {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "technique_ref", Code: "required", Message: "technique_ref is required"},
			}))
			return
		}

		defaults, err := st.BuildFindingDefaultsFromTechnique(r.Context(), ref, engagement.ReportLocale)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newFindingDefaultsResponse(defaults))
	}
}
