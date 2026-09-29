// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/report"
	"github.com/mentesan/peart/internal/store"
)

// ---------------------------------------------------------------------------------------------
// GET/PUT engagement compliance-framework selection (task SELECTION-1)
// ---------------------------------------------------------------------------------------------

func TestGetEngagementComplianceFrameworksDefaultsToNISTOnly(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/compliance-frameworks", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[engagementComplianceFrameworksResponse](t, rec)
	if len(got.Frameworks) != 1 || got.Frameworks[0] != "NIST-800-53" {
		t.Fatalf("Frameworks = %v, want exactly [NIST-800-53]", got.Frameworks)
	}
}

func TestSetEngagementComplianceFrameworksEchoesEnabledSet(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/compliance-frameworks", &admin,
		map[string]any{"frameworks": []string{"LGPD"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[engagementComplianceFrameworksResponse](t, rec)
	if len(got.Frameworks) != 2 || got.Frameworks[0] != "NIST-800-53" || got.Frameworks[1] != "LGPD" {
		t.Fatalf("Frameworks = %v, want [NIST-800-53 LGPD]", got.Frameworks)
	}

	// A fresh GET reads back exactly what the PUT just wrote, not a value only the PUT's own
	// response happens to carry.
	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/compliance-frameworks", &admin, nil)
	got = decodeBody[engagementComplianceFrameworksResponse](t, rec)
	if len(got.Frameworks) != 2 || got.Frameworks[1] != "LGPD" {
		t.Fatalf("Frameworks after GET = %v, want [NIST-800-53 LGPD]", got.Frameworks)
	}
}

// TestSetEngagementComplianceFrameworksRejectsNIST is the HTTP-level proof of
// store.ErrComplianceFrameworkAlwaysOn's own reasoning, caught here by
// setEngagementComplianceFrameworksBody.validate before the request ever reaches the store: NIST is
// always enabled and this route is not where it gets toggled. Asserts on the FieldError's own
// message, not just the 422 status: naming NIST is rejected for a different, more specific reason
// than naming an unrecognized framework, and only checking the status code would not tell the two
// apart if the specific branch ever silently fell through to the generic one.
func TestSetEngagementComplianceFrameworksRejectsNIST(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/compliance-frameworks", &admin,
		map[string]any{"frameworks": []string{"NIST-800-53"}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if len(prob.Errors) != 1 || !strings.Contains(prob.Errors[0].Message, "always enabled") {
		t.Fatalf("Errors = %+v, want a message naming NIST as always enabled", prob.Errors)
	}
}

func TestSetEngagementComplianceFrameworksRejectsUnknown(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/compliance-frameworks", &admin,
		map[string]any{"frameworks": []string{"ISO-27001"}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestEngagementComplianceFrameworksUnknownEngagementNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/engagements/does-not-exist/compliance-frameworks", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET status = %d, want 404", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodPut, "/engagements/does-not-exist/compliance-frameworks", &admin,
		map[string]any{"frameworks": []string{"LGPD"}})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PUT status = %d, want 404", rec.Code)
	}
}

// TestEngagementComplianceFrameworksNonMemberGetsNotFoundNotForbidden matches every other
// engagement-scoped route's own negation-by-default stance (requireEngagement): a pentester who is
// not a member of the engagement sees not found, never forbidden -- the two must read identically to
// someone probing for engagement ids that do not exist at all.
func TestEngagementComplianceFrameworksNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/compliance-frameworks", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET status = %d, want 404", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/compliance-frameworks", &nonMember,
		map[string]any{"frameworks": []string{"LGPD"}})
	if rec.Code != http.StatusNotFound {
		t.Errorf("PUT status = %d, want 404", rec.Code)
	}
}

