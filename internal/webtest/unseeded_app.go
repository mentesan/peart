// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/mentesan/peart/catalogs"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/httpapi"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/locales"
	"github.com/mentesan/peart/web"
)

// UnseededAccount is one already fully enrolled internal account, credentials and TOTP secret
// both in hand, plus one seeded engagement to prove the panel (PeartEngagementPanel) shows real
// data once a session is established -- not only that the redirect chain itself works.
type UnseededAccount struct {
	Email           string
	Password        string
	TOTPSecret      []byte
	RecoveryCode    string
	EngagementTitle string
	EngagementCode  string
}

const UnseededPassword = "correct horse battery staple"

// NewUnseeded is App's own sibling, and the difference between the two is what they seed and
// nothing else. App (New) boots with demonstration data so a browser test can click through real
// content immediately; this one boots an empty installation carrying exactly one already enrolled
// administrator, one client and one engagement, which is the state the bootstrap flow leaves an
// installation in once it has actually been used, and the only state in which login, enrolment,
// invitation and recovery can be tested at all. It also hands back one real recovery code,
// generated and hashed through the same auth functions the real enrolment confirm step uses.
//
// The two serve the same surface, and that is deliberate: a harness differs by what it seeds, never
// by which routes it answers. It used to be called NewUnseeded and to live in
// login_test.go, which is how it came to keep a list of its own: twenty-two files consume it, and
// nobody writing a profile or a library test goes looking for a server inside the login tests
// (task THE-ROUTE-FAMILIES-HAVE-ONE-ASSEMBLY, addendum).
func NewUnseeded(t *testing.T) (baseURL string, account UnseededAccount) {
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
	passwordHash, err := auth.HashPassword(UnseededPassword, fastTestPasswordParams)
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
	// One assembly, the same internal/httpapi.RegisterAllRoutes the real server, App and the
	// package's own test mux use (task THE-ROUTE-FAMILIES-HAVE-ONE-ASSEMBLY, addendum). This
	// harness used to keep a list of fourteen families, and its own comments recorded the drift one
	// task at a time: "absent until now since nothing exercised it here before". Twenty-two files
	// consume this server, so a family missing from that list was a 404 waiting for whoever wrote
	// the next screen test.
	//
	// portal.public_url is deliberately empty, which is not an omission: it is the shape a portal
	// invite is usually issued in before an operator has wired one up, and the interface must then
	// show the raw token and never a link it assembled itself.
	apiRouter := httpapi.NewRouter()
	httpapi.RegisterAllRoutes(apiRouter, httpapi.RouteDependencies{
		Store:             st,
		Auth:              authSvc,
		Locales:           locales.FS,
		Catalogues:        catalogs.FS,
		Master:            master,
		EvidenceRoot:      evidenceRoot,
		RenditionRoot:     t.TempDir(),
		ReportRoot:        t.TempDir(),
		AvatarRoot:        t.TempDir(),
		LogoRoot:          t.TempDir(),
		InstallationRoot:  t.TempDir(),
		EvidenceLimits:    evidence.DefaultLimits,
		InternalPublicURL: internalPublicURL,
	})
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

	return srv.URL, UnseededAccount{
		Email: email, Password: UnseededPassword, TOTPSecret: secret, RecoveryCode: recoveryCode,
		EngagementTitle: engagementTitle, EngagementCode: engagement.Code,
	}
}
