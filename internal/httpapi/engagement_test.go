package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

func mustGenerateMaster(t *testing.T) *crypto.MasterIdentity {
	t.Helper()
	m, err := crypto.GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("GenerateMasterIdentity: %v", err)
	}
	return m
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "peart.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	return store.New(db)
}

func newTestMux(t *testing.T, st *store.Store) *http.ServeMux {
	t.Helper()
	r := NewRouter()
	RegisterEngagementRoutes(r, st)
	RegisterFindingRoutes(r, st)
	RegisterPublishRoutes(r, st)
	RegisterRetestRoutes(r, st)
	RegisterCoverageRoutes(r, st)
	RegisterEvidenceRoutes(r, st, mustGenerateMaster(t), t.TempDir(), evidence.DefaultLimits)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return mux
}

func adminActor() Actor {
	return Actor{UserID: "admin-1", Role: domain.UserRoleAdmin}
}

// pentesterActor returns a pentester Actor whose membership of any engagement is exactly what
// member reports -- a stand-in for internal/store.IsEngagementMember, since no session-to-actor
// middleware exists yet (the gap flagged since task 4.2) to populate a real one from a request.
func pentesterActor(member func(ctx context.Context, engagementID string) (bool, error)) Actor {
	return Actor{UserID: "pentester-1", Role: domain.UserRolePentester, IsEngagementMember: member}
}

func memberOf(engagementID string) func(context.Context, string) (bool, error) {
	return func(_ context.Context, id string) (bool, error) { return id == engagementID, nil }
}

func doRequest(t *testing.T, mux *http.ServeMux, method, path string, actor *Actor, body any) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	ctx := req.Context()
	if actor != nil {
		ctx = WithActor(ctx, *actor)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode response body: %v (body: %s)", err, rec.Body.String())
	}
	return v
}

// ---------------------------------------------------------------------------------------------
// Client
// ---------------------------------------------------------------------------------------------

func TestClientCreateGetListUpdateDelete(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/clients", &admin, clientBody{
		LegalName: "Acme S.A.", DisplayName: "Acme", Notes: "some notes", IsActive: true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /clients status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[clientResponse](t, rec)
	if created.ID == "" || created.LegalName != "Acme S.A." || created.Notes != "some notes" {
		t.Fatalf("created = %+v", created)
	}

	rec = doRequest(t, mux, http.MethodGet, "/clients/"+created.ID, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /clients/{id} status = %d", rec.Code)
	}
	got := decodeBody[clientResponse](t, rec)
	if got != created {
		t.Fatalf("GET = %+v, want %+v", got, created)
	}

	rec = doRequest(t, mux, http.MethodGet, "/clients", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /clients status = %d", rec.Code)
	}
	list := decodeBody[Page[clientResponse]](t, rec)
	if len(list.Items) != 1 || list.Items[0] != created {
		t.Fatalf("GET /clients items = %+v, want [%+v]", list.Items, created)
	}

	// PATCH with only display_name set: legal_name and notes, which the body omits, must survive
	// unchanged -- the merge-before-overwrite behavior internal/store/engagement.go's doc comment
	// requires of this handler, not a raw pass-through to UpdateClient.
	rec = doRequest(t, mux, http.MethodPatch, "/clients/"+created.ID, &admin, map[string]any{
		"display_name": "Acme Corp",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /clients/{id} status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[clientResponse](t, rec)
	if updated.DisplayName != "Acme Corp" {
		t.Errorf("DisplayName = %q, want %q", updated.DisplayName, "Acme Corp")
	}
	if updated.LegalName != "Acme S.A." {
		t.Errorf("LegalName = %q after a patch that never mentioned it, want it unchanged: %q", updated.LegalName, "Acme S.A.")
	}
	if updated.Notes != "some notes" {
		t.Errorf("Notes = %q after a patch that never mentioned it, want it unchanged", updated.Notes)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/clients/"+created.ID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /clients/{id} status = %d", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodGet, "/clients/"+created.ID, &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET after delete status = %d, want 404", rec.Code)
	}
}

func TestCreateClientRejectsMissingRequiredFields(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/clients", &admin, clientBody{Notes: "no name at all"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	p := decodeBody[Problem](t, rec)
	if len(p.Errors) != 2 {
		t.Fatalf("Errors = %+v, want one entry each for legal_name and display_name", p.Errors)
	}
}

func TestCreateClientForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodPost, "/clients", &pentester, clientBody{LegalName: "Acme", DisplayName: "Acme"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (client management is admin only, regardless of resource state)", rec.Code)
	}
}

func TestClientRoutesRequireAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/clients", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 with no Actor in context", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Engagement: the negation-by-default property this task names directly
// ---------------------------------------------------------------------------------------------

func mustCreateTestEngagement(t *testing.T, st *store.Store) store.Engagement {
	t.Helper()
	c, err := st.CreateClient(context.Background(), store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme"})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(context.Background(), store.EngagementInput{ClientID: c.ID, Title: "Q1 web app test"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	return e
}

// TestGetEngagementNonMemberGetsNotFoundNotForbidden is the test the task asks for by name: a
// pentester with no engagement_member row for this engagement must see the same response an
// entirely nonexistent id would produce -- not a 403, which would itself confirm the engagement
// exists.
func TestGetEngagementNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID, &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	got := decodeBody[Problem](t, rec)
	if got.Type == problemTypeForbidden {
		t.Fatal("response is a Forbidden problem, which itself confirms the engagement exists")
	}
}

// TestGetEngagementNonMemberAndNonexistentAreIndistinguishable directly compares the two response
// bodies a non-member pentester can produce: a real engagement they are not linked to, and an id
// that names nothing at all. Task 5.5's own wording ("para não confirmar existência") is only
// actually satisfied if these two cases are not just both 404, but byte-for-byte the same Problem.
func TestGetEngagementNonMemberAndNonexistentAreIndistinguishable(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	recReal := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID, &nonMember, nil)
	recFake := doRequest(t, mux, http.MethodGet, "/engagements/does-not-exist-at-all", &nonMember, nil)

	if recReal.Code != recFake.Code {
		t.Fatalf("status codes differ: real engagement (not a member) = %d, nonexistent id = %d", recReal.Code, recFake.Code)
	}
	if recReal.Body.String() != recFake.Body.String() {
		t.Fatalf("response bodies differ:\nreal, non-member: %s\nnonexistent: %s", recReal.Body.String(), recFake.Body.String())
	}
}

