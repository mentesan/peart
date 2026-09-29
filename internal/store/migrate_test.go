// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/migrations"
)

func TestMigrateEmptyDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "peart.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	names, err := embeddedNames()
	if err != nil {
		t.Fatalf("embeddedNames: %v", err)
	}

	var recorded int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migration").Scan(&recorded); err != nil {
		t.Fatalf("count schema_migration: %v", err)
	}
	if recorded != len(names) {
		t.Errorf("schema_migration has %d rows, want %d (one per embedded file)", recorded, len(names))
	}

	// Spot check that 0004's rebuild actually ran, not just got recorded: the status column it
	// adds to generated_report should exist.
	var statusColumnCount int
	err = db.QueryRowContext(ctx,
		`SELECT count(*) FROM pragma_table_info('generated_report') WHERE name = 'status'`,
	).Scan(&statusColumnCount)
	if err != nil {
		t.Fatalf("check generated_report.status: %v", err)
	}
	if statusColumnCount != 1 {
		t.Error("generated_report has no status column; migration 0004 did not really run")
	}

	// The whole sequence, including 0004's foreign-key-off rebuild, must leave the schema
	// consistent: no dangling reference anywhere.
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatalf("foreign_key_check: %v", err)
	}
	defer closeT(t, rows)
	if rows.Next() {
		t.Error("foreign_key_check reports a violation after a clean migration run")
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "peart.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}

	var firstCount int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migration").Scan(&firstCount); err != nil {
		t.Fatalf("count after first Migrate: %v", err)
	}

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}

	var secondCount int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migration").Scan(&secondCount); err != nil {
		t.Fatalf("count after second Migrate: %v", err)
	}

	if secondCount != firstCount {
		t.Errorf("schema_migration has %d rows after a second Migrate, want %d (re-running must "+
			"not re-apply)", secondCount, firstCount)
	}
}

// TestMigrateDetectsMissingFile is the case the task names explicitly: schema_migration records a
// version with no corresponding embedded file, the situation an older binary hits against a
// database a newer binary already migrated further.
//
// Every real migration is applied first, so that without the check the failure mode is not some
// unrelated setup error: every embedded name is already in applied, so the per-file loop would
// skip all four and Migrate would return nil, silently proceeding as if nothing were wrong despite
// schema_migration naming a version -- "0005", from a future binary -- this one has never heard
// of. That silent false success is the actual bug this test exists to catch.
func TestMigrateDetectsMissingFile(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "peart.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("seed Migrate: %v", err)
	}

	const ghost = "0005_from_a_newer_binary.sql"
	if _, err := db.ExecContext(ctx,
		`INSERT INTO schema_migration (version, applied_at) VALUES (?, '2026-01-01T00:00:00Z')`,
		ghost,
	); err != nil {
		t.Fatalf("seed schema_migration with %s: %v", ghost, err)
	}

	err = Migrate(ctx, db)
	if err == nil {
		t.Fatal("Migrate succeeded, want an error: schema_migration names a file that does not exist")
	}
	if !strings.Contains(err.Error(), ghost) {
		t.Errorf("error %q does not name the missing file %q", err, ghost)
	}
}

