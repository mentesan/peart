// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/migrations"
)

// migratedTemplate is one empty, fully migrated database, built once per test binary and handed out
// as bytes for every test database below to be written from. What migrating in place instead costs,
// per store, under -race on an idle machine, has been measured twice. Both measurements are kept and
// dated, because neither is wrong and the design conclusion is the same under both:
//
//   - task PROFILE-SLOW-TESTS, 2026-08, over twenty migration files: 4.378s under -race against
//     0.227s without it, a factor of 19.3, of which opening the file and applying the four pragmas
//     is 0.018s -- the rest is the migrations' DDL, amplified by -race instrumenting
//     modernc.org/sqlite's own pure-Go parser and VDBE. Writing a finished schema and opening it
//     was 0.119s.
//   - task THE-SETUP-COST-GETS-MEASURED, 2026-11-25, over thirty-four: 1367.3 ms under -race
//     against 42.13 ms without it, a factor of 32.5. Writing a finished schema and opening it is
//     26.98 ms.
//
// Per migration file that is 0.219s then against 0.040s now, so the replayed DDL became some five
// and a half times cheaper while the file count grew by fourteen. Nothing measured here explains
// that drop. The untested candidate is modernc.org/sqlite, or the race detector itself, having
// become cheaper; task THE-TEMPLATE-MOVES-TO-A-LEAF deliberately did not test it, and whoever does
// should write the answer in here.
//
// The PROFILE-SLOW-TESTS measurement also rules out the other two candidates: a MEMORY journal with
// synchronous=OFF saves 0.22s of that 4.378s and an in-memory database saves nothing at all,
// because file I/O is not what is expensive here. This package creates one store per test across
// some six hundred of them.
//
// The file is produced with VACUUM INTO for the reason CLAUDE.md gives for backups: it writes a
// self-contained database with no -wal companion, so the bytes read back are the whole database and
// can never be the half of one a copy of a live WAL database would be.
//
// internal/storetest carries the same mechanism for every other package that needs one, and after
// THE-TEMPLATE-MOVES-TO-A-LEAF these are the only two copies in the tree. This is the one that
// cannot go: these tests are in package store, so importing a helper package that imports store
// would be a cycle. The exception is the cycle, not the absence of a place for it -- every caller
// that is not in package store reaches internal/storetest without one.
var migratedTemplate = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "peart-store-schema")
	if err != nil {
		return nil, fmt.Errorf("create template directory: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(dir)
	}()

	db, err := Open(filepath.Join(dir, "migrate.db"))
	if err != nil {
		return nil, fmt.Errorf("open template: %w", err)
	}
	if err := Migrate(context.Background(), db); err != nil {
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
// database any test writes to. A test of the migration runner itself does not come through here --
// migrate_test.go opens an empty database and calls Migrate for real, which is the only way to test
// what it tests.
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
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })
	return db
}

func newTestStoreWithSchema(t *testing.T) *Store {
	t.Helper()
	return New(openMigratedTestDB(t))
}

// TestOpenMigratedTestDBGivesEachCallerAnIndependentMigratedDatabase is migratedTemplate's own
// required proof, and the reason it hands out bytes rather than a path every test could open: a
// database written from the template records every embedded migration as applied, exactly as
// Migrate would have left it, and two databases from the same template share nothing -- a row
// written to one is invisible to the other. A template handed out by reference instead of by copy
// would satisfy the first half and silently break every test in this package on the second.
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

	mustCreateClient(t, New(first))
	var others int
	if err := second.QueryRowContext(ctx, `SELECT count(*) FROM client`).Scan(&others); err != nil {
		t.Fatalf("count client: %v", err)
	}
	if others != 0 {
		t.Errorf("client rows in the second database = %d, want 0: the two share storage", others)
	}
}