func TestGetEngagementMemberSucceeds(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	member := pentesterActor(memberOf(e.ID))

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID, &member, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[engagementResponse](t, rec)
	if got.ID != e.ID {
		t.Fatalf("ID = %q, want %q", got.ID, e.ID)
	}
}

func TestGetEngagementAdminSeesEvenWithoutMembership(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: an admin is never membership restricted", rec.Code)
	}
}

// TestListEngagementsScopesToRealMembershipForPentester proves the list route filters through the
// real engagement_member table via EngagementFilter.MemberUserID, not through Actor's injected
// IsEngagementMember closure -- that closure only backs the single-resource check requireEngagement
// runs (see CanSeeEngagement, actor.go). A pentester with no membership row anywhere sees an empty
// list, never an error and never another actor's engagement: silence, not a 403, is what "negação
// por padrão" looks like for a list endpoint. internal/store/engagement_test.go's
// TestListEngagementsFilter covers the positive case -- a real membership row making an engagement
// appear -- since only code inside package store may set one up without a dedicated store method,
// which does not exist until task 5.12's members route adds it.
func TestListEngagementsScopesToRealMembershipForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	mustCreateTestEngagement(t, st)
	mustCreateTestEngagement(t, st)

	pentester := pentesterActor(memberOf("irrelevant-to-list-filtering"))
	rec := doRequest(t, mux, http.MethodGet, "/engagements", &pentester, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	page := decodeBody[Page[engagementResponse]](t, rec)
	if len(page.Items) != 0 {
		t.Fatalf("items = %+v, want none: this pentester has no engagement_member row at all", page.Items)
	}

	admin := adminActor()
	rec = doRequest(t, mux, http.MethodGet, "/engagements", &admin, nil)
	page = decodeBody[Page[engagementResponse]](t, rec)
	if len(page.Items) != 2 {
		t.Fatalf("admin items = %+v, want both engagements: an admin is never membership restricted", page.Items)
	}
}

func TestUpdateEngagementPreservesFieldsNotInThePatch(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID, &admin, map[string]any{
		"client_id": e.ClientID,
		"title":     "Renamed engagement",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[engagementResponse](t, rec)
	if got.Title != "Renamed engagement" {
		t.Errorf("Title = %q, want the patched value", got.Title)
	}
	if got.Status != string(domain.EngagementPlanning) {
		t.Errorf("Status = %q, want it unchanged from creation's default (%q)", got.Status, domain.EngagementPlanning)
	}
}

func TestUpdateEngagementForbiddenForPentesterRegardlessOfMembership(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	member := pentesterActor(memberOf(e.ID))

	rec := doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID, &member, map[string]any{"title": "x"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: engagement management is admin only per docs/prd.md", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Asset
// ---------------------------------------------------------------------------------------------

func TestAssetCreateListUpdateDelete(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/assets", &admin, assetBody{
		Name: "app.example.com", Kind: string(domain.AssetKindWebApp),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST asset status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[assetResponse](t, rec)
	if created.EngagementID != e.ID {
		t.Fatalf("EngagementID = %q, want %q", created.EngagementID, e.ID)
	}

	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/assets", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET assets status = %d", rec.Code)
	}
	list := decodeBody[[]assetResponse](t, rec)
	if len(list) != 1 || list[0] != created {
		t.Fatalf("list = %+v, want [%+v]", list, created)
	}

	rec = doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID+"/assets/"+created.ID, &admin, map[string]any{
		"scope_text": "in scope: /api/*",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH asset status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[assetResponse](t, rec)
	if updated.ScopeText != "in scope: /api/*" {
		t.Errorf("ScopeText = %q", updated.ScopeText)
	}
	if updated.Name != created.Name {
		t.Errorf("Name = %q after a patch that never mentioned it, want it unchanged", updated.Name)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/engagements/"+e.ID+"/assets/"+created.ID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE asset status = %d", rec.Code)
	}
}

// TestListAssetsNonMemberGetsNotFoundNotForbidden extends the engagement-level negation-by-default
// property to assets: listing the assets of an engagement the pentester is not linked to must read
// exactly like listing the assets of an engagement that does not exist.
func TestListAssetsNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/assets", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	got := decodeBody[Problem](t, rec)
	if got.Type != problemTypeNotFound {
		t.Fatalf("Type = %q, want %q", got.Type, problemTypeNotFound)
	}
}

func TestListAssetsMemberSucceeds(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	member := pentesterActor(memberOf(e.ID))

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/assets", &member, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateAssetForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	member := pentesterActor(memberOf(e.ID))

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/assets", &member, assetBody{
		Name: "x", Kind: string(domain.AssetKindWebApp),
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: asset management is admin only per docs/prd.md", rec.Code)
	}
}

func TestCreateAssetRequiresKindOtherWhenKindIsOther(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/assets", &admin, assetBody{
		Name: "mystery box", Kind: string(domain.AssetKindOther),
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}
