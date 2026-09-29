// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"errors"
	"net/http"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// RegisterExecutionCoverageRoutes registers the execution plane's own coverage and rollup routes:
// GET and PUT /engagements/{engagementId}/execution-coverage (one row per (asset, methodology step,
// technique)) and GET /engagements/{engagementId}/execution-rollup (finding counts by step and by
// technique). Named distinctly from /coverage on purpose -- this is the execution plane's own
// sibling table, not the checklist one. All three are Authenticated() plus requireEngagement, the
// same belonging check RegisterCoverageRoutes' own routes already apply.
func RegisterExecutionCoverageRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /engagements/{engagementId}/execution-coverage", Authenticated(), listExecutionCoverageHandler(st))
	r.HandleFunc("PUT /engagements/{engagementId}/execution-coverage", Authenticated(), setExecutionCoverageHandler(st))
	r.HandleFunc("GET /engagements/{engagementId}/execution-rollup", Authenticated(), executionRollupHandler(st))
}

// ---------------------------------------------------------------------------------------------
// Response shapes
// ---------------------------------------------------------------------------------------------

// executionCoverageResponse is api/openapi.yaml's ExecutionCoverage schema: one row of the
// execution plane's own coverage table -- mirrors store.ExecutionCoverage field for field.
type executionCoverageResponse struct {
	ID                string  `json:"id"`
	AssetID           string  `json:"asset_id"`
	MethodologyStepID string  `json:"methodology_step_id"`
	TechniqueID       string  `json:"technique_id"`
	Status            string  `json:"status"`
	Reason            string  `json:"reason"`
	Origin            string  `json:"origin"`
	UpdatedBy         *string `json:"updated_by"`
	UpdatedAt         string  `json:"updated_at"`
}

// newExecutionCoverageResponse converts ec into the response shape both execution-coverage routes
// return.
func newExecutionCoverageResponse(ec store.ExecutionCoverage) executionCoverageResponse {
	return executionCoverageResponse{
		ID: ec.ID, AssetID: ec.AssetID, MethodologyStepID: ec.MethodologyStepID, TechniqueID: ec.TechniqueID,
		Status: string(ec.Status), Reason: ec.Reason, Origin: ec.Origin, UpdatedBy: ec.UpdatedBy, UpdatedAt: ec.UpdatedAt,
	}
}

// executionCoverageListResponse is GET .../execution-coverage's own envelope: every row
// store.GetExecutionCoverage returns for the requested asset, in its own execution order -- never
// reordered here. This is a thin read of what has already been written, not a full grid: a
// (step, technique) pair with no row yet is simply absent, and the caller merges against the
// adopted methodology's own full grid to render "not tested" for the rest.
type executionCoverageListResponse struct {
	Items []executionCoverageResponse `json:"items"`
}

// setExecutionCoverageBody is PUT .../execution-coverage's own request body: the natural key
// (asset, methodology step, technique) plus the status and reason to write.
type setExecutionCoverageBody struct {
	AssetID           string `json:"asset_id"`
	MethodologyStepID string `json:"methodology_step_id"`
	TechniqueID       string `json:"technique_id"`
	Status            string `json:"status"`
	Reason            string `json:"reason"`
}

func (b setExecutionCoverageBody) validate() []FieldError {
	var errs []FieldError
	if b.AssetID == "" {
		errs = append(errs, FieldError{Field: "asset_id", Code: "required", Message: "asset_id is required"})
	}
	if b.MethodologyStepID == "" {
		errs = append(errs, FieldError{
			Field: "methodology_step_id", Code: "required", Message: "methodology_step_id is required",
		})
	}
	if b.TechniqueID == "" {
		errs = append(errs, FieldError{Field: "technique_id", Code: "required", Message: "technique_id is required"})
	}
	if b.Status == "" {
		errs = append(errs, FieldError{Field: "status", Code: "required", Message: "status is required"})
	} else if _, err := domain.ParseCoverageStatus(b.Status); err != nil {
		errs = append(errs, FieldError{Field: "status", Code: "invalid", Message: "status is not a recognized value"})
	}
	return errs
}

