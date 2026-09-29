// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
)

// testMasterIdentity is the one installation master identity every test in this package shares, the
// same reasoning internal/httpapi/auth_test.go's own copy of this var documents: task C-02 encrypts
// a TOTP secret against it in ConfirmAccountEnrollment/ConfirmAdminEnrollment, and a test asserting
// on the stored ciphertext, or round-tripping login, needs the same identity both functions saw.
var testMasterIdentity = sync.OnceValue(func() *crypto.MasterIdentity {
	m, err := crypto.GenerateMasterIdentity()
	if err != nil {
		panic(err)
	}
	return m
})

type fakeAccount struct {
	Kind, Email, DisplayName, PasswordHash, ClientID string
	Role                                             domain.UserRole
	IsActive, TOTPEnabled                            bool
	TOTPSecret                                       []byte
	RecoveryCodeHashes                               []string
	SessionsRevoked                                  bool
}

type fakeToken struct {
	UserID    string
	TokenHash string
	ExpiresAt time.Time
	Used      bool
}

type fakeAccountStore struct {
	accounts map[string]*fakeAccount
	tokens   []*fakeToken
}

func newFakeAccountStore() *fakeAccountStore {
	return &fakeAccountStore{accounts: map[string]*fakeAccount{}}
}

func (f *fakeAccountStore) CreateInternalAccount(
	_ context.Context, _ domain.AuditActor,
	email, displayName string, role domain.UserRole, placeholderPasswordHash, tokenHash string,
	expiresAt time.Time,
) (string, error) {
	id := fmt.Sprintf("acct-%d", len(f.accounts)+1)
	f.accounts[id] = &fakeAccount{Kind: "internal", Email: email, DisplayName: displayName, Role: role, PasswordHash: placeholderPasswordHash}
	f.tokens = append(f.tokens, &fakeToken{UserID: id, TokenHash: tokenHash, ExpiresAt: expiresAt})
	return id, nil
}

func (f *fakeAccountStore) CreatePortalAccount(
	_ context.Context, _ domain.AuditActor,
	email, displayName, clientID, placeholderPasswordHash, tokenHash string, expiresAt time.Time,
) (string, error) {
	id := fmt.Sprintf("acct-%d", len(f.accounts)+1)
	f.accounts[id] = &fakeAccount{
		Kind: "client", Email: email, DisplayName: displayName, ClientID: clientID, PasswordHash: placeholderPasswordHash,
	}
	f.tokens = append(f.tokens, &fakeToken{UserID: id, TokenHash: tokenHash, ExpiresAt: expiresAt})
	return id, nil
}

func (f *fakeAccountStore) CompletePortalEnrollment(_ context.Context, userID, tokenHash, passwordHash string) error {
	tok, err := f.findToken(tokenHash)
	if err != nil {
		return err
	}
	acct, ok := f.accounts[userID]
	if !ok {
		return errFakeTokenNotFound
	}
	tok.Used = true
	acct.PasswordHash = passwordHash
	acct.IsActive = true
	return nil
}

var errFakeTokenNotFound = errors.New("fake: enrollment token not found")

func (f *fakeAccountStore) findToken(tokenHash string) (*fakeToken, error) {
	for _, tok := range f.tokens {
		if tok.TokenHash == tokenHash {
			return tok, nil
		}
	}
	return nil, errFakeTokenNotFound
}

func (f *fakeAccountStore) LookupEnrollmentToken(
	_ context.Context, tokenHash string,
) (userID, email string, expiresAt time.Time, used, isActive bool, kind string, err error) {
	tok, err := f.findToken(tokenHash)
	if err != nil {
		return "", "", time.Time{}, false, false, "", err
	}
	acct := f.accounts[tok.UserID]
	return tok.UserID, acct.Email, tok.ExpiresAt, tok.Used, acct.IsActive, acct.Kind, nil
}

