// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/mentesan/peart/migrations"
)

// leadingForeignKeysOff and trailingForeignKeysOn are the exact statements a migration file must
// use as its literal first and last non-comment, non-blank line to opt into this runner disabling
// foreign key enforcement for the file and re-enabling it afterward. SQLite treats PRAGMA
// foreign_keys as a no-op inside a transaction, so a migration that needs the documented twelve
// step ALTER TABLE procedure cannot just include the pragma inline and trust the runner's
// per-file transaction to honour it: the DROP TABLE at the heart of the rebuild would execute
// with enforcement still on and silently cascade deletes into every child row. That is not
// hypothetical: it happened once, against migrations/0004_report_generation_state.sql, before
// this runner existed to catch it; the reproduction is preserved in migrate_test.go. See ADR 0015
// for why this named exception exists instead of a strict, universal one-transaction-per-file rule.
const (
	leadingForeignKeysOff = "PRAGMA foreign_keys = OFF;"
	trailingForeignKeysOn = "PRAGMA foreign_keys = ON;"
)

// Migrate applies every migration in migrations.FS that is not already recorded in
// schema_migration, in filename order, one transaction per file. Re-running it is a no-op: a
// version already present in schema_migration is skipped, never re-applied.
//
// Two situations are refused outright rather than silently worked around:
//
//   - schema_migration records a version with no corresponding embedded file. This happens when
//     an older binary, built before a migration existed, runs against a database a newer binary
//     already migrated; proceeding would mean guessing at schema state instead of knowing it.
//   - An unrecorded file sorts before the highest recorded version. migrations/0001_init.sql
//     through 0004_report_generation_state.sql form a sequence where each one may assume
//     everything before it already ran; a file inserted into the middle of an already applied
//     sequence breaks that assumption for whoever wrote the later ones without knowing the
//     earlier ones had grown a sibling.
func Migrate(ctx context.Context, db *sql.DB) (err error) {
	names, err := embeddedNames()
	if err != nil {
		return err
	}

	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("store: acquire connection: %w", err)
	}
	defer func() {
		err = errors.Join(err, conn.Close())
	}()

	applied, err := appliedVersions(ctx, conn)
	if err != nil {
		return err
	}

	embeddedSet := make(map[string]bool, len(names))
	for _, name := range names {
		embeddedSet[name] = true
	}
	maxApplied := ""
	for version := range applied {
		if !embeddedSet[version] {
			return fmt.Errorf(
				"store: schema_migration records %q as applied, but no such file exists among "+
					"the embedded migrations; refusing to proceed against an unrecognised "+
					"schema history", version)
		}
		if version > maxApplied {
			maxApplied = version
		}
	}

	for _, name := range names {
		if applied[name] {
			continue
		}
		if maxApplied != "" && name < maxApplied {
			return fmt.Errorf(
				"store: migration %s was added after %s was already applied; migrations must "+
					"not be inserted before the highest applied version", name, maxApplied)
		}

		raw, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			return fmt.Errorf("store: read %s: %w", name, err)
		}
		if err := applyFile(ctx, conn, name, string(raw)); err != nil {
			return fmt.Errorf("store: apply %s: %w", name, err)
		}

		maxApplied = name
	}

	return nil
}

// CheckMigrated returns an error naming every migration in migrations.FS not yet recorded in
// schema_migration, applying nothing itself. cmd/peart/serve.go and cmd/peart-portal/serve.go
// both call this before accepting connections: a database that fell behind after `git pull`
// picked up a new migration otherwise boots normally and only fails on whichever query first
// touches the column that migration would have added -- "Could not load users" with no hint the
// real cause was a `make migrate` never run. Read-only, so it works the same way against
// OpenReadOnly's connection, which cmd/peart-portal uses and cannot apply a migration through
// even if this function tried to.
func CheckMigrated(ctx context.Context, db *sql.DB) (err error) {
	names, err := embeddedNames()
	if err != nil {
		return err
	}

	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("store: acquire connection: %w", err)
	}
	defer func() {
		err = errors.Join(err, conn.Close())
	}()

	applied, err := appliedVersions(ctx, conn)
	if err != nil {
		return err
	}

	var pending []string
	for _, name := range names {
		if !applied[name] {
			pending = append(pending, name)
		}
	}
	if len(pending) > 0 {
		return fmt.Errorf(
			"store: %d migration(s) not applied: %s (run `make migrate` against this database)",
			len(pending), strings.Join(pending, ", "))
	}
	return nil
}

// embeddedNames returns the *.sql file names in migrations.FS, sorted lexicographically, which
// is also their applied order: the four digit numeric prefix zero pads, so filename order and
// migration order agree.
func embeddedNames() ([]string, error) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return nil, fmt.Errorf("store: read embedded migrations: %w", err)
	}

	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names, nil
}

