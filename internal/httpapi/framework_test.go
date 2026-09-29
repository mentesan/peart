// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/framework"
	"github.com/mentesan/peart/internal/store"
)

// mustCreateTestFramework creates a small, valid framework directly through the store, the same
// shortcut internal/store/framework_write_test.go's own testCatalogue takes: importFrameworkHandler
// is exercised separately, through the real route, by the import tests below.
func mustCreateTestFramework(t *testing.T, st *store.Store, family string) store.Framework {
	t.Helper()
	fw, err := st.CreateFramework(context.Background(), &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: family, Version: "1.0", Locale: "en",
		Name: "Test Framework",
		Categories: []framework.Category{
			{Code: "CAT1", Name: "Category One", Tests: []framework.TestCase{{Code: "T1", Title: "First test"}}},
		},
	}, false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	return fw
}

const validCatalogueYAML = `
schema: peart.framework/v1
family: import-test
version: "1.0"
locale: en
name: Imported Catalogue
categories:
  - code: CAT1
    name: Category One
    tests:
      - code: T1
        title: First test
`

// ---------------------------------------------------------------------------------------------
// Response shapes: internal/store has no exported way to create a framework or test case outside
// a real catalogue import (internal/store/framework.go's own doc comment), so -- the same
// constraint coverage_test.go's own TestCoverageResponseFieldNames works around -- these check the
// mapping directly, never through the database. The full real-data path is proven end to end by
// internal/webtest's coverage matrix browser tests, which do have a way to seed one.
// ---------------------------------------------------------------------------------------------

func TestFrameworkResponseFieldNames(t *testing.T) {
	sourceID := "fw-source"
	resp := newFrameworkResponse(store.Framework{
		ID: "fw-1", Slug: "wstg", Name: "OWASP WSTG", Version: "4.2",
		Description: "Web Security Testing Guide", Family: "owasp-wstg", Locale: "en",
		IsSeed: true, IsActive: true, TestCaseCount: 42, DerivedFromID: &sourceID,
	}, true)
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for _, field := range []string{
		"id", "slug", "name", "version", "description", "family", "locale",
		"is_seed", "is_active", "test_case_count", "derived_from_id", "source_url", "is_adopted",
	} {
		if _, ok := decoded[field]; !ok {
			t.Errorf("response missing field %q: %s", field, raw)
		}
	}
	if decoded["test_case_count"] != float64(42) {
		t.Errorf("test_case_count = %v, want 42", decoded["test_case_count"])
	}
	if decoded["derived_from_id"] != sourceID {
		t.Errorf("derived_from_id = %v, want %q", decoded["derived_from_id"], sourceID)
	}
	if decoded["is_adopted"] != true {
		t.Errorf("is_adopted = %v, want true", decoded["is_adopted"])
	}
}

func TestTestCaseResponseFieldNames(t *testing.T) {
	resp := newTestCaseResponse(store.TestCase{
		ID: "tc-1", FrameworkID: "fw-1", CategoryID: "cat-1", CategoryName: "Information Gathering",
		Code: "WSTG-INFO-01", Title: "Conduct Search Engine Discovery", Description: "...", IsActive: true,
	})
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for _, field := range []string{"id", "framework_id", "category_id", "category_name", "code", "title", "description", "is_active"} {
		if _, ok := decoded[field]; !ok {
			t.Errorf("response missing field %q: %s", field, raw)
		}
	}
	if decoded["is_active"] != true {
		t.Errorf("is_active = %v, want true", decoded["is_active"])
	}
	if decoded["category_name"] != "Information Gathering" {
		t.Errorf("category_name = %v, want %q", decoded["category_name"], "Information Gathering")
	}
}

// ---------------------------------------------------------------------------------------------
// List frameworks adopted by an engagement
// ---------------------------------------------------------------------------------------------

func TestListEngagementFrameworksEmptyForFreshEngagement(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/frameworks", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	items := decodeBody[[]frameworkResponse](t, rec)
	if len(items) != 0 {
		t.Fatalf("items = %+v, want none: nothing has adopted a framework yet", items)
	}
}

func TestListEngagementFrameworksNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/frameworks", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestListEngagementFrameworksUnknownEngagementNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/engagements/does-not-exist/frameworks", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// List a framework's test cases
// ---------------------------------------------------------------------------------------------

