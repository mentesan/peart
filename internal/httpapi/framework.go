// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"sort"
	"sync"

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
//
// PATCH /frameworks/{id} and POST /frameworks/{id}/derive (task 14.7) are AdminOnly() too, the same
// stance as import: store.UpdateFramework and store.DeriveFramework existed, tested, since before
// this task, with no route ever reaching either.
//
// POST /frameworks/{id}/categories, POST /frameworks/{id}/test-cases and PATCH /test-cases/{id}
// (task 15.7) are AdminOnly() for the same reason: docs/framework-format.md section 4's
// "customização é derivação" names deriving a copy as the only path to editable content, and every
// write that content actually gets -- store.CreateCategory, store.CreateTestCase,
// store.UpdateTestCase -- refuses the moment its own framework is adopted, the same guard
// UpdateFramework already applies to name and description.
func RegisterFrameworkRoutes(r *Router, st *store.Store, catalogFS fs.FS) {
	r.HandleFunc("GET /engagements/{engagementId}/frameworks", Authenticated(), listEngagementFrameworksHandler(st))
	r.HandleFunc("PUT /engagements/{engagementId}/frameworks", AdminOnly(), replaceEngagementFrameworksHandler(st))
	r.HandleFunc("GET /frameworks", Authenticated(), listFrameworksHandler(st))
	r.HandleFunc("POST /frameworks/import", AdminOnly(), importFrameworkHandler(st))
	bundled := newBundledCatalogues(catalogFS)
	r.HandleFunc("GET /frameworks/bundled", AdminOnly(), listBundledCataloguesHandler(bundled))
	r.HandleFunc("POST /frameworks/bundled", AdminOnly(), importBundledCatalogueHandler(st, bundled))
	r.HandleFunc("GET /frameworks/{frameworkId}/export", Authenticated(), exportFrameworkHandler(st))
	r.HandleFunc("GET /frameworks/{frameworkId}/test-cases", Authenticated(), listTestCasesHandler(st))
	r.HandleFunc("PATCH /frameworks/{frameworkId}", AdminOnly(), updateFrameworkHandler(st))
	r.HandleFunc("DELETE /frameworks/{frameworkId}", AdminOnly(), deleteFrameworkHandler(st))
	r.HandleFunc("POST /frameworks/{frameworkId}/derive", AdminOnly(), deriveFrameworkHandler(st))
	r.HandleFunc("POST /frameworks/{frameworkId}/categories", AdminOnly(), createCategoryHandler(st))
	r.HandleFunc("POST /frameworks/{frameworkId}/test-cases", AdminOnly(), createTestCaseHandler(st))
	r.HandleFunc("PATCH /test-cases/{testCaseId}", AdminOnly(), updateTestCaseHandler(st))
	r.HandleFunc("PATCH /categories/{categoryId}", AdminOnly(), updateCategoryHandler(st))
	r.HandleFunc("DELETE /categories/{categoryId}", AdminOnly(), deleteCategoryHandler(st))
}

// frameworkResponse is api/openapi.yaml's Framework schema.
type frameworkResponse struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Family      string `json:"family"`
	Locale      string `json:"locale"`
	IsSeed      bool   `json:"is_seed"`
	// IsActive mirrors store.Framework.IsActive (task FRAMEWORKS-RESTYLE-1): the schema has always
	// had this column, written true on create; nothing else writes it today, but the interface's own
	// provenance badges read it here alongside IsSeed/IsAdopted rather than assuming it is always
	// true.
	IsActive      bool    `json:"is_active"`
	TestCaseCount int     `json:"test_case_count"`
	DerivedFromID *string `json:"derived_from_id"`
	// SourceURL mirrors store.Framework.SourceURL (task FRAMEWORKS-RESTYLE-1): the same
	// never-selected-back gap IsActive above closed, now closed for the catalogue's own optional
	// source.url too, the detail drawer's own metadata being the first reader of either.
	SourceURL *string `json:"source_url"`
	// IsAdopted mirrors store.IsFrameworkAdopted: docs/framework-format.md section 4's freeze rule
	// is derived from engagement_framework, not a column on this row, so the interface needs it
	// spelled out here to know whether PATCH /frameworks/{id} (task 14.7) will succeed without
	// trying it first.
	IsAdopted bool `json:"is_adopted"`
}

