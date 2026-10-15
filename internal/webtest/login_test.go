// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/catalogs"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/httpapi"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/locales"
	"github.com/mentesan/peart/web"
)

// loginTestAccount is one already fully enrolled internal account, credentials and TOTP secret
// both in hand, plus one seeded engagement to prove the panel (PeartEngagementPanel) shows real
// data once a session is established -- not only that the redirect chain itself works.
type loginTestAccount struct {
	Email           string
	Password        string
	TOTPSecret      []byte
	RecoveryCode    string
	EngagementTitle string
	EngagementCode  string
}

const loginTestPassword = "correct horse battery staple"

// newLoginTestServer is newBootstrapTestServer's own sibling: a real server, WebUI and Auth routes
// both real, plus EngagementRoutes (task 9.21's own panel needs GET /engagements to show anything),
// FindingRoutes and FindingLockRoutes (task 11.1's own finding-create.js redirects to finding.html,
// which needs GET /findings/{id} to render anything at all, and PATCH/lock routes to actually edit
// one -- missing until this fix, a gap that turned a real bug report about the Edit button into a
// silent hang against this harness specifically, not the real server, which already registers both),
// UserRoutes and UserAvatarRoutes (task 10.2's own user management needs GET/POST /users, task
// 11.6 adds the avatar sub-routes), FrameworkRoutes (task 11.3's own methodology screens),
// LibraryRoutes (task 11.4's own library screen) and ComplianceRoutes (task SELECTION-3's own
// engagement compliance-framework opt-in section), seeded with one already-active administrator and
// one engagement -- the state task 9.20's own bootstrap flow leaves an installation in once it has
// actually been used, which is exactly what task 9.21 (login for an account that already exists)
// needs to test against. Also carries one real recovery code (task RECOVERY-LOGIN), generated and
// hashed through the same auth package functions the real enrollment confirm step already uses.
func newLoginTestServer(t *testing.T) (baseURL string, account loginTestAccount) {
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
	ctx := context.Background()

	const email = "admin@example.com"
	passwordHash, err := auth.HashPassword(loginTestPassword, fastTestPasswordParams)
	if err != nil {
		t.Fatalf("webtest: hash password: %v", err)
	}
	enrollmentToken, err := auth.GenerateEnrollmentToken()
	if err != nil {
		t.Fatalf("webtest: generate enrollment token: %v", err)
	}
	userID, err := st.CreateInternalAccount(
		ctx, store.CLIActor(), email, "Administradora", domain.UserRoleAdmin,
		"placeholder-hash-overwritten-by-completeenrollment", auth.HashEnrollmentToken(enrollmentToken),
		time.Now().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("webtest: create internal account: %v", err)
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("webtest: generate totp secret: %v", err)
	}
	master, err := crypto.GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("webtest: generate master identity: %v", err)
	}
	encSecret, err := crypto.EncryptForMaster(secret, master)
	if err != nil {
		t.Fatalf("webtest: encrypt totp secret: %v", err)
	}
	recoveryCode, err := auth.GenerateRecoveryCode()
	if err != nil {
		t.Fatalf("webtest: generate recovery code: %v", err)
	}
	err = st.CompleteEnrollment(
		ctx, userID, auth.HashEnrollmentToken(enrollmentToken), passwordHash, encSecret,
		[]string{auth.HashRecoveryCode(recoveryCode)},
	)
	if err != nil {
		t.Fatalf("webtest: complete enrollment: %v", err)
	}

	client, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme Ltda.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("webtest: create client: %v", err)
	}
	const engagementTitle = "Teste de intrusão externo"
	engagement, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: client.ID, Title: engagementTitle})
	if err != nil {
		t.Fatalf("webtest: create engagement: %v", err)
	}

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

	// httptest.NewUnstartedServer, not NewServer, so this server's own base URL is known (its
	// listener is bound the moment this returns) before the handler that needs it -- internal.
	// public_url (task PUBLIC-URL), passed to RegisterUserRoutes just below -- is built: a fixed
	// fake origin would make every enrolment/reset link this fixture's tests read out of the
	// interface unreachable the moment a test actually navigates to one
	// (TestInviteUserAndRedeemOverBrowser's own redemption step), so this fixture's own real,
	// dynamic address is what internal.public_url names here, exactly what a real deployment's own
	// config would point at its own real address too.
	srv := httptest.NewUnstartedServer(nil)
	t.Cleanup(srv.Close)
	internalPublicURL := "http://" + srv.Listener.Addr().String()

	evidenceRoot := t.TempDir()
	apiRouter := httpapi.NewRouter()
	httpapi.RegisterAuthRoutes(apiRouter, authSvc, locales.FS)
	httpapi.RegisterEngagementRoutes(apiRouter, st, evidenceRoot, t.TempDir(), t.TempDir())
	httpapi.RegisterFindingRoutes(apiRouter, st, evidenceRoot)
	httpapi.RegisterFindingLockRoutes(apiRouter, st)
	httpapi.RegisterUserRoutes(apiRouter, st, internalPublicURL, "")
	// portal.public_url deliberately empty, the shape a portal invite is usually issued in
	// before an operator has wired one up: the interface must then show the raw token and never
	// a link it assembled itself.
	httpapi.RegisterPortalAccountRoutes(apiRouter, st, "")
	httpapi.RegisterUserAvatarRoutes(apiRouter, st, t.TempDir(), evidence.DefaultLimits)
	httpapi.RegisterInstallationSettingsRoutes(apiRouter, st, t.TempDir(), evidence.DefaultLimits)
	httpapi.RegisterEngagementImageRoutes(apiRouter, st, t.TempDir(), evidence.DefaultLimits)
	httpapi.RegisterFrameworkRoutes(apiRouter, st, catalogs.FS)
	httpapi.RegisterLibraryRoutes(apiRouter, st)
	// Task SELECTION-3: the engagement's own compliance-framework opt-in section needs
	// GET/PUT .../compliance-frameworks, absent until now since nothing exercised it here before.
	httpapi.RegisterComplianceRoutes(apiRouter, st)
	// Task PAINEL: "/" now mounts <peart-portfolio-dashboard>, whose own connectedCallback calls
	// GET /portfolio/dashboard -- without this, every test that navigates here after login would
	// see the dashboard's own error state forever, never its KPI grid.
	httpapi.RegisterPortfolioRoutes(apiRouter, st)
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
	srv.Config.Handler = handler
	srv.Start()

	return srv.URL, loginTestAccount{
		Email: email, Password: loginTestPassword, TOTPSecret: secret, RecoveryCode: recoveryCode,
		EngagementTitle: engagementTitle, EngagementCode: engagement.Code,
	}
}

