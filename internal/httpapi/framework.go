package httpapi

import (
	"net/http"

	"github.com/mentesan/peart/internal/store"
)

// RegisterFrameworkRoutes registers the two framework read routes task 8.9's coverage matrix needs:
// which frameworks an engagement has adopted, and one framework's own test cases. Framework
// adoption itself (PUT /engagements/{id}/frameworks) and the catalogue-wide routes (GET
// /frameworks, POST /frameworks/import, GET /frameworks/{id}/export) stay unregistered: no store
// method backs any of them yet, and this is read access for the coverage matrix, not the wider
// catalogue surface api/openapi.yaml also declares.
func RegisterFrameworkRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /engagements/{engagementId}/frameworks", Authenticated(), listEngagementFrameworksHandler(st))
	r.HandleFunc("GET /frameworks/{frameworkId}/test-cases", Authenticated(), listTestCasesHandler(st))
}

// frameworkResponse is api/openapi.yaml's Framework schema.
type frameworkResponse struct {
	ID            string `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Version       string `json:"version"`
	Description   string `json:"description"`
	IsSeed        bool   `json:"is_seed"`
	TestCaseCount int    `json:"test_case_count"`
}

func newFrameworkResponse(f store.Framework) frameworkResponse {
	return frameworkResponse{
		ID: f.ID, Slug: f.Slug, Name: f.Name, Version: f.Version,
		Description: f.Description, IsSeed: f.IsSeed, TestCaseCount: f.TestCaseCount,
	}
}

func listEngagementFrameworksHandler(st *store.Store) http.HandlerFunc {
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

		frameworks, err := st.ListEngagementFrameworks(r.Context(), engagementID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		items := make([]frameworkResponse, len(frameworks))
		for i, f := range frameworks {
			items[i] = newFrameworkResponse(f)
		}
		writeJSON(w, http.StatusOK, items)
	}
}

// testCaseResponse is api/openapi.yaml's TestCase schema.
type testCaseResponse struct {
	ID           string `json:"id"`
	FrameworkID  string `json:"framework_id"`
	CategoryID   string `json:"category_id"`
	CategoryName string `json:"category_name"`
	Code         string `json:"code"`
	Title        string `json:"title"`
	Description  string `json:"description"`
}

func newTestCaseResponse(tc store.TestCase) testCaseResponse {
	return testCaseResponse{
		ID: tc.ID, FrameworkID: tc.FrameworkID, CategoryID: tc.CategoryID, CategoryName: tc.CategoryName,
		Code: tc.Code, Title: tc.Title, Description: tc.Description,
	}
}

// listTestCasesHandler needs no engagement scope: frameworks and their test cases are global to the
// installation (ADR 0003), not engagement-scoped data, matching api/openapi.yaml's own route shape
// (no engagementId in the path). requireRole alone is enough -- any authenticated actor may read the
// installation's own catalogue.
func listTestCasesHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		frameworkID := r.PathValue("frameworkId")

		q := r.URL.Query()
		limit := ParseLimit(q.Get("limit"))
		after, err := DecodeCursor(q.Get("cursor"))
		if err != nil {
			WriteProblem(w, ValidationFailed("invalid cursor", nil))
			return
		}

		cases, err := st.ListTestCases(r.Context(), frameworkID, after, limit+1)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		page := NewPage(cases, limit, func(tc store.TestCase) string { return tc.ID })
		items := make([]testCaseResponse, len(page.Items))
		for i, tc := range page.Items {
			items[i] = newTestCaseResponse(tc)
		}
		writeJSON(w, http.StatusOK, Page[testCaseResponse]{Items: items, NextCursor: page.NextCursor})
	}
}
