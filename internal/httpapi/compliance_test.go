package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/report"
	"github.com/mentesan/peart/internal/store"
)

// ---------------------------------------------------------------------------------------------
// GET/PUT/DELETE compliance controls and overrides
// ---------------------------------------------------------------------------------------------

func TestGetFindingComplianceControlsEmptyByDefault(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/compliance-controls", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[findingComplianceControlsResponse](t, rec)
	if len(got.Controls) != 0 || len(got.Overrides) != 0 {
		t.Errorf("Controls/Overrides = %+v/%+v, want both empty for a finding with no links or curation",
			got.Controls, got.Overrides)
	}
}

func TestPutComplianceOverrideAddFullCycle(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/compliance-overrides", &admin,
		map[string]any{
			"framework": "NIST-800-53", "control": "SC-8", "op": "add",
			"relation": "mitigates", "confidence": "high",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	after := decodeBody[findingComplianceControlsResponse](t, rec)
	if len(after.Controls) != 1 || after.Controls[0].ControlID != "SC-8" || !after.Controls[0].Curated {
		t.Fatalf("Controls = %+v, want exactly one curated SC-8 control", after.Controls)
	}
	if len(after.Overrides) != 1 || after.Overrides[0].Control != "SC-8" {
		t.Fatalf("Overrides = %+v, want exactly one SC-8 row", after.Overrides)
	}
	overrideID := after.Overrides[0].ID
	if overrideID == "" {
		t.Fatal("Overrides[0].ID is empty, want it set")
	}
	if after.Overrides[0].CreatedBy == nil || *after.Overrides[0].CreatedBy != admin.UserID {
		t.Errorf("Overrides[0].CreatedBy = %v, want %q", after.Overrides[0].CreatedBy, admin.UserID)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/findings/"+created.ID+"/compliance-overrides/"+overrideID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/compliance-controls", &admin, nil)
	final := decodeBody[findingComplianceControlsResponse](t, rec)
	if len(final.Controls) != 0 || len(final.Overrides) != 0 {
		t.Errorf("Controls/Overrides after DELETE = %+v/%+v, want both empty again", final.Controls, final.Overrides)
	}
}

func TestPutComplianceOverrideValidation(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	tests := []struct {
		name string
		body map[string]any
	}{
		{"unknown framework", map[string]any{
			"framework": "ISO-27001", "control": "SC-8", "op": "add", "relation": "mitigates", "confidence": "high",
		}},
		{"malformed control id", map[string]any{
			"framework": "NIST-800-53", "control": "not-a-control", "op": "add",
			"relation": "mitigates", "confidence": "high",
		}},
		{"unknown op", map[string]any{
			"framework": "NIST-800-53", "control": "SC-8", "op": "bogus", "relation": "mitigates", "confidence": "high",
		}},
		{"add missing relation", map[string]any{
			"framework": "NIST-800-53", "control": "SC-8", "op": "add", "confidence": "high",
		}},
		{"remove carries relation", map[string]any{
			"framework": "NIST-800-53", "control": "SC-8", "op": "remove", "relation": "mitigates",
		}},
		{"conditional confidence without condition", map[string]any{
			"framework": "NIST-800-53", "control": "SC-8", "op": "add", "relation": "mitigates", "confidence": "conditional",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/compliance-overrides", &admin, tt.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestPutComplianceOverrideRemoveDoesNotRequireRelation(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/compliance-overrides", &admin,
		map[string]any{"framework": "NIST-800-53", "control": "AC-3", "op": "remove"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestComplianceControlRoutesNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	body := map[string]any{
		"framework": "NIST-800-53", "control": "SC-8", "op": "add", "relation": "mitigates", "confidence": "high",
	}
	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/compliance-controls", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET status = %d, want 404", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/compliance-overrides", &nonMember, body)
	if rec.Code != http.StatusNotFound {
		t.Errorf("PUT status = %d, want 404", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodDelete, "/findings/"+created.ID+"/compliance-overrides/bogus-id", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("DELETE status = %d, want 404", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// GET /reports/{reportId}/compliance-review
// ---------------------------------------------------------------------------------------------

func TestComplianceReviewHandlerListsManifestFindingsWithCuration(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	ctx := context.Background()
	findings, err := st.ListFindings(ctx, fx.engagement.ID, store.FindingFilter{}, "", "", 10)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("len(findings) = %d, want 1 (newReportsTestFixture's own)", len(findings))
	}
	findingID := findings[0].ID

	rec := doRequest(t, mux, http.MethodPut, "/findings/"+findingID+"/compliance-overrides", &admin,
		map[string]any{
			"framework": "NIST-800-53", "control": "SC-8", "op": "add", "relation": "mitigates", "confidence": "high",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT compliance-overrides status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("submit status = %d, body = %s", rec.Code, rec.Body.String())
	}
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close()

	rec = doRequest(t, mux, http.MethodGet, "/reports/"+submitted.ID+"/compliance-review", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("compliance-review status = %d, body = %s", rec.Code, rec.Body.String())
	}
	review := decodeBody[[]complianceReviewFindingResponse](t, rec)
	if len(review) != 1 {
		t.Fatalf("len(review) = %d, want 1", len(review))
	}
	if review[0].FindingID != findingID {
		t.Errorf("review[0].FindingID = %q, want %q", review[0].FindingID, findingID)
	}
	if len(review[0].Controls) != 1 || review[0].Controls[0].ControlID != "SC-8" || !review[0].Controls[0].Curated {
		t.Fatalf("review[0].Controls = %+v, want exactly one curated SC-8 control", review[0].Controls)
	}

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	rec = doRequest(t, mux, http.MethodGet, "/reports/"+submitted.ID+"/compliance-review", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("non-member status = %d, want 404", rec.Code)
	}
}
