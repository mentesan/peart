// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/store"
)

// TestUndeclaredFieldIsRefusedAndNamedOnADeclaration is criterion 2 for this surface: the one
// route here that already answered a legible refusal now names the field the body invented, with
// the same 400 it always answered (ADR 0023).
func TestUndeclaredFieldIsRefusedAndNamedOnADeclaration(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	f := mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, nil)

	rec := declareRequest(t, h, fx, f.ID, `{"state":"fixed","note":"ok","invented":"undeclared"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "invented") {
		t.Errorf("the refusal does not name the undeclared field:\n%s", rec.Body.String())
	}
}

// TestValidDeclarationIsStillAccepted is criterion 3 for this surface, without which a refusal of
// everything would satisfy the case above.
func TestValidDeclarationIsStillAccepted(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	f := mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, nil)

	rec := declareRequest(t, h, fx, f.ID, `{"state":"fixed","note":"patched in release 4.2"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
	latest, err := h.st.LatestClientFixDeclaration(t.Context(), f.ID)
	if err != nil {
		t.Fatalf("the declaration did not reach the database: %v", err)
	}
	if latest.State != store.ClientFixFixed || latest.Note != "patched in release 4.2" {
		t.Errorf("stored %+v, want the body to have taken effect", latest)
	}
}

// TestPortalAuthStaysOpaqueOnAnUndeclaredField is criterion 4 for this surface. A portal session is
// established from a link, and telling an unauthenticated caller which fields that payload declares
// is what the opaque answers here exist to prevent. The body is refused; the answer is unchanged.
func TestPortalAuthStaysOpaqueOnAnUndeclaredField(t *testing.T) {
	h := newPortalTestHarness(t)

	req := httptest.NewRequest(http.MethodPost, "/auth/login",
		strings.NewReader(`{"email":"someone@example.com","password":"whatever","invented":"undeclared"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := doRequest(t, h.mux, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 exactly as before, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	t.Logf("POST /auth/login with an undeclared field answered %d: %s", rec.Code, body)
	if strings.Contains(body, "invented") {
		t.Errorf("the refusal names the undeclared field to an unauthenticated caller:\n%s", body)
	}
	if strings.Contains(body, `"errors"`) {
		t.Errorf("the refusal carries an errors array on an opaque route:\n%s", body)
	}
}
