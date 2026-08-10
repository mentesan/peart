package main

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/mentesan/peart/internal/store"
)

func TestRunMigrateAppliesEveryMigrationToAFreshDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "peart.db")

	var out, errOut bytes.Buffer
	code := runMigrate(dbPath, &out, &errOut)
	if code != 0 {
		t.Fatalf("runMigrate: exit code %d, stderr: %s", code, errOut.String())
	}
	if out.Len() == 0 {
		t.Error("runMigrate printed no summary")
	}

	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen database: %v", err)
	}
	defer func() { _ = db.Close() }()
	var count int
	if err := db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM user_account`).Scan(&count); err != nil {
		t.Fatalf("query user_account (proves the schema exists): %v", err)
	}
}

func TestRunMigrateIsANoOpOnAnAlreadyCurrentDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "peart.db")

	if code := runMigrate(dbPath, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("first runMigrate: exit code %d", code)
	}
	var out, errOut bytes.Buffer
	if code := runMigrate(dbPath, &out, &errOut); code != 0 {
		t.Fatalf("second runMigrate: exit code %d, stderr: %s", code, errOut.String())
	}
}

func TestRunMigrateFailsOnAnUnopenableDatabase(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runMigrate(t.TempDir(), &out, &errOut) // a directory can never open as a database file.
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if errOut.Len() == 0 {
		t.Error("stderr is empty, want the open failure reported")
	}
}

func TestCmdMigrateRequiresDB(t *testing.T) {
	if code := cmdMigrate(nil); code != 2 {
		t.Fatalf("cmdMigrate(nil): exit code %d, want 2", code)
	}
}
