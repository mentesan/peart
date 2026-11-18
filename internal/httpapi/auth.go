// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/i18n"
	"github.com/mentesan/peart/internal/store"

	"github.com/mentesan/peart/internal/config"
)

// InternalSessionStore is what this file's login and session handling need from persistence:
// looking up an internal account's credential, creating and validating its session, checking
// engagement membership for the Actor a successful authentication produces, and recording the one
// write docs/security.md section 9 allows alongside it, the audit event. *store.Store implements
// it; the interface itself is what keeps every other write method *store.Store carries structurally
// unreachable through a value of this type, the same discipline internal/portal.PortalSessionStore
// already established for the portal's own equivalent.
type InternalSessionStore interface {
	GetInternalCredential(ctx context.Context, email string) (store.InternalCredential, error)
	GetInternalCredentialByID(ctx context.Context, userID string) (store.InternalCredential, error)
	CreateSession(
		ctx context.Context, userID string, surface auth.Surface, ip, userAgent string,
		now time.Time, timeouts auth.Timeouts,
	) (auth.SessionRecord, string, error)
	GetSessionByTokenHash(ctx context.Context, tokenHash string, surface auth.Surface) (auth.SessionRecord, error)
	TouchSession(ctx context.Context, id string, lastSeenAt time.Time) error
	RevokeSession(ctx context.Context, id string, revokedAt time.Time) error
	IsEngagementMember(ctx context.Context, engagementID, userID string) (bool, error)
	RecordAuditEvent(ctx context.Context, in store.AuditEventInput) (store.AuditEvent, error)
	SetPassword(ctx context.Context, userID, passwordHash, actorUserID string) error
	SetAccountLocale(ctx context.Context, userID, locale string) error
	ConsumeRecoveryCode(ctx context.Context, userID, presented string, now time.Time) (bool, error)

	// HasAdminAccount, CreateInactiveAdmin and ActivateAdminWithTOTP are auth.AdminAccountStore's
	// exact method set, declared again here rather than embedded so a value of type
	// InternalSessionStore can be passed anywhere auth.AdminAccountStore is expected (task 9.20's
	// bootstrap flow) without this interface importing that one back.
	HasAdminAccount(ctx context.Context) (bool, error)
	CreateInactiveAdmin(ctx context.Context, email, displayName, passwordHash string) (id string, err error)
	ActivateAdminWithTOTP(ctx context.Context, id string, secret []byte, recoveryCodeHashes []string) error

	// auth.AccountStore is embedded, not declared method by method like AdminAccountStore just
	// above: task 9.22's redemption flow (BeginEnrollment, ConfirmEnrollment) calls straight into
	// auth.BeginAccountEnrollment, auth.ConfirmAccountEnrollment and auth.ConfirmPasswordReset,
	// each of which takes an auth.AccountStore parameter, not a handful of its methods -- Go has no
	// way to pass "only three methods of an eight-method interface" to something that asks for the
	// whole thing. Every method this adds is still squarely inside the account-management domain
	// this interface already covers (GetInternalCredential, SetPassword and the rest above), the
	// same boundary InternalSessionStore's own doc comment draws -- CreateFinding, DeleteEngagement
	// and everything outside that domain stay exactly as unreachable through a value of this type
	// as they always were.
	auth.AccountStore
}

var _ InternalSessionStore = (*store.Store)(nil)

// ---------------------------------------------------------------------------------------------
// Challenge (login -> TOTP handoff)
// ---------------------------------------------------------------------------------------------

// ChallengeTTL is how long a TOTP challenge stays redeemable after a correct password: long enough
// to type a six digit code, short enough that a challenge sitting in a browser tab or a proxy log
// is not a standing risk. Identical to internal/portal's own ChallengeTTL, on purpose -- the two
// surfaces share nothing in code, but there is no reason for an operator to see a different wait
// tolerance on one than the other.
const ChallengeTTL = 5 * time.Minute

// ChallengeSigner issues and verifies the challenge_id POST /auth/login and POST /auth/totp
// exchange between them: proof that a password already checked out, for an account whose second
// factor -- TOTP is mandatory for every active internal account, migrations/0001_init.sql's own
// CHECK -- is still pending. This is internal/httpapi's own copy of internal/portal's
// ChallengeSigner (challenge.go there): task 9.9's own instruction is to mirror the portal's design
// without importing its package, the same "cópia própria, nunca import de httpapi" docs/security.md
// section 3.1 already requires in the other direction.
//
// It is never persisted, in memory or in the database, and key is generated fresh every time the
// process starts: a challenge in flight when the process restarts is lost, and the person logs in
// again, the same tradeoff internal/auth's own InMemoryAttemptTracker takes for lockout state.
type ChallengeSigner struct {
	key []byte
}

// NewChallengeSigner returns a ChallengeSigner with a fresh, random 256 bit key from crypto/rand.
func NewChallengeSigner() (*ChallengeSigner, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("httpapi: new challenge signer: %w", err)
	}
	return &ChallengeSigner{key: key}, nil
}

// Issue returns a challenge_id proving subject's password already checked out, redeemable until now
// plus ChallengeTTL. subject is the login's own email, never re-looked-up by id: the challenge is
// opaque to the client either way, and using email avoids a second store method just to translate a
// user id back to the email GetInternalCredential already takes.
func (c *ChallengeSigner) Issue(subject string, now time.Time) string {
	payload := subject + "|" + strconv.FormatInt(now.Add(ChallengeTTL).Unix(), 10)
	mac := hmac.New(sha256.New, c.key)
	_, _ = mac.Write([]byte(payload)) // hash.Hash.Write never returns an error, per its own doc comment.
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// ErrInvalidChallenge means challengeID does not verify: malformed, wrong signature or expired. One
// error for all three, the same "usuário inexistente e senha incorreta" indistinguishability
// docs/security.md section 3.2 requires of login itself -- a caller probing challenge_id values
// learns nothing about which part was wrong.
var ErrInvalidChallenge = errors.New("httpapi: invalid or expired challenge")

// Verify returns the subject a valid, unexpired challengeID was issued for.
func (c *ChallengeSigner) Verify(challengeID string, now time.Time) (subject string, err error) {
	encodedPayload, encodedSig, ok := strings.Cut(challengeID, ".")
	if !ok {
		return "", ErrInvalidChallenge
	}
	payload, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return "", ErrInvalidChallenge
	}
	sig, err := base64.RawURLEncoding.DecodeString(encodedSig)
	if err != nil {
		return "", ErrInvalidChallenge
	}

	mac := hmac.New(sha256.New, c.key)
	_, _ = mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return "", ErrInvalidChallenge
	}

	subject, expiresField, ok := strings.Cut(string(payload), "|")
	if !ok {
		return "", ErrInvalidChallenge
	}
	expiresUnix, err := strconv.ParseInt(expiresField, 10, 64)
	if err != nil {
		return "", ErrInvalidChallenge
	}
	if !now.Before(time.Unix(expiresUnix, 0)) {
		return "", ErrInvalidChallenge
	}
	return subject, nil
}