func (f *fakeAccountStore) CompleteEnrollment(_ context.Context, userID, tokenHash, passwordHash string, totpSecret []byte, recoveryCodeHashes []string) error {
	tok, err := f.findToken(tokenHash)
	if err != nil {
		return err
	}
	acct, ok := f.accounts[userID]
	if !ok {
		return errFakeTokenNotFound
	}
	tok.Used = true
	acct.PasswordHash = passwordHash
	acct.TOTPSecret = totpSecret
	acct.TOTPEnabled = true
	acct.IsActive = true
	acct.RecoveryCodeHashes = recoveryCodeHashes
	return nil
}

func (f *fakeAccountStore) CompletePasswordReset(_ context.Context, userID, tokenHash, passwordHash string) error {
	tok, err := f.findToken(tokenHash)
	if err != nil {
		return err
	}
	acct, ok := f.accounts[userID]
	if !ok {
		return errFakeTokenNotFound
	}
	tok.Used = true
	acct.PasswordHash = passwordHash
	return nil
}

func (f *fakeAccountStore) ListAccounts(context.Context) ([]Account, error) {
	var out []Account
	for id, a := range f.accounts {
		out = append(out, Account{ID: id, Email: a.Email, DisplayName: a.DisplayName, Role: a.Role, IsActive: a.IsActive, TOTPEnabled: a.TOTPEnabled})
	}
	return out, nil
}

func (f *fakeAccountStore) DeactivateAccount(_ context.Context, _ domain.AuditActor, userID string) error {
	acct, ok := f.accounts[userID]
	if !ok {
		return errFakeTokenNotFound
	}
	acct.IsActive = false
	acct.SessionsRevoked = true
	return nil
}

func (f *fakeAccountStore) ResetSecondFactor(
	_ context.Context, _ domain.AuditActor, userID, newTokenHash string, expiresAt time.Time) error {
	acct, ok := f.accounts[userID]
	if !ok {
		return errFakeTokenNotFound
	}
	acct.IsActive = false
	acct.TOTPEnabled = false
	acct.TOTPSecret = nil
	f.tokens = append(f.tokens, &fakeToken{UserID: userID, TokenHash: newTokenHash, ExpiresAt: expiresAt})
	return nil
}

func (f *fakeAccountStore) ResetPassword(_ context.Context, userID, _, newTokenHash string, expiresAt time.Time) error {
	acct, ok := f.accounts[userID]
	if !ok {
		return errFakeTokenNotFound
	}
	acct.SessionsRevoked = true
	f.tokens = append(f.tokens, &fakeToken{UserID: userID, TokenHash: newTokenHash, ExpiresAt: expiresAt})
	return nil
}

// testAuditActor stands in for store.CLIActor here: internal/auth cannot import internal/store,
// which imports it, so the vocabulary is written out rather than borrowed. The values are the ones
// store.CLIActor produces.
func testAuditActor() domain.AuditActor {
	return domain.AuditActor{Surface: "cli", Kind: "system", Label: "cli"}
}

func TestCreateAccountCreatesInactiveAccountWithPlaceholderPassword(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	id, token, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if token == "" {
		t.Fatal("CreateAccount returned an empty enrollment token")
	}

	acct := store.accounts[id]
	if acct.IsActive {
		t.Error("account is active immediately after CreateAccount")
	}
	// The placeholder password never verifies against any password a real person would type.
	for _, guess := range []string{"", "password", "alice", "pentester"} {
		if ok, _ := VerifyPassword(guess, acct.PasswordHash); ok {
			t.Fatalf("placeholder password hash verifies against %q", guess)
		}
	}
}

func TestCreateAccountRefusesInvalidInput(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name, email, displayName string
		role                     domain.UserRole
	}{
		{"empty email", "", "Alice", domain.UserRolePentester},
		{"empty display name", "alice@example.com", "", domain.UserRolePentester},
		{"invalid role", "alice@example.com", "Alice", domain.UserRole("client")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, _, err := CreateAccount(
				context.Background(), store, fastTestParams, testAuditActor(),
				c.email, c.displayName, c.role, now); !errors.Is(err, ErrIncompleteAccountInput) {
				t.Fatalf("err = %v, want ErrIncompleteAccountInput", err)
			}
		})
	}
}