// TestEngagementComplianceFrameworksMemberPentesterAllowed is the positive half of the
// Authenticated() stance the ticket explicitly asks for: unlike PUT /engagements/{id}/frameworks
// (AdminOnly, an installation-wide catalogue assignment), this route is available to any actor who
// is a member of the engagement, admin or pentester alike.
func TestEngagementComplianceFrameworksMemberPentesterAllowed(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	member := pentesterActor(memberOf(e.ID))

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/compliance-frameworks", &member,
		map[string]any{"frameworks": []string{"GDPR"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/compliance-frameworks", &member, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
}

func TestEngagementComplianceFrameworksRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/compliance-frameworks", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// GET/PUT/DELETE compliance controls and overrides
// ---------------------------------------------------------------------------------------------

func TestGetFindingComplianceControlsEmptyByDefault(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/compliance-controls", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[findingComplianceControlsResponse](t, rec)
	if len(got.Controls) != 0 || len(got.Overrides) != 0 {
		t.Errorf("Controls/Overrides = %+v/%+v, want both empty for a finding with no links or curation",
			got.Controls, got.Overrides)
	}
}

func TestPutComplianceOverrideAddFullCycle(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/compliance-overrides", &admin,
		map[string]any{
			"framework": "NIST-800-53", "control": "SC-8", "op": "add",
			"relation": "mitigates", "confidence": "high",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	after := decodeBody[findingComplianceControlsResponse](t, rec)
	if len(after.Controls) != 1 || after.Controls[0].ControlID != "SC-8" || !after.Controls[0].Curated {
		t.Fatalf("Controls = %+v, want exactly one curated SC-8 control", after.Controls)
	}
	if len(after.Overrides) != 1 || after.Overrides[0].Control != "SC-8" {
		t.Fatalf("Overrides = %+v, want exactly one SC-8 row", after.Overrides)
	}
	overrideID := after.Overrides[0].ID
	if overrideID == "" {
		t.Fatal("Overrides[0].ID is empty, want it set")
	}
	if after.Overrides[0].CreatedBy == nil || *after.Overrides[0].CreatedBy != admin.UserID {
		t.Errorf("Overrides[0].CreatedBy = %v, want %q", after.Overrides[0].CreatedBy, admin.UserID)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/findings/"+created.ID+"/compliance-overrides/"+overrideID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/compliance-controls", &admin, nil)
	final := decodeBody[findingComplianceControlsResponse](t, rec)
	if len(final.Controls) != 0 || len(final.Overrides) != 0 {
		t.Errorf("Controls/Overrides after DELETE = %+v/%+v, want both empty again", final.Controls, final.Overrides)
	}
}

func TestPutComplianceOverrideValidation(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	tests := []struct {
		name string
		body map[string]any
	}{
		{"unknown framework", map[string]any{
			"framework": "ISO-27001", "control": "SC-8", "op": "add", "relation": "mitigates", "confidence": "high",
		}},
		{"malformed control id", map[string]any{
			"framework": "NIST-800-53", "control": "not-a-control", "op": "add",
			"relation": "mitigates", "confidence": "high",
		}},
		{"unknown op", map[string]any{
			"framework": "NIST-800-53", "control": "SC-8", "op": "bogus", "relation": "mitigates", "confidence": "high",
		}},
		{"add missing relation", map[string]any{
			"framework": "NIST-800-53", "control": "SC-8", "op": "add", "confidence": "high",
		}},
		{"remove carries relation", map[string]any{
			"framework": "NIST-800-53", "control": "SC-8", "op": "remove", "relation": "mitigates",
		}},
		{"conditional confidence without condition", map[string]any{
			"framework": "NIST-800-53", "control": "SC-8", "op": "add", "relation": "mitigates", "confidence": "conditional",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/compliance-overrides", &admin, tt.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestPutComplianceOverrideRemoveDoesNotRequireRelation(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/compliance-overrides", &admin,
		map[string]any{"framework": "NIST-800-53", "control": "AC-3", "op": "remove"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestComplianceControlRoutesNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	body := map[string]any{
		"framework": "NIST-800-53", "control": "SC-8", "op": "add", "relation": "mitigates", "confidence": "high",
	}
	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/compliance-controls", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET status = %d, want 404", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/compliance-overrides", &nonMember, body)
	if rec.Code != http.StatusNotFound {
		t.Errorf("PUT status = %d, want 404", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodDelete, "/findings/"+created.ID+"/compliance-overrides/bogus-id", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("DELETE status = %d, want 404", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// GET /reports/{reportId}/compliance-review
// ---------------------------------------------------------------------------------------------

func TestComplianceReviewHandlerListsManifestFindingsWithCuration(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	ctx := context.Background()
	findings, err := st.ListFindings(ctx, fx.engagement.ID, store.FindingFilter{}, "", "", 10)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("len(findings) = %d, want 1 (newReportsTestFixture's own)", len(findings))
	}
	findingID := findings[0].ID

	rec := doRequest(t, mux, http.MethodPut, "/findings/"+findingID+"/compliance-overrides", &admin,
		map[string]any{
			"framework": "NIST-800-53", "control": "SC-8", "op": "add", "relation": "mitigates", "confidence": "high",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT compliance-overrides status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("submit status = %d, body = %s", rec.Code, rec.Body.String())
	}
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close()

	rec = doRequest(t, mux, http.MethodGet, "/reports/"+submitted.ID+"/compliance-review", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("compliance-review status = %d, body = %s", rec.Code, rec.Body.String())
	}
	review := decodeBody[[]complianceReviewFindingResponse](t, rec)
	if len(review) != 1 {
		t.Fatalf("len(review) = %d, want 1", len(review))
	}
	if review[0].FindingID != findingID {
		t.Errorf("review[0].FindingID = %q, want %q", review[0].FindingID, findingID)
	}
	if len(review[0].Controls) != 1 || review[0].Controls[0].ControlID != "SC-8" || !review[0].Controls[0].Curated {
		t.Fatalf("review[0].Controls = %+v, want exactly one curated SC-8 control", review[0].Controls)
	}

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	rec = doRequest(t, mux, http.MethodGet, "/reports/"+submitted.ID+"/compliance-review", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("non-member status = %d, want 404", rec.Code)
	}
}
