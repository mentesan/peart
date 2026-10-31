// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
)

// enrollmentTokenBytes is 256 bits, the same size docs/security.md section 3.3 requires for
// session tokens: an enrollment link grants exactly the same thing a session eventually will --
// control of a specific account -- so it deserves the same entropy.
const enrollmentTokenBytes = 32

// enrollmentTokenTTL is how long an issued enrollment or second-factor-reset link stays redeemable.
// Short enough that a link sitting in a chat channel or an old email is not a standing risk, long
// enough that the invitee does not need to coordinate scheduling with an administrator to use it
// the same day.
const enrollmentTokenTTL = 72 * time.Hour

// GenerateEnrollmentToken returns a new random enrollment/reset token: 256 bits from crypto/rand,
// base64url encoded so it drops directly into a URL with no escaping. It is shown to the
// administrator exactly once; only its hash (HashEnrollmentToken) is ever persisted.
func GenerateEnrollmentToken() (string, error) {
	buf := make([]byte, enrollmentTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: generate enrollment token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashEnrollmentToken returns the hex SHA-256 of token: account_enrollment_token.token_hash's
// stored form. The same reasoning as HashSessionToken applies: the token already has 256 bits of
// its own entropy, and a deterministic hash is what makes looking it up by hash possible at all.
func HashEnrollmentToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// placeholderPassword returns a random value nobody, including this process a moment later, can
// reconstruct: what CreateAccount hashes into user_account.password_hash for a newly invited
// account. password_hash is NOT NULL, so a placeholder no one knows is what makes "the
// administrator never chooses another person's password" a real, storable row instead of a value
// this schema has no way to represent as absent. The invitee's own password, chosen during
// enrolment (ConfirmAccountEnrollment), overwrites it before the account is ever usable.
func placeholderPassword() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: generate placeholder password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// Account is what ListAccounts returns: enough to show an operator the roster and let them decide
// who to deactivate or reset, never a password hash or TOTP secret. Kind and ClientID are task
// 11.5's own addition, needed once ListAccounts started returning portal (kind = "client") accounts
// alongside internal ones: exactly one of Role and ClientID is ever set, the same either/or
// migrations/0001_init.sql's own CHECK enforces at the row level.
type Account struct {
	ID          string
	Kind        string
	Email       string
	DisplayName string
	Role        domain.UserRole
	ClientID    *string
	Locale      string
	// IsActive reports whether the account can hold a session; DeactivatedAt reports whether an
	// administrator withdrew its access, and they are not the same question. An invited account is
	// inactive until it enrolls, and ResetSecondFactor puts an enrolled one back there, so three
	// different situations share IsActive == false and only one of them carries DeactivatedAt.
	// Anything deciding what a person may still be asked to do reads DeactivatedAt; anything
	// deciding whether they can sign in right now reads IsActive.
	IsActive      bool
	DeactivatedAt *time.Time
	TOTPEnabled   bool
	// AvatarPath and AvatarMime are set together, by SetAccountAvatar (task 11.6), and cleared
	// together, by DeleteAccountAvatar: either both are nil (no avatar uploaded) or both are set
	// (AvatarPath's file, on disk, is AvatarMime, detected at ingest -- see
	// migrations/0008_user_avatar_mime.sql), the same either/or store.Client.LogoPath/LogoMime
	// already establishes for a client logo.
	AvatarPath  *string
	AvatarMime  *string
	CreatedAt   time.Time
	LastLoginAt *time.Time
}

// AccountStore is what account lifecycle management needs from persistence: creating an invited
// internal account, redeeming its enrollment token, listing accounts, deactivating one, and
// resetting a lost second factor. internal/store implements this against user_account,
// account_enrollment_token and session; tests in this package use an in-memory fake, the same
// reason AdminAccountStore (bootstrap.go) is an interface here and not a real implementation.
type AccountStore interface {
	// CreateInternalAccount inserts a new internal account, inactive, with role, email and
	// displayName as given and placeholderPasswordHash as its unusable starting password_hash, and
	// saves tokenHash as its first enrollment token, redeemable until expiresAt -- all together.
	// Returns the new account's id.
	CreateInternalAccount(ctx context.Context, actor domain.AuditActor, email, displayName string,
		role domain.UserRole, placeholderPasswordHash, tokenHash string, expiresAt time.Time) (userID string, err error)

	// LookupEnrollmentToken returns the account id and email tokenHash was issued for, its expiry,
	// whether it has already been used, whether the account is currently active, and the account's
	// own kind ("internal" or "client"). An unrecognised hash is the implementation's own concern,
	// returned as an error, not a special zero value here. isActive is task 9.22's own discriminator
	// between the two shapes this token now serves: an inactive account (a new invite, or
	// ResetSecondFactor's lost-device reset) needs ConfirmAccountEnrollment's full password-plus-TOTP
	// cycle, while an account ResetPassword issued a token for stays active throughout, so
	// CompletePasswordReset is that one's redemption path instead. kind is task 11.5's own addition:
	// account_enrollment_token now also holds portal invites, and BeginAccountEnrollment uses kind to
	// refuse a token belonging to a client account before ever reaching CompleteEnrollment's own
	// kind = 'internal' WHERE clause, the same way auth.BeginPortalEnrollment refuses the reverse.
	LookupEnrollmentToken(
		ctx context.Context, tokenHash string,
	) (userID, email string, expiresAt time.Time, used, isActive bool, kind string, err error)

	// CompleteEnrollment marks tokenHash used, sets passwordHash, totp_secret_enc, totp_enabled = 1
	// and is_active = 1 on userID, and inserts every recovery_code row from recoveryCodeHashes --
	// all together, the same "activation is the last, single write" property
	// bootstrap.go's ActivateAdminWithTOTP already establishes for the very first admin.
	//
	// totpSecret arrives already encrypted against the installation master identity
	// (ConfirmAccountEnrollment, task C-02): the same boundary ActivateAdminWithTOTP's own doc
	// comment describes applies here -- this store-facing interface never sees a plaintext secret
	// or a *crypto.MasterIdentity of its own, and writes totpSecret exactly as given.
	CompleteEnrollment(ctx context.Context, userID, tokenHash, passwordHash string, totpSecret []byte, recoveryCodeHashes []string) error

	// CompletePasswordReset marks tokenHash used and overwrites userID's password_hash, together,
	// touching neither TOTP enrolment nor is_active -- the password-only counterpart to
	// CompleteEnrollment, for a token ResetPassword issued rather than ResetSecondFactor or a new
	// invite.
	CompletePasswordReset(ctx context.Context, userID, tokenHash, passwordHash string) error

	// ListAccounts returns every internal account, most recently created first.
	ListAccounts(ctx context.Context) ([]Account, error)

	// DeactivateAccount sets is_active = 0 for userID and revokes every one of its credentials --
	// every session and every unredeemed enrollment token -- together: docs/security.md section
	// 3.3's "toda sessão do usuário é invalidada em... desativação da conta," and this task's own
	// "desative por is_active, o que revoga todas as sessões." The token travels with the session
	// because redeeming one writes is_active = 1, so a token issued before the withdrawal would let
	// its holder undo the withdrawal. A token issued afterwards still works, and that is the way
	// back in: it is necessarily a deliberate administrative act. There is no delete: the row
	// stays, preserving authorship on findings, revisions and the audit trail.
	DeactivateAccount(ctx context.Context, actor domain.AuditActor, userID string) error

	// ResetSecondFactor deactivates userID (a lost device means the account cannot authenticate
	// regardless), clears its TOTP enrolment, and saves newTokenHash as a fresh enrollment token,
	// all together. Without this, ADR 0009's mandatory TOTP becomes a trap: a lost phone locks the
	// person out permanently.
	//
	// Issuing retires: every enrollment token of the account still unredeemed is invalidated first,
	// so the account is left with exactly one redeemable link, this one. Whoever holds the link it
	// replaces loses it, which is the point -- an administrator issues a second link precisely when
	// they no longer know who is holding the first.
	ResetSecondFactor(ctx context.Context, actor domain.AuditActor, userID, newTokenHash string, expiresAt time.Time) error

	// ResetPassword revokes every existing session of userID and saves newTokenHash as a fresh,
	// single-use password reset token, both together. docs/security.md section 3.3's own
	// unconditional "toda sessão do usuário é invalidada em troca de senha" already applies the
	// instant a reset is issued, not only once it is redeemed -- an account whose password reset is
	// pending must not stay usable under the old, possibly compromised one in the meantime.
	//
	// Issuing retires, exactly as in ResetSecondFactor above: every enrollment token of the account
	// still unredeemed is invalidated first, so the account is left with exactly one redeemable
	// link. A reset link is a credential, and two live credentials for one account is the state
	// nobody gets to reach without deciding to.
	ResetPassword(ctx context.Context, userID, actorUserID, newTokenHash string, expiresAt time.Time) error
}

var (
	// ErrIncompleteAccountInput means email or displayName was empty, or role was not a valid
	// domain.UserRole.
	ErrIncompleteAccountInput = errors.New("auth: account input is missing a required field")

	// ErrEnrollmentTokenInvalid means the presented token does not match any issued hash, is
	// expired, or has already been redeemed. It is deliberately one error covering all three cases:
	// distinguishing them in what a client sees back would tell an attacker probing a guessed token
	// whether it was merely wrong or genuinely once valid, the same enumeration concern
	// CredentialChecker exists to close off for login.
	ErrEnrollmentTokenInvalid = errors.New("auth: enrollment token is invalid, expired or already used")
)

// CreateAccount is the administrator-initiated account creation docs/adr/0009 and this task
// require: "o administrador nunca escolhe a senha de outra pessoa." It inserts a new inactive
// internal account with an unusable placeholder password and a fresh enrollment token, and returns
// the token as the single-use link an administrator hands to the invitee through a channel the
// consultancy already trusts -- the same reasoning api/openapi.yaml gives for the password reset
// link, applied here to enrolment. The token is returned once, in the clear; only its hash is ever
// persisted.
func CreateAccount(
	ctx context.Context, store AccountStore, params PasswordParams, actor domain.AuditActor,
	email, displayName string, role domain.UserRole, now time.Time,
) (userID, enrollmentToken string, err error) {
	if email == "" || displayName == "" || !role.Valid() {
		return "", "", ErrIncompleteAccountInput
	}

	placeholder, err := placeholderPassword()
	if err != nil {
		return "", "", fmt.Errorf("auth: create account: %w", err)
	}
	placeholderHash, err := HashPassword(placeholder, params)
	if err != nil {
		return "", "", fmt.Errorf("auth: create account: %w", err)
	}

	token, err := GenerateEnrollmentToken()
	if err != nil {
		return "", "", fmt.Errorf("auth: create account: %w", err)
	}

	userID, err = store.CreateInternalAccount(
		ctx, actor, email, displayName, role, placeholderHash, HashEnrollmentToken(token), now.Add(enrollmentTokenTTL))
	if err != nil {
		return "", "", fmt.Errorf("auth: create account: %w", err)
	}
	return userID, token, nil
}

// BeginAccountEnrollment validates that token is redeemable -- known, not expired, not already used
// -- and reports which of the two redemption shapes task 9.22 supports it needs. An inactive
// account (a new invite, task 4.6, or ResetSecondFactor's own lost-device reset, task 9.17) needs a
// fresh TOTP secret to scan and requiresTOTP is true; an account ResetPassword (task 9.17) issued a
// token for stays active and TOTP-enabled throughout, so requiresTOTP is false and secret/
// provisioningURI are left empty -- there is nothing for the caller to show or verify. It writes
// nothing either way: the password (and, when requiresTOTP, the TOTP secret) the invitee chooses
// are only persisted once ConfirmAccountEnrollment or ConfirmPasswordReset succeeds, the same
// verify-before-write ordering bootstrap.go's flow uses for the very first admin.
func BeginAccountEnrollment(
	ctx context.Context, store AccountStore, token string, now time.Time,
) (userID string, requiresTOTP bool, secret []byte, provisioningURI string, err error) {
	userID, email, expiresAt, used, isActive, kind, err := store.LookupEnrollmentToken(ctx, HashEnrollmentToken(token))
	// A token AccountStore does not recognise at all is refused with the exact same
	// ErrEnrollmentTokenInvalid as one that is merely expired or already used, deliberately: telling
	// them apart in what this function returns would let a guessed token be distinguished from a
	// genuinely-once-valid one, the same enumeration concern CredentialChecker closes off for login.
	// Whatever store.LookupEnrollmentToken's own error actually says stops here and is not
	// forwarded, so a caller three layers up cannot leak it into a response either. A token that
	// exists and is otherwise redeemable but belongs to a client-kind account is refused the same
	// way: this surface's own enrollment routes must never activate a portal account, and
	// CompleteEnrollment's own kind = 'internal' WHERE clause would otherwise be the only thing
	// catching the mismatch, as a confusing internal error rather than this same generic one.
	if err != nil || used || !now.Before(expiresAt) || kind != "internal" {
		return "", false, nil, "", ErrEnrollmentTokenInvalid
	}
	if isActive {
		return userID, false, nil, "", nil
	}

	secret, err = GenerateTOTPSecret()
	if err != nil {
		return "", false, nil, "", fmt.Errorf("auth: begin account enrollment: %w", err)
	}
	return userID, true, secret, ProvisioningURI(secret, bootstrapIssuer, email), nil
}

// ConfirmAccountEnrollment finishes redeeming token: verifies code against secret and, only if it
// matches, hashes password, generates a fresh batch of recovery codes, encrypts secret against
// master (task C-02, docs/security.md section 3.2's "segredo cifrado em repouso com a chave
// mestra"), and calls AccountStore.CompleteEnrollment with everything needed to activate the
// account in one write. A wrong code returns ErrTOTPConfirmationFailed without writing anything,
// leaving both the account and the token exactly as BeginAccountEnrollment left them, redeemable
// for another attempt until it expires.
func ConfirmAccountEnrollment(
	ctx context.Context, store AccountStore, master *crypto.MasterIdentity, params PasswordParams,
	token, userID string, secret []byte, code, password string, now time.Time,
) ([]string, error) {
	if password == "" {
		return nil, ErrIncompleteAccountInput
	}
	if _, ok := VerifyTOTP(secret, code, now, 0); !ok {
		return nil, ErrTOTPConfirmationFailed
	}

	passwordHash, err := HashPassword(password, params)
	if err != nil {
		return nil, fmt.Errorf("auth: confirm account enrollment: %w", err)
	}
	encSecret, err := crypto.EncryptForMaster(secret, master)
	if err != nil {
		return nil, fmt.Errorf("auth: confirm account enrollment: %w", err)
	}

	recoveryCodes := make([]string, defaultRecoveryCodeCount)
	hashes := make([]string, defaultRecoveryCodeCount)
	for i := range recoveryCodes {
		rc, err := GenerateRecoveryCode()
		if err != nil {
			return nil, fmt.Errorf("auth: confirm account enrollment: %w", err)
		}
		recoveryCodes[i] = rc
		hashes[i] = HashRecoveryCode(rc)
	}

	if err := store.CompleteEnrollment(ctx, userID, HashEnrollmentToken(token), passwordHash, encSecret, hashes); err != nil {
		return nil, fmt.Errorf("auth: confirm account enrollment: %w", err)
	}
	return recoveryCodes, nil
}

// ConfirmPasswordReset finishes redeeming a ResetPassword-issued token: hashes password and calls
// AccountStore.CompletePasswordReset, the password-only counterpart to ConfirmAccountEnrollment --
// no TOTP code to verify, no recovery codes to mint, because a plain password reset never touched
// either in the first place (BeginAccountEnrollment's own requiresTOTP=false is what tells a caller
// to reach this function instead of ConfirmAccountEnrollment).
func ConfirmPasswordReset(
	ctx context.Context, store AccountStore, params PasswordParams, token, userID, password string,
) error {
	if password == "" {
		return ErrIncompleteAccountInput
	}

	passwordHash, err := HashPassword(password, params)
	if err != nil {
		return fmt.Errorf("auth: confirm password reset: %w", err)
	}
	if err := store.CompletePasswordReset(ctx, userID, HashEnrollmentToken(token), passwordHash); err != nil {
		return fmt.Errorf("auth: confirm password reset: %w", err)
	}
	return nil
}

// DeactivateAccount deactivates userID: this task's "desative por is_active," never a delete, so
// that authorship on findings, revisions and the audit trail stays intact.
func DeactivateAccount(ctx context.Context, store AccountStore, actor domain.AuditActor, userID string) error {
	if err := store.DeactivateAccount(ctx, actor, userID); err != nil {
		return fmt.Errorf("auth: deactivate account: %w", err)
	}
	return nil
}

// ResetSecondFactor is docs/adr/0009's lost-device flow for an existing account, administrator
// initiated: it deactivates the account -- a lost device means it cannot authenticate regardless --
// clears its TOTP enrolment, and issues a fresh enrollment token, the same shape a brand new invite
// gets. Without this, ADR 0009's mandatory TOTP becomes a trap: a lost phone locks the person out
// permanently.
func ResetSecondFactor(
	ctx context.Context, store AccountStore, actor domain.AuditActor, userID string, now time.Time,
) (enrollmentToken string, err error) {
	token, err := GenerateEnrollmentToken()
	if err != nil {
		return "", fmt.Errorf("auth: reset second factor: %w", err)
	}
	if err := store.ResetSecondFactor(
		ctx, actor, userID, HashEnrollmentToken(token), now.Add(enrollmentTokenTTL)); err != nil {
		return "", fmt.Errorf("auth: reset second factor: %w", err)
	}
	return token, nil
}

// ResetPassword is POST /users/{id}/password-reset's own administrator-initiated flow.
// api/openapi.yaml's own description explains why this issues a single-use, short-lived link
// instead of setting a new password directly: the product has no email delivery channel, so the
// administrator hands this token over through a channel the consultancy already trusts, the same
// shape CreateAccount's own enrollment link and ResetSecondFactor's own recovery link both already
// use. actorUserID is the administrator issuing the reset, recorded on the audit event this
// produces -- never the affected userID, and never left for the store layer to guess at.
func ResetPassword(
	ctx context.Context, store AccountStore, userID, actorUserID string, now time.Time,
) (resetToken string, err error) {
	token, err := GenerateEnrollmentToken()
	if err != nil {
		return "", fmt.Errorf("auth: reset password: %w", err)
	}
	expiresAt := now.Add(enrollmentTokenTTL)
	if err := store.ResetPassword(ctx, userID, actorUserID, HashEnrollmentToken(token), expiresAt); err != nil {
		return "", fmt.Errorf("auth: reset password: %w", err)
	}
	return token, nil
}

// PortalAccountCreator is what administrator-initiated portal (client) account creation, task 11.5,
// needs from persistence: inserting a new client-kind account tied to clientID. Narrower than
// AccountStore on purpose: httpapi's own admin-only /users handler already depends on AccountStore
// in full for the internal-account path, so adding this one method there costs nothing, but keeping
// it a separate interface documents that portal account creation shares nothing else with
// AccountStore's internal-account lifecycle (ListAccounts, DeactivateAccount, ResetSecondFactor).
type PortalAccountCreator interface {
	CreatePortalAccount(
		ctx context.Context, actor domain.AuditActor,
		email, displayName, clientID, placeholderPasswordHash, tokenHash string, expiresAt time.Time,
	) (userID string, err error)
}

// CreatePortalAccount is the administrator-initiated portal account creation task 11.5 adds: the
// same "o administrador nunca escolhe a senha de outra pessoa" shape CreateAccount already gives
// internal accounts, applied to a client-kind account tied to clientID. It never touches TOTP:
// docs/security.md's own "TOTP é obrigatório para contas internas e opcional para contas de cliente"
// is why a portal account's own enrollment (BeginPortalEnrollment, ConfirmPortalEnrollment) is
// password-only from the start.
func CreatePortalAccount(
	ctx context.Context, store PortalAccountCreator, actor domain.AuditActor, params PasswordParams,
	email, displayName, clientID string, now time.Time,
) (userID, enrollmentToken string, err error) {
	if email == "" || displayName == "" || clientID == "" {
		return "", "", ErrIncompleteAccountInput
	}

	placeholder, err := placeholderPassword()
	if err != nil {
		return "", "", fmt.Errorf("auth: create portal account: %w", err)
	}
	placeholderHash, err := HashPassword(placeholder, params)
	if err != nil {
		return "", "", fmt.Errorf("auth: create portal account: %w", err)
	}

	token, err := GenerateEnrollmentToken()
	if err != nil {
		return "", "", fmt.Errorf("auth: create portal account: %w", err)
	}

	userID, err = store.CreatePortalAccount(
		ctx, actor, email, displayName, clientID, placeholderHash, HashEnrollmentToken(token), now.Add(enrollmentTokenTTL),
	)
	if err != nil {
		return "", "", fmt.Errorf("auth: create portal account: %w", err)
	}
	return userID, token, nil
}

// PortalAccountStore is what portal-side enrollment redemption (task 11.5) needs from persistence:
// looking up an invite token and completing redemption with a chosen password. Deliberately narrower
// than AccountStore, the same "portal nunca importa httpapi" spirit CLAUDE.md states for package
// imports, applied here to the capability an interface grants: internal/portal must never gain the
// power to create, list or deactivate an internal account merely by satisfying the interface its own
// enrollment service depends on.
type PortalAccountStore interface {
	LookupEnrollmentToken(
		ctx context.Context, tokenHash string,
	) (userID, email string, expiresAt time.Time, used, isActive bool, kind string, err error)

	// CompletePortalEnrollment marks tokenHash used and sets passwordHash and is_active = 1 on
	// userID, together -- the portal counterpart to CompleteEnrollment, minus every TOTP field.
	CompletePortalEnrollment(ctx context.Context, userID, tokenHash, passwordHash string) error
}

// BeginPortalEnrollment validates that token is redeemable -- known, not expired, not already used,
// and issued to a client-kind account -- and returns the account id and email for the caller to show
// a "set your password" form. Unlike BeginAccountEnrollment there is no TOTP branch at all:
// docs/security.md's own "TOTP é opcional para contas de cliente" makes a portal account's
// enrollment password-only, always.
func BeginPortalEnrollment(
	ctx context.Context, store PortalAccountStore, token string, now time.Time,
) (userID, email string, err error) {
	userID, email, expiresAt, used, _, kind, err := store.LookupEnrollmentToken(ctx, HashEnrollmentToken(token))
	if err != nil || used || !now.Before(expiresAt) || kind != "client" {
		return "", "", ErrEnrollmentTokenInvalid
	}
	return userID, email, nil
}

// ConfirmPortalEnrollment finishes redeeming token: hashes password and calls
// PortalAccountStore.CompletePortalEnrollment, activating the account -- the portal counterpart to
// ConfirmPasswordReset, with the same no-TOTP shape BeginPortalEnrollment already establishes.
func ConfirmPortalEnrollment(
	ctx context.Context, store PortalAccountStore, params PasswordParams, token, userID, password string,
) error {
	if password == "" {
		return ErrIncompleteAccountInput
	}
	passwordHash, err := HashPassword(password, params)
	if err != nil {
		return fmt.Errorf("auth: confirm portal enrollment: %w", err)
	}
	if err := store.CompletePortalEnrollment(ctx, userID, HashEnrollmentToken(token), passwordHash); err != nil {
		return fmt.Errorf("auth: confirm portal enrollment: %w", err)
	}
	return nil
}
