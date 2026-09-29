// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestDeleteClientRefusalsReachTheInterfaceApart is criterion 5: the two refusals have to be
// distinguishable by whoever handles them, not only inside the store. Both are 409, and what
// separates them is the body -- so this asserts the body, because two conflicts that read the same
// leave the interface exactly where it was before this task.
func TestDeleteClientRefusalsReachTheInterfaceApart(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := Actor{UserID: "admin-user", Role: domain.UserRoleAdmin}

	withEngagement, err := st.CreateClient(ctx, store.ClientInput{
		LegalName: "Held By Engagement S.A.", DisplayName: "HeldByEngagement", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	if _, err := st.CreateEngagement(ctx, store.EngagementInput{
		ClientID: withEngagement.ID, Title: "Um engajamento", Status: domain.EngagementInProgress,
		Timezone: "America/Sao_Paulo", ReportLocale: "pt-BR",
	}); err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}

	withPortalAccount, err := st.CreateClient(ctx, store.ClientInput{
		LegalName: "Held By Account S.A.", DisplayName: "HeldByAccount", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	if _, err := st.CreatePortalAccount(
		ctx, store.CLIActor(), "ana@acme.example", "Ana", withPortalAccount.ID, "hash", "tok-http-refusal",
		time.Now().UTC().Add(time.Hour),
	); err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}

	tests := []struct {
		name       string
		clientID   string
		wantDetail string
	}{
		{"an engagement holds it", withEngagement.ID, "client still has engagements"},
		{"a portal account holds it", withPortalAccount.ID, "client still has portal accounts; remove them first"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, mux, http.MethodDelete, "/clients/"+tt.clientID, &admin, nil)
			if rec.Code != http.StatusConflict {
				t.Fatalf("DELETE /clients/{id} status = %d, body = %s", rec.Code, rec.Body.String())
			}
			got := decodeBody[Problem](t, rec)
			if got.Detail != tt.wantDetail {
				t.Errorf("detail = %q, want %q. Both refusals are 409, so the body is the only thing"+
					" telling an operator what to go and remove", got.Detail, tt.wantDetail)
			}
		})
	}
}
