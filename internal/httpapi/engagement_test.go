// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/migrations"
)

func mustGenerateMaster(t *testing.T) *crypto.MasterIdentity {
	t.Helper()
	m, err := crypto.GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("GenerateMasterIdentity: %v", err)
	}
	return m
}

// migratedTemplate is one empty, fully migrated database, built once per test binary and handed
// out as bytes for every test database below to be written from. Migrating in place instead is
// what this package's wall clock was made of: each of its ~420 tests opened its own file and
// replayed all twenty migration files into it, and under -race, which instruments
// modernc.org/sqlite's own pure-Go parser and VDBE, that DDL replay ran ~3.5s per test -- an order
// of magnitude above anything the tests themselves do, and the difference between this package
// clearing go test's default 600s timeout and not (task FAST-HASH-TESTS' own measurement, after
// the Argon2 cost it removed stopped being the top term). Writing a finished schema parses no SQL
// at all.
//
// The file is produced with VACUUM INTO for the reason CLAUDE.md gives for backups: it writes a
// self-contained database with no -wal companion, so the bytes read back are the whole database
// and can never be the half of one a copy of a live WAL database would be.
var migratedTemplate = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "peart-httpapi-schema")
	if err != nil {
		return nil, fmt.Errorf("create template directory: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(dir)
	}()

	db, err := store.Open(filepath.Join(dir, "migrate.db"))
	if err != nil {
		return nil, fmt.Errorf("open template: %w", err)
	}
	if err := store.Migrate(context.Background(), db); err != nil {
		return nil, errors.Join(fmt.Errorf("migrate template: %w", err), db.Close())
	}
	vacuumed := filepath.Join(dir, "schema.db")
	if _, err := db.ExecContext(context.Background(), "VACUUM INTO ?", vacuumed); err != nil {
		return nil, errors.Join(fmt.Errorf("vacuum template: %w", err), db.Close())
	}
	if err := db.Close(); err != nil {
		return nil, fmt.Errorf("close template: %w", err)
	}

	schema, err := os.ReadFile(vacuumed)
	if err != nil {
		return nil, fmt.Errorf("read template: %w", err)
	}
	return schema, nil
})

