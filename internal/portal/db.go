package portal

import (
	"database/sql"
	"fmt"

	"github.com/mentesan/peart/internal/store"
)

// OpenDB opens the portal process's one and only connection to the database at path, always read
// only: it delegates to store.OpenReadOnly, never store.Open, so mode=ro in the DSN -- enforced by
// the SQLite driver itself, not by filesystem permissions, which do not work with WAL (see ADR
// 0007 and store.OpenReadOnly's own doc comment) -- is the only way this package ever reaches the
// database file. cmd/peart-portal calls nothing else to get a connection.
//
// It returns the raw *sql.DB, not a *store.Store: internal/store.Store carries write methods --
// CreateFinding, DeleteClient, and every other one -- this process must never be able to call in
// the first place, mode=ro or not. internal/portal reads through its own queries (task 6.3),
// selected field by field so internal_only content is never loaded from the database at all
// (CLAUDE.md invariant 6), a guarantee internal/store's own read methods, built for the internal
// surface, do not make.
func OpenDB(path string) (*sql.DB, error) {
	db, err := store.OpenReadOnly(path)
	if err != nil {
		return nil, fmt.Errorf("portal: open database: %w", err)
	}
	return db, nil
}
