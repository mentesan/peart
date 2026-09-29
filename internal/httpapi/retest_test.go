// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// ---------------------------------------------------------------------------------------------
// Retest CRUD
// ---------------------------------------------------------------------------------------------

func TestRetestCreateListUpdateDelete(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/retests", &admin, retestBody{
		PerformedOn: "2026-06-01", Result: string(domain.RetestEffective), Notes: "confirmed fixed",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create retest status = %d, body = %s", rec.Code, rec.Body.String())
	}
	createdRetest := decodeBody[retestActionResponse](t, rec)
	if createdRetest.VerificationStatus != string(domain.VerificationFixed) {
		t.Errorf("VerificationStatus = %q, want fixed", createdRetest.VerificationStatus)
	}
	if createdRetest.Retest.FindingID != created.ID {
		t.Errorf("Retest.FindingID = %q, want %q", createdRetest.Retest.FindingID, created.ID)
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/retests", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	list := decodeBody[[]retestResponse](t, rec)
	if len(list) != 1 || list[0].ID != createdRetest.Retest.ID {
		t.Fatalf("list = %+v, want [%s]", list, createdRetest.Retest.ID)
	}

	rec = doRequest(t, mux, http.MethodPatch, "/retests/"+createdRetest.Retest.ID, &admin, retestBody{
		PerformedOn: "2026-06-02", Result: string(domain.RetestIneffective), Notes: "regressed",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, body = %s", rec.Code, rec.Body.String())
	}
	// Correcting the only retest in the history to ineffective leaves no earlier effective retest to
	// reopen from, so this derives to open, not reopened -- reopened needs an effective retest
	// somewhere earlier in the history than the most recent ineffective one.
	updatedRetest := decodeBody[retestActionResponse](t, rec)
	if updatedRetest.VerificationStatus != string(domain.VerificationOpen) {
		t.Errorf("VerificationStatus after correcting the only retest to ineffective = %q, want open", updatedRetest.VerificationStatus)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/retests/"+createdRetest.Retest.ID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/retests", &admin, nil)
	list = decodeBody[[]retestResponse](t, rec)
	if len(list) != 0 {
		t.Fatalf("list after delete = %+v, want empty", list)
	}
	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID, &admin, nil)
	finalFinding := decodeBody[findingResponse](t, rec)
	if finalFinding.VerificationStatus != string(domain.VerificationOpen) {
		t.Errorf("VerificationStatus after deleting the only retest = %q, want open", finalFinding.VerificationStatus)
	}
}

