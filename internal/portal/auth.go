// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/store"
)

// PortalSessionStore is what internal/portal's login and session handling need from persistence:
// looking up a client account's credential, creating and validating its session, and recording the
// one write api/openapi-portal.yaml's own header allows alongside it, the audit event. *store.Store
// implements it, but the interface itself -- not a mode=ro DSN this time, since OpenSessionStore's
// connection really is read-write -- is what keeps every other write method *store.Store carries
// structurally unreachable through a value of this type, the same discipline OpenDB's own doc
// comment (db.go) applies to the read side.
type PortalSessionStore interface {
	GetPortalCredential(ctx context.Context, email string) (store.PortalCredential, error)
	GetPortalCredentialByID(ctx context.Context, userID string) (store.PortalCredential, error)
	CreateSession(
		ctx context.Context, userID string, surface auth.Surface, ip, userAgent string,
		now time.Time, timeouts auth.Timeouts,
	) (auth.SessionRecord, string, error)
	GetSessionByTokenHash(ctx context.Context, tokenHash string, surface auth.Surface) (auth.SessionRecord, error)
	TouchSession(ctx context.Context, id string, lastSeenAt time.Time) error
	RevokeSession(ctx context.Context, id string, revokedAt time.Time) error
	RecordAuditEvent(ctx context.Context, in store.AuditEventInput) (store.AuditEvent, error)

	// SetPortalTOTP and ClearPortalTOTP are task TOTP-PORTAL's own self-service pair: a client
	// account activating or deactivating its own optional second factor while already
	// authenticated. Declared here, not through auth.PortalAccountStore below, because neither
	// touches account_enrollment_token or account activation -- that interface's own scope, per its
	// doc comment -- both act on an account that is already active.
	SetPortalTOTP(ctx context.Context, userID string, secret []byte) error
	ClearPortalTOTP(ctx context.Context, userID string) error

	// auth.PortalAccountStore is embedded, not declared method by method, for the same reason
	// internal/httpapi.InternalSessionStore embeds auth.AccountStore whole (see that type's own doc
	// comment): task 11.5's own BeginEnrollment and ConfirmEnrollment call straight into
	// auth.BeginPortalEnrollment and auth.ConfirmPortalEnrollment, each of which takes an
	// auth.PortalAccountStore parameter, not a handful of its methods. Both embedded methods
	// (LookupEnrollmentToken, CompletePortalEnrollment) already stay squarely inside the
	// account-lifecycle boundary this interface draws; neither grants anything an internal-account
	// capability (ListAccounts, DeactivateAccount, CreateInternalAccount, ...) would.
	auth.PortalAccountStore
}

var _ PortalSessionStore = (*store.Store)(nil)

// AuthService implements task 6.2's login, with an optional second factor, session validation and
// logout, for the portal surface only: every call below threads auth.SurfacePortal through itself
// rather than taking it as a parameter, so a portal session can never be created against, or
// validated against, the internal surface's cookie name and path.
//
// Nothing here is wired to an HTTP router yet. internal/portal has no router or handlers -- that is
// a later task's job, the same way internal/httpapi's own router (Fase 5) arrived only after
// internal/store, internal/auth and internal/crypto already existed (Fases 2 through 4).
type AuthService struct {
	store           PortalSessionStore
	checker         *auth.CredentialChecker
	attempts        *auth.InMemoryAttemptTracker
	signer          *ChallengeSigner
	timeouts        auth.Timeouts
	hashParams      auth.PasswordParams
	secureTransport bool
}

// NewAuthService returns an AuthService ready to use. checker, attempts and signer are constructed
// once by the caller and passed in, the same discipline each of their own doc comments requires
// (CredentialChecker, InMemoryAttemptTracker, ChallengeSigner): no hidden mutable global state.
// hashParams is task 11.5's own addition: the same auth.PasswordParams value the caller already
// built for checker, reused to hash the password an invited client chooses during enrollment.
// secureTransport is threaded straight through to every auth.NewSessionCookie call this service
// makes -- see that function's own doc comment for why it can never be hardcoded true.
func NewAuthService(
	sessionStore PortalSessionStore, checker *auth.CredentialChecker, attempts *auth.InMemoryAttemptTracker,
	signer *ChallengeSigner, timeouts auth.Timeouts, hashParams auth.PasswordParams, secureTransport bool,
) *AuthService {
	return &AuthService{
		store: sessionStore, checker: checker, attempts: attempts, signer: signer,
		timeouts: timeouts, hashParams: hashParams, secureTransport: secureTransport,
	}
}

