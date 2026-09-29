// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

func TestListLibraryItemsEmpty(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/library/items", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[libraryItemResponse]](t, rec)
	if len(page.Items) != 0 {
		t.Fatalf("items = %+v, want none: nothing created yet", page.Items)
	}
}

func TestListLibraryItemsRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/library/items", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestCreateLibraryItem(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	body := map[string]any{
		"title": "Reflected XSS", "severity": "high", "executive_summary": "summary",
		"tags":     []string{"web", "xss"},
		"mappings": []map[string]any{{"taxonomy": "cwe", "code": "CWE-79", "label": "Cross-site Scripting"}},
	}
	rec := doRequest(t, mux, http.MethodPost, "/library/items", &admin, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[libraryItemResponse](t, rec)
	if got.ID == "" || got.Title != "Reflected XSS" || got.Version != 1 || got.UsageCount != 0 {
		t.Fatalf("got = %+v", got)
	}
	if len(got.Tags) != 2 || len(got.Mappings) != 1 {
		t.Fatalf("got = %+v", got)
	}
}

// A pentester may create a library item directly: unlike report profiles and frameworks, this is
// not AdminOnly().
func TestCreateLibraryItemReachableByPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)

	body := map[string]any{"title": "SQLi", "severity": "critical"}
	rec := doRequest(t, mux, http.MethodPost, "/library/items", &pentester, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateLibraryItemRequiresTitleAndSeverity(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/library/items", &admin, map[string]any{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if len(prob.Errors) != 2 {
		t.Fatalf("errors = %+v, want title and severity both flagged", prob.Errors)
	}
}

func TestCreateLibraryItemRejectsInvalidSeverity(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	body := map[string]any{"title": "X", "severity": "catastrophic"}
	rec := doRequest(t, mux, http.MethodPost, "/library/items", &admin, body)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestListLibraryItemsFindsCreatedItem(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	doRequest(t, mux, http.MethodPost, "/library/items", &admin,
		map[string]any{"title": "Broken Access Control", "severity": "high"})
	doRequest(t, mux, http.MethodPost, "/library/items", &admin,
		map[string]any{"title": "Reflected XSS", "severity": "medium"})

	rec := doRequest(t, mux, http.MethodGet, "/library/items?q=Access", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[libraryItemResponse]](t, rec)
	if len(page.Items) != 1 || page.Items[0].Title != "Broken Access Control" {
		t.Fatalf("items = %+v", page.Items)
	}
}

func TestUpdateLibraryItem(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	created := decodeBody[libraryItemResponse](t,
		doRequest(t, mux, http.MethodPost, "/library/items", &admin, map[string]any{"title": "Draft", "severity": "low"}))

	rec := doRequest(t, mux, http.MethodPatch, "/library/items/"+created.ID, &admin,
		map[string]any{"title": "Final", "severity": "high"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[libraryItemResponse](t, rec)
	if got.Title != "Final" || got.Severity != "high" || got.Version != 2 {
		t.Fatalf("got = %+v", got)
	}
}

func TestUpdateLibraryItemNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPatch, "/library/items/does-not-exist", &admin,
		map[string]any{"title": "x", "severity": "low"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

// TestUpdateLibraryItemOmittingIsActiveDoesNotRetireIt is the HTTP-level confirmation of the
// COALESCE fix in store.UpdateLibraryItem: since POST and PATCH share one request schema, a caller
// updating only the title must not accidentally retire the item.
func TestUpdateLibraryItemOmittingIsActiveDoesNotRetireIt(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	created := decodeBody[libraryItemResponse](t,
		doRequest(t, mux, http.MethodPost, "/library/items", &admin, map[string]any{"title": "Draft", "severity": "low"}))
	doRequest(t, mux, http.MethodPatch, "/library/items/"+created.ID, &admin,
		map[string]any{"title": "Still draft", "severity": "low"})

	rec := doRequest(t, mux, http.MethodGet, "/library/items", &admin, nil)
	page := decodeBody[Page[libraryItemResponse]](t, rec)
	if len(page.Items) != 1 {
		t.Fatalf("items = %+v, want the item still active and searchable", page.Items)
	}
}

func TestDeleteLibraryItem(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	created := decodeBody[libraryItemResponse](t,
		doRequest(t, mux, http.MethodPost, "/library/items", &admin, map[string]any{"title": "Draft", "severity": "low"}))

	rec := doRequest(t, mux, http.MethodDelete, "/library/items/"+created.ID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}

	listRec := doRequest(t, mux, http.MethodGet, "/library/items", &admin, nil)
	page := decodeBody[Page[libraryItemResponse]](t, listRec)
	if len(page.Items) != 0 {
		t.Fatalf("items = %+v, want the deleted item gone", page.Items)
	}
}

// A pentester may delete a library item directly, the same reachability
// TestCreateLibraryItemReachableByPentester already establishes for create: this route is
// Authenticated(), not AdminOnly().
func TestDeleteLibraryItemReachableByPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)

	created := decodeBody[libraryItemResponse](t,
		doRequest(t, mux, http.MethodPost, "/library/items", &pentester,
			map[string]any{"title": "SQLi", "severity": "critical"}))

	rec := doRequest(t, mux, http.MethodDelete, "/library/items/"+created.ID, &pentester, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteLibraryItemNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodDelete, "/library/items/does-not-exist", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteLibraryItemRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodDelete, "/library/items/does-not-exist", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
