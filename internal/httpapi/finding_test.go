// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

var findingTestAccountSeq int64

// mustCreateActorWithAccount creates a real internal user_account row and returns an Actor backed
// by it. Plain adminActor()/pentesterActor() (engagement_test.go) use an arbitrary UserID string
// good enough for routes that never write it anywhere; finding.created_by is a real foreign key to
// user_account, so a handler that reaches CreateFinding needs an id that actually exists, or the
// insert fails on the same FOREIGN KEY constraint any other bogus reference would.
func mustCreateActorWithAccount(t *testing.T, st *store.Store, role domain.UserRole, member func(context.Context, string) (bool, error)) Actor {
	t.Helper()
	n := atomic.AddInt64(&findingTestAccountSeq, 1)
	userID, err := st.CreateInternalAccount(
		context.Background(), store.CLIActor(), fmt.Sprintf("actor-%d@example.com", n), "Test Actor",
		role, "placeholder-hash", fmt.Sprintf("token-hash-%d", n), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	return Actor{UserID: userID, Role: role, IsEngagementMember: member}
}

func mustCreateTestAsset(t *testing.T, st *store.Store, engagementID string) store.Asset {
	t.Helper()
	a, err := st.CreateAsset(context.Background(), engagementID, store.AssetInput{
		Name: "app.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	return a
}

func mustCreateTestFinding(t *testing.T, st *store.Store, engagementID, assetID string) store.Finding {
	t.Helper()
	f, err := st.CreateFinding(context.Background(), engagementID, store.FindingInput{
		AssetID: assetID, Title: "Test finding", Severity: domain.SeverityHigh,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	return f
}

// ---------------------------------------------------------------------------------------------
// CRUD
// ---------------------------------------------------------------------------------------------

func TestFindingCreateGetListUpdate(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, findingBody{
		AssetID: a.ID, Title: "SQL injection in login", Severity: string(domain.SeverityCritical),
		CVSSVector: strPtr("CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"), CVSSScore: f64Ptr(9.8),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST finding status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingResponse](t, rec)
	if created.ID == "" || created.DisplayID == "" {
		t.Fatalf("created = %+v", created)
	}
	if created.EngagementID != e.ID || created.AssetID != a.ID {
		t.Errorf("scope = engagement %q asset %q, want %q / %q", created.EngagementID, created.AssetID, e.ID, a.ID)
	}
	if created.Class != string(domain.FindingClassVulnerability) {
		t.Errorf("Class = %q, want the default vulnerability", created.Class)
	}
	if created.PublicationState != string(domain.PublicationDraft) {
		t.Errorf("PublicationState = %q, want draft", created.PublicationState)
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET finding status = %d", rec.Code)
	}
	got := decodeBody[findingResponse](t, rec)
	if got.ID != created.ID || got.Title != created.Title {
		t.Fatalf("GET = %+v, want %+v", got, created)
	}

	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/findings", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET list status = %d", rec.Code)
	}
	page := decodeBody[Page[findingSummaryResponse]](t, rec)
	if len(page.Items) != 1 || page.Items[0].ID != created.ID {
		t.Fatalf("list items = %+v, want [%s]", page.Items, created.ID)
	}

	// PATCH with only title set: severity, cvss_vector and everything else the body omits must
	// survive unchanged.
	rec = doRequest(t, mux, http.MethodPatch, "/findings/"+created.ID, &admin, map[string]any{
		"title": "SQL injection in login (confirmed)",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[findingResponse](t, rec)
	if updated.Title != "SQL injection in login (confirmed)" {
		t.Errorf("Title = %q, want the patched value", updated.Title)
	}
	if updated.Severity != string(domain.SeverityCritical) {
		t.Errorf("Severity = %q after a patch that never mentioned it, want it unchanged", updated.Severity)
	}
	if updated.CVSSVector == nil || *updated.CVSSVector != "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H" {
		t.Errorf("CVSSVector = %v after a patch that never mentioned it, want it unchanged", updated.CVSSVector)
	}
	if updated.DisplayID != created.DisplayID {
		t.Errorf("display_id changed across an update: %q -> %q", created.DisplayID, updated.DisplayID)
	}
}

// TestFindingRiskCreateGetPatch is task FIELD-RISK's own required proof at the HTTP layer: risk
// round-trips through create and GET, a PATCH that never mentions risk leaves it untouched (the same
// "everything the body omits survives unchanged" contract every other content field already has),
// and a PATCH that does set risk applies it.
func TestFindingRiskCreateGetPatch(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, findingBody{
		AssetID: a.ID, Title: "SQL injection in login", Severity: string(domain.SeverityCritical),
		Risk: "Client data exposure and reputational damage if exploited.",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST finding status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingResponse](t, rec)
	if created.Risk != "Client data exposure and reputational damage if exploited." {
		t.Errorf("created.Risk = %q, want the value the create body set", created.Risk)
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET finding status = %d", rec.Code)
	}
	got := decodeBody[findingResponse](t, rec)
	if got.Risk != created.Risk {
		t.Errorf("GET Risk = %q, want %q", got.Risk, created.Risk)
	}

	// PATCH that never mentions risk: it must survive unchanged, the same contract every other
	// content field already has (TestFindingCreateGetListUpdate's own severity/cvss_vector case).
	rec = doRequest(t, mux, http.MethodPatch, "/findings/"+created.ID, &admin, map[string]any{
		"title": "SQL injection in login (confirmed)",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
	}
	untouched := decodeBody[findingResponse](t, rec)
	if untouched.Risk != created.Risk {
		t.Errorf("Risk after a PATCH that never mentioned it = %q, want unchanged %q", untouched.Risk, created.Risk)
	}

	// PATCH that does set risk.
	rec = doRequest(t, mux, http.MethodPatch, "/findings/"+created.ID, &admin, map[string]any{
		"risk": "Regulatory fines under GDPR if personal data is exposed.",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
	}
	patched := decodeBody[findingResponse](t, rec)
	if patched.Risk != "Regulatory fines under GDPR if personal data is exposed." {
		t.Errorf("Risk after a PATCH that set it = %q, want the patched value", patched.Risk)
	}
	if patched.Title != untouched.Title {
		t.Errorf("Title after a PATCH that never mentioned it = %q, want unchanged %q", patched.Title, untouched.Title)
	}
}

func strPtr(s string) *string   { return &s }
func f64Ptr(f float64) *float64 { return &f }
func intPtr(i int) *int         { return &i }

// TestCreateFindingDefaultsRemediationDueDaysBySeverity is task 16.7's own required proof: a create
// body that omits remediation_due_days gets domain.Severity's own default, not zero or nil, and
// remediation_due_on stays nil -- nothing has been released yet.
func TestCreateFindingDefaultsRemediationDueDaysBySeverity(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, findingBody{
		AssetID: a.ID, Title: "Critical finding", Severity: string(domain.SeverityCritical),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST finding status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingResponse](t, rec)
	want := domain.SeverityCritical.DefaultRemediationDueDays()
	if created.RemediationDueDays == nil || *created.RemediationDueDays != want {
		t.Errorf("RemediationDueDays = %v, want %d (domain.SeverityCritical's own default)", created.RemediationDueDays, want)
	}
	if created.RemediationDueOn != nil {
		t.Errorf("RemediationDueOn = %v, want nil: nothing has been released yet", created.RemediationDueOn)
	}
}

// TestCreateFindingAcceptsExplicitRemediationDueDays proves an explicit value overrides the
// severity default, per this task's own "sempre personalizável pelo pentester."
func TestCreateFindingAcceptsExplicitRemediationDueDays(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, findingBody{
		AssetID: a.ID, Title: "Custom window", Severity: string(domain.SeverityInfo),
		RemediationDueDays: intPtr(3),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST finding status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingResponse](t, rec)
	if created.RemediationDueDays == nil || *created.RemediationDueDays != 3 {
		t.Errorf("RemediationDueDays = %v, want a pointer to 3 (the caller's own override, not severity's default)", created.RemediationDueDays)
	}
}

// TestUpdateFindingRemediationDueDaysAndRejectsNegative proves the field stays editable after
// creation, and that validateFindingInput refuses a negative day count.
func TestUpdateFindingRemediationDueDaysAndRejectsNegative(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPatch, "/findings/"+f.ID, &admin, map[string]any{
		"remediation_due_days": 21,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[findingResponse](t, rec)
	if updated.RemediationDueDays == nil || *updated.RemediationDueDays != 21 {
		t.Errorf("RemediationDueDays = %v, want a pointer to 21", updated.RemediationDueDays)
	}

	rec = doRequest(t, mux, http.MethodPatch, "/findings/"+f.ID, &admin, map[string]any{
		"remediation_due_days": -1,
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH with a negative remediation_due_days status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestFindingBodyCannotSetRemediationDueOnDirectly proves task 16.7's own point by its cause:
// remediation_due_on is derived from remediation_due_days and the publication date, and no request
// body can reach it.
//
// The comment that used to sit here said the guarantee was that "json.Decode silently drops it, the
// same way any unknown field is dropped". That stopped being true with task
// THE-BODY-IS-REFUSED-WHEN-IT-CARRIES-WHAT-NOBODY-DECLARED, and it was never the guarantee: the
// silent drop was a consequence of no field declaring that name, which is the thing worth asserting.
// A test that only asserted the new 422 would pass with the field declared and written.
func TestFindingBodyCannotSetRemediationDueOnDirectly(t *testing.T) {
	const protected = "remediation_due_on"

	t.Run("every route refuses a body carrying it", func(t *testing.T) {
		st := newTestStore(t)
		mux := newTestMux(t, st)
		e := mustCreateTestEngagement(t, st)
		a := mustCreateTestAsset(t, st, e.ID)
		admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

		assertSmuggledFieldIsRefused(t, doRequest(t, mux, http.MethodPost,
			"/engagements/"+e.ID+"/findings", &admin, map[string]any{
				"asset_id": a.ID, "title": "Attempted direct date",
				"severity": string(domain.SeverityLow), protected: "2020-01-01",
			}), "POST /engagements/{id}/findings", protected)

		created := mustCreateFindingForRetest(t, mux, e.ID, a.ID, admin)
		assertSmuggledFieldIsRefused(t, doRequest(t, mux, http.MethodPatch,
			"/findings/"+created.ID, &admin, map[string]any{protected: "2020-01-01"}),
			"PATCH /findings/{id}", protected)
	})

	t.Run("no request type declares it", func(t *testing.T) {
		assertNoJSONTagNamed(t, protected, map[string]reflect.Type{
			"findingBody (POST /engagements/{id}/findings)": reflect.TypeOf(findingBody{}),
			"findingPatch (PATCH /findings/{id})":           reflect.TypeOf(findingPatch{}),
		})
	})

	t.Run("the date comes from the legitimate route and from nowhere else", func(t *testing.T) {
		st := newTestStore(t)
		mux := newTestMux(t, st)
		e := mustCreateTestEngagement(t, st)
		a := mustCreateTestAsset(t, st, e.ID)
		admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

		created := mustCreateFindingForRetest(t, mux, e.ID, a.ID, admin)
		if created.RemediationDueOn != nil {
			t.Fatalf("a finding created from a clean body carries a due date %v, want none",
				created.RemediationDueOn)
		}

		rec := doRequest(t, mux, http.MethodPatch, "/findings/"+created.ID, &admin,
			map[string]any{"title": "Renamed by a clean patch"})
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if patched := decodeBody[findingResponse](t, rec); patched.RemediationDueOn != nil {
			t.Errorf("a clean patch left a due date %v, want none", patched.RemediationDueOn)
		}

		// The legitimate input, which is the window in days: the date is derived from it, and this
		// is what makes the assertions above mean "nothing wrote it" rather than "nothing can".
		rec = doRequest(t, mux, http.MethodPatch, "/findings/"+created.ID, &admin,
			map[string]any{"remediation_due_days": 30})
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH with remediation_due_days status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if got := decodeBody[findingResponse](t, rec); got.RemediationDueDays == nil {
			t.Errorf("remediation_due_days did not take effect, so this arm proves nothing: %+v", got)
		}
	})
}

func TestCreateFindingRejectsMissingRequiredFields(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, findingBody{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	p := decodeBody[Problem](t, rec)
	if len(p.Errors) < 3 {
		t.Fatalf("Errors = %+v, want at least asset_id, title and severity", p.Errors)
	}
}

func TestCreateFindingRejectsCVSSOnNonVulnerabilityClass(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, findingBody{
		AssetID: a.ID, Title: "Weak logging", Severity: string(domain.SeverityLow),
		Class: string(domain.FindingClassObservation), CVSSScore: f64Ptr(5.0),
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestDeleteFindingRemovesIt is task 14.9's own HTTP-level happy path: DELETE /findings/{id} existed
// in api/openapi.yaml since it was first written, never registered until this task.
func TestDeleteFindingRemovesIt(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := adminActor()
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	rec := doRequest(t, mux, http.MethodDelete, "/findings/"+f.ID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+f.ID, &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET after delete status = %d, want 404: the finding must actually be gone", rec.Code)
	}
}

// TestDeleteFindingRefusedWhenPublished is the refusal task 14.9 exists to surface over HTTP:
// CLAUDE.md invariant 8 forbids destroying a published finding_revision, enforced at the store
// layer (internal/store/finding_test.go's own TestDeleteFindingRefusesPublished) and here mapped to
// a clean 422 rather than the raw ON DELETE CASCADE consequence.
func TestDeleteFindingRefusedWhenPublished(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)
	doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)

	rec = doRequest(t, mux, http.MethodDelete, "/findings/"+created.ID, &admin, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("DELETE status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	p := decodeBody[Problem](t, rec)
	if len(p.Errors) != 1 || p.Errors[0].Field != "findingId" {
		t.Fatalf("Errors = %+v, want one entry naming findingId", p.Errors)
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Errorf("GET after a refused delete status = %d, want 200: the finding must still exist", rec.Code)
	}
}

// TestDeleteFindingByIdentifierFromAnotherEngagementIsNotFound mirrors
// TestUpdateFindingByIdentifierFromAnotherEngagementIsNotFound below: a pentester not a member of
// the finding's own engagement must see 404, never 403 or a successful delete of something outside
// its own scope -- the identifier alone must never be enough.
func TestDeleteFindingByIdentifierFromAnotherEngagementIsNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	nonMember := pentesterActor(func(context.Context, string) (bool, error) { return false, nil })

	rec := doRequest(t, mux, http.MethodDelete, "/findings/"+f.ID, &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// TestUpdateFindingNeverWipesDispositionOrMappings is the data-loss regression this task's own
// design has to avoid: FindingInput's HTTP schema has no disposition or mappings fields at all
// (they route through /findings/{id}/disposition and /mappings, neither built yet), so a naive
// PATCH that treated their absence as "clear them" would silently destroy state this endpoint was
// never asked to touch.
func TestUpdateFindingNeverWipesDispositionOrMappings(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := adminActor()

	f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: a.ID, Title: "T", Severity: domain.SeverityHigh,
		Disposition: domain.DispositionRiskAccepted, DispositionReason: "accepted by client",
		Mappings: []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"}},
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	rec := doRequest(t, mux, http.MethodPatch, "/findings/"+f.ID, &admin, map[string]any{"title": "T renamed"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[findingResponse](t, rec)
	if updated.Disposition != string(domain.DispositionRiskAccepted) {
		t.Errorf("Disposition = %q, want it preserved across a patch this route cannot express a disposition change through", updated.Disposition)
	}
	if updated.DispositionReason != "accepted by client" {
		t.Errorf("DispositionReason = %q, want it preserved", updated.DispositionReason)
	}
	if len(updated.Mappings) != 1 || updated.Mappings[0].Code != "CWE-89" {
		t.Errorf("Mappings = %v, want the original CWE-89 mapping preserved", updated.Mappings)
	}
}

// ---------------------------------------------------------------------------------------------
// Negation by default: the property this task names directly
// ---------------------------------------------------------------------------------------------

func TestGetFindingNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	rec := doRequest(t, mux, http.MethodGet, "/findings/"+f.ID, &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	got := decodeBody[Problem](t, rec)
	if got.Type == problemTypeForbidden {
		t.Fatal("response is a Forbidden problem, which itself confirms the finding exists")
	}
}

// TestGetFindingByIdentifierFromAnotherEngagementIsNotFound is the test this task's own prompt
// names explicitly: "acesso direto por identificador a um achado de outro engajamento." A
// pentester who is a real member of engagement A must not be able to read a finding that belongs
// to engagement B just by knowing its id -- having legitimate access to *an* engagement is not the
// same as having access to *this* one. api/openapi.yaml addresses findings by a flat,
// engagement-independent path, so this is the one property standing between that shape and an
// IDOR: requireFinding must derive the finding's real engagement from the row itself, never trust
// a claim, and there is no engagementId parameter here for a client to even supply one.
func TestGetFindingByIdentifierFromAnotherEngagementIsNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	engagementA := mustCreateTestEngagement(t, st)
	engagementB := mustCreateTestEngagement(t, st)
	assetB := mustCreateTestAsset(t, st, engagementB.ID)
	findingInB := mustCreateTestFinding(t, st, engagementB.ID, assetB.ID)

	// A pentester with real, legitimate membership of engagement A only.
	memberOfAOnly := pentesterActor(memberOf(engagementA.ID))

	rec := doRequest(t, mux, http.MethodGet, "/findings/"+findingInB.ID, &memberOfAOnly, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: membership of engagement A must not leak a finding from engagement B", rec.Code)
	}

	recFake := doRequest(t, mux, http.MethodGet, "/findings/does-not-exist-at-all", &memberOfAOnly, nil)
	if rec.Body.String() != recFake.Body.String() {
		t.Fatalf("response bodies differ:\ncross-engagement finding: %s\nnonexistent finding: %s", rec.Body.String(), recFake.Body.String())
	}
}

func TestGetFindingMemberOfItsOwnEngagementSucceeds(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	member := pentesterActor(memberOf(e.ID))

	rec := doRequest(t, mux, http.MethodGet, "/findings/"+f.ID, &member, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateFindingByIdentifierFromAnotherEngagementIsNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	engagementA := mustCreateTestEngagement(t, st)
	engagementB := mustCreateTestEngagement(t, st)
	assetB := mustCreateTestAsset(t, st, engagementB.ID)
	findingInB := mustCreateTestFinding(t, st, engagementB.ID, assetB.ID)
	memberOfAOnly := pentesterActor(memberOf(engagementA.ID))

	rec := doRequest(t, mux, http.MethodPatch, "/findings/"+findingInB.ID, &memberOfAOnly, map[string]any{"title": "hijacked"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestListFindingsNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/findings", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestCreateFindingNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &nonMember, findingBody{
		AssetID: a.ID, Title: "T", Severity: string(domain.SeverityLow),
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: a pentester with no membership must not learn the engagement exists either", rec.Code)
	}
}

// TestMemberPentesterCanCreateAndEditFindings confirms findings are not admin-only the way
// engagement/asset management is: docs/prd.md grants a pentester "achados... nos engajamentos aos
// quais está vinculado" directly, so membership alone -- no admin role -- must be enough.
func TestMemberPentesterCanCreateAndEditFindings(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	member := mustCreateActorWithAccount(t, st, domain.UserRolePentester, memberOf(e.ID))

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &member, findingBody{
		AssetID: a.ID, Title: "Found by pentester", Severity: string(domain.SeverityMedium),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPatch, "/findings/"+created.ID, &member, map[string]any{"title": "Edited by pentester"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
}

// ---------------------------------------------------------------------------------------------
// Filters and sort
// ---------------------------------------------------------------------------------------------

func TestListFindingsSeverityFilterAndSortViaHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := adminActor()
	ctx := context.Background()
	mustSeedFinding := func(title string, sev domain.Severity) {
		if _, err := st.CreateFinding(ctx, e.ID, store.FindingInput{AssetID: a.ID, Title: title, Severity: sev}, nil); err != nil {
			t.Fatalf("CreateFinding: %v", err)
		}
	}
	mustSeedFinding("low one", domain.SeverityLow)
	mustSeedFinding("critical one", domain.SeverityCritical)
	mustSeedFinding("medium one", domain.SeverityMedium)

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/findings?sort=severity", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[findingSummaryResponse]](t, rec)
	if len(page.Items) != 3 || page.Items[0].Title != "critical one" || page.Items[2].Title != "low one" {
		titles := make([]string, len(page.Items))
		for i, it := range page.Items {
			titles[i] = it.Title
		}
		t.Fatalf("order = %v, want [critical one, medium one, low one]", titles)
	}

	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/findings?severity=critical&severity=medium", &admin, nil)
	page = decodeBody[Page[findingSummaryResponse]](t, rec)
	if len(page.Items) != 2 {
		t.Fatalf("severity filter items = %+v, want 2", page.Items)
	}
}

func TestListFindingsRejectsInvalidSortValue(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/findings?sort=bogus", &admin, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestListFindingsTechniqueIDFilterViaHTTP is task COCKPIT-TECHNIQUE-FINDINGS' own HTTP-level proof:
// GET /engagements/{id}/findings?technique_id=... reaches store.FindingFilter.TechniqueID and returns
// only findings linked to that technique -- the cockpit's own "Achados desta técnica" card is this
// route's first real caller.
func TestListFindingsTechniqueIDFilterViaHTTP(t *testing.T) {
	f := setupFindingTechniqueRoutes(t)
	ctx := context.Background()

	if _, err := f.st.LinkTechnique(ctx, f.findingID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique: %v", err)
	}

	rec := doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/findings?technique_id="+f.techniqueID, &f.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[findingSummaryResponse]](t, rec)
	if len(page.Items) != 1 || page.Items[0].ID != f.findingID {
		t.Fatalf("items = %+v, want exactly [%s]", page.Items, f.findingID)
	}

	// otherTechID is a real technique this finding is not linked to -- the negative half.
	rec = doRequest(t, f.mux, http.MethodGet,
		"/engagements/"+f.engagementID+"/findings?technique_id="+f.otherTechID, &f.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page = decodeBody[Page[findingSummaryResponse]](t, rec)
	if len(page.Items) != 0 {
		t.Fatalf("items = %+v, want none: this finding is not linked to otherTechID", page.Items)
	}
}

// TestListFindingsRejectsMalformedTechniqueID proves the format check task COCKPIT-TECHNIQUE-FINDINGS
// asks for: technique_id gets the same looksLikeULID shape check DecodeCursor (page.go) already
// applies, and a value that fails it is a clean 422 with a FieldError, never a 500 -- proven against a
// value shaped like a SQL-injection attempt, not just an arbitrary short string, since the field this
// rejects reaches a bound parameter inside a raw EXISTS clause (finding.go's own listFindingIDs).
func TestListFindingsRejectsMalformedTechniqueID(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet,
		"/engagements/"+e.ID+"/findings?technique_id=not-a-real-id", &admin, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if len(prob.Errors) != 1 || prob.Errors[0].Field != "technique_id" {
		t.Fatalf("Errors = %+v, want exactly one FieldError on technique_id", prob.Errors)
	}
}

// ---------------------------------------------------------------------------------------------
// Severity adjustment
// ---------------------------------------------------------------------------------------------

func TestSetSeverityAdjustmentRequiresReason(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/severity-adjustment", &admin,
		map[string]any{"severity_adjusted": "low"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (no reason given), body = %s", rec.Code, rec.Body.String())
	}
}

func TestSetSeverityAdjustmentRejectsInvalidSeverity(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/severity-adjustment", &admin,
		map[string]any{"severity_adjusted": "catastrophic", "reason": "x"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestSetAndClearSeverityAdjustmentFullCycle(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/severity-adjustment", &admin,
		map[string]any{"severity_adjusted": "low", "reason": "negotiated with client"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	adjusted := decodeBody[findingResponse](t, rec)
	if adjusted.SeverityAdjusted == nil || *adjusted.SeverityAdjusted != "low" {
		t.Errorf("SeverityAdjusted = %v, want a pointer to \"low\"", adjusted.SeverityAdjusted)
	}
	if adjusted.SeverityAdjustReason != "negotiated with client" {
		t.Errorf("SeverityAdjustReason = %q", adjusted.SeverityAdjustReason)
	}
	// The authored severity is untouched: this is an override layered on top, not a rewrite.
	if adjusted.Severity != created.Severity {
		t.Errorf("Severity = %q after adjustment, want it to stay %q", adjusted.Severity, created.Severity)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/findings/"+created.ID+"/severity-adjustment", &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID, &admin, nil)
	cleared := decodeBody[findingResponse](t, rec)
	if cleared.SeverityAdjusted != nil {
		t.Errorf("SeverityAdjusted = %v after DELETE, want nil", cleared.SeverityAdjusted)
	}
}

func TestSeverityAdjustmentRoutesNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	body := map[string]any{"severity_adjusted": "low", "reason": "x"}
	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/severity-adjustment", &nonMember, body)
	if rec.Code != http.StatusNotFound {
		t.Errorf("PUT status = %d, want 404", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodDelete, "/findings/"+created.ID+"/severity-adjustment", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("DELETE status = %d, want 404", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Mappings
// ---------------------------------------------------------------------------------------------

func TestSetFindingMappingsReplacesWholesaleOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	body := completeFindingBody(a.ID)
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, body)
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/mappings", &admin,
		[]domain.FindingMapping{{Taxonomy: "owasp", Code: "A03:2021", Label: "Injection"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[[]domain.FindingMapping](t, rec)
	if len(got) != 1 || got[0].Taxonomy != "owasp" || got[0].Code != "A03:2021" {
		t.Fatalf("response = %+v, want just the OWASP mapping", got)
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID, &admin, nil)
	reread := decodeBody[findingResponse](t, rec)
	if len(reread.Mappings) != 1 || reread.Mappings[0].Taxonomy != "owasp" {
		t.Errorf("GET finding Mappings = %+v, want just the OWASP mapping", reread.Mappings)
	}
}

// TestSetFindingMappingsStoresCuratedCWEInCanonicalForm is task CURATED-CODE-CANONICAL-FORM through the
// route the card writes with: a cwe typed as bare digits is stored as CWE-<digits>, and every read
// answers that form -- the write's own response, the union the card draws, and the finding itself.
// Beside it, a code of another taxonomy and a cwe code the rule does not recognise go through untouched
// and without an error.
func TestSetFindingMappingsStoresCuratedCWEInCanonicalForm(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/mappings", &admin, []domain.FindingMapping{
		{Taxonomy: "cwe", Code: "602", Label: "Client-Side Enforcement"},
		{Taxonomy: "owasp", Code: "602", Label: "not ours to reshape"},
		{Taxonomy: "cwe", Code: "602a", Label: "typed on purpose, or by mistake"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT mappings = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	want := []string{"cwe 602a", "cwe CWE-602", "owasp 602"}
	pairs := func(mappings []domain.FindingMapping) []string {
		out := make([]string, 0, len(mappings))
		for _, m := range mappings {
			out = append(out, m.Taxonomy+" "+m.Code)
		}
		sort.Strings(out)
		return out
	}

	if got := pairs(decodeBody[[]domain.FindingMapping](t, rec)); !reflect.DeepEqual(got, want) {
		t.Errorf("PUT response = %v, want %v", got, want)
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/mappings", &admin, nil)
	var union []domain.FindingMapping
	for _, entry := range decodeBody[findingMappingsResponse](t, rec).Entries {
		union = append(union, entry.FindingMapping)
	}
	if got := pairs(union); !reflect.DeepEqual(got, want) {
		t.Errorf("GET mappings = %v, want %v", got, want)
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID, &admin, nil)
	if got := pairs(decodeBody[findingResponse](t, rec).Mappings); !reflect.DeepEqual(got, want) {
		t.Errorf("GET finding mappings = %v, want %v", got, want)
	}
}

func TestSetFindingMappingsRejectsUnknownTaxonomy(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/mappings", &admin,
		[]domain.FindingMapping{{Taxonomy: "bogus", Code: "X-1"}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestSetFindingMappingsEmptyArrayClearsAll(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	body := completeFindingBody(a.ID)
	body.LibraryItemID = nil
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, body)
	created := decodeBody[findingResponse](t, rec)

	doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/mappings", &admin,
		[]domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-89"}})

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/mappings", &admin, []domain.FindingMapping{})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[[]domain.FindingMapping](t, rec)
	if len(got) != 0 {
		t.Errorf("response = %+v, want empty", got)
	}
}

func TestSetFindingMappingsNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/mappings", &nonMember,
		[]domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-89"}})
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

// TestGetFindingMappingsAnswersTheUnionWithOrigins is the route the editor's Mappings card reads.
// It exists so the union is computed once, on the server, instead of once here and once again in
// JavaScript from the technique catalogue -- see getFindingMappingsHandler's own comment, and
// store.TestFindingMappingUnionAgreesWithPublication for the half that holds it to what publication
// freezes.
func TestGetFindingMappingsAnswersTheUnionWithOrigins(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	// Nothing curated yet: a finding with no mappings of its own and no technique answers an empty
	// array, never null -- the card iterates what it is given.
	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/mappings", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET mappings = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if body := strings.TrimSpace(rec.Body.String()); body != `{"entries":[],"excluded":[]}` {
		t.Errorf("GET mappings on a finding with none = %s, want empty lists, never null: the card "+
			"iterates what it is given", body)
	}

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/mappings", &admin,
		[]domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT mappings = %d: %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/mappings", &admin, nil)
	entries := decodeBody[findingMappingsResponse](t, rec).Entries
	if len(entries) != 1 {
		t.Fatalf("GET mappings = %+v, want the one curated entry", entries)
	}
	if entries[0].Taxonomy != "cwe" || entries[0].Code != "CWE-89" {
		t.Errorf("entry = %+v, want cwe/CWE-89", entries[0])
	}
	if entries[0].Origin != store.MappingOriginCurated {
		t.Errorf("origin = %q, want %q: the pentester wrote this one, and that is what decides the "+
			"chip's badge and, later, whether it may be excluded", entries[0].Origin, store.MappingOriginCurated)
	}
	if entries[0].Label != "SQL Injection" {
		t.Errorf("label = %q, want the curated wording", entries[0].Label)
	}
}

// TestGetFindingMappingsRefusesANonMember holds the deny-by-default rule every finding route carries:
// the classification of a finding is engagement data like any other.
func TestGetFindingMappingsRefusesANonMember(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	nonMember := pentesterActor(func(context.Context, string) (bool, error) { return false, nil })
	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/mappings", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET mappings as a non-member = %d, want 404: a refusal must not confirm the finding "+
			"exists", rec.Code)
	}
}

// TestFindingMappingExclusionsOverHTTP drives the route the editor's "exclude this chip" and
// "restore" actions call, and the read that lets the card show what was excluded instead of letting
// it vanish.
func TestFindingMappingExclusionsOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/mappings/exclusions", &admin,
		[]mappingKeyResponse{{Taxonomy: "cwe", Code: "CWE-79"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT exclusions = %d: %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[[]mappingKeyResponse](t, rec); len(got) != 1 || got[0].Code != "CWE-79" {
		t.Errorf("PUT exclusions returned %+v, want the one pair written", got)
	}

	// Read back: the excluded pair comes back on its own list, never mixed into the entries the
	// finding is classified as.
	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/mappings", &admin, nil)
	body := decodeBody[findingMappingsResponse](t, rec)
	if len(body.Excluded) != 1 || body.Excluded[0].Taxonomy != "cwe" || body.Excluded[0].Code != "CWE-79" {
		t.Errorf("excluded = %+v, want the one pair: the editor needs it to offer restoring", body.Excluded)
	}
	for _, entry := range body.Entries {
		if entry.Code == "CWE-79" {
			t.Errorf("the excluded CWE-79 came back among the entries: %+v", body.Entries)
		}
	}

	// Restoring is sending the set without it -- the same wholesale contract curation has.
	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/mappings/exclusions", &admin,
		[]mappingKeyResponse{})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT exclusions (restore) = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/mappings", &admin, nil)
	if got := decodeBody[findingMappingsResponse](t, rec); len(got.Excluded) != 0 {
		t.Errorf("excluded after restoring = %+v, want none", got.Excluded)
	}
}

// TestFindingMappingExclusionsValidateTheirTaxonomy keeps the write to the same four taxonomies the
// curation route accepts and the table's own CHECK enforces -- refused with a field error rather
// than reaching the database and failing as a constraint nobody can read.
func TestFindingMappingExclusionsValidateTheirTaxonomy(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	for _, tc := range []struct {
		name string
		body []mappingKeyResponse
	}{
		{"an unknown taxonomy", []mappingKeyResponse{{Taxonomy: "stride", Code: "S1"}}},
		{"an empty code", []mappingKeyResponse{{Taxonomy: "cwe", Code: "   "}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/mappings/exclusions", &admin, tc.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("PUT exclusions with %s = %d, want 422: %s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}

// TestFindingMappingExclusionsRefuseANonMember is the deny-by-default rule: excluding a mapping
// changes what a client's report will say, so it is engagement data like any other.
func TestFindingMappingExclusionsRefuseANonMember(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	nonMember := pentesterActor(func(context.Context, string) (bool, error) { return false, nil })
	rec = doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/mappings/exclusions", &nonMember,
		[]mappingKeyResponse{{Taxonomy: "cwe", Code: "CWE-79"}})
	if rec.Code != http.StatusNotFound {
		t.Errorf("PUT exclusions as a non-member = %d, want 404", rec.Code)
	}
}