func TestBeginThenConfirmAccountEnrollmentActivatesAccount(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	id, token, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	gotID, requiresTOTP, secret, uri, err := BeginAccountEnrollment(context.Background(), store, token, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	if gotID != id {
		t.Fatalf("BeginAccountEnrollment userID = %q, want %q", gotID, id)
	}
	if !requiresTOTP {
		t.Error("BeginAccountEnrollment requiresTOTP = false for a brand new, inactive account, want true")
	}
	if uri == "" {
		t.Error("BeginAccountEnrollment returned an empty provisioning URI")
	}

	code := GenerateTOTP(secret, now)
	recoveryCodes, err := ConfirmAccountEnrollment(context.Background(), store, testMasterIdentity(), fastTestParams, token, gotID, secret, code, "the invitee's own chosen password", now)
	if err != nil {
		t.Fatalf("ConfirmAccountEnrollment: %v", err)
	}
	if len(recoveryCodes) != defaultRecoveryCodeCount {
		t.Fatalf("len(recoveryCodes) = %d, want %d", len(recoveryCodes), defaultRecoveryCodeCount)
	}

	acct := store.accounts[id]
	if !acct.IsActive || !acct.TOTPEnabled {
		t.Fatalf("account not fully activated: IsActive=%v TOTPEnabled=%v", acct.IsActive, acct.TOTPEnabled)
	}
	ok, err := VerifyPassword("the invitee's own chosen password", acct.PasswordHash)
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if !ok {
		t.Fatal("the account's password hash does not verify against the password the invitee chose")
	}
}

// TestConfirmAccountEnrollmentEncryptsTOTPSecretForMaster is task C-02's own required proof #1,
// half of it: what ConfirmAccountEnrollment hands AccountStore.CompleteEnrollment for
// totp_secret_enc is age ciphertext, never the plaintext secret the invitee just scanned, and
// decrypting it against the same master identity recovers exactly that secret back.
func TestConfirmAccountEnrollmentEncryptsTOTPSecretForMaster(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	id, token, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, _, secret, _, err := BeginAccountEnrollment(context.Background(), store, token, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}

	code := GenerateTOTP(secret, now)
	if _, err := ConfirmAccountEnrollment(
		context.Background(), store, testMasterIdentity(), fastTestParams, token, id, secret, code, "a password", now,
	); err != nil {
		t.Fatalf("ConfirmAccountEnrollment: %v", err)
	}

	stored := store.accounts[id].TOTPSecret
	if string(stored) == string(secret) {
		t.Fatal("totp_secret_enc is the plaintext secret, want age ciphertext")
	}
	decrypted, err := crypto.DecryptForMaster(stored, testMasterIdentity())
	if err != nil {
		t.Fatalf("DecryptForMaster: %v", err)
	}
	if string(decrypted) != string(secret) {
		t.Error("decrypting the stored ciphertext does not recover the original secret")
	}
}

// TestConfirmAccountEnrollmentRejectsWrongMasterIdentity is task C-02's own required proof #2:
// decrypting totp_secret_enc with an identity other than the one it was encrypted to fails outright
// -- age's own authentication -- rather than returning garbage bytes VerifyTOTP might, by
// coincidence, accept.
func TestConfirmAccountEnrollmentRejectsWrongMasterIdentity(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	id, token, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, _, secret, _, err := BeginAccountEnrollment(context.Background(), store, token, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}

	code := GenerateTOTP(secret, now)
	if _, err := ConfirmAccountEnrollment(
		context.Background(), store, testMasterIdentity(), fastTestParams, token, id, secret, code, "a password", now,
	); err != nil {
		t.Fatalf("ConfirmAccountEnrollment: %v", err)
	}

	wrongMaster, err := crypto.GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("GenerateMasterIdentity: %v", err)
	}
	if _, err := crypto.DecryptForMaster(store.accounts[id].TOTPSecret, wrongMaster); err == nil {
		t.Fatal("DecryptForMaster with the wrong master identity succeeded, want an error")
	}
}

func TestBeginAccountEnrollmentRejectsExpiredToken(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	_, token, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	afterExpiry := now.Add(enrollmentTokenTTL + time.Minute)
	_, _, _, _, err = BeginAccountEnrollment(context.Background(), store, token, afterExpiry)
	if !errors.Is(err, ErrEnrollmentTokenInvalid) {
		t.Fatalf("err = %v, want ErrEnrollmentTokenInvalid", err)
	}
}

