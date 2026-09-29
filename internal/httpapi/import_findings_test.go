// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

func mustCreateTestEngagementForClient(t *testing.T, st *store.Store, clientID, title string) store.Engagement {
	t.Helper()
	e, err := st.CreateEngagement(context.Background(), store.EngagementInput{ClientID: clientID, Title: title})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	return e
}

func mustCreateTestAssetNamed(t *testing.T, st *store.Store, engagementID, name string) store.Asset {
	t.Helper()
	a, err := st.CreateAsset(context.Background(), engagementID,
		store.AssetInput{Name: name, Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	return a
}

// TestImportFindings is task CLONE-B1's own required proof at the HTTP layer: the route reaches
// store.ImportFindingsForRetest and returns 200 with the imported finding -- internal/store's own
// engagement_import_findings_test.go already proves what actually gets copied and reset; this
// proves the handler wires request and response through correctly.
func TestImportFindings(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	// A real user_account row, not the bare adminActor(): a successful import writes created_by,
	// which references user_account with a real foreign key.
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	client := mustCreateTestClient(t, st)
	source := mustCreateTestEngagementForClient(t, st, client.ID, "Source engagement")
	target := mustCreateTestEngagementForClient(t, st, client.ID, "Target engagement")
	sourceAsset := mustCreateTestAssetNamed(t, st, source.ID, "app.example.com")
	mustCreateTestAssetNamed(t, st, target.ID, "app.example.com")
	finding := mustCreateTestFinding(t, st, source.ID, sourceAsset.ID)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+target.ID+"/import-findings", &admin, map[string]any{
		"source_engagement_id": source.ID,
		"finding_ids":          []string{finding.ID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[importFindingsResponse](t, rec)
	if len(got.Skipped) != 0 {
		t.Errorf("skipped = %+v, want none", got.Skipped)
	}
	if len(got.Imported) != 1 {
		t.Fatalf("len(imported) = %d, want 1", len(got.Imported))
	}
	if got.Imported[0].ID == finding.ID {
		t.Error("imported finding id equals the source finding's own id, want a new one")
	}
	if got.Imported[0].EngagementID != target.ID {
		t.Errorf("imported finding engagement_id = %q, want the target %q", got.Imported[0].EngagementID, target.ID)
	}
}

// TestImportFindingsSkipsUnmatchedAsset proves a finding whose asset has no name match in the
// target comes back in the response's own skipped list, with a reason, and 200 -- not an error
// status: a partial import is still a successful call.
func TestImportFindingsSkipsUnmatchedAsset(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	client := mustCreateTestClient(t, st)
	source := mustCreateTestEngagementForClient(t, st, client.ID, "Source engagement")
	target := mustCreateTestEngagementForClient(t, st, client.ID, "Target engagement")
	sourceAsset := mustCreateTestAssetNamed(t, st, source.ID, "No Match In Target")
	finding := mustCreateTestFinding(t, st, source.ID, sourceAsset.ID)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+target.ID+"/import-findings", &admin, map[string]any{
		"source_engagement_id": source.ID,
		"finding_ids":          []string{finding.ID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[importFindingsResponse](t, rec)
	if len(got.Imported) != 0 {
		t.Errorf("imported = %+v, want none", got.Imported)
	}
	if len(got.Skipped) != 1 || got.Skipped[0].FindingID != finding.ID || got.Skipped[0].Reason == "" {
		t.Fatalf("skipped = %+v, want exactly one entry naming %s with a non-empty reason", got.Skipped, finding.ID)
	}
}

// TestImportFindingsDifferentClientRefused proves the same-client rule reaches the client as a 422,
// not a 500 leaking an internal store error.
func TestImportFindingsDifferentClientRefused(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	clientA := mustCreateTestClient(t, st)
	clientB, err := st.CreateClient(context.Background(),
		store.ClientInput{LegalName: "Other Ltda.", DisplayName: "Other"})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	source := mustCreateTestEngagementForClient(t, st, clientA.ID, "Source engagement")
	target := mustCreateTestEngagementForClient(t, st, clientB.ID, "Target engagement")
	asset := mustCreateTestAssetNamed(t, st, source.ID, "app.example.com")
	finding := mustCreateTestFinding(t, st, source.ID, asset.ID)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+target.ID+"/import-findings", &admin, map[string]any{
		"source_engagement_id": source.ID,
		"finding_ids":          []string{finding.ID},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestImportFindingsDeniedWithoutSourceScope proves a pentester who can see the target but not the
// source is refused -- the same negation-by-default 404 requireEngagement already gives every other
// engagement-scoped route, applied here to the source named in the request body, not only the
// target named in the path.
func TestImportFindingsDeniedWithoutSourceScope(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	// A real user_account row: the admin's own follow-up request below actually imports, writing
	// created_by, which references user_account with a real foreign key.
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	client := mustCreateTestClient(t, st)
	source := mustCreateTestEngagementForClient(t, st, client.ID, "Source engagement")
	target := mustCreateTestEngagementForClient(t, st, client.ID, "Target engagement")
	asset := mustCreateTestAssetNamed(t, st, source.ID, "app.example.com")
	finding := mustCreateTestFinding(t, st, source.ID, asset.ID)

	// A member of the target only -- not the source.
	pentester := pentesterActor(memberOf(target.ID))
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+target.ID+"/import-findings", &pentester, map[string]any{
		"source_engagement_id": source.ID,
		"finding_ids":          []string{finding.ID},
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}

	// The same request, an admin actor, must succeed -- proving the 404 above was really about
	// scope, not some other problem with the fixture.
	rec = doRequest(t, mux, http.MethodPost, "/engagements/"+target.ID+"/import-findings", &admin, map[string]any{
		"source_engagement_id": source.ID,
		"finding_ids":          []string{finding.ID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("admin status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
}

// TestImportFindingsDeniedWithoutTargetScope is the mirror of the source-scope test: a pentester who
// can see the source but not the target is refused too.
func TestImportFindingsDeniedWithoutTargetScope(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	client := mustCreateTestClient(t, st)
	source := mustCreateTestEngagementForClient(t, st, client.ID, "Source engagement")
	target := mustCreateTestEngagementForClient(t, st, client.ID, "Target engagement")
	asset := mustCreateTestAssetNamed(t, st, source.ID, "app.example.com")
	finding := mustCreateTestFinding(t, st, source.ID, asset.ID)

	pentester := pentesterActor(memberOf(source.ID))
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+target.ID+"/import-findings", &pentester, map[string]any{
		"source_engagement_id": source.ID,
		"finding_ids":          []string{finding.ID},
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}
