package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/portal"
)

// shutdownTimeout bounds how long runServe waits for in-flight requests to finish after ctx is
// cancelled before forcing the listener closed. A file download (GET /evidence/{id} or
// GET /reports/{id}/download) is this surface's longest-running request; a few seconds is ample for
// any of them to flush a buffer already held in memory (ReadService's own download methods buffer
// the whole file before writing, so nothing here waits on further disk or network I/O).
const shutdownTimeout = 5 * time.Second

// serveConfig is cmdServe's parsed flags, named so runServe's signature stays readable with this
// many of them -- two filesystem paths and a security-relevant bool are exactly the kind of
// parameter list where positional args invite a mistake at the call site. The listen address is
// deliberately not here: see runServe's own doc comment for why it takes an already-bound
// net.Listener instead.
type serveConfig struct {
	dbPath                    string
	renditionRoot, reportRoot string
	secureTransport           bool
}

// cmdServe parses the serve subcommand's flags, binds the listen address, and starts the portal
// process: it opens both connections this process ever holds (portal.OpenDB read only,
// portal.OpenSessionStore read write, ADR 0007's one documented exception for the session and the
// audit trail), builds the full router from tasks 8.11 and 8.12, and serves until asked to stop.
//
// -rendition-root and -report-root name the same two directories internal/report.Queue writes to
// on the internal surface (NewQueue's own doc comment: "both under a root the portal process can
// eventually read from too") -- this is that read, now wired to an actual server. Neither flag
// names a directory this process ever writes to: every route this package registers is a read, per
// ADR 0007.
//
// It deliberately takes no flag naming a master key file and no flag naming the evidence root:
// this process never receives the encryption master key and never opens the evidence root
// (renditions only, never originals). There is nothing here to wire up wrong, because there is
// nowhere to put it.
func cmdServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (required)")
	addr := fs.String("addr", ":8081", "address to listen on")
	renditionRoot := fs.String("rendition-root", "./data/renditions",
		"directory holding evidence renditions, shared with the internal surface's report queue")
	reportRoot := fs.String("report-root", "./data/reports",
		"directory holding generated reports, shared with the internal surface's report queue")
	secureTransport := fs.Bool("secure-transport", true,
		"whether this process sits behind a TLS-terminating reverse proxy (controls the Strict-Transport-Security header)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dbPath == "" {
		fmt.Fprintln(os.Stderr, "serve: -db is required")
		return 2
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve: listen on %s: %v\n", *addr, err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := serveConfig{
		dbPath: *dbPath, renditionRoot: *renditionRoot, reportRoot: *reportRoot,
		secureTransport: *secureTransport,
	}
	return runServe(ctx, cfg, ln, os.Stdout, os.Stderr)
}

// runServe opens the portal's two database connections, builds the router and middleware chain,
// serves on ln until ctx is done, then shuts down gracefully and closes both connections on the
// way out.
//
// It takes an already-bound net.Listener rather than an address string so a caller -- cmdServe for
// a real deployment, a test for an ephemeral 127.0.0.1:0 port it can then make real requests
// against -- controls exactly when and how the socket is bound, and so that Shutdown, which this
// function may call before the spawned goroutine's Serve has reached its own accept loop, is never
// racing against net.Listen itself: the listener already exists the moment this function is
// called. Split from cmdServe, the same way cmd/peart's cmdFsck and runFsck are, so a test can pass
// an already-cancelled context and observe the open/close/error handling without waiting on a real
// OS signal.
func runServe(ctx context.Context, cfg serveConfig, ln net.Listener, out, errOut io.Writer) int {
	db, err := portal.OpenDB(cfg.dbPath)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "serve: %v\n", err)
		return 1
	}
	defer func() {
		if err := db.Close(); err != nil {
			_, _ = fmt.Fprintf(errOut, "serve: close read-only database: %v\n", err)
		}
	}()

	sessionStore, err := portal.OpenSessionStore(cfg.dbPath)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "serve: %v\n", err)
		return 1
	}
	defer func() {
		if err := sessionStore.Close(); err != nil {
			_, _ = fmt.Fprintf(errOut, "serve: close session store: %v\n", err)
		}
	}()

	checker, err := auth.NewCredentialChecker(auth.DefaultPasswordParams)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "serve: %v\n", err)
		return 1
	}
	signer, err := portal.NewChallengeSigner()
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "serve: %v\n", err)
		return 1
	}
	authSvc := portal.NewAuthService(sessionStore, checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts)
	readSvc := portal.NewReadService(db, sessionStore, cfg.renditionRoot, cfg.reportRoot)

	r := portal.NewRouter()
	portal.RegisterHealthRoute(r)
	portal.RegisterAuthRoutes(r, authSvc, readSvc)
	portal.RegisterReadRoutes(r, authSvc, readSvc)
	portal.RegisterDownloadRoutes(r, authSvc, readSvc)
	// AccessLog is passed to Build, not chained around the returned mux from the outside: see
	// Router.Build's own doc comment for why only middleware wired this way can read the
	// Authorization Build attaches to each request's context.
	mux, err := r.Build(portal.AccessLog)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "serve: %v\n", err)
		return 1
	}

	// importMapScriptHash is "" until task 8.14 builds web/portal/ and its own import map: see
	// portal.SecurityHeaders' own doc comment for why this is the correct value now, not a
	// placeholder to remember to fix. This process serves no page yet for the CSP to exempt a
	// script for.
	handler := portal.Chain(
		portal.Recover,
		portal.SecurityHeaders("", cfg.secureTransport),
		portal.CSRF,
	)(mux)

	server := &http.Server{Handler: handler}
	serveErr := make(chan error, 1)
	go func() {
		if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	_, _ = fmt.Fprintf(out, "peart-portal: listening on %s\n", ln.Addr())

	select {
	case err := <-serveErr:
		if err != nil {
			_, _ = fmt.Fprintf(errOut, "serve: %v\n", err)
			return 1
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_, _ = fmt.Fprintf(errOut, "serve: shutdown: %v\n", err)
			return 1
		}
	}
	return 0
}