func TestBeginAccountEnrollmentRejectsUnknownToken(t *testing.T) {
	store := newFakeAccountStore()
	_, _, _, _, err := BeginAccountEnrollment(context.Background(), store, "not-a-real-token", time.Now())
	if !errors.Is(err, ErrEnrollmentTokenInvalid) {
		t.Fatalf("err = %v, want ErrEnrollmentTokenInvalid", err)
	}
}

// TestEnrollmentTokenCannotBeRedeemedTwice is the single-use property the new
// account_enrollment_token table exists to enforce: once ConfirmAccountEnrollment succeeds, the
// same token must not work again.
func TestEnrollmentTokenCannotBeRedeemedTwice(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, token, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, _, secret, _, err := BeginAccountEnrollment(context.Background(), store, token, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	code := GenerateTOTP(secret, now)
	if _, err := ConfirmAccountEnrollment(context.Background(), store, testMasterIdentity(), fastTestParams, token, id, secret, code, "first password", now); err != nil {
		t.Fatalf("first ConfirmAccountEnrollment: %v", err)
	}

	// Redeeming the same token again -- even with a freshly correct code -- is refused, because
	// BeginAccountEnrollment itself now refuses the used token.
	_, _, _, _, err = BeginAccountEnrollment(context.Background(), store, token, now)
	if !errors.Is(err, ErrEnrollmentTokenInvalid) {
		t.Fatalf("second BeginAccountEnrollment: err = %v, want ErrEnrollmentTokenInvalid", err)
	}
}

func TestConfirmAccountEnrollmentRejectsEmptyPassword(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, token, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, _, secret, _, err := BeginAccountEnrollment(context.Background(), store, token, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	code := GenerateTOTP(secret, now)

	if _, err := ConfirmAccountEnrollment(context.Background(), store, testMasterIdentity(), fastTestParams, token, id, secret, code, "", now); !errors.Is(err, ErrIncompleteAccountInput) {
		t.Fatalf("err = %v, want ErrIncompleteAccountInput", err)
	}
	if store.accounts[id].IsActive {
		t.Fatal("account is active despite an empty password")
	}
}

func TestConfirmAccountEnrollmentRejectsWrongCode(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, token, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, _, secret, _, err := BeginAccountEnrollment(context.Background(), store, token, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}

	if _, err := ConfirmAccountEnrollment(context.Background(), store, testMasterIdentity(), fastTestParams, token, id, secret, "000000", "a password", now); !errors.Is(err, ErrTOTPConfirmationFailed) {
		t.Fatalf("err = %v, want ErrTOTPConfirmationFailed", err)
	}
	if store.accounts[id].IsActive {
		t.Fatal("account is active despite a wrong TOTP code")
	}
}

func TestDeactivateAccountRevokesSessions(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, _, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	if err := DeactivateAccount(context.Background(), store, testAuditActor(), id); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}
	acct := store.accounts[id]
	if acct.IsActive {
		t.Error("account is still active after DeactivateAccount")
	}
	if !acct.SessionsRevoked {
		t.Error("DeactivateAccount did not revoke sessions")
	}
}

// TestResetSecondFactorDeactivatesAndIssuesNewToken is ADR 0009's lost-device flow, admin
// initiated: the account is deactivated and a fresh enrollment link is issued, exactly like a new
// invite.
func TestResetSecondFactorDeactivatesAndIssuesNewToken(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, firstToken, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, _, secret, _, err := BeginAccountEnrollment(context.Background(), store, firstToken, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	code := GenerateTOTP(secret, now)
	if _, err := ConfirmAccountEnrollment(context.Background(), store, testMasterIdentity(), fastTestParams, firstToken, id, secret, code, "original password", now); err != nil {
		t.Fatalf("ConfirmAccountEnrollment: %v", err)
	}
	if !store.accounts[id].IsActive {
		t.Fatal("test fixture assumption broken: account not active before reset")
	}

	newToken, err := ResetSecondFactor(context.Background(), store, testAuditActor(), id, now)
	if err != nil {
		t.Fatalf("ResetSecondFactor: %v", err)
	}
	if newToken == firstToken {
		t.Fatal("ResetSecondFactor returned the same token as the original enrollment")
	}

	acct := store.accounts[id]
	if acct.IsActive {
		t.Error("account is still active after ResetSecondFactor, want deactivated until re-enrolled")
	}
	if acct.TOTPEnabled {
		t.Error("TOTP is still marked enabled after ResetSecondFactor")
	}

	// The new token lets the person enroll again, ending up active once more.
	newID, _, newSecret, _, err := BeginAccountEnrollment(context.Background(), store, newToken, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment with reset token: %v", err)
	}
	if newID != id {
		t.Fatalf("reset token resolved to account %q, want %q", newID, id)
	}
	newCode := GenerateTOTP(newSecret, now)
	if _, err := ConfirmAccountEnrollment(context.Background(), store, testMasterIdentity(), fastTestParams, newToken, id, newSecret, newCode, "new password after reset", now); err != nil {
		t.Fatalf("ConfirmAccountEnrollment after reset: %v", err)
	}
	if !store.accounts[id].IsActive {
		t.Fatal("account is not active after completing enrollment with the reset token")
	}
}

// TestResetPasswordRevokesSessionsWithoutDeactivating is the same lost-credential shape
// ResetSecondFactor uses, minus deactivation: docs/security.md section 3.3's "toda sessão do
// usuário é invalidada em troca de senha" applies the instant the reset is issued, but a forgotten
// password does not make an otherwise-active, correctly-TOTP-enrolled account unusable the way a
// lost device does.
func TestResetPasswordRevokesSessionsWithoutDeactivating(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, firstToken, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"bob@example.com", "Bob", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, _, secret, _, err := BeginAccountEnrollment(context.Background(), store, firstToken, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	code := GenerateTOTP(secret, now)
	_, err = ConfirmAccountEnrollment(
		context.Background(), store, testMasterIdentity(), fastTestParams, firstToken, id, secret, code, "original password", now)
	if err != nil {
		t.Fatalf("ConfirmAccountEnrollment: %v", err)
	}

	resetToken, err := ResetPassword(context.Background(), store, id, "admin-1", now)
	if err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if resetToken == firstToken {
		t.Fatal("ResetPassword returned the same token as the original enrollment")
	}

	acct := store.accounts[id]
	if !acct.IsActive {
		t.Error("account was deactivated by ResetPassword, want it left active")
	}
	if !acct.TOTPEnabled {
		t.Error("TOTP was disabled by ResetPassword, want it left untouched")
	}
	if !acct.SessionsRevoked {
		t.Error("ResetPassword did not revoke sessions")
	}
}

// TestBeginAccountEnrollmentReportsNoTOTPNeededForAResetPasswordToken is task 9.22's own
// discriminator, tested at the auth-package level: a token ResetPassword issued names an account
// that is still active, so BeginAccountEnrollment must not ask the redemption page for a TOTP code
// at all -- doing so would force a person who never lost their authenticator app to set one up
// again just to change a password.
func TestBeginAccountEnrollmentReportsNoTOTPNeededForAResetPasswordToken(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, firstToken, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now,
	)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, _, secret, _, err := BeginAccountEnrollment(context.Background(), store, firstToken, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	code := GenerateTOTP(secret, now)
	if _, err := ConfirmAccountEnrollment(
		context.Background(), store, testMasterIdentity(), fastTestParams, firstToken, id, secret, code, "original password", now,
	); err != nil {
		t.Fatalf("ConfirmAccountEnrollment: %v", err)
	}

	resetToken, err := ResetPassword(context.Background(), store, id, "admin-1", now)
	if err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}

	gotID, requiresTOTP, secret, uri, err := BeginAccountEnrollment(context.Background(), store, resetToken, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment (reset token): %v", err)
	}
	if gotID != id {
		t.Fatalf("BeginAccountEnrollment userID = %q, want %q", gotID, id)
	}
	if requiresTOTP {
		t.Error("BeginAccountEnrollment requiresTOTP = true for a ResetPassword token, want false")
	}
	if secret != nil || uri != "" {
		t.Errorf("secret=%v uri=%q, want both empty when requiresTOTP is false", secret, uri)
	}
}

func TestConfirmPasswordResetUpdatesPassword(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, firstToken, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now,
	)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, _, secret, _, err := BeginAccountEnrollment(context.Background(), store, firstToken, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	code := GenerateTOTP(secret, now)
	if _, err := ConfirmAccountEnrollment(
		context.Background(), store, testMasterIdentity(), fastTestParams, firstToken, id, secret, code, "original password", now,
	); err != nil {
		t.Fatalf("ConfirmAccountEnrollment: %v", err)
	}
	originalSecret := store.accounts[id].TOTPSecret

	resetToken, err := ResetPassword(context.Background(), store, id, "admin-1", now)
	if err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}

	err = ConfirmPasswordReset(context.Background(), store, fastTestParams, resetToken, id, "the new password")
	if err != nil {
		t.Fatalf("ConfirmPasswordReset: %v", err)
	}

	acct := store.accounts[id]
	ok, err := VerifyPassword("the new password", acct.PasswordHash)
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if !ok {
		t.Fatal("the account's password hash does not verify against the new password")
	}
	if string(acct.TOTPSecret) != string(originalSecret) {
		t.Error("ConfirmPasswordReset changed the account's own TOTP secret, want it untouched")
	}
	if !acct.IsActive || !acct.TOTPEnabled {
		t.Errorf("IsActive=%v TOTPEnabled=%v, want both left true", acct.IsActive, acct.TOTPEnabled)
	}
}

func TestConfirmPasswordResetRejectsEmptyPassword(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, firstToken, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"alice@example.com", "Alice", domain.UserRolePentester, now,
	)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, _, secret, _, err := BeginAccountEnrollment(context.Background(), store, firstToken, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	code := GenerateTOTP(secret, now)
	if _, err := ConfirmAccountEnrollment(
		context.Background(), store, testMasterIdentity(), fastTestParams, firstToken, id, secret, code, "original password", now,
	); err != nil {
		t.Fatalf("ConfirmAccountEnrollment: %v", err)
	}

	resetToken, err := ResetPassword(context.Background(), store, id, "admin-1", now)
	if err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}

	err = ConfirmPasswordReset(context.Background(), store, fastTestParams, resetToken, id, "")
	if !errors.Is(err, ErrIncompleteAccountInput) {
		t.Fatalf("err = %v, want ErrIncompleteAccountInput", err)
	}
}

