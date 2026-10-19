// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"reflect"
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

// TestVerificationStatusIsNeverClientWritable proves CLAUDE.md invariant 9 by its cause and not by
// its old symptom. verification_status is derived, written only by the retest service, and no
// request body may reach it.
//
// It used to prove that by smuggling the field into four bodies and asserting the value came back
// unchanged, which worked because an undeclared field was dropped in silence. Since task
// THE-BODY-IS-REFUSED-WHEN-IT-CARRIES-WHAT-NOBODY-DECLARED such a body is refused, and rewriting the
// test to assert the 422 would have been a worse test: it would pass with verification_status
// declared on the struct and written to the database, as long as some other field were unknown.
//
// So there are three arms. The first says what a caller now experiences. The second is the
// invariant, read off the declarations by reflection, and it fails the day somebody adds the field
// to a request type, with the strictness on or off. The third keeps the property the old decoy step
// proved -- that the value comes from the retest recorded, not from anything a caller said -- now by
// the legitimate route, because smuggling is no longer expressible over HTTP.
func TestVerificationStatusIsNeverClientWritable(t *testing.T) {
	const protected = "verification_status"

	t.Run("every route refuses a body carrying it", func(t *testing.T) {
		st := newTestStore(t)
		mux := newTestMux(t, st)
		e := mustCreateTestEngagement(t, st)
		a := mustCreateTestAsset(t, st, e.ID)
		admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
		f := mustCreateFindingForRetest(t, mux, e.ID, a.ID, admin)

		assertSmuggledFieldIsRefused(t, doRequest(t, mux, http.MethodPost,
			"/engagements/"+e.ID+"/findings", &admin, map[string]any{
				"asset_id": a.ID, "title": "T", "severity": string(domain.SeverityHigh),
				protected: string(domain.VerificationFixed),
			}), "POST /engagements/{id}/findings", protected)

		assertSmuggledFieldIsRefused(t, doRequest(t, mux, http.MethodPatch,
			"/findings/"+f.ID, &admin, map[string]any{
				"title": "T renamed", protected: string(domain.VerificationFixed),
			}), "PATCH /findings/{id}", protected)

		assertSmuggledFieldIsRefused(t, doRequest(t, mux, http.MethodPut,
			"/findings/"+f.ID+"/disposition", &admin, map[string]any{
				"disposition": string(domain.DispositionNone), protected: string(domain.VerificationFixed),
			}), "PUT /findings/{id}/disposition", protected)

		assertSmuggledFieldIsRefused(t, doRequest(t, mux, http.MethodPost,
			"/findings/"+f.ID+"/retests", &admin, map[string]any{
				"performed_on": "2026-06-01", "result": string(domain.RetestEffective),
				protected: string(domain.VerificationOpen),
			}), "POST /findings/{id}/retests", protected)
	})

	t.Run("no request type declares it", func(t *testing.T) {
		assertNoJSONTagNamed(t, protected, map[string]reflect.Type{
			"findingBody (POST /engagements/{id}/findings)":   reflect.TypeOf(findingBody{}),
			"findingPatch (PATCH /findings/{id})":             reflect.TypeOf(findingPatch{}),
			"dispositionBody (PUT .../disposition)":           reflect.TypeOf(dispositionBody{}),
			"retestBody (POST .../retests, PATCH /retests/x)": reflect.TypeOf(retestBody{}),
		})
	})

	t.Run("the value derives from the retest recorded", func(t *testing.T) {
		st := newTestStore(t)
		mux := newTestMux(t, st)
		e := mustCreateTestEngagement(t, st)
		a := mustCreateTestAsset(t, st, e.ID)
		admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
		f := mustCreateFindingForRetest(t, mux, e.ID, a.ID, admin)
		if f.VerificationStatus != string(domain.VerificationOpen) {
			t.Fatalf("a fresh finding reads %q, want open", f.VerificationStatus)
		}

		rec := doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/retests", &admin, map[string]any{
			"performed_on": "2026-06-01", "result": string(domain.RetestEffective),
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create retest status = %d, body = %s", rec.Code, rec.Body.String())
		}
		effective := decodeBody[retestActionResponse](t, rec)
		if effective.VerificationStatus != string(domain.VerificationFixed) {
			t.Fatalf("an effective retest derived %q, want fixed", effective.VerificationStatus)
		}

		// Correcting the only retest to ineffective leaves no effective retest in the history, so
		// the derivation has to walk back to open. A status copied from anywhere but the recorded
		// retests would stay at fixed here.
		rec = doRequest(t, mux, http.MethodPatch, "/retests/"+effective.Retest.ID, &admin, map[string]any{
			"performed_on": "2026-06-01", "result": string(domain.RetestIneffective),
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("update retest status = %d, body = %s", rec.Code, rec.Body.String())
		}
		corrected := decodeBody[retestActionResponse](t, rec)
		if corrected.VerificationStatus != string(domain.VerificationOpen) {
			t.Errorf("after correcting the only retest to ineffective the status is %q, want open:"+
				" the value has to be recomputed from the retests on record", corrected.VerificationStatus)
		}
	})
}

// mustCreateFindingForRetest creates one finding with a clean body, for the arms that need a
// subject rather than a refusal.
func mustCreateFindingForRetest(
	t *testing.T, mux *http.ServeMux, engagementID, assetID string, admin Actor,
) findingResponse {
	t.Helper()
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+engagementID+"/findings", &admin,
		map[string]any{
			"asset_id": assetID, "title": "T", "severity": string(domain.SeverityHigh),
			"executive_summary": "s", "technical_description": "t", "recommendation": "r",
		})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create finding status = %d, body = %s", rec.Code, rec.Body.String())
	}
	return decodeBody[findingResponse](t, rec)
}