// newFrameworkResponse builds frameworkResponse for f. isAdopted is threaded in by the caller
// rather than queried here: most callers already know the answer for free (a framework this
// request itself just created or derived is never adopted yet; one listEngagementFrameworksHandler
// returns is adopted by definition, being on that very list), and the one that does not --
// listFrameworksHandler's own installation-wide catalogue -- is the only place worth the extra
// query, once per row, over a catalogue small enough (an installation's own methodology roster, not
// per-engagement data) that this is not the N+1 it would be over a larger table.
func newFrameworkResponse(f store.Framework, isAdopted bool) frameworkResponse {
	return frameworkResponse{
		ID: f.ID, Slug: f.Slug, Name: f.Name, Version: f.Version, Description: f.Description,
		Family: f.Family, Locale: f.Locale, IsSeed: f.IsSeed, IsActive: f.IsActive, TestCaseCount: f.TestCaseCount,
		DerivedFromID: f.DerivedFromID, SourceURL: f.SourceURL, IsAdopted: isAdopted,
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
			// Adopted by definition: this is the set engagementID itself adopted.
			items[i] = newFrameworkResponse(f, true)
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
			WriteProblem(w, invalidBodyProblem(err))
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
			// Adopted by definition: SetEngagementFrameworks just made this the adopted set.
			items[i] = newFrameworkResponse(f, true)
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
			adopted, err := st.IsFrameworkAdopted(r.Context(), f.ID)
			if err != nil {
				WriteProblem(w, InternalError(r.Context(), err))
				return
			}
			items[i] = newFrameworkResponse(f, adopted)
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
		// A framework this request itself just created is never adopted yet.
		writeJSON(w, http.StatusCreated, newFrameworkResponse(fw, false))
	}
}

// bundledCatalogueResponse describes one catalogue file catalogFS carries, parsed but not yet
// imported: enough for frameworks.html (web/methodologies.html before task FRAMEWORKS-RENAME) to
// show what it is and let an administrator decide whether to import it, and enough to name which
// one a follow-up POST /frameworks/bundled means.
type bundledCatalogueResponse struct {
	Family      string `json:"family"`
	Version     string `json:"version"`
	Locale      string `json:"locale"`
	Name        string `json:"name"`
	Description string `json:"description"`
	License     string `json:"license"`
	Attribution string `json:"attribution"`
}

// bundledCatalogues is the parsed catalogue set catalogFS carries, read and parsed once and then
// served to both bundled-catalogue routes. Four files and 179285 bytes of YAML went through the full
// importer on every request to either of them, which is repeated work over input that cannot change:
// catalogFS is an embed.FS in production (catalogs.FS), so its bytes are fixed for the life of the
// process, and the product decision of 30/11 is that a catalogue is curated and added with care and
// never read from disk at run time. There is no invalidation story to write, which is the whole
// reason this is small.
//
// If that premise ever stops holding -- a catalogue arriving from disk, a mounted volume or a
// database -- this is the first place to revisit, because nothing here will notice the bytes
// changing. The revalidation that ran on every request also stops running on every request, and that
// costs nothing only while the input is immutable.
//
// Scoped to one call of RegisterFrameworkRoutes and deliberately not to the package. The FS is a
// parameter and tests inject their own (newTestMuxWithCatalogues): a package-level value would work
// today, because every test mux happens to pass the same fstest.MapFS, and would start handing the
// first FS's catalogues to a second mux the day one of them wanted a broken catalogue to exercise
// the 500. TestBundledCataloguesAreScopedToOneRegistration is what holds that down.
type bundledCatalogues struct {
	load func() ([]*framework.Catalogue, error)
}