func TestListTestCasesEmptyForUnknownFramework(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/frameworks/does-not-exist/test-cases", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[testCaseResponse]](t, rec)
	if len(page.Items) != 0 {
		t.Fatalf("items = %+v, want none: an unknown framework has no test cases, not an error", page.Items)
	}
}

// TestListTestCasesIncludeInactive proves the reactivation feature's own required HTTP-level path:
// a deactivated test case is invisible by default (the same "coverage picker" contract every
// existing caller of this route already relies on) and only appears with include_inactive=true.
func TestListTestCasesIncludeInactive(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "include-inactive-family")
	cases, err := st.ListTestCases(context.Background(), fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	if _, err := st.UpdateTestCase(context.Background(), cases[0].ID, store.TestCaseUpdateInput{
		Title: cases[0].Title, Description: cases[0].Description, IsActive: false,
	}); err != nil {
		t.Fatalf("UpdateTestCase: %v", err)
	}
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/frameworks/"+fw.ID+"/test-cases", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[testCaseResponse]](t, rec)
	if len(page.Items) != 0 {
		t.Errorf("default listing = %+v, want the deactivated test case excluded", page.Items)
	}

	rec = doRequest(t, mux, http.MethodGet, "/frameworks/"+fw.ID+"/test-cases?include_inactive=true", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page = decodeBody[Page[testCaseResponse]](t, rec)
	if len(page.Items) != 1 {
		t.Fatalf("include_inactive=true listing = %+v, want the one deactivated test case", page.Items)
	}
	if page.Items[0].IsActive {
		t.Error("IsActive = true, want false")
	}
}

func TestListTestCasesRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/frameworks/some-framework/test-cases", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// List every framework in the installation
// ---------------------------------------------------------------------------------------------

func TestListFrameworksEmpty(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/frameworks", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[frameworkResponse]](t, rec)
	if len(page.Items) != 0 {
		t.Fatalf("items = %+v, want none", page.Items)
	}
}

func TestListFrameworksIncludesCreatedOnes(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	mustCreateTestFramework(t, st, "list-family")

	rec := doRequest(t, mux, http.MethodGet, "/frameworks", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[frameworkResponse]](t, rec)
	if len(page.Items) != 1 {
		t.Fatalf("items = %+v, want 1", page.Items)
	}
}

func TestListFrameworksRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/frameworks", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Replace an engagement's adopted frameworks
// ---------------------------------------------------------------------------------------------

func TestReplaceEngagementFrameworksAdopts(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	fw := mustCreateTestFramework(t, st, "adopt-family")
	admin := adminActor()

	body := map[string]any{"framework_ids": []string{fw.ID}}
	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/frameworks", &admin, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	items := decodeBody[[]frameworkResponse](t, rec)
	if len(items) != 1 || items[0].ID != fw.ID {
		t.Fatalf("items = %+v", items)
	}

	adopted, err := st.IsFrameworkAdopted(context.Background(), fw.ID)
	if err != nil {
		t.Fatalf("IsFrameworkAdopted: %v", err)
	}
	if !adopted {
		t.Error("IsFrameworkAdopted = false after PUT adopted it")
	}
}

func TestReplaceEngagementFrameworksForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	pentester := pentesterActor(memberOf(e.ID))

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/frameworks", &pentester,
		map[string]any{"framework_ids": []string{}})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: adopting frameworks is admin only", rec.Code)
	}
}