// ---------------------------------------------------------------------------------------------
// AuthService
// ---------------------------------------------------------------------------------------------

// AuthService implements the internal surface's own login, mandatory second factor, session
// validation and logout -- the gap flagged since task 4.2, closed here rather than left for
// whichever task first stood up cmd/peart serve, since standing that up with no way to authenticate
// anyone would not be a real entrypoint. Every call below threads auth.SurfaceInternal through
// itself rather than taking it as a parameter, so an internal session can never be created against,
// or validated against, the portal's own cookie name and path.
type AuthService struct {
	store           InternalSessionStore
	master          *crypto.MasterIdentity
	checker         *auth.CredentialChecker
	attempts        *auth.InMemoryAttemptTracker
	signer          *ChallengeSigner
	timeouts        auth.Timeouts
	hashParams      auth.PasswordParams
	secureTransport bool
}

// NewAuthService returns an AuthService ready to use. checker, attempts and signer are constructed
// once by the caller and passed in: no hidden mutable global state, the same discipline each of
// their own doc comments requires. hashParams is the same auth.PasswordParams value the caller
// already built checker from -- ChangePassword needs it separately because CredentialChecker
// itself only ever verifies a password against an existing hash (Check), never produces a new one.
// secureTransport is threaded straight through to every auth.NewSessionCookie call this service
// makes -- see that function's own doc comment for why it can never be hardcoded true.
//
// master is the installation's own master identity, task C-02: CompleteTOTP decrypts an internal
// account's totp_secret_enc against it, and every enrollment path that writes one
// (ConfirmBootstrap, ConfirmEnrollment) encrypts against it before the write. This is the internal
// surface's own service, the one that actually holds the master identity (cmd/peart/serve.go); the
// portal's own AuthService (internal/portal/auth.go) has no equivalent field, by design -- ADR 0007.
func NewAuthService(
	sessionStore InternalSessionStore, master *crypto.MasterIdentity, checker *auth.CredentialChecker,
	attempts *auth.InMemoryAttemptTracker, signer *ChallengeSigner, timeouts auth.Timeouts,
	hashParams auth.PasswordParams, secureTransport bool,
) *AuthService {
	return &AuthService{
		store: sessionStore, master: master, checker: checker, attempts: attempts, signer: signer,
		timeouts: timeouts, hashParams: hashParams, secureTransport: secureTransport,
	}
}

// LoginResult is what Login and CompleteTOTP return: either a ready-to-send session Cookie plus the
// Actor it belongs to, or a ChallengeID the caller must present to CompleteTOTP next. Exactly one of
// Cookie and ChallengeID is ever set; Actor is only meaningful alongside Cookie. TOTPRequired is
// true on every successful password check against an active internal account -- see
// store.InternalCredential's own doc comment on why that is never actually optional here, unlike
// the portal's identically-shaped LoginResult.
type LoginResult struct {
	Cookie       *http.Cookie
	Actor        Actor
	ChallengeID  string
	TOTPRequired bool
}

// ErrLocked means the account or the origin IP is within its progressive lockout window
// (docs/security.md section 3.2) and the attempt was refused without touching the password at all.
var ErrLocked = errors.New("httpapi: too many attempts, try again later")

func attemptKeys(email, ip string) (accountKey, originKey string) {
	return "account:" + email, "origin:" + ip
}

// secondFactorAttemptKey is the per-account key CompleteTOTP counts its failures under, and it is
// deliberately a different namespace from attemptKeys's account key rather than the same one.
// Sharing would hand the attack back: a correct password calls RecordSuccess on the account key, so
// an attacker who already holds the password -- the only way to reach the second factor at all,
// since challenge_id comes out of Login -- could clear the second factor's counter at will by
// logging in again between guesses. Separate keys mean only a correct second factor clears the
// second factor's count, which is the whole point of counting it.
func secondFactorAttemptKey(email string) string {
	return "totp:" + email
}

