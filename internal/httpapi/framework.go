package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/mentesan/peart/internal/framework"
	"github.com/mentesan/peart/internal/store"
)

// RegisterFrameworkRoutes registers every framework route api/openapi.yaml declares. Reads (the
// installation's own catalogue, an engagement's adopted subset, one framework's test cases, one
// framework exported back to a file) are Authenticated(): frameworks are global to the
// installation, ADR 0003, and any authenticated actor may read them. Adopting a set for an
// engagement and importing a new catalogue are AdminOnly(), matching api/openapi.yaml's own
// description on POST /frameworks/import ("Requires the admin role") and PUT
// /engagements/{id}/members' identical stance on replacing an engagement's own installation-wide
// assignment list.
func RegisterFrameworkRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /engagements/{engagementId}/frameworks", Authenticated(), listEngagementFrameworksHandler(st))
	r.HandleFunc("PUT /engagements/{engagementId}/frameworks", AdminOnly(), replaceEngagementFrameworksHandler(st))
	r.HandleFunc("GET /frameworks", Authenticated(), listFrameworksHandler(st))
	r.HandleFunc("POST /frameworks/import", AdminOnly(), importFrameworkHandler(st))
	r.HandleFunc("GET /frameworks/{frameworkId}/export", Authenticated(), exportFrameworkHandler(st))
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

func replaceEngagementFrameworksHandler(st *store.Store) http.HandlerFunc {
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

		var body struct {
			FrameworkIDs []string `json:"framework_ids"`
		}
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		frameworks, err := st.SetEngagementFrameworks(r.Context(), engagementID, body.FrameworkIDs)
		if err != nil {
			if errors.Is(err, store.ErrUnknownFramework) {
				WriteProblem(w, ValidationFailed("validation failed", []FieldError{
					{Field: "framework_ids", Code: "invalid", Message: "one or more framework_ids do not name a known framework"},
				}))
				return
			}
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		items := make([]frameworkResponse, len(frameworks))
		for i, f := range frameworks {
			items[i] = newFrameworkResponse(f)
		}
		writeJSON(w, http.StatusOK, items)
	}
}

func listFrameworksHandler(st *store.Store) http.HandlerFunc {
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

		frameworks, err := st.ListFrameworks(r.Context(), after, limit+1)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		page := NewPage(frameworks, limit, func(f store.Framework) string { return f.ID })
		items := make([]frameworkResponse, len(page.Items))
		for i, f := range page.Items {
			items[i] = newFrameworkResponse(f)
		}
		writeJSON(w, http.StatusOK, Page[frameworkResponse]{Items: items, NextCursor: page.NextCursor})
	}
}

// importFrameworkHandler accepts a catalogue file's raw bytes, whether the request declared
// application/yaml or application/json (framework.Import parses both: JSON is valid YAML), bounded
// by http.MaxBytesReader before ever reading the body, docs/security.md section 5 step 1's "limite
// de tamanho aplicado antes de ler o corpo" applied the same way createEvidenceHandler already does
// for an upload. Every error framework.Import returns is a validation problem, never an internal
// one -- its own doc comment: "it touches no database and makes no network call" -- so any non-nil
// error here becomes a 422, its message safe to return since it describes the submitted file's own
// content, never a server path or version.
func importFrameworkHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, framework.MaxCatalogueBytes+1)
		data, err := io.ReadAll(r.Body)
		if err != nil {
			WriteProblem(w, ValidationFailed("request body too large or unreadable", nil))
			return
		}

		cat, err := framework.Import(data)
		if err != nil {
			WriteProblem(w, ValidationFailed(err.Error(), nil))
			return
		}

		fw, err := st.CreateFramework(r.Context(), cat, false)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, newFrameworkResponse(fw))
	}
}

// exportFrameworkHandler serves the framework identified by frameworkId back as a catalogue file,
// docs/framework-format.md section 5's own closing promise made reachable by HTTP. X-Content-Type-Options
// and Content-Disposition match the same download hygiene getEvidenceContentHandler already applies
// to any file this API serves, even though a framework export is server-generated content, not an
// untrusted upload.
func exportFrameworkHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		frameworkID := r.PathValue("frameworkId")
		fw, err := st.GetFramework(r.Context(), frameworkID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		data, err := st.ExportFramework(r.Context(), frameworkID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		h := w.Header()
		h.Set("Content-Type", "application/yaml")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fw.Slug + ".yaml"}))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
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
