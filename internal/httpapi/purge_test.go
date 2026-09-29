// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"testing"
)

func TestPurgeEngagement(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/purge", &admin,
		map[string]any{"confirm_code": e.Code})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	after := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID, &admin, nil)
	if after.Code != http.StatusNotFound {
		t.Fatalf("GET after purge status = %d, want 404: no query may still return this engagement", after.Code)
	}
}

func TestPurgeEngagementWrongConfirmCode(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/purge", &admin,
		map[string]any{"confirm_code": "not-the-real-code"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}

	still := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID, &admin, nil)
	if still.Code != http.StatusOK {
		t.Fatalf("GET after a refused purge status = %d, want 200: nothing should have been removed", still.Code)
	}
}

func TestPurgeEngagementForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	pentester := pentesterActor(memberOf(e.ID))

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/purge", &pentester,
		map[string]any{"confirm_code": e.Code})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: purge is admin only", rec.Code)
	}
}

func TestPurgeEngagementUnknownEngagement(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/does-not-exist/purge", &admin,
		map[string]any{"confirm_code": "whatever"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestPurgeEngagementRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/purge", nil,
		map[string]any{"confirm_code": e.Code})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