// newBundledCatalogues reads nothing yet: the first request to either bundled route is what touches
// catalogFS, so registering routes stays free and a process that never serves them never parses a
// byte. The error is memoised with the value, which is sync.OnceValues's own behaviour and the
// behaviour this route wants: a catalogue the installation ships that does not parse is a permanent
// fact about that binary, so it answers 500 on every request and not only on the first.
func newBundledCatalogues(catalogFS fs.FS) *bundledCatalogues {
	return &bundledCatalogues{
		load: sync.OnceValues(func() ([]*framework.Catalogue, error) {
			return parseBundledCatalogues(catalogFS)
		}),
	}
}

// parseBundledCatalogues parses every file catalogFS carries with framework.Import -- the same
// parser and validation POST /frameworks/import runs a caller-supplied upload through, so a file
// catalogFS ships that somehow failed its own importer is caught here too, not silently served as an
// option nobody could actually import. Sorted by family then version then locale, so the list an
// administrator sees never depends on directory iteration order, which fs.WalkDir/fs.ReadDir make no
// promise about across platforms; sorting the parsed set rather than the response list is what lets
// the POST select from the same order the GET presents.
func parseBundledCatalogues(catalogFS fs.FS) ([]*framework.Catalogue, error) {
	entries, err := fs.ReadDir(catalogFS, ".")
	if err != nil {
		return nil, err
	}
	var out []*framework.Catalogue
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
		out = append(out, cat)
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

// list derives the response GET /frameworks/bundled serves. Built with append onto a nil slice
// rather than a preallocated one so an empty FS still marshals as null, exactly as it did before the
// catalogues were memoised: the wire shape is not what this change is about.
func (b *bundledCatalogues) list() ([]bundledCatalogueResponse, error) {
	cats, err := b.load()
	if err != nil {
		return nil, err
	}
	var out []bundledCatalogueResponse
	for _, cat := range cats {
		out = append(out, bundledCatalogueResponse{
			Family: cat.Family, Version: cat.Version, Locale: cat.Locale, Name: cat.Name,
			Description: cat.Description, License: cat.Source.License, Attribution: cat.Source.Attribution,
		})
	}
	return out, nil
}

// find returns the catalogue carrying this identity, and says whether there was one, so that "no
// such catalogue" stays a 422 and a load failure stays a 500.
//
// The catalogue comes back as a copy of the memoised struct, because the memoised value now outlives
// the request reading it and store.insertFramework takes the address of one of its fields into the
// Framework it returns (&cat.Source.URL, internal/store/framework.go). Copying the struct moves that
// alias onto this request's own copy, so nothing a handler is handed can ever point into the value
// every later request will read. Categories is a shared slice, read only: the write paths below take
// values out of it and never addresses into it, and code that one day does has to copy deeper than
// this.
func (b *bundledCatalogues) find(family, version, locale string) (*framework.Catalogue, bool, error) {
	cats, err := b.load()
	if err != nil {
		return nil, false, err
	}
	for _, cat := range cats {
		if cat.Family != family || cat.Version != version || cat.Locale != locale {
			continue
		}
		copied := *cat
		return &copied, true, nil
	}
	return nil, false, nil
}

// listBundledCataloguesHandler lists every catalogue catalogFS carries -- docs/framework-format.md
// section 8's own catalogs/ directory, embedded into the binary (catalogs.FS) rather than read from
// a source checkout that only exists on a contributor's own machine, never inside the container
// image this ships in.
func listBundledCataloguesHandler(bundled *bundledCatalogues) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}
		items, err := bundled.list()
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
// a demo installation -- both go through store.UpsertSeedFramework, since this is "a catalogue
// shipped with the installation" either way, never a caller-supplied upload. A first import creates
// the framework; reimporting an identity already present (a corrected catalogue file reaching an
// installation that already has the broken one) reconciles it in place instead of failing with 409,
// docs/framework-format.md section 4's own "reimportado à vontade" now reachable here. Every other
// validation (structural limits) is framework.Import's own, unchanged from POST /frameworks/import.
func importBundledCatalogueHandler(st *store.Store, bundled *bundledCatalogues) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body importBundledCatalogueBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}

		cat, found, err := bundled.find(body.Family, body.Version, body.Locale)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		if !found {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "family", Code: "not_found", Message: "no bundled catalogue matches this family, version and locale"},
			}))
			return
		}

		fw, outcome, err := st.UpsertSeedFramework(r.Context(), cat)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		// A framework this request just created is never adopted yet; one it reconciled may already
		// be, and that is no longer a reason to refuse (docs/framework-format.md section 4), so the
		// response has to say so accurately rather than assume false.
		adopted := false
		if outcome == store.FrameworkImportReconciled {
			adopted, err = st.IsFrameworkAdopted(r.Context(), fw.ID)
			if err != nil {
				WriteProblem(w, InternalError(r.Context(), err))
				return
			}
		}
		writeJSON(w, http.StatusCreated, newFrameworkResponse(fw, adopted))
	}
}

