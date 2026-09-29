// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"testing"
)

// TestCloneEngagement is task CLONE-A1's own required proof at the HTTP layer: the route reaches
// store.CloneEngagement and returns 201 with a genuinely new Engagement -- internal/store's own
// engagement_clone_test.go already proves what actually gets copied and reset; this proves the
// handler wires that through correctly.
func TestCloneEngagement(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/clone", &admin, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
	clone := decodeBody[engagementResponse](t, rec)
	if clone.ID == e.ID {
		t.Error("clone.ID equals the source engagement's own id, want a new one")
	}
	if clone.Code == e.Code {
		t.Errorf("clone.Code = %q, want different from the source's own %q", clone.Code, e.Code)
	}
	if clone.Title != e.Title {
		t.Errorf("clone.Title = %q, want %q (no override given)", clone.Title, e.Title)
	}
	if clone.Status != "planning" {
		t.Errorf("clone.Status = %q, want planning", clone.Status)
	}

	getRec := doRequest(t, mux, http.MethodGet, "/engagements/"+clone.ID, &admin, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET clone status = %d, want 200, body = %s", getRec.Code, getRec.Body.String())
	}
}

// TestCloneEngagementWithTitleOverride proves the optional {title} body field reaches
// store.CloneEngagement's own newTitle argument.
func TestCloneEngagementWithTitleOverride(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/clone", &admin,
		map[string]any{"title": "Q2 follow-up engagement"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	clone := decodeBody[engagementResponse](t, rec)
	if clone.Title != "Q2 follow-up engagement" {
		t.Errorf("clone.Title = %q, want the override", clone.Title)
	}
}

// TestCloneEngagementForbiddenForPentester matches every other admin-only engagement write: a
// pentester, even one who is a member of the source engagement, gets 403.
func TestCloneEngagementForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	pentester := pentesterActor(memberOf(e.ID))

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/clone", &pentester, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: cloning is admin only", rec.Code)
	}
}

// TestCloneEngagementUnknownEngagement proves the same negation-by-default shape every other
// engagement-scoped route already has: a source id that names nothing is 404, not a 500 from
// store.CloneEngagement's own ErrNotFound leaking through unhandled.
func TestCloneEngagementUnknownEngagement(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/does-not-exist/clone", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}
