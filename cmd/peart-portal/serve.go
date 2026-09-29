// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/config"
	"github.com/mentesan/peart/internal/portal"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/locales"
	"github.com/mentesan/peart/web"
	webportal "github.com/mentesan/peart/web/portal"
)

// shutdownTimeout bounds how long runServe waits for in-flight requests to finish after ctx is
// cancelled before forcing the listener closed. A file download (GET /evidence/{id} or
// GET /reports/{id}/download) is this surface's longest-running request; a few seconds is ample for
// any of them to flush a buffer already held in memory (ReadService's own download methods buffer
// the whole file before writing, so nothing here waits on further disk or network I/O).
const shutdownTimeout = 5 * time.Second

// readHeaderTimeout bounds how long the server waits for a client to finish sending request
// headers (task SECURITY-MAKE-CHECK, gosec G112): net/http's own zero value is no timeout at all,
// which lets a client that sends headers one byte at a time hold a connection -- and the worker
// goroutine serving it -- open indefinitely, the classic Slowloris denial of service. 10s is ample
// for headers alone, the same value cmd/peart/serve.go's own constant uses.
const readHeaderTimeout = 10 * time.Second

// apiPrefix is api/openapi-portal.yaml's own servers.url. internal/portal's Router registers every
// pattern unprefixed (task 8.11-8.12), the same convention internal/httpapi uses for the internal
// surface's own /api/v1: the contract documents where a reverse proxy or, here, this process's own
// top-level mux mounts the API, and the router underneath never has to know its own prefix.
const apiPrefix = "/portal/api/v1"

// serveConfig is cmdServe's parsed flags, named so runServe's signature stays readable with this
// many of them -- two filesystem paths and a security-relevant bool are exactly the kind of
// parameter list where positional args invite a mistake at the call site. The listen address is
// deliberately not here: see runServe's own doc comment for why it takes an already-bound
// net.Listener instead.
type serveConfig struct {
	dbPath                    string
	renditionRoot, reportRoot string
	secureTransport           bool
	sessionTimeouts           auth.Timeouts
	// surface is this surface's own config block, carried whole rather than field by field: the
	// client-address resolver is built from two of its keys and reading them here keeps the
	// decision in one place (task A-TRUSTED-PROXY-CAN-NAME-THE-CLIENT).
	surface config.SurfaceConfig
}

// cmdServe parses the serve subcommand's one flag, loads and validates the configuration it names,
// binds the listen address, and starts the portal process: it opens both connections this process
// ever holds (portal.OpenDB read only, portal.OpenSessionStore read write, ADR 0007's one
// documented exception for the session and the audit trail), builds the full router from tasks
// 8.11-8.14, and serves until asked to stop.
//
// -config defaults to /etc/peart/config.yaml, the path deploy/systemd/peart-portal.service and
// compose.yaml both already assume; a local development checkout points it at ./config.yaml
// (make run-portal) instead. cfg.RenditionRoot and cfg.ReportRoot name the same two directories
// internal/report.Queue writes to on the internal surface (NewQueue's own doc comment: "both under
// a root the portal process can eventually read from too") -- this is that read. Neither this
// process reads cfg.MasterKeyPath nor cfg.EvidenceRoot at all: it never receives the encryption
// master key and never opens the evidence root (renditions only, never originals). There is
// nothing here to wire up wrong, because there is nowhere to put it.
func cmdServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "/etc/peart/config.yaml", "path to the configuration file")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve: %v\n", err)
		return 2
	}
	if err := cfg.ValidatePortal(); err != nil {
		fmt.Fprintf(os.Stderr, "serve: %v\n", err)
		return 2
	}
	sessionTimeouts, err := cfg.SessionTimeouts()
	if err != nil {
		// Unreachable once cfg.ValidatePortal has run, just above; still checked explicitly rather
		// than trusted, the same discipline this file's own render-timeout-adjacent checks establish.
		fmt.Fprintf(os.Stderr, "serve: %v\n", err)
		return 2
	}

	ln, err := net.Listen("tcp", cfg.Portal.ListenAddr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve: listen on %s: %v\n", cfg.Portal.ListenAddr, err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return runServe(ctx, serveConfig{
		dbPath: cfg.DBPath, renditionRoot: cfg.RenditionRoot, reportRoot: cfg.ReportRoot,
		secureTransport: cfg.TLS, sessionTimeouts: sessionTimeouts, surface: cfg.Portal,
	}, ln, os.Stdout, os.Stderr)
}

