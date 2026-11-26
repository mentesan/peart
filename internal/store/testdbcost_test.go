// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// These three benchmarks exist to size one decision and are not assertions about behaviour: whether
// the template form internal/httpapi already uses is worth adopting in the packages that still
// replay every migration per test (task THE-SETUP-COST-GETS-MEASURED). They decompose the cost of
// one test database into the three terms a test helper actually pays, so the saving is a subtraction
// between measured numbers rather than an estimate:
//
//	Floor        a temporary directory, Open, Close -- what every form pays and no form avoids
//	Migrated     the floor plus replaying every embedded migration, which is what the helpers in
//	             internal/webtest, internal/portaltest and internal/report do today
//	FromTemplate the floor plus writing a finished schema's bytes, which is what internal/httpapi's
//	             openMigratedTestDB does
//
// Migrated minus FromTemplate is the per-creation saving a conversion would buy; FromTemplate minus
// Floor is what it would still cost. Run them under -race and without: -race is what multiplies the
// DDL replay, because it instruments modernc.org/sqlite's own parser and VDBE, and it is the
// condition CI runs in, so a single number without the condition beside it decides wrong.
//
// They are benchmarks and not tests on purpose: nothing here asserts, and `go test` never runs them
// without -bench, so they stay off the path of every existing test.

// migratedSchemaTemplate migrates one database, vacuums it into a self-contained file and returns
// its bytes, once per process. It mirrors the mechanism rather than importing it, and after task
// THE-TEMPLATE-MOVES-TO-A-LEAF the reason is the cycle and nothing else: internal/storetest serves
// this to every caller outside package store, and these benchmarks are in package store. VACUUM
// INTO is what makes the bytes a whole database instead of half of one: it writes no -wal
// companion.
//
// engagement_test.go's own migratedTemplate builds the same thing in the same test binary, so this
// package pays for two. Collapsing them is possible -- same package, both memoised, both fetched
// outside the timed region, so no number here would move -- and was left out of that task, which
// did not touch package store beyond its comments.
var migratedSchemaTemplate = sync.OnceValues(func() ([]byte, error) {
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
	return os.ReadFile(vacuumed)
})

// BenchmarkTestDatabaseFloor measures the part no form of test database avoids.
func BenchmarkTestDatabaseFloor(b *testing.B) {
	for b.Loop() {
		db, err := Open(filepath.Join(b.TempDir(), "peart.db"))
		if err != nil {
			b.Fatalf("Open: %v", err)
		}
		if err := db.Close(); err != nil {
			b.Fatalf("Close: %v", err)
		}
	}
}

// BenchmarkTestDatabaseMigrated measures what a test helper pays today, replaying every embedded
// migration into a database of its own.
func BenchmarkTestDatabaseMigrated(b *testing.B) {
	ctx := context.Background()
	for b.Loop() {
		db, err := Open(filepath.Join(b.TempDir(), "peart.db"))
		if err != nil {
			b.Fatalf("Open: %v", err)
		}
		if err := Migrate(ctx, db); err != nil {
			b.Fatalf("Migrate: %v", err)
		}
		if err := db.Close(); err != nil {
			b.Fatalf("Close: %v", err)
		}
	}
}

// BenchmarkTestDatabaseFromTemplate measures the template form, with the one-time migration outside
// the timed region because a process pays it once however many databases it goes on to create.
func BenchmarkTestDatabaseFromTemplate(b *testing.B) {
	schema, err := migratedSchemaTemplate()
	if err != nil {
		b.Fatalf("migrated template: %v", err)
	}
	for b.Loop() {
		path := filepath.Join(b.TempDir(), "peart.db")
		if err := os.WriteFile(path, schema, 0o600); err != nil {
			b.Fatalf("write database from template: %v", err)
		}
		db, err := Open(path)
		if err != nil {
			b.Fatalf("Open: %v", err)
		}
		if err := db.Close(); err != nil {
			b.Fatalf("Close: %v", err)
		}
	}
}
