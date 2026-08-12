package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/mentesan/peart/internal/config"
	"github.com/mentesan/peart/internal/store"
)

// cmdMigrate parses the migrate subcommand's flags and applies every migration in
// migrations.FS not yet recorded in schema_migration against the resolved database path. It is the
// CLI wiring store.Migrate itself has always had, exposed for the first time: `make migrate` has
// named this command since before it existed to run.
func cmdMigrate(args []string) int {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (overrides db_path read from -config)")
	configPath := fs.String("config", "", "path to config.yaml to read db_path from -- the same file `peart serve` reads")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	resolvedDBPath, err := resolveDBPath(*dbPath, *configPath)
	if err != nil {
		writef(os.Stderr, "migrate: %v\n", err)
		return 2
	}
	return runMigrate(resolvedDBPath, os.Stdout, os.Stderr)
}

// resolveDBPath is migrate's and seed's shared answer to "which database": an explicit -db always
// wins; otherwise -config is loaded and its own db_path is used. Without this, `make migrate` and
// `make seed` had their own independent default database path with no relationship to db_path in
// config.yaml -- the file `peart serve` itself actually reads -- and nothing caught the two drifting
// apart. Neither flag given is still an error, the same as before this existed.
func resolveDBPath(dbFlag, configFlag string) (string, error) {
	if dbFlag != "" {
		return dbFlag, nil
	}
	if configFlag == "" {
		return "", errors.New("-db or -config is required")
	}
	cfg, err := config.Load(configFlag)
	if err != nil {
		return "", err
	}
	if cfg.DBPath == "" {
		return "", fmt.Errorf("%s: db_path is required", configFlag)
	}
	return cfg.DBPath, nil
}

// runMigrate opens dbPath, creating it if it does not exist yet (store.Open is read-write, and
// SQLite happily creates a missing file), and applies every unapplied migration. Re-running it
// against an already-current database is a no-op, per store.Migrate's own contract, so this
// command is always safe to run again.
func runMigrate(dbPath string, out, errOut io.Writer) int {
	db, err := store.Open(dbPath)
	if err != nil {
		writef(errOut, "migrate: %v\n", err)
		return 1
	}
	defer func() {
		if err := db.Close(); err != nil {
			writef(errOut, "migrate: close database: %v\n", err)
		}
	}()

	if err := store.Migrate(context.Background(), db); err != nil {
		writef(errOut, "migrate: %v\n", err)
		return 1
	}
	writef(out, "migrate: %s is up to date\n", dbPath)
	return 0
}