func TestReplaceEngagementFrameworksUnknownFramework(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/frameworks", &admin,
		map[string]any{"framework_ids": []string{"does-not-exist"}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// ---------------------------------------------------------------------------------------------
// Import a catalogue file
// ---------------------------------------------------------------------------------------------

func TestImportFrameworkCreatesFramework(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	req := httptest.NewRequest(http.MethodPost, "/frameworks/import", bytes.NewBufferString(validCatalogueYAML))
	req.Header.Set("Content-Type", "application/yaml")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(WithActor(req.Context(), admin)))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[frameworkResponse](t, rec)
	if got.ID == "" || got.Name != "Imported Catalogue" {
		t.Fatalf("got = %+v", got)
	}
}

// TestUpdateFrameworkChangesNameAndDescription is task 14.7's own HTTP-level happy path:
// store.UpdateFramework existed, tested, with no route ever reaching it before this task.
func TestUpdateFrameworkChangesNameAndDescription(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "update-family")
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPatch, "/frameworks/"+fw.ID, &admin, map[string]any{
		"name": "Corrected Name", "description": "Corrected description.",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[frameworkResponse](t, rec)
	if got.Name != "Corrected Name" || got.Description != "Corrected description." {
		t.Fatalf("got = %+v", got)
	}
}

func TestUpdateFrameworkRequiresAdmin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "update-forbidden-family")
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodPatch, "/frameworks/"+fw.ID, &pentester, map[string]any{"name": "x"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

// TestUpdateFrameworkRefusedWhenAdopted is the refusal task 14.7 exists to surface over HTTP:
// docs/framework-format.md section 4's freeze rule, already enforced at the store layer
// (TestUpdateFrameworkRefusedWhenAdopted in framework_write_test.go), must reach the caller as a
// clean 422, not an internal error.
func TestUpdateFrameworkRefusedWhenAdopted(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	fw := mustCreateTestFramework(t, st, "update-adopted-family")
	admin := adminActor()

	doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/frameworks", &admin, map[string]any{
		"framework_ids": []string{fw.ID},
	})

	rec := doRequest(t, mux, http.MethodPatch, "/frameworks/"+fw.ID, &admin, map[string]any{"name": "Should not apply"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// mustDeriveTestFramework derives sourceID into a new, independent framework over the real
// POST /frameworks/{id}/derive route -- the only shape DeleteFramework ever actually accepts,
// derived_from_id set.
func mustDeriveTestFramework(
	t *testing.T, mux *http.ServeMux, admin *Actor, sourceID, family string,
) frameworkResponse {
	t.Helper()
	rec := doRequest(t, mux, http.MethodPost, "/frameworks/"+sourceID+"/derive", admin, map[string]any{
		"name": "Derived Copy", "family": family, "version": "1.0", "locale": "en",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("derive: status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
	return decodeBody[frameworkResponse](t, rec)
}

// TestDeleteFrameworkOverHTTP is task FRAMEWORK-DELETE's own HTTP-level happy path: a derived,
// unadopted, uncovered framework is removed with a 204.
func TestDeleteFrameworkOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	source := mustCreateTestFramework(t, st, "delete-http-source-family")
	admin := adminActor()
	derived := mustDeriveTestFramework(t, mux, &admin, source.ID, "delete-http-derived-family")

	rec := doRequest(t, mux, http.MethodDelete, "/frameworks/"+derived.ID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/frameworks/"+derived.ID+"/export", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("export after delete: status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

// TestDeleteFrameworkRefusedWhenNotDerivedOverHTTP proves store.ErrFrameworkNotDeletable reaches
// the caller as a 409, not an internal error: mustCreateTestFramework's own framework is never
// derived (created straight through CreateFramework, the same shape an import produces).
func TestDeleteFrameworkRefusedWhenNotDerivedOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "delete-not-derived-family")
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodDelete, "/frameworks/"+fw.ID, &admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
}

// TestDeleteFrameworkRefusedWhenAdoptedOverHTTP proves store.ErrFrameworkAdopted reaches the caller
// as a 409 here, deliberately not the 422 it gets everywhere else in this file
// (deleteFrameworkHandler's own doc comment explains why).
func TestDeleteFrameworkRefusedWhenAdoptedOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	source := mustCreateTestFramework(t, st, "delete-adopted-source-family")
	admin := adminActor()
	derived := mustDeriveTestFramework(t, mux, &admin, source.ID, "delete-adopted-derived-family")
	doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/frameworks", &admin, map[string]any{
		"framework_ids": []string{derived.ID},
	})

	rec := doRequest(t, mux, http.MethodDelete, "/frameworks/"+derived.ID, &admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
}

// TestDeleteFrameworkRefusedWhenCoveredOverHTTP proves store.ErrFrameworkCovered reaches the caller
// as a 409: coverage.test_case_id's own ON DELETE RESTRICT (store.ErrFrameworkCovered's own doc
// comment) must never surface as an opaque internal error. Coverage is set through the store
// directly, not the real PUT /engagements/{id}/coverage route: that route writes updated_by against
// user_account, and adminActor()'s own UserID ("admin-1") names no real row there -- the same gap
// coverage_row_test.go's own package comment documents for setCoverageRowHandler.
func TestDeleteFrameworkRefusedWhenCoveredOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	source := mustCreateTestFramework(t, st, "delete-covered-source-family")
	admin := adminActor()
	derived := mustDeriveTestFramework(t, mux, &admin, source.ID, "delete-covered-derived-family")
	cases, err := st.ListTestCases(context.Background(), derived.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	if _, err := st.SetCoverage(context.Background(), e.ID, a.ID, cases[0].ID,
		store.CoverageInput{Status: domain.CoverageTestedNoFinding}, nil,
	); err != nil {
		t.Fatalf("SetCoverage: %v", err)
	}

	rec := doRequest(t, mux, http.MethodDelete, "/frameworks/"+derived.ID, &admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteFrameworkNotFoundOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodDelete, "/frameworks/does-not-exist", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteFrameworkRequiresAdmin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	source := mustCreateTestFramework(t, st, "delete-forbidden-source-family")
	admin := adminActor()
	derived := mustDeriveTestFramework(t, mux, &admin, source.ID, "delete-forbidden-derived-family")
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodDelete, "/frameworks/"+derived.ID, &pentester, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

// TestCreateCategoryOverHTTP is task 15.7's own HTTP-level happy path: store.CreateCategory's own
// answer to docs/framework-format.md section 4's "acrescentar checagens próprias" -- a category the
// source catalogue never had, on a derived, not-yet-adopted copy.
func TestCreateCategoryOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "create-category-family")
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/categories", &admin, map[string]any{
		"code": "CUSTOM", "name": "Custom checks",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[categoryResponse](t, rec)
	if got.ID == "" || got.FrameworkID != fw.ID || got.Code != "CUSTOM" || got.Name != "Custom checks" {
		t.Fatalf("got = %+v", got)
	}
}

func TestCreateCategoryRequiresAdmin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "create-category-forbidden-family")
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/categories", &pentester, map[string]any{
		"code": "CUSTOM", "name": "Custom checks",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateCategoryRefusedWhenAdopted(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	fw := mustCreateTestFramework(t, st, "create-category-adopted-family")
	admin := adminActor()
	doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/frameworks", &admin, map[string]any{
		"framework_ids": []string{fw.ID},
	})

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/categories", &admin, map[string]any{
		"code": "CUSTOM", "name": "Custom checks",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateCategoryMissingFields(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "create-category-missing-family")
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/categories", &admin, map[string]any{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateCategoryOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "update-category-family")
	admin := adminActor()
	createRec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/categories", &admin, map[string]any{
		"code": "CUSTOM", "name": "Custom checks",
	})
	cat := decodeBody[categoryResponse](t, createRec)

	rec := doRequest(t, mux, http.MethodPatch, "/categories/"+cat.ID, &admin, map[string]any{"name": "Corrected name"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[categoryResponse](t, rec)
	if got.Name != "Corrected name" {
		t.Fatalf("got = %+v", got)
	}
}

func TestUpdateCategoryRequiresAdmin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "update-category-forbidden-family")
	admin := adminActor()
	createRec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/categories", &admin, map[string]any{
		"code": "CUSTOM", "name": "Custom checks",
	})
	cat := decodeBody[categoryResponse](t, createRec)
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodPatch, "/categories/"+cat.ID, &pentester, map[string]any{"name": "x"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateCategoryRefusedWhenAdoptedOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	fw := mustCreateTestFramework(t, st, "update-category-adopted-family")
	admin := adminActor()
	createRec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/categories", &admin, map[string]any{
		"code": "CUSTOM", "name": "Custom checks",
	})
	cat := decodeBody[categoryResponse](t, createRec)
	doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/frameworks", &admin, map[string]any{
		"framework_ids": []string{fw.ID},
	})

	rec := doRequest(t, mux, http.MethodPatch, "/categories/"+cat.ID, &admin, map[string]any{"name": "Should not apply"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteCategoryOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "delete-category-family")
	admin := adminActor()
	createRec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/categories", &admin, map[string]any{
		"code": "EMPTY", "name": "Empty category",
	})
	cat := decodeBody[categoryResponse](t, createRec)

	rec := doRequest(t, mux, http.MethodDelete, "/categories/"+cat.ID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteCategoryRefusedWithTestCasesOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "delete-category-nonempty-family")
	cases, err := st.ListTestCases(context.Background(), fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodDelete, "/categories/"+cases[0].CategoryID, &admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteCategoryRequiresAdmin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "delete-category-forbidden-family")
	admin := adminActor()
	createRec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/categories", &admin, map[string]any{
		"code": "EMPTY", "name": "Empty category",
	})
	cat := decodeBody[categoryResponse](t, createRec)
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodDelete, "/categories/"+cat.ID, &pentester, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

