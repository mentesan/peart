// SPDX-License-Identifier: AGPL-3.0-only

// Package storetest hands a test its own migrated database, written from a template built once per
// test binary. It is a leaf on purpose: it imports internal/store, testing and the standard library
// and nothing else, and only test code imports it, which is the whole reason it may import testing
// at all. The day someone wants to put another kind of test helper here is the day to open another
// package: this one serves test databases.
//
// Migrating in place per test was the largest single term in three test binaries' wall clock. Task
// THE-SETUP-COST-GETS-MEASURED measured one creation on 2026-11-25, under -race on an idle machine:
// 1367.3 ms migrating in place against 26.98 ms writing a finished schema and opening it, so each
// creation this package serves saves 1340.3 ms. That was 44.1% of internal/webtest's wall, 48.8% of
// internal/portaltest's and 78.1% of internal/report's. The replayed DDL is what costs, not file
// I/O: the race detector instruments modernc.org/sqlite's own pure-Go parser and VDBE, and the same
// creation without -race is 42.13 ms. Writing a finished schema parses no SQL at all.
//
// One consequence is deliberate, and is the price of the saving: a suite served from here no longer
// replays store.Migrate once per test, so it no longer exercises the migration runner incidentally.
// That runner is covered where it belongs, by internal/store/migrate_test.go, which opens an empty
// database and applies every embedded migration for real.
package storetest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/mentesan/peart/internal/store"
)

// fixtureMode is the mode every database written here is born with. It is a fixture's mode and not
// an installation's -- nothing this package writes outlives the test's own t.TempDir -- which is
// why internal/store's named modes, and the store-mode-guard that reads that one directory, have
// nothing to say about this number.
const fixtureMode = 0o600

// migratedTemplate is one empty, fully migrated database, built once per test binary and handed out
// as bytes, never as a path and never as an open handle. Bytes are what makes the copy unavoidable:
// a caller handed the template itself would see every other caller's rows, which is the failure
// TestDBGivesEachCallerAnIndependentMigratedDatabase exists to make impossible.
//
// The file is produced with VACUUM INTO for the reason CLAUDE.md gives for backups: it writes a
// self-contained database with no -wal companion, so the bytes read back are the whole database and
// can never be the half of one that a copy of a live WAL database would be.
//
// package store keeps a copy of this mechanism (internal/store/engagement_test.go), and that copy is
// irreducible: those tests are in package store, so importing a package that imports store would be
// a cycle. The exception is the cycle, not the absence of a place for it.
//
// Every path below is this closure's own, os.MkdirTemp's directory plus a constant name, with
// nothing from any caller in it. That is why the one gosec G304 is silenced at its site: the
// config's G304 exclusion is scoped to _test.go so that non-test code still gates, and this file is
// non-test only because Go packages it that way. Widening the exclusion to this directory would
// turn it into a place where that rule stops applying to whatever is added here next.
var migratedTemplate = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "peart-storetest-schema")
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

	schema, err := os.ReadFile(vacuumed) //nolint:gosec // G304: the path is this closure's own, see above.
	if err != nil {
		return nil, fmt.Errorf("read template: %w", err)
	}
	return schema, nil
})

// Path returns the path of a fresh, fully migrated database under the test's own t.TempDir, with
// nothing open on it. It is for the caller that opens the database itself, because it already has
// its own close to arrange around whatever else it builds on top.
func Path(t *testing.T) string {
	t.Helper()
	schema, err := migratedTemplate()
	if err != nil {
		t.Fatalf("storetest: migrated template: %v", err)
	}
	path := filepath.Join(t.TempDir(), "peart.db")
	if err := os.WriteFile(path, schema, fixtureMode); err != nil {
		t.Fatalf("storetest: write database from template: %v", err)
	}
	return path
}

// DB returns a fresh, fully migrated database, opened through store.Open and closed when the test
// ends. It is for the caller that wants the handle and nothing else.
func DB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(Path(t))
	if err != nil {
		t.Fatalf("storetest: open database: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("storetest: close database: %v", err)
		}
	})
	return db
}