// TestMigrateRejectsFileInsertedBeforeAppliedMax is the prose requirement, not itself in the
// task's named list, but stated as plainly as the named ones: a new file sorting before the
// highest already-applied version is refused, not silently skipped or applied out of order.
//
// 0001 and 0002 are applied for real, through the same applyFile the runner itself uses, so the
// schema is genuinely in the state where 0003 (an ALTER TABLE against generated_report) could
// actually succeed if attempted. Only then is 0004 recorded in schema_migration -- a lie, since
// its own SQL was never run, standing in for a schema_migration table an operator tampered with
// or a bug produced -- so that a version without this runner's ordering check would not just fail
// for an unrelated reason (a missing table) but would silently apply 0003 out of order and
// succeed, which is the actual failure this test exists to catch.
func TestMigrateRejectsFileInsertedBeforeAppliedMax(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "peart.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	t.Cleanup(func() { closeT(t, conn) })

	for _, name := range []string{"0001_init.sql", "0002_framework_provenance.sql"} {
		raw, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if err := applyFile(ctx, conn, name, string(raw)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO schema_migration (version, applied_at) VALUES (?, '2026-01-01T00:00:00Z')`,
		"0004_report_generation_state.sql",
	); err != nil {
		t.Fatalf("seed schema_migration with 0004: %v", err)
	}

	err = Migrate(ctx, db)
	if err == nil {
		t.Fatal("Migrate succeeded, want an error: 0003 was never applied but 0004 already was")
	}
	if !strings.Contains(err.Error(), "0003_report_release.sql") {
		t.Errorf("error %q does not name the out-of-order file", err)
	}
}

// TestMigrateForeignKeyRebuildPreservesChildRow is the permanent regression test for the exact
// failure this runner's leading/trailing pragma handling exists to prevent: applying
// 0004_report_generation_state.sql inside a plain per-file transaction, with foreign_keys on,
// silently cascade-deletes every generated_report_revision row when it drops and recreates
// generated_report, because PRAGMA foreign_keys is a no-op once a transaction has started. This
// was proved once by hand against the real migration and a real fixture before this runner
// existed; it is proved here every time the suite runs instead.
func TestMigrateForeignKeyRebuildPreservesChildRow(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "peart.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	t.Cleanup(func() { closeT(t, conn) })

	// Apply everything up to, but not including, 0004 directly through the same applyFile the
	// real runner uses, so the fixture below sits on a schema built the normal way.
	for _, name := range []string{
		"0001_init.sql",
		"0002_framework_provenance.sql",
		"0003_report_release.sql",
	} {
		raw, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if err := applyFile(ctx, conn, name, string(raw)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	fixture := `
INSERT INTO client (id, legal_name, display_name, created_at, updated_at)
VALUES ('cli1','Acme S.A.','Acme','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO user_account (id, kind, role, email, display_name, password_hash, totp_enabled, created_at, updated_at)
VALUES ('u1','internal','admin','admin@example.com','Admin','x', 1, '2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO engagement (id, client_id, code, title, finding_seq, created_at, updated_at)
VALUES ('eng1','cli1','2026-001','Test engagement', 1, '2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO asset (id, engagement_id, name, kind, created_at, updated_at)
VALUES ('asset1','eng1','Website','web_app','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO finding (id, engagement_id, asset_id, seq, display_id, title, severity, created_at, updated_at)
VALUES ('find1','eng1','asset1', 1, '2026-001-01', 'A finding', 'high', '2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO finding_revision (id, finding_id, number, snapshot, content_hash, created_at)
VALUES ('rev1','find1', 1, '{}', 'hash1', '2026-01-01T00:00:00Z');
INSERT INTO generated_report (id, engagement_id, profile_name, format, locale, storage_path, size_bytes, sha256, generated_at)
VALUES ('rep1','eng1','Executive','pdf','en','/data/rep1.pdf',1234,'deadbeef','2026-08-01T00:00:00Z');
INSERT INTO generated_report_revision (report_id, revision_id) VALUES ('rep1','rev1');
`
	if _, err := conn.ExecContext(ctx, fixture); err != nil {
		t.Fatalf("fixture: %v", err)
	}

	var before int
	if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM generated_report_revision").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if before != 1 {
		t.Fatalf("fixture setup broken: %d delivery manifest rows before migration, want 1", before)
	}

	// The real entry point: 0004 is the only unapplied migration left. It acquires its own
	// connection via db.Conn, independent of the one used for setup above, which is released by
	// the t.Cleanup registered when it was created.

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var after int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM generated_report_revision").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != 1 {
		t.Fatalf("generated_report_revision rows after migrating 0004 = %d, want 1: the delivery "+
			"manifest row must survive the rebuild", after)
	}

	var reportCount int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM generated_report").Scan(&reportCount); err != nil {
		t.Fatal(err)
	}
	if reportCount != 1 {
		t.Fatalf("generated_report rows after migrating 0004 = %d, want 1", reportCount)
	}
}

// TestCheckMigratedOnFullyMigratedDatabase is task 14.1's own happy path: a database Migrate has
// already brought current reports no pending migration at all.
func TestCheckMigratedOnFullyMigratedDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "peart.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	if err := CheckMigrated(ctx, db); err != nil {
		t.Errorf("CheckMigrated on a fully migrated database = %v, want nil", err)
	}
}

// TestCheckMigratedNamesEveryPendingMigration is task 14.1's own reproduction of the real bug it
// exists to prevent: internal/store.ListAccounts selects avatar_mime, added by
// 0008_user_avatar_mime.sql (task 11.6), and a database that has every migration except that one
// applied still opens and serves ordinary requests -- it only fails on the specific query that
// touches the new column, "Could not load users" with nothing pointing at the real cause. This
// leaves the highest-numbered migration unapplied deliberately, not a middle one, because
// CheckMigrated must not require every migration to run in order to notice one is missing --
// Migrate's own ordering rule is a different concern (TestMigrateRejectsFileInsertedBeforeAppliedMax).
func TestCheckMigratedNamesEveryPendingMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "peart.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	t.Cleanup(func() { closeT(t, conn) })

	names, err := embeddedNames()
	if err != nil {
		t.Fatalf("embeddedNames: %v", err)
	}
	if len(names) < 2 {
		t.Fatalf("only %d embedded migrations, need at least 2 to leave one unapplied", len(names))
	}
	lastPending := names[len(names)-1]
	for _, name := range names[:len(names)-1] {
		raw, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if err := applyFile(ctx, conn, name, string(raw)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	err = CheckMigrated(ctx, db)
	if err == nil {
		t.Fatal("CheckMigrated succeeded, want an error: the highest migration was never applied")
	}
	if !strings.Contains(err.Error(), lastPending) {
		t.Errorf("error %q does not name the pending migration %q", err, lastPending)
	}
}

// TestCheckMigratedOnNeverMigratedDatabase covers the other real-world case: a brand new database
// file store.Open just created, before anyone has ever run Migrate against it at all --
// schema_migration itself does not exist yet, appliedVersions' own "table not there" branch.
func TestCheckMigratedOnNeverMigratedDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "peart.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	err = CheckMigrated(ctx, db)
	if err == nil {
		t.Fatal("CheckMigrated succeeded, want an error: Migrate was never run against this database")
	}
}

// TestMigrateBackfillsCWEVersionFromCrosswalkVersion is migrations/0023's own required proof (task
// COMPLIANCE-FROZEN-PROVENANCE): a generated_report_compliance_control row already frozen under the
// v1.0 crosswalk, written before this migration ever ran (so it has no cwe_version of its own yet),
// gets backfilled to 4.20 -- the only value the v1.0 crosswalk has ever declared -- not left blank
// and not some other guessed value. Every migration up to but excluding 0023 is applied directly
// (applyFile, the same technique TestMigrateForeignKeyRebuildPreservesChildRow already uses) so the
// fixture below sits on a schema built the normal way; everything but the one row under test is
// created through the real Store API once that schema exists, rather than hand-written raw SQL for
// tables 0023 does not touch at all.
func TestMigrateBackfillsCWEVersionFromCrosswalkVersion(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "peart.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	t.Cleanup(func() { closeT(t, conn) })

	const targetMigration = "0023_generated_report_compliance_control_cwe_version.sql"
	names, err := embeddedNames()
	if err != nil {
		t.Fatalf("embeddedNames: %v", err)
	}
	for _, name := range names {
		if name == targetMigration {
			break
		}
		raw, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if err := applyFile(ctx, conn, name, string(raw)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	s := New(db)
	c, err := s.CreateClient(ctx, ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := s.CreateEngagement(ctx, EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := s.CreateAsset(ctx, e.ID, AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	f, err := s.CreateFinding(ctx, e.ID, FindingInput{
		AssetID: a.ID, Title: "A finding", Severity: domain.SeverityHigh,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	// Written with raw SQL rather than through CreateGeneratedReport: this test deliberately stops
	// the schema at 0023, and the store's own writer inserts columns later migrations add, so it
	// would fail here for a reason that has nothing to do with what this test is about.
	reportID := "01M3REPORTFORBACKFILL0000"
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO generated_report (id, engagement_id, profile_name, format, locale, status, enc_scheme,
			generated_at)
		VALUES (?, ?, 'x', 'pdf', 'en', 'pending', 'none', '2026-01-01T00:00:00Z')`,
		reportID, e.ID,
	); err != nil {
		t.Fatalf("insert generated_report: %v", err)
	}
	r := GeneratedReport{ID: reportID}

	// The row 0023 must backfill, written the way freezeComplianceControlsAtRelease itself did before
	// this migration existed: no cwe_version column to set yet.
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO generated_report_compliance_control
			(id, report_id, finding_id, framework, control, relation, confidence, condition,
			 curated, crosswalk_version, nist_revision)
		VALUES ('gc1', ?, ?, 'NIST-800-53', 'SC-8', 'mitigates', 'high', '', 0, '1.0', '5')`,
		r.ID, f.ID,
	); err != nil {
		t.Fatalf("seed pre-0023 frozen row: %v", err)
	}

	raw, err := migrations.FS.ReadFile(targetMigration)
	if err != nil {
		t.Fatalf("read %s: %v", targetMigration, err)
	}
	if err := applyFile(ctx, conn, targetMigration, string(raw)); err != nil {
		t.Fatalf("apply %s: %v", targetMigration, err)
	}

	var cweVersion string
	if err := db.QueryRowContext(ctx,
		`SELECT cwe_version FROM generated_report_compliance_control WHERE id = 'gc1'`,
	).Scan(&cweVersion); err != nil {
		t.Fatalf("read backfilled cwe_version: %v", err)
	}
	if cweVersion != "4.20" {
		t.Errorf("cwe_version after migrating 0023 = %q, want the backfilled 4.20", cweVersion)
	}
}

// TestMigrateCanonicalizesBareDigitCuratedCWEsAndLeavesRevisionsAlone is 0030's own proof. Built on a
// schema migrated the normal way up to 0029, a fixture with one row of every kind the migration has
// to tell apart, and a published revision whose snapshot still says "602".
//
// The revision is compared byte for byte, snapshot and hash, before and after: ADR 0006 makes it
// immutable, and the divergence between the working copy and an older revision is the intended result.
func TestMigrateCanonicalizesBareDigitCuratedCWEsAndLeavesRevisionsAlone(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "peart.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	t.Cleanup(func() { closeT(t, conn) })

	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") || name >= "0030" {
			continue
		}
		raw, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if err := applyFile(ctx, conn, name, string(raw)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	fixture := `
INSERT INTO client (id, legal_name, display_name, created_at, updated_at)
VALUES ('cli1','Acme S.A.','Acme','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO engagement (id, client_id, code, title, finding_seq, created_at, updated_at)
VALUES ('eng1','cli1','2026-001','Test engagement', 2, '2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO asset (id, engagement_id, name, kind, created_at, updated_at)
VALUES ('asset1','eng1','Website','web_app','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO finding (id, engagement_id, asset_id, seq, display_id, title, severity, created_at, updated_at)
VALUES ('find1','eng1','asset1', 1, '2026-001-01', 'Mixed forms', 'high',
        '2026-01-01T00:00:00Z','2026-01-01T00:00:00Z'),
       ('find2','eng1','asset1', 2, '2026-001-02', 'Both spellings', 'high',
        '2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO finding_mapping (id, finding_id, taxonomy, code, label) VALUES
  ('m1','find1','cwe','602','bare digits'),
  ('m2','find1','cwe','CWE-20','already canonical'),
  ('m3','find1','cwe','cwe-79','typed form this migration leaves'),
  ('m4','find1','cwe','602a','unrecognised'),
  ('m5','find1','owasp','123','other taxonomy'),
  ('m6','find2','cwe','89','bare duplicate'),
  ('m7','find2','cwe','CWE-89','canonical twin');
INSERT INTO finding_revision (id, finding_id, number, snapshot, content_hash, created_at)
VALUES ('rev1','find1', 1, '{"mappings":[{"taxonomy":"cwe","code":"602","label":"bare digits"}]}', 'hash-602',
        '2026-01-02T00:00:00Z');
`
	if _, err := conn.ExecContext(ctx, fixture); err != nil {
		t.Fatalf("fixture: %v", err)
	}

	readRevision := func(q interface {
		QueryRowContext(context.Context, string, ...any) *sql.Row
	}) (snapshot, hash string) {
		t.Helper()
		if err := q.QueryRowContext(ctx,
			`SELECT snapshot, content_hash FROM finding_revision WHERE id = 'rev1'`,
		).Scan(&snapshot, &hash); err != nil {
			t.Fatalf("read revision: %v", err)
		}
		return snapshot, hash
	}
	snapshotBefore, hashBefore := readRevision(conn)

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	rows, err := db.QueryContext(ctx,
		`SELECT finding_id, taxonomy, code, label FROM finding_mapping ORDER BY finding_id, taxonomy, code`)
	if err != nil {
		t.Fatalf("read mappings: %v", err)
	}
	defer func() { closeT(t, rows) }()
	var got []string
	for rows.Next() {
		var findingID, taxonomy, code, label string
		if err := rows.Scan(&findingID, &taxonomy, &code, &label); err != nil {
			t.Fatalf("scan mapping: %v", err)
		}
		got = append(got, findingID+" "+taxonomy+" "+code+" ("+label+")")
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate mappings: %v", err)
	}
	want := []string{
		"find1 cwe 602a (unrecognised)",
		"find1 cwe CWE-20 (already canonical)",
		"find1 cwe CWE-602 (bare digits)",
		"find1 cwe cwe-79 (typed form this migration leaves)",
		"find1 owasp 123 (other taxonomy)",
		"find2 cwe CWE-89 (canonical twin)",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mappings after 0030 =\n  %v\nwant\n  %v", got, want)
	}

	snapshotAfter, hashAfter := readRevision(db)
	if snapshotAfter != snapshotBefore || hashAfter != hashBefore {
		t.Errorf("published revision changed: snapshot %q -> %q, hash %q -> %q; a revision is immutable "+
			"(ADR 0006) and keeps the form it was published with", snapshotBefore, snapshotAfter, hashBefore, hashAfter)
	}
}