// rollupEntry is api/openapi.yaml's ExecutionRollupEntry schema: one entry of an execution
// rollup's own by_step or by_technique map -- mirrors store.ExecutionRollup field for field.
// BySeverity carries only the severities the store itself returned; a severity absent from the map
// means zero, never a synthesized zero entry.
type rollupEntry struct {
	Total      int            `json:"total"`
	BySeverity map[string]int `json:"by_severity"`
}

// newRollupEntry converts r into the response shape one entry of an execution rollup's own maps
// carries.
func newRollupEntry(r store.ExecutionRollup) rollupEntry {
	bySeverity := make(map[string]int, len(r.BySeverity))
	for severity, n := range r.BySeverity {
		bySeverity[string(severity)] = n
	}
	return rollupEntry{Total: r.Total, BySeverity: bySeverity}
}

// executionRollupResponse is api/openapi.yaml's ExecutionRollup schema: engagementId's own finding
// counts, keyed by methodology step id and by technique id -- store.ExecutionFindingRollup's own
// two maps, unchanged.
type executionRollupResponse struct {
	ByStep      map[string]rollupEntry `json:"by_step"`
	ByTechnique map[string]rollupEntry `json:"by_technique"`
}

// ---------------------------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------------------------

// listExecutionCoverageHandler serves GET /engagements/{engagementId}/execution-coverage:
// engagementId's own execution-coverage rows for one asset, in the store's own execution order
// (methodology step position, then step, then technique). asset_id is required -- store.
// GetExecutionCoverage's own signature has no "every asset" mode the way the rollup does -- and its
// absence is refused before the store is ever called.
func listExecutionCoverageHandler(st *store.Store) http.HandlerFunc {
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

		assetID := r.URL.Query().Get("asset_id")
		if assetID == "" {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "asset_id", Code: "required", Message: "asset_id is required"},
			}))
			return
		}

		rows, err := st.GetExecutionCoverage(r.Context(), engagementID, assetID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		items := make([]executionCoverageResponse, len(rows))
		for i, row := range rows {
			items[i] = newExecutionCoverageResponse(row)
		}
		writeJSON(w, http.StatusOK, executionCoverageListResponse{Items: items})
	}
}

// setExecutionCoverageHandler serves PUT /engagements/{engagementId}/execution-coverage: upserts
// one row by its own natural key (asset, methodology step, technique) through
// store.SetExecutionCoverage, the same reason-required rule (status not_tested or not_applicable
// needs a non-empty reason) setCoverageRowHandler already applies for the checklist plane, mapped
// to the identical field-level 422.
func setExecutionCoverageHandler(st *store.Store) http.HandlerFunc {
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

		var body setExecutionCoverageBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		if errs := body.validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		userID := actor.UserID
		result, err := st.SetExecutionCoverage(
			r.Context(), engagementID, body.AssetID, body.MethodologyStepID, body.TechniqueID,
			store.ExecutionCoverageInput{Status: domain.CoverageStatus(body.Status), Reason: body.Reason}, &userID,
		)
		if err != nil {
			if errors.Is(err, store.ErrCoverageReasonRequired) {
				WriteProblem(w, ValidationFailed("validation failed", []FieldError{
					{Field: "reason", Code: "required", Message: "reason is required when status is not_tested or not_applicable"},
				}))
				return
			}
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		writeJSON(w, http.StatusOK, newExecutionCoverageResponse(result))
	}
}

// executionRollupHandler serves GET /engagements/{engagementId}/execution-rollup: finding counts
// by methodology step and by technique, for one asset (asset_id given) or every asset of the
// engagement (asset_id absent) -- store.ExecutionFindingRollup's own "empty means all" convention,
// passed straight through.
func executionRollupHandler(st *store.Store) http.HandlerFunc {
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

		assetID := r.URL.Query().Get("asset_id")
		byStep, byTechnique, err := st.ExecutionFindingRollup(r.Context(), engagementID, assetID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		resp := executionRollupResponse{
			ByStep:      make(map[string]rollupEntry, len(byStep)),
			ByTechnique: make(map[string]rollupEntry, len(byTechnique)),
		}
		for id, entry := range byStep {
			resp.ByStep[id] = newRollupEntry(entry)
		}
		for id, entry := range byTechnique {
			resp.ByTechnique[id] = newRollupEntry(entry)
		}
		writeJSON(w, http.StatusOK, resp)
	}
}