// Login verifies email and password and either returns a session Cookie directly (an account
// without TOTP enabled, which no active internal account is, per store.InternalCredential's own
// doc comment -- this branch exists for the same reason every other caller in this codebase checks
// a fact instead of trusting a constraint it did not just read) or a ChallengeID for CompleteTOTP.
// Every failure path -- no such account, wrong password, a deactivated account -- returns the same
// auth.ErrInvalidCredentials docs/security.md section 3.2 requires, and does the same amount of
// work through auth.CredentialChecker regardless of which one actually happened.
func (a *AuthService) Login(
	ctx context.Context, email, password, ip, userAgent string, now time.Time,
) (LoginResult, error) {
	accountKey, originKey := attemptKeys(email, ip)
	if a.attempts.IsLocked(accountKey, now) || a.attempts.IsLocked(originKey, now) {
		return LoginResult{}, ErrLocked
	}

	cred, err := a.store.GetInternalCredential(ctx, email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return LoginResult{}, fmt.Errorf("httpapi: login: %w", err)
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
			Surface: store.AuditSurfaceInternal, ActorKind: store.AuditActorInternal,
			Action: "internal.login", SubjectType: "user_account", SubjectID: cred.UserID,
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

// CompleteTOTP verifies challengeID and either code or recoveryCode -- POST /auth/totp -- and
// returns a session Cookie. Every failure -- an expired or forged challenge, an account that stopped
// being usable between the two steps, a wrong TOTP code, a wrong or already-used recovery code --
// returns the same ErrInvalidChallenge: a caller probing this endpoint, whether against a stolen
// challenge_id or by guessing recovery codes, learns nothing about which part was wrong or which of
// the two paths it took, the same reasoning ChallengeSigner's own doc comment gives for
// challenge_id itself.
//
// Both paths are rate limited per account, docs/security.md section 3.2's "verificação de TOTP é
// limitada em taxa por conta", under secondFactorAttemptKey and through the same
// auth.InMemoryAttemptTracker, IsLocked/RecordFailure/RecordSuccess shape Login uses. The per-IP
// limiter RegisterAuthRoutes wires onto the route stays where it is and answers a different
// question: it caps a flood from one origin regardless of target, and nothing about it slows an
// attacker who spreads the same guesses across addresses. A locked account is refused with
// ErrInvalidChallenge, the same value and therefore the same response as a wrong code, never a
// distinct "too many attempts" that would tell a caller it had found the account worth attacking;
// ErrLocked, which Login returns and loginHandler turns into a 429, is deliberately not used here.
//
// The lock is consulted after the challenge and the credential are resolved and before anything
// else: the recovery-code path consumes the code it is given, and a locked account must not have a
// recovery code burned by an attempt that was never going to be allowed.
//
// recoveryCode, when non-empty, is checked instead of code: api/openapi.yaml's own recovery_code
// field, declared on this route since task 9.9 first wrote the contract but never wired in until
// task C-05. internal/store's own ConsumeRecoveryCode is what actually marks the code used --
// single-use even under concurrent presentation of the identical code -- this method only decides
// which of the two paths a request takes and folds either one's failure into the same outcome.
func (a *AuthService) CompleteTOTP(
	ctx context.Context, challengeID, code, recoveryCode, ip, userAgent string, now time.Time,
) (LoginResult, error) {
	email, err := a.signer.Verify(challengeID, now)
	if err != nil {
		return LoginResult{}, ErrInvalidChallenge
	}

	cred, err := a.store.GetInternalCredential(ctx, email)
	if err != nil || !cred.IsActive || !cred.TOTPEnabled {
		return LoginResult{}, ErrInvalidChallenge
	}

	attemptKey := secondFactorAttemptKey(email)
	if a.attempts.IsLocked(attemptKey, now) {
		a.audit(ctx, store.AuditEventInput{
			Surface: store.AuditSurfaceInternal, ActorKind: store.AuditActorInternal,
			Action: "internal.login_totp_locked", SubjectType: "user_account", SubjectID: cred.UserID,
			Result: store.AuditResultDenied, IP: ip, UserAgent: userAgent,
		})
		return LoginResult{}, ErrInvalidChallenge
	}

	if recoveryCode != "" {
		consumed, err := a.store.ConsumeRecoveryCode(ctx, cred.UserID, recoveryCode, now)
		if err != nil {
			return LoginResult{}, fmt.Errorf("httpapi: complete totp: %w", err)
		}
		if !consumed {
			a.attempts.RecordFailure(attemptKey, now)
			a.audit(ctx, store.AuditEventInput{
				Surface: store.AuditSurfaceInternal, ActorKind: store.AuditActorInternal,
				Action: "internal.login_recovery_code", SubjectType: "user_account", SubjectID: cred.UserID,
				Result: store.AuditResultDenied, IP: ip, UserAgent: userAgent,
			})
			return LoginResult{}, ErrInvalidChallenge
		}
		a.attempts.RecordSuccess(attemptKey)
		return a.establishSession(ctx, cred, ip, userAgent, now)
	}

	// TOTPSecretEnc is ciphertext, encrypted against the installation master identity when this
	// account's TOTP was enrolled or last reset (ConfirmBootstrap, ConfirmEnrollment, task C-02). A
	// decryption failure -- the wrong identity, corrupted bytes, or a plaintext secret left over from
	// an account enrolled before this task -- folds into the same "wrong code" outcome as a genuinely
	// wrong code below: a caller probing this endpoint learns nothing about which part failed, and an
	// account in that state needs ResetSecondFactor (docs/adr/0009's lost-device flow) regardless of
	// why verification failed.
	secret, decErr := crypto.DecryptForMaster(cred.TOTPSecretEnc, a.master)
	ok := false
	if decErr == nil {
		_, ok = auth.VerifyTOTP(secret, code, now, 0)
	}
	if !ok {
		a.attempts.RecordFailure(attemptKey, now)
		a.audit(ctx, store.AuditEventInput{
			Surface: store.AuditSurfaceInternal, ActorKind: store.AuditActorInternal,
			Action: "internal.login_totp", SubjectType: "user_account", SubjectID: cred.UserID,
			Result: store.AuditResultDenied, IP: ip, UserAgent: userAgent,
		})
		return LoginResult{}, ErrInvalidChallenge
	}

	a.attempts.RecordSuccess(attemptKey)
	return a.establishSession(ctx, cred, ip, userAgent, now)
}

func (a *AuthService) establishSession(
	ctx context.Context, cred store.InternalCredential, ip, userAgent string, now time.Time,
) (LoginResult, error) {
	rec, token, err := a.store.CreateSession(ctx, cred.UserID, auth.SurfaceInternal, ip, userAgent, now, a.timeouts)
	if err != nil {
		return LoginResult{}, fmt.Errorf("httpapi: establish session: %w", err)
	}
	a.audit(ctx, store.AuditEventInput{
		Surface: store.AuditSurfaceInternal, ActorUserID: &cred.UserID, ActorKind: store.AuditActorInternal,
		Action: "internal.login", SubjectType: "user_account", SubjectID: cred.UserID,
		Result: store.AuditResultSuccess, IP: ip, UserAgent: userAgent,
	})
	actor := Actor{
		UserID: cred.UserID, Role: cred.Role, DisplayName: cred.DisplayName, Locale: cred.Locale,
		ExpiresAt:          rec.ExpiresAt,
		IsEngagementMember: a.membershipFunc(cred.UserID),
	}
	return LoginResult{
		Cookie: auth.NewSessionCookie(auth.SurfaceInternal, token, rec.ExpiresAt, a.secureTransport),
		Actor:  actor,
	}, nil
}

// ---------------------------------------------------------------------------------------------
// Bootstrap (the installation's first administrator)
// ---------------------------------------------------------------------------------------------

// packBootstrapSubject encodes accountID and secret -- the TOTP secret StartAdminEnrollment
// generates but deliberately does not persist -- into the single opaque string ChallengeSigner's
// Issue accepts as subject, the same signed hand-off /auth/login and /auth/totp already use for
// challenge_id. A ULID's canonical String form is always exactly 26 characters, so a fixed-length
// prefix split recovers both fields on the way back without a delimiter: Verify's own payload
// already joins subject and an expiry with "|", and secret is arbitrary bytes that could contain
// one.
func packBootstrapSubject(accountID string, secret []byte) string {
	return base64.RawURLEncoding.EncodeToString(append([]byte(accountID), secret...))
}

// unpackBootstrapSubject reverses packBootstrapSubject. A subject shorter than a 26-byte account id
// is refused as ErrInvalidChallenge, the same error a forged or expired pending_token would already
// produce, so a caller learns nothing about which part was wrong. Exactly 26 bytes is valid and
// yields an empty secret: task 9.22's password-reset path packs no secret at all, deliberately, to
// tell ConfirmEnrollment which of its two redemption branches to take.
func unpackBootstrapSubject(subject string) (accountID string, secret []byte, err error) {
	raw, err := base64.RawURLEncoding.DecodeString(subject)
	if err != nil || len(raw) < 26 {
		return "", nil, ErrInvalidChallenge
	}
	return string(raw[:26]), raw[26:], nil
}

// BootstrapStatus reports whether this installation still needs its first administrator --
// GET /auth/bootstrap, docs/ux-flows.md section 3's own trigger ("sem administrador").
func (a *AuthService) BootstrapStatus(ctx context.Context) (bool, error) {
	has, err := a.store.HasAdminAccount(ctx)
	if err != nil {
		return false, fmt.Errorf("httpapi: bootstrap status: %w", err)
	}
	return has, nil
}

// StartBootstrap begins enrolling the installation's first administrator -- POST /auth/bootstrap,
// docs/ux-flows.md section 3 steps 1 through 3's beginning. Refused with ErrAdminAlreadyExists once
// any administrator exists, active or not, and with ErrIncompleteAdminEnrollment for a missing
// field, both auth.StartAdminEnrollment's own errors, surfaced unwrapped so the handler can match
// them directly.
func (a *AuthService) StartBootstrap(
	ctx context.Context, email, displayName, password string, now time.Time,
) (pendingToken, provisioningURI string, err error) {
	accountID, secret, provisioningURI, err := auth.StartAdminEnrollment(
		ctx, a.store, a.hashParams, email, displayName, password,
	)
	if err != nil {
		return "", "", err
	}
	return a.signer.Issue(packBootstrapSubject(accountID, secret), now), provisioningURI, nil
}

// BootstrapResult is what ConfirmBootstrap returns on success: the same session Cookie and Actor
// establishSession gives login, plus the one-time recovery codes docs/ux-flows.md section 3 step 4
// requires displaying exactly once.
type BootstrapResult struct {
	Cookie        *http.Cookie
	Actor         Actor
	RecoveryCodes []string
}

// ConfirmBootstrap verifies pendingToken and code -- POST /auth/bootstrap/confirm -- and, only if
// both check out, activates the account and returns an already-established session:
// docs/ux-flows.md section 3 step 6 is "redirecionamento para o painel", not a second login. Every
// failure -- an expired or forged pendingToken, or a wrong code -- returns ErrInvalidChallenge, the
// same indistinguishability CompleteTOTP already gives its own equivalent failures.
func (a *AuthService) ConfirmBootstrap(
	ctx context.Context, pendingToken, code, ip, userAgent string, now time.Time,
) (BootstrapResult, error) {
	subject, err := a.signer.Verify(pendingToken, now)
	if err != nil {
		return BootstrapResult{}, ErrInvalidChallenge
	}
	accountID, secret, err := unpackBootstrapSubject(subject)
	if err != nil {
		return BootstrapResult{}, ErrInvalidChallenge
	}

	recoveryCodes, err := auth.ConfirmAdminEnrollment(ctx, a.store, a.master, accountID, secret, code, now)
	if err != nil {
		if errors.Is(err, auth.ErrTOTPConfirmationFailed) {
			return BootstrapResult{}, ErrInvalidChallenge
		}
		return BootstrapResult{}, fmt.Errorf("httpapi: confirm bootstrap: %w", err)
	}

	cred, err := a.store.GetInternalCredentialByID(ctx, accountID)
	if err != nil {
		return BootstrapResult{}, fmt.Errorf("httpapi: confirm bootstrap: %w", err)
	}
	result, err := a.establishSession(ctx, cred, ip, userAgent, now)
	if err != nil {
		return BootstrapResult{}, err
	}
	return BootstrapResult{Cookie: result.Cookie, Actor: result.Actor, RecoveryCodes: recoveryCodes}, nil
}

// ---------------------------------------------------------------------------------------------
// Enrollment redemption (task 9.22)
// ---------------------------------------------------------------------------------------------

// BeginEnrollment looks up token -- POST /auth/enroll -- and reports which of the two redemption
// paths account_enrollment_token now serves it needs, per auth.BeginAccountEnrollment's own
// requiresTOTP. pendingToken always carries the account id, and the TOTP secret when one was
// generated, packed and signed exactly like bootstrap's own pending_token -- an unforgeable record
// of what the server itself decided at this moment, which ConfirmEnrollment trusts without asking
// the client to declare it again.
func (a *AuthService) BeginEnrollment(
	ctx context.Context, token string, now time.Time,
) (requiresTOTP bool, pendingToken, provisioningURI string, err error) {
	userID, requiresTOTP, secret, provisioningURI, err := auth.BeginAccountEnrollment(ctx, a.store, token, now)
	if err != nil {
		return false, "", "", err
	}
	return requiresTOTP, a.signer.Issue(packBootstrapSubject(userID, secret), now), provisioningURI, nil
}

// ConfirmEnrollment finishes redeeming token -- POST /auth/enroll/confirm -- branching on whether
// pendingToken's own signed payload carries a TOTP secret: a non-empty one means an invite or a
// lost-TOTP reset, redeemed through auth.ConfirmAccountEnrollment; an empty one means a password
// reset, redeemed through auth.ConfirmPasswordReset instead, which never asks for or verifies code
// at all. Either way, success establishes a real session in the same response, docs/ux-flows.md's
// own "não é um segundo login" already applied to bootstrap and repeated here.
func (a *AuthService) ConfirmEnrollment(
	ctx context.Context, token, pendingToken, code, password, ip, userAgent string, now time.Time,
) (BootstrapResult, error) {
	subject, err := a.signer.Verify(pendingToken, now)
	if err != nil {
		return BootstrapResult{}, ErrInvalidChallenge
	}
	userID, secret, err := unpackBootstrapSubject(subject)
	if err != nil {
		return BootstrapResult{}, ErrInvalidChallenge
	}

	var recoveryCodes []string
	if len(secret) > 0 {
		recoveryCodes, err = auth.ConfirmAccountEnrollment(
			ctx, a.store, a.master, a.hashParams, token, userID, secret, code, password, now,
		)
		if err != nil {
			if errors.Is(err, auth.ErrTOTPConfirmationFailed) || errors.Is(err, auth.ErrIncompleteAccountInput) {
				return BootstrapResult{}, ErrInvalidChallenge
			}
			return BootstrapResult{}, fmt.Errorf("httpapi: confirm enrollment: %w", err)
		}
	} else {
		if err := auth.ConfirmPasswordReset(ctx, a.store, a.hashParams, token, userID, password); err != nil {
			if errors.Is(err, auth.ErrIncompleteAccountInput) {
				return BootstrapResult{}, ErrInvalidChallenge
			}
			return BootstrapResult{}, fmt.Errorf("httpapi: confirm enrollment: %w", err)
		}
	}

	cred, err := a.store.GetInternalCredentialByID(ctx, userID)
	if err != nil {
		return BootstrapResult{}, fmt.Errorf("httpapi: confirm enrollment: %w", err)
	}
	result, err := a.establishSession(ctx, cred, ip, userAgent, now)
	if err != nil {
		return BootstrapResult{}, err
	}
	return BootstrapResult{Cookie: result.Cookie, Actor: result.Actor, RecoveryCodes: recoveryCodes}, nil
}

// membershipFunc closes over userID so an Actor's own IsEngagementMember never needs its caller to
// pass a user id back in: Actor.CanSeeEngagement (actor.go) calls it with only the engagement id.
func (a *AuthService) membershipFunc(userID string) func(context.Context, string) (bool, error) {
	return func(ctx context.Context, engagementID string) (bool, error) {
		return a.store.IsEngagementMember(ctx, engagementID, userID)
	}
}

// ErrNoSession means r carries no valid internal session: no cookie, an unknown token, or a session
// that failed auth.SessionRecord.IsValid (revoked, expired, or idle past the inactivity timeout).
// One error for all of them: the difference is not this package's to expose any more than
// ErrInvalidCredentials distinguishes "no such account" from "wrong password."
var ErrNoSession = errors.New("httpapi: no valid session")

// Authenticate resolves r's internal session cookie to an Actor, touching last_seen_at on success --
// docs/security.md section 3.3's sliding inactivity timeout -- and refusing with ErrNoSession
// otherwise. SessionActor (middleware.go) calls this for every request; GET /auth/session's own
// handler reads the Actor it left in context, the same way every other route in this package does.
func (a *AuthService) Authenticate(ctx context.Context, r *http.Request, now time.Time) (Actor, error) {
	token, err := auth.SessionTokenFromRequest(r, auth.SurfaceInternal)
	if err != nil {
		return Actor{}, ErrNoSession
	}

	rec, err := a.store.GetSessionByTokenHash(ctx, auth.HashSessionToken(token), auth.SurfaceInternal)
	if err != nil {
		return Actor{}, ErrNoSession
	}
	if !rec.IsValid(now, a.timeouts) {
		return Actor{}, ErrNoSession
	}

	cred, err := a.store.GetInternalCredentialByID(ctx, rec.UserID)
	if err != nil {
		return Actor{}, ErrNoSession
	}
	if !cred.IsActive {
		return Actor{}, ErrNoSession
	}

	if err := a.store.TouchSession(ctx, rec.ID, now); err != nil {
		return Actor{}, fmt.Errorf("httpapi: authenticate: %w", err)
	}
	return Actor{
		UserID: cred.UserID, Role: cred.Role, DisplayName: cred.DisplayName, Locale: cred.Locale,
		ExpiresAt:          rec.ExpiresAt,
		IsEngagementMember: a.membershipFunc(cred.UserID),
	}, nil
}

// Logout revokes r's internal session, if it has one -- DELETE /auth/session. It is idempotent by
// design: no cookie, an unknown token, or a session already revoked all succeed silently, the same
// way RevokeSession itself does, so a client that calls logout twice, or after its session already
// expired, never sees an error for it.
func (a *AuthService) Logout(ctx context.Context, r *http.Request, ip, userAgent string, now time.Time) error {
	token, err := auth.SessionTokenFromRequest(r, auth.SurfaceInternal)
	if err != nil {
		return nil
	}

	rec, err := a.store.GetSessionByTokenHash(ctx, auth.HashSessionToken(token), auth.SurfaceInternal)
	if err != nil {
		return nil
	}

	if err := a.store.RevokeSession(ctx, rec.ID, now); err != nil {
		return fmt.Errorf("httpapi: logout: %w", err)
	}
	a.audit(ctx, store.AuditEventInput{
		Surface: store.AuditSurfaceInternal, ActorUserID: &rec.UserID, ActorKind: store.AuditActorInternal,
		Action: "internal.logout", SubjectType: "user_account", SubjectID: rec.UserID,
		Result: store.AuditResultSuccess, IP: ip, UserAgent: userAgent,
	})
	return nil
}

// ErrCurrentPasswordIncorrect means POST /auth/password's current_password did not match the
// caller's own stored hash. A distinct sentinel from auth.ErrInvalidCredentials, even though both
// map to the same 401: login's own indistinguishability requirement (docs/security.md section 3.2,
// "usuário inexistente e senha incorreta") does not apply here -- the caller is already
// authenticated, identified by their own session, so there is no account-enumeration risk in
// telling them specifically that their current password was wrong.
var ErrCurrentPasswordIncorrect = errors.New("httpapi: current password is incorrect")

// ChangePassword implements POST /auth/password: verifies currentPassword against userID's own
// stored hash and, only if it matches, hashes newPassword and calls SetPassword, which revokes
// every other session of the account in the same write -- docs/security.md section 3.3's
// unconditional "toda sessão do usuário é invalidada em troca de senha." SetPassword records its
// own audit event, so this method does not add a second one.
func (a *AuthService) ChangePassword(ctx context.Context, userID, currentPassword, newPassword string) error {
	cred, err := a.store.GetInternalCredentialByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("httpapi: change password: %w", err)
	}
	if checkErr := a.checker.Check(currentPassword, cred.IsActive, cred.PasswordHash); checkErr != nil {
		return ErrCurrentPasswordIncorrect
	}

	newHash, err := auth.HashPassword(newPassword, a.hashParams)
	if err != nil {
		return fmt.Errorf("httpapi: change password: %w", err)
	}
	if err := a.store.SetPassword(ctx, userID, newHash, userID); err != nil {
		return fmt.Errorf("httpapi: change password: %w", err)
	}
	return nil
}

// ChangeLocale sets userID's own interface language. Self-service, the same shape ChangePassword
// already has: userID is always the caller's own id, from the session, never a path parameter
// naming someone else -- there is no admin route that sets another account's locale.
func (a *AuthService) ChangeLocale(ctx context.Context, userID, locale string) error {
	if err := a.store.SetAccountLocale(ctx, userID, locale); err != nil {
		return fmt.Errorf("httpapi: change locale: %w", err)
	}
	return nil
}

// changeLocaleBody is api/openapi.yaml's ChangeLocale request body.
type changeLocaleBody struct {
	Locale string `json:"locale"`
}

// changeLocaleHandler is PATCH /auth/locale: self-service, the caller's own account only, the same
// self-only shape POST /auth/password already has. localesFS is locales.FS in production, injected
// the same way web.FS and locales.FS already thread into RegisterWebUIRoutes elsewhere, so this
// package stays decoupled from that one embedded-asset package and a test can substitute a small
// fstest.MapFS instead of the two real, shipped catalogues.
func changeLocaleHandler(authSvc *AuthService, localesFS fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		var body changeLocaleBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}

		available, err := i18n.AvailableLocales(localesFS)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		if !slices.Contains(available, body.Locale) {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "locale", Code: "invalid", Message: "locale is not one this installation has a catalogue for"},
			}))
			return
		}

		if err := authSvc.ChangeLocale(r.Context(), actor.UserID, body.Locale); err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// audit records in, discarding its own error: an audit write that failed after the security
