// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

func TestListAttackChainsEmpty(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/attack-chains", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	items := decodeBody[[]attackChainResponse](t, rec)
	if len(items) != 0 {
		t.Fatalf("items = %+v, want none", items)
	}
}

func TestListAttackChainsRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/attack-chains", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestCreateAttackChain(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	asset := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f1 := mustCreateTestFinding(t, st, e.ID, asset.ID)
	f2 := mustCreateTestFinding(t, st, e.ID, asset.ID)

	body := map[string]any{
		"title": "SSRF to full compromise", "resulting_severity": "critical",
		"steps": []map[string]any{
			{"finding_id": f1.ID, "position": 0, "note": "Initial foothold."},
			{"finding_id": f2.ID, "position": 1, "note": "Privilege escalation."},
		},
	}
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/attack-chains", &admin, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[attackChainResponse](t, rec)
	if got.ID == "" || got.Title != "SSRF to full compromise" || got.ResultingSeverity != "critical" {
		t.Fatalf("got = %+v", got)
	}
	if len(got.Steps) != 2 || got.Steps[0].DisplayID == "" {
		t.Fatalf("steps = %+v", got.Steps)
	}
}

func TestCreateAttackChainRequiresAtLeastTwoSteps(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	asset := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f1 := mustCreateTestFinding(t, st, e.ID, asset.ID)

	body := map[string]any{
		"title": "X", "resulting_severity": "high",
		"steps": []map[string]any{{"finding_id": f1.ID, "position": 0}},
	}
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/attack-chains", &admin, body)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateAttackChainRejectsDuplicatePosition(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	asset := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f1 := mustCreateTestFinding(t, st, e.ID, asset.ID)
	f2 := mustCreateTestFinding(t, st, e.ID, asset.ID)

	body := map[string]any{
		"title": "X", "resulting_severity": "high",
		"steps": []map[string]any{
			{"finding_id": f1.ID, "position": 0}, {"finding_id": f2.ID, "position": 0},
		},
	}
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/attack-chains", &admin, body)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateAttackChainRejectsFindingFromAnotherEngagement(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	asset := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f1 := mustCreateTestFinding(t, st, e.ID, asset.ID)

	other := mustCreateTestEngagement(t, st)
	otherAsset := mustCreateTestAsset(t, st, other.ID)
	foreign := mustCreateTestFinding(t, st, other.ID, otherAsset.ID)

	body := map[string]any{
		"title": "X", "resulting_severity": "high",
		"steps": []map[string]any{
			{"finding_id": f1.ID, "position": 0}, {"finding_id": foreign.ID, "position": 1},
		},
	}
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/attack-chains", &admin, body)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateAttackChainReplacesSteps(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	asset := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f1 := mustCreateTestFinding(t, st, e.ID, asset.ID)
	f2 := mustCreateTestFinding(t, st, e.ID, asset.ID)
	f3 := mustCreateTestFinding(t, st, e.ID, asset.ID)

	created := decodeBody[attackChainResponse](t, doRequest(t, mux, http.MethodPost,
		"/engagements/"+e.ID+"/attack-chains", &admin, map[string]any{
			"title": "Draft", "resulting_severity": "low",
			"steps": []map[string]any{{"finding_id": f1.ID, "position": 0}, {"finding_id": f2.ID, "position": 1}},
		}))

	rec := doRequest(t, mux, http.MethodPatch, "/attack-chains/"+created.ID, &admin, map[string]any{
		"title": "Final", "resulting_severity": "critical",
		"steps": []map[string]any{
			{"finding_id": f3.ID, "position": 0, "note": "Replaced."}, {"finding_id": f1.ID, "position": 1},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[attackChainResponse](t, rec)
	if got.Title != "Final" || got.ResultingSeverity != "critical" {
		t.Fatalf("got = %+v", got)
	}
	if len(got.Steps) != 2 || got.Steps[0].FindingID != f3.ID {
		t.Fatalf("steps = %+v, want the old step set replaced", got.Steps)
	}
}

func TestUpdateAttackChainNonMemberGetsNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	asset := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f1 := mustCreateTestFinding(t, st, e.ID, asset.ID)
	f2 := mustCreateTestFinding(t, st, e.ID, asset.ID)

	created := decodeBody[attackChainResponse](t, doRequest(t, mux, http.MethodPost,
		"/engagements/"+e.ID+"/attack-chains", &admin, map[string]any{
			"title": "X", "resulting_severity": "low",
			"steps": []map[string]any{{"finding_id": f1.ID, "position": 0}, {"finding_id": f2.ID, "position": 1}},
		}))

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	rec := doRequest(t, mux, http.MethodPatch, "/attack-chains/"+created.ID, &nonMember, map[string]any{
		"title": "Hacked", "resulting_severity": "low",
		"steps": []map[string]any{{"finding_id": f1.ID, "position": 0}, {"finding_id": f2.ID, "position": 1}},
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: cross-engagement access must read as not found", rec.Code)
	}
}

func TestDeleteAttackChain(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	asset := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f1 := mustCreateTestFinding(t, st, e.ID, asset.ID)
	f2 := mustCreateTestFinding(t, st, e.ID, asset.ID)

	created := decodeBody[attackChainResponse](t, doRequest(t, mux, http.MethodPost,
		"/engagements/"+e.ID+"/attack-chains", &admin, map[string]any{
			"title": "Disposable", "resulting_severity": "low",
			"steps": []map[string]any{{"finding_id": f1.ID, "position": 0}, {"finding_id": f2.ID, "position": 1}},
		}))

	rec := doRequest(t, mux, http.MethodDelete, "/attack-chains/"+created.ID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteAttackChainNonMemberGetsNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	asset := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f1 := mustCreateTestFinding(t, st, e.ID, asset.ID)
	f2 := mustCreateTestFinding(t, st, e.ID, asset.ID)

	created := decodeBody[attackChainResponse](t, doRequest(t, mux, http.MethodPost,
		"/engagements/"+e.ID+"/attack-chains", &admin, map[string]any{
			"title": "X", "resulting_severity": "low",
			"steps": []map[string]any{{"finding_id": f1.ID, "position": 0}, {"finding_id": f2.ID, "position": 1}},
		}))

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	rec := doRequest(t, mux, http.MethodDelete, "/attack-chains/"+created.ID, &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}