// TestLoginFullFlowOverBrowser is task 9.21's own end-to-end proof: an anonymous visit to "/"
// redirects to /login.html (no session), signing in with a correct password and TOTP code redirects
// back to "/", and the panel that greets the caller there shows their own display name
// (PeartHeaderIdentity) and the real engagement seeded for this test (PeartEngagementPanel) --
// proof the session the login flow established is what the panel's own API calls are actually
// using, not merely that a redirect happened.
func TestLoginFullFlowOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, account := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var locationAfterAnonymousVisit string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		// index.html's own script (task 9.21) mounts <peart-header-identity>, whose own
		// GET /auth/session fails with no cookie at all and redirects -- waiting on the login
		// form's own email input is what proves that redirect actually completed, not merely that
		// window.location.href was assigned.
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		chromedp.Location(&locationAfterAnonymousVisit),
	); err != nil {
		t.Fatalf("chromedp.Run (anonymous visit): %v", err)
	}
	if locationAfterAnonymousVisit != baseURL+"/login.html" {
		t.Fatalf("location after an anonymous visit = %q, want %q", locationAfterAnonymousVisit, baseURL+"/login.html")
	}

	code := auth.GenerateTOTP(account.TOTPSecret, time.Now())
	var panelHTML string
	if err := browserrun.Run(ctx,
		setInputValue(`input[name="email"]`, account.Email),
		setInputValue(`input[name="password"]`, account.Password),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),

		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),

		// Back on "/", now with a real session: the Painel's own KPI grid only ever appears once
		// GET /portfolio/dashboard succeeded (task PAINEL), so waiting for it is also waiting for
		// the whole chain -- login, TOTP, redirect, session cookie honoured by a fresh API call --
		// to have worked.
		chromedp.WaitVisible(".peart-portfolio-kpi-grid", chromedp.ByQuery),
		chromedp.OuterHTML("peart-portfolio-dashboard", &panelHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (credentials and totp steps): %v", err)
	}
	if !strings.Contains(panelHTML, account.EngagementTitle) {
		t.Errorf("panel HTML does not contain the seeded engagement title %q:\n%s", account.EngagementTitle, panelHTML)
	}

	var identityText string
	if err := browserrun.Run(ctx,
		chromedp.WaitVisible(".app-header-identity", chromedp.ByQuery),
		chromedp.Text(".app-header-identity", &identityText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (identity check): %v", err)
	}
	if !strings.Contains(identityText, "Administradora") {
		t.Errorf("header identity text = %q, want it to contain the account's own display name", identityText)
	}

	watcher.Assert(t)
}