// LoginResult is what Login and CompleteTOTP return: either a ready-to-send session Cookie plus the
// Actor it belongs to, or, when the account has TOTP enabled, a ChallengeID the caller must present
// to CompleteTOTP next. Exactly one of Cookie and ChallengeID is ever set; Actor is only meaningful
// alongside Cookie. Actor rides along here, rather than requiring a second Authenticate call, so
// POST /auth/totp's handler (task 8.12) can answer with a full PortalSession -- display name,
// client name, expiry -- from the same round trip that established the session.
type LoginResult struct {
	Cookie       *http.Cookie
	Actor        Actor
	ChallengeID  string
	TOTPRequired bool
}

// ErrLocked means the account or the origin IP is within its progressive lockout window
// (docs/security.md section 3.2) and the attempt was refused without touching the password at all.
var ErrLocked = errors.New("portal: too many attempts, try again later")

func attemptKeys(email, ip string) (accountKey, originKey string) {
	return "account:" + email, "origin:" + ip
}

// secondFactorAttemptKey is the per-account key CompleteTOTP counts its failures under, and it is
// deliberately a different namespace from attemptKeys's account key rather than the same one.
// Sharing would hand the attack back: Login calls RecordSuccess on the account key as soon as the
// password checks out, before the TOTP branch, so an attacker who already holds the password -- the
// only way to reach the second factor at all, since challenge_id comes out of Login -- could clear
// the second factor's counter at will by logging in again between guesses. Separate keys mean only
// a correct second factor clears the second factor's count, which is the whole point of counting
// it. The identical name and prefix in internal/httpapi collide with nothing: each binary builds
// its own auth.NewInMemoryAttemptTracker (cmd/peart/serve.go, cmd/peart-portal/serve.go), so the
// two namespaces live in two processes.
func secondFactorAttemptKey(email string) string {
	return "totp:" + email
}

// Login verifies email and password and either returns a session Cookie directly (no TOTP enabled)
// or a ChallengeID for CompleteTOTP (TOTP enabled) -- api/openapi-portal.yaml's /auth/login. Every
// failure path -- no such account, wrong password, a deactivated account -- returns the same
// auth.ErrInvalidCredentials docs/security.md section 3.2 requires, and does the same amount of
// work through auth.CredentialChecker regardless of which one actually happened.
func (a *AuthService) Login(
	ctx context.Context, email, password, ip, userAgent string, now time.Time,
) (LoginResult, error) {
	accountKey, originKey := attemptKeys(email, ip)
	if a.attempts.IsLocked(accountKey, now) || a.attempts.IsLocked(originKey, now) {
		return LoginResult{}, ErrLocked
	}

	cred, err := a.store.GetPortalCredential(ctx, email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return LoginResult{}, fmt.Errorf("portal: login: %w", err)
	}
	// A deactivated account is folded into "does not exist" for the credential check itself, so a
	// correct password against a deactivated account costs the same work and returns the same error
	// as a wrong password: docs/security.md section 3.2's indistinguishability, extended to account
	// state, not only account existence.
	accountUsable := err == nil && cred.IsActive

	if checkErr := a.checker.Check(password, accountUsable, cred.PasswordHash); checkErr != nil {
		a.attempts.RecordFailure(accountKey, now)
		a.attempts.RecordFailure(originKey, now)
		a.audit(ctx, store.AuditEventInput{
			Surface: store.AuditSurfacePortal, ActorKind: store.AuditActorClient,
			Action: "portal.login", SubjectType: "user_account", SubjectID: cred.UserID,
			Result: store.AuditResultDenied, IP: ip, UserAgent: userAgent,
		})
		return LoginResult{}, auth.ErrInvalidCredentials
	}
	a.attempts.RecordSuccess(accountKey)
	a.attempts.RecordSuccess(originKey)

	if cred.TOTPEnabled {
		return LoginResult{ChallengeID: a.signer.Issue(email, now), TOTPRequired: true}, nil
	}
	return a.establishSession(ctx, cred, ip, userAgent, now)
}

