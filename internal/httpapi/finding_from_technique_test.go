// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"testing"
)

// TestCreateFindingFromTechnique is HTTP-4's own required proof: the route reaches
// store.CreateFindingFromTechnique and the response is the same full Finding shape
// GET /findings/{findingId} returns, with the three technique-origin fields populated -- proving
// finding.go's newFindingResponse extension (task HTTP-4's own prerequisite, since
// FINDING-READ-EXPOSURE never wired them into the HTTP layer) actually reaches the wire.
func TestCreateFindingFromTechnique(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodPost, "/engagements/"+f.engagementID+"/findings/from-technique", &f.admin,
		map[string]any{
			"asset_id": f.assetID, "methodology_step_id": f.stepID, "technique_id": f.techniqueID,
			"title": "SQL injection on login", "severity": "high",
		})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[findingResponse](t, rec)
	if got.ID == "" || got.AssetID != f.assetID {
		t.Fatalf("got = %+v", got)
	}
	if got.OriginTechniqueID == nil || *got.OriginTechniqueID != f.techniqueID {
		t.Errorf("origin_technique_id = %v, want %s", got.OriginTechniqueID, f.techniqueID)
	}
	if got.OriginStepID == nil || *got.OriginStepID != f.stepID {
		t.Errorf("origin_step_id = %v, want %s", got.OriginStepID, f.stepID)
	}
	// technique_snapshot is gone from this response with task FINAL-1: the finding records which
	// technique it covers, as a link, and that technique's own text is read live where it is shown.
	// The link itself is store-level here; the route that exposes it is FINAL-2's.

	listRec := doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/execution-coverage?asset_id="+f.assetID, &f.admin, nil)
	list := decodeBody[executionCoverageListResponse](t, listRec)
	if len(list.Items) != 1 || list.Items[0].Status != "tested_with_finding" {
		t.Fatalf("execution coverage = %+v, want one tested_with_finding row", list.Items)
	}
}

func TestCreateFindingFromTechniqueMissingRequiredFields(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodPost, "/engagements/"+f.engagementID+"/findings/from-technique", &f.admin,
		map[string]any{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if len(prob.Errors) != 5 {
		t.Fatalf("errors = %+v, want asset_id, title, severity, methodology_step_id and technique_id all flagged",
			prob.Errors)
	}
}

func TestCreateFindingFromTechniqueInvalidSeverity(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodPost, "/engagements/"+f.engagementID+"/findings/from-technique", &f.admin,
		map[string]any{
			"asset_id": f.assetID, "methodology_step_id": f.stepID, "technique_id": f.techniqueID,
			"title": "SQL injection on login", "severity": "catastrophic",
		})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if len(prob.Errors) != 1 || prob.Errors[0].Field != "severity" {
		t.Fatalf("errors = %+v, want severity flagged", prob.Errors)
	}
}

func TestCreateFindingFromTechniqueNonexistentTechnique(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodPost, "/engagements/"+f.engagementID+"/findings/from-technique", &f.admin,
		map[string]any{
			"asset_id": f.assetID, "methodology_step_id": f.stepID, "technique_id": "no-such-technique",
			"title": "SQL injection on login", "severity": "high",
		})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateFindingFromTechniqueAssetOutsideEngagement(t *testing.T) {
	f := setupExecutionFixture(t)
	other := mustCreateTestEngagement(t, f.st)
	otherAsset := mustCreateTestAsset(t, f.st, other.ID)

	rec := doRequest(t, f.mux, http.MethodPost, "/engagements/"+f.engagementID+"/findings/from-technique", &f.admin,
		map[string]any{
			"asset_id": otherAsset.ID, "methodology_step_id": f.stepID, "technique_id": f.techniqueID,
			"title": "SQL injection on login", "severity": "high",
		})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateFindingFromTechniqueRequiresAuthentication(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodPost, "/engagements/"+f.engagementID+"/findings/from-technique", nil,
		map[string]any{
			"asset_id": f.assetID, "methodology_step_id": f.stepID, "technique_id": f.techniqueID,
			"title": "SQL injection on login", "severity": "high",
		})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestFindingFromTechniqueDefaults(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/findings/from-technique/defaults?technique_ref="+f.techniqueID, &f.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[findingDefaultsResponse](t, rec)
	if got.Title == "" {
		t.Fatalf("got = %+v, want a populated title", got)
	}
}

func TestFindingFromTechniqueDefaultsRequiresTechniqueRef(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/findings/from-technique/defaults", &f.admin, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if len(prob.Errors) != 1 || prob.Errors[0].Field != "technique_ref" {
		t.Fatalf("errors = %+v, want technique_ref flagged", prob.Errors)
	}
}

func TestFindingFromTechniqueDefaultsNonexistentTechnique(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/findings/from-technique/defaults?technique_ref=no-such-technique",
		&f.admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestFindingFromTechniqueDefaultsRequiresAuthentication(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/findings/from-technique/defaults?technique_ref="+f.techniqueID, nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