// importMapScriptHash computes the CSP script-src exemption for content's own bytes, the same
// SHA-256-of-the-literal-inline-script scheme internal/httpapi/middleware.go uses for the internal
// surface's own import map. Recomputed inline here, rather than imported from internal/httpapi:
// four lines of a standard hashing scheme is a smaller, more honest dependency than importing a
// whole unrelated surface's package into this binary's wiring for it.
func importMapScriptHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// runServe opens the portal's two database connections, builds the API and static-shell routers
// separately and combines them into one top-level mux under apiPrefix (mirroring how
// internal/webtest.App wires the internal surface's own API and UI routers together, ahead of a
// cmd/peart serve command that does not exist yet), wraps that in the middleware chain, serves on
// ln until ctx is done, then shuts down gracefully and closes both connections on the way out.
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
	if err := store.CheckMigrated(ctx, db); err != nil {
		_, _ = fmt.Fprintf(errOut, "serve: %v\n", err)
		return 1
	}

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
	authSvc := portal.NewAuthService(
		sessionStore, checker, auth.NewInMemoryAttemptTracker(), signer, cfg.sessionTimeouts, auth.DefaultPasswordParams,
		cfg.secureTransport,
	)
	readSvc := portal.NewReadService(db, sessionStore, cfg.renditionRoot, cfg.reportRoot)
	// The read-only db resolves scope, and sessionStore is the writable connection the portal
	// already holds, reached here only through PortalDeclarationStore's fixed set of methods
	// (ADR 0021, decision 6).
	declareSvc := portal.NewDeclareService(db, sessionStore)

	// AccessLog is passed to Build, not chained around the returned mux from the outside: see
	// Router.Build's own doc comment for why only middleware wired this way can read the
	// Authorization Build attaches to each request's context.
	apiRouter := portal.NewRouter()
	portal.RegisterHealthRoute(apiRouter)
	portal.RegisterAuthRoutes(apiRouter, authSvc, readSvc)
	portal.RegisterReadRoutes(apiRouter, authSvc, readSvc)
	portal.RegisterDownloadRoutes(apiRouter, authSvc, readSvc)
	portal.RegisterDeclarationRoutes(apiRouter, authSvc, declareSvc)
	apiMux, err := apiRouter.Build(portal.AccessLog)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "serve: build API router: %v\n", err)
		return 1
	}

	uiRouter := portal.NewRouter()
	portal.RegisterWebUIRoutes(uiRouter, webportal.FS, web.TokensCSS(), locales.FS)
	uiMux, err := uiRouter.Build(portal.AccessLog)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "serve: build UI router: %v\n", err)
		return 1
	}

	top := http.NewServeMux()
	top.Handle(apiPrefix+"/", http.StripPrefix(apiPrefix, apiMux))
	top.Handle("/", uiMux)

	// Outermost but one, so every consumer downstream -- the access log, the rate limiter, the six
	// auth handlers, the session row -- sees the same resolved address, and so that a panic inside
	// it is still caught. With nothing configured it resolves to the TCP peer, which is what all of
	// them read before this existed.
	clientIP := config.NewClientIPResolver(cfg.surface, func(peer, header string) {
		slog.Warn("portal: trusted proxy sent no usable client address; falling back to the peer",
			"peer", peer, "header", header,
			"note", "the peer is on trusted_proxies but sent no readable address in that header; "+
				"every request from it is being attributed to the peer itself")
	})

	handler := portal.Chain(
		portal.Recover,
		clientIP.Middleware,
		portal.SecurityHeaders(importMapScriptHash(webportal.ImportMapScriptContent), cfg.secureTransport),
		portal.CSRF(cfg.secureTransport),
	)(top)

	server := &http.Server{Handler: handler, ReadHeaderTimeout: readHeaderTimeout}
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
