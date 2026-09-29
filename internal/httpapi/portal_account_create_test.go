// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestInvitingAPortalAccountTellsTheTwoRefusalsApart is criterion 5. The two are different statuses
// as well as different bodies, and they send an operator to look in different places: one at the
// email they typed, the other at the client they are on.
//
// Both assert which refusal, never that there was one. The defect this task fixes was a refusal that
// was always correct about refusing and wrong about why.
func TestInvitingAPortalAccountTellsTheTwoRefusalsApart(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	// A router of its own: newTestMux does not register the portal account routes, and a 404 from a
	// route that was never registered reads exactly like the 404 this test is about.
	r := NewRouter()
	RegisterEngagementRoutes(r, st, t.TempDir(), t.TempDir(), t.TempDir())
	RegisterPortalAccountRoutes(r, st, "")
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	admin := Actor{UserID: "admin-user", Role: domain.UserRoleAdmin}

	c, err := st.CreateClient(ctx, store.ClientInput{
		LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}

	body := map[string]any{"email": "ana@acme.example", "display_name": "Ana"}
	rec := doRequest(t, mux, http.MethodPost, "/clients/"+c.ID+"/portal-accounts", &admin, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first invite status = %d, body = %s", rec.Code, rec.Body.String())
	}

	t.Run("the email is taken", func(t *testing.T) {
		rec := doRequest(t, mux, http.MethodPost, "/clients/"+c.ID+"/portal-accounts", &admin, body)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		got := decodeBody[Problem](t, rec)
		if len(got.Errors) != 1 || got.Errors[0].Field != "email" {
			t.Errorf("errors = %+v, want one pointing at the email field", got.Errors)
		}
	})

	t.Run("the client does not exist", func(t *testing.T) {
		rec := doRequest(t, mux, http.MethodPost, "/clients/01ZZZZZZZZZZZZZZZZZZZZZZZZ/portal-accounts",
			&admin, map[string]any{"email": "livre@acme.example", "display_name": "Ana"})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		got := decodeBody[Problem](t, rec)
		if len(got.Errors) != 0 {
			t.Errorf("errors = %+v, want none: the email is not what is wrong here, and pointing at"+
				" it is the defect this task fixes", got.Errors)
		}
	})
}
