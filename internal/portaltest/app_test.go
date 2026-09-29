// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"net/http"
	"testing"
)

// TestNewBootsAndAnswersHealthz is a fast, non-browser sanity check that App wires a real server
// correctly, before any browser test spends the cost of a real Chrome instance on it.
func TestNewBootsAndAnswersHealthz(t *testing.T) {
	app := New(t)

	resp, err := http.Get(app.BaseURL() + apiPrefix + "/healthz")
	if err != nil {
		t.Fatalf("GET healthz: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}

func TestLoginCookieRoundTrips(t *testing.T) {
	app := New(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)
	if cookie.Value == "" {
		t.Fatal("LoginCookie returned an empty session token")
	}
}

func TestDemoDataHasTwoIndependentTenants(t *testing.T) {
	app := New(t)
	a, b := app.Demo.TenantA, app.Demo.TenantB
	if a.ClientID == b.ClientID {
		t.Fatal("both tenants share the same client id")
	}
	if a.EngagementID == b.EngagementID {
		t.Fatal("both tenants share the same engagement id")
	}
	if a.PublishedFindingID == "" || a.DraftFindingID == "" || a.RenditionID == "" ||
		a.ReleasedReportID == "" || a.UnreleasedReportID == "" {
		t.Fatalf("tenant A fixture incomplete: %+v", a)
	}
}
