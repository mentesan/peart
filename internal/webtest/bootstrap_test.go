// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"encoding/base32"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/httpapi"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/locales"
	"github.com/mentesan/peart/web"
)

// newBootstrapTestServer builds a real internal-surface server -- API and UI mounted together, the
// same way App does -- against a genuinely fresh, unseeded database. Unlike App, whose own
// seedDemo always creates a demo administrator before returning, this test needs a database no
// administrator has ever existed in: that is the one precondition <peart-admin-setup> (task 9.20)
// renders under at all.
func newBootstrapTestServer(t *testing.T) string {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "peart.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("webtest: open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("webtest: migrate database: %v", err)
	}
	st := store.New(db)

	checker, err := auth.NewCredentialChecker(fastTestPasswordParams)
	if err != nil {
		t.Fatalf("webtest: new credential checker: %v", err)
	}
	signer, err := httpapi.NewChallengeSigner()
	if err != nil {
		t.Fatalf("webtest: new challenge signer: %v", err)
	}
	master, err := crypto.GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("webtest: generate master identity: %v", err)
	}
	authSvc := httpapi.NewAuthService(
		st, master, checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts, fastTestPasswordParams, false,
	)

	apiRouter := httpapi.NewRouter()
	httpapi.RegisterAuthRoutes(apiRouter, authSvc, locales.FS)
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

	// SessionActor(authSvc), not App.New's own test-only sessionBridge: this server exercises the
	// real cookie-to-Actor middleware, the one piece cmd/peart serve.go itself relies on and that
	// sessionBridge's own doc comment says explicitly not to copy anywhere real.
	handler := httpapi.Chain(
		httpapi.Recover, httpapi.SecurityHeaders(false), httpapi.SessionActor(authSvc), httpapi.CSRF(false),
	)(top)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv.URL
}

// secretFromProvisioningURIText extracts the base32 "secret" query parameter a real authenticator
// app would decode from the page's own copy of the otpauth:// URI -- the same encoding
// auth.ProvisioningURI writes it in -- so this test can compute a real, valid code the same way a
// person typing it back from their phone would produce one, rather than reaching into the server
// process to read the secret directly.
func secretFromProvisioningURIText(t *testing.T, provisioningURI string) []byte {
	t.Helper()
	u, err := url.Parse(provisioningURI)
	if err != nil {
		t.Fatalf("parse provisioning uri %q: %v", provisioningURI, err)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(u.Query().Get("secret"))
	if err != nil {
		t.Fatalf("decode secret from provisioning uri %q: %v", provisioningURI, err)
	}
	return secret
}

// setInputValue is TestFindingEditorAcquireEditSaveTracksDirtyState's own established idiom
// (finding_test.go): a real "input" event, not chromedp.SendKeys, is what Lit's own @input binding
// on a controlled <input> actually reacts to.
func setInputValue(selector, value string) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf(`(() => {
		const el = document.querySelector(%q);
		el.value = %q;
		el.dispatchEvent(new Event("input", { bubbles: true }));
	})()`, selector, value), nil)
}

// TestAdminSetupFullFlowOverBrowser is task 9.20's own end-to-end proof: docs/ux-flows.md section
// 3's whole sequence -- credentials, a real QR code drawn onto a <canvas> (never an <img> or an
// inline style="", both of which this surface's CSP refuses), TOTP confirmation, one-time recovery
// codes, and a session already established by the time the panel loads -- driven the way an actual
// browser drives it, with Watcher proving none of it trips the real CSP header this server sends.
// The first HTTP round trip in this codebase's test suite to ever exercise POST /auth/bootstrap and
// POST /auth/bootstrap/confirm through a real browser, rather than only through net/http directly.
func TestAdminSetupFullFlowOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL := newBootstrapTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const email = "admin@example.com"
	const displayName = "Nova Administradora"
	const password = "correct horse battery staple"

	var provisioningURI string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible("peart-admin-setup", chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, email),
		setInputValue(`input[name="display_name"]`, displayName),
		setInputValue(`input[name="password"]`, password),
		// A real Click on the submit button, not chromedp.Submit: that action calls the native
		// HTMLFormElement.submit(), which the HTML spec requires to never fire a "submit" event at
		// all, so Lit's own @submit binding (PeartAdminSetup._submitCredentials) would never run.
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),

		// The totp step: a QR canvas and the same URI as copyable text.
		chromedp.WaitVisible("#setup-qr-canvas", chromedp.ByQuery),
		chromedp.Text(".peart-setup-secret", &provisioningURI, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (credentials step): %v", err)
	}
	if provisioningURI == "" {
		t.Fatal("no provisioning URI text found on the totp step")
	}

	secret := secretFromProvisioningURIText(t, provisioningURI)
	code := auth.GenerateTOTP(secret, time.Now())

	var recoveryCodeCount int
	if err := browserrun.Run(ctx,
		setInputValue(`input[name="code"]`, code),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),

		// The recovery step: codes shown once, a checkbox gating the continue button.
		chromedp.WaitVisible(".peart-setup-recovery-codes", chromedp.ByQuery),
		chromedp.Evaluate(
			`document.querySelectorAll(".peart-setup-recovery-codes li").length`, &recoveryCodeCount,
		),
		ClickWhenStill(`.peart-setup-card input[type="checkbox"]`),
		ClickWhenStill(".peart-setup-card button.peart-button--primary"),

		// docs/ux-flows.md section 3 step 6: redirected to the panel, already authenticated -- no
		// second login. Waiting on the sidebar (task REDESIGN-NAV put the navigation there, and the
		// panel builds it only once a session exists) is what proves the navigation actually
		// completed rather than racing the test's own assertions against a page still mid-unload.
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (totp and recovery steps): %v", err)
	}
	if recoveryCodeCount == 0 {
		t.Error("no recovery codes were rendered on the recovery step")
	}

	// The cookie the confirm step's response set is a real, usable session: fetch() from the page
	// itself, same-origin, carries it automatically.
	var sessionStatus int
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(
			`fetch("/api/v1/auth/session", { credentials: "same-origin" }).then((r) => r.status)`,
			&sessionStatus,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) },
		),
	); err != nil {
		t.Fatalf("chromedp.Run (session check): %v", err)
	}
	if sessionStatus != http.StatusOK {
		t.Errorf("GET /auth/session status = %d, want 200: the confirm step's cookie should already be a real session",
			sessionStatus)
	}

	watcher.Assert(t)
}