// ---------------------------------------------------------------------------------------------
// Portal account creation and enrollment (task 11.5)
// ---------------------------------------------------------------------------------------------

func TestCreatePortalAccountCreatesInactiveClientAccountWithPlaceholderPassword(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	id, token, err := CreatePortalAccount(context.Background(), store, testAuditActor(), fastTestParams,
		"carol@example.com", "Carol", "client-1", now)
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}
	if token == "" {
		t.Fatal("CreatePortalAccount returned an empty enrollment token")
	}

	acct := store.accounts[id]
	if acct.Kind != "client" || acct.ClientID != "client-1" {
		t.Errorf("Kind=%q ClientID=%q, want client, client-1", acct.Kind, acct.ClientID)
	}
	if acct.IsActive {
		t.Error("account is active immediately after CreatePortalAccount")
	}
	for _, guess := range []string{"", "password", "carol", "client-1"} {
		if ok, _ := VerifyPassword(guess, acct.PasswordHash); ok {
			t.Fatalf("placeholder password hash verifies against %q", guess)
		}
	}
}

func TestCreatePortalAccountRefusesInvalidInput(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name, email, displayName, clientID string
	}{
		{"empty email", "", "Carol", "client-1"},
		{"empty display name", "carol@example.com", "", "client-1"},
		{"empty client id", "carol@example.com", "Carol", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := CreatePortalAccount(
				context.Background(), store, testAuditActor(), fastTestParams, c.email, c.displayName, c.clientID, now)
			if !errors.Is(err, ErrIncompleteAccountInput) {
				t.Fatalf("err = %v, want ErrIncompleteAccountInput", err)
			}
		})
	}
}

