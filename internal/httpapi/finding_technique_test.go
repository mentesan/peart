// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// findingTechniqueRoutesFixture is an engagement with the bundled methodology adopted, one asset and
// one finding, plus two real (step, technique) pairs from that methodology to link it to.
type findingTechniqueRoutesFixture struct {
	st           *store.Store
	mux          *http.ServeMux
	admin        Actor
	engagementID string
	findingID    string
	stepID       string
	techniqueID  string
	otherStepID  string
	otherTechID  string
}

func setupFindingTechniqueRoutes(t *testing.T) findingTechniqueRoutesFixture {
	t.Helper()
	ctx := context.Background()
	st := newTestStore(t)
	mux := newTestMux(t, st)

	if _, err := store.ImportBundledTechniques(ctx, st); err != nil {
		t.Fatalf("ImportBundledTechniques: %v", err)
	}
	if _, err := store.ImportBundledMethodologies(ctx, st); err != nil {
		t.Fatalf("ImportBundledMethodologies: %v", err)
	}
	m, err := st.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}

	client := mustCreateTestClient(t, st)
	engagement, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: client.ID, Title: "Link routes"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	if err := st.BindEngagementMethodology(ctx, engagement.ID, m.ID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	asset, err := st.CreateAsset(ctx, engagement.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	finding, err := st.CreateFinding(ctx, engagement.ID, store.FindingInput{
		AssetID: asset.ID, Title: "Linked by route", Severity: domain.SeverityMedium,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	f := findingTechniqueRoutesFixture{
		st: st, mux: mux, admin: adminActor(), engagementID: engagement.ID, findingID: finding.ID,
	}
	// Two pairs from two different steps, where the second step does not run the first technique.
	// That is what gives the tests below a pair the methodology genuinely does not have -- the first
	// technique under the second step -- without inventing an id that no row anywhere would match.
	f.stepID, f.techniqueID = m.Steps[0].ID, m.Steps[0].Techniques[0].TechniqueID
	for _, step := range m.Steps[1:] {
		runsIt := false
		for _, tech := range step.Techniques {
			if tech.TechniqueID == f.techniqueID {
				runsIt = true
			}
		}
		if !runsIt && len(step.Techniques) > 0 {
			f.otherStepID, f.otherTechID = step.ID, step.Techniques[0].TechniqueID
			return f
		}
	}
	t.Fatalf("no second step that does not run the first step's own technique")
	return f
}

// TestFindingTechniqueRoutesLinkListUnlink walks the three routes the way the editor will: nothing
// linked, link one, see it listed with its technique and step resolved, unlink it, see it gone.
func TestFindingTechniqueRoutesLinkListUnlink(t *testing.T) {
	f := setupFindingTechniqueRoutes(t)
	path := "/findings/" + f.findingID + "/techniques"

	rec := doRequest(t, f.mux, http.MethodGet, path, &f.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[[]findingTechniqueResponse](t, rec); len(got) != 0 {
		t.Fatalf("links on a fresh finding = %+v, want none", got)
	}

	rec = doRequest(t, f.mux, http.MethodPost, path, &f.admin, map[string]any{
		"technique_id": f.techniqueID, "methodology_step_id": f.stepID,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("link status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingTechniqueResponse](t, rec)
	if created.TechniqueID != f.techniqueID || created.MethodologyStepID != f.stepID {
		t.Errorf("created link = %+v, want the pair that was posted", created)
	}
	if created.Position != 0 {
		t.Errorf("created link position = %d, want 0 (the first link is primary)", created.Position)
	}
	if created.TechniqueTitle == "" || created.StepTitle == "" || created.TechniqueExternalID == "" {
		t.Errorf("created link = %+v, want the technique and step resolved, not ids alone", created)
	}

	rec = doRequest(t, f.mux, http.MethodGet, path, &f.admin, nil)
	list := decodeBody[[]findingTechniqueResponse](t, rec)
	if len(list) != 1 || list[0].TechniqueID != f.techniqueID {
		t.Fatalf("list after linking = %+v, want the one link", list)
	}

	// Smoke test that the route reaches the store's own coverage rule; what that rule does in every
	// case is store_test's own business (task FINAL-1), not this file's.
	coverage, err := f.st.GetExecutionCoverage(context.Background(), f.engagementID, "")
	if err != nil {
		t.Fatalf("GetExecutionCoverage: %v", err)
	}
	var lit bool
	for _, c := range coverage {
		if c.MethodologyStepID == f.stepID && c.TechniqueID == f.techniqueID &&
			c.Status == domain.CoverageTestedWithFinding {
			lit = true
		}
	}
	if !lit {
		t.Error("linking through the route did not light the coverage cell")
	}

	rec = doRequest(t, f.mux, http.MethodDelete,
		path+"/"+f.techniqueID+"?methodology_step_id="+f.stepID, &f.admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("unlink status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, f.mux, http.MethodGet, path, &f.admin, nil)
	if got := decodeBody[[]findingTechniqueResponse](t, rec); len(got) != 0 {
		t.Errorf("links after unlinking = %+v, want none", got)
	}
}

// TestFindingTechniqueRoutesRefusals covers every way the API says no, since each of them is a
// different thing going wrong and a caller has to be able to tell them apart.
func TestFindingTechniqueRoutesRefusals(t *testing.T) {
	f := setupFindingTechniqueRoutes(t)
	path := "/findings/" + f.findingID + "/techniques"

	t.Run("duplicate link is a conflict", func(t *testing.T) {
		body := map[string]any{"technique_id": f.otherTechID, "methodology_step_id": f.otherStepID}
		if rec := doRequest(t, f.mux, http.MethodPost, path, &f.admin, body); rec.Code != http.StatusCreated {
			t.Fatalf("first link status = %d, body = %s", rec.Code, rec.Body.String())
		}
		rec := doRequest(t, f.mux, http.MethodPost, path, &f.admin, body)
		if rec.Code != http.StatusConflict {
			t.Fatalf("second link status = %d, want 409, body = %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("missing fields are field errors", func(t *testing.T) {
		rec := doRequest(t, f.mux, http.MethodPost, path, &f.admin, map[string]any{})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
		}
		prob := decodeBody[Problem](t, rec)
		if len(prob.Errors) != 2 {
			t.Errorf("Errors = %+v, want one for each missing field", prob.Errors)
		}
	})

	// The pair itself is checked against the methodology: a technique the named step does not run
	// would light a coverage cell the plan has no room for, so the server refuses it whatever the
	// interface offered.
	t.Run("a technique the step does not run is refused", func(t *testing.T) {
		rec := doRequest(t, f.mux, http.MethodPost, path, &f.admin, map[string]any{
			"technique_id": f.techniqueID, "methodology_step_id": f.otherStepID,
		})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
		}
		prob := decodeBody[Problem](t, rec)
		if len(prob.Errors) != 1 || prob.Errors[0].Field != "technique_id" {
			t.Errorf("Errors = %+v, want one on technique_id", prob.Errors)
		}
	})

	t.Run("unlink without the step is a field error", func(t *testing.T) {
		rec := doRequest(t, f.mux, http.MethodDelete, path+"/"+f.techniqueID, &f.admin, nil)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("unlinking what is not linked is a 404", func(t *testing.T) {
		rec := doRequest(t, f.mux, http.MethodDelete,
			path+"/"+f.techniqueID+"?methodology_step_id="+f.stepID, &f.admin, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("an unknown finding is a 404", func(t *testing.T) {
		rec := doRequest(t, f.mux, http.MethodGet, "/findings/01NOSUCHFINDING000000000/techniques", &f.admin, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
		}
	})
}

// TestListFindingsIncludesTechniqueCount is task FINDINGS-REDESIGN's own required proof at the HTTP
// layer: GET /engagements/{id}/findings carries technique_count for a finding with linked
// techniques, and a finding with none gets zero rather than an absent field.
// internal/store's own TestTechniqueCountsByFinding already proves the aggregation itself is
// correct; this only proves the handler actually serializes it.
func TestListFindingsIncludesTechniqueCount(t *testing.T) {
	f := setupFindingTechniqueRoutes(t)
	ctx := context.Background()

	if _, err := f.st.LinkTechnique(ctx, f.findingID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique (first): %v", err)
	}
	if _, err := f.st.LinkTechnique(ctx, f.findingID, f.otherTechID, f.otherStepID); err != nil {
		t.Fatalf("LinkTechnique (second): %v", err)
	}
	empty, err := f.st.CreateFinding(ctx, f.engagementID, store.FindingInput{
		AssetID: mustCreateTestAsset(t, f.st, f.engagementID).ID, Title: "No techniques", Severity: domain.SeverityLow,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding (empty): %v", err)
	}

	rec := doRequest(t, f.mux, http.MethodGet, "/engagements/"+f.engagementID+"/findings", &f.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[findingListItemResponse]](t, rec)

	var withLinks, withoutLinks *findingListItemResponse
	for i := range page.Items {
		switch page.Items[i].ID {
		case f.findingID:
			withLinks = &page.Items[i]
		case empty.ID:
			withoutLinks = &page.Items[i]
		}
	}
	if withLinks == nil || withoutLinks == nil {
		t.Fatalf("items = %+v, want both %s and %s", page.Items, f.findingID, empty.ID)
	}
	if withLinks.TechniqueCount != 2 {
		t.Errorf("withLinks.technique_count = %d, want 2", withLinks.TechniqueCount)
	}
	if withoutLinks.TechniqueCount != 0 {
		t.Errorf("withoutLinks.technique_count = %d, want 0", withoutLinks.TechniqueCount)
	}
}
