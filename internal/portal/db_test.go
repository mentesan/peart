// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mentesan/peart/internal/store"
)

// TestOpenDBRejectsWrites is the test task 6.1 asks for by name: a write attempted through the
// portal's own connection function must fail, imposed by the driver via mode=ro, not by filesystem
// permission -- which does not work with WAL, per ADR 0007's own rejected alternative, and a test
// that confused the two would give false confidence.
//
// This is deliberately not a duplicate of internal/store's own TestOpenReadOnlyRejectsWrites: that
// one proves store.OpenReadOnly itself is read only. This one proves OpenDB, the actual entry
// point cmd/peart-portal calls, still routes through it -- the regression this guards against is
// someone quietly wiring OpenDB to store.Open instead, which would compile and run fine right up
// until it mattered.
func TestOpenDBRejectsWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "peart.db")

	rw, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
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

	db, err := OpenDB(path)
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})

	if _, err := db.Exec("INSERT INTO t (id, label) VALUES (2, 'from the portal')"); err == nil {
		t.Fatal("write through OpenDB succeeded, want an error")
	}

	// A read through the same connection has to keep working, or this would just be a broken
	// connection, not a read-only one.
	var label string
	if err := db.QueryRow("SELECT label FROM t WHERE id = 1").Scan(&label); err != nil {
		t.Fatalf("read through OpenDB: %v", err)
	}
	if label != "seed" {
		t.Errorf("label = %q, want %q", label, "seed")
	}
}

// TestOpenDBMissingFile guards the other half of "not by filesystem permissions, by mode=ro": a
// portal started before the database exists must fail loudly, not silently create an empty one.
func TestOpenDBMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist.db")

	db, err := OpenDB(path)
	if err == nil {
		_ = db.Close()
		t.Fatal("OpenDB on a nonexistent file succeeded, want an error")
	}
	if _, statErr := os.Stat(path); statErr == nil {
		t.Fatal("OpenDB created the database file it was only supposed to read")
	}
}

// TestOpenSessionStoreCanWrite is OpenSessionStore's own reason to exist: unlike OpenDB, this
// connection must actually accept a write, or task 6.2's login could never persist a session.
func TestOpenSessionStoreCanWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "peart.db")
	rw, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := store.Migrate(context.Background(), rw); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	if err := rw.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	st, err := OpenSessionStore(path)
	if err != nil {
		t.Fatalf("OpenSessionStore: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})

	c, err := st.CreateClient(context.Background(), store.ClientInput{LegalName: "Acme", DisplayName: "Acme"})
	if err != nil {
		t.Fatalf("write through OpenSessionStore failed: %v", err)
	}
	if c.ID == "" {
		t.Fatal("CreateClient returned an empty id")
	}
}
