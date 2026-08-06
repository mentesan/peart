package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/mentesan/peart/internal/portal"
)

// cmdServe parses the serve subcommand's flags and starts the portal process: it opens the one
// read-only database connection this process will ever hold (portal.OpenDB, ADR 0007) and keeps
// running until asked to stop.
//
// It deliberately takes no flag naming a master key file and no flag naming an evidence directory:
// this process never receives the encryption master key and never opens the evidence root, per
// this task's own instruction and ADR 0007's "não recebe a chave mestra... não tem acesso de
// leitura ao diretório de evidências originais." There is nothing here to wire up wrong, because
// there is nowhere to put it.
//
// It does not bind an HTTP listener yet: internal/portal has no router or handlers, only OpenDB --
// task 6.2 builds the session, task 6.3 the first reads. This task's own scope is the process and
// the connection, not the surface it will eventually serve.
func cmdServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dbPath == "" {
		fmt.Fprintln(os.Stderr, "serve: -db is required")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return runServe(ctx, *dbPath, os.Stdout, os.Stderr)
}

// runServe opens the portal's one read-only database connection and blocks until ctx is done,
// closing the connection on the way out. Split from cmdServe, the same way cmd/peart's cmdFsck and
// runFsck are, so a test can pass an already-cancelled context and observe the open/close/error
// handling without waiting on a real OS signal.
func runServe(ctx context.Context, dbPath string, out, errOut io.Writer) int {
	db, err := portal.OpenDB(dbPath)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "serve: %v\n", err)
		return 1
	}
	defer func() {
		if err := db.Close(); err != nil {
			_, _ = fmt.Fprintf(errOut, "serve: close database: %v\n", err)
		}
	}()

	_, _ = fmt.Fprintln(out, "peart-portal: connected, read only")
	<-ctx.Done()
	return 0
}