// updateFrameworkBody is api/openapi.yaml's FrameworkUpdate: the same two fields
// store.FrameworkUpdateInput's own doc comment names as what "corrigido à vontade"
// (docs/framework-format.md section 4) means -- name and description, nothing about identity or
// content.
type updateFrameworkBody struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// updateFrameworkHandler is task 14.7's PATCH /frameworks/{id}: store.UpdateFramework already
// existed, tested (internal/store/framework_write_test.go), with no route ever calling it. Refused
// with 422 once the framework is adopted -- store.ErrFrameworkAdopted, mapped in engagement.go's
// storeErrorProblem -- since docs/framework-format.md section 4's freeze rule applies here exactly
// as it does to store.DeleteAccount and store.UpdateClient elsewhere in this file's own siblings.
func updateFrameworkHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body updateFrameworkBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		if body.Name == "" {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "name", Code: "required", Message: "name is required"},
			}))
			return
		}

		fw, err := st.UpdateFramework(r.Context(), r.PathValue("frameworkId"), store.FrameworkUpdateInput{
			Name: body.Name, Description: body.Description,
		})
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		// UpdateFramework only ever succeeds while unadopted.
		writeJSON(w, http.StatusOK, newFrameworkResponse(fw, false))
	}
}

// deleteFrameworkHandler is task FRAMEWORK-DELETE's DELETE /frameworks/{id}: store.DeleteFramework
// only ever succeeds for a derived framework (derived_from_id IS NOT NULL) that is neither adopted
// nor covered, closing the derive -> edit -> discard cycle this file's own deriveFrameworkHandler
// opens. Every refusal is a 409 here, deliberately not the 422 store.ErrFrameworkAdopted gets
// everywhere else in this file (a PATCH/POST blocked by adoption is an invalid field on that write;
// a DELETE blocked by something that still depends on the resource is a conflict with its current
// state) -- so store.ErrFrameworkAdopted is mapped locally, before falling through to
// storeErrorProblem for store.ErrFrameworkNotDeletable (also 409, defensive: the UI never shows this
// button for a non-derived framework), store.ErrFrameworkCovered (409, store.ErrFrameworkCovered's
// own doc comment explains coverage.test_case_id's ON DELETE RESTRICT this pre-empts) and
// store.ErrNotFound (404).
func deleteFrameworkHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		if err := st.DeleteFramework(r.Context(), r.PathValue("frameworkId")); err != nil {
			if errors.Is(err, store.ErrFrameworkAdopted) {
				WriteProblem(w, Conflict("framework is adopted by an engagement and cannot be deleted"))
				return
			}
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// deriveFrameworkBody is api/openapi.yaml's FrameworkDerive: a new identity for the copy
// (idx_framework_identity is UNIQUE on family+version+locale, so all three are required, even when
// the caller only means to change the version or locale of an otherwise identical copy) and the
// copy's own name, since "our derived WSTG" reusing the source's exact name would be confusing the
// moment both exist side by side in the same catalogue listing.
type deriveFrameworkBody struct {
	Name    string `json:"name"`
	Family  string `json:"family"`
	Version string `json:"version"`
	Locale  string `json:"locale"`
}

// deriveFrameworkHandler is task 14.7's POST /frameworks/{id}/derive: store.DeriveFramework already
// existed, tested, with no route ever calling it. docs/framework-format.md section 4:
// "customização é derivação" -- this is the only way this codebase ever lets an administrator get
// an editable copy of an imported catalogue, adopted or not, without ever mutating the original.
func deriveFrameworkHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body deriveFrameworkBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		var errs []FieldError
		if body.Name == "" {
			errs = append(errs, FieldError{Field: "name", Code: "required", Message: "name is required"})
		}
		if body.Family == "" {
			errs = append(errs, FieldError{Field: "family", Code: "required", Message: "family is required"})
		}
		if body.Version == "" {
			errs = append(errs, FieldError{Field: "version", Code: "required", Message: "version is required"})
		}
		if body.Locale == "" {
			errs = append(errs, FieldError{Field: "locale", Code: "required", Message: "locale is required"})
		}
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		derived, err := st.DeriveFramework(r.Context(), r.PathValue("frameworkId"), body.Family, body.Version, body.Locale)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		// The name the caller asked for was never persisted by DeriveFramework itself (it copies
		// the source's own name as a starting point); apply it now, in a second write, rather than
		// threading a name override through DeriveFramework's own signature for a value that is not
		// otherwise part of what "derive" means -- deriving under the source's own name, then
		// renaming, are two separable operations that happen to run back to back here.
		derived, err = st.UpdateFramework(r.Context(), derived.ID, store.FrameworkUpdateInput{
			Name: body.Name, Description: derived.Description,
		})
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		// A framework this request itself just derived is never adopted yet.
		writeJSON(w, http.StatusCreated, newFrameworkResponse(derived, false))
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
		// G705 false positive: Content-Type is the fixed literal "application/yaml" above, plus
		// nosniff and Content-Disposition: attachment -- a browser downloads this, it never renders
		// it, regardless of what data (server-generated YAML) contains.
		_, _ = w.Write(data) //nolint:gosec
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
	IsActive     bool   `json:"is_active"`
}

