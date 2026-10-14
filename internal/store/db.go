// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// Open returns a connection pool to the SQLite database at path, read-write, with the four
// pragmas docs/data-model.md section 2 requires applied to every connection the pool opens, not
// just the first. WAL, foreign_keys, busy_timeout and synchronous are all per-connection settings
// in SQLite; a connection that misses one silently behaves as if it were never asked for, and a
// missed foreign_keys is the dangerous one, because it also disables the purge cascades.
//
// The pool is left free to open more than one connection: WAL mode's whole benefit is concurrent
// readers alongside a single writer, and this project's escritor único (ADR 0004) is a property of
// how the application uses transactions, not of how many physical connections exist. SQLite's own
// write lock plus busy_timeout serialise the writes regardless of pool size.
//
// filepath.Dir(path) is created first if missing, the same os.MkdirAll(..., privateDirMode) every other
// on-disk writer in this codebase (evidence, rendition, generated report) already does before its
// own first write. config.example.yaml's db_path nests one level below the volume root a fresh
// install mounts (/var/lib/peart/db/peart.db under /var/lib/peart), and SQLite creates a missing
// database *file* on open but never a missing parent directory, so without this a first boot -- of
// either "peart serve" or "peart migrate", both real deployment paths, not just Docker -- fails
// before it ever gets the chance to write anything.
func Open(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), privateDirMode); err != nil {
		return nil, fmt.Errorf("store: create directory for %s: %w", path, err)
	}
	return open(path, false)
}

// OpenReadOnly returns a connection pool opened with mode=ro in the DSN, which peart-portal uses.
// This is enforced by SQLite's own URI mode handling, which overrides the read-write flags the
// driver otherwise always requests, not by filesystem permissions: WAL mode needs write access to
// the -wal and -shm companion files even for a reader, so a read-only file or directory would
// break the portal instead of protecting it. See docs/data-model.md section 2 and
// docs/security.md section 3.1, which asks for this to be proven with a test that attempts a
// write and expects failure, not trusted from this comment: see db_test.go.
func OpenReadOnly(path string) (*sql.DB, error) {
	return open(path, true)
}

func open(path string, readOnly bool) (*sql.DB, error) {
	dsn, err := dsn(path, readOnly)
	if err != nil {
		return nil, err
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}

	// sql.Open never dials; it only validates the DSN. Ping forces a real connection now, so a
	// bad path, a missing read-only file or a rejected pragma value fails here, at startup,
	// instead of on the first query some time later.
	if err := db.Ping(); err != nil {
		// The pool is already broken; a failure to close it is secondary but still reported,
		// joined rather than dropped, so it is visible if it ever happens instead of silently
		// leaking a file descriptor on top of the original failure.
		return nil, fmt.Errorf("store: open %s: %w", path, errors.Join(err, db.Close()))
	}

	return db, nil
}

// dsn builds a SQLite URI DSN for modernc.org/sqlite's documented shorthand query parameters
// (_journal_mode, _foreign_keys, _busy_timeout, _synchronous), which the driver applies to every
// new physical connection during its Open, and, when readOnly, the native SQLite "mode=ro" URI
// parameter, which overrides the read-write-create flags the driver always passes to
// sqlite3_open_v2 itself.
//
// The read-write DSN also sets "_txlock=immediate", so every transaction this pool begins issues
// BEGIN IMMEDIATE instead of SQLite's default BEGIN DEFERRED. A deferred transaction that reads
// before it writes -- which is most of this package's WithTx callers, Store.CreateFinding among
// them, since a scoped write almost always checks the row exists and belongs to the claimed scope
// first -- opens as a reader and only asks for the write lock on its first write statement. If
// another connection has taken that lock in the meantime, SQLite returns SQLITE_BUSY for that
// specific "upgrade" conflict without retrying it, unlike an ordinary busy wait on a fresh lock
// attempt: busy_timeout does not cover it. Two goroutines calling Store.CreateFinding against the
// same engagement at the same moment reproduced exactly this, caught by
// TestCreateFindingConcurrentSeqIsDistinct in finding_test.go. BEGIN IMMEDIATE asks for the write
// lock at the start of the transaction, before any read, so the same two callers simply serialise
// through it and busy_timeout's retry applies normally. This is left off the read-only DSN:
// mode=ro cannot take a write lock at all, and forcing immediate mode there would fail every
// transaction the portal ever opens, including plain reads.
//
// path is assumed to come from configuration, not from a request; see CLAUDE.md's invariant that
// no file path is derived from user data. It is rejected outright if it contains '?' or '#',
// which would otherwise be misread as the start of the query string or a URI fragment and produce
// a DSN that silently means something other than the path given.
func dsn(path string, readOnly bool) (string, error) {
	if strings.ContainsAny(path, "?#") {
		return "", fmt.Errorf("store: database path %q must not contain '?' or '#'", path)
	}

	v := url.Values{}
	v.Set("_journal_mode", "WAL")
	v.Set("_foreign_keys", "on")
	v.Set("_busy_timeout", "5000")
	v.Set("_synchronous", "NORMAL")
	if readOnly {
		v.Set("mode", "ro")
	} else {
		v.Set("_txlock", "immediate")
	}

	return "file:" + path + "?" + v.Encode(), nil
}
