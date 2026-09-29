// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// ---------------------------------------------------------------------------------------------
// Set a single coverage row (upsert)
// ---------------------------------------------------------------------------------------------

// The happy path -- a real row created from nothing, a second PUT updating that same row instead of
// creating a second one, origin becoming manual -- is not provable here: SetCoverage writes
// updated_by against user_account (migrations/0001_init.sql), and adminActor()'s own UserID
// ("admin-1") names no real row there, the same gap TestUpdateCoverageNotFound's own comment already
// documents for updateCoverageHandler and TestBulkSetCoverage* leaves untested for
// bulkSetCoverageHandler. internal/webtest's coverage matrix browser tests log in through a real
// account and prove it end to end instead.

// TestSetCoverageRowRequiresReasonForNotTestedStatus mirrors
// TestBulkSetCoverageRequiresReasonForNotTestedStatus: store.SetCoverage's own requireReasonForStatus
// runs before either the asset or test case is looked up, so a bogus id for both still proves the
// 422 without needing real ones.
func TestSetCoverageRowRequiresReasonForNotTestedStatus(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/coverage", &admin, rowCoverageBody{
		AssetID: "does-not-matter", TestCaseID: "does-not-matter", Status: string(domain.CoverageNotTested),
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	p := decodeBody[Problem](t, rec)
	if len(p.Errors) != 1 || p.Errors[0].Field != "reason" {
		t.Fatalf("Errors = %+v, want exactly one reason field error", p.Errors)
	}
}

// TestSetCoverageRowRejectsMissingRequiredFields mirrors TestBulkSetCoverageRejectsMissingRequiredFields.
func TestSetCoverageRowRejectsMissingRequiredFields(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/coverage", &admin, rowCoverageBody{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	p := decodeBody[Problem](t, rec)
	if len(p.Errors) < 3 {
		t.Fatalf("Errors = %+v, want at least asset_id, test_case_id and status", p.Errors)
	}
}

// TestSetCoverageRowNonMemberGetsNotFoundNotForbidden mirrors
// TestBulkSetCoverageNonMemberGetsNotFoundNotForbidden.
func TestSetCoverageRowNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/coverage", &nonMember, rowCoverageBody{
		AssetID: "a", TestCaseID: "tc", Status: string(domain.CoverageTestedNoFinding),
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}
