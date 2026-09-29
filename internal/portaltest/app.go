// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/portal"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/locales"
	"github.com/mentesan/peart/web"
	webportal "github.com/mentesan/peart/web/portal"
)

// apiPrefix mirrors cmd/peart-portal/serve.go's own constant: api/openapi-portal.yaml's
// servers.url, where this harness's top-level mux mounts the API router.
const apiPrefix = "/portal/api/v1"

// fastTestPasswordParams is internal/auth/password_test.go's own fastTestParams, duplicated here
// (that one lives in a _test.go and is not importable): no test in this package or webtest asserts
// on Argon2id's real cost, encoded format or timing, only that a real login round-trip works, so
// auth.DefaultPasswordParams' own memory-hard, production cost (task FAST-HASH-TESTS) was pure
// overhead paid by every one of them. A test that ever needs the real cost still reaches for
// auth.DefaultPasswordParams directly, the way internal/httpapi/users.go's own production handlers
// already do and always should.
var fastTestPasswordParams = auth.PasswordParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1, KeyLen: 32, SaltLen: 16}

// App is a real, fully wired portal server -- a real temporary SQLite database, migrated and
// seeded with two demonstration client tenants, every route from tasks 8.11-8.14 registered --
// ready for a browser test to drive with chromedp. New boots one and registers its own teardown
// with t.Cleanup; nothing about App needs to be closed by its caller.
type App struct {
	Server *httptest.Server
	Demo   DemoData
	// Store is the read-write internal/store handle this harness seeded through, exposed for a
	// test that needs one more piece of state beyond what DemoData already carries (editing a
	// published finding without republishing, to produce has_pending_changes -- under_revision on
	// the portal's own PortalFindingSummary).
	Store *store.Store
	// DB is the raw, writable connection Store wraps. Exists for the same reason
	// internal/webtest.App exposes one: a fixture that needs state no exported Store method can
	// produce yet -- an evidence_rendition or a released generated_report row, neither of which
	// any production code creates through internal/store today (internal/portal's own
	// isolation_test.go carries the identical note). Reach for Store first.
	DB *sql.DB
	// RenditionRoot is the directory the seeded rendition files were written to, exposed for the
	// same reason DB is: a fixture that needs more evidence than the seed carries has to put real
	// bytes where the download route will look for them, and no exported method does that.
	RenditionRoot string
}

func importMapScriptHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// New boots an App: temporary database, migrated; the full router registered and reachable at
// BaseURL(); two demonstration tenants already seeded. It fails the test immediately (t.Fatalf) on
// any setup error, the same convention internal/webtest.New already uses.
func New(t *testing.T) *App {
	t.Helper()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "peart.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("portaltest: open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(ctx, db); err != nil {
		t.Fatalf("portaltest: migrate database: %v", err)
	}
	st := store.New(db)

	renditionRoot, reportRoot := t.TempDir(), t.TempDir()

	checker, err := auth.NewCredentialChecker(fastTestPasswordParams)
	if err != nil {
		t.Fatalf("portaltest: new credential checker: %v", err)
	}
	signer, err := portal.NewChallengeSigner()
	if err != nil {
		t.Fatalf("portaltest: new challenge signer: %v", err)
	}
	authSvc := portal.NewAuthService(
		st, checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts, fastTestPasswordParams, false,
	)
	readSvc := portal.NewReadService(db, st, renditionRoot, reportRoot)

	apiRouter := portal.NewRouter()
	portal.RegisterHealthRoute(apiRouter)
	portal.RegisterAuthRoutes(apiRouter, authSvc, readSvc)
	portal.RegisterReadRoutes(apiRouter, authSvc, readSvc)
	portal.RegisterDownloadRoutes(apiRouter, authSvc, readSvc)
	portal.RegisterDeclarationRoutes(apiRouter, authSvc, portal.NewDeclareService(db, st))
	apiMux, err := apiRouter.Build(portal.AccessLog)
	if err != nil {
		t.Fatalf("portaltest: build API router: %v", err)
	}

	uiRouter := portal.NewRouter()
	portal.RegisterWebUIRoutes(uiRouter, webportal.FS, web.TokensCSS(), locales.FS)
	uiMux, err := uiRouter.Build(portal.AccessLog)
	if err != nil {
		t.Fatalf("portaltest: build UI router: %v", err)
	}

	top := http.NewServeMux()
	top.Handle(apiPrefix+"/", http.StripPrefix(apiPrefix, apiMux))
	top.Handle("/", uiMux)

	// secureTransport is false: httptest.NewServer is plain HTTP, and HSTS on a connection that
	// will never be TLS-capable is the exact misconfiguration SecurityHeaders' own doc comment
	// warns against (internal/httpapi/webui_test.go already establishes this same convention for
	// the internal surface).
	handler := portal.Chain(
		portal.Recover,
		portal.SecurityHeaders(importMapScriptHash(webportal.ImportMapScriptContent), false),
		portal.CSRF(false),
	)(top)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	demo, err := seedDemo(ctx, st, db, renditionRoot, reportRoot)
	if err != nil {
		t.Fatalf("portaltest: seed demo data: %v", err)
	}

	return &App{Server: srv, Demo: demo, Store: st, DB: db, RenditionRoot: renditionRoot}
}

// BaseURL returns the origin a test navigates chromedp to, and the origin LoginAs installs a
// cookie for.
func (a *App) BaseURL() string {
	return a.Server.URL
}
