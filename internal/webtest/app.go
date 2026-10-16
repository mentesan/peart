// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/mentesan/peart/catalogs"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/httpapi"
	"github.com/mentesan/peart/internal/report"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/locales"
	"github.com/mentesan/peart/web"
)

// fastTestPasswordParams is internal/auth/password_test.go's own fastTestParams, duplicated here
// (that one lives in a _test.go and is not importable): no test in this package or portaltest
// asserts on Argon2id's real cost, encoded format or timing, only that a real login round-trip
// works, so auth.DefaultPasswordParams' own memory-hard, production cost (task FAST-HASH-TESTS) was
// pure overhead paid by every one of them. A test that ever needs the real cost still reaches for
// auth.DefaultPasswordParams directly, the way internal/httpapi/users.go's own production handlers
// already do and always should.
var fastTestPasswordParams = auth.PasswordParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1, KeyLen: 32, SaltLen: 16}

// App is a real, fully wired PEART internal server -- a real temporary SQLite database, migrated and
// seeded with demonstration data, every currently implemented route family registered -- ready for a
// browser test to drive with chromedp. New boots one and registers its own teardown with t.Cleanup;
// nothing about App needs to be closed by its caller.
//
// The API and the UI are mounted the way CLAUDE.md's own layout table describes production doing it:
// the API under /api/v1, the static shell and its assets at the root, both served from the same
// origin. api/openapi.yaml's servers entry and web/js/api.js's own BASE_PATH both already assume
// this, so App is the first place in this codebase that assembles it for real, ahead of the
// cmd/peart serve command a later task still owes.
type App struct {
	Store  *store.Store
	Master *crypto.MasterIdentity
	Server *httptest.Server
	Demo   DemoData
	// EvidenceRoot is the directory the evidence routes were registered against, exposed because
	// store.CreateEvidence takes it as a parameter: a fixture that attaches evidence without going
	// through a real upload (SeedEvidence) has to write the ciphertext where the download route will
	// later look for it.
	EvidenceRoot string
	// DB is the raw connection New() built Store from. internal/store deliberately exposes no
	// accessor for it (store.go: "its connection pool is unexported and there is no accessor for
	// it, so a method defined outside this package has no way to reach the database directly"),
	// and this field does not weaken that for production code -- App only ever exists inside a
	// test binary. It exists for exactly one kind of gap: a fixture that needs state no exported
	// Store method can produce yet, the way framework and test_case rows currently do (there is no
	// production path to create either outside a catalogue import api/openapi.yaml declares but
	// internal/httpapi does not implement). Reach for Store first; DB is for when Store genuinely
	// has no method for what a test needs to set up.
	DB *sql.DB
}

