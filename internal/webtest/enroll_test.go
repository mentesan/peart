// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/httpapi"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/locales"
	"github.com/mentesan/peart/web"
)

// newEnrollTestServer is newBootstrapTestServer's own sibling, returning the *store.Store itself
// rather than a fixed seeded account: task 9.22's own single screen redeems three different token
// shapes (invite, lost-TOTP reset, password reset), so each test seeds exactly the shape it needs.
func newEnrollTestServer(t *testing.T) (baseURL string, st *store.Store) {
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
	st = store.New(db)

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

	handler := httpapi.Chain(
		httpapi.Recover, httpapi.SecurityHeaders(false), httpapi.SessionActor(authSvc), httpapi.CSRF(false),
	)(top)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv.URL, st
}

// mustSeedInactiveAccount creates a fresh invite -- CreateInternalAccount's own inactive, no-TOTP
// starting state -- and returns the raw token an invited person would find in the link they were
// sent, never the hash the database actually stores.
func mustSeedInactiveAccount(t *testing.T, st *store.Store, email, displayName string) (rawToken string) {
	t.Helper()
	rawToken, err := auth.GenerateEnrollmentToken()
	if err != nil {
		t.Fatalf("webtest: generate enrollment token: %v", err)
	}
	_, err = st.CreateInternalAccount(
		context.Background(), store.CLIActor(), email, displayName, domain.UserRolePentester,
		"placeholder-hash", auth.HashEnrollmentToken(rawToken), time.Now().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("webtest: create internal account: %v", err)
	}
	return rawToken
}

// TestEnrollInviteFlowOverBrowser is task 9.22's own end-to-end proof for the invite/lost-TOTP
// shape: a QR code and TOTP confirmation, same as PeartAdminSetup's own totp step, followed by a
// one-time recovery codes step, ending on the panel with a session already established.
func TestEnrollInviteFlowOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, st := newEnrollTestServer(t)
	rawToken := mustSeedInactiveAccount(t, st, "invited@example.com", "Convidada")

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const password = "correct horse battery staple"

	var provisioningURI string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/enroll.html?token="+rawToken),
		chromedp.WaitVisible("#enroll-qr-canvas", chromedp.ByQuery),
		chromedp.Text(".peart-setup-secret", &provisioningURI, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (load form): %v", err)
	}
	if provisioningURI == "" {
		t.Fatal("no provisioning URI text found on the form step")
	}

	secret := secretFromProvisioningURIText(t, provisioningURI)
	code := auth.GenerateTOTP(secret, time.Now())

	var recoveryCodeCount int
	if err := browserrun.Run(ctx,
		setInputValue(`input[name="password"]`, password),
		setInputValue(`input[name="code"]`, code),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),

		chromedp.WaitVisible(".peart-setup-recovery-codes", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-setup-recovery-codes li").length`, &recoveryCodeCount),
		ClickWhenStill(`.peart-setup-card input[type="checkbox"]`),
		ClickWhenStill(".peart-setup-card button.peart-button--primary"),

		// .app-header is on enroll.html too, so waiting on it alone would not prove the redirect to
		// "/" actually happened; .app-header-identity only ever renders once PeartHeaderIdentity has
		// loaded a real session on the panel page, so waiting on it waits for the redirect for real.
		chromedp.WaitVisible(".app-header-identity", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (confirm and recovery steps): %v", err)
	}
	if recoveryCodeCount == 0 {
		t.Error("no recovery codes were rendered on the recovery step")
	}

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
		t.Errorf("GET /auth/session status = %d, want 200", sessionStatus)
	}

	watcher.Assert(t)
}

// TestEnrollPasswordResetFlowOverBrowser is the same screen's other shape: no QR code, no TOTP
// field, no recovery step -- PeartEnrollForm._requiresTOTP false renders none of them, per
// POST /auth/enroll's own requires_totp -- ending directly on the panel with a session established.
func TestEnrollPasswordResetFlowOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, st := newEnrollTestServer(t)
	ctx := context.Background()

	const email = "reset@example.com"
	passwordHash, err := auth.HashPassword("original password", fastTestPasswordParams)
	if err != nil {
		t.Fatalf("webtest: hash password: %v", err)
	}
	inviteToken, err := auth.GenerateEnrollmentToken()
	if err != nil {
		t.Fatalf("webtest: generate enrollment token: %v", err)
	}
	userID, err := st.CreateInternalAccount(
		ctx, store.CLIActor(), email, "Reseta", domain.UserRolePentester,
		"placeholder-hash-overwritten-by-completeenrollment", auth.HashEnrollmentToken(inviteToken),
		time.Now().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("webtest: create internal account: %v", err)
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("webtest: generate totp secret: %v", err)
	}
	err = st.CompleteEnrollment(ctx, userID, auth.HashEnrollmentToken(inviteToken), passwordHash, secret, nil)
	if err != nil {
		t.Fatalf("webtest: complete enrollment: %v", err)
	}
	resetToken, err := auth.GenerateEnrollmentToken()
	if err != nil {
		t.Fatalf("webtest: generate enrollment token: %v", err)
	}
	err = st.ResetPassword(ctx, userID, userID, auth.HashEnrollmentToken(resetToken), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("webtest: reset password: %v", err)
	}

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	const newPassword = "a different correct horse battery staple"
	var qrCanvasCount int
	if err := browserrun.Run(browserCtx,
		chromedp.Navigate(baseURL+"/enroll.html?token="+resetToken),
		chromedp.WaitVisible(`input[name="password"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll("#enroll-qr-canvas").length`, &qrCanvasCount),
		setInputValue(`input[name="password"]`, newPassword),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),

		// See TestEnrollInviteFlowOverBrowser's own comment: .app-header alone is on enroll.html
		// too, so this waits on .app-header-identity, which only the redirected-to panel page ever
		// renders once a real session has loaded.
		chromedp.WaitVisible(".app-header-identity", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (password reset flow): %v", err)
	}
	if qrCanvasCount != 0 {
		t.Error("a QR canvas was rendered for a password-only reset, want none")
	}

	var sessionStatus int
	if err := browserrun.Run(browserCtx,
		chromedp.Evaluate(
			`fetch("/api/v1/auth/session", { credentials: "same-origin" }).then((r) => r.status)`,
			&sessionStatus,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) },
		),
	); err != nil {
		t.Fatalf("chromedp.Run (session check): %v", err)
	}
	if sessionStatus != http.StatusOK {
		t.Errorf("GET /auth/session status = %d, want 200", sessionStatus)
	}

	cred, err := st.GetInternalCredentialByID(ctx, userID)
	if err != nil {
		t.Fatalf("GetInternalCredentialByID: %v", err)
	}
	if string(cred.TOTPSecretEnc) != string(secret) {
		t.Error("totp_secret_enc changed by a password-only reset, want it left untouched")
	}

	watcher.Assert(t)
}