func TestBeginThenConfirmPortalEnrollmentActivatesAccountWithoutTOTP(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	id, token, err := CreatePortalAccount(context.Background(), store, testAuditActor(), fastTestParams,
		"carol@example.com", "Carol", "client-1", now)
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}

	gotID, gotEmail, err := BeginPortalEnrollment(context.Background(), store, token, now)
	if err != nil {
		t.Fatalf("BeginPortalEnrollment: %v", err)
	}
	if gotID != id || gotEmail != "carol@example.com" {
		t.Fatalf("BeginPortalEnrollment = (%q, %q), want (%q, carol@example.com)", gotID, gotEmail, id)
	}

	if err := ConfirmPortalEnrollment(context.Background(), store, fastTestParams, token, id, "a real password"); err != nil {
		t.Fatalf("ConfirmPortalEnrollment: %v", err)
	}

	acct := store.accounts[id]
	if !acct.IsActive {
		t.Error("account is not active after ConfirmPortalEnrollment")
	}
	if acct.TOTPEnabled || acct.TOTPSecret != nil {
		t.Errorf("TOTPEnabled=%v TOTPSecret=%v, want both left untouched (client accounts never get TOTP here)", acct.TOTPEnabled, acct.TOTPSecret)
	}
	if ok, _ := VerifyPassword("a real password", acct.PasswordHash); !ok {
		t.Fatal("the account's password hash does not verify against the chosen password")
	}
}