// New boots an App: temporary database, migrated; a fresh master identity; every route family
// registered and reachable at BaseURL(), report generation included, against a fake render sidecar
// (fakeReportSidecar, report.go); demonstration data already seeded. It fails the test
// immediately (t.Fatalf) on any setup error, the same convention every other must* test helper in
// this codebase already uses -- a browser test's own body should never have to handle a setup
// failure that has nothing to do with what it is actually testing.
func New(t *testing.T) *App {
	t.Helper()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "peart.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("webtest: open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(ctx, db); err != nil {
		t.Fatalf("webtest: migrate database: %v", err)
	}
	st := store.New(db)

	master, err := crypto.GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("webtest: generate master identity: %v", err)
	}

	evidenceRoot := t.TempDir()
	renditionRoot := t.TempDir()
	reportRoot := t.TempDir()
	logoRoot := t.TempDir()
	avatarRoot := t.TempDir()
	installationRoot := t.TempDir()

	// AuthService is built the same way newLoginTestServer's own real-login harness builds one
	// (login_test.go), but here it exists only so RegisterAuthRoutes can wire GET /auth/session:
	// LoginAs bypasses POST /auth/login and POST /auth/totp entirely, straight to a session
	// sessionBridge below already resolves into an Actor. Without this, GET /auth/session 404s (the
	// route was never registered at all) rather than answering from the Actor sessionBridge already
	// put in context -- harmless for most tests, which never call it, but a hard bug for any page
	// mounting <peart-header-identity>: its own connectedCallback calls it immediately and, on
	// anything other than 200, redirects to /login.html before the rest of the page ever renders.
	// Found writing task 14.6's own header unification, when adding that element to more pages
	// turned a previously invisible gap into failing tests.
	checker, err := auth.NewCredentialChecker(fastTestPasswordParams)
	if err != nil {
		t.Fatalf("webtest: new credential checker: %v", err)
	}
	signer, err := httpapi.NewChallengeSigner()
	if err != nil {
		t.Fatalf("webtest: new challenge signer: %v", err)
	}
	authSvc := httpapi.NewAuthService(
		st, master, checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts, fastTestPasswordParams, false,
	)

	apiRouter := httpapi.NewRouter()
	httpapi.RegisterHealthRoute(apiRouter)
	httpapi.RegisterAuthRoutes(apiRouter, authSvc, locales.FS)
	httpapi.RegisterEngagementRoutes(apiRouter, st, evidenceRoot, renditionRoot, reportRoot)
	httpapi.RegisterFindingRoutes(apiRouter, st, evidenceRoot)
	httpapi.RegisterFindingTechniqueRoutes(apiRouter, st)
	httpapi.RegisterFindingLockRoutes(apiRouter, st)
	httpapi.RegisterPublishRoutes(apiRouter, st, master, evidenceRoot, renditionRoot, nil, "")
	httpapi.RegisterRetestRoutes(apiRouter, st)
	httpapi.RegisterCoverageRoutes(apiRouter, st)
	httpapi.RegisterFrameworkRoutes(apiRouter, st, catalogs.FS)
	// The execution plane's own four route families (HTTP-1..4): every one of those tasks proved
	// itself against internal/httpapi's own package-internal newTestMux, never against this App, so
	// task UI-1 -- the first browser test to actually reach one of these routes -- is what surfaces
	// their absence here. Registered the same way every other route family above already is.
	httpapi.RegisterTechniqueRoutes(apiRouter, st)
	httpapi.RegisterMethodologyRoutes(apiRouter, st)
	httpapi.RegisterExecutionCoverageRoutes(apiRouter, st)
	httpapi.RegisterFindingFromTechniqueRoutes(apiRouter, st)
	httpapi.RegisterEvidenceRoutes(apiRouter, st, master, evidenceRoot, renditionRoot, evidence.DefaultLimits)
	httpapi.RegisterUserRoutes(apiRouter, st, "", "")
	httpapi.RegisterPortalAccountRoutes(apiRouter, st, "")
	httpapi.RegisterUserAvatarRoutes(apiRouter, st, avatarRoot, evidence.DefaultLimits)
	httpapi.RegisterClientLogoRoutes(apiRouter, st, logoRoot, evidence.DefaultLimits)
	httpapi.RegisterInstallationSettingsRoutes(apiRouter, st, installationRoot, evidence.DefaultLimits)
	httpapi.RegisterLibraryRoutes(apiRouter, st)
	// The render sidecar is faked (fakeReportSidecar, report.go): no browser test needs a real
	// WeasyPrint process, only something that answers /healthz and /render the same shape. Close is
	// deferred, not called here -- a real browser test submits a report and polls it over real wall
	// clock time, so the queue must outlive this function, unlike internal/httpapi/reports_test.go's
	// own per-test queues, which call Close() deliberately, synchronously, the moment a test wants
	// its one submitted job to have finished.
	reportQueue := report.NewQueue(st, fakeReportSidecar(t), renditionRoot, reportRoot, installationRoot, 2, 8)
	t.Cleanup(reportQueue.Close)
	httpapi.RegisterReportRoutes(apiRouter, st, reportQueue, reportRoot, nil, "")
	httpapi.RegisterGeneratedReportSignatureRoutes(apiRouter, st, reportRoot)
	httpapi.RegisterComplianceRoutes(apiRouter, st)
	httpapi.RegisterPortfolioRoutes(apiRouter, st)
	httpapi.RegisterFindingAttributionRoutes(apiRouter, st)
	httpapi.RegisterReportProfileRoutes(apiRouter, st)
	apiMux, err := apiRouter.Build()
	if err != nil {
		t.Fatalf("webtest: build API router: %v", err)
	}

	uiRouter := httpapi.NewRouter()
	httpapi.RegisterWebUIRoutes(uiRouter, web.FS, locales.FS)
	uiMux, err := uiRouter.Build()
	if err != nil {
		t.Fatalf("webtest: build UI router: %v", err)
	}

	top := http.NewServeMux()
	top.Handle("/api/v1/", http.StripPrefix("/api/v1", apiMux))
	top.Handle("/", uiMux)

	// secureTransport is false: httptest.NewServer is plain HTTP, and HSTS on a connection that will
	// never be TLS-capable is the exact misconfiguration SecurityHeaders' own doc comment warns
	// against (internal/httpapi/webui_test.go already establishes this same convention).
	handler := httpapi.Chain(httpapi.Recover, httpapi.SecurityHeaders(false), sessionBridge(st), httpapi.CSRF(false))(top)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	demo, err := seedDemo(ctx, st)
	if err != nil {
		t.Fatalf("webtest: seed demo data: %v", err)
	}

	return &App{Store: st, Master: master, Server: srv, Demo: demo, DB: db, EvidenceRoot: evidenceRoot}
}

// BaseURL returns the origin a test navigates chromedp to, and the origin LoginAs installs a cookie
// for.
func (a *App) BaseURL() string {
	return a.Server.URL
}
