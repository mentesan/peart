package store

import (
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// closeT closes c and reports any error as a test failure. A pool or connection that fails to
// close cleanly is worth knowing about even in a test where closing is just cleanup, not the
// behaviour under test, which is why this exists instead of a bare deferred Close ignoring it.
func closeT(t *testing.T, c io.Closer) {
	t.Helper()
	if err := c.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
}

// TestOpenAppliesPragmasToEveryConnection is the test docs/data-model.md section 2 asks for by
// name: not that Open sets the pragmas, but that the effect holds on every connection the pool
// hands out, including ones opened after the first. It forces several distinct physical
// connections by reserving them with db.Conn and holding all of them open at once, since a pool
// that only ever reuses one idle connection would pass this test for the wrong reason.
func TestOpenAppliesPragmasToEveryConnection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "peart.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeT(t, db) })

	const n = 8
	db.SetMaxOpenConns(n)

	ctx := context.Background()
	conns := make([]*sql.Conn, n)
	for i := range conns {
		c, err := db.Conn(ctx)
		if err != nil {
			t.Fatalf("reserving connection %d: %v", i, err)
		}
		conns[i] = c
		t.Cleanup(func() { closeT(t, c) })
	}

	for i, c := range conns {
		var foreignKeys int
		if err := c.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
			t.Fatalf("connection %d: PRAGMA foreign_keys: %v", i, err)
		}
		if foreignKeys != 1 {
			t.Errorf("connection %d: PRAGMA foreign_keys = %d, want 1", i, foreignKeys)
		}

		var journalMode string
		if err := c.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil {
			t.Fatalf("connection %d: PRAGMA journal_mode: %v", i, err)
		}
		if journalMode != "wal" {
			t.Errorf("connection %d: PRAGMA journal_mode = %q, want \"wal\"", i, journalMode)
		}

		var synchronous int
		if err := c.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&synchronous); err != nil {
			t.Fatalf("connection %d: PRAGMA synchronous: %v", i, err)
		}
		if synchronous != 1 { // NORMAL
			t.Errorf("connection %d: PRAGMA synchronous = %d, want 1 (NORMAL)", i, synchronous)
		}

		var busyTimeout int
		if err := c.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
			t.Fatalf("connection %d: PRAGMA busy_timeout: %v", i, err)
		}
		if busyTimeout != 5000 {
			t.Errorf("connection %d: PRAGMA busy_timeout = %d, want 5000", i, busyTimeout)
		}
	}
}

// TestOpenReadOnlyRejectsWrites is the test docs/security.md section 3.1 asks for explicitly:
// "confirme esse comportamento com um teste de integração que tente uma escrita pelo portal e
// espere falha; não confie na leitura deste parágrafo." A read through the same connection has to
// keep working, or this would just be a broken connection, not a read-only one.
func TestOpenReadOnlyRejectsWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "peart.db")

	rw, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := rw.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY, label TEXT NOT NULL)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := rw.Exec("INSERT INTO t (id, label) VALUES (1, 'seed')"); err != nil {
		t.Fatalf("seed insert: %v", err)
	}
	if err := rw.Close(); err != nil {
		t.Fatalf("close read-write pool: %v", err)
	}

	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	t.Cleanup(func() { closeT(t, ro) })

	if _, err := ro.Exec("INSERT INTO t (id, label) VALUES (2, 'from the portal')"); err == nil {
		t.Fatal("write through a read-only connection succeeded, want an error")
	}

	var label string
	if err := ro.QueryRow("SELECT label FROM t WHERE id = 1").Scan(&label); err != nil {
		t.Fatalf("read through the read-only connection: %v", err)
	}
	if label != "seed" {
		t.Errorf("label = %q, want %q", label, "seed")
	}
}

// TestOpenReadOnlyDoesNotCreateMissingFile guards the other half of "not by filesystem
// permissions, by mode=ro": the driver always requests SQLITE_OPEN_CREATE from the C layer, and
// mode=ro has to actually override that, or a portal started before the database exists would
// silently create an empty one instead of failing loudly.
func TestOpenReadOnlyDoesNotCreateMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist.db")

	db, err := OpenReadOnly(path)
	if err == nil {
		closeT(t, db)
		t.Fatal("OpenReadOnly on a nonexistent file succeeded, want an error")
	}

	if _, statErr := os.Stat(path); statErr == nil {
		t.Fatal("OpenReadOnly created the database file it was only supposed to read")
	}
}

// TestOpenRejectsPathWithQueryOrFragmentCharacters is the boundary case for dsn's own defence:
// a path containing '?' or '#' has to be refused, not silently misinterpreted as the start of a
// query string.
func TestOpenRejectsPathWithQueryOrFragmentCharacters(t *testing.T) {
	for _, path := range []string{"peart.db?mode=rw", "peart.db#fragment"} {
		if _, err := Open(path); err == nil {
			t.Errorf("Open(%q) succeeded, want an error", path)
		}
	}
}
