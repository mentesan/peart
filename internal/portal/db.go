// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"database/sql"
	"fmt"

	"github.com/mentesan/peart/internal/store"
)

// OpenDB opens the portal process's primary connection to the database at path, always read only:
// it delegates to store.OpenReadOnly, never store.Open, so mode=ro in the DSN -- enforced by the
// SQLite driver itself, not by filesystem permissions, which do not work with WAL (see ADR 0007 and
// store.OpenReadOnly's own doc comment) -- is the only way this package ever reaches the database
// file for everything except a session and the audit trail. See OpenSessionStore for that one,
// narrow exception.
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

// OpenSessionStore opens the portal's one read-write connection to path, for auth.go's login and
// session handling only. api/openapi-portal.yaml's own header states the exception this exists for:
// "no route in this file writes anything except the session and the audit trail." A session cannot
// be created, touched or revoked through a mode=ro connection, so this is a second, genuinely
// writable pool alongside OpenDB's read-only one, not a relaxation of it.
//
// It returns *store.Store, not the raw *sql.DB OpenDB returns, because auth.go's PortalSessionStore
// interface is what actually narrows what gets called through it -- five methods, not
// store.Store's entire write surface -- the same discipline OpenDB's own doc comment describes for
// the read side. The caller must never pass the *store.Store this returns to anything wider than
// that interface.
func OpenSessionStore(path string) (*store.Store, error) {
	db, err := store.Open(path)
	if err != nil {
		return nil, fmt.Errorf("portal: open session store: %w", err)
	}
	return store.New(db), nil
}
