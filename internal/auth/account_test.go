package auth

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

type fakeAccount struct {
	Email, DisplayName, PasswordHash string
	Role                             domain.UserRole
	IsActive, TOTPEnabled            bool
	TOTPSecret                       []byte
	RecoveryCodeHashes               []string
	SessionsRevoked                  bool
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

func (f *fakeAccountStore) CreateInternalAccount(_ context.Context, email, displayName string, role domain.UserRole, placeholderPasswordHash, tokenHash string, expiresAt time.Time) (string, error) {
	id := fmt.Sprintf("acct-%d", len(f.accounts)+1)
	f.accounts[id] = &fakeAccount{Email: email, DisplayName: displayName, Role: role, PasswordHash: placeholderPasswordHash}
	f.tokens = append(f.tokens, &fakeToken{UserID: id, TokenHash: tokenHash, ExpiresAt: expiresAt})
	return id, nil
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

func (f *fakeAccountStore) LookupEnrollmentToken(_ context.Context, tokenHash string) (userID, email string, expiresAt time.Time, used bool, err error) {
	tok, err := f.findToken(tokenHash)
	if err != nil {
		return "", "", time.Time{}, false, err
	}
	acct := f.accounts[tok.UserID]
	return tok.UserID, acct.Email, tok.ExpiresAt, tok.Used, nil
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

func (f *fakeAccountStore) ListAccounts(context.Context) ([]Account, error) {
	var out []Account
	for id, a := range f.accounts {
		out = append(out, Account{ID: id, Email: a.Email, DisplayName: a.DisplayName, Role: a.Role, IsActive: a.IsActive, TOTPEnabled: a.TOTPEnabled})
	}
	return out, nil
}

func (f *fakeAccountStore) DeactivateAccount(_ context.Context, userID string) error {
	acct, ok := f.accounts[userID]
	if !ok {
		return errFakeTokenNotFound
	}
	acct.IsActive = false
	acct.SessionsRevoked = true
	return nil
}

func (f *fakeAccountStore) ResetSecondFactor(_ context.Context, userID, newTokenHash string, expiresAt time.Time) error {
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

func TestCreateAccountCreatesInactiveAccountWithPlaceholderPassword(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	id, token, err := CreateAccount(context.Background(), store, fastTestParams, "alice@example.com", "Alice", domain.UserRolePentester, now)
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
			if _, _, err := CreateAccount(context.Background(), store, fastTestParams, c.email, c.displayName, c.role, now); !errors.Is(err, ErrIncompleteAccountInput) {
				t.Fatalf("err = %v, want ErrIncompleteAccountInput", err)
			}
		})
	}
}

func TestBeginThenConfirmAccountEnrollmentActivatesAccount(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	id, token, err := CreateAccount(context.Background(), store, fastTestParams, "alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	gotID, secret, uri, err := BeginAccountEnrollment(context.Background(), store, token, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	if gotID != id {
		t.Fatalf("BeginAccountEnrollment userID = %q, want %q", gotID, id)
	}
	if uri == "" {
		t.Error("BeginAccountEnrollment returned an empty provisioning URI")
	}

	code := GenerateTOTP(secret, now)
	recoveryCodes, err := ConfirmAccountEnrollment(context.Background(), store, fastTestParams, token, gotID, secret, code, "the invitee's own chosen password", now)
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

func TestBeginAccountEnrollmentRejectsExpiredToken(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	_, token, err := CreateAccount(context.Background(), store, fastTestParams, "alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	afterExpiry := now.Add(enrollmentTokenTTL + time.Minute)
	if _, _, _, err := BeginAccountEnrollment(context.Background(), store, token, afterExpiry); !errors.Is(err, ErrEnrollmentTokenInvalid) {
		t.Fatalf("err = %v, want ErrEnrollmentTokenInvalid", err)
	}
}

func TestBeginAccountEnrollmentRejectsUnknownToken(t *testing.T) {
	store := newFakeAccountStore()
	if _, _, _, err := BeginAccountEnrollment(context.Background(), store, "not-a-real-token", time.Now()); !errors.Is(err, ErrEnrollmentTokenInvalid) {
		t.Fatalf("err = %v, want ErrEnrollmentTokenInvalid", err)
	}
}

// TestEnrollmentTokenCannotBeRedeemedTwice is the single-use property the new
// account_enrollment_token table exists to enforce: once ConfirmAccountEnrollment succeeds, the
// same token must not work again.
func TestEnrollmentTokenCannotBeRedeemedTwice(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, token, err := CreateAccount(context.Background(), store, fastTestParams, "alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, secret, _, err := BeginAccountEnrollment(context.Background(), store, token, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	code := GenerateTOTP(secret, now)
	if _, err := ConfirmAccountEnrollment(context.Background(), store, fastTestParams, token, id, secret, code, "first password", now); err != nil {
		t.Fatalf("first ConfirmAccountEnrollment: %v", err)
	}

	// Redeeming the same token again -- even with a freshly correct code -- is refused, because
	// BeginAccountEnrollment itself now refuses the used token.
	if _, _, _, err := BeginAccountEnrollment(context.Background(), store, token, now); !errors.Is(err, ErrEnrollmentTokenInvalid) {
		t.Fatalf("second BeginAccountEnrollment: err = %v, want ErrEnrollmentTokenInvalid", err)
	}
}

func TestConfirmAccountEnrollmentRejectsEmptyPassword(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, token, err := CreateAccount(context.Background(), store, fastTestParams, "alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, secret, _, err := BeginAccountEnrollment(context.Background(), store, token, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	code := GenerateTOTP(secret, now)

	if _, err := ConfirmAccountEnrollment(context.Background(), store, fastTestParams, token, id, secret, code, "", now); !errors.Is(err, ErrIncompleteAccountInput) {
		t.Fatalf("err = %v, want ErrIncompleteAccountInput", err)
	}
	if store.accounts[id].IsActive {
		t.Fatal("account is active despite an empty password")
	}
}

func TestConfirmAccountEnrollmentRejectsWrongCode(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, token, err := CreateAccount(context.Background(), store, fastTestParams, "alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, secret, _, err := BeginAccountEnrollment(context.Background(), store, token, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}

	if _, err := ConfirmAccountEnrollment(context.Background(), store, fastTestParams, token, id, secret, "000000", "a password", now); !errors.Is(err, ErrTOTPConfirmationFailed) {
		t.Fatalf("err = %v, want ErrTOTPConfirmationFailed", err)
	}
	if store.accounts[id].IsActive {
		t.Fatal("account is active despite a wrong TOTP code")
	}
}

func TestDeactivateAccountRevokesSessions(t *testing.T) {
	store := newFakeAccountStore()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	id, _, err := CreateAccount(context.Background(), store, fastTestParams, "alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	if err := DeactivateAccount(context.Background(), store, id); err != nil {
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
	id, firstToken, err := CreateAccount(context.Background(), store, fastTestParams, "alice@example.com", "Alice", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, secret, _, err := BeginAccountEnrollment(context.Background(), store, firstToken, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	code := GenerateTOTP(secret, now)
	if _, err := ConfirmAccountEnrollment(context.Background(), store, fastTestParams, firstToken, id, secret, code, "original password", now); err != nil {
		t.Fatalf("ConfirmAccountEnrollment: %v", err)
	}
	if !store.accounts[id].IsActive {
		t.Fatal("test fixture assumption broken: account not active before reset")
	}

	newToken, err := ResetSecondFactor(context.Background(), store, id, now)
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
	newID, newSecret, _, err := BeginAccountEnrollment(context.Background(), store, newToken, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment with reset token: %v", err)
	}
	if newID != id {
		t.Fatalf("reset token resolved to account %q, want %q", newID, id)
	}
	newCode := GenerateTOTP(newSecret, now)
	if _, err := ConfirmAccountEnrollment(context.Background(), store, fastTestParams, newToken, id, newSecret, newCode, "new password after reset", now); err != nil {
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
		context.Background(), store, fastTestParams, "bob@example.com", "Bob", domain.UserRolePentester, now)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	_, secret, _, err := BeginAccountEnrollment(context.Background(), store, firstToken, now)
	if err != nil {
		t.Fatalf("BeginAccountEnrollment: %v", err)
	}
	code := GenerateTOTP(secret, now)
	_, err = ConfirmAccountEnrollment(
		context.Background(), store, fastTestParams, firstToken, id, secret, code, "original password", now)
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
