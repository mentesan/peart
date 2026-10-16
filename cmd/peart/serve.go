// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mentesan/peart/catalogs"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/config"
	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/httpapi"
	"github.com/mentesan/peart/internal/report"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webhook"
	"github.com/mentesan/peart/locales"
	"github.com/mentesan/peart/web"
)

// shutdownTimeout bounds how long runServe waits for in-flight requests to finish after ctx is
// cancelled before forcing the listener closed, the same value and reasoning
// cmd/peart-portal/serve.go's own constant already documents: a file download is this surface's
// longest-running ordinary request, and a few seconds is ample for one already held in memory to
// flush.
const shutdownTimeout = 5 * time.Second

// readHeaderTimeout bounds how long the server waits for a client to finish sending request
// headers (task SECURITY-MAKE-CHECK, gosec G112): net/http's own zero value is no timeout at all,
// which lets a client that sends headers one byte at a time hold a connection -- and the worker
// goroutine serving it -- open indefinitely, the classic Slowloris denial of service. 10s is ample
// for headers alone, a small fraction of a body upload's own budget elsewhere in this file.
const readHeaderTimeout = 10 * time.Second

// reportQueueWorkers and reportQueueDepth bound the internal surface's own report.Queue: how many
// renders may run at once, and how many accepted-but-not-yet-started jobs may wait behind them.
// docs/security.md section 11 names report generation by name as "a operação mais custosa do
// sistema e um alvo natural de exaustão de recursos" -- these two numbers are that bound, not
// something a config file needs to expose yet: neither is security sensitive the way a secret or a
// TLS posture is, and a fixed, conservative default is enough until real load says otherwise.
const (
	reportQueueWorkers = 2
	reportQueueDepth   = 16
)

// cmdServe parses the serve subcommand's one flag, loads and validates the configuration it names,
// binds the listen address, and starts the internal surface process: it opens the database, ensures
// the installation's master identity exists (crypto.EnsureMasterIdentity, generating one on first
// boot), wires the authentication routes task 9.9 built, every route family Fase 5 built, and the
// report generation queue, then serves until asked to stop.
//
// -config defaults to /etc/peart/config.yaml, the path deploy/systemd/peart.service and
// compose.yaml both already assume; a local development checkout points it at ./config.yaml
// (make run) instead.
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

	cfg, err := loadServeConfig(*configPath)
	if err != nil {
		writef(os.Stderr, "serve: %v\n", err)
		return 2
	}

	ln, err := net.Listen("tcp", cfg.Internal.ListenAddr)
	if err != nil {
		writef(os.Stderr, "serve: listen on %s: %v\n", cfg.Internal.ListenAddr, err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return runServe(ctx, cfg, ln, os.Stdout, os.Stderr)
}

// loadServeConfig loads and validates configPath, applying the one environment-variable override
// this command honors: PEART_RENDER_TOKEN, if set, replaces render.token from the file. This is
// the one secret this process and the render sidecar (render/app.py's own PEART_RENDER_TOKEN) must
// agree on byte for byte, and compose.yaml already injects it into both from the same .env entry
// via environment-variable substitution -- config.yaml has no equivalent substitution syntax of
// its own, so this is what lets that one shared value stay in one place for a compose deployment
// instead of needing to be copied into config.yaml by hand and kept in sync forever after. A
// deployment with no environment variable set for this, like the systemd path, is unaffected:
// render.token in config.yaml is still what runs. The override is applied before Validate, so a
// config file still shipping the CHANGE_ME placeholder is accepted when the environment supplies
// the real value, and still refused when it does not.
func loadServeConfig(configPath string) (config.Config, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return config.Config{}, err
	}
	if token := os.Getenv("PEART_RENDER_TOKEN"); token != "" {
		cfg.Render.Token = token
	}
	// The webhook's HMAC key, read the same way and for a sharper reason: config.yaml is the file
	// both surfaces open, and the installation gives it the portal's group so the portal can read
	// it at all. A secret left there is a secret handed to the internet-facing process, which has
	// no use for it. The environment file the systemd unit names is read by PID 1 before it drops
	// to User=, so the portal never sees it. Empty leaves the file's own value alone, so an
	// installation that keeps everything in config.yaml keeps working; and this, like the token
	// above, runs before Validate, so a file with the placeholder is accepted when the environment
	// supplies the real value and still refused when it does not.
	if secret := os.Getenv("PEART_WEBHOOK_SECRET"); secret != "" {
		cfg.Webhook.Secret = secret
	}
	if err := cfg.Validate(); err != nil {
		return config.Config{}, err
	}
	return cfg, nil
}