// CompleteTOTP verifies challengeID and code -- api/openapi-portal.yaml's /auth/totp -- and returns
// a session Cookie. Every failure -- an expired or forged challenge, an account that stopped being
// usable between the two steps, a wrong code -- returns the same ErrInvalidChallenge: a caller
// probing this endpoint against a stolen challenge_id learns nothing about which part was wrong,
// the same reasoning ChallengeSigner's own doc comment gives for challenge_id itself.
//
// Verification is rate limited per account, docs/security.md section 3.2's "verificação de TOTP é
// limitada em taxa por conta", under secondFactorAttemptKey and through the same
// auth.InMemoryAttemptTracker, IsLocked/RecordFailure/RecordSuccess shape Login uses. The per-IP
// limiter RegisterAuthRoutes wires onto the route stays where it is and answers a different
// question: it caps a flood from one origin regardless of target, and nothing about it slows an
// attacker who already holds the password and spreads the same guesses across addresses. A locked
// account is refused with ErrInvalidChallenge, the same value and therefore the same response as a
// wrong code, never a distinct "too many attempts" that would tell a caller it had found the
// account worth attacking; ErrLocked, which Login returns and loginHandler turns into a 429, is
// deliberately not used here.
//
// The lock is consulted once the challenge and the credential are resolved and before
// auth.VerifyTOTP, so a locked account spends nothing on verification. Unlike the internal
// surface's own CompleteTOTP there is no recovery-code path to protect from being burned: a portal
// account has no recovery codes by design (ADR 0009), and a lost device is resolved by the
// administrator's own store.DowngradePortalSecondFactor.
func (a *AuthService) CompleteTOTP(
	ctx context.Context, challengeID, code, ip, userAgent string, now time.Time,
) (LoginResult, error) {
	email, err := a.signer.Verify(challengeID, now)
	if err != nil {
		return LoginResult{}, ErrInvalidChallenge
	}

	cred, err := a.store.GetPortalCredential(ctx, email)
	if err != nil || !cred.IsActive || !cred.TOTPEnabled {
		return LoginResult{}, ErrInvalidChallenge
	}

	attemptKey := secondFactorAttemptKey(email)
	if a.attempts.IsLocked(attemptKey, now) {
		a.audit(ctx, store.AuditEventInput{
			Surface: store.AuditSurfacePortal, ActorKind: store.AuditActorClient,
			Action: "portal.login_totp_locked", SubjectType: "user_account", SubjectID: cred.UserID,
			Result: store.AuditResultDenied, IP: ip, UserAgent: userAgent,
		})
		return LoginResult{}, ErrInvalidChallenge
	}

	// TOTPSecretEnc is read as stored, in claro: unlike an internal account's own secret (encrypted
	// against the installation master identity, task C-02), a portal account's secret is never
	// encrypted, because this surface never holds that identity by design (ADR 0007). Documented as
	// a deliberate asymmetry in docs/adr/0009, not a gap.
	if _, ok := auth.VerifyTOTP(cred.TOTPSecretEnc, code, now, 0); !ok {
		a.attempts.RecordFailure(attemptKey, now)
		a.audit(ctx, store.AuditEventInput{
			Surface: store.AuditSurfacePortal, ActorKind: store.AuditActorClient,
			Action: "portal.login_totp", SubjectType: "user_account", SubjectID: cred.UserID,
			Result: store.AuditResultDenied, IP: ip, UserAgent: userAgent,
		})
		return LoginResult{}, ErrInvalidChallenge
	}

	a.attempts.RecordSuccess(attemptKey)
	return a.establishSession(ctx, cred, ip, userAgent, now)
}

func (a *AuthService) establishSession(
	ctx context.Context, cred store.PortalCredential, ip, userAgent string, now time.Time,
) (LoginResult, error) {
	rec, token, err := a.store.CreateSession(ctx, cred.UserID, auth.SurfacePortal, ip, userAgent, now, a.timeouts)
	if err != nil {
		return LoginResult{}, fmt.Errorf("portal: establish session: %w", err)
	}
	a.audit(ctx, store.AuditEventInput{
		Surface: store.AuditSurfacePortal, ActorUserID: &cred.UserID, ActorKind: store.AuditActorClient,
		Action: "portal.login", SubjectType: "user_account", SubjectID: cred.UserID,
		Result: store.AuditResultSuccess, IP: ip, UserAgent: userAgent,
	})
	actor := Actor{
		UserID: cred.UserID, ClientID: cred.ClientID,
		DisplayName: cred.DisplayName, Locale: cred.Locale, ExpiresAt: rec.ExpiresAt,
		TOTPEnabled: cred.TOTPEnabled,
	}
	return LoginResult{
		Cookie: auth.NewSessionCookie(auth.SurfacePortal, token, rec.ExpiresAt, a.secureTransport),
		Actor:  actor,
	}, nil
}