// openMigratedTestDB gives one test its own database, already migrated, closed on cleanup. Every
// caller gets a distinct file under its own t.TempDir: the template is only ever read, never the
// database any test writes to.
func openMigratedTestDB(t *testing.T) *sql.DB {
	t.Helper()
	schema, err := migratedTemplate()
	if err != nil {
		t.Fatalf("migrated template: %v", err)
	}
	path := filepath.Join(t.TempDir(), "peart.db")
	if err := os.WriteFile(path, schema, 0o600); err != nil {
		t.Fatalf("write database from template: %v", err)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	return db
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	return store.New(openMigratedTestDB(t))
}

// TestOpenMigratedTestDBGivesEachCallerAnIndependentMigratedDatabase is migratedTemplate's own
// required proof, and the reason it hands out bytes rather than a path every test could open: a
// database written from the template records every embedded migration as applied, exactly as
// store.Migrate would have left it, and two databases from the same template share nothing -- a
// row written to one is invisible to the other. A template handed out by reference instead of by
// copy would satisfy the first half and silently break every test in this package on the second.
func TestOpenMigratedTestDBGivesEachCallerAnIndependentMigratedDatabase(t *testing.T) {
	ctx := context.Background()
	embedded, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatalf("glob embedded migrations: %v", err)
	}

	first, second := openMigratedTestDB(t), openMigratedTestDB(t)

	for _, tt := range []struct {
		name string
		db   *sql.DB
	}{{"first", first}, {"second", second}} {
		t.Run(tt.name+" is migrated", func(t *testing.T) {
			var applied int
			if err := tt.db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migration`).Scan(&applied); err != nil {
				t.Fatalf("count schema_migration: %v", err)
			}
			if applied != len(embedded) {
				t.Errorf("schema_migration rows = %d, want %d (one per embedded migration)", applied, len(embedded))
			}
		})
	}

	client := store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true}
	if _, err := store.New(first).CreateClient(ctx, client); err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	var others int
	if err := second.QueryRowContext(ctx, `SELECT count(*) FROM client`).Scan(&others); err != nil {
		t.Fatalf("count client: %v", err)
	}
	if others != 0 {
		t.Errorf("client rows in the second database = %d, want 0: the two share storage", others)
	}
}

// testBundledCatalogueFS is a minimal fstest.MapFS standing in for catalogs.FS: one small,
// framework.Import-valid catalogue, its own family ("bundled-test") deliberately distinct from
// validCatalogueYAML's own ("import-test") so a test exercising both POST /frameworks/import and
// POST /frameworks/bundled in the same run can never collide on identity.
var testBundledCatalogueFS = fstest.MapFS{
	"bundled-test.yaml": &fstest.MapFile{Data: []byte(`
schema: peart.framework/v1
family: bundled-test
version: "1.0"
locale: en
name: Bundled Test Catalogue
source:
  license: Apache-2.0
  attribution: Original work, not derived from any third party methodology.
categories:
  - code: CAT1
    name: Category One
    tests:
      - code: T1
        title: First test
`)},
}

func newTestMux(t *testing.T, st *store.Store) *http.ServeMux {
	t.Helper()
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot, reportRoot := t.TempDir(), t.TempDir(), t.TempDir()
	r := NewRouter()
	// One assembly, the same one the real server and the browser suite use (task
	// THE-ROUTE-FAMILIES-HAVE-ONE-ASSEMBLY). This harness used to keep its own list and was seven
	// families behind, which is the worse kind of drift: a case asserting "did not answer 200" is
	// equally satisfied by a refusal and by a route that was never registered.
	RegisterAllRoutes(r, RouteDependencies{
		Store:            st,
		Catalogues:       testBundledCatalogueFS,
		Master:           master,
		EvidenceRoot:     evidenceRoot,
		RenditionRoot:    renditionRoot,
		ReportRoot:       reportRoot,
		AvatarRoot:       t.TempDir(),
		LogoRoot:         t.TempDir(),
		InstallationRoot: t.TempDir(),
		EvidenceLimits:   evidence.DefaultLimits,
	})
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
	list := decodeBody[Page[clientListItemResponse]](t, rec)
	if len(list.Items) != 1 || list.Items[0].clientResponse != created || list.Items[0].EngagementCount != 0 {
		t.Fatalf("GET /clients items = %+v, want [{%+v 0}]", list.Items, created)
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

// TestListClientsIncludesEngagementCount is task CLIENTS-REDESIGN's own required proof at the HTTP
// layer: GET /clients carries engagement_count for a client with engagements, and a client with
// none gets zero rather than an absent field. internal/store/engagement_test.go's
// TestListClientsEngagementCounters already proves the aggregation itself is correct; this only
// proves the handler actually serializes it.
func TestListClientsIncludesEngagementCount(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	withEngagements := mustCreateTestClient(t, st)
	mustCreateTestEngagementForClient(t, st, withEngagements.ID, "Engagement 1")
	mustCreateTestEngagementForClient(t, st, withEngagements.ID, "Engagement 2")
	empty := mustCreateTestClient(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/clients", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[clientListItemResponse]](t, rec)

	var withCounters, emptyCounters *clientListItemResponse
	for i := range page.Items {
		switch page.Items[i].ID {
		case withEngagements.ID:
			withCounters = &page.Items[i]
		case empty.ID:
			emptyCounters = &page.Items[i]
		}
	}
	if withCounters == nil || emptyCounters == nil {
		t.Fatalf("items = %+v, want both %s and %s", page.Items, withEngagements.ID, empty.ID)
	}

	if withCounters.EngagementCount != 2 {
		t.Errorf("withEngagements.engagement_count = %d, want 2", withCounters.EngagementCount)
	}
	if emptyCounters.EngagementCount != 0 {
		t.Errorf("empty.engagement_count = %d, want 0", emptyCounters.EngagementCount)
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

// TestListEngagementsIncludesFindingCounters is task UI-05a's own required proof at the HTTP layer:
// GET /engagements carries finding_count, severity_counts and last_activity_at for an engagement
// with findings, and an engagement with none gets zeros rather than an absent or null block.
// internal/store/engagement_test.go's TestListEngagementsFindingCounters already proves the
// aggregation itself is correct; this only proves the handler actually serializes it.
func TestListEngagementsIncludesFindingCounters(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	withFindings := mustCreateTestEngagement(t, st)
	asset := mustCreateTestAsset(t, st, withFindings.ID)
	mustCreateTestFinding(t, st, withFindings.ID, asset.ID)
	empty := mustCreateTestEngagement(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/engagements", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[engagementListItemResponse]](t, rec)

	var withCounters, emptyCounters *engagementListItemResponse
	for i := range page.Items {
		switch page.Items[i].ID {
		case withFindings.ID:
			withCounters = &page.Items[i]
		case empty.ID:
			emptyCounters = &page.Items[i]
		}
	}
	if withCounters == nil || emptyCounters == nil {
		t.Fatalf("items = %+v, want both %s and %s", page.Items, withFindings.ID, empty.ID)
	}

	if withCounters.FindingCount != 1 {
		t.Errorf("withFindings.finding_count = %d, want 1", withCounters.FindingCount)
	}
	if withCounters.SeverityCounts[string(domain.SeverityHigh)] != 1 {
		t.Errorf("withFindings.severity_counts[high] = %d, want 1: got %+v",
			withCounters.SeverityCounts["high"], withCounters.SeverityCounts)
	}
	if withCounters.LastActivityAt == "" {
		t.Error("withFindings.last_activity_at is empty, want the finding's own updated_at")
	}

	if emptyCounters.FindingCount != 0 {
		t.Errorf("empty.finding_count = %d, want 0", emptyCounters.FindingCount)
	}
	for _, sev := range []string{"critical", "high", "medium", "low", "info"} {
		if got := emptyCounters.SeverityCounts[sev]; got != 0 {
			t.Errorf("empty.severity_counts[%s] = %d, want 0: got %+v", sev, got, emptyCounters.SeverityCounts)
		}
	}
	if emptyCounters.LastActivityAt == "" {
		t.Error("empty.last_activity_at is empty, want the engagement's own updated_at")
	}
}

// TestEngagementReportLocaleIsValidated is task LOCALE-PICKER's own proof, at the layer that has to
// hold whether or not the form is what made the request. report_locale used to be free text on both
// sides, and internal/report's ResolveLabels falls back to English for any locale it has no
// catalogue for, silently -- so "portugues" was accepted, stored, and produced an English report
// with nothing anywhere reporting a problem.
func TestEngagementReportLocaleIsValidated(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	client := mustCreateTestClient(t, st)

	create := func(t *testing.T, locale any) *httptest.ResponseRecorder {
		t.Helper()
		body := map[string]any{"client_id": client.ID, "title": "Engagement"}
		if locale != nil {
			body["report_locale"] = locale
		}
		return doRequest(t, mux, http.MethodPost, "/engagements", &admin, body)
	}

	tests := []struct {
		name   string
		locale any
		status int
		stored string
	}{
		{"supported locale is accepted as sent", "pt-BR", http.StatusCreated, "pt-BR"},
		{"english is accepted", "en", http.StatusCreated, "en"},
		{"case variant is accepted and stored canonically", "pt-br", http.StatusCreated, "pt-BR"},
		{"absent leaves the store's own default", nil, http.StatusCreated, "en"},
		{"unsupported locale is refused", "portugues", http.StatusUnprocessableEntity, ""},
		{"a well-formed tag with no catalogue is refused", "fr", http.StatusUnprocessableEntity, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := create(t, tt.locale)
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d, body = %s", rec.Code, tt.status, rec.Body.String())
			}
			if tt.status == http.StatusUnprocessableEntity {
				prob := decodeBody[Problem](t, rec)
				if len(prob.Errors) != 1 || prob.Errors[0].Field != "report_locale" || prob.Errors[0].Code != "invalid" {
					t.Fatalf("Errors = %+v, want one invalid FieldError on report_locale", prob.Errors)
				}
				return
			}
			if got := decodeBody[engagementResponse](t, rec); got.ReportLocale != tt.stored {
				t.Errorf("report_locale = %q, want %q", got.ReportLocale, tt.stored)
			}
		})
	}
}

// TestUpdateEngagementReportLocaleValidatesOnlyWhatThePatchCarries is the other half, and the one
// that would bite hardest if it were wrong: an engagement created while report_locale was free text
// can hold anything, and a PATCH of some unrelated field must not start failing over a value the
// caller never sent. Setting it is what has to be supported.
func TestUpdateEngagementReportLocaleValidatesOnlyWhatThePatchCarries(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	e := mustCreateTestEngagement(t, st)

	// Straight through the store, the way a pre-LOCALE-PICKER engagement got one.
	legacy := storeEngagementWithReportLocale(t, st, e.ID, "portugues")
	if legacy != "portugues" {
		t.Fatalf("setup: report_locale = %q, want the legacy value", legacy)
	}

	rec := doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID, &admin, map[string]any{
		"client_id": e.ClientID,
		"title":     "Renamed, locale untouched",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want the patch to succeed, body = %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[engagementResponse](t, rec); got.ReportLocale != "portugues" {
		t.Errorf("report_locale = %q, want the legacy value left exactly as it was", got.ReportLocale)
	}

	rec = doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID, &admin, map[string]any{
		"client_id":     e.ClientID,
		"report_locale": "klingon",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 when the patch sets an unsupported locale, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID, &admin, map[string]any{
		"client_id":     e.ClientID,
		"report_locale": "pt-br",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[engagementResponse](t, rec); got.ReportLocale != "pt-BR" {
		t.Errorf("report_locale = %q, want the canonical spelling internal/report has a catalogue for", got.ReportLocale)
	}
}

// storeEngagementWithReportLocale writes locale straight onto the engagement through the store,
// bypassing the handler's own validation, to stand in for a row created before there was any.
func storeEngagementWithReportLocale(t *testing.T, st *store.Store, engagementID, locale string) string {
	t.Helper()
	current, err := st.GetEngagement(context.Background(), engagementID)
	if err != nil {
		t.Fatalf("GetEngagement: %v", err)
	}
	in := store.EngagementInput{
		ClientID: current.ClientID, Title: current.Title, Status: current.Status,
		Timezone: current.Timezone, ReportLocale: locale,
	}
	updated, err := st.UpdateEngagement(context.Background(), engagementID, in)
	if err != nil {
		t.Fatalf("UpdateEngagement: %v", err)
	}
	return updated.ReportLocale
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
// Engagement members
// ---------------------------------------------------------------------------------------------

func TestEngagementMembersRoundTrip(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()
	pentester := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/members", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if empty := decodeBody[[]engagementMemberResponse](t, rec); len(empty) != 0 {
		t.Fatalf("initial members = %+v, want none", empty)
	}

	rec = doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/members", &admin, map[string]any{
		"user_ids": []string{pentester.UserID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	put := decodeBody[[]engagementMemberResponse](t, rec)
	if len(put) != 1 || put[0].UserID != pentester.UserID {
		t.Fatalf("PUT response = %+v, want one entry for %q", put, pentester.UserID)
	}

	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/members", &admin, nil)
	got := decodeBody[[]engagementMemberResponse](t, rec)
	if len(got) != 1 || got[0].UserID != pentester.UserID {
		t.Fatalf("GET after PUT = %+v, want one entry for %q", got, pentester.UserID)
	}
}

// TestEngagementMembersReportIsActive is criterion 2 of task
// THE-ROSTER-SAYS-WHO-CANNOT-WORK-ANY-MORE: the field has to reach the client on the member row
// itself. Crossing this list with GET /users in the browser would have avoided the contract
// change and was refused for a measured reason -- a label resolved from a second response shows
// the wrong label, or none, depending on which request lands first.
//
// Two members, both states, in one response: a handler that hard-coded either value would satisfy
// a single-member assertion.
func TestEngagementMembersReportIsActive(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()
	staying := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)
	leaving := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)

	// CreateInternalAccount leaves an account inactive until it enrolls, so both are activated
	// first and only one deactivated: without this the response is uniformly false and the
	// assertion below would pass against a handler that never read the column.
	for _, id := range []string{staying.UserID, leaving.UserID} {
		if err := st.ActivateAdminWithTOTP(ctx, id, []byte("totp-secret"), nil); err != nil {
			t.Fatalf("activate %s: %v", id, err)
		}
	}

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/members", &admin, map[string]any{
		"user_ids": []string{staying.UserID, leaving.UserID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if err := st.DeactivateAccount(ctx, store.CLIActor(), leaving.UserID); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}

	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/members", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[[]engagementMemberResponse](t, rec)
	if len(got) != 2 {
		t.Fatalf("members = %+v, want both: deactivating an account does not unassign it", got)
	}

	// Read back out of the raw JSON too, not just the decoded struct: a field that lost its tag,
	// or gained omitempty, decodes into this type perfectly well and still never reaches a client.
	var raw []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal the members body: %v", err)
	}
	byID := make(map[string]map[string]any, len(raw))
	for _, m := range raw {
		id, _ := m["user_id"].(string)
		byID[id] = m
	}
	for _, tc := range []struct {
		name   string
		userID string
		want   bool
	}{
		{"the member who can still sign in", staying.UserID, true},
		{"the member who was deactivated", leaving.UserID, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, ok := byID[tc.userID]
			if !ok {
				t.Fatalf("%s is missing from %+v", tc.userID, raw)
			}
			active, present := m["is_active"]
			if !present {
				t.Fatalf("the member row carries no is_active key: %+v", m)
			}
			if active != tc.want {
				t.Errorf("is_active = %v, want %v", active, tc.want)
			}
		})
	}
}

// TestEngagementMembershipGrantsAndRevokesVisibility is the test task 5.12 asks for by name,
// backed by real data rather than the synthetic pentesterActor(memberOf(...)) closure the other
// negation-by-default tests in this file use: a pentester with a real user_account row, wired to
// the real internal/store.IsEngagementMember, cannot see an engagement until a real PUT to the
// members route assigns them, and can immediately afterward.
func TestEngagementMembershipGrantsAndRevokesVisibility(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	pentester := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)
	pentester.IsEngagementMember = func(ctx context.Context, engagementID string) (bool, error) {
		return st.IsEngagementMember(ctx, engagementID, pentester.UserID)
	}

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID, &pentester, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 before any membership row exists", rec.Code)
	}

	rec = doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/members", &admin, map[string]any{
		"user_ids": []string{pentester.UserID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT members status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID, &pentester, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 after real membership assignment, body = %s", rec.Code, rec.Body.String())
	}
}

func TestReplaceEngagementMembersRejectsUnknownUser(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/members", &admin, map[string]any{
		"user_ids": []string{"does-not-exist"},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestReplaceEngagementMembersForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	member := pentesterActor(memberOf(e.ID))

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/members", &member, map[string]any{
		"user_ids": []string{},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: assigning members is admin only", rec.Code)
	}
}

func TestEngagementMembersRoutesNotFoundForBadEngagement(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPut, "/engagements/does-not-exist/members", &admin, map[string]any{
		"user_ids": []string{},
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Client contacts
// ---------------------------------------------------------------------------------------------

func TestClientContactsRoundTrip(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	c := mustCreateTestClient(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/clients/"+c.ID+"/contacts", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if empty := decodeBody[[]clientContactResponse](t, rec); len(empty) != 0 {
		t.Fatalf("initial contacts = %+v, want none", empty)
	}

	email := "jane@example.com"
	rec = doRequest(t, mux, http.MethodPut, "/clients/"+c.ID+"/contacts", &admin, []clientContactBody{
		{Name: "Jane Doe", Email: &email, Role: "CISO", IsAuthorizer: true},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	put := decodeBody[[]clientContactResponse](t, rec)
	if len(put) != 1 || put[0].Name != "Jane Doe" || !put[0].IsAuthorizer {
		t.Fatalf("PUT response = %+v", put)
	}

	rec = doRequest(t, mux, http.MethodGet, "/clients/"+c.ID+"/contacts", &admin, nil)
	got := decodeBody[[]clientContactResponse](t, rec)
	if len(got) != 1 || got[0].Name != "Jane Doe" {
		t.Fatalf("GET after PUT = %+v", got)
	}
}

func TestReplaceClientContactsRejectsMissingName(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	c := mustCreateTestClient(t, st)

	rec := doRequest(t, mux, http.MethodPut, "/clients/"+c.ID+"/contacts", &admin, []clientContactBody{
		{Role: "CISO"},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestReplaceClientContactsForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)
	c := mustCreateTestClient(t, st)

	rec := doRequest(t, mux, http.MethodPut, "/clients/"+c.ID+"/contacts", &pentester, []clientContactBody{})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: replacing contacts is client management, admin only", rec.Code)
	}
}

func TestClientContactsNotFoundForBadClient(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/clients/does-not-exist/contacts", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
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

// TestDeleteAssetRequiresConfirmationWithDraftFindings walks the HTTP shape of DeleteAsset's
// middle outcome: a draft finding on the asset blocks the delete with a 422 naming "confirm" until
// the caller passes ?confirm=true, at which point the asset and the draft finding are both gone.
func TestDeleteAssetRequiresConfirmationWithDraftFindings(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	mustCreateTestFinding(t, st, e.ID, a.ID)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodDelete, "/engagements/"+e.ID+"/assets/"+a.ID, &admin, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status without confirm = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if len(prob.Errors) != 1 || prob.Errors[0].Field != "confirm" {
		t.Fatalf("Errors = %+v, want one FieldError on confirm", prob.Errors)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/engagements/"+e.ID+"/assets/"+a.ID+"?confirm=true", &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status with confirm = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}
}

// TestDeleteAssetRefusedWithPublishedFindings checks that a published finding blocks the delete
// unconditionally, with a 422 naming "assetId" -- confirm=true cannot override it.
func TestDeleteAssetRefusedWithPublishedFindings(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create finding status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingResponse](t, rec)
	if rec := doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil); rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodDelete, "/engagements/"+e.ID+"/assets/"+a.ID+"?confirm=true", &admin, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if len(prob.Errors) != 1 || prob.Errors[0].Field != "assetId" {
		t.Fatalf("Errors = %+v, want one FieldError on assetId", prob.Errors)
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

// fieldErrorsOf pulls the field errors out of a 422 so the assertions below can name the field the
// caller has to fix, which is the whole value of answering with one instead of a bare status.
func fieldErrorsOf(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	var problem struct {
		Errors []FieldError `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil {
		t.Fatalf("decode problem: %v (body %s)", err, rec.Body.String())
	}
	byField := map[string]string{}
	for _, e := range problem.Errors {
		byField[e.Field] = e.Message
	}
	return byField
}

// TestReplaceEngagementMembersRefusesALeadOutsideTheList is criterion 2 of task
// THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT, at the surface: the field error names lead_user_id, and the
// membership read back afterwards is the one from before the call.
func TestReplaceEngagementMembersRefusesALeadOutsideTheList(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()
	alice := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)
	bob := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/members", &admin, map[string]any{
		"user_ids": []string{alice.UserID}, "lead_user_id": alice.UserID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("seed PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/members", &admin, map[string]any{
		"user_ids": []string{alice.UserID}, "lead_user_id": bob.UserID,
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	if _, ok := fieldErrorsOf(t, rec)["lead_user_id"]; !ok {
		t.Errorf("the refusal names no lead_user_id error: %s", rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/members", &admin, nil)
	got := decodeBody[[]engagementMemberResponse](t, rec)
	if len(got) != 1 || got[0].UserID != alice.UserID {
		t.Errorf("members after the refusal = %+v, want the list from before it", got)
	}
}

// TestReplaceEngagementMembersRefusesDroppingTheLead is criterion 5 at the surface.
func TestReplaceEngagementMembersRefusesDroppingTheLead(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()
	alice := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)
	bob := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/members", &admin, map[string]any{
		"user_ids": []string{alice.UserID, bob.UserID}, "lead_user_id": alice.UserID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("seed PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/members", &admin, map[string]any{
		"user_ids": []string{bob.UserID}, "lead_user_id": nil,
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	message, ok := fieldErrorsOf(t, rec)["lead_user_id"]
	if !ok {
		t.Fatalf("the refusal names no lead_user_id error: %s", rec.Body.String())
	}
	// The message has to ask for the replacement, not only say no: this is the one refusal a person
	// meets by unchecking a box, and "invalid" would leave them guessing which box.
	if !strings.Contains(message, "lead_user_id") || !strings.Contains(message, "user_ids") {
		t.Errorf("the message does not say what to send instead: %q", message)
	}

	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID, &admin, nil)
	kept := decodeBody[engagementResponse](t, rec)
	if kept.LeadUserID == nil || *kept.LeadUserID != alice.UserID {
		t.Errorf("lead_user_id = %v, want it unchanged at %s", kept.LeadUserID, alice.UserID)
	}
}

// TestUpdateEngagementRefusesTheLeadField is criterion 3. The alternative was to drop the field from
// engagementPatch, and it is the worse one: the refusal would then be the generic undeclared-field
// one, which says the route does not accept lead_user_id and not that the lead is now set by
// PUT .../members. Before task THE-BODY-IS-REFUSED-WHEN-IT-CARRIES-WHAT-NOBODY-DECLARED it was worse
// still, because decodeJSON ignored unknown fields and a client that kept sending one watched it do
// nothing.
func TestUpdateEngagementRefusesTheLeadField(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()
	alice := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/members", &admin, map[string]any{
		"user_ids": []string{alice.UserID}, "lead_user_id": alice.UserID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("seed PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}

	cases := []struct {
		name string
		body map[string]any
	}{
		{"naming someone", map[string]any{"lead_user_id": alice.UserID}},
		{"clearing it", map[string]any{"lead_user_id": nil}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID, &admin, tc.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
			}
			message, ok := fieldErrorsOf(t, rec)["lead_user_id"]
			if !ok {
				t.Fatalf("the refusal names no lead_user_id error: %s", rec.Body.String())
			}
			if !strings.Contains(message, "/members") {
				t.Errorf("the message does not name the route that sets the lead: %q", message)
			}
		})
	}

	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID, &admin, nil)
	if kept := decodeBody[engagementResponse](t, rec); kept.LeadUserID == nil || *kept.LeadUserID != alice.UserID {
		t.Errorf("lead_user_id = %v, want it unchanged at %s", kept.LeadUserID, alice.UserID)
	}
}

// A pentester decides nothing about who else is on their own engagement, membership included. The
// route is AdminOnly(), and this is the test that says so from the outside: the actor here is a
// real member, so the refusal is about the role and not about visibility.
func TestReplaceEngagementMembersRefusesAPentesterWhoIsAMember(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()
	pentester := mustCreateActorWithAccount(t, st, domain.UserRolePentester, nil)
	pentester.IsEngagementMember = func(ctx context.Context, engagementID string) (bool, error) {
		return st.IsEngagementMember(ctx, engagementID, pentester.UserID)
	}

	rec := doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/members", &admin, map[string]any{
		"user_ids": []string{pentester.UserID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("seed PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/members", &pentester, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET members as a member = %d, want 200: reading the list is authenticated", rec.Code)
	}

	rec = doRequest(t, mux, http.MethodPut, "/engagements/"+e.ID+"/members", &pentester, map[string]any{
		"user_ids": []string{}, "lead_user_id": nil,
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("PUT members as a pentester = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/members", &admin, nil)
	if got := decodeBody[[]engagementMemberResponse](t, rec); len(got) != 1 {
		t.Errorf("members = %+v, want the refused call to have written nothing", got)
	}
}

// TestEngagementTimezoneMustBeAnIANAZone is criteria 1 and 2 of task
// THE-WINDOW-SAYS-WHICH-CLOCK-IT-MEANS. The field was free text with no check anywhere, and it is
// the label printed beside the test window in the document the client receives: nothing compared it
// against a real zone, so it could say one thing while the hours meant another.
func TestEngagementTimezoneMustBeAnIANAZone(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	client := mustCreateTestClient(t, st)

	refused := []struct{ name, timezone string }{
		{"a label nobody's database knows", "Horário de Brasília"},
		{"an abbreviation, which is not an identifier", "BRT"},
		{"an offset, which names no zone and so no rules", "-03:00"},
	}
	for _, tc := range refused {
		t.Run("create refuses "+tc.name, func(t *testing.T) {
			rec := doRequest(t, mux, http.MethodPost, "/engagements", &admin, map[string]any{
				"client_id": client.ID, "title": "Com fuso inválido", "timezone": tc.timezone,
			})
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
			}
			message, ok := fieldErrorsOf(t, rec)["timezone"]
			if !ok {
				t.Fatalf("the refusal names no timezone error: %s", rec.Body.String())
			}
			// The message has to show the shape it wants, not only say no: "invalid" leaves whoever
			// typed a perfectly sensible label with no idea what the field is actually for.
			if !strings.Contains(message, "IANA") || !strings.Contains(message, "America/Sao_Paulo") {
				t.Errorf("the message does not show the accepted form: %q", message)
			}
		})
	}

	// Chatham, deliberately: a 45-minute offset nobody's machine is set to, so a check that
	// accidentally accepted only the local zone would fail here.
	const chatham = "Pacific/Chatham"
	rec := doRequest(t, mux, http.MethodPost, "/engagements", &admin, map[string]any{
		"client_id": client.ID, "title": "Com fuso válido", "timezone": chatham,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("creating with %s = %d, want 201, body = %s", chatham, rec.Code, rec.Body.String())
	}
	created := decodeBody[engagementResponse](t, rec)
	if created.Timezone != chatham {
		t.Errorf("Timezone = %q, want %q", created.Timezone, chatham)
	}
	// Read back rather than trusting the create response: persisting is the half that matters.
	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+created.ID, &admin, nil)
	if got := decodeBody[engagementResponse](t, rec); got.Timezone != chatham {
		t.Errorf("Timezone after reload = %q, want %q", got.Timezone, chatham)
	}

	t.Run("patch refuses an invalid zone", func(t *testing.T) {
		rec := doRequest(t, mux, http.MethodPatch, "/engagements/"+created.ID, &admin, map[string]any{
			"timezone": "Horário de Brasília",
		})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
		}
		if _, ok := fieldErrorsOf(t, rec)["timezone"]; !ok {
			t.Errorf("the refusal names no timezone error: %s", rec.Body.String())
		}
		rec = doRequest(t, mux, http.MethodGet, "/engagements/"+created.ID, &admin, nil)
		if got := decodeBody[engagementResponse](t, rec); got.Timezone != chatham {
			t.Errorf("Timezone = %q after a refused patch, want it unchanged at %q", got.Timezone, chatham)
		}
	})

	t.Run("patch of another field leaves a stored zone alone", func(t *testing.T) {
		// An engagement stored before this check may hold anything, and editing its title must not
		// start failing over a value the request never touched. Planted through the store, which
		// does not validate, because no route writes an invalid zone any more.
		stored, err := st.GetEngagement(t.Context(), created.ID)
		if err != nil {
			t.Fatalf("GetEngagement: %v", err)
		}
		if _, err := st.UpdateEngagement(t.Context(), created.ID, store.EngagementInput{
			ClientID: stored.ClientID, Title: stored.Title, Status: stored.Status,
			Timezone: "Horário de Brasília", ReportLocale: stored.ReportLocale,
		}); err != nil {
			t.Fatalf("plant the legacy value: %v", err)
		}
		rec := doRequest(t, mux, http.MethodPatch, "/engagements/"+created.ID, &admin, map[string]any{
			"title": "Retitulado sem tocar no fuso",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
		}
		if got := decodeBody[engagementResponse](t, rec); got.Timezone != "Horário de Brasília" {
			t.Errorf("Timezone = %q, want the stored value untouched", got.Timezone)
		}
	})
}

// TestTestWindowMustBeWallTime is criteria 1 and 2 of task THE-WINDOW-IS-NOT-A-TIMESTAMP. Nothing
// validated these two fields, so the API accepted "banana" in both and the report printed it to the
// client.
func TestTestWindowMustBeWallTime(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	client := mustCreateTestClient(t, st)

	refused := []struct {
		name, field, value string
	}{
		{"prose in the start", "test_window_start", "banana"},
		{"prose in the end", "test_window_end", "ontem à tarde"},
		{"an instant, which carries an offset this field must not", "test_window_start", "2026-07-31T09:00:00Z"},
		{"a date with no hour", "test_window_end", "2026-07-31"},
		{"a day that does not exist, which a pattern would have let through", "test_window_start", "2026-02-31T09:00"},
	}
	for _, tc := range refused {
		t.Run("create refuses "+tc.name, func(t *testing.T) {
			rec := doRequest(t, mux, http.MethodPost, "/engagements", &admin, map[string]any{
				"client_id": client.ID, "title": "Com janela inválida", tc.field: tc.value,
			})
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
			}
			message, ok := fieldErrorsOf(t, rec)[tc.field]
			if !ok {
				t.Fatalf("the refusal does not name %s: %s", tc.field, rec.Body.String())
			}
			if !strings.Contains(message, "YYYY-MM-DDTHH:MM") {
				t.Errorf("the message does not show the accepted shape: %q", message)
			}
		})
	}

	const start, end = "2026-07-31T09:00", "2026-07-31T18:00"
	rec := doRequest(t, mux, http.MethodPost, "/engagements", &admin, map[string]any{
		"client_id": client.ID, "title": "Com janela válida",
		"test_window_start": start, "test_window_end": end,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[engagementResponse](t, rec)
	// Unchanged, character for character: this is wall time somebody declared, and anything that
	// normalised or converted it would be the defect this whole task refuses.
	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+created.ID, &admin, nil)
	got := decodeBody[engagementResponse](t, rec)
	if got.TestWindowStart == nil || *got.TestWindowStart != start {
		t.Errorf("test_window_start = %v, want %q stored verbatim", got.TestWindowStart, start)
	}
	if got.TestWindowEnd == nil || *got.TestWindowEnd != end {
		t.Errorf("test_window_end = %v, want %q stored verbatim", got.TestWindowEnd, end)
	}

	t.Run("one end alone is a valid state", func(t *testing.T) {
		rec := doRequest(t, mux, http.MethodPost, "/engagements", &admin, map[string]any{
			"client_id": client.ID, "title": "Só o começo", "test_window_start": start,
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
		}
		half := decodeBody[engagementResponse](t, rec)
		if half.TestWindowStart == nil || *half.TestWindowStart != start || half.TestWindowEnd != nil {
			t.Errorf("window = %v – %v, want only the start set", half.TestWindowStart, half.TestWindowEnd)
		}
	})

	t.Run("patch refuses a malformed window", func(t *testing.T) {
		rec := doRequest(t, mux, http.MethodPatch, "/engagements/"+created.ID, &admin, map[string]any{
			"test_window_end": "banana",
		})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
		}
		if _, ok := fieldErrorsOf(t, rec)["test_window_end"]; !ok {
			t.Errorf("the refusal does not name test_window_end: %s", rec.Body.String())
		}
		rec = doRequest(t, mux, http.MethodGet, "/engagements/"+created.ID, &admin, nil)
		if kept := decodeBody[engagementResponse](t, rec); kept.TestWindowEnd == nil || *kept.TestWindowEnd != end {
			t.Errorf("test_window_end = %v after a refused patch, want it unchanged", kept.TestWindowEnd)
		}
	})
}

// TestAStoredWindowOutsideTheShapeStaysReadable is criterion 3, and it is the one that protects a
// live installation: windows were written when nothing checked, and a validation on read -- however
// well meant -- would break screens that work today. The validation is on write only.
func TestAStoredWindowOutsideTheShapeStaysReadable(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	client := mustCreateTestClient(t, st)

	rec := doRequest(t, mux, http.MethodPost, "/engagements", &admin, map[string]any{
		"client_id": client.ID, "title": "Janela herdada",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("seed status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[engagementResponse](t, rec)

	// Through the store, which does not validate, because the route now refuses exactly the shape
	// this test needs to plant.
	legacy := "ontem, lá pelas 9"
	stored, err := st.GetEngagement(t.Context(), created.ID)
	if err != nil {
		t.Fatalf("GetEngagement: %v", err)
	}
	if _, err := st.UpdateEngagement(t.Context(), created.ID, store.EngagementInput{
		ClientID: stored.ClientID, Title: stored.Title, Status: stored.Status,
		Timezone: stored.Timezone, ReportLocale: stored.ReportLocale,
		TestWindowStart: &legacy,
	}); err != nil {
		t.Fatalf("plant the legacy window: %v", err)
	}

	t.Run("it is read back as it is", func(t *testing.T) {
		rec := doRequest(t, mux, http.MethodGet, "/engagements/"+created.ID, &admin, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
		}
		got := decodeBody[engagementResponse](t, rec)
		if got.TestWindowStart == nil || *got.TestWindowStart != legacy {
			t.Errorf("test_window_start = %v, want %q returned untouched", got.TestWindowStart, legacy)
		}
	})

	t.Run("it is still listed", func(t *testing.T) {
		rec := doRequest(t, mux, http.MethodGet, "/engagements", &admin, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), created.ID) {
			t.Errorf("the engagement with the legacy window is missing from the list")
		}
	})

	t.Run("patching another field does not fail over it", func(t *testing.T) {
		rec := doRequest(t, mux, http.MethodPatch, "/engagements/"+created.ID, &admin, map[string]any{
			"title": "Retitulado sem tocar na janela",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
		}
		if got := decodeBody[engagementResponse](t, rec); got.TestWindowStart == nil ||
			*got.TestWindowStart != legacy {
			t.Errorf("test_window_start = %v, want the stored value untouched", got.TestWindowStart)
		}
	})
}
