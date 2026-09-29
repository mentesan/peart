// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// portalFixture is one client with a logged-in account, an engagement and an asset: the common
// starting point for every read-route test in this file.
type portalFixture struct {
	client     store.Client
	engagement store.Engagement
	asset      store.Asset
	cookie     *http.Cookie
}

func (h *portalTestHarness) newFixture(t *testing.T, label string) portalFixture {
	t.Helper()
	client := h.createClient(t, label)
	h.createPortalAccount(t, client.ID, label+"@example.com", "correct horse battery staple", nil)
	cookie := h.login(t, label+"@example.com", "correct horse battery staple")
	engagement := mustCreateTestEngagement(t, h.st, client.ID, nil)
	asset := mustCreateTestAsset(t, h.st, engagement.ID)
	return portalFixture{client: client, engagement: engagement, asset: asset, cookie: cookie}
}

func authedRequest(method, path string, cookie *http.Cookie) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	req.AddCookie(cookie)
	return req
}

// ---------------------------------------------------------------------------------------------
// Engagements
// ---------------------------------------------------------------------------------------------

func TestListEngagementsRequiresSession(t *testing.T) {
	h := newPortalTestHarness(t)
	rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodGet, "/engagements", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestListEngagementsReturnsOwnEngagementWithFindingCounts(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, func(in *store.FindingInput) {
		in.Severity = domain.SeverityHigh
	})

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/engagements", fx.cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out []portalEngagementResponse
	decodeBody(t, rec, &out)
	if len(out) != 1 || out[0].ID != fx.engagement.ID {
		t.Fatalf("engagements = %+v, want exactly the fixture's own engagement", out)
	}
	if out[0].FindingCounts["high"] != 1 {
		t.Errorf("finding_counts = %+v, want high:1", out[0].FindingCounts)
	}
}

func TestGetEngagementNotFoundForUnknownID(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/engagements/does-not-exist", fx.cookie))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestGetEngagementNotFoundForOtherClientsEngagement(t *testing.T) {
	h := newPortalTestHarness(t)
	fxA := h.newFixture(t, "acme")
	fxB := h.newFixture(t, "beta")

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/engagements/"+fxB.engagement.ID, fxA.cookie))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("client A reading client B's engagement: status = %d, want 404", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Findings
// ---------------------------------------------------------------------------------------------

func TestListFindingsFiltersBySeverity(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, func(in *store.FindingInput) {
		in.Title, in.Severity = "high one", domain.SeverityHigh
	})
	mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, func(in *store.FindingInput) {
		in.Title, in.Severity = "critical one", domain.SeverityCritical
	})

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/engagements/"+fx.engagement.ID+"/findings?severity=high", fx.cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out listFindingsResponse
	decodeBody(t, rec, &out)
	if len(out.Items) != 1 || out.Items[0].Severity != "high" {
		t.Fatalf("items = %+v, want exactly one high-severity finding", out.Items)
	}
}

// TestListFindingsHonoursLimitAndSaysThereIsMore replaces the test that used to assert the defect
// this route carried: the route cut the page and answered next_cursor: null, and the old assertion
// required that null, explaining in its own message that paging past the cut did not exist.
//
// The assertion that matters is about the pair. "The response has one item" is satisfied by the old
// behaviour and the new one alike, so on its own it proves nothing; what separates them is whether
// the response admits that something was left out.
func TestListFindingsHonoursLimitAndSaysThereIsMore(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	for i := 0; i < 3; i++ {
		mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, nil)
	}

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/engagements/"+fx.engagement.ID+"/findings?limit=1", fx.cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out listFindingsResponse
	decodeBody(t, rec, &out)
	if len(out.Items) != 1 {
		t.Fatalf("items = %d, want exactly 1 (limit=1)", len(out.Items))
	}
	if out.NextCursor == nil {
		t.Error("next_cursor is null with two more findings past this page: null means \"that was" +
			" all\" in this contract, and a client that believes it stops reading with the list" +
			" two thirds unread and no way to tell")
	}
}

func TestGetFindingReturnsPublishedDetail(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	f := mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, nil)

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/findings/"+f.ID, fx.cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out portalFindingResponse
	decodeBody(t, rec, &out)
	if out.ID != f.ID || out.Title != "SQL Injection in login form" {
		t.Errorf("got = %+v", out)
	}
	if out.EngagementID != fx.engagement.ID {
		t.Errorf("EngagementID = %q, want %q -- the finding-navigation feature reads this to fetch siblings", out.EngagementID, fx.engagement.ID)
	}
}

func TestGetFindingNotFoundForDraft(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	draft, err := h.st.CreateFinding(t.Context(), fx.engagement.ID, store.FindingInput{
		AssetID: fx.asset.ID, Title: "never published", Class: domain.FindingClassVulnerability, Severity: domain.SeverityLow,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/findings/"+draft.ID, fx.cookie))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for a finding never published", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Reports
// ---------------------------------------------------------------------------------------------

func TestListReportsOnlyShowsReleased(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	insertRawReportFile(t, h.db, h.reportRoot, "report-released", fx.engagement.ID, []byte("pdf bytes"), true, "none")
	insertRawReportFile(t, h.db, h.reportRoot, "report-unreleased", fx.engagement.ID, []byte("pdf bytes"), false, "none")

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/engagements/"+fx.engagement.ID+"/reports", fx.cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out []portalReportResponse
	decodeBody(t, rec, &out)
	if len(out) != 1 || out[0].ID != "report-released" {
		t.Fatalf("reports = %+v, want exactly the released one", out)
	}
}