// runServe opens the database and the installation's master identity, builds the API and static
// shell routers separately and combines them into one top-level mux (mirroring
// cmd/peart-portal/serve.go's own runServe), wraps that in the middleware chain, serves on ln until
// ctx is done, then shuts down gracefully and closes what it opened on the way out.
//
// Split from cmdServe, the same way cmd/peart-portal's own runServe is, so a test can pass an
// already-cancelled context and observe the open/close/error handling without waiting on a real OS
// signal.
func runServe(ctx context.Context, cfg config.Config, ln net.Listener, out, errOut io.Writer) int {
	if err := checkEvidenceRoot(cfg.EvidenceRoot); err != nil {
		writef(errOut, "serve: %v\n", err)
		return 1
	}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		writef(errOut, "serve: %v\n", err)
		return 1
	}
	defer func() {
		if err := db.Close(); err != nil {
			writef(errOut, "serve: close database: %v\n", err)
		}
	}()
	if err := store.CheckMigrated(ctx, db); err != nil {
		writef(errOut, "serve: %v\n", err)
		return 1
	}
	st := store.New(db)

	master, _, err := crypto.EnsureMasterIdentity(cfg.MasterKeyPath)
	if err != nil {
		writef(errOut, "serve: %v\n", err)
		return 1
	}

	checker, err := auth.NewCredentialChecker(auth.DefaultPasswordParams)
	if err != nil {
		writef(errOut, "serve: %v\n", err)
		return 1
	}
	signer, err := httpapi.NewChallengeSigner()
	if err != nil {
		writef(errOut, "serve: %v\n", err)
		return 1
	}
	sessionTimeouts, err := cfg.SessionTimeouts()
	if err != nil {
		// Unreachable once cfg.Validate has run, which cmdServe always calls first; still checked
		// explicitly rather than trusted, the same discipline cfg.Render.Timeout's own two call
		// sites (Validate, then this function) already establish below.
		writef(errOut, "serve: %v\n", err)
		return 1
	}
	notifySeverities, err := cfg.NotifySeverities()
	if err != nil {
		// Unreachable once cfg.Validate has run, which cmdServe always calls first; same
		// discipline as sessionTimeouts just above.
		writef(errOut, "serve: %v\n", err)
		return 1
	}
	dispatcher, err := newWebhookDispatcher(cfg)
	if err != nil {
		// Unreachable once cfg.Validate has run, which cmdServe always calls first: validateWebhook
		// already confirms webhook.url, if set, parses to a well-formed absolute URL with a secret
		// and a valid timeout -- the same three checks NewHTTPDispatcher makes again here. Checked
		// explicitly anyway, the same discipline sessionTimeouts and notifySeverities just above
		// already apply to every other Validate-guaranteed field in this function.
		writef(errOut, "serve: %v\n", err)
		return 1
	}
	authSvc := httpapi.NewAuthService(
		st, master, checker, auth.NewInMemoryAttemptTracker(), signer, sessionTimeouts, auth.DefaultPasswordParams, cfg.TLS,
	)

	renderTimeout, err := time.ParseDuration(cfg.Render.Timeout)
	if err != nil {
		// Unreachable once cfg.Validate has run, which cmdServe always calls first; still checked
		// explicitly rather than trusted, the same discipline store.InternalCredential's own doc
		// comment gives for TOTPEnabled and a schema CHECK.
		writef(errOut, "serve: render.timeout: %v\n", err)
		return 1
	}
	renderClient, err := report.NewClient(
		cfg.Render.BaseURL, cfg.Render.Token, cfg.Render.WorkRoot, renderTimeout, domain.NewIDGenerator(),
	)
	if err != nil {
		writef(errOut, "serve: %v\n", err)
		return 1
	}
	// Best effort, not fatal: report generation is one feature among many this surface serves, and
	// refusing every route -- findings, coverage, evidence, auth -- because the render sidecar
	// happens to still be starting would be a worse availability tradeoff than a report submission
	// failing cleanly until this succeeds. Client.Render itself refuses to run before this has
	// succeeded at least once (NewClient's own doc comment).
	if err := renderClient.CheckVersion(ctx); err != nil {
		slog.WarnContext(ctx, "render sidecar version check failed at startup, report generation will fail until it succeeds",
			"error", err)
	}
	// Before the queue exists, so nothing submitted afterwards can be caught by it: the queue is in
	// memory, so every report the database still calls pending belongs to a run that died with the
	// previous process. Best effort and not fatal, for the same reason the version check above is --
	// a database that will not answer this has bigger problems than a stale report row, and refusing
	// to serve every other route over it is the worse trade.
	if moved, err := report.FailInterruptedReports(ctx, st); err != nil {
		slog.WarnContext(ctx, "could not reconcile reports interrupted by a previous run", "error", err)
	} else if moved > 0 {
		slog.InfoContext(ctx, "reports interrupted by a previous run marked failed", "count", moved)
	}

	reportQueue := report.NewQueue(
		st, renderClient, cfg.RenditionRoot, cfg.ReportRoot, cfg.InstallationRoot, reportQueueWorkers, reportQueueDepth,
	)
	defer reportQueue.Close()

	apiRouter := httpapi.NewRouter()
	registerAPIRoutes(apiRouter, serveDeps{
		st: st, authSvc: authSvc, master: master, reportQueue: reportQueue,
		evidenceRoot: cfg.EvidenceRoot, renditionRoot: cfg.RenditionRoot, reportRoot: cfg.ReportRoot,
		avatarRoot: cfg.AvatarRoot, logoRoot: cfg.LogoRoot, installationRoot: cfg.InstallationRoot,
		internalPublicURL: cfg.Internal.PublicURL, portalPublicURL: cfg.Portal.PublicURL,
		notifySeverities: notifySeverities, dispatcher: dispatcher,
	})
	apiMux, err := apiRouter.Build()
	if err != nil {
		writef(errOut, "serve: build API router: %v\n", err)
		return 1
	}

	uiRouter := httpapi.NewRouter()
	httpapi.RegisterWebUIRoutes(uiRouter, web.FS, locales.FS)
	uiMux, err := uiRouter.Build()
	if err != nil {
		writef(errOut, "serve: build UI router: %v\n", err)
		return 1
	}

	top := http.NewServeMux()
	top.Handle("/api/v1/", http.StripPrefix("/api/v1", apiMux))
	top.Handle("/", uiMux)

	// Before AccessLog on purpose: remote_ip is one of the things this task exists to correct, so
	// the log has to read the resolved address rather than the connector's.
	clientIP := config.NewClientIPResolver(cfg.Internal, func(peer, header string) {
		slog.Warn("trusted proxy sent no usable client address; falling back to the peer",
			"peer", peer, "header", header,
			"note", "the peer is on trusted_proxies but sent no readable address in that header; "+
				"every request from it is being attributed to the peer itself")
	})

	handler := httpapi.Chain(
		httpapi.Recover,
		clientIP.Middleware,
		httpapi.AccessLog,
		httpapi.SecurityHeaders(cfg.TLS),
		httpapi.SessionActor(authSvc),
		httpapi.CSRF(cfg.TLS),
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

	writef(out, "peart: listening on %s\n", ln.Addr())

	select {
	case err := <-serveErr:
		if err != nil {
			writef(errOut, "serve: %v\n", err)
			return 1
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			writef(errOut, "serve: shutdown: %v\n", err)
			return 1
		}
	}
	return 0
}

