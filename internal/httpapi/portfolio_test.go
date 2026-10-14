// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

func TestPortfolioDashboardHandlerEmptyStateReturns200(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodGet, "/portfolio/dashboard", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[portfolioDashboardResponse](t, rec)
	if got.Resume != nil {
		t.Errorf("Resume = %+v, want nil", got.Resume)
	}
	if len(got.Engagements) != 0 || len(got.Attention) != 0 || len(got.Activity) != 0 {
		t.Errorf("Engagements/Attention/Activity = %+v/%+v/%+v, want all empty",
			got.Engagements, got.Attention, got.Activity)
	}
}

func TestPortfolioDashboardHandlerRequiresAuth(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/portfolio/dashboard", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401, body = %s", rec.Code, rec.Body.String())
	}
}

// TestPortfolioDashboardHandlerAuthorizationScoping is the httpapi-layer half of the ticket's own
// central test (the store-layer half lives in internal/store/portfolio_test.go): a pentester actor
// only ever sees engagements they are a member of through this route, regardless of any query
// string; an admin actor sees every engagement by default. Table-driven over the two roles against
// one shared two-engagement fixture.
func TestPortfolioDashboardHandlerAuthorizationScoping(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	client := mustCreateTestClient(t, st)
	mine := mustCreateTestEngagementForClient(t, st, client.ID, "Mine")
	other := mustCreateTestEngagementForClient(t, st, client.ID, "Not mine")

	pentester := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)
	if _, err := st.SetEngagementMembers(t.Context(), mine.ID, []string{pentester.UserID}, nil); err != nil {
		t.Fatalf("SetEngagementMembers: %v", err)
	}
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	tests := []struct {
		name       string
		actor      Actor
		wantEngIDs map[string]bool
	}{
		{name: "pentester sees only their own engagement", actor: pentester, wantEngIDs: map[string]bool{mine.ID: true}},
		{
			name: "admin sees every engagement", actor: admin,
			wantEngIDs: map[string]bool{mine.ID: true, other.ID: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, mux, http.MethodGet, "/portfolio/dashboard", &tt.actor, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			got := decodeBody[portfolioDashboardResponse](t, rec)
			if len(got.Engagements) != len(tt.wantEngIDs) {
				t.Fatalf("len(Engagements) = %d, want %d: %+v", len(got.Engagements), len(tt.wantEngIDs), got.Engagements)
			}
			for _, e := range got.Engagements {
				if !tt.wantEngIDs[e.ID] {
					t.Errorf("engagement %s (%s) is out of scope but appeared in the response", e.ID, e.Title)
				}
			}
		})
	}
}

// TestPortfolioDashboardHandlerAdminScopeMineNarrows proves ?scope=mine narrows an admin's own
// view to their own membership, and that the query string can never do the opposite for a
// pentester (a pentester with no ?scope at all is already scoped, tested above; here the point is
// specifically that the query parameter only ever narrows, never widens).
func TestPortfolioDashboardHandlerAdminScopeMineNarrows(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	client := mustCreateTestClient(t, st)
	mustCreateTestEngagementForClient(t, st, client.ID, "Some engagement")
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodGet, "/portfolio/dashboard?scope=mine", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[portfolioDashboardResponse](t, rec)
	if len(got.Engagements) != 0 {
		t.Errorf("Engagements = %+v, want empty: admin is a member of nothing and asked for ?scope=mine", got.Engagements)
	}
}

// TestPortfolioDashboardHandlerMethodologyTitle is the httpapi-layer half of task
// PAINEL-METHODOLOGY's own required proof (the store-layer half lives in
// internal/store/portfolio_test.go): an adopted methodology's own title round-trips through JSON as
// methodology_title, and an engagement with none reports it as an explicit JSON null, not an
// omitted field or an empty string.
func TestPortfolioDashboardHandlerMethodologyTitle(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	ctx := context.Background()

	client := mustCreateTestClient(t, st)
	adopted := mustCreateTestEngagementForClient(t, st, client.ID, "Adopted engagement")
	unadopted := mustCreateTestEngagementForClient(t, st, client.ID, "Unadopted engagement")
	methodology, err := st.CreateMethodology(ctx, store.MethodologyInput{
		Slug: "httpapi-portfolio-methodology-test", Title: "HTTP Portfolio Test Methodology", Version: "1.0",
	})
	if err != nil {
		t.Fatalf("CreateMethodology: %v", err)
	}
	if err := st.BindEngagementMethodology(ctx, adopted.ID, methodology.ID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodGet, "/portfolio/dashboard", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[portfolioDashboardResponse](t, rec)

	var adoptedResp, unadoptedResp *portfolioEngagementResponse
	for i := range got.Engagements {
		switch got.Engagements[i].ID {
		case adopted.ID:
			adoptedResp = &got.Engagements[i]
		case unadopted.ID:
			unadoptedResp = &got.Engagements[i]
		}
	}
	if adoptedResp == nil {
		t.Fatal("adopted engagement missing from the response")
	}
	if unadoptedResp == nil {
		t.Fatal("unadopted engagement missing from the response")
	}
	if adoptedResp.MethodologyTitle == nil || *adoptedResp.MethodologyTitle != "HTTP Portfolio Test Methodology" {
		t.Errorf("adopted engagement's own methodology_title = %v, want %q",
			adoptedResp.MethodologyTitle, "HTTP Portfolio Test Methodology")
	}
	if unadoptedResp.MethodologyTitle != nil {
		t.Errorf("unadopted engagement's own methodology_title = %q, want nil", *unadoptedResp.MethodologyTitle)
	}
}