// Actor is the authenticated client account behind a valid portal session: enough to scope every
// query task 6.3 builds, always by ClientID, per docs/security.md section 3.4's "só engajamentos do
// Cliente vinculado à conta." A session row itself carries only a user id, so Authenticate resolves
// ClientID via GetPortalCredentialByID on every call, not something a later task should have to
// duplicate.
//
// DisplayName, Locale and ExpiresAt were left off Actor by task 6.2's original scope, which had no
// caller that needed them; task 8.12 added them once GET /auth/session needed to answer with more
// than an account identifier. Both Authenticate and establishSession already have the PortalCredential
// and, respectively, the auth.SessionRecord these come from in scope, so carrying them onto Actor
// costs no extra query -- cheaper than a second GetPortalCredentialByID from the handler.
type Actor struct {
	UserID      string
	ClientID    string
	DisplayName string
	Locale      string
	ExpiresAt   time.Time
	// TOTPEnabled is task TOTP-PORTAL's own addition, for GET /auth/session and the account
	// security page to know whether to offer "activate" or "deactivate" without a second call.
	TOTPEnabled bool
}

// ErrNoSession means r carries no valid portal session: no cookie, an unknown token, or a session
// that failed auth.SessionRecord.IsValid (revoked, expired, or idle past the inactivity timeout).
// One error for all of them: the difference is not this package's to expose any more than
// ErrInvalidCredentials distinguishes "no such account" from "wrong password."
var ErrNoSession = errors.New("portal: no valid session")

// Authenticate resolves r's portal session cookie to an Actor, touching last_seen_at on success --
// docs/security.md section 3.3's sliding inactivity timeout -- and refusing with ErrNoSession
// otherwise. api/openapi-portal.yaml's GET /auth/session, and every other portal route once a
// router exists to declare Authenticate as its requirement, both need this.
func (a *AuthService) Authenticate(ctx context.Context, r *http.Request, now time.Time) (Actor, error) {
	token, err := auth.SessionTokenFromRequest(r, auth.SurfacePortal)
	if err != nil {
		return Actor{}, ErrNoSession
	}

	rec, err := a.store.GetSessionByTokenHash(ctx, auth.HashSessionToken(token), auth.SurfacePortal)
	if err != nil {
		return Actor{}, ErrNoSession
	}
	if !rec.IsValid(now, a.timeouts) {
		return Actor{}, ErrNoSession
	}

	cred, err := a.store.GetPortalCredentialByID(ctx, rec.UserID)
	if err != nil {
		return Actor{}, ErrNoSession
	}
	if !cred.IsActive {
		return Actor{}, ErrNoSession
	}

	if err := a.store.TouchSession(ctx, rec.ID, now); err != nil {
		return Actor{}, fmt.Errorf("portal: authenticate: %w", err)
	}
	return Actor{
		UserID: cred.UserID, ClientID: cred.ClientID,
		DisplayName: cred.DisplayName, Locale: cred.Locale, ExpiresAt: rec.ExpiresAt,
		TOTPEnabled: cred.TOTPEnabled,
	}, nil
}

// Logout revokes r's portal session, if it has one -- api/openapi-portal.yaml's DELETE
// /auth/session. It is idempotent by design: no cookie, an unknown token, or a session already
// revoked all succeed silently, the same way RevokeSession itself does, so a client that calls
// logout twice, or after its session already expired, never sees an error for it.
func (a *AuthService) Logout(ctx context.Context, r *http.Request, ip, userAgent string, now time.Time) error {
	token, err := auth.SessionTokenFromRequest(r, auth.SurfacePortal)
	if err != nil {
		return nil
	}

	rec, err := a.store.GetSessionByTokenHash(ctx, auth.HashSessionToken(token), auth.SurfacePortal)
	if err != nil {
		return nil
	}

	if err := a.store.RevokeSession(ctx, rec.ID, now); err != nil {
		return fmt.Errorf("portal: logout: %w", err)
	}
	a.audit(ctx, store.AuditEventInput{
		Surface: store.AuditSurfacePortal, ActorUserID: &rec.UserID, ActorKind: store.AuditActorClient,
		Action: "portal.logout", SubjectType: "user_account", SubjectID: rec.UserID,
		Result: store.AuditResultSuccess, IP: ip, UserAgent: userAgent,
	})
	return nil
}

// ---------------------------------------------------------------------------------------------
// Enrollment redemption (task 11.5)
// ---------------------------------------------------------------------------------------------

