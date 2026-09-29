// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/store"
)

// newMethodologyTestStore returns a Store already populated by store.ImportBundledTechniques and
// store.ImportBundledMethodologies, in that order -- all three bundled methodologies (peart-web-baseline,
// owasp-wstg as of task WSTG-METHODOLOGY, peart-api as of task PEART-API-METHODOLOGY) reference
// techniques by external_id, so they must be imported after them. Shared fixture every test below
// builds on.
func newMethodologyTestStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	st := newTestStore(t)
	if _, err := store.ImportBundledTechniques(ctx, st); err != nil {
		t.Fatalf("ImportBundledTechniques: %v", err)
	}
	if _, err := store.ImportBundledMethodologies(ctx, st); err != nil {
		t.Fatalf("ImportBundledMethodologies: %v", err)
	}
	return st
}

func TestListMethodologies(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/methodologies", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[methodologyListResponse](t, rec)
	// Three bundled methodologies as of task PEART-API-METHODOLOGY (owasp-wstg, peart-api,
	// peart-web-baseline); checked by membership, not position -- ListMethodologies' own ORDER BY
	// slug puts owasp-wstg first, and nothing about "GET /methodologies lists every bundled
	// methodology" should depend on which one happens to sort first.
	if len(got.Items) != 3 {
		t.Fatalf("len(items) = %d, want 3 (owasp-wstg, peart-api, peart-web-baseline)", len(got.Items))
	}
	slugs := make(map[string]bool, len(got.Items))
	for _, item := range got.Items {
		slugs[item.Slug] = true
	}
	for _, want := range []string{"owasp-wstg", "peart-api", "peart-web-baseline"} {
		if !slugs[want] {
			t.Errorf("items = %+v, want slug %q present", got.Items, want)
		}
	}

	// The store's own order must survive unreordered.
	want, err := st.ListMethodologies(context.Background())
	if err != nil {
		t.Fatalf("ListMethodologies: %v", err)
	}
	if len(want) != len(got.Items) {
		t.Fatalf("store returned %d, handler returned %d", len(want), len(got.Items))
	}
	for i, w := range want {
		if got.Items[i].ID != w.ID {
			t.Fatalf("item %d out of order: got id %s, want %s", i, got.Items[i].ID, w.ID)
		}
		// step_count/technique_count (task METHODOLOGIES-SCREEN-2) must round-trip from the store's
		// own live counts, not silently drop on the way to JSON.
		if got.Items[i].StepCount != w.StepCount || got.Items[i].TechniqueCount != w.TechniqueCount {
			t.Errorf("item %d counts = {%d %d}, want {%d %d} (store's own)",
				i, got.Items[i].StepCount, got.Items[i].TechniqueCount, w.StepCount, w.TechniqueCount)
		}
	}
}

func TestListMethodologiesRequiresAuthentication(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/methodologies", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// detailStepsAndLinksAreOrdered fails t if got's own steps, or any step's own technique links, are
// not strictly increasing by position -- the one property every detail-returning test below shares.
func detailStepsAndLinksAreOrdered(t *testing.T, got methodologyDetailResponse) {
	t.Helper()
	lastStepPos := -1
	for _, st := range got.Steps {
		if st.Position <= lastStepPos {
			t.Errorf("steps not ordered by position: step %q position %d after %d", st.Title, st.Position, lastStepPos)
		}
		lastStepPos = st.Position

		lastLinkPos := -1
		for _, link := range st.Techniques {
			if link.Position <= lastLinkPos {
				t.Errorf("step %q techniques not ordered by position: %+v", st.Title, link)
			}
			lastLinkPos = link.Position
			if link.TechniqueID == "" || link.ExternalID == "" {
				t.Errorf("step %q has an unresolved link: %+v", st.Title, link)
			}
		}
	}
}

func TestGetMethodologyByID(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	// A real, known id: GetMethodology resolves "peart-web-baseline" by slug (resolveMethodologyID's
	// own rule), which is what proves this request's own by-id lookup finds the same row -- not
	// ListMethodologies' own first entry, whose identity depends on slug sort order.
	baseline, err := st.GetMethodology(context.Background(), "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology (by slug, to get a real id): %v", err)
	}
	id := baseline.ID

	rec := doRequest(t, mux, http.MethodGet, "/methodologies/"+id, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[methodologyDetailResponse](t, rec)
	if got.ID != id || got.Slug != "peart-web-baseline" {
		t.Fatalf("got = %+v", got)
	}
	if len(got.Steps) != 11 {
		t.Fatalf("len(steps) = %d, want 11", len(got.Steps))
	}
	detailStepsAndLinksAreOrdered(t, got)
}

func TestGetMethodologyBySlug(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	baseline, err := st.GetMethodology(context.Background(), "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology (by slug, to get a real id): %v", err)
	}
	id := baseline.ID
	want := decodeBody[methodologyDetailResponse](t, doRequest(t, mux, http.MethodGet, "/methodologies/"+id, &admin, nil))

	rec := doRequest(t, mux, http.MethodGet, "/methodologies/peart-web-baseline", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[methodologyDetailResponse](t, rec)
	if got.ID != want.ID || len(got.Steps) != len(want.Steps) {
		t.Fatalf("by slug = %+v, want same as by id = %+v", got, want)
	}
}

func TestGetMethodologyAmbiguousSlug(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	if _, err := st.CreateMethodology(context.Background(), store.MethodologyInput{
		Slug: "shared-slug", Title: "V1", Version: "1.0",
	}); err != nil {
		t.Fatalf("CreateMethodology v1: %v", err)
	}
	if _, err := st.CreateMethodology(context.Background(), store.MethodologyInput{
		Slug: "shared-slug", Title: "V2", Version: "2.0",
	}); err != nil {
		t.Fatalf("CreateMethodology v2: %v", err)
	}

	rec := doRequest(t, mux, http.MethodGet, "/methodologies/shared-slug", &admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
}

func TestGetMethodologyNotFound(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/methodologies/does-not-exist", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestGetMethodologyRequiresAuthentication(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/methodologies/peart-web-baseline", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestGetEngagementMethodologyNotBound(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/methodology", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if prob.Detail == "no such resource" {
		t.Errorf("detail = %q, want a message naming the unbound engagement specifically", prob.Detail)
	}
}

func TestGetEngagementMethodologyRequiresAuthentication(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/methodology", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestBindEngagementMethodology(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	baseline, err := st.GetMethodology(context.Background(), "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology (by slug, to get a real id): %v", err)
	}
	methodologyID := baseline.ID

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/methodology", &admin,
		map[string]any{"methodology_id": methodologyID})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[methodologyDetailResponse](t, rec)
	if got.ID != methodologyID {
		t.Fatalf("bound = %+v, want id %s", got, methodologyID)
	}
	if len(got.Steps) != 11 {
		t.Fatalf("len(steps) = %d, want 11", len(got.Steps))
	}
	detailStepsAndLinksAreOrdered(t, got)

	// GET now reflects it.
	getRec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/methodology", &admin, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", getRec.Code, getRec.Body.String())
	}
	afterGet := decodeBody[methodologyDetailResponse](t, getRec)
	if afterGet.ID != methodologyID {
		t.Fatalf("GET after bind = %+v, want id %s", afterGet, methodologyID)
	}
}

