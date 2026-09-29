// SPDX-License-Identifier: AGPL-3.0-only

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
// migrations.FS not yet recorded in schema_migration against the resolved database path, then
// imports the bundled execution plane (techniques and methodologies embedded in the binary) on top.
// It is the CLI wiring store.Migrate itself has always had, exposed for the first time: `make
// migrate` has named this command since before it existed to run.
func cmdMigrate(args []string) int {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (overrides db_path read from -config)")
	configPath := fs.String("config", "", "path to config.yaml to read db_path from -- the same file `peart serve` reads")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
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
// SQLite happily creates a missing file), applies every unapplied migration, then imports the
// bundled execution plane (store.ImportBundledExecutionPlane) on top. The two run in sequence here,
// as one operator step, because `peart serve` deliberately does not: it only checks
// store.CheckMigrated and refuses to start otherwise, never mutating the database at boot. migrate
// is the explicit step that brings a database in line with what its own binary carries, schema and
// embedded system content alike.
//
// ImportBundledExecutionPlane is idempotent and non-destructive, which is a stronger promise than
// "safe to run every time" and worth stating exactly, since the weaker wording that used to stand
// here was false: the methodology reimport deleted and reinserted every step, which failed against
// execution_coverage's own foreign key on any database that had coverage in it (task
// FIX-REIMPORT-NONDESTRUCTIVE). What holds now is that a system row is reconciled in place, keeping
// the identity other tables reference -- a methodology step keeps its own id, so the coverage and
// findings recorded against it stay valid -- and that a copy a user has since edited is skipped
// entirely, so re-running this after an upgrade never clobbers local changes. The one case it
// refuses, rather than resolving on its own, is bundled content that drops a step some engagement
// already has coverage for (store.ErrMethodologyStepInUse): what those coverage rows mean afterwards
// is a decision about content, not something an import should make silently. That cannot happen
// within a fixed bundled version, only across one that removes a step.
//
// Re-running the whole command against an already-current database is still a no-op on the schema
// half, per store.Migrate's own contract, so this command is always safe to run again.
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

	st := store.New(db)
	techResult, methResult, err := store.ImportBundledExecutionPlane(context.Background(), st)
	if err != nil {
		writef(errOut, "migrate: %v\n", err)
		return 1
	}
	writef(out, "migrate: execution plane imported (techniques inserted=%d updated=%d skipped=%d; "+
		"methodologies created=%d updated=%d skipped=%d)\n",
		techResult.Inserted, techResult.Updated, techResult.Skipped,
		methResult.Created, methResult.Updated, methResult.Skipped)
	return 0
}