func TestCreateRetestRejectsMissingRequiredFields(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/retests", &admin, retestBody{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestRetestRoutesNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)
	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/retests", &admin, retestBody{
		PerformedOn: "2026-06-01", Result: string(domain.RetestEffective),
	})
	retest := decodeBody[retestActionResponse](t, rec).Retest

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	if rec := doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/retests", &nonMember, nil); rec.Code != http.StatusNotFound {
		t.Errorf("list status = %d, want 404", rec.Code)
	}
	if rec := doRequest(t, mux, http.MethodPatch, "/retests/"+retest.ID, &nonMember, retestBody{
		PerformedOn: "2026-06-02", Result: string(domain.RetestIneffective),
	}); rec.Code != http.StatusNotFound {
		t.Errorf("update status = %d, want 404", rec.Code)
	}
	if rec := doRequest(t, mux, http.MethodDelete, "/retests/"+retest.ID, &nonMember, nil); rec.Code != http.StatusNotFound {
		t.Errorf("delete status = %d, want 404", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Disposition
// ---------------------------------------------------------------------------------------------

func TestSetDispositionRequiresReasonWhenNotNone(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/disposition", &admin, dispositionBody{
		Disposition: string(domain.DispositionRiskAccepted),
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (no reason given), body = %s", rec.Code, rec.Body.String())
	}
}

func TestSetDispositionNoneNeverRequiresAReason(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/disposition", &admin, dispositionBody{
		Disposition: string(domain.DispositionNone),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
}

func TestSetDispositionWithReasonSucceeds(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/disposition", &admin, dispositionBody{
		Disposition: string(domain.DispositionFalsePositive), Reason: "not exploitable in this configuration",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[findingResponse](t, rec)
	if updated.Disposition != string(domain.DispositionFalsePositive) {
		t.Errorf("Disposition = %q, want false_positive", updated.Disposition)
	}
	if updated.DispositionReason != "not exploitable in this configuration" {
		t.Errorf("DispositionReason = %q", updated.DispositionReason)
	}
}

// ---------------------------------------------------------------------------------------------
// The property this task names directly: verification_status is never client-writable
// ---------------------------------------------------------------------------------------------

// TestVerificationStatusIsNeverClientWritable is the test the task asks for explicitly: try to
// write finding.verification_status through every plausible route, including a finding PATCH that
// smuggles the field into its body, and confirm none of them work. The one route that legitimately
// changes verification_status -- recording a retest -- is included too, proving the value that
// results is the real derivation from the retest actually recorded, not whatever the request body
// also happened to claim.
func TestVerificationStatusIsNeverClientWritable(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	// 1. Create, with verification_status smuggled into the body alongside the real fields.
	createBody := map[string]any{
		"asset_id": a.ID, "title": "T", "severity": string(domain.SeverityHigh),
		"executive_summary": "s", "technical_description": "t", "recommendation": "r",
		"verification_status": string(domain.VerificationFixed),
	}
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, createBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingResponse](t, rec)
	if created.VerificationStatus != string(domain.VerificationOpen) {
		t.Fatalf("VerificationStatus after create with a smuggled field = %q, want open", created.VerificationStatus)
	}

	// 2. PATCH the finding working copy, smuggling the field again -- the exact case the task
	// names by name.
	rec = doRequest(t, mux, http.MethodPatch, "/findings/"+created.ID, &admin, map[string]any{
		"title": "T renamed", "verification_status": string(domain.VerificationFixed),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
	}
	afterPatch := decodeBody[findingResponse](t, rec)
	if afterPatch.VerificationStatus != string(domain.VerificationOpen) {
		t.Fatalf("VerificationStatus after a PATCH smuggling the field = %q, want it still open", afterPatch.VerificationStatus)
	}

	// 3. PUT disposition, smuggling the field.
	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/disposition", &admin, map[string]any{
		"disposition": string(domain.DispositionNone), "verification_status": string(domain.VerificationFixed),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("disposition status = %d, body = %s", rec.Code, rec.Body.String())
	}
	afterDisposition := decodeBody[findingResponse](t, rec)
	if afterDisposition.VerificationStatus != string(domain.VerificationOpen) {
		t.Fatalf("VerificationStatus after a disposition PUT smuggling the field = %q, want it still open", afterDisposition.VerificationStatus)
	}

	// 4. POST a retest, smuggling a *decoy* value opposite of what the real result must derive to:
	// result is effective (derives to fixed), but the body also claims verification_status: open.
	// If the smuggled field had any effect, this would read back open; the real derivation wins.
	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/retests", &admin, map[string]any{
		"performed_on": "2026-06-01", "result": string(domain.RetestEffective),
		"verification_status": string(domain.VerificationOpen),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create retest status = %d, body = %s", rec.Code, rec.Body.String())
	}
	afterRetest := decodeBody[retestActionResponse](t, rec)
	if afterRetest.VerificationStatus != string(domain.VerificationFixed) {
		t.Fatalf("VerificationStatus after an effective retest (with a contradicting smuggled field) = %q, want fixed", afterRetest.VerificationStatus)
	}

	// 5. PATCH the retest (correct it), smuggling a decoy value again: changing result to
	// ineffective, with no earlier effective retest in the (now cleared) history, must derive to
	// open, regardless of the smuggled "partially_fixed" claim.
	rec = doRequest(t, mux, http.MethodPatch, "/retests/"+afterRetest.Retest.ID, &admin, map[string]any{
		"performed_on": "2026-06-01", "result": string(domain.RetestIneffective),
		"verification_status": string(domain.VerificationPartiallyFixed),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update retest status = %d, body = %s", rec.Code, rec.Body.String())
	}
	afterCorrection := decodeBody[retestActionResponse](t, rec)
	if afterCorrection.VerificationStatus != string(domain.VerificationOpen) {
		t.Fatalf("VerificationStatus after correcting the only retest to ineffective (with a contradicting smuggled field) = %q, want open",
			afterCorrection.VerificationStatus)
	}
}