func TestBindEngagementMethodologyRebindReplaces(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	first, err := st.CreateMethodology(context.Background(),
		store.MethodologyInput{Slug: "m1", Title: "M1", Version: "1.0"})
	if err != nil {
		t.Fatalf("CreateMethodology m1: %v", err)
	}
	second, err := st.CreateMethodology(context.Background(),
		store.MethodologyInput{Slug: "m2", Title: "M2", Version: "1.0"})
	if err != nil {
		t.Fatalf("CreateMethodology m2: %v", err)
	}

	path := "/engagements/" + e.ID + "/methodology"
	doRequest(t, mux, http.MethodPut, path, &admin, map[string]any{"methodology_id": first.ID})
	rec := doRequest(t, mux, http.MethodPut, path, &admin, map[string]any{"methodology_id": second.ID})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[methodologyDetailResponse](t, rec)
	if got.ID != second.ID {
		t.Fatalf("second bind = %+v, want id %s", got, second.ID)
	}

	getRec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/methodology", &admin, nil)
	after := decodeBody[methodologyDetailResponse](t, getRec)
	if after.ID != second.ID {
		t.Fatalf("after rebind, bound = %s, want %s (second bind must replace the first)", after.ID, second.ID)
	}
}

func TestBindEngagementMethodologyRequiresMethodologyID(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/methodology", &admin, map[string]any{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if len(prob.Errors) != 1 || prob.Errors[0].Field != "methodology_id" {
		t.Fatalf("errors = %+v, want methodology_id flagged", prob.Errors)
	}
}

func TestBindEngagementMethodologyUnknownID(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/methodology", &admin,
		map[string]any{"methodology_id": "does-not-exist"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteMethodology(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	m, err := st.CreateMethodology(context.Background(),
		store.MethodologyInput{Slug: "delete-me", Title: "T", Version: "1.0"})
	if err != nil {
		t.Fatalf("CreateMethodology: %v", err)
	}

	rec := doRequest(t, mux, http.MethodDelete, "/methodologies/"+m.ID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}

	getRec := doRequest(t, mux, http.MethodGet, "/methodologies/"+m.ID, &admin, nil)
	if getRec.Code != http.StatusNotFound {
		t.Fatalf("GET after delete status = %d, want 404", getRec.Code)
	}
}

// TestDeleteMethodologySystemOriginRefused proves the bundled baseline methodology -- origin
// "system", reimport would only recreate it -- cannot be deleted through the route.
func TestDeleteMethodologySystemOriginRefused(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodDelete, "/methodologies/peart-web-baseline", &admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}

	getRec := doRequest(t, mux, http.MethodGet, "/methodologies/peart-web-baseline", &admin, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET after a refused delete status = %d, want 200 (methodology must survive)", getRec.Code)
	}
}

// TestDeleteMethodologyAdoptedRefused proves a methodology an engagement has adopted cannot be
// deleted through the route, with a friendly message a client can surface rather than a raw 500.
func TestDeleteMethodologyAdoptedRefused(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	m, err := st.CreateMethodology(context.Background(),
		store.MethodologyInput{Slug: "adopted", Title: "T", Version: "1.0"})
	if err != nil {
		t.Fatalf("CreateMethodology: %v", err)
	}
	if err := st.BindEngagementMethodology(context.Background(), e.ID, m.ID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	rec := doRequest(t, mux, http.MethodDelete, "/methodologies/"+m.ID, &admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if prob.Detail == "no such resource" || prob.Detail == "" {
		t.Errorf("detail = %q, want a message naming why the methodology cannot be deleted", prob.Detail)
	}
}

func TestDeleteMethodologyNotFound(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodDelete, "/methodologies/does-not-exist", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteMethodologyRequiresAuthentication(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodDelete, "/methodologies/peart-web-baseline", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestBindEngagementMethodologyRequiresAuthentication(t *testing.T) {
	st := newMethodologyTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/methodology", nil,
		map[string]any{"methodology_id": "whatever"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