// decision it documents already succeeded or failed is a logging problem, not a reason to change
// that decision or fail the request a second time over it. CLAUDE.md's own rule against a silent
// `_` still applies -- this comment is the justification, not the discard itself.
func (a *AuthService) audit(ctx context.Context, in store.AuditEventInput) {
	_, _ = a.store.RecordAuditEvent(ctx, in)
}

// ---------------------------------------------------------------------------------------------
// HTTP routes
// ---------------------------------------------------------------------------------------------

// RegisterAuthRoutes registers every route under /auth against authSvc: api/openapi.yaml's
// POST /auth/login, POST /auth/totp, GET /auth/session and DELETE /auth/session. Login and TOTP
// completion are each rate limited per client IP -- docs/security.md section 11's "limitação de
// taxa nas rotas de autenticação" -- on top of the per-account lockout AuthService enforces itself
// in both Login and CompleteTOTP: two independent defenses against two different costs, a flood of
// requests regardless of target, and repeated guesses against one account. The second half of that
// sentence was a description of Login alone until task THE-SECOND-FACTOR-IS-LIMITED-PER-ACCOUNT;
// the per-IP limiter here was the only thing counting anything on POST /auth/totp, and an attacker
// spreading guesses across addresses did not meet it.
//
// PATCH /auth/locale sets the caller's own interface language, validated against localesFS's own
// catalogue set (i18n.AvailableLocales) -- locales.FS in production. Added because no route
// anywhere ever let an account move off user_account.locale's own DEFAULT 'en': the pt-BR
// catalogue existed, complete, tested, unreachable by any real account.
func RegisterAuthRoutes(r *Router, authSvc *AuthService, localesFS fs.FS) {
	loginLimiter := NewRateLimiter(10, time.Minute)
	totpLimiter := NewRateLimiter(10, time.Minute)
	bootstrapLimiter := NewRateLimiter(10, time.Minute)
	enrollLimiter := NewRateLimiter(10, time.Minute)

	r.Handle("POST /auth/login", Public(), loginLimiter.Middleware(loginHandler(authSvc)))
	r.Handle("POST /auth/totp", Public(), totpLimiter.Middleware(totpHandler(authSvc)))
	r.Handle("GET /auth/session", Authenticated(), getSessionHandler())
	// DELETE /auth/session is declared Public(), not Authenticated(): AuthService.Logout is
	// deliberately idempotent for a request with no cookie, an unknown token, or an already-revoked
	// session -- the contract documents only "204 Session terminated", no 401 -- so gating it behind
	// Authenticated() would turn an already-logged-out client's second call into a failure the
	// contract never promised.
	r.Handle("DELETE /auth/session", Public(), logoutHandler(authSvc))
	r.Handle("POST /auth/password", Authenticated(), changePasswordHandler(authSvc))
	r.Handle("PATCH /auth/locale", Authenticated(), changeLocaleHandler(authSvc, localesFS))

	r.Handle("GET /auth/bootstrap", Public(), bootstrapStatusHandler(authSvc))
	r.Handle("POST /auth/bootstrap", Public(), bootstrapLimiter.Middleware(startBootstrapHandler(authSvc)))
	r.Handle("POST /auth/bootstrap/confirm", Public(), bootstrapLimiter.Middleware(confirmBootstrapHandler(authSvc)))

	r.Handle("POST /auth/enroll", Public(), enrollLimiter.Middleware(beginEnrollmentHandler(authSvc)))
	r.Handle("POST /auth/enroll/confirm", Public(), enrollLimiter.Middleware(confirmEnrollmentHandler(authSvc)))
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type loginResponse struct {
	TOTPRequired bool   `json:"totp_required"`
	ChallengeID  string `json:"challenge_id,omitempty"`
}

// loginHandler is POST /auth/login: api/openapi.yaml's own response only ever carries
// totp_required and, when true, challenge_id -- never the full Session, even on the rare success
// path that skips TOTP. A caller learns the rest from GET /auth/session, once the Set-Cookie header
// this handler writes on that path is attached to the next request.
func loginHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body loginRequest
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, Unauthorized("invalid request body"))
			return
		}

		result, err := authSvc.Login(
			r.Context(), body.Email, body.Password, config.ClientIPFrom(r), r.UserAgent(), time.Now())
		switch {
		case err == nil:
			if result.Cookie != nil {
				http.SetCookie(w, result.Cookie)
			}
			writeJSON(w, http.StatusOK, loginResponse{TOTPRequired: result.TOTPRequired, ChallengeID: result.ChallengeID})
		case errors.Is(err, ErrLocked):
			WriteProblem(w, TooManyRequests("too many attempts, try again later"))
		case errors.Is(err, auth.ErrInvalidCredentials):
			WriteProblem(w, Unauthorized("invalid email or password"))
		default:
			WriteProblem(w, InternalError(r.Context(), err))
		}
	}
}