// BeginEnrollment looks up token -- api/openapi-portal.yaml's own POST /auth/enroll -- and returns
// the invited account's own email plus a signed pendingToken carrying its user id, ChallengeSigner
// reused here exactly as login->TOTP already uses it above. Unlike the internal surface's own
// BeginEnrollment, there is no TOTP secret to pack alongside it: docs/security.md's own "TOTP é
// opcional para contas de cliente" makes a portal account's enrollment password-only, always.
func (a *AuthService) BeginEnrollment(ctx context.Context, token string, now time.Time) (email, pendingToken string, err error) {
	userID, email, err := auth.BeginPortalEnrollment(ctx, a.store, token, now)
	if err != nil {
		return "", "", err
	}
	return email, a.signer.Issue(userID, now), nil
}

// ConfirmEnrollment finishes redeeming token -- POST /auth/enroll/confirm -- verifying pendingToken
// carries the same account id BeginEnrollment issued it for, then activating the account with
// password (auth.ConfirmPortalEnrollment) and establishing a real session in the same response: an
// invited client who just set their first password should land signed in, not sent back to the
// login form to type it again, the same "não é um segundo login" reasoning bootstrap and the
// internal surface's own ConfirmEnrollment already apply.
func (a *AuthService) ConfirmEnrollment(
	ctx context.Context, token, pendingToken, password, ip, userAgent string, now time.Time,
) (LoginResult, error) {
	userID, err := a.signer.Verify(pendingToken, now)
	if err != nil {
		return LoginResult{}, ErrInvalidChallenge
	}

	if err := auth.ConfirmPortalEnrollment(ctx, a.store, a.hashParams, token, userID, password); err != nil {
		// store.ErrNotFound here means token was already redeemed (its own used_at IS NULL guard,
		// internal/store/account.go's CompletePortalEnrollment) between a valid BeginEnrollment and
		// this call -- a real, reachable race (a double submit, or a second tab), not an internal
		// fault, and it gets the same generic ErrInvalidChallenge every other failure of this flow
		// already answers with, not a 500.
		if errors.Is(err, auth.ErrIncompleteAccountInput) || errors.Is(err, store.ErrNotFound) {
			return LoginResult{}, ErrInvalidChallenge
		}
		return LoginResult{}, fmt.Errorf("portal: confirm enrollment: %w", err)
	}

	cred, err := a.store.GetPortalCredentialByID(ctx, userID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("portal: confirm enrollment: %w", err)
	}
	return a.establishSession(ctx, cred, ip, userAgent, now)
}

// ---------------------------------------------------------------------------------------------
// Self-service TOTP (task TOTP-PORTAL)
// ---------------------------------------------------------------------------------------------

// portalTOTPIssuer is the otpauth:// issuer name for a client account's own self-service TOTP
// activation -- distinct from internal/httpapi's own "PEART" issuer so a person's authenticator app
// never conflates the two entries, on the rare chance they hold both an internal and a portal
// account.
const portalTOTPIssuer = "PEART Portal"

// packTOTPSubject and unpackTOTPSubject mirror internal/httpapi.packBootstrapSubject and
// unpackBootstrapSubject exactly: the same signed hand-off ChallengeSigner already gives
// challenge_id, reused here to carry a TOTP secret BeginTOTPActivation generates but does not
// persist -- ConfirmTOTPActivation is the only write, and only once a code has actually checked out
// against it. A ULID's canonical String form is always exactly 26 characters, so a fixed-length
// prefix split recovers both fields without a delimiter; secret is arbitrary bytes that could
// contain one.
func packTOTPSubject(userID string, secret []byte) string {
	return base64.RawURLEncoding.EncodeToString(append([]byte(userID), secret...))
}

func unpackTOTPSubject(subject string) (userID string, secret []byte, err error) {
	raw, err := base64.RawURLEncoding.DecodeString(subject)
	if err != nil || len(raw) < 26 {
		return "", nil, ErrInvalidChallenge
	}
	return string(raw[:26]), raw[26:], nil
}

