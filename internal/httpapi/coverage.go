package httpapi

import (
	"errors"
	"net/http"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// RegisterCoverageRoutes registers task 5.9's two routes: list coverage rows and apply a status to
// a whole category in one bulk action. Authenticated() for both roles, gated by requireEngagement:
// docs/prd.md lists "cobertura" directly among what a pentester may do in an engagement it is
// linked to, the same grant finding, publish and retest routes already rely on.
//
// PATCH /coverage/{coverageId} (set a single row) is in api/openapi.yaml but out of this task's
// scope, which names only listing and the bulk action; store.SetCoverage already exists to back it
// whenever that route is built.
func RegisterCoverageRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /engagements/{engagementId}/coverage", Authenticated(), listCoverageHandler(st))
	r.HandleFunc("POST /engagements/{engagementId}/coverage/bulk", Authenticated(), bulkSetCoverageHandler(st))
}

// coverageResponse is api/openapi.yaml's Coverage schema.
type coverageResponse struct {
	ID           string `json:"id"`
	AssetID      string `json:"asset_id"`
	TestCaseID   string `json:"test_case_id"`
	TestCaseCode string `json:"test_case_code"`
	CategoryID   string `json:"category_id"`
	Status       string `json:"status"`
	Reason       string `json:"reason"`
	Origin       string `json:"origin"`
	UpdatedAt    string `json:"updated_at"`
}

func newCoverageResponse(c store.Coverage) coverageResponse {
	return coverageResponse{
		ID: c.ID, AssetID: c.AssetID, TestCaseID: c.TestCaseID, TestCaseCode: c.TestCaseCode,
		CategoryID: c.CategoryID, Status: string(c.Status), Reason: c.Reason,
		Origin: string(c.Origin), UpdatedAt: c.UpdatedAt,
	}
}

func listCoverageHandler(st *store.Store) http.HandlerFunc {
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

		q := r.URL.Query()
		limit := ParseLimit(q.Get("limit"))
		after, err := DecodeCursor(q.Get("cursor"))
		if err != nil {
			WriteProblem(w, ValidationFailed("invalid cursor", nil))
			return
		}

		var errs []FieldError
		filter := store.CoverageFilter{AssetID: q.Get("asset_id"), FrameworkID: q.Get("framework_id")}
		if raw := q.Get("status"); raw != "" {
			status, err := domain.ParseCoverageStatus(raw)
			if err != nil {
				errs = append(errs, FieldError{Field: "status", Code: "invalid", Message: "status is not a recognized value"})
			}
			filter.Status = status
		}
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		coverage, err := st.ListCoverage(r.Context(), engagementID, filter, after, limit+1)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		page := NewPage(coverage, limit, func(c store.Coverage) string { return c.ID })
		items := make([]coverageResponse, len(page.Items))
		for i, c := range page.Items {
			items[i] = newCoverageResponse(c)
		}
		writeJSON(w, http.StatusOK, Page[coverageResponse]{Items: items, NextCursor: page.NextCursor})
	}
}

// bulkCoverageBody is POST .../coverage/bulk's request body.
type bulkCoverageBody struct {
	AssetID    string `json:"asset_id"`
	CategoryID string `json:"category_id"`
	Status     string `json:"status"`
	Reason     string `json:"reason"`
}

func (b bulkCoverageBody) validate() []FieldError {
	var errs []FieldError
	if b.AssetID == "" {
		errs = append(errs, FieldError{Field: "asset_id", Code: "required", Message: "asset_id is required"})
	}
	if b.CategoryID == "" {
		errs = append(errs, FieldError{Field: "category_id", Code: "required", Message: "category_id is required"})
	}
	if b.Status == "" {
		errs = append(errs, FieldError{Field: "status", Code: "required", Message: "status is required"})
	} else if _, err := domain.ParseCoverageStatus(b.Status); err != nil {
		errs = append(errs, FieldError{Field: "status", Code: "invalid", Message: "status is not a recognized value"})
	}
	return errs
}

// bulkCoverageResponse is what the bulk action reports back: written and preserved_manual, per
// this task's own instruction -- without both counts the interface has no way to tell the user why
// some rows in the category didn't change (they already carried a deliberate, individual answer).
type bulkCoverageResponse struct {
	Written         int `json:"written"`
	PreservedManual int `json:"preserved_manual"`
}

// newBulkCoverageResponse maps store.BulkCoverageResult's two counts onto the response, named and
// separated from bulkSetCoverageHandler specifically so the mapping itself -- which count goes to
// which JSON field -- is unit-testable without a database, the same way newCoverageResponse is.
func newBulkCoverageResponse(result store.BulkCoverageResult) bulkCoverageResponse {
	return bulkCoverageResponse{Written: result.Written, PreservedManual: result.Preserved}
}

func bulkSetCoverageHandler(st *store.Store) http.HandlerFunc {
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

		var body bulkCoverageBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		if errs := body.validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		userID := actor.UserID
		result, err := st.BulkSetCoverage(r.Context(), engagementID, body.AssetID, body.CategoryID, store.CoverageInput{
			Status: domain.CoverageStatus(body.Status), Reason: body.Reason,
		}, &userID)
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

		writeJSON(w, http.StatusOK, newBulkCoverageResponse(result))
	}
}