// serveDeps groups every value registerAPIRoutes closes over: runServe's own long buildup (the
// store, the master identity, the auth service, config-derived file roots, the report queue) as one
// value instead of a dozen positional arguments a future route family would inevitably reshuffle.
type serveDeps struct {
	st               *store.Store
	authSvc          *httpapi.AuthService
	master           *crypto.MasterIdentity
	reportQueue      *report.Queue
	evidenceRoot     string
	renditionRoot    string
	reportRoot       string
	avatarRoot       string
	logoRoot         string
	installationRoot string
	// notifySeverities (task NOTIFICATIONS-1) is cfg.NotifySeverities(), resolved once here the
	// same way sessionTimeouts is: RegisterPublishRoutes' own doc comment covers why it is
	// threaded through rather than read from Config directly inside store.Publish.
	notifySeverities []domain.Severity
	// internalPublicURL and portalPublicURL (task PUBLIC-URL) are cfg.Internal.PublicURL and
	// cfg.Portal.PublicURL: RegisterUserRoutes' own doc comment covers why it needs both.
	internalPublicURL string
	portalPublicURL   string
	// dispatcher (task NOTIFICATIONS-3) is newWebhookDispatcher(cfg)'s own result: a real
	// *webhook.HTTPDispatcher when webhook.url is configured, webhook.Noop{} otherwise -- never nil,
	// so RegisterPublishRoutes and RegisterReportRoutes never need to special-case an unconfigured
	// webhook themselves.
	dispatcher webhook.Dispatcher
}

// newWebhookDispatcher builds cfg.Webhook (task NOTIFICATIONS-3) into the Dispatcher
// RegisterPublishRoutes and RegisterReportRoutes both take: webhook.Noop{} when webhook.url is
// empty -- the documented "off" (config.WebhookConfig's own doc comment) -- or a real
// *webhook.HTTPDispatcher, signing with cfg.Webhook.Secret and bounding every dispatch to
// cfg.WebhookTimeout(), when it is set. The error path is unreachable once cfg.Validate has run
// (validateWebhook already confirms exactly these three inputs), checked anyway rather than
// trusted, the same discipline this file already gives every other Validate-guaranteed field.
func newWebhookDispatcher(cfg config.Config) (webhook.Dispatcher, error) {
	if cfg.Webhook.URL == "" {
		return webhook.Noop{}, nil
	}
	timeout, err := cfg.WebhookTimeout()
	if err != nil {
		return nil, err
	}
	return webhook.NewHTTPDispatcher(cfg.Webhook.URL, cfg.Webhook.Secret, timeout)
}

