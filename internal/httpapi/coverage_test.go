// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// ---------------------------------------------------------------------------------------------
// Response shape: the property this task names directly
// ---------------------------------------------------------------------------------------------

// TestBulkCoverageResponseReportsWrittenAndPreservedManual is a direct, DB-free check of the
// mapping this task's own instruction is about: store.BulkCoverageResult's two counts must survive
// into the JSON response under the exact names api/openapi.yaml declares -- written and
// preserved_manual, not preserved -- and land in the right field, not swapped. Going through
// newBulkCoverageResponse, the same function bulkSetCoverageHandler calls, rather than constructing
// bulkCoverageResponse directly, is what makes this catch a mapping bug inside that function and
// not just a bug in the struct's own json tags.
func TestBulkCoverageResponseReportsWrittenAndPreservedManual(t *testing.T) {
	resp := newBulkCoverageResponse(store.BulkCoverageResult{Written: 3, Preserved: 2})
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if decoded["written"] != float64(3) {
		t.Errorf(`"written" = %v, want 3`, decoded["written"])
	}
	if decoded["preserved_manual"] != float64(2) {
		t.Errorf(`"preserved_manual" = %v, want 2`, decoded["preserved_manual"])
	}
	if _, ok := decoded["preserved"]; ok {
		t.Error(`response has a "preserved" key; api/openapi.yaml names it "preserved_manual"`)
	}
}

func TestCoverageResponseFieldNames(t *testing.T) {
	updatedBy := "user-1"
	resp := newCoverageResponse(store.Coverage{
		ID: "cov-1", AssetID: "asset-1", TestCaseID: "tc-1", TestCaseCode: "WSTG-INFO-01",
		CategoryID: "cat-1", Status: domain.CoverageTestedNoFinding, Reason: "checked manually",
		Origin: store.CoverageOriginManual, UpdatedBy: &updatedBy, UpdatedAt: "2026-01-01T00:00:00Z",
	})
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for _, field := range []string{"id", "asset_id", "test_case_id", "test_case_code", "category_id", "status", "reason", "origin", "updated_at"} {
		if _, ok := decoded[field]; !ok {
			t.Errorf("response missing field %q: %s", field, raw)
		}
	}
	if decoded["test_case_code"] != "WSTG-INFO-01" {
		t.Errorf("test_case_code = %v, want WSTG-INFO-01", decoded["test_case_code"])
	}
	if decoded["origin"] != "manual" {
		t.Errorf("origin = %v, want manual", decoded["origin"])
	}
}

// ---------------------------------------------------------------------------------------------
// List coverage
// ---------------------------------------------------------------------------------------------

func TestListCoverageEmptyForEngagementWithNoCoverage(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/coverage", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[coverageResponse]](t, rec)
	if len(page.Items) != 0 {
		t.Fatalf("items = %+v, want none: nothing has been set yet", page.Items)
	}
	if page.NextCursor != nil {
		t.Errorf("NextCursor = %v, want nil", page.NextCursor)
	}
}

func TestListCoverageNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/coverage", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestListCoverageRejectsInvalidStatusFilter(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/coverage?status=bogus", &admin, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// ---------------------------------------------------------------------------------------------
// Bulk action
// ---------------------------------------------------------------------------------------------

func TestBulkSetCoverageRejectsMissingRequiredFields(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/coverage/bulk", &admin, bulkCoverageBody{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	p := decodeBody[Problem](t, rec)
	if len(p.Errors) < 3 {
		t.Fatalf("Errors = %+v, want at least asset_id, category_id and status", p.Errors)
	}
}

// TestBulkSetCoverageRequiresReasonForNotTestedStatus proves store.ErrCoverageReasonRequired is
// checked, and mapped to 422, before this handler ever needs a real asset or category to exist:
// the store's own requireReasonForStatus runs before either belonging check, so a request that
// fails it never even reaches those.
func TestBulkSetCoverageRequiresReasonForNotTestedStatus(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/coverage/bulk", &admin, bulkCoverageBody{
		AssetID: "does-not-matter", CategoryID: "does-not-matter", Status: string(domain.CoverageNotTested),
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestBulkSetCoverageCategoryNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/coverage/bulk", &admin, bulkCoverageBody{
		AssetID: a.ID, CategoryID: "does-not-exist", Status: string(domain.CoverageTestedNoFinding),
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestBulkSetCoverageNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/coverage/bulk", &nonMember, bulkCoverageBody{
		AssetID: "a", CategoryID: "c", Status: string(domain.CoverageTestedNoFinding),
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Update a single coverage row
// ---------------------------------------------------------------------------------------------

// TestUpdateCoverageNotFound is the not-found half of updateCoverageHandler: internal/store has no
// way to create a real coverage row here without a test case, which (internal/store/framework.go's
// own doc comment) has no exported creation path outside a real catalogue import. The full
// happy path -- a real row set, validated, and origin becoming manual -- is proven end to end by
// internal/webtest's coverage matrix browser tests, which do have a way to seed one.
func TestUpdateCoverageNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPatch, "/coverage/does-not-exist", &admin, coveragePatchBody{})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateCoverageRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodPatch, "/coverage/some-id", nil, coveragePatchBody{})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