// TestCreateTestCaseOverHTTP is task 15.7's own HTTP-level happy path for the other half of
// "acrescentar checagens próprias": a new test case under an existing category.
func TestCreateTestCaseOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "create-test-case-family")
	cases, err := st.ListTestCases(context.Background(), fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/test-cases", &admin, map[string]any{
		"category_id": cases[0].CategoryID, "code": "CUSTOM-1", "title": "A custom check", "description": "Checks something new.",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[testCaseResponse](t, rec)
	if got.ID == "" || got.CategoryID != cases[0].CategoryID || got.Code != "CUSTOM-1" || got.Title != "A custom check" {
		t.Fatalf("got = %+v", got)
	}
}

func TestCreateTestCaseRequiresAdmin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "create-test-case-forbidden-family")
	cases, err := st.ListTestCases(context.Background(), fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/test-cases", &pentester, map[string]any{
		"category_id": cases[0].CategoryID, "code": "CUSTOM-1", "title": "x",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateTestCaseUnknownCategoryOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "create-test-case-bad-category-family")
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/test-cases", &admin, map[string]any{
		"category_id": "does-not-exist", "code": "CUSTOM-1", "title": "x",
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateTestCaseMissingFields(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "create-test-case-missing-family")
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/test-cases", &admin, map[string]any{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestUpdateTestCaseOverHTTP is task 15.7's own HTTP-level happy path for correcting content.
func TestUpdateTestCaseOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "update-test-case-family")
	cases, err := st.ListTestCases(context.Background(), fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPatch, "/test-cases/"+cases[0].ID, &admin, map[string]any{
		"title": "Corrected title", "description": "Corrected description.", "is_active": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[testCaseResponse](t, rec)
	if got.Title != "Corrected title" || got.Description != "Corrected description." {
		t.Fatalf("got = %+v", got)
	}
}

// TestUpdateTestCaseDeactivateOverHTTP is task 15.7's own deactivation path over HTTP:
// docs/framework-format.md section 4's own gap this task closes, now reachable from the interface.
func TestUpdateTestCaseDeactivateOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "deactivate-test-case-family")
	cases, err := st.ListTestCases(context.Background(), fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPatch, "/test-cases/"+cases[0].ID, &admin, map[string]any{
		"title": cases[0].Title, "description": cases[0].Description, "is_active": false,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	after, err := st.ListTestCases(context.Background(), fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases after deactivation: %v", err)
	}
	if len(after) != len(cases)-1 {
		t.Errorf("len(ListTestCases) = %d, want %d (one fewer)", len(after), len(cases)-1)
	}
}

func TestUpdateTestCaseRequiresAdmin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "update-test-case-forbidden-family")
	cases, err := st.ListTestCases(context.Background(), fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodPatch, "/test-cases/"+cases[0].ID, &pentester, map[string]any{
		"title": "x", "is_active": true,
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateTestCaseRefusedWhenAdoptedOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	fw := mustCreateTestFramework(t, st, "update-test-case-adopted-family")
	cases, err := st.ListTestCases(context.Background(), fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	admin := adminActor()
	doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/frameworks", &admin, map[string]any{
		"framework_ids": []string{fw.ID},
	})

	rec := doRequest(t, mux, http.MethodPatch, "/test-cases/"+cases[0].ID, &admin, map[string]any{
		"title": "Should not apply", "is_active": true,
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateTestCaseMissingTitle(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "update-test-case-missing-family")
	cases, err := st.ListTestCases(context.Background(), fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPatch, "/test-cases/"+cases[0].ID, &admin, map[string]any{"is_active": true})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestDeriveFrameworkProducesIndependentCopy is task 14.7's own HTTP-level happy path:
// store.DeriveFramework existed, tested, with no route ever reaching it before this task. The
// derived copy gets its own name (applied through a follow-up UpdateFramework the handler itself
// makes, since DeriveFramework's own signature has no name parameter) and is editable even though
// its source, once adopted below, is not.
func TestDeriveFrameworkProducesIndependentCopy(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	source := mustCreateTestFramework(t, st, "derive-source-family")
	admin := adminActor()

	// Adopt the source, so this test also proves deriving does not care whether the source itself
	// is frozen -- docs/framework-format.md section 4: deriving reads, it does not write to it.
	doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/frameworks", &admin, map[string]any{
		"framework_ids": []string{source.ID},
	})

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/"+source.ID+"/derive", &admin, map[string]any{
		"name": "Our Custom Copy", "family": "derive-copy-family", "version": "1.0", "locale": "en",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	derived := decodeBody[frameworkResponse](t, rec)
	if derived.ID == source.ID {
		t.Fatal("derived framework has the same id as the source")
	}
	if derived.Name != "Our Custom Copy" {
		t.Errorf("Name = %q, want %q", derived.Name, "Our Custom Copy")
	}
	if derived.Family != "derive-copy-family" {
		t.Errorf("Family = %q, want %q", derived.Family, "derive-copy-family")
	}
	if derived.DerivedFromID == nil || *derived.DerivedFromID != source.ID {
		t.Errorf("DerivedFromID = %v, want %q", derived.DerivedFromID, source.ID)
	}
	if derived.IsAdopted {
		t.Error("IsAdopted = true for a framework this request itself just derived")
	}

	// The copy is editable even though its source is adopted (frozen): they share nothing beyond
	// DerivedFromID.
	rec = doRequest(t, mux, http.MethodPatch, "/frameworks/"+derived.ID, &admin, map[string]any{"name": "Renamed Copy"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH on the derived copy status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeriveFrameworkRequiresAdmin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "derive-forbidden-family")
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/derive", &pentester, map[string]any{
		"name": "x", "family": "y", "version": "1.0", "locale": "en",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeriveFrameworkRejectsMissingFields(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "derive-missing-fields-family")
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/"+fw.ID+"/derive", &admin, map[string]any{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	p := decodeBody[Problem](t, rec)
	if len(p.Errors) != 4 {
		t.Fatalf("Errors = %+v, want one entry each for name, family, version and locale", p.Errors)
	}
}

func TestImportFrameworkRequiresAdmin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)

	req := httptest.NewRequest(http.MethodPost, "/frameworks/import", bytes.NewBufferString(validCatalogueYAML))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(WithActor(req.Context(), pentester)))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestImportFrameworkRejectsMalformedCatalogue(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	req := httptest.NewRequest(http.MethodPost, "/frameworks/import", bytes.NewBufferString("not: [valid"))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(WithActor(req.Context(), admin)))

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestImportFrameworkRejectsUnknownField(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	req := httptest.NewRequest(http.MethodPost, "/frameworks/import",
		bytes.NewBufferString(validCatalogueYAML+"not_a_real_field: oops\n"))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(WithActor(req.Context(), admin)))

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// ---------------------------------------------------------------------------------------------
// Bundled catalogues (task 12.2)
// ---------------------------------------------------------------------------------------------