func TestBeginPortalEnrollmentRejectsAnInternalAccountToken(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	_, token, err := CreateAccount(
		context.Background(), store, fastTestParams, testAuditActor(),
		"dave@example.com", "Dave", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	_, _, err = BeginPortalEnrollment(context.Background(), store, token, now)
	if !errors.Is(err, ErrEnrollmentTokenInvalid) {
		t.Fatalf("BeginPortalEnrollment(internal token): err = %v, want ErrEnrollmentTokenInvalid", err)
	}
}

func TestBeginPortalEnrollmentRejectsUnknownExpiredOrUsedToken(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	if _, _, err := BeginPortalEnrollment(context.Background(), store, "no-such-token", now); !errors.Is(err, ErrEnrollmentTokenInvalid) {
		t.Fatalf("unknown token: err = %v, want ErrEnrollmentTokenInvalid", err)
	}

	id, token, err := CreatePortalAccount(context.Background(), store, testAuditActor(), fastTestParams,
		"carol@example.com", "Carol", "client-1", now)
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}
	if err := ConfirmPortalEnrollment(context.Background(), store, fastTestParams, token, id, "a real password"); err != nil {
		t.Fatalf("ConfirmPortalEnrollment: %v", err)
	}
	if _, _, err := BeginPortalEnrollment(context.Background(), store, token, now); !errors.Is(err, ErrEnrollmentTokenInvalid) {
		t.Fatalf("already used token: err = %v, want ErrEnrollmentTokenInvalid", err)
	}

	farPast := now.Add(-100 * time.Hour) // expiresAt = farPast + enrollmentTokenTTL (72h), still before now.
	_, expiredToken, err := CreatePortalAccount(
		context.Background(), store, testAuditActor(), fastTestParams, "erin@example.com", "Erin", "client-1", farPast)
	if err != nil {
		t.Fatalf("CreatePortalAccount (expired): %v", err)
	}
	if _, _, err := BeginPortalEnrollment(context.Background(), store, expiredToken, now); !errors.Is(err, ErrEnrollmentTokenInvalid) {
		t.Fatalf("expired token: err = %v, want ErrEnrollmentTokenInvalid", err)
	}
}

func TestConfirmPortalEnrollmentRejectsEmptyPassword(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	id, token, err := CreatePortalAccount(context.Background(), store, testAuditActor(), fastTestParams,
		"carol@example.com", "Carol", "client-1", now)
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}

	err = ConfirmPortalEnrollment(context.Background(), store, fastTestParams, token, id, "")
	if !errors.Is(err, ErrIncompleteAccountInput) {
		t.Fatalf("err = %v, want ErrIncompleteAccountInput", err)
	}
}