// TestLoginKeyboardOnlyOverBrowser proves the login form supports signing in without ever touching
// the mouse, the concept the user flagged as important beyond this one screen: focus lands on the
// email field the instant the page loads, and on the TOTP code field the instant that second step
// appears, so a pentester never has to click into either; and pressing Enter in either step submits
// its form, the native behaviour a single-submit-button <form> already gives an Enter keypress, kept
// honest here because the totp step's <input> is swapped for a genuinely new element each time
// (PeartLoginForm._renderTotpStep), not merely unhidden.
func TestLoginKeyboardOnlyOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, account := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var activeFieldAfterLoad string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &activeFieldAfterLoad),
	); err != nil {
		t.Fatalf("chromedp.Run (load): %v", err)
	}
	if activeFieldAfterLoad != "login-email" {
		t.Errorf("focused element after load = %q, want login-email", activeFieldAfterLoad)
	}

	code := auth.GenerateTOTP(account.TOTPSecret, time.Now())
	var activeFieldAfterTotpStep string
	if err := browserrun.Run(ctx,
		setInputValue(`input[name="email"]`, account.Email),
		setInputValue(`input[name="password"]`, account.Password),
		// A real Enter keypress dispatched at the focused field, not a click on the submit button:
		// this is what actually proves a single-submit-button <form> honours Enter, not merely that
		// clicking the button works.
		chromedp.KeyEvent(kb.Enter),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &activeFieldAfterTotpStep),
	); err != nil {
		t.Fatalf("chromedp.Run (submit credentials with Enter): %v", err)
	}
	if activeFieldAfterTotpStep != "login-code" {
		t.Errorf("focused element after the totp step appeared = %q, want login-code", activeFieldAfterTotpStep)
	}

	if err := browserrun.Run(ctx,
		setInputValue(`input[name="code"]`, code),
		chromedp.KeyEvent(kb.Enter),
		chromedp.WaitVisible(".peart-portfolio-kpi-grid", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (submit totp with Enter): %v", err)
	}

	watcher.Assert(t)
}

// TestLoginInvalidCredentialsAnnounceErrorViaAlert is task U-10's own required proof, end to end
// under a real browser: a failed submission's error paragraph must carry role="alert"
// (BaseElement.formError, web/js/base.js) so a screen reader announces it, not merely appear
// silently on screen for a sighted user to notice. Submitting a wrong password is enough to prove
// this -- api.apiErrorMessage's own fallback text always resolves to something non-empty, so the
// specific server-side wording is not what this test is about.
func TestLoginInvalidCredentialsAnnounceErrorViaAlert(t *testing.T) {
	RequireChrome(t)
	baseURL, account := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var alertText string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, account.Email),
		setInputValue(`input[name="password"]`, "not the real password"),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`[role="alert"]`, chromedp.ByQuery),
		chromedp.Text(`[role="alert"]`, &alertText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (invalid password): %v", err)
	}
	if strings.TrimSpace(alertText) == "" {
		t.Error(`[role="alert"] is present but empty; want the login error message inside it`)
	}

	watcher.Assert(t)
}