type totpRequest struct {
	ChallengeID  string `json:"challenge_id"`
	Code         string `json:"code"`
	RecoveryCode string `json:"recovery_code"`
}

// totpHandler is POST /auth/totp: on success it answers with the full Session, unlike /auth/login,
// since this is the step that actually establishes the session for a mandatory-TOTP account.
// recovery_code, api/openapi.yaml's own field, is accepted here alongside code -- AuthService.
// CompleteTOTP is what actually decides which of the two the request took (task C-05).
func totpHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body totpRequest
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, Unauthorized("invalid request body"))
			return
		}

		result, err := authSvc.CompleteTOTP(
			r.Context(), body.ChallengeID, body.Code, body.RecoveryCode, config.ClientIPFrom(r), r.UserAgent(), time.Now(),
		)
		if err != nil {
			if errors.Is(err, ErrInvalidChallenge) {
				WriteProblem(w, Unauthorized("invalid or expired challenge"))
				return
			}
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		http.SetCookie(w, result.Cookie)
		writeSession(w, result.Actor)
	}
}

// getSessionHandler is GET /auth/session, reached only once SessionActor has already resolved the
// caller's Actor -- requireRole (actor.go) is what turns a missing one into 401, the same
// declare-then-enforce split every other route in this package already uses.
func getSessionHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		writeSession(w, actor)
	}
}

