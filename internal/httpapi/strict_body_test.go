// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// TestUndeclaredFieldIsRefusedAndNamedOnAPost is criterion 2 for the plain decoder path: a POST
// whose body carries a field the contract never declared is refused, and the refusal names it.
//
// Before this, the field was dropped in silence and the caller got a 201 (ADR 0023).
func TestUndeclaredFieldIsRefusedAndNamedOnAPost(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/clients", &admin, map[string]any{
		"legal_name":   "Acme S.A.",
		"display_name": "Acme",
		"invented":     "nobody declared this",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[Problem](t, rec)
	if len(got.Errors) != 1 || got.Errors[0].Field != "invented" {
		t.Errorf("errors = %+v, want exactly one naming %q", got.Errors, "invented")
	}
}

// TestValidBodyIsStillAcceptedOnAPost is criterion 3 for the same path, and without it an
// implementation that refused every body would satisfy the case above.
func TestValidBodyIsStillAcceptedOnAPost(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/clients", &admin, map[string]any{
		"legal_name":   "Acme S.A.",
		"display_name": "Acme",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[clientResponse](t, rec); got.DisplayName != "Acme" {
		t.Errorf("display_name = %q, want the body to have taken effect", got.DisplayName)
	}
}

// TestUndeclaredFieldIsRefusedAndNamedOnTheEngagementPatch is criterion 2 for the path the decoder
// cannot reach on its own: engagementPatch has its own UnmarshalJSON, so the strictness had to be
// turned back on inside it, with the struct tags as the set of known keys.
func TestUndeclaredFieldIsRefusedAndNamedOnTheEngagementPatch(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	e := mustCreateTestEngagement(t, st)

	rec := doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID, &admin, map[string]any{
		"client_id": e.ClientID,
		"titel":     "a typo nobody declared",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[Problem](t, rec)
	if len(got.Errors) != 1 || got.Errors[0].Field != "titel" {
		t.Errorf("errors = %+v, want exactly one naming %q", got.Errors, "titel")
	}
}

// TestValidEngagementPatchIsStillApplied is criterion 3 for the custom-unmarshaller path.
func TestValidEngagementPatchIsStillApplied(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	e := mustCreateTestEngagement(t, st)

	rec := doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID, &admin, map[string]any{
		"client_id": e.ClientID,
		"title":     "Renamed by a valid patch",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[engagementResponse](t, rec); got.Title != "Renamed by a valid patch" {
		t.Errorf("title = %q, want the patch to have been applied", got.Title)
	}
}

// TestEngagementPatchStillTellsAbsentFromNull is criterion 8, the regression this task is most
// likely to cause: engagementPatch's own UnmarshalJSON exists to tell a field that was not sent
// from one sent as null, and the strictness was added inside that very method.
func TestEngagementPatchStillTellsAbsentFromNull(t *testing.T) {
	var absent engagementPatch
	if err := absent.UnmarshalJSON([]byte(`{"client_id":"c"}`)); err != nil {
		t.Fatalf("decode without source_ips: %v", err)
	}
	if absent.SourceIPsSet {
		t.Error("source_ips reads as present when the body never carried it: absent means leave alone")
	}

	var null engagementPatch
	if err := null.UnmarshalJSON([]byte(`{"client_id":"c","source_ips":null}`)); err != nil {
		t.Fatalf("decode with source_ips null: %v", err)
	}
	if !null.SourceIPsSet {
		t.Error("source_ips reads as absent when the body carried it as null: null means clear it")
	}

	var lead engagementPatch
	if err := lead.UnmarshalJSON([]byte(`{"client_id":"c","lead_user_id":null}`)); err != nil {
		t.Fatalf("decode with lead_user_id null: %v", err)
	}
	if !lead.LeadUserIDSet {
		t.Error("lead_user_id reads as absent when the body carried it as null")
	}
}

// TestAWrongTypeKeepsTheGenericRefusal is contract 7: only an undeclared field is named. The
// standard library's message for a type mismatch names Go types and a byte offset, and a response
// is no place for either.
func TestAWrongTypeKeepsTheGenericRefusal(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/clients", &admin, map[string]any{
		"legal_name":   "Acme S.A.",
		"display_name": 42,
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, leaked := range []string{"Go struct", "json.Unmarshal", "cannot unmarshal", "of type", "string"} {
		if strings.Contains(body, leaked) {
			t.Errorf("the response carries %q, which comes from the parser and names Go internals:\n%s",
				leaked, body)
		}
	}
	if got := decodeBody[Problem](t, rec); len(got.Errors) != 0 {
		t.Errorf("errors = %+v, want none: only an undeclared field is named", got.Errors)
	}
}

// TestAuthRoutesStayOpaqueOnAnUndeclaredField is criterion 4 for this surface. These routes answer
// an unauthenticated caller, and naming a field would tell them which fields the login payload
// declares. The body is refused; the answer does not change.
func TestAuthRoutesStayOpaqueOnAnUndeclaredField(t *testing.T) {
	st := newTestStore(t)
	mux := newAuthTestMux(t, st, newTestAuthService(st))

	rec := doRequest(t, mux, http.MethodPost, "/auth/login", nil, map[string]any{
		"email":    "someone@example.com",
		"password": "whatever",
		"invented": "nobody declared this",
	})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 exactly as before, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	t.Logf("POST /auth/login with an undeclared field answered %d: %s", rec.Code, body)
	if strings.Contains(body, "invented") {
		t.Errorf("the refusal names the undeclared field to an unauthenticated caller:\n%s", body)
	}
	if got := decodeBody[Problem](t, rec); len(got.Errors) != 0 {
		t.Errorf("errors = %+v, want none on an opaque route", got.Errors)
	}
}