func TestListBundledCataloguesReturnsTheFixture(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/frameworks/bundled", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	items := decodeBody[[]bundledCatalogueResponse](t, rec)
	if len(items) != 1 {
		t.Fatalf("items = %+v, want exactly the one file testBundledCatalogueFS carries", items)
	}
	got := items[0]
	if got.Family != "bundled-test" || got.Version != "1.0" || got.Locale != "en" {
		t.Errorf("got = %+v", got)
	}
	if got.Name != "Bundled Test Catalogue" {
		t.Errorf("Name = %q, want the fixture's own name", got.Name)
	}
	if got.License != "Apache-2.0" {
		t.Errorf("License = %q, want Apache-2.0", got.License)
	}
}

func TestListBundledCataloguesRequiresAdmin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodGet, "/frameworks/bundled", &pentester, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestImportBundledCatalogueCreatesFrameworkMarkedSeed(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/bundled", &admin, importBundledCatalogueBody{
		Family: "bundled-test", Version: "1.0", Locale: "en",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[frameworkResponse](t, rec)
	if got.Name != "Bundled Test Catalogue" {
		t.Fatalf("got = %+v", got)
	}
	if !got.IsSeed {
		t.Error("IsSeed = false, want true: a bundled catalogue is shipped with the installation")
	}

	// It shows up in the installation's own roster afterward, the same as any other import.
	listRec := doRequest(t, mux, http.MethodGet, "/frameworks", &admin, nil)
	page := decodeBody[Page[frameworkResponse]](t, listRec)
	found := false
	for _, fw := range page.Items {
		if fw.ID == got.ID {
			found = true
		}
	}
	if !found {
		t.Error("GET /frameworks does not include the bundled import")
	}
}

