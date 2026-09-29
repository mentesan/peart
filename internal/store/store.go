// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"

	"github.com/mentesan/peart/internal/domain"
)

// ErrNotFound is returned by a scoped lookup whose scope and filter matched no row. Store methods
// translate sql.ErrNoRows to this, through wrapNotFound, so a caller outside this package never
// needs to import database/sql just to recognise "no matching row".
var ErrNotFound = errors.New("store: not found")

// Store is the single type every query in this package hangs off. Its connection pool is
// unexported and there is no accessor for it, so a method defined outside this package has no way
// to reach the database directly: "nenhuma query existe fora deste pacote" is a property Go's own
// visibility rules enforce, not a convention that relies on nobody breaking it.
type Store struct {
	db  *sql.DB
	ids *domain.IDGenerator

	// mappingTitles resolves a technique_mapping's own WSTG or ASVS code to its title, from the
	// bundled framework catalogues (catalogs.FS), for GetTechnique's own display_title. Parsed at
	// most once per Store, on first use, and cached here rather than in a package-level variable,
	// the same "owned by the Store, not the package" rule ids above already follows: it is
	// deterministic content derived once from an embedded, unchanging file set, never written to
	// again after mappingTitlesOnce fires.
	mappingTitlesOnce sync.Once
	mappingTitles     mappingTitleIndex
	mappingTitlesErr  error
}

// New returns a Store backed by db, which is expected to already have come from Open or
// OpenReadOnly so the pragmas docs/data-model.md section 2 requires are in effect. It owns one
// IDGenerator for the lifetime of the Store, per domain.IDGenerator's own rule against hiding
// mutable state behind a package-level variable: it is constructed once, here, and never again.
func New(db *sql.DB) *Store {
	return &Store{db: db, ids: domain.NewIDGenerator()}
}

// Close closes the connection pool backing s. Most callers in this codebase hold on to the *sql.DB
// they passed to New themselves and close that directly (cmd/peart's own subcommands all do), but
// a caller that only ever receives a *Store -- internal/portal.OpenSessionStore, task 6.2, is the
// first one -- has no other way to release the connection when it is done with it.
func (s *Store) Close() error {
	return s.db.Close()
}

// querier is satisfied by both *sql.DB and *sql.Tx, so a query helper, or a future store method
// built on one, works unchanged whether it runs standalone against the pool or inside WithTx.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

var (
	_ querier = (*sql.DB)(nil)
	_ querier = (*sql.Tx)(nil)
)

// WithTx runs fn in a single transaction. A nil return commits; any other return rolls back and
// the error comes back joined with a rollback failure, if there was one, instead of hiding it.
//
// fn is handed the *sql.Tx as an argument and has no other route to one: this package exposes no
// exported BeginTx, and the unexported one lives only here. There is consequently no call site,
// in this package or any other, where starting a transaction and forgetting to end it is
// something the code could even attempt -- ending it is this function's job, structurally, not
// something left to whoever writes fn to remember.
//
// A panic inside fn rolls back before the panic continues past this function, so a bug in fn can
// never leave a transaction open or partially applied; if the rollback itself fails while
// unwinding a panic, that failure is folded into the re-thrown panic value rather than discarded.
//
// database/sql itself rolls a transaction back automatically, from a goroutine watching ctx, the
// moment ctx is canceled -- documented behaviour, not a bug in this function. When that is what
// happened, fn's own error is context.Canceled (or context.DeadlineExceeded), and the Rollback
// below runs against a transaction already gone, returning sql.ErrTxDone: a second, misleading
// error joined onto the first one, drowning out the real cause (task TXBUG) with "transaction has
// already been committed or rolled back" -- true, but not why fn actually failed. ErrTxDone here
// is consequently not a rollback failure to report, only confirmation the automatic rollback beat
// this one to it.
func (s *Store) WithTx(ctx context.Context, fn func(ctx context.Context, tx *sql.Tx) error) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin transaction: %w", err)
	}

	defer func() {
		if p := recover(); p != nil {
			if rbErr := tx.Rollback(); rbErr != nil {
				panic(fmt.Errorf("store: transaction panicked (%v), and rollback also failed: %w", p, rbErr))
			}
			panic(p)
		}
	}()

	if err := fn(ctx, tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			return errors.Join(fmt.Errorf("store: transaction: %w", err), rbErr)
		}
		return fmt.Errorf("store: transaction: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	return nil
}

// wrapNotFound translates sql.ErrNoRows into ErrNotFound, the sentinel every scoped lookup in this
// package reports instead, and passes any other error through unchanged for the caller to wrap
// with the operation-specific context sql.ErrNoRows itself does not carry (which engagement, which
// id). A nil err passes through as nil.
func wrapNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