// registerAPIRoutes registers every API route family this surface serves onto apiRouter -- the
// production mirror of httpapi.AllRoutePatterns, which exists to enumerate that same list for
// cmd/peart's spec-diff subcommand, never a working server. The two used to drift: task SERVE-WIRING
// found four route families (technique, methodology, execution-coverage, finding-from-technique)
// present in AllRoutePatterns and in internal/httpapi's own test router, but never registered here,
// so `peart serve` 404ed on all four in production while every test -- none of which ever exercised
// this function, because it did not exist yet -- passed. TestRegisterAPIRoutesCoversAllRoutePatterns
// (serve_test.go) is what closes that gap: it builds a router through this function and asserts every
// pattern AllRoutePatterns lists is present, so a family added to one list and not the other fails a
// test instead of shipping a silent 404.
//
// Each Register* call below only ever captures deps' own fields inside a handler closure -- never
// dereferences one during registration itself -- so this is safe to call with a zero-valued
// serveDeps, the same way AllRoutePatterns calls every Register* with a nil or zero-valued dependency
// of its own; the coverage test does exactly that.
func registerAPIRoutes(apiRouter *httpapi.Router, deps serveDeps) {
	httpapi.RegisterHealthRoute(apiRouter)
	httpapi.RegisterPortfolioRoutes(apiRouter, deps.st)
	httpapi.RegisterAuthRoutes(apiRouter, deps.authSvc, locales.FS)
	httpapi.RegisterEngagementRoutes(apiRouter, deps.st, deps.evidenceRoot, deps.renditionRoot, deps.reportRoot)
	httpapi.RegisterFindingRoutes(apiRouter, deps.st, deps.evidenceRoot)
	httpapi.RegisterFindingTechniqueRoutes(apiRouter, deps.st)
	httpapi.RegisterFindingLockRoutes(apiRouter, deps.st)
	httpapi.RegisterPublishRoutes(
		apiRouter, deps.st, deps.master, deps.evidenceRoot, deps.renditionRoot,
		deps.dispatcher, deps.portalPublicURL, deps.notifySeverities...,
	)
	httpapi.RegisterRetestRoutes(apiRouter, deps.st)
	httpapi.RegisterCoverageRoutes(apiRouter, deps.st)
	httpapi.RegisterFrameworkRoutes(apiRouter, deps.st, catalogs.FS)
	httpapi.RegisterTechniqueRoutes(apiRouter, deps.st)
	httpapi.RegisterMethodologyRoutes(apiRouter, deps.st)
	httpapi.RegisterExecutionCoverageRoutes(apiRouter, deps.st)
	httpapi.RegisterFindingFromTechniqueRoutes(apiRouter, deps.st)
	httpapi.RegisterEvidenceRoutes(
		apiRouter, deps.st, deps.master, deps.evidenceRoot, deps.renditionRoot, evidence.DefaultLimits,
	)
	httpapi.RegisterUserRoutes(apiRouter, deps.st, deps.internalPublicURL, deps.portalPublicURL)
	httpapi.RegisterPortalAccountRoutes(apiRouter, deps.st, deps.portalPublicURL)
	httpapi.RegisterUserAvatarRoutes(apiRouter, deps.st, deps.avatarRoot, evidence.DefaultLimits)
	httpapi.RegisterClientLogoRoutes(apiRouter, deps.st, deps.logoRoot, evidence.DefaultLimits)
	httpapi.RegisterInstallationSettingsRoutes(apiRouter, deps.st, deps.installationRoot, evidence.DefaultLimits)
	httpapi.RegisterEngagementImageRoutes(apiRouter, deps.st, deps.installationRoot, evidence.DefaultLimits)
	httpapi.RegisterReportRoutes(
		apiRouter, deps.st, deps.reportQueue, deps.reportRoot, deps.dispatcher, deps.portalPublicURL,
	)
	httpapi.RegisterGeneratedReportSignatureRoutes(apiRouter, deps.st, deps.reportRoot)
	httpapi.RegisterComplianceRoutes(apiRouter, deps.st)
	httpapi.RegisterReportProfileRoutes(apiRouter, deps.st)
	httpapi.RegisterLibraryRoutes(apiRouter, deps.st)
	httpapi.RegisterAttackChainRoutes(apiRouter, deps.st)
	httpapi.RegisterAuditRoutes(apiRouter, deps.st)
	httpapi.RegisterFindingAttributionRoutes(apiRouter, deps.st)
}