type sessionResponse struct {
	UserID      string    `json:"user_id"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	Locale      string    `json:"locale"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// writeSession writes the Session response body, shared by the two routes that ever answer with
// one: POST /auth/totp on success, and GET /auth/session.
func writeSession(w http.ResponseWriter, actor Actor) {
	writeJSON(w, http.StatusOK, sessionResponse{
		UserID: actor.UserID, DisplayName: actor.DisplayName, Role: string(actor.Role),
		Locale: actor.Locale, ExpiresAt: actor.ExpiresAt,
	})
}

// logoutHandler is DELETE /auth/session: always 204, per AuthService.Logout's own idempotency.
func logoutHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := authSvc.Logout(r.Context(), r, config.ClientIPFrom(r), r.UserAgent(), time.Now()); err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// changePasswordHandler is POST /auth/password. Every other session of the account is gone the
// moment this returns 204 (AuthService.ChangePassword, via SetPassword) -- the caller's own
// current session included, api/openapi.yaml's own wording is "every OTHER session" but
// docs/security.md section 3.3 draws no such exception, so the next request on this cookie gets a
// clean 401 rather than staying valid under a password that no longer matches what the account was
// just changed to.
func changePasswordHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		var body changePasswordRequest
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		var errs []FieldError
		if body.CurrentPassword == "" {
			errs = append(errs, FieldError{Field: "current_password", Code: "required", Message: "current_password is required"})
		}
		if body.NewPassword == "" {
			errs = append(errs, FieldError{Field: "new_password", Code: "required", Message: "new_password is required"})
		}
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		err := authSvc.ChangePassword(r.Context(), actor.UserID, body.CurrentPassword, body.NewPassword)
		if err != nil {
			if errors.Is(err, ErrCurrentPasswordIncorrect) {
				WriteProblem(w, Unauthorized("current password is incorrect"))
				return
			}
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type bootstrapStatusResponse struct {
	AdminExists bool `json:"admin_exists"`
}

// bootstrapStatusHandler is GET /auth/bootstrap: what the page shell calls on load to decide
// whether to show the setup form or the ordinary login, per docs/ux-flows.md section 3.
func bootstrapStatusHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exists, err := authSvc.BootstrapStatus(r.Context())
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, bootstrapStatusResponse{AdminExists: exists})
	}
}