// appliedVersions returns the set of migration filenames already recorded in schema_migration. On
// a database that has never had a migration applied, schema_migration does not exist yet -- it is
// created by migrations/0001_init.sql, the first migration -- so this checks for the table via
// sqlite_master first, rather than running the query and pattern matching the error message that
// comes back for a table that is not there.
func appliedVersions(ctx context.Context, conn *sql.Conn) (applied map[string]bool, err error) {
	var tableCount int
	err = conn.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migration'`,
	).Scan(&tableCount)
	if err != nil {
		return nil, fmt.Errorf("store: check for schema_migration: %w", err)
	}
	if tableCount == 0 {
		return map[string]bool{}, nil
	}

	rows, err := conn.QueryContext(ctx, `SELECT version FROM schema_migration`)
	if err != nil {
		return nil, fmt.Errorf("store: read schema_migration: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	applied = map[string]bool{}
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			return nil, fmt.Errorf("store: scan schema_migration: %w", err)
		}
		applied[version] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: read schema_migration: %w", err)
	}
	return applied, nil
}

// applyFile runs one migration file's SQL against conn and records its version, as close to one
// transaction as SQLite's rules about PRAGMA foreign_keys allow.
//
// A file whose first non-comment, non-blank statement is exactly leadingForeignKeysOff, and whose
// last is exactly trailingForeignKeysOn, has those two statements run outside the transaction, in
// the order SQLite's documented ALTER TABLE procedure requires: foreign keys disabled before the
// transaction opens, everything else including the schema_migration insert inside it, foreign
// keys re-enabled after it commits, then a foreign_key_check to catch anything the rebuild broke.
// Every other file runs entirely inside the one transaction, pragma-free.
func applyFile(ctx context.Context, conn *sql.Conn, name, sqlText string) error {
	hasLeadingOff := firstStatement(sqlText) == leadingForeignKeysOff
	hasTrailingOn := lastStatement(sqlText) == trailingForeignKeysOn

	body := sqlText
	if hasLeadingOff {
		if _, err := conn.ExecContext(ctx, leadingForeignKeysOff); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		body = body[strings.Index(body, leadingForeignKeysOff)+len(leadingForeignKeysOff):]
	}
	if hasTrailingOn {
		body = body[:strings.LastIndex(body, trailingForeignKeysOn)]
	}

	if err := applyBodyInTransaction(ctx, conn, name, body); err != nil {
		return err
	}

	if hasTrailingOn {
		if _, err := conn.ExecContext(ctx, trailingForeignKeysOn); err != nil {
			return fmt.Errorf("re-enable foreign keys: %w", err)
		}
	}

	if hasLeadingOff && hasTrailingOn {
		if err := checkForeignKeys(ctx, conn, name); err != nil {
			return err
		}
	}

	return nil
}

// applyBodyInTransaction runs body and the schema_migration bookkeeping insert as a single
// transaction: either the file's changes land together with the record that it was applied, or
// neither does.
func applyBodyInTransaction(ctx context.Context, conn *sql.Conn, name, body string) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}

	if _, err := tx.ExecContext(ctx, body); err != nil {
		return errors.Join(err, tx.Rollback())
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migration (version, applied_at) VALUES (?, ?)`,
		name, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return errors.Join(fmt.Errorf("record version: %w", err), tx.Rollback())
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// checkForeignKeys runs PRAGMA foreign_key_check after a rebuild that toggled foreign key
// enforcement off and back on, and fails loudly if the rebuild left any row pointing at something
// that no longer exists. A migration that needed the pragma toggle in the first place is exactly
// the kind that can get this wrong.
func checkForeignKeys(ctx context.Context, conn *sql.Conn, name string) (err error) {
	rows, err := conn.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return fmt.Errorf("foreign_key_check after %s: %w", name, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	var violations []string
	for rows.Next() {
		var table, refTable string
		var rowid sql.NullInt64
		var fkid int
		if err := rows.Scan(&table, &rowid, &refTable, &fkid); err != nil {
			return fmt.Errorf("scan foreign_key_check row: %w", err)
		}
		violations = append(violations, fmt.Sprintf("%s -> %s (fk #%d)", table, refTable, fkid))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("foreign_key_check after %s: %w", name, err)
	}
	if len(violations) > 0 {
		return fmt.Errorf("store: %s left dangling foreign keys: %s",
			name, strings.Join(violations, ", "))
	}
	return nil
}

// firstStatement and lastStatement return the first and last non-blank, non-comment line of sql,
// trimmed. Comments are common at the top of a migration file explaining what it does and why --
// migrations/0004_report_generation_state.sql opens with about twenty lines of them -- so a plain
// prefix or suffix check against the raw text would miss a leading or trailing pragma entirely,
// which is exactly the bug that first made this function necessary.
func firstStatement(sqlText string) string {
	for _, line := range strings.Split(sqlText, "\n") {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "--") {
			continue
		}
		return l
	}
	return ""
}

func lastStatement(sqlText string) string {
	lines := strings.Split(sqlText, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if l == "" || strings.HasPrefix(l, "--") {
			continue
		}
		return l
	}
	return ""
}
