// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mentesan/peart/migrations"
)

// migrateThrough applies every embedded migration up to and including last, and stops there. It is
// how a test gets a database in the state that existed before one particular migration, which is the
// only way to assert what that migration does to data that was already there.
func migrateThrough(ctx context.Context, t *testing.T, db *sql.DB, last string) {
	t.Helper()
	names, err := embeddedNames()
	if err != nil {
		t.Fatalf("embeddedNames: %v", err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("acquire connection: %v", err)
	}
	defer func() { _ = conn.Close() }()
	for _, name := range names {
		raw, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if err := applyFile(ctx, conn, name, string(raw)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
		if name == last {
			return
		}
	}
	t.Fatalf("no embedded migration named %q", last)
}

// documentKindMigration is the file under test, named once so the two tests below and any reader
// agree on which one they are about.
const documentKindMigration = "0031_generated_report_document_kind.sql"

// TestDocumentKindMigrationKeepsExistingReports is ADR 0018's whole reason for being an ADD COLUMN:
// the rows this touches are reports already delivered to clients, with three tables referencing
// them, and the alternative -- widening a CHECK on `format`, which SQLite only does by rebuilding
// the table -- is twelve steps in which forgetting any one of those loses that data.
//
// So the database is taken to the state before this migration, filled with a report in every format
// and a row in each dependent table, and only then migrated. Every existing report has to come out
// 'full', every dependent row has to still be there, and no reference may dangle.
func TestDocumentKindMigrationKeepsExistingReports(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "peart.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	names, err := embeddedNames()
	if err != nil {
		t.Fatalf("embeddedNames: %v", err)
	}
	previous := ""
	for i, name := range names {
		if name == documentKindMigration {
			if i == 0 {
				t.Fatal("the migration under test is the first one; this test assumes a schema before it")
			}
			previous = names[i-1]
		}
	}
	if previous == "" {
		t.Fatalf("%s is not among the embedded migrations", documentKindMigration)
	}
	migrateThrough(ctx, t, db, previous)

	s := New(db)
	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)

	// A finding with one revision, so the delivery manifest below has a real revision to point at:
	// generated_report_revision references finding_revision with ON DELETE RESTRICT.
	asset := mustCreateAsset(t, s, engagement.ID)
	findingID := mustCreateFinding(t, s, engagement.ID, asset.ID).ID

	formats := []string{"pdf", "markdown", "xlsx", "kit"}
	reportIDs := make([]string, 0, len(formats))
	for i, format := range formats {
		id := "rep-" + format
		reportIDs = append(reportIDs, id)
		if _, err := db.ExecContext(ctx, `
			INSERT INTO generated_report (id, engagement_id, profile_name, format, locale, status,
				storage_path, size_bytes, sha256, enc_scheme, generated_at)
			VALUES (?, ?, 'Perfil', ?, 'pt-BR', 'ready', ?, ?, ?, 'none', '2026-09-01T10:00:00Z')`,
			id, engagement.ID, format, "/tmp/"+id, 100+i, strings.Repeat("a", 64),
		); err != nil {
			t.Fatalf("insert %s report: %v", format, err)
		}
		// One row in each of the three tables that reference generated_report, so "nothing dependent
		// was lost" is a claim with something behind it.
		if _, err := db.ExecContext(ctx, `
			INSERT INTO finding_revision (id, finding_id, number, snapshot, content_hash, created_at)
			VALUES (?, ?, ?, '{}', ?, '2026-09-01T09:00:00Z')`,
			"rev-"+format, findingID, i+1, strings.Repeat("d", 64),
		); err != nil {
			t.Fatalf("insert finding revision for %s: %v", format, err)
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO generated_report_revision (report_id, revision_id) VALUES (?, ?)`,
			id, "rev-"+format,
		); err != nil {
			t.Fatalf("insert manifest row for %s: %v", format, err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO generated_report_compliance_control
				(id, report_id, finding_id, framework, control, relation, confidence, curated)
			VALUES (?, ?, ?, 'NIST-800-53', ?, 'mitigates', 'high', 0)`,
			"cc-"+format, id, findingID, "AC-"+format,
		); err != nil {
			t.Fatalf("insert compliance row for %s: %v", format, err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO generated_report_signature
				(id, generated_report_id, storage_path, size_bytes, sha256, provider, signed_at, imported_at)
			VALUES (?, ?, ?, 10, ?, 'manual', '2026-09-02T10:00:00Z', '2026-09-02T10:00:00Z')`,
			"sig-"+format, id, "/tmp/sig-"+format, strings.Repeat("b", 64),
		); err != nil {
			t.Fatalf("insert signature row for %s: %v", format, err)
		}
	}

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate (through %s): %v", documentKindMigration, err)
	}

	for _, id := range reportIDs {
		var kind string
		var summaryOf sql.NullString
		if err := db.QueryRowContext(ctx,
			`SELECT document_kind, summary_of_report_id FROM generated_report WHERE id = ?`, id,
		).Scan(&kind, &summaryOf); err != nil {
			t.Fatalf("read %s back: %v", id, err)
		}
		if kind != "full" {
			t.Errorf("%s came out of the migration as %q, want full", id, kind)
		}
		if summaryOf.Valid {
			t.Errorf("%s came out referencing %q, want null", id, summaryOf.String)
		}
	}

	for _, table := range []string{
		"generated_report_revision", "generated_report_compliance_control", "generated_report_signature",
	} {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&count); err != nil { //nolint:gosec
			// G202: table comes from this test's own literal slice, never from input.
			t.Fatalf("count %s: %v", table, err)
		}
		if count != len(formats) {
			t.Errorf("%s has %d row(s) after the migration, want %d: a dependent row was lost",
				table, count, len(formats))
		}
	}

	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatalf("foreign_key_check: %v", err)
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		t.Error("foreign_key_check reports a violation after the migration")
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("foreign_key_check rows: %v", err)
	}
}

// TestDocumentKindConstraintsRefuseImpossibleRows is the other half: what the database itself will
// not hold, so a writer that skipped every Go-side check still cannot produce a summary in a format
// that cannot circulate, a kind nothing reads, or a full report pointing at another report.
func TestDocumentKindConstraintsRefuseImpossibleRows(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)

	insert := func(id, format, kind string, summaryOf any) error {
		_, err := s.db.ExecContext(ctx, `
			INSERT INTO generated_report (id, engagement_id, profile_name, format, locale, status,
				storage_path, size_bytes, sha256, enc_scheme, generated_at, document_kind, summary_of_report_id)
			VALUES (?, ?, 'Perfil', ?, 'pt-BR', 'ready', ?, 10, ?, 'none', '2026-09-01T10:00:00Z', ?, ?)`,
			id, engagement.ID, format, "/tmp/"+id, strings.Repeat("c", 64), kind, summaryOf)
		return err
	}

	if err := insert("full-pdf", "pdf", "full", nil); err != nil {
		t.Fatalf("a plain full PDF must be accepted: %v", err)
	}

	tests := []struct {
		name, id, format, kind string
		summaryOf              any
	}{
		{name: "a summary in xlsx", id: "sum-xlsx", format: "xlsx", kind: "retest_summary"},
		{name: "a summary in markdown", id: "sum-md", format: "markdown", kind: "retest_summary"},
		{name: "a kind nothing reads", id: "bad-kind", format: "pdf", kind: "retest-summary"},
		{name: "a full report referencing another", id: "full-ref", format: "pdf", kind: "full",
			summaryOf: "full-pdf"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := insert(tt.id, tt.format, tt.kind, tt.summaryOf); err == nil {
				t.Error("the database accepted a row it has a CHECK against")
			}
		})
	}

	// And the cascade: a summary exists only against the report it cites, so deleting that report
	// takes the summary with it rather than leaving an id that resolves to nothing.
	if err := insert("sum-pdf", "pdf", "retest_summary", "full-pdf"); err != nil {
		t.Fatalf("a summary in pdf referencing a full report must be accepted: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM generated_report WHERE id = 'full-pdf'`); err != nil {
		t.Fatalf("delete the referenced report: %v", err)
	}
	var left int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM generated_report WHERE id = 'sum-pdf'`).Scan(&left); err != nil {
		t.Fatalf("count the summary: %v", err)
	}
	if left != 0 {
		t.Error("the summary survived the report it references: its reference block now cites a row " +
			"nothing can resolve")
	}
}
