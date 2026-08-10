package main

import (
	"context"
	"flag"
	"io"
	"os"

	"github.com/mentesan/peart/internal/store"
)

// cmdMigrate parses the migrate subcommand's flags and applies every migration in
// migrations.FS not yet recorded in schema_migration against -db. It is the CLI wiring
// store.Migrate itself has always had, exposed for the first time: `make migrate` has named this
// command since before it existed to run.
func cmdMigrate(args []string) int {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dbPath == "" {
		writeln(os.Stderr, "migrate: -db is required")
		return 2
	}
	return runMigrate(*dbPath, os.Stdout, os.Stderr)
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