type startBootstrapRequest struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}

type startBootstrapResponse struct {
	PendingToken    string `json:"pending_token"`
	ProvisioningURI string `json:"provisioning_uri"`
}

// startBootstrapHandler is POST /auth/bootstrap: docs/ux-flows.md section 3 steps 1 through 3's
// beginning. Field-level validation happens here, before AuthService.StartBootstrap, the same split
// createUserHandler (users.go) already uses -- auth.ErrIncompleteAdminEnrollment is one generic
// error for any missing field, too coarse for api/openapi.yaml's own per-field ValidationFailed
// shape.
func startBootstrapHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body startBootstrapRequest
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}

		var errs []FieldError
		if body.Email == "" {
			errs = append(errs, FieldError{Field: "email", Code: "required", Message: "email is required"})
		}
		if body.DisplayName == "" {
			errs = append(errs, FieldError{Field: "display_name", Code: "required", Message: "display_name is required"})
		}
		if body.Password == "" {
			errs = append(errs, FieldError{Field: "password", Code: "required", Message: "password is required"})
		}
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		pendingToken, provisioningURI, err := authSvc.StartBootstrap(
			r.Context(), body.Email, body.DisplayName, body.Password, time.Now(),
		)
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, startBootstrapResponse{PendingToken: pendingToken, ProvisioningURI: provisioningURI})
		case errors.Is(err, auth.ErrAdminAlreadyExists):
			WriteProblem(w, Conflict("an administrator account already exists"))
		case errors.Is(err, store.ErrEmailAlreadyExists):
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "email", Code: "conflict", Message: "an account with this email already exists"},
			}))
		case errors.Is(err, auth.ErrIncompleteAdminEnrollment):
			WriteProblem(w, ValidationFailed("validation failed", nil))
		default:
			WriteProblem(w, InternalError(r.Context(), err))
		}
	}
}

