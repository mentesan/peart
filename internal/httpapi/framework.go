package httpapi

import (
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"sort"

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
//
// catalogFS is catalogs.FS in production (cmd/peart/serve.go), injected rather than imported
// directly the same way web.FS and locales.FS are threaded into internal/httpapi.RegisterWebUIRoutes
// elsewhere: this package stays decoupled from any one embedded-asset package, and a test can
// substitute a small fstest.MapFS instead of parsing the real, multi-hundred-test-case shipped
// catalogues on every run. GET/POST /frameworks/bundled (task 12.2) are what let an administrator
// import one of the catalogues catalogs/ ships without needing shell access to read the file some
// other way -- the Dockerfile's own final stage never copies that source directory into the image,
// so a real installation has no other path to it at all.
func RegisterFrameworkRoutes(r *Router, st *store.Store, catalogFS fs.FS) {
	r.HandleFunc("GET /engagements/{engagementId}/frameworks", Authenticated(), listEngagementFrameworksHandler(st))
	r.HandleFunc("PUT /engagements/{engagementId}/frameworks", AdminOnly(), replaceEngagementFrameworksHandler(st))
	r.HandleFunc("GET /frameworks", Authenticated(), listFrameworksHandler(st))
	r.HandleFunc("POST /frameworks/import", AdminOnly(), importFrameworkHandler(st))
	r.HandleFunc("GET /frameworks/bundled", AdminOnly(), listBundledCataloguesHandler(catalogFS))
	r.HandleFunc("POST /frameworks/bundled", AdminOnly(), importBundledCatalogueHandler(st, catalogFS))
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

// bundledCatalogueResponse describes one catalogue file catalogFS carries, parsed but not yet
// imported: enough for methodologies.html to show what it is and let an administrator decide
// whether to import it, and enough to name which one a follow-up POST /frameworks/bundled means.
type bundledCatalogueResponse struct {
	Family      string `json:"family"`
	Version     string `json:"version"`
	Locale      string `json:"locale"`
	Name        string `json:"name"`
	Description string `json:"description"`
	License     string `json:"license"`
	Attribution string `json:"attribution"`
}

// readBundledCatalogues parses every *.yaml file catalogFS carries with framework.Import -- the
// same parser and validation POST /frameworks/import runs a caller-supplied upload through, so a
// file catalogFS ships that somehow failed its own importer would be caught here too, not silently
// served as an option nobody could actually import. Sorted by family then version then locale, so
// the list an administrator sees never depends on directory iteration order, which
// fs.WalkDir/fs.ReadDir make no promise about across platforms.
func readBundledCatalogues(catalogFS fs.FS) ([]bundledCatalogueResponse, error) {
	entries, err := fs.ReadDir(catalogFS, ".")
	if err != nil {
		return nil, err
	}
	var out []bundledCatalogueResponse
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := fs.ReadFile(catalogFS, entry.Name())
		if err != nil {
			return nil, err
		}
		cat, err := framework.Import(data)
		if err != nil {
			return nil, err
		}
		out = append(out, bundledCatalogueResponse{
			Family: cat.Family, Version: cat.Version, Locale: cat.Locale, Name: cat.Name,
			Description: cat.Description, License: cat.Source.License, Attribution: cat.Source.Attribution,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Family != out[j].Family {
			return out[i].Family < out[j].Family
		}
		if out[i].Version != out[j].Version {
			return out[i].Version < out[j].Version
		}
		return out[i].Locale < out[j].Locale
	})
	return out, nil
}

// listBundledCataloguesHandler lists every catalogue catalogFS carries -- docs/framework-format.md
// section 8's own catalogs/ directory, embedded into the binary (catalogs.FS) rather than read from
// a source checkout that only exists on a contributor's own machine, never inside the container
// image this ships in.
func listBundledCataloguesHandler(catalogFS fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}
		items, err := readBundledCatalogues(catalogFS)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, items)
	}
}

// importBundledCatalogueBody names which of catalogFS's own files to import: family, version and
// locale together are a catalogue's identity (docs/framework-format.md section 2), the same triple
// idx_framework_identity enforces uniqueness on.
type importBundledCatalogueBody struct {
	Family  string `json:"family"`
	Version string `json:"version"`
	Locale  string `json:"locale"`
}

// importBundledCatalogueHandler imports the catalogFS file matching body's own family, version and
// locale, exactly the way cmd/peart seed's own -catalog flag already imports the seed catalogue for
// a demo installation -- isSeed true both times, since this is "a catalogue shipped with the
// installation" (CreateFramework's own doc comment) either way, never a caller-supplied upload.
// Every other validation (identity conflict, structural limits) is framework.Import's and
// CreateFramework's own, unchanged from POST /frameworks/import.
func importBundledCatalogueHandler(st *store.Store, catalogFS fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body importBundledCatalogueBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		entries, err := fs.ReadDir(catalogFS, ".")
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			data, err := fs.ReadFile(catalogFS, entry.Name())
			if err != nil {
				WriteProblem(w, InternalError(r.Context(), err))
				return
			}
			cat, err := framework.Import(data)
			if err != nil {
				WriteProblem(w, InternalError(r.Context(), err))
				return
			}
			if cat.Family != body.Family || cat.Version != body.Version || cat.Locale != body.Locale {
				continue
			}

			fw, err := st.CreateFramework(r.Context(), cat, true)
			if err != nil {
				WriteProblem(w, storeErrorProblem(r.Context(), err))
				return
			}
			writeJSON(w, http.StatusCreated, newFrameworkResponse(fw))
			return
		}
		WriteProblem(w, ValidationFailed("validation failed", []FieldError{
			{Field: "family", Code: "not_found", Message: "no bundled catalogue matches this family, version and locale"},
		}))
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
