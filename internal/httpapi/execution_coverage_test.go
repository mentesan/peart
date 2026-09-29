// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// executionFixture is every test below's shared starting point: a Store with the bundled
// technique/methodology catalogue imported, a real engagement and asset, the bundled methodology
// bound to the engagement, and one (step, technique) pair from it to write coverage against.
type executionFixture struct {
	st           *store.Store
	mux          *http.ServeMux
	engagementID string
	assetID      string
	stepID       string
	techniqueID  string
	admin        Actor
}

func setupExecutionFixture(t *testing.T) executionFixture {
	t.Helper()
	ctx := context.Background()
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	// Named explicitly (task WSTG-METHODOLOGY added a second bundled methodology,
	// owasp-wstg, which sorts before peart-web-baseline in ListMethodologies' own ORDER BY slug):
	// this fixture has always meant the baseline, not "whichever bundled methodology sorts first."
	detail, err := st.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if err := st.BindEngagementMethodology(ctx, e.ID, detail.ID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	var stepID, techniqueID string
	for _, s := range detail.Steps {
		if len(s.Techniques) > 0 {
			stepID = s.ID
			techniqueID = s.Techniques[0].TechniqueID
			break
		}
	}
	if stepID == "" || techniqueID == "" {
		t.Fatalf("no step with a technique link found in %+v", detail)
	}

	return executionFixture{
		st: st, mux: mux, engagementID: e.ID, assetID: a.ID, stepID: stepID, techniqueID: techniqueID, admin: admin,
	}
}

func TestListExecutionCoverageEmpty(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/execution-coverage?asset_id="+f.assetID, &f.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[executionCoverageListResponse](t, rec)
	if len(got.Items) != 0 {
		t.Fatalf("items = %+v, want none: nothing written yet", got.Items)
	}
}

func TestListExecutionCoverageRequiresAssetID(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodGet, "/engagements/"+f.engagementID+"/execution-coverage", &f.admin, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if len(prob.Errors) != 1 || prob.Errors[0].Field != "asset_id" {
		t.Fatalf("errors = %+v, want asset_id flagged", prob.Errors)
	}
}

func TestListExecutionCoverageRequiresAuthentication(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/execution-coverage?asset_id="+f.assetID, nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestSetExecutionCoverage(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodPut, "/engagements/"+f.engagementID+"/execution-coverage", &f.admin,
		map[string]any{
			"asset_id": f.assetID, "methodology_step_id": f.stepID, "technique_id": f.techniqueID,
			"status": "tested_no_finding",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[executionCoverageResponse](t, rec)
	if got.ID == "" || got.AssetID != f.assetID || got.MethodologyStepID != f.stepID || got.TechniqueID != f.techniqueID {
		t.Fatalf("got = %+v", got)
	}
	if got.Status != "tested_no_finding" {
		t.Fatalf("status = %q, want tested_no_finding", got.Status)
	}
	if got.Origin != "manual" {
		t.Errorf("origin = %q, want manual", got.Origin)
	}
	if got.UpdatedBy == nil || *got.UpdatedBy != f.admin.UserID {
		t.Errorf("updated_by = %v, want %s", got.UpdatedBy, f.admin.UserID)
	}

	// GET now reflects it, and does not duplicate the row on a second PUT.
	doRequest(t, f.mux, http.MethodPut, "/engagements/"+f.engagementID+"/execution-coverage", &f.admin,
		map[string]any{
			"asset_id": f.assetID, "methodology_step_id": f.stepID, "technique_id": f.techniqueID,
			"status": "tested_with_finding",
		})
	listRec := doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/execution-coverage?asset_id="+f.assetID, &f.admin, nil)
	list := decodeBody[executionCoverageListResponse](t, listRec)
	if len(list.Items) != 1 {
		t.Fatalf("items = %+v, want 1 (upsert must not duplicate)", list.Items)
	}
	if list.Items[0].Status != "tested_with_finding" {
		t.Errorf("status = %q, want tested_with_finding", list.Items[0].Status)
	}
}

func TestSetExecutionCoverageReasonRequired(t *testing.T) {
	f := setupExecutionFixture(t)

	for _, status := range []string{"not_tested", "not_applicable"} {
		rec := doRequest(t, f.mux, http.MethodPut, "/engagements/"+f.engagementID+"/execution-coverage", &f.admin,
			map[string]any{
				"asset_id": f.assetID, "methodology_step_id": f.stepID, "technique_id": f.techniqueID, "status": status,
			})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%s: code = %d, want 422, body = %s", status, rec.Code, rec.Body.String())
		}
		prob := decodeBody[Problem](t, rec)
		if len(prob.Errors) != 1 || prob.Errors[0].Field != "reason" {
			t.Fatalf("status=%s: errors = %+v, want reason flagged", status, prob.Errors)
		}
	}

	rec := doRequest(t, f.mux, http.MethodPut, "/engagements/"+f.engagementID+"/execution-coverage", &f.admin,
		map[string]any{
			"asset_id": f.assetID, "methodology_step_id": f.stepID, "technique_id": f.techniqueID,
			"status": "not_applicable", "reason": "Out of scope for this asset",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("with reason: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestSetExecutionCoverageInvalidStatus(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodPut, "/engagements/"+f.engagementID+"/execution-coverage", &f.admin,
		map[string]any{
			"asset_id": f.assetID, "methodology_step_id": f.stepID, "technique_id": f.techniqueID,
			"status": "catastrophic",
		})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if len(prob.Errors) != 1 || prob.Errors[0].Field != "status" {
		t.Fatalf("errors = %+v, want status flagged", prob.Errors)
	}
}

func TestSetExecutionCoverageMissingFields(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodPut, "/engagements/"+f.engagementID+"/execution-coverage", &f.admin,
		map[string]any{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if len(prob.Errors) != 4 {
		t.Fatalf("errors = %+v, want asset_id, methodology_step_id, technique_id and status all flagged", prob.Errors)
	}
}

func TestSetExecutionCoverageAssetOutsideEngagement(t *testing.T) {
	f := setupExecutionFixture(t)
	other := mustCreateTestEngagement(t, f.st)
	otherAsset := mustCreateTestAsset(t, f.st, other.ID)

	rec := doRequest(t, f.mux, http.MethodPut, "/engagements/"+f.engagementID+"/execution-coverage", &f.admin,
		map[string]any{
			"asset_id": otherAsset.ID, "methodology_step_id": f.stepID, "technique_id": f.techniqueID,
			"status": "tested_no_finding",
		})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestSetExecutionCoverageRequiresAuthentication(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodPut, "/engagements/"+f.engagementID+"/execution-coverage", nil,
		map[string]any{
			"asset_id": f.assetID, "methodology_step_id": f.stepID, "technique_id": f.techniqueID,
			"status": "tested_no_finding",
		})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestListExecutionCoverageOrder proves the handler preserves the store's own execution order
// (methodology step position) rather than reordering, by writing two rows out of order and
// checking the response comes back ordered by step position.
func TestListExecutionCoverageOrder(t *testing.T) {
	f := setupExecutionFixture(t)
	ctx := context.Background()

	// The same methodology setupExecutionFixture bound to this engagement -- named explicitly, not
	// "whichever bundled methodology sorts first" (see that fixture's own comment).
	detail, err := f.st.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	var withTechniques []store.MethodologyStep
	for _, s := range detail.Steps {
		if len(s.Techniques) > 0 {
			withTechniques = append(withTechniques, s)
		}
	}
	if len(withTechniques) < 2 {
		t.Fatalf("need at least 2 steps with techniques, got %d", len(withTechniques))
	}
	last := withTechniques[len(withTechniques)-1]
	first := withTechniques[0]

	// Write the later step's row first, the earlier step's row second -- reverse of execution order.
	set := func(stepID, techniqueID string) {
		rec := doRequest(t, f.mux, http.MethodPut, "/engagements/"+f.engagementID+"/execution-coverage", &f.admin,
			map[string]any{
				"asset_id": f.assetID, "methodology_step_id": stepID, "technique_id": techniqueID,
				"status": "tested_no_finding",
			})
		if rec.Code != http.StatusOK {
			t.Fatalf("SetExecutionCoverage: status = %d, body = %s", rec.Code, rec.Body.String())
		}
	}
	set(last.ID, last.Techniques[0].TechniqueID)
	set(first.ID, first.Techniques[0].TechniqueID)

	rec := doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/execution-coverage?asset_id="+f.assetID, &f.admin, nil)
	got := decodeBody[executionCoverageListResponse](t, rec)
	if len(got.Items) != 2 {
		t.Fatalf("items = %+v, want 2", got.Items)
	}
	if got.Items[0].MethodologyStepID != first.ID || got.Items[1].MethodologyStepID != last.ID {
		t.Fatalf("items not in execution order: %+v, want first=%s then last=%s", got.Items, first.ID, last.ID)
	}
}

func TestExecutionRollup(t *testing.T) {
	f := setupExecutionFixture(t)
	ctx := context.Background()

	findingID, err := f.st.CreateFindingFromTechnique(ctx, f.engagementID, f.assetID, f.stepID, f.techniqueID,
		store.FindingInput{Title: "Weak transport security", Severity: domain.SeverityHigh}, &f.admin.UserID)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}
	if findingID == "" {
		t.Fatalf("empty finding id")
	}

	rec := doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/execution-rollup?asset_id="+f.assetID, &f.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[executionRollupResponse](t, rec)

	stepEntry, ok := got.ByStep[f.stepID]
	if !ok {
		t.Fatalf("no rollup for step %s in %+v", f.stepID, got.ByStep)
	}
	if stepEntry.Total != 1 || stepEntry.BySeverity["high"] != 1 {
		t.Errorf("step entry = %+v, want total 1, high 1", stepEntry)
	}
	techEntry, ok := got.ByTechnique[f.techniqueID]
	if !ok {
		t.Fatalf("no rollup for technique %s in %+v", f.techniqueID, got.ByTechnique)
	}
	if techEntry.Total != 1 || techEntry.BySeverity["high"] != 1 {
		t.Errorf("technique entry = %+v, want total 1, high 1", techEntry)
	}
	if techEntry.BySeverity["critical"] != 0 {
		t.Errorf("technique entry has a synthesized critical=0 entry: %+v, want the key absent", techEntry.BySeverity)
	}
	if _, has := techEntry.BySeverity["critical"]; has {
		t.Errorf("by_severity has a critical key with no findings; want it absent entirely")
	}
}

func TestExecutionRollupAggregatesAllAssetsWhenAssetIDAbsent(t *testing.T) {
	f := setupExecutionFixture(t)
	ctx := context.Background()
	secondAsset := mustCreateTestAsset(t, f.st, f.engagementID)

	if _, err := f.st.CreateFindingFromTechnique(ctx, f.engagementID, f.assetID, f.stepID, f.techniqueID,
		store.FindingInput{Title: "F1", Severity: domain.SeverityLow}, &f.admin.UserID,
	); err != nil {
		t.Fatalf("CreateFindingFromTechnique (asset 1): %v", err)
	}
	if _, err := f.st.CreateFindingFromTechnique(ctx, f.engagementID, secondAsset.ID, f.stepID, f.techniqueID,
		store.FindingInput{Title: "F2", Severity: domain.SeverityMedium}, &f.admin.UserID,
	); err != nil {
		t.Fatalf("CreateFindingFromTechnique (asset 2): %v", err)
	}

	rec := doRequest(t, f.mux, http.MethodGet, "/engagements/"+f.engagementID+"/execution-rollup", &f.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[executionRollupResponse](t, rec)
	stepEntry := got.ByStep[f.stepID]
	if stepEntry.Total != 2 {
		t.Fatalf("step entry total = %d, want 2 (both assets aggregated)", stepEntry.Total)
	}

	scoped := doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/execution-rollup?asset_id="+f.assetID, &f.admin, nil)
	scopedGot := decodeBody[executionRollupResponse](t, scoped)
	if scopedGot.ByStep[f.stepID].Total != 1 {
		t.Fatalf("scoped step entry total = %d, want 1", scopedGot.ByStep[f.stepID].Total)
	}
}

func TestExecutionRollupRequiresAuthentication(t *testing.T) {
	f := setupExecutionFixture(t)

	rec := doRequest(t, f.mux, http.MethodGet, "/engagements/"+f.engagementID+"/execution-rollup", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