func TestImportBundledCatalogueUnknownIdentityReturnsValidationError(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/bundled", &admin, importBundledCatalogueBody{
		Family: "no-such-family", Version: "9.9", Locale: "en",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestImportBundledCatalogueRequiresAdmin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/bundled", &pentester, importBundledCatalogueBody{
		Family: "bundled-test", Version: "1.0", Locale: "en",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

// TestImportBundledCatalogueTwiceReconciles is task FRAMEWORK-REIMPORT-RECONCILE's own required
// behavior change: reimporting the same bundled identity used to fail outright
// (ErrFrameworkIdentityConflict, 409) -- exactly what stopped a corrected catalogue file (e.g. a
// WSTG provenance fix) from ever reaching an installation that had already imported the broken one.
// It now reconciles in place instead, preserving the framework's own id across both imports.
func TestImportBundledCatalogueTwiceReconciles(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	body := importBundledCatalogueBody{Family: "bundled-test", Version: "1.0", Locale: "en"}
	first := doRequest(t, mux, http.MethodPost, "/frameworks/bundled", &admin, body)
	if first.Code != http.StatusCreated {
		t.Fatalf("first import status = %d, body = %s", first.Code, first.Body.String())
	}
	firstGot := decodeBody[frameworkResponse](t, first)

	second := doRequest(t, mux, http.MethodPost, "/frameworks/bundled", &admin, body)
	if second.Code != http.StatusCreated {
		t.Fatalf("second import status = %d, want 201 (reconciled), body = %s", second.Code, second.Body.String())
	}
	secondGot := decodeBody[frameworkResponse](t, second)
	if secondGot.ID != firstGot.ID {
		t.Errorf("framework id changed across reimport: %s -> %s", firstGot.ID, secondGot.ID)
	}

	// Reimporting must not have created a second row: GET /frameworks still lists exactly one
	// framework of this identity.
	listRec := doRequest(t, mux, http.MethodGet, "/frameworks", &admin, nil)
	page := decodeBody[Page[frameworkResponse]](t, listRec)
	count := 0
	for _, fw := range page.Items {
		if fw.ID == firstGot.ID {
			count++
		}
	}
	if count != 1 {
		t.Errorf("GET /frameworks shows the reimported catalogue %d times, want 1", count)
	}
}

// ---------------------------------------------------------------------------------------------
// Export a framework as a catalogue file
// ---------------------------------------------------------------------------------------------

func TestExportFrameworkRoundTrips(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "export-family")
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/frameworks/"+fw.ID+"/export", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/yaml" {
		t.Errorf("Content-Type = %q, want application/yaml", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing X-Content-Type-Options: nosniff")
	}

	reimported, err := framework.Import(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("framework.Import(exported body): %v", err)
	}
	if reimported.Family != "export-family" {
		t.Errorf("Family = %q, want export-family", reimported.Family)
	}
}

func TestExportFrameworkNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/frameworks/does-not-exist/export", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestExportFrameworkRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	fw := mustCreateTestFramework(t, st, "auth-family")

	rec := doRequest(t, mux, http.MethodGet, "/frameworks/"+fw.ID+"/export", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