func newTestCaseResponse(tc store.TestCase) testCaseResponse {
	return testCaseResponse{
		ID: tc.ID, FrameworkID: tc.FrameworkID, CategoryID: tc.CategoryID, CategoryName: tc.CategoryName,
		Code: tc.Code, Title: tc.Title, Description: tc.Description, IsActive: tc.IsActive,
	}
}

// listTestCasesHandler needs no engagement scope: frameworks and their test cases are global to the
// installation (ADR 0003), not engagement-scoped data, matching api/openapi.yaml's own route shape
// (no engagementId in the path). requireRole alone is enough -- any authenticated actor may read the
// installation's own catalogue.
//
// include_inactive=true (new) switches to store.ListTestCasesIncludingInactive: a deactivated test
// case (PATCH /test-cases/{id}, task 15.7) is otherwise invisible forever, with no way to reactivate
// one from the interface. Defaults to false -- every existing caller (the coverage matrix, a
// finding's own origin test case picker) reads "the test cases this framework currently offers,"
// never "everything, active or not," so the default stays exactly what it already was.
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

		list := st.ListTestCases
		if q.Get("include_inactive") == "true" {
			list = st.ListTestCasesIncludingInactive
		}
		cases, err := list(r.Context(), frameworkID, after, limit+1)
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

// categoryResponse is api/openapi.yaml's Category schema.
type categoryResponse struct {
	ID          string `json:"id"`
	FrameworkID string `json:"framework_id"`
	Code        string `json:"code"`
	Name        string `json:"name"`
}

func newCategoryResponse(c store.Category) categoryResponse {
	return categoryResponse{ID: c.ID, FrameworkID: c.FrameworkID, Code: c.Code, Name: c.Name}
}

