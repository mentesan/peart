// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"testing"
)

// ---------------------------------------------------------------------------------------------
// List
// ---------------------------------------------------------------------------------------------

func TestListReportProfilesIncludesTheThreeSeededOnes(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/report-profiles", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	items := decodeBody[[]reportProfileResponse](t, rec)
	if len(items) != 3 {
		t.Fatalf("got %d profiles, want 3 seeded (migrations/0007): %+v", len(items), items)
	}
	for _, p := range items {
		if !p.IsBuiltin {
			t.Errorf("profile %q is not builtin on a fresh installation", p.Slug)
		}
	}
}

func TestListReportProfilesRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/report-profiles", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// A pentester may list profiles (needed to submit a report) even though only an admin may change
// them -- Authenticated(), not AdminOnly(), on the GET route.
func TestListReportProfilesReachableByPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodGet, "/report-profiles", &pentester, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Create
// ---------------------------------------------------------------------------------------------

func TestCreateReportProfile(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	body := map[string]any{
		"name": "Time-boxed", "chain_mode": "summary", "coverage_detail": "category",
		"sections": []map[string]any{{"key": "attack_chains", "enabled": true, "position": 0}},
		"fields":   map[string]bool{"cvss_vector": true},
	}
	rec := doRequest(t, mux, http.MethodPost, "/report-profiles", &admin, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[reportProfileResponse](t, rec)
	if got.Slug != "time-boxed" || got.IsBuiltin {
		t.Fatalf("got = %+v", got)
	}
	if len(got.Sections) != 1 || got.Sections[0].Key != "attack_chains" {
		t.Fatalf("sections = %+v", got.Sections)
	}
	if !got.Fields["cvss_vector"] {
		t.Fatalf("fields = %+v", got.Fields)
	}
}

func TestCreateReportProfileRequiresName(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/report-profiles", &admin, map[string]any{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
}

func TestCreateReportProfileRejectsUnknownSectionKey(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	body := map[string]any{
		"name":     "Bad",
		"sections": []map[string]any{{"key": "made_up_section", "enabled": true, "position": 0}},
	}
	rec := doRequest(t, mux, http.MethodPost, "/report-profiles", &admin, body)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateReportProfileRejectsUnknownFieldKey(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	body := map[string]any{"name": "Bad", "fields": map[string]bool{"made_up_field": true}}
	rec := doRequest(t, mux, http.MethodPost, "/report-profiles", &admin, body)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateReportProfileForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodPost, "/report-profiles", &pentester, map[string]any{"name": "x"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: report profile management is admin only", rec.Code)
	}
}

func TestCreateReportProfileSlugConflictIsConflict(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	body := map[string]any{"name": "Same Name"}
	first := doRequest(t, mux, http.MethodPost, "/report-profiles", &admin, body)
	if first.Code != http.StatusCreated {
		t.Fatalf("first create status = %d, body = %s", first.Code, first.Body.String())
	}
	second := doRequest(t, mux, http.MethodPost, "/report-profiles", &admin, body)
	if second.Code != http.StatusConflict {
		t.Fatalf("second create status = %d, want 409", second.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Update
// ---------------------------------------------------------------------------------------------

func TestUpdateReportProfile(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	created := decodeBody[reportProfileResponse](t,
		doRequest(t, mux, http.MethodPost, "/report-profiles", &admin, map[string]any{"name": "Draft"}))

	rec := doRequest(t, mux, http.MethodPatch, "/report-profiles/"+created.ID, &admin, map[string]any{"name": "Final"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[reportProfileResponse](t, rec)
	if got.Name != "Final" {
		t.Fatalf("got = %+v", got)
	}
}

func TestUpdateReportProfileRefusedForBuiltin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	profiles := decodeBody[[]reportProfileResponse](t,
		doRequest(t, mux, http.MethodGet, "/report-profiles", &admin, nil))
	builtinID := profiles[0].ID

	rec := doRequest(t, mux, http.MethodPatch, "/report-profiles/"+builtinID, &admin, map[string]any{"name": "Hacked"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateReportProfileForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodPatch, "/report-profiles/anything", &pentester, map[string]any{"name": "x"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Delete
// ---------------------------------------------------------------------------------------------

func TestDeleteReportProfile(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	created := decodeBody[reportProfileResponse](t,
		doRequest(t, mux, http.MethodPost, "/report-profiles", &admin, map[string]any{"name": "Disposable"}))

	rec := doRequest(t, mux, http.MethodDelete, "/report-profiles/"+created.ID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteReportProfileRefusedForBuiltin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	profiles := decodeBody[[]reportProfileResponse](t,
		doRequest(t, mux, http.MethodGet, "/report-profiles", &admin, nil))
	builtinID := profiles[0].ID

	rec := doRequest(t, mux, http.MethodDelete, "/report-profiles/"+builtinID, &admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
}

// ---------------------------------------------------------------------------------------------
// Per finding field overrides
// ---------------------------------------------------------------------------------------------

func TestSetReportProfileFieldOverrides(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	e := mustCreateTestEngagement(t, st)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, asset.ID)

	member := pentesterActor(memberOf(e.ID))
	profiles := decodeBody[[]reportProfileResponse](t,
		doRequest(t, mux, http.MethodGet, "/report-profiles", &admin, nil))
	profileID := profiles[0].ID

	path := "/report-profiles/" + profileID + "/overrides/" + f.ID
	rec := doRequest(t, mux, http.MethodPut, path, &member, map[string]bool{"cvss_vector": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestSetReportProfileFieldOverridesRejectsUnknownKey(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	e := mustCreateTestEngagement(t, st)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, asset.ID)
	member := pentesterActor(memberOf(e.ID))
	profiles := decodeBody[[]reportProfileResponse](t,
		doRequest(t, mux, http.MethodGet, "/report-profiles", &admin, nil))

	path := "/report-profiles/" + profiles[0].ID + "/overrides/" + f.ID
	rec := doRequest(t, mux, http.MethodPut, path, &member, map[string]bool{"made_up": true})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestSetReportProfileFieldOverridesNonMemberGetsNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	e := mustCreateTestEngagement(t, st)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, asset.ID)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	profiles := decodeBody[[]reportProfileResponse](t,
		doRequest(t, mux, http.MethodGet, "/report-profiles", &admin, nil))

	path := "/report-profiles/" + profiles[0].ID + "/overrides/" + f.ID
	rec := doRequest(t, mux, http.MethodPut, path, &nonMember, map[string]bool{"cvss_vector": true})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: cross-engagement access must read as not found", rec.Code)
	}
}
