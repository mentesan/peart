package main

import (
	"bytes"
	"context"
	"os"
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

// writeMinimalConfig writes a config.yaml carrying only db_path, enough for config.Load (which,
// unlike config.Validate, does not require every field): resolveDBPath's own callers, migrate and
// seed, never call Validate, since neither cares whether render.token or TLS are configured.
func writeMinimalConfig(t *testing.T, dbPath string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := "db_path: " + dbPath + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestResolveDBPathPrefersExplicitDB(t *testing.T) {
	configPath := writeMinimalConfig(t, "/from/config.db")
	got, err := resolveDBPath("/from/flag.db", configPath)
	if err != nil {
		t.Fatalf("resolveDBPath: %v", err)
	}
	if got != "/from/flag.db" {
		t.Errorf("resolveDBPath = %q, want the explicit -db value even though -config was also given", got)
	}
}

func TestResolveDBPathFallsBackToConfig(t *testing.T) {
	configPath := writeMinimalConfig(t, "/from/config.db")
	got, err := resolveDBPath("", configPath)
	if err != nil {
		t.Fatalf("resolveDBPath: %v", err)
	}
	if got != "/from/config.db" {
		t.Errorf("resolveDBPath = %q, want db_path read from -config", got)
	}
}

func TestResolveDBPathRequiresOne(t *testing.T) {
	if _, err := resolveDBPath("", ""); err == nil {
		t.Error("resolveDBPath(\"\", \"\") = nil error, want one naming -db or -config")
	}
}

func TestResolveDBPathConfigMissingDBPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("master_key_path: /etc/peart/master.key\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if _, err := resolveDBPath("", path); err == nil {
		t.Error("resolveDBPath with a config carrying no db_path = nil error, want one")
	}
}

// TestCmdMigrateReadsDBPathFromConfig proves the fix for the real drift this test guards against:
// `make migrate` and `peart serve` must resolve the same database from the same config.yaml, never
// two independently-defaulted paths that can silently point at different files.
func TestCmdMigrateReadsDBPathFromConfig(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "peart.db")
	configPath := writeMinimalConfig(t, dbPath)

	if code := cmdMigrate([]string{"-config", configPath}); code != 0 {
		t.Fatalf("cmdMigrate: exit code %d", code)
	}

	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen database at the config's own db_path: %v", err)
	}
	defer func() { _ = db.Close() }()
	var count int
	if err := db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM user_account`).Scan(&count); err != nil {
		t.Fatalf("query user_account (proves the schema exists at db_path): %v", err)
	}
}