type confirmBootstrapRequest struct {
	PendingToken string `json:"pending_token"`
	Code         string `json:"code"`
}

type confirmBootstrapResponse struct {
	Session       sessionResponse `json:"session"`
	RecoveryCodes []string        `json:"recovery_codes"`
}

// confirmBootstrapHandler is POST /auth/bootstrap/confirm: docs/ux-flows.md section 3 steps 3
// through 6. Success sets the session cookie and answers with the one-time recovery codes together,
// already authenticated -- there is no separate login step after this one.
func confirmBootstrapHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body confirmBootstrapRequest
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		if body.PendingToken == "" || body.Code == "" {
			WriteProblem(w, ValidationFailed("validation failed", nil))
			return
		}

		result, err := authSvc.ConfirmBootstrap(
			r.Context(), body.PendingToken, body.Code, config.ClientIPFrom(r), r.UserAgent(), time.Now(),
		)
		if err != nil {
			if errors.Is(err, ErrInvalidChallenge) {
				WriteProblem(w, Unauthorized("invalid or expired setup link, or the wrong code"))
				return
			}
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		http.SetCookie(w, result.Cookie)
		writeJSON(w, http.StatusOK, confirmBootstrapResponse{
			Session: sessionResponse{
				UserID: result.Actor.UserID, DisplayName: result.Actor.DisplayName, Role: string(result.Actor.Role),
				Locale: result.Actor.Locale, ExpiresAt: result.Actor.ExpiresAt,
			},
			RecoveryCodes: result.RecoveryCodes,
		})
	}
}

type beginEnrollmentRequest struct {
	Token string `json:"token"`
}

type beginEnrollmentResponse struct {
	RequiresTOTP    bool   `json:"requires_totp"`
	PendingToken    string `json:"pending_token"`
	ProvisioningURI string `json:"provisioning_uri,omitempty"`
}

// beginEnrollmentHandler is POST /auth/enroll: the single lookup entry point for every
// account_enrollment_token task 9.22 names -- a new invite, a lost-TOTP reset, or a password
// reset -- indistinguishable to a caller of this route except by requires_totp in the response.
// Every failure -- unknown, expired or already-used token -- answers with the same 401
// auth.ErrEnrollmentTokenInvalid already gives, so a caller probing tokens learns nothing about
// which part was wrong, the same indistinguishability ChallengeSigner's own doc comment describes
// for challenge_id.
func beginEnrollmentHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body beginEnrollmentRequest
		if err := decodeJSON(r, &body); err != nil || body.Token == "" {
			WriteProblem(w, Unauthorized("invalid or expired link"))
			return
		}

		requiresTOTP, pendingToken, provisioningURI, err := authSvc.BeginEnrollment(r.Context(), body.Token, time.Now())
		if err != nil {
			if errors.Is(err, auth.ErrEnrollmentTokenInvalid) {
				WriteProblem(w, Unauthorized("invalid or expired link"))
				return
			}
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		writeJSON(w, http.StatusOK, beginEnrollmentResponse{
			RequiresTOTP: requiresTOTP, PendingToken: pendingToken, ProvisioningURI: provisioningURI,
		})
	}
}

type confirmEnrollmentRequest struct {
	Token        string `json:"token"`
	PendingToken string `json:"pending_token"`
	Code         string `json:"code"`
	Password     string `json:"password"`
}

type confirmEnrollmentResponse struct {
	Session       sessionResponse `json:"session"`
	RecoveryCodes []string        `json:"recovery_codes,omitempty"`
}

// confirmEnrollmentHandler is POST /auth/enroll/confirm. Password is always required; code is
// required only when pending_token's own signed payload says the redeemed token needs one --
// AuthService.ConfirmEnrollment is what actually knows that, from pending_token itself, never from
// anything this handler infers about the request body.
func confirmEnrollmentHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body confirmEnrollmentRequest
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		if body.Token == "" || body.PendingToken == "" {
			WriteProblem(w, Unauthorized("invalid or expired link"))
			return
		}
		if body.Password == "" {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "password", Code: "required", Message: "password is required"},
			}))
			return
		}

		result, err := authSvc.ConfirmEnrollment(
			r.Context(), body.Token, body.PendingToken, body.Code, body.Password,
			config.ClientIPFrom(r), r.UserAgent(), time.Now(),
		)
		if err != nil {
			if errors.Is(err, ErrInvalidChallenge) {
				WriteProblem(w, Unauthorized("invalid or expired link, or the wrong code"))
				return
			}
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		http.SetCookie(w, result.Cookie)
		writeJSON(w, http.StatusOK, confirmEnrollmentResponse{
			Session: sessionResponse{
				UserID: result.Actor.UserID, DisplayName: result.Actor.DisplayName, Role: string(result.Actor.Role),
				Locale: result.Actor.Locale, ExpiresAt: result.Actor.ExpiresAt,
			},
			RecoveryCodes: result.RecoveryCodes,
		})
	}
}