// createCategoryBody is api/openapi.yaml's CategoryCreate.
type createCategoryBody struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// createCategoryHandler is task 15.7's POST /frameworks/{id}/categories: store.CreateCategory's own
// answer to docs/framework-format.md section 4's "acrescentar checagens próprias" -- a category the
// source catalogue never had, on a derived, not-yet-adopted copy.
func createCategoryHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body createCategoryBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		var fieldErrors []FieldError
		if body.Code == "" {
			fieldErrors = append(fieldErrors, FieldError{Field: "code", Code: "required", Message: "code is required"})
		}
		if body.Name == "" {
			fieldErrors = append(fieldErrors, FieldError{Field: "name", Code: "required", Message: "name is required"})
		}
		if len(fieldErrors) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", fieldErrors))
			return
		}

		cat, err := st.CreateCategory(r.Context(), r.PathValue("frameworkId"), store.CategoryInput{Code: body.Code, Name: body.Name})
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, newCategoryResponse(cat))
	}
}

// createTestCaseBody is api/openapi.yaml's TestCaseCreate.
type createTestCaseBody struct {
	CategoryID  string `json:"category_id"`
	Code        string `json:"code"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// createTestCaseHandler is task 15.7's POST /frameworks/{id}/test-cases: the other half of
// store.CreateCategory's own "acrescentar checagens próprias" -- a new test case under an existing
// category of a derived, not-yet-adopted framework.
func createTestCaseHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body createTestCaseBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		var fieldErrors []FieldError
		if body.CategoryID == "" {
			fieldErrors = append(fieldErrors, FieldError{Field: "category_id", Code: "required", Message: "category_id is required"})
		}
		if body.Code == "" {
			fieldErrors = append(fieldErrors, FieldError{Field: "code", Code: "required", Message: "code is required"})
		}
		if body.Title == "" {
			fieldErrors = append(fieldErrors, FieldError{Field: "title", Code: "required", Message: "title is required"})
		}
		if len(fieldErrors) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", fieldErrors))
			return
		}

		tc, err := st.CreateTestCase(r.Context(), r.PathValue("frameworkId"), store.NewTestCaseInput{
			CategoryID: body.CategoryID, Code: body.Code, Title: body.Title, Description: body.Description,
		})
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, newTestCaseResponse(tc))
	}
}

// updateTestCaseBody is api/openapi.yaml's TestCaseUpdate: title, description and is_active
// together, the same "whole record" shape store.TestCaseUpdateInput's own doc comment explains.
type updateTestCaseBody struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	IsActive    bool   `json:"is_active"`
}

// updateTestCaseHandler is task 15.7's PATCH /test-cases/{id}: corrects content and, through
// is_active, is also how a derived copy's own inherited test case gets turned off without deleting
// it -- store.UpdateTestCase's own doc comment. Refused with 422 once the test case's own framework
// is adopted, the same guard PATCH /frameworks/{id} already applies.
func updateTestCaseHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body updateTestCaseBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		if body.Title == "" {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "title", Code: "required", Message: "title is required"},
			}))
			return
		}

		tc, err := st.UpdateTestCase(r.Context(), r.PathValue("testCaseId"), store.TestCaseUpdateInput{
			Title: body.Title, Description: body.Description, IsActive: body.IsActive,
		})
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newTestCaseResponse(tc))
	}
}

// updateCategoryBody is api/openapi.yaml's CategoryUpdate: name alone, the same restriction
// store.CategoryUpdateInput's own doc comment gives -- a category's code is fixed at creation.
type updateCategoryBody struct {
	Name string `json:"name"`
}

// updateCategoryHandler is PATCH /categories/{id}: corrects a category's own name. Refused with
// 422 once its framework is adopted, the same guard every sibling content-editing route already
// applies.
func updateCategoryHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body updateCategoryBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		if body.Name == "" {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "name", Code: "required", Message: "name is required"},
			}))
			return
		}

		cat, err := st.UpdateCategory(r.Context(), r.PathValue("categoryId"), store.CategoryUpdateInput{Name: body.Name})
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newCategoryResponse(cat))
	}
}

// deleteCategoryHandler is DELETE /categories/{id}: refused with 422 once its own framework is
// adopted, and with 409 while any test case, active or not, still belongs to it -- move or
// deactivate every one first, store.ErrCategoryHasTestCases' own doc comment explains why this
// never cascades.
func deleteCategoryHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		if err := st.DeleteCategory(r.Context(), r.PathValue("categoryId")); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