func mustCreateClient(t *testing.T, s *Store) Client {
	t.Helper()
	c, err := s.CreateClient(context.Background(), ClientInput{
		LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	return c
}

func mustCreateEngagement(t *testing.T, s *Store, clientID string) Engagement {
	t.Helper()
	e, err := s.CreateEngagement(context.Background(), EngagementInput{
		ClientID: clientID, Title: "Test engagement",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	return e
}

func mustCreateAsset(t *testing.T, s *Store, engagementID string) Asset {
	t.Helper()
	a, err := s.CreateAsset(context.Background(), engagementID, AssetInput{
		Name: "Website", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	return a
}

func countRows(t *testing.T, s *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count query %q: %v", query, err)
	}
	return n
}

// ---------------------------------------------------------------------------
// Client
// ---------------------------------------------------------------------------

func TestClientCRUD(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	c, err := s.CreateClient(ctx, ClientInput{
		LegalName: "Acme S.A.", DisplayName: "Acme", Notes: "some notes", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	if c.ID == "" {
		t.Fatal("CreateClient returned an empty id")
	}

	got, err := s.GetClient(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetClient: %v", err)
	}
	if got != c {
		t.Errorf("GetClient = %+v, want %+v", got, c)
	}

	list, err := s.ListClients(ctx, "", "", 50)
	if err != nil {
		t.Fatalf("ListClients: %v", err)
	}
	if len(list) != 1 || list[0].Client != c || list[0].EngagementCount != 0 {
		t.Errorf("ListClients = %+v, want [{%+v 0}]", list, c)
	}

	updated, err := s.UpdateClient(ctx, c.ID, ClientInput{
		LegalName: "Acme SA", DisplayName: "Acme Corp", Notes: "updated", IsActive: false,
	})
	if err != nil {
		t.Fatalf("UpdateClient: %v", err)
	}
	if updated.LegalName != "Acme SA" || updated.DisplayName != "Acme Corp" || updated.IsActive {
		t.Errorf("UpdateClient did not apply: %+v", updated)
	}
	if updated.ID != c.ID {
		t.Errorf("UpdateClient changed the id from %q to %q", c.ID, updated.ID)
	}
}

func TestGetClientNotFound(t *testing.T) {
	s := newTestStoreWithSchema(t)
	_, err := s.GetClient(context.Background(), "does-not-exist")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("GetClient error = %v, want ErrNotFound", err)
	}
}

// TestDeleteClientRefusedWithLiveEngagement is the first of Task 2.4's two named tests: deleting a
// client that still has an engagement must be refused, not silently cascade or orphan the
// engagement's client_id.
func TestDeleteClientRefusedWithLiveEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	mustCreateEngagement(t, s, c.ID)

	err := s.DeleteClient(ctx, c.ID)
	if !errors.Is(err, ErrClientHasEngagements) {
		t.Fatalf("DeleteClient error = %v, want ErrClientHasEngagements", err)
	}

	if _, err := s.GetClient(ctx, c.ID); err != nil {
		t.Errorf("client is gone despite the refused delete: GetClient: %v", err)
	}
}

func TestDeleteClientSucceedsWithoutEngagements(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)

	if err := s.DeleteClient(ctx, c.ID); err != nil {
		t.Fatalf("DeleteClient: %v", err)
	}
	if _, err := s.GetClient(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetClient after delete = %v, want ErrNotFound", err)
	}
}

// TestListClientsEngagementCounters is task CLIENTS-REDESIGN's own required proof: a client with
// several engagements gets the right count, a client with none gets zero, neither client's count
// leaks into the other's, and keyset pagination (after/limit) still walks the full result -- all
// from the one aggregated query engagementCountsByClient runs for the whole page, never one query
// per client, the same shape findingTalliesByEngagement already established for ListEngagements.
func TestListClientsEngagementCounters(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	withEngagements := mustCreateClient(t, s)
	mustCreateEngagement(t, s, withEngagements.ID)
	mustCreateEngagement(t, s, withEngagements.ID)
	mustCreateEngagement(t, s, withEngagements.ID)
	empty := mustCreateClient(t, s)

	items, err := s.ListClients(ctx, "", "", 50)
	if err != nil {
		t.Fatalf("ListClients: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("ListClients = %d items, want 2", len(items))
	}

	var withCounters, emptyCounters ClientListItem
	for _, item := range items {
		switch item.ID {
		case withEngagements.ID:
			withCounters = item
		case empty.ID:
			emptyCounters = item
		default:
			t.Fatalf("unexpected client id %s in result", item.ID)
		}
	}

	if withCounters.EngagementCount != 3 {
		t.Errorf("withEngagements.EngagementCount = %d, want 3", withCounters.EngagementCount)
	}
	if emptyCounters.EngagementCount != 0 {
		t.Errorf("empty.EngagementCount = %d, want 0", emptyCounters.EngagementCount)
	}

	// Pagination walks by id, one row per page, unaffected by the counter aggregation: each page
	// must still hand back exactly the client it asked for, in creation order.
	page1, err := s.ListClients(ctx, "", "", 1)
	if err != nil {
		t.Fatalf("ListClients (page 1): %v", err)
	}
	if len(page1) != 1 || page1[0].ID != withEngagements.ID || page1[0].EngagementCount != 3 {
		t.Fatalf("ListClients (page 1) = %+v, want [{id: %s, count: 3}]", page1, withEngagements.ID)
	}

	page2, err := s.ListClients(ctx, "", page1[0].ID, 1)
	if err != nil {
		t.Fatalf("ListClients (page 2): %v", err)
	}
	if len(page2) != 1 || page2[0].ID != empty.ID || page2[0].EngagementCount != 0 {
		t.Fatalf("ListClients (page 2) = %+v, want [{id: %s, count: 0}]", page2, empty.ID)
	}
}

// ---------------------------------------------------------------------------
// Client contacts
// ---------------------------------------------------------------------------

func TestReplaceClientContacts(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)

	email := "alice@example.com"
	contacts, err := s.ReplaceClientContacts(ctx, c.ID, []ClientContactInput{
		{Name: "Alice", Email: &email, IsAuthorizer: true},
		{Name: "Bob"},
	})
	if err != nil {
		t.Fatalf("ReplaceClientContacts: %v", err)
	}
	if len(contacts) != 2 {
		t.Fatalf("ReplaceClientContacts returned %d contacts, want 2", len(contacts))
	}

	got, err := s.ListClientContacts(ctx, c.ID)
	if err != nil {
		t.Fatalf("ListClientContacts: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ListClientContacts = %d, want 2", len(got))
	}

	// Replacing again with a single contact must remove the previous two, not add to them.
	contacts2, err := s.ReplaceClientContacts(ctx, c.ID, []ClientContactInput{{Name: "Carol"}})
	if err != nil {
		t.Fatalf("second ReplaceClientContacts: %v", err)
	}
	if len(contacts2) != 1 || contacts2[0].Name != "Carol" {
		t.Fatalf("second ReplaceClientContacts = %+v, want a single Carol", contacts2)
	}

	got2, err := s.ListClientContacts(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got2) != 1 {
		t.Errorf("contacts after replace = %d, want 1: the old two must be gone, not accumulated", len(got2))
	}
}

func TestReplaceClientContactsClientNotFound(t *testing.T) {
	_, err := newTestStoreWithSchema(t).ReplaceClientContacts(
		context.Background(), "does-not-exist", []ClientContactInput{{Name: "X"}})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("ReplaceClientContacts error = %v, want ErrNotFound", err)
	}
}

// ---------------------------------------------------------------------------
// Engagement
// ---------------------------------------------------------------------------

func TestCreateEngagementAssignsSequentialCode(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)

	e1, err := s.CreateEngagement(ctx, EngagementInput{ClientID: c.ID, Title: "First"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	e2, err := s.CreateEngagement(ctx, EngagementInput{ClientID: c.ID, Title: "Second"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}

	year := time.Now().UTC().Year()
	if want := domain.EngagementCode(year, 1); e1.Code != want {
		t.Errorf("e1.Code = %q, want %q", e1.Code, want)
	}
	if want := domain.EngagementCode(year, 2); e2.Code != want {
		t.Errorf("e2.Code = %q, want %q", e2.Code, want)
	}
}

// TestEngagementCodeNeverReusedAfterDelete proves the counter backing CreateEngagement's code
// comes from app_setting, not from counting existing rows: a COUNT(*)-based sequence would hand
// the deleted engagement's number to the next one created, and docs/prd.md section 4.3 is explicit
// that a code is immutable forever, including after neighbouring rows are deleted.
func TestEngagementCodeNeverReusedAfterDelete(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)

	first := mustCreateEngagement(t, s, c.ID)
	if err := s.DeleteEngagement(ctx, first.ID); err != nil {
		t.Fatalf("DeleteEngagement: %v", err)
	}

	second := mustCreateEngagement(t, s, c.ID)
	if second.Code == first.Code {
		t.Errorf("second engagement reused code %q after the first engagement using it was deleted", first.Code)
	}
}

// TestUpdateEngagementCodeIsImmutable is the second invariant Task 2.4 names explicitly: no update
// path may change engagement.code.
func TestUpdateEngagementCodeIsImmutable(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	updated, err := s.UpdateEngagement(ctx, e.ID, EngagementInput{
		ClientID: c.ID, Title: "Renamed", Status: domain.EngagementInProgress,
	})
	if err != nil {
		t.Fatalf("UpdateEngagement: %v", err)
	}
	if updated.Code != e.Code {
		t.Errorf("UpdateEngagement returned code %q, want the original %q", updated.Code, e.Code)
	}

	reloaded, err := s.GetEngagement(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Code != e.Code {
		t.Errorf("stored engagement code is %q after update, want the original %q", reloaded.Code, e.Code)
	}
	if reloaded.Title != "Renamed" {
		t.Errorf("UpdateEngagement did not apply: title = %q", reloaded.Title)
	}
}

func TestEngagementSourceIPsRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)

	e, err := s.CreateEngagement(ctx, EngagementInput{
		ClientID: c.ID, Title: "T", SourceIPs: []string{"203.0.113.5", "203.0.113.6"},
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	if len(e.SourceIPs) != 2 {
		t.Fatalf("CreateEngagement SourceIPs = %v, want 2 addresses", e.SourceIPs)
	}

	reloaded, err := s.GetEngagement(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.SourceIPs) != 2 {
		t.Fatalf("GetEngagement SourceIPs = %v, want 2 addresses", reloaded.SourceIPs)
	}

	updated, err := s.UpdateEngagement(ctx, e.ID, EngagementInput{
		ClientID: c.ID, Title: "T", Status: e.Status, SourceIPs: []string{"198.51.100.1"},
	})
	if err != nil {
		t.Fatalf("UpdateEngagement: %v", err)
	}
	if len(updated.SourceIPs) != 1 || updated.SourceIPs[0] != "198.51.100.1" {
		t.Errorf("UpdateEngagement SourceIPs = %v, want [198.51.100.1]: the old set must be replaced, not merged", updated.SourceIPs)
	}
}

func TestListEngagementsFilter(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c1 := mustCreateClient(t, s)
	c2 := mustCreateClient(t, s)
	mustCreateEngagement(t, s, c1.ID)
	mustCreateEngagement(t, s, c2.ID)

	all, err := s.ListEngagements(ctx, EngagementFilter{}, "", 50)
	if err != nil {
		t.Fatalf("ListEngagements: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("ListEngagements(no filter) = %d, want 2", len(all))
	}

	filtered, err := s.ListEngagements(ctx, EngagementFilter{ClientID: c1.ID}, "", 50)
	if err != nil {
		t.Fatalf("ListEngagements(client filter): %v", err)
	}
	if len(filtered) != 1 || filtered[0].ClientID != c1.ID {
		t.Errorf("ListEngagements(client filter) = %+v, want one engagement of %s", filtered, c1.ID)
	}
}

// TestListEngagementsFilterByMember proves EngagementFilter.MemberUserID's positive case: a
// pentester with a real engagement_member row sees exactly the engagement it names, never the
// other one in the same database. internal/httpapi's list route (task 5.5) relies on this filter,
// not on any per-request check, to scope a pentester's view -- see
// TestListEngagementsScopesToRealMembershipForPentester in internal/httpapi/engagement_test.go for
// the negative case that test proves instead, since only this package may set up membership rows
// directly.
func TestListEngagementsFilterByMember(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	visible := mustCreateEngagement(t, s, c.ID)
	mustCreateEngagement(t, s, c.ID) // a second engagement the member is not linked to

	userID, err := s.CreateInternalAccount(ctx, CLIActor(), "pentester@example.com", "Pentester", domain.UserRolePentester,
		"placeholder-hash", "token-hash", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO engagement_member (engagement_id, user_id, added_at) VALUES (?, ?, ?)`,
		visible.ID, userID, formatTime(time.Now().UTC()),
	); err != nil {
		t.Fatalf("insert engagement_member: %v", err)
	}

	filtered, err := s.ListEngagements(ctx, EngagementFilter{MemberUserID: userID}, "", 50)
	if err != nil {
		t.Fatalf("ListEngagements(member filter): %v", err)
	}
	if len(filtered) != 1 || filtered[0].ID != visible.ID {
		t.Fatalf("ListEngagements(member filter) = %+v, want exactly [%s]", filtered, visible.ID)
	}
}

// TestListEngagementsFindingCounters is task UI-05a's own required proof: one engagement with
// findings across several severities gets the right tally and the right last_activity_at, one
// engagement with none gets all zeros and last_activity_at equal to its own updated_at, and neither
// engagement's counters leak into the other's -- all from the one aggregated query
// findingTalliesByEngagement runs for the whole page, never one query per engagement.
func TestListEngagementsFindingCounters(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)

	withFindings := mustCreateEngagement(t, s, c.ID)
	asset := mustCreateAsset(t, s, withFindings.ID)
	empty := mustCreateEngagement(t, s, c.ID)

	var lastFinding Finding
	severities := []domain.Severity{
		domain.SeverityCritical, domain.SeverityCritical, domain.SeverityHigh, domain.SeverityLow,
	}
	for _, sev := range severities {
		f, err := s.CreateFinding(ctx, withFindings.ID, FindingInput{
			AssetID: asset.ID, Title: "Test finding", Severity: sev,
		}, nil)
		if err != nil {
			t.Fatalf("CreateFinding: %v", err)
		}
		lastFinding = f
	}

	items, err := s.ListEngagements(ctx, EngagementFilter{ClientID: c.ID}, "", 50)
	if err != nil {
		t.Fatalf("ListEngagements: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("ListEngagements = %d items, want 2", len(items))
	}

	var withCounters, emptyCounters EngagementListItem
	for _, item := range items {
		switch item.ID {
		case withFindings.ID:
			withCounters = item
		case empty.ID:
			emptyCounters = item
		default:
			t.Fatalf("unexpected engagement id %s in result", item.ID)
		}
	}

	if withCounters.FindingCount != 4 {
		t.Errorf("withFindings.FindingCount = %d, want 4", withCounters.FindingCount)
	}
	wantSeverity := map[domain.Severity]int{
		domain.SeverityCritical: 2, domain.SeverityHigh: 1, domain.SeverityMedium: 0,
		domain.SeverityLow: 1, domain.SeverityInfo: 0,
	}
	if len(withCounters.SeverityCounts) != 5 {
		t.Fatalf("withFindings.SeverityCounts = %+v, want all five keys present", withCounters.SeverityCounts)
	}
	for sev, want := range wantSeverity {
		if got := withCounters.SeverityCounts[sev]; got != want {
			t.Errorf("withFindings.SeverityCounts[%s] = %d, want %d", sev, got, want)
		}
	}
	if withCounters.LastActivityAt != lastFinding.UpdatedAt {
		t.Errorf("withFindings.LastActivityAt = %q, want the last finding's own updated_at %q",
			withCounters.LastActivityAt, lastFinding.UpdatedAt)
	}

	if emptyCounters.FindingCount != 0 {
		t.Errorf("empty.FindingCount = %d, want 0", emptyCounters.FindingCount)
	}
	for sev := range wantSeverity {
		if got := emptyCounters.SeverityCounts[sev]; got != 0 {
			t.Errorf("empty.SeverityCounts[%s] = %d, want 0", sev, got)
		}
	}
	if emptyCounters.LastActivityAt != empty.UpdatedAt {
		t.Errorf("empty.LastActivityAt = %q, want the engagement's own updated_at %q",
			emptyCounters.LastActivityAt, empty.UpdatedAt)
	}
}

func TestGetEngagementNotFound(t *testing.T) {
	_, err := newTestStoreWithSchema(t).GetEngagement(context.Background(), "does-not-exist")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("GetEngagement error = %v, want ErrNotFound", err)
	}
}

// TestIsEngagementMember proves both directions of the property internal/httpapi's authorization
// checks rely on: false before any engagement_member row exists, true once one does. The row is
// inserted with a raw statement against s.db rather than a store method, because no store method to
// write engagement_member exists yet -- that lands with task 5.12's members route -- and this test
// file, unlike anything outside package store, is allowed to reach the connection directly.
func TestIsEngagementMember(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	userID, err := s.CreateInternalAccount(ctx, CLIActor(), "pentester@example.com", "Pentester", domain.UserRolePentester,
		"placeholder-hash", "token-hash", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}

	member, err := s.IsEngagementMember(ctx, e.ID, userID)
	if err != nil {
		t.Fatalf("IsEngagementMember before membership: %v", err)
	}
	if member {
		t.Fatal("IsEngagementMember = true before any engagement_member row exists")
	}

	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO engagement_member (engagement_id, user_id, added_at) VALUES (?, ?, ?)`,
		e.ID, userID, formatTime(time.Now().UTC()),
	); err != nil {
		t.Fatalf("insert engagement_member: %v", err)
	}

	member, err = s.IsEngagementMember(ctx, e.ID, userID)
	if err != nil {
		t.Fatalf("IsEngagementMember after membership: %v", err)
	}
	if !member {
		t.Fatal("IsEngagementMember = false after inserting a membership row")
	}
}

// TestDeleteEngagementCascades is the second of Task 2.4's two named tests: deleting an engagement
// must cascade through the content tree beneath it. It builds one level deeper than Task 2.4 owns
// -- finding, finding_revision and evidence do not get their own store methods until later tasks
// -- specifically to prove the cascade is not limited to the one table (asset) this task's own
// CRUD happens to cover.
func TestDeleteEngagementCascades(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e, err := s.CreateEngagement(ctx, EngagementInput{
		ClientID: c.ID, Title: "T", SourceIPs: []string{"203.0.113.5"},
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a := mustCreateAsset(t, s, e.ID)

	now := formatTime(time.Now().UTC())
	const findingID, revisionID, evidenceID = "find1", "rev1", "ev1"

	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO finding (id, engagement_id, asset_id, seq, display_id, title, severity, created_at, updated_at)
		VALUES (?, ?, ?, 1, ?, 'Test finding', 'high', ?, ?)`,
		findingID, e.ID, a.ID, e.Code+"-01", now, now,
	); err != nil {
		t.Fatalf("insert finding: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO finding_revision (id, finding_id, number, snapshot, content_hash, created_at)
		VALUES (?, ?, 1, '{}', 'hash', ?)`,
		revisionID, findingID, now,
	); err != nil {
		t.Fatalf("insert finding_revision: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO evidence (id, engagement_id, finding_id, kind, mime, storage_path, size_bytes, sha256, created_at)
		VALUES (?, ?, ?, 'image', 'image/png', 'x.png', 10, 'deadbeef', ?)`,
		evidenceID, e.ID, findingID, now,
	); err != nil {
		t.Fatalf("insert evidence: %v", err)
	}

	if err := s.DeleteEngagement(ctx, e.ID); err != nil {
		t.Fatalf("DeleteEngagement: %v", err)
	}

	if n := countRows(t, s, `SELECT count(*) FROM engagement WHERE id = ?`, e.ID); n != 0 {
		t.Error("the engagement row itself survives DeleteEngagement")
	}
	if n := countRows(t, s, `SELECT count(*) FROM engagement_source_ip WHERE engagement_id = ?`, e.ID); n != 0 {
		t.Error("engagement_source_ip rows survive DeleteEngagement")
	}
	if n := countRows(t, s, `SELECT count(*) FROM asset WHERE id = ?`, a.ID); n != 0 {
		t.Error("the asset survives DeleteEngagement")
	}
	if n := countRows(t, s, `SELECT count(*) FROM finding WHERE id = ?`, findingID); n != 0 {
		t.Error("the finding survives DeleteEngagement")
	}
	if n := countRows(t, s, `SELECT count(*) FROM finding_revision WHERE id = ?`, revisionID); n != 0 {
		t.Error("the finding_revision survives DeleteEngagement")
	}
	if n := countRows(t, s, `SELECT count(*) FROM evidence WHERE id = ?`, evidenceID); n != 0 {
		t.Error("the evidence survives DeleteEngagement")
	}
}

// ---------------------------------------------------------------------------
// Asset
// ---------------------------------------------------------------------------

func TestAssetCRUD(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	a, err := s.CreateAsset(ctx, e.ID, AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}

	got, err := s.GetAsset(ctx, e.ID, a.ID)
	if err != nil {
		t.Fatalf("GetAsset: %v", err)
	}
	if got != a {
		t.Errorf("GetAsset = %+v, want %+v", got, a)
	}

	list, err := s.ListAssets(ctx, e.ID)
	if err != nil {
		t.Fatalf("ListAssets: %v", err)
	}
	if len(list) != 1 || list[0] != a {
		t.Errorf("ListAssets = %+v, want [%+v]", list, a)
	}

	updated, err := s.UpdateAsset(ctx, e.ID, a.ID, AssetInput{
		Name: "API", Kind: domain.AssetKindAPI, TestType: a.TestType,
	})
	if err != nil {
		t.Fatalf("UpdateAsset: %v", err)
	}
	if updated.Name != "API" || updated.Kind != domain.AssetKindAPI {
		t.Errorf("UpdateAsset did not apply: %+v", updated)
	}
}

func TestCreateAssetEngagementNotFound(t *testing.T) {
	_, err := newTestStoreWithSchema(t).CreateAsset(
		context.Background(), "does-not-exist", AssetInput{Name: "X", Kind: domain.AssetKindWebApp})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("CreateAsset error = %v, want ErrNotFound", err)
	}
}

// TestGetAssetWrongEngagementScope proves the belonging check, not just the existence check: an
// asset that is real, but under a different engagement than the one claimed, must be reported
// identically to an asset that does not exist, per CLAUDE.md's rule that a foreign key alone
// guarantees existence, never that the caller's claimed scope is the right one.
func TestGetAssetWrongEngagementScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)

	_, err := s.GetAsset(ctx, e2.ID, a.ID)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("GetAsset with the wrong engagement scope = %v, want ErrNotFound", err)
	}
}

func TestDeleteAssetSucceedsWithoutFindings(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	if err := s.DeleteAsset(ctx, e.ID, a.ID, false, t.TempDir()); err != nil {
		t.Fatalf("DeleteAsset: %v", err)
	}
	if _, err := s.GetAsset(ctx, e.ID, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetAsset after delete = %v, want ErrNotFound", err)
	}
}

// TestDeleteAssetRequiresConfirmationWithDraftFindings checks the middle of the three outcomes
// DeleteAsset's own doc comment describes: a draft finding blocks the delete until the caller
// passes confirmCascade, at which point the asset and every draft finding referencing it are
// deleted together in the same transaction. asset.id -> finding.asset_id is ON DELETE CASCADE, not
// RESTRICT, so nothing at the schema level stops this delete on its own -- the check has to live
// here.
func TestDeleteAssetRequiresConfirmationWithDraftFindings(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)

	if err := s.DeleteAsset(ctx, e.ID, a.ID, false, t.TempDir()); !errors.Is(err, ErrAssetDeleteConfirmationRequired) {
		t.Fatalf("DeleteAsset without confirmation = %v, want ErrAssetDeleteConfirmationRequired", err)
	}
	if _, err := s.GetAsset(ctx, e.ID, a.ID); err != nil {
		t.Errorf("asset is gone despite the refused delete: GetAsset: %v", err)
	}

	if err := s.DeleteAsset(ctx, e.ID, a.ID, true, t.TempDir()); err != nil {
		t.Fatalf("DeleteAsset with confirmation: %v", err)
	}
	if _, err := s.GetAsset(ctx, e.ID, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetAsset after confirmed delete = %v, want ErrNotFound", err)
	}
	if _, err := s.GetFinding(ctx, e.ID, f.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetFinding after confirmed cascade delete = %v, want ErrNotFound", err)
	}
}

// TestDeleteAssetRefusedWithPublishedFindings checks the third outcome: a published finding blocks
// the delete unconditionally, confirmCascade cannot override it -- deleting the asset would orphan
// a finding_revision, which is immutable and the record of what the client was actually shown.
func TestDeleteAssetRefusedWithPublishedFindings(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	mustPublish(t, s, e.ID, f.ID)

	if err := s.DeleteAsset(ctx, e.ID, a.ID, true, t.TempDir()); !errors.Is(err, ErrAssetHasPublishedFindings) {
		t.Fatalf("DeleteAsset with a published finding = %v, want ErrAssetHasPublishedFindings", err)
	}
	if _, err := s.GetAsset(ctx, e.ID, a.ID); err != nil {
		t.Errorf("asset is gone despite the refused delete: GetAsset: %v", err)
	}
}

// TestDeleteAssetCascadeRemovesEvidenceFiles proves the asymmetric-safety ordering DeleteAsset's
// doc comment promises: evidence files on disk are only removed after the transaction that deletes
// their rows has committed.
func TestDeleteAssetCascadeRemovesEvidenceFiles(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	evidenceRoot := t.TempDir()
	master := mustGenerateMaster(t)
	ingested := mustIngestPNG(t, 12, 10)
	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, ingested, "screenshot.png", "", nil, master, evidenceRoot)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	path := evidenceFilePath(evidenceRoot, ev.StoragePath)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("evidence file missing before delete: %v", err)
	}

	if err := s.DeleteAsset(ctx, e.ID, a.ID, true, evidenceRoot); err != nil {
		t.Fatalf("DeleteAsset: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("evidence file after cascade delete: stat = %v, want not-exist", err)
	}
}

// ---------------------------------------------------------------------------
// Client logo
// ---------------------------------------------------------------------------

func samplePNGForLogo(t *testing.T, width, height int) *evidence.Result {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 64, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode sample png: %v", err)
	}
	data := buf.Bytes()
	result, err := evidence.Ingest(bytes.NewReader(data), int64(len(data)), evidence.DefaultLimits)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	return result
}

func TestSetClientLogoStoresReencodedImageUnencrypted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	root := t.TempDir()
	ingested := samplePNGForLogo(t, 8, 6)

	updated, err := s.SetClientLogo(ctx, c.ID, ingested, root)
	if err != nil {
		t.Fatalf("SetClientLogo: %v", err)
	}
	if updated.LogoPath == nil || updated.LogoMime == nil {
		t.Fatalf("LogoPath/LogoMime = %v/%v, want both set", updated.LogoPath, updated.LogoMime)
	}
	if *updated.LogoMime != "image/png" {
		t.Errorf("LogoMime = %q, want image/png", *updated.LogoMime)
	}

	onDisk, err := os.ReadFile(clientLogoFilePath(root, *updated.LogoPath))
	if err != nil {
		t.Fatalf("read stored logo: %v", err)
	}
	if !bytes.Equal(onDisk, ingested.Data) {
		t.Error("stored logo bytes differ from the ingested bytes: unlike evidence, a logo is not encrypted")
	}
}

func TestSetClientLogoReplacesPreviousFile(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	root := t.TempDir()

	first, err := s.SetClientLogo(ctx, c.ID, samplePNGForLogo(t, 4, 4), root)
	if err != nil {
		t.Fatalf("first SetClientLogo: %v", err)
	}
	firstPath := clientLogoFilePath(root, *first.LogoPath)

	second, err := s.SetClientLogo(ctx, c.ID, samplePNGForLogo(t, 5, 5), root)
	if err != nil {
		t.Fatalf("second SetClientLogo: %v", err)
	}
	if *second.LogoPath == *first.LogoPath {
		t.Fatal("second logo reused the first's storage path")
	}
	if _, err := os.Stat(firstPath); !os.IsNotExist(err) {
		t.Errorf("first logo file still on disk after replacement: %v", err)
	}
	if _, err := os.Stat(clientLogoFilePath(root, *second.LogoPath)); err != nil {
		t.Errorf("second logo file missing: %v", err)
	}
}

func TestDeleteClientLogoRemovesFileAndClearsFields(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	root := t.TempDir()
	set, err := s.SetClientLogo(ctx, c.ID, samplePNGForLogo(t, 4, 4), root)
	if err != nil {
		t.Fatalf("SetClientLogo: %v", err)
	}
	fullPath := clientLogoFilePath(root, *set.LogoPath)

	updated, err := s.DeleteClientLogo(ctx, c.ID, root)
	if err != nil {
		t.Fatalf("DeleteClientLogo: %v", err)
	}
	if updated.LogoPath != nil || updated.LogoMime != nil {
		t.Errorf("LogoPath/LogoMime = %v/%v after delete, want both nil", updated.LogoPath, updated.LogoMime)
	}
	if _, err := os.Stat(fullPath); !os.IsNotExist(err) {
		t.Errorf("logo file still on disk after DeleteClientLogo: %v", err)
	}
}

func TestDeleteClientLogoNoOpWithoutOne(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)

	updated, err := s.DeleteClientLogo(ctx, c.ID, t.TempDir())
	if err != nil {
		t.Fatalf("DeleteClientLogo on a client with no logo: %v", err)
	}
	if updated.ID != c.ID {
		t.Errorf("DeleteClientLogo returned a different client: %+v", updated)
	}
}

// ---------------------------------------------------------------------------
// Engagement members
// ---------------------------------------------------------------------------

func insertRawPortalAccount(t *testing.T, s *Store, id, clientID string) {
	t.Helper()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO user_account (id, kind, client_id, email, display_name, password_hash, totp_enabled, is_active, created_at, updated_at)
		VALUES (?, 'client', ?, ?, ?, 'x', 0, 1, ?, ?)`,
		id, clientID, id+"@example.com", id, now, now,
	)
	if err != nil {
		t.Fatalf("insert raw portal account: %v", err)
	}
}

func mustCreateInternalUser(t *testing.T, s *Store, email string) string {
	t.Helper()
	id, err := s.CreateInternalAccount(context.Background(), CLIActor(), email, "Test User", domain.UserRolePentester,
		"placeholder-hash", "token-hash-"+email, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	return id
}

func TestListEngagementMembersEmptyByDefault(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	members, err := s.ListEngagementMembers(ctx, e.ID)
	if err != nil {
		t.Fatalf("ListEngagementMembers: %v", err)
	}
	if len(members) != 0 {
		t.Errorf("members = %+v, want none", members)
	}
}

func TestSetEngagementMembersReplacesWholeList(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	alice := mustCreateInternalUser(t, s, "alice@example.com")
	bob := mustCreateInternalUser(t, s, "bob@example.com")

	members, err := s.SetEngagementMembers(ctx, e.ID, []string{alice}, nil)
	if err != nil {
		t.Fatalf("SetEngagementMembers: %v", err)
	}
	if len(members) != 1 || members[0].UserID != alice {
		t.Fatalf("members = %+v, want just alice", members)
	}
	if members[0].DisplayName != "Test User" {
		t.Errorf("DisplayName = %q, want it joined from user_account", members[0].DisplayName)
	}

	members, err = s.SetEngagementMembers(ctx, e.ID, []string{bob}, nil)
	if err != nil {
		t.Fatalf("SetEngagementMembers (replace): %v", err)
	}
	if len(members) != 1 || members[0].UserID != bob {
		t.Fatalf("members after replace = %+v, want just bob (alice must be gone, not appended to)", members)
	}
}

// mustEnrolUser takes an account through the enrolment mustCreateInternalUser only invites it to.
// CreateInternalAccount leaves is_active = 0 and deactivated_at NULL, which is the invited state;
// this is what the ordinary working account looks like afterwards.
func mustEnrolUser(t *testing.T, s *Store, email, userID string) {
	t.Helper()
	err := s.CompleteEnrollment(context.Background(), userID, "token-hash-"+email,
		"real-password-hash", []byte("secret"), []string{"rc-" + userID})
	if err != nil {
		t.Fatalf("CompleteEnrollment(%s): %v", email, err)
	}
}

// TestListEngagementMembersReportsWhoWasDeactivated is criterion 1 of task
// THE-ROSTER-SAYS-WHO-CANNOT-WORK-ANY-MORE read at the membership level, and the three members are
// the three states that share is_active = 0 or differ from it only by enrolment.
//
// The invited member is the case the first version of this task got wrong. Labelling on is_active
// would have marked her, and she is a new hire who simply has not logged in yet; only the member
// whose access an administrator withdrew carries deactivated_at. Deactivation goes through
// DeactivateAccount rather than an UPDATE, so what this pins is the state the product can reach.
func TestListEngagementMembersReportsWhoWasDeactivated(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	working := mustCreateInternalUser(t, s, "working@example.com")
	gone := mustCreateInternalUser(t, s, "gone@example.com")
	invited := mustCreateInternalUser(t, s, "invited@example.com")
	mustEnrolUser(t, s, "working@example.com", working)
	mustEnrolUser(t, s, "gone@example.com", gone)

	if _, err := s.SetEngagementMembers(ctx, e.ID, []string{working, gone, invited}, nil); err != nil {
		t.Fatalf("SetEngagementMembers: %v", err)
	}
	if err := s.DeactivateAccount(ctx, CLIActor(), gone); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}

	members, err := s.ListEngagementMembers(ctx, e.ID)
	if err != nil {
		t.Fatalf("ListEngagementMembers: %v", err)
	}
	if len(members) != 3 {
		t.Fatalf("members = %+v, want all three: deactivation does not remove a membership row", members)
	}

	byID := make(map[string]EngagementMember, len(members))
	for _, m := range members {
		byID[m.UserID] = m
	}
	for _, tc := range []struct {
		name          string
		userID        string
		wantWithdrawn bool
	}{
		{"the member still working", working, false},
		{"the member whose access was withdrawn", gone, true},
		{"the member invited and not enrolled yet", invited, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, ok := byID[tc.userID]
			if !ok {
				t.Fatalf("%s is missing from %+v", tc.userID, members)
			}
			if got := m.DeactivatedAt != nil; got != tc.wantWithdrawn {
				t.Errorf("DeactivatedAt set = %v, want %v (value %v)", got, tc.wantWithdrawn, m.DeactivatedAt)
			}
		})
	}
}

func TestSetEngagementMembersDedupesInput(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	alice := mustCreateInternalUser(t, s, "alice@example.com")

	members, err := s.SetEngagementMembers(ctx, e.ID, []string{alice, alice, alice}, nil)
	if err != nil {
		t.Fatalf("SetEngagementMembers: %v", err)
	}
	if len(members) != 1 {
		t.Fatalf("members = %+v, want exactly one row despite three duplicate ids", members)
	}
}

func TestSetEngagementMembersRejectsUnknownUser(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	_, err := s.SetEngagementMembers(ctx, e.ID, []string{"does-not-exist"}, nil)
	if !errors.Is(err, ErrUnknownMember) {
		t.Errorf("SetEngagementMembers(unknown user) = %v, want ErrUnknownMember", err)
	}
	if n := countRows(t, s, `SELECT count(*) FROM engagement_member WHERE engagement_id = ?`, e.ID); n != 0 {
		t.Error("a member row was written despite the refusal")
	}
}

func TestSetEngagementMembersRejectsPortalAccount(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	insertRawPortalAccount(t, s, "portal-user-1", c.ID)

	_, err := s.SetEngagementMembers(ctx, e.ID, []string{"portal-user-1"}, nil)
	if !errors.Is(err, ErrUnknownMember) {
		t.Errorf("SetEngagementMembers(portal account) = %v, want ErrUnknownMember", err)
	}
}

func TestSetEngagementMembersEngagementNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	alice := mustCreateInternalUser(t, s, "alice@example.com")

	_, err := s.SetEngagementMembers(ctx, "does-not-exist", []string{alice}, nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("SetEngagementMembers(unknown engagement) = %v, want ErrNotFound", err)
	}
}

// TestRetentionPolicyRoundTripsThroughCreateUpdateAndRead closes docs/security-verification.md's
// line about the retention policy, which said no test had been found for these two fields.
//
// One existed and proved something else. engagement_clone_test.go sets RetentionUntil and
// RetentionOwner on a source engagement and asserts the clone comes back without them, which is
// clone semantics: retention belongs to the engagement that was actually run, not to a copy of its
// shape. That is worth having and says nothing about whether the two fields survive being written
// and read back.
//
// Three legs because the field has three ways to be lost: on creation, on update, and on the read
// that any screen does. Each is checked separately so a failure names which one dropped it.
func TestRetentionPolicyRoundTripsThroughCreateUpdateAndRead(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)

	until := "2031-07-15"
	created, err := s.CreateEngagement(ctx, EngagementInput{
		ClientID: c.ID, Title: "Engajamento com política de retenção",
		RetentionUntil: &until, RetentionOwner: "Jurídico da Acme",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	assertRetention(t, "straight back from CreateEngagement", created, until, "Jurídico da Acme")

	read, err := s.GetEngagement(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetEngagement: %v", err)
	}
	assertRetention(t, "read back from the database", read, until, "Jurídico da Acme")

	// Changed rather than repeated: writing the same values again would pass against an update that
	// ignored the two columns entirely and left the creation's own values in place.
	newUntil := "2033-01-31"
	// Status is given because UpdateEngagement overwrites every field this struct has, and its own
	// doc comment says an empty one is not "leave it alone" but a value the CHECK rejects.
	updated, err := s.UpdateEngagement(ctx, created.ID, EngagementInput{
		ClientID: c.ID, Title: "Engajamento com política de retenção", Status: domain.EngagementInProgress,
		RetentionUntil: &newUntil, RetentionOwner: "Conselho da Acme",
	})
	if err != nil {
		t.Fatalf("UpdateEngagement: %v", err)
	}
	assertRetention(t, "straight back from UpdateEngagement", updated, newUntil, "Conselho da Acme")

	reread, err := s.GetEngagement(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetEngagement after update: %v", err)
	}
	assertRetention(t, "read back after the update", reread, newUntil, "Conselho da Acme")
}

// assertRetention names which leg of the round trip lost which field, since the point of checking
// each leg separately is that the failure says where.
func assertRetention(t *testing.T, where string, e Engagement, wantUntil, wantOwner string) {
	t.Helper()
	switch {
	case e.RetentionUntil == nil:
		t.Errorf("%s: RetentionUntil is nil, want %q. A retention deadline that does not survive"+
			" storage is a deadline nobody can be held to", where, wantUntil)
	case *e.RetentionUntil != wantUntil:
		t.Errorf("%s: RetentionUntil = %q, want %q", where, *e.RetentionUntil, wantUntil)
	}
	if e.RetentionOwner != wantOwner {
		t.Errorf("%s: RetentionOwner = %q, want %q. The deadline and the person answerable for it are"+
			" two fields and either can be lost on its own", where, e.RetentionOwner, wantOwner)
	}
}

// memberIDsFromTable reads engagement_member directly, because every assertion below is about what
// is in that table and not about what a function returned about it: the defect this group of tests
// guards came from the lead living in one column while visibility came from another, so a test that
// believed the return value could have passed throughout.
func memberIDsFromTable(t *testing.T, s *Store, engagementID string) []string {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(),
		`SELECT user_id FROM engagement_member WHERE engagement_id = ? ORDER BY user_id`, engagementID)
	if err != nil {
		t.Fatalf("query engagement_member: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan engagement_member: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read engagement_member: %v", err)
	}
	return ids
}

func leadFromTable(t *testing.T, s *Store, engagementID string) *string {
	t.Helper()
	var lead *string
	if err := s.db.QueryRowContext(context.Background(),
		`SELECT lead_user_id FROM engagement WHERE id = ?`, engagementID).Scan(&lead); err != nil {
		t.Fatalf("query lead_user_id: %v", err)
	}
	return lead
}

// TestCreateEngagementMakesTheLeadAMember is criterion 1 of task THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT.
// Creation used to write lead_user_id with nothing but a foreign key behind it, so an engagement
// could be born already in the state the whole task exists to close: a lead who cannot see it.
func TestCreateEngagementMakesTheLeadAMember(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	lead := mustCreateInternalUser(t, s, "lead@example.com")

	e, err := s.CreateEngagement(ctx, EngagementInput{ClientID: c.ID, Title: "With a lead", LeadUserID: &lead})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}

	got := memberIDsFromTable(t, s, e.ID)
	if len(got) != 1 || got[0] != lead {
		t.Errorf("engagement_member = %v, want just the lead %s. A lead who is not a member cannot"+
			" see the engagement they lead, which is the defect this writes against", got, lead)
	}
}

func TestCreateEngagementRefusesALeadThatIsNotAnInternalAccount(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	insertRawPortalAccount(t, s, "portal-lead-1", c.ID)

	cases := []struct{ name, id string }{
		{"a portal account", "portal-lead-1"},
		{"an id that names nothing", "does-not-exist"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := tc.id
			_, err := s.CreateEngagement(ctx, EngagementInput{ClientID: c.ID, Title: "x", LeadUserID: &id})
			if !errors.Is(err, ErrUnknownMember) {
				t.Errorf("CreateEngagement = %v, want ErrUnknownMember", err)
			}
		})
	}
}

// TestSetEngagementMembersRefusesALeadOutsideTheList is criterion 2's store half: the refusal, and
// that nothing was written. The second assertion is the one that matters -- a refusal that had
// already replaced the list would leave the engagement in a state nobody asked for.
func TestSetEngagementMembersRefusesALeadOutsideTheList(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	alice := mustCreateInternalUser(t, s, "alice-lead@example.com")
	bob := mustCreateInternalUser(t, s, "bob-lead@example.com")
	if _, err := s.SetEngagementMembers(ctx, e.ID, []string{alice}, &alice); err != nil {
		t.Fatalf("seed members: %v", err)
	}

	_, err := s.SetEngagementMembers(ctx, e.ID, []string{alice}, &bob)
	if !errors.Is(err, ErrLeadNotMember) {
		t.Fatalf("SetEngagementMembers(lead outside the list) = %v, want ErrLeadNotMember", err)
	}
	if got := memberIDsFromTable(t, s, e.ID); len(got) != 1 || got[0] != alice {
		t.Errorf("engagement_member = %v, want the membership from before the refused call (%s)", got, alice)
	}
	if lead := leadFromTable(t, s, e.ID); lead == nil || *lead != alice {
		t.Errorf("lead_user_id = %v, want it unchanged at %s", lead, alice)
	}
}

// TestSetEngagementMembersRefusesDroppingTheLead is criterion 5. Unchecking the lead and saving is
// an easy gesture, and the engagement losing its lead as a side effect of it is not what anybody
// meant; the refusal asks for the new one.
func TestSetEngagementMembersRefusesDroppingTheLead(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	alice := mustCreateInternalUser(t, s, "alice-drop@example.com")
	bob := mustCreateInternalUser(t, s, "bob-drop@example.com")
	if _, err := s.SetEngagementMembers(ctx, e.ID, []string{alice, bob}, &alice); err != nil {
		t.Fatalf("seed members: %v", err)
	}

	_, err := s.SetEngagementMembers(ctx, e.ID, []string{bob}, nil)
	if !errors.Is(err, ErrLeadRemoved) {
		t.Fatalf("SetEngagementMembers(dropping the lead) = %v, want ErrLeadRemoved", err)
	}
	if got := memberIDsFromTable(t, s, e.ID); len(got) != 2 {
		t.Errorf("engagement_member = %v, want both members still there", got)
	}
	if lead := leadFromTable(t, s, e.ID); lead == nil || *lead != alice {
		t.Errorf("lead_user_id = %v, want it unchanged at %s", lead, alice)
	}

	// Naming the replacement in the same request is what the refusal asks for, and it works.
	if _, err := s.SetEngagementMembers(ctx, e.ID, []string{bob}, &bob); err != nil {
		t.Fatalf("SetEngagementMembers(naming the new lead) = %v, want it accepted", err)
	}
	if lead := leadFromTable(t, s, e.ID); lead == nil || *lead != bob {
		t.Errorf("lead_user_id = %v, want %s", lead, bob)
	}
}

// Clearing the lead of someone who stays a member is the one way to say "this engagement has no
// lead", and it is not the same gesture as dropping them: nobody loses visibility by it.
func TestSetEngagementMembersClearsTheLeadOfSomeoneWhoStays(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	alice := mustCreateInternalUser(t, s, "alice-clear@example.com")
	if _, err := s.SetEngagementMembers(ctx, e.ID, []string{alice}, &alice); err != nil {
		t.Fatalf("seed members: %v", err)
	}

	if _, err := s.SetEngagementMembers(ctx, e.ID, []string{alice}, nil); err != nil {
		t.Fatalf("SetEngagementMembers(clearing the lead) = %v, want it accepted", err)
	}
	if lead := leadFromTable(t, s, e.ID); lead != nil {
		t.Errorf("lead_user_id = %v, want nil", *lead)
	}
	if got := memberIDsFromTable(t, s, e.ID); len(got) != 1 || got[0] != alice {
		t.Errorf("engagement_member = %v, want %s still a member", got, alice)
	}
}

// UpdateEngagement is not a writer of the lead any more, and this is the assertion that keeps it
// that way: EngagementInput still carries the field, so nothing but a test stops a future edit from
// putting the column back in the SET clause and giving the invariant a second writer.
func TestUpdateEngagementDoesNotWriteTheLead(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	alice := mustCreateInternalUser(t, s, "alice-update@example.com")
	bob := mustCreateInternalUser(t, s, "bob-update@example.com")
	e, err := s.CreateEngagement(ctx, EngagementInput{ClientID: c.ID, Title: "Led", LeadUserID: &alice})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}

	if _, err := s.UpdateEngagement(ctx, e.ID, EngagementInput{
		ClientID: c.ID, Title: "Retitled", Status: domain.EngagementPlanning, LeadUserID: &bob,
	}); err != nil {
		t.Fatalf("UpdateEngagement: %v", err)
	}

	if lead := leadFromTable(t, s, e.ID); lead == nil || *lead != alice {
		t.Errorf("lead_user_id = %v, want it still %s: UpdateEngagement must not write the lead", lead, alice)
	}
	if got := memberIDsFromTable(t, s, e.ID); len(got) != 1 || got[0] != alice {
		t.Errorf("engagement_member = %v, want the lead's own row untouched", got)
	}
}

// TestCloneEngagementKeepsTheLeadAMember is criterion 6, asserted against engagement_member in the
// clone rather than against the clone function having been written correctly.
//
// The second case is the one worth having. An installation from before task
// THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT can hold an engagement whose lead is not a member -- this task
// migrates no data, so that state survives -- and copying both columns verbatim would mint a brand
// new row in it today. The clone brings the lead along with a membership row instead.
func TestCloneEngagementKeepsTheLeadAMember(t *testing.T) {
	ctx := context.Background()

	t.Run("a source written by this product", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		c := mustCreateClient(t, s)
		lead := mustCreateInternalUser(t, s, "lead-clone@example.com")
		source, err := s.CreateEngagement(ctx, EngagementInput{ClientID: c.ID, Title: "Led", LeadUserID: &lead})
		if err != nil {
			t.Fatalf("CreateEngagement: %v", err)
		}

		clone, err := s.CloneEngagement(ctx, source.ID, nil, nil)
		if err != nil {
			t.Fatalf("CloneEngagement: %v", err)
		}
		assertLeadIsMember(t, s, clone.ID)
	})

	t.Run("a source left broken by an older version", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		c := mustCreateClient(t, s)
		lead := mustCreateInternalUser(t, s, "lead-legacy@example.com")
		source := mustCreateEngagement(t, s, c.ID)
		// Straight to the column, which is the only way to reach this state now: no function writes
		// the lead without the membership row any more, and that is the point of the task.
		if _, err := s.db.ExecContext(ctx,
			`UPDATE engagement SET lead_user_id = ? WHERE id = ?`, lead, source.ID); err != nil {
			t.Fatalf("plant the legacy state: %v", err)
		}
		if got := memberIDsFromTable(t, s, source.ID); len(got) != 0 {
			t.Fatalf("the source is not in the broken state this case is about: members = %v", got)
		}

		clone, err := s.CloneEngagement(ctx, source.ID, nil, nil)
		if err != nil {
			t.Fatalf("CloneEngagement: %v", err)
		}
		assertLeadIsMember(t, s, clone.ID)
		if got := memberIDsFromTable(t, s, source.ID); len(got) != 0 {
			t.Errorf("the source gained members = %v: cloning repairs the clone, never the source", got)
		}
	})
}

// assertLeadIsMember is the invariant itself, read from the two tables that have to agree.
func assertLeadIsMember(t *testing.T, s *Store, engagementID string) {
	t.Helper()
	lead := leadFromTable(t, s, engagementID)
	if lead == nil {
		t.Fatalf("engagement %s has no lead, so this assertion would pass for the wrong reason", engagementID)
	}
	want := *lead
	for _, id := range memberIDsFromTable(t, s, engagementID) {
		if id == want {
			return
		}
	}
	t.Errorf("engagement %s has lead %s and no membership row for them: the lead cannot see the"+
		" engagement they lead", engagementID, want)
}
