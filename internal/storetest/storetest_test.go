// SPDX-License-Identifier: AGPL-3.0-only

package storetest

import (
	"context"
	"database/sql"
	"io/fs"
	"testing"

	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/migrations"
)

// TestDBGivesEachCallerAnIndependentMigratedDatabase is this package's own required proof, and the
// reason the template is handed out as bytes rather than as a path every caller could open. It
// asserts the two halves separately: a database written from the template records every embedded
// migration as applied, exactly as store.Migrate would have left it, and two databases from the
// same template share nothing, so a row written to one is invisible to the other. A template handed
// out by reference instead of by copy satisfies the first half and silently breaks the second,
// which is why one assertion would not do.
//
// The empty-glob guard is not defensive clutter: without it a glob that matched nothing would make
// the first half compare zero against zero and pass, which is the shape of a green that means
// nothing was measured.
func TestDBGivesEachCallerAnIndependentMigratedDatabase(t *testing.T) {
	ctx := context.Background()
	embedded, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatalf("glob embedded migrations: %v", err)
	}
	if len(embedded) == 0 {
		t.Fatal("no embedded migrations found: the count below would compare zero against zero")
	}

	first, second := DB(t), DB(t)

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

// TestPathGivesEachCallerItsOwnFile is the same property one layer down, where the copy is actually
// made: Path is what writes the bytes, and two calls that returned the same path would hand two
// callers one database without either of them doing anything wrong.
func TestPathGivesEachCallerItsOwnFile(t *testing.T) {
	if first, second := Path(t), Path(t); first == second {
		t.Errorf("Path returned %q twice: every caller must get a file of its own", first)
	}
}