// BeginTOTPActivation starts a client's own self-service TOTP activation for the already
// authenticated account userID -- POST /auth/totp/activation. Generates a fresh secret and returns it
// packed into a signed pendingToken, exactly the shape internal/httpapi's own bootstrap and
// enrollment flows already establish for "generate now, persist only once confirmed": nothing is
// written to the account here, only a provisioning URI handed back for a QR code and the raw
// otpauth:// text ConfirmTOTPActivation needs the same signed token to redeem.
func (a *AuthService) BeginTOTPActivation(
	ctx context.Context, userID string, now time.Time,
) (pendingToken, provisioningURI string, err error) {
	cred, err := a.store.GetPortalCredentialByID(ctx, userID)
	if err != nil {
		return "", "", fmt.Errorf("portal: begin totp activation: %w", err)
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		return "", "", fmt.Errorf("portal: begin totp activation: %w", err)
	}
	uri := auth.ProvisioningURI(secret, portalTOTPIssuer, cred.DisplayName)
	return a.signer.Issue(packTOTPSubject(userID, secret), now), uri, nil
}

// ConfirmTOTPActivation verifies pendingToken and code -- POST /auth/totp/activation/confirm -- and, only
// if both check out, persists the secret and activates TOTP (store.SetPortalTOTP). userID is the
// caller's own session identity, never taken from pendingToken alone: a pendingToken carries the id
// BeginTOTPActivation issued it for, and this refuses to redeem one issued for a different account,
// the same way a stolen challenge_id must not let anyone but the account it was issued for complete
// it. Every failure -- an expired or forged pendingToken, one issued to someone else, or a wrong
// code -- returns the same ErrInvalidChallenge, the same indistinguishability CompleteTOTP already
// gives its own equivalent failures.
func (a *AuthService) ConfirmTOTPActivation(
	ctx context.Context, userID, pendingToken, code, ip, userAgent string, now time.Time,
) error {
	subject, err := a.signer.Verify(pendingToken, now)
	if err != nil {
		return ErrInvalidChallenge
	}
	subjectUserID, secret, err := unpackTOTPSubject(subject)
	if err != nil {
		return ErrInvalidChallenge
	}
	if subjectUserID != userID {
		return ErrInvalidChallenge
	}
	if _, ok := auth.VerifyTOTP(secret, code, now, 0); !ok {
		a.audit(ctx, store.AuditEventInput{
			Surface: store.AuditSurfacePortal, ActorUserID: &userID, ActorKind: store.AuditActorClient,
			Action: "portal.totp_activation_failed", SubjectType: "user_account", SubjectID: userID,
			Result: store.AuditResultDenied, IP: ip, UserAgent: userAgent,
		})
		return ErrInvalidChallenge
	}

	if err := a.store.SetPortalTOTP(ctx, userID, secret); err != nil {
		return fmt.Errorf("portal: confirm totp activation: %w", err)
	}
	a.audit(ctx, store.AuditEventInput{
		Surface: store.AuditSurfacePortal, ActorUserID: &userID, ActorKind: store.AuditActorClient,
		Action: "portal.totp_enabled", SubjectType: "user_account", SubjectID: userID,
		Result: store.AuditResultSuccess, IP: ip, UserAgent: userAgent,
	})
	return nil
}

// DisableTOTP turns TOTP back off for the already authenticated account userID -- DELETE
// /auth/totp/activation, the client's own self-service half of ADR 0009's "opcional e habilitável pelo
// próprio usuário" (the administrator's own lockout-recovery half is
// store.DowngradePortalSecondFactor, task TOTP-PORTAL-2, reached through a different route
// entirely). Never fails on an account that already has TOTP off -- store.ClearPortalTOTP is a
// plain, idempotent UPDATE, not a state-machine transition guarded by the current value. No now
// parameter: unlike Login or ConfirmTOTPActivation, nothing here computes a deadline, the same
// reason httpapi.AuthService.ChangeLocale takes none either.
func (a *AuthService) DisableTOTP(ctx context.Context, userID, ip, userAgent string) error {
	if err := a.store.ClearPortalTOTP(ctx, userID); err != nil {
		return fmt.Errorf("portal: disable totp: %w", err)
	}
	a.audit(ctx, store.AuditEventInput{
		Surface: store.AuditSurfacePortal, ActorUserID: &userID, ActorKind: store.AuditActorClient,
		Action: "portal.totp_disabled", SubjectType: "user_account", SubjectID: userID,
		Result: store.AuditResultSuccess, IP: ip, UserAgent: userAgent,
	})
	return nil
}

// audit records in, discarding its own error: an audit write that failed after the security
// decision it documents already succeeded or failed is a logging problem, not a reason to change
// that decision or fail the request a second time over it. CLAUDE.md's own rule against a silent
// `_` still applies -- this comment is the justification, not the discard itself.
func (a *AuthService) audit(ctx context.Context, in store.AuditEventInput) {
	_, _ = a.store.RecordAuditEvent(ctx, in)
}
