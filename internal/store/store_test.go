// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "peart.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	if _, err := db.ExecContext(context.Background(),
		`CREATE TABLE probe (id INTEGER PRIMARY KEY, value TEXT NOT NULL)`,
	); err != nil {
		t.Fatalf("create probe table: %v", err)
	}
	return New(db), db
}

func probeCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	var count int
	if err := db.QueryRowContext(context.Background(), "SELECT count(*) FROM probe").Scan(&count); err != nil {
		t.Fatalf("count probe: %v", err)
	}
	return count
}

func TestWithTxCommitsOnSuccess(t *testing.T) {
	ctx := context.Background()
	s, db := newTestStore(t)

	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO probe (value) VALUES ('a')`)
		return err
	})
	if err != nil {
		t.Fatalf("WithTx: %v", err)
	}

	if got := probeCount(t, db); got != 1 {
		t.Errorf("probe rows after commit = %d, want 1", got)
	}
}

// TestWithTxRollsBackOnError checks two things, and needs both: that the insert is not visible,
// which SQLite alone already guarantees for any transaction nobody committed, whether it was ever
// rolled back or not; and that the pool reports the connection free again afterward, which only
// happens if Rollback (or Commit) actually ran. The first check alone would pass even if this
// package silently forgot to call Rollback and just abandoned the connection.
func TestWithTxRollsBackOnError(t *testing.T) {
	ctx := context.Background()
	s, db := newTestStore(t)

	sentinel := errors.New("boom")
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO probe (value) VALUES ('a')`); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("WithTx error = %v, want it to wrap %v", err, sentinel)
	}

	if got := probeCount(t, db); got != 0 {
		t.Errorf("probe rows after rollback = %d, want 0", got)
	}
	if inUse := db.Stats().InUse; inUse != 0 {
		t.Errorf("connections in use after WithTx returned an error = %d, want 0: the transaction's "+
			"connection was never released back to the pool", inUse)
	}
}

// TestWithTxRollsBackOnPanic checks the same two things TestWithTxRollsBackOnError does, for the
// same reason: an uncommitted insert is invisible regardless of whether anyone ever called
// Rollback, so only the connection-pool check actually proves the panic path releases the
// connection instead of abandoning it.
func TestWithTxRollsBackOnPanic(t *testing.T) {
	ctx := context.Background()
	s, db := newTestStore(t)

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("WithTx did not propagate the panic")
			}
		}()
		_ = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `INSERT INTO probe (value) VALUES ('a')`); err != nil {
				t.Fatal(err)
			}
			panic("deliberate")
		})
	}()

	if got := probeCount(t, db); got != 0 {
		t.Errorf("probe rows after panic = %d, want 0", got)
	}
	if inUse := db.Stats().InUse; inUse != 0 {
		t.Errorf("connections in use after a panic = %d, want 0: the transaction's connection was "+
			"never released back to the pool", inUse)
	}
}

// TestWithTxPanicReportsRollbackFailure proves that a rollback failure during panic recovery is
// not silently dropped: tx.Rollback() is called by fn itself first, so the deferred rollback
// WithTx attempts while unwinding the panic hits an already-finished transaction and fails with
// sql.ErrTxDone, and that failure must surface in the re-thrown panic value.
func TestWithTxPanicReportsRollbackFailure(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)

	func() {
		defer func() {
			p := recover()
			if p == nil {
				t.Fatal("WithTx did not propagate the panic")
			}
			pErr, ok := p.(error)
			if !ok {
				t.Fatalf("recovered value is %T, want an error carrying the rollback failure", p)
			}
			if !strings.Contains(pErr.Error(), "rollback also failed") {
				t.Errorf("recovered error %q does not mention the rollback failure", pErr)
			}
		}()
		_ = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			if err := tx.Rollback(); err != nil {
				t.Fatalf("setup rollback: %v", err)
			}
			panic("deliberate")
		})
	}()
}

// TestWithTxSurfacesContextCanceledNotErrTxDone is task TXBUG's own required proof: when ctx is
// canceled mid-transaction, database/sql's own watcher goroutine rolls the transaction back
// automatically (documented behaviour), so fn's own query fails with context.Canceled and, by the
// time it returns, the automatic rollback has already run. WithTx's own tx.Rollback() in the error
// path then hits sql.ErrTxDone -- before this task, errors.Join folded that into the returned
// error, so a caller (and TestEngagementDetailNarrativeInheritOverrideOverBrowser) saw only
// "transaction has already been committed or rolled back," never the real cause. The sleep after
// cancel gives the watcher goroutine a wide, deterministic head start over this function's own
// Rollback call, so the race this test exists to prove resolves the same way every run.
func TestWithTxSurfacesContextCanceledNotErrTxDone(t *testing.T) {
	s, _ := newTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())

	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		cancel()
		time.Sleep(50 * time.Millisecond)
		_, err := tx.ExecContext(ctx, `INSERT INTO probe (value) VALUES ('a')`)
		return err
	})

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("WithTx error = %v, want errors.Is(err, context.Canceled)", err)
	}
	if strings.Contains(err.Error(), "already been committed or rolled back") {
		t.Errorf("WithTx error = %q, want the real cause (context canceled) not drowned out by "+
			"sql.ErrTxDone from the automatic rollback racing this function's own explicit one", err)
	}
}

func TestWrapNotFound(t *testing.T) {
	other := errors.New("some other failure")

	tests := []struct {
		name string
		in   error
		want error
	}{
		{"nil passes through", nil, nil},
		{"ErrNoRows becomes ErrNotFound", sql.ErrNoRows, ErrNotFound},
		{"wrapped ErrNoRows becomes ErrNotFound", fmt.Errorf("scan: %w", sql.ErrNoRows), ErrNotFound},
		{"other error passes through unchanged", other, other},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := wrapNotFound(tt.in)
			if tt.want == nil {
				if got != nil {
					t.Errorf("wrapNotFound(%v) = %v, want nil", tt.in, got)
				}
				return
			}
			if !errors.Is(got, tt.want) {
				t.Errorf("wrapNotFound(%v) = %v, want it to be %v", tt.in, got, tt.want)
			}
		})
	}
}

// TestStoreCloseClosesUnderlyingConnection is what internal/portal.OpenSessionStore (task 6.2)
// needs: a caller that only ever holds a *Store, never the *sql.DB passed to New, still has a way
// to release the connection.
func TestStoreCloseClosesUnderlyingConnection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "peart.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	s := New(db)

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := db.Ping(); err == nil {
		t.Fatal("Ping succeeded after Close, want the underlying connection to be closed")
	}
}
