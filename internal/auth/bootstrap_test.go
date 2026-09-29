// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

type fakeAdminAccount struct {
	Email, DisplayName, PasswordHash string
	IsActive, TOTPEnabled            bool
	TOTPSecret                       []byte
	RecoveryCodeHashes               []string
}

type fakeAdminAccountStore struct {
	accounts map[string]*fakeAdminAccount
}

func newFakeAdminAccountStore() *fakeAdminAccountStore {
	return &fakeAdminAccountStore{accounts: map[string]*fakeAdminAccount{}}
}

func (f *fakeAdminAccountStore) HasAdminAccount(context.Context) (bool, error) {
	return len(f.accounts) > 0, nil
}

func (f *fakeAdminAccountStore) CreateInactiveAdmin(_ context.Context, email, displayName, passwordHash string) (string, error) {
	id := fmt.Sprintf("acct-%d", len(f.accounts)+1)
	f.accounts[id] = &fakeAdminAccount{Email: email, DisplayName: displayName, PasswordHash: passwordHash}
	return id, nil
}

func (f *fakeAdminAccountStore) ActivateAdminWithTOTP(_ context.Context, id string, secret []byte, recoveryCodeHashes []string) error {
	a, ok := f.accounts[id]
	if !ok {
		return ErrNotFoundFake
	}
	a.TOTPSecret = secret
	a.TOTPEnabled = true
	a.IsActive = true
	a.RecoveryCodeHashes = recoveryCodeHashes
	return nil
}

// ErrNotFoundFake is the fake store's own not-found error; internal/store's real implementation
// will have its own, unrelated to this test double.
var ErrNotFoundFake = errors.New("fake: account not found")

func TestStartAdminEnrollmentCreatesInactiveAccountWithTOTPSecret(t *testing.T) {
	store := newFakeAdminAccountStore()

	id, secret, uri, err := StartAdminEnrollment(context.Background(), store, fastTestParams, "admin@example.com", "Admin", "correct horse battery staple")
	if err != nil {
		t.Fatalf("StartAdminEnrollment: %v", err)
	}
	if len(secret) != totpSecretBytes {
		t.Errorf("secret length = %d, want %d", len(secret), totpSecretBytes)
	}
	if !strings.Contains(uri, "otpauth://totp/") {
		t.Errorf("provisioningURI = %q, want an otpauth URI", uri)
	}

	acct, ok := store.accounts[id]
	if !ok {
		t.Fatalf("no account stored under id %q", id)
	}
	if acct.IsActive {
		t.Error("account is active immediately after StartAdminEnrollment, want inactive until TOTP confirmed")
	}
	if acct.TOTPEnabled {
		t.Error("TOTP is enabled immediately after StartAdminEnrollment")
	}
}

func TestStartAdminEnrollmentRefusesWhenAdminAlreadyExists(t *testing.T) {
	store := newFakeAdminAccountStore()
	if _, _, _, err := StartAdminEnrollment(context.Background(), store, fastTestParams, "admin@example.com", "Admin", "correct horse battery staple"); err != nil {
		t.Fatalf("first StartAdminEnrollment: %v", err)
	}

	_, _, _, err := StartAdminEnrollment(context.Background(), store, fastTestParams, "second@example.com", "Second", "another password entirely")
	if !errors.Is(err, ErrAdminAlreadyExists) {
		t.Fatalf("second StartAdminEnrollment: err = %v, want ErrAdminAlreadyExists", err)
	}
}

func TestStartAdminEnrollmentRefusesIncompleteInput(t *testing.T) {
	store := newFakeAdminAccountStore()
	cases := []struct {
		name, email, displayName, password string
	}{
		{"empty email", "", "Admin", "correct horse battery staple"},
		{"empty display name", "admin@example.com", "", "correct horse battery staple"},
		{"empty password", "admin@example.com", "Admin", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, _, _, err := StartAdminEnrollment(context.Background(), store, fastTestParams, c.email, c.displayName, c.password); !errors.Is(err, ErrIncompleteAdminEnrollment) {
				t.Fatalf("err = %v, want ErrIncompleteAdminEnrollment", err)
			}
		})
	}
}

func TestConfirmAdminEnrollmentActivatesAccountAndReturnsRecoveryCodes(t *testing.T) {
	store := newFakeAdminAccountStore()
	id, secret, _, err := StartAdminEnrollment(context.Background(), store, fastTestParams, "admin@example.com", "Admin", "correct horse battery staple")
	if err != nil {
		t.Fatalf("StartAdminEnrollment: %v", err)
	}

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	code := GenerateTOTP(secret, now)

	recoveryCodes, err := ConfirmAdminEnrollment(context.Background(), store, testMasterIdentity(), id, secret, code, now)
	if err != nil {
		t.Fatalf("ConfirmAdminEnrollment: %v", err)
	}
	if len(recoveryCodes) != defaultRecoveryCodeCount {
		t.Fatalf("len(recoveryCodes) = %d, want %d", len(recoveryCodes), defaultRecoveryCodeCount)
	}

	acct := store.accounts[id]
	if !acct.IsActive {
		t.Error("account is not active after a successful ConfirmAdminEnrollment")
	}
	if !acct.TOTPEnabled {
		t.Error("TOTP is not enabled after a successful ConfirmAdminEnrollment")
	}
	if len(acct.RecoveryCodeHashes) != defaultRecoveryCodeCount {
		t.Fatalf("stored recovery code hashes = %d, want %d", len(acct.RecoveryCodeHashes), defaultRecoveryCodeCount)
	}
	// The returned plaintext codes actually match the stored hashes.
	for _, rc := range recoveryCodes {
		matched := false
		for _, h := range acct.RecoveryCodeHashes {
			if RecoveryCodeMatches(rc, h) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("returned recovery code %q does not match any stored hash", rc)
		}
	}
}

func TestConfirmAdminEnrollmentRejectsWrongCodeAndLeavesAccountInactive(t *testing.T) {
	store := newFakeAdminAccountStore()
	id, secret, _, err := StartAdminEnrollment(context.Background(), store, fastTestParams, "admin@example.com", "Admin", "correct horse battery staple")
	if err != nil {
		t.Fatalf("StartAdminEnrollment: %v", err)
	}

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	_, err = ConfirmAdminEnrollment(context.Background(), store, testMasterIdentity(), id, secret, "000000", now)
	if !errors.Is(err, ErrTOTPConfirmationFailed) {
		t.Fatalf("err = %v, want ErrTOTPConfirmationFailed", err)
	}

	acct := store.accounts[id]
	if acct.IsActive || acct.TOTPEnabled {
		t.Fatal("a wrong TOTP code left the account active or TOTP-enabled, want unchanged")
	}
}

// TestReloadMidFlowNeverLeavesActiveAccountWithoutSecondFactor is the task's first required
// property: simulate the browser closing (or crashing, or the operator simply never coming back)
// right after StartAdminEnrollment, before ConfirmAdminEnrollment is ever called. The only
// persisted state is the row CreateInactiveAdmin wrote; this checks it directly, the way a
// reloaded page's very next request -- fetching whether an admin exists yet -- would see it.
func TestReloadMidFlowNeverLeavesActiveAccountWithoutSecondFactor(t *testing.T) {
	store := newFakeAdminAccountStore()
	id, _, _, err := StartAdminEnrollment(context.Background(), store, fastTestParams, "admin@example.com", "Admin", "correct horse battery staple")
	if err != nil {
		t.Fatalf("StartAdminEnrollment: %v", err)
	}

	// "Reload": nothing else happens. ConfirmAdminEnrollment is never called.
	acct, ok := store.accounts[id]
	if !ok {
		t.Fatal("no account exists after the interrupted attempt")
	}
	if acct.IsActive {
		t.Fatal("account is active despite TOTP never having been confirmed, want inactive")
	}
	if acct.TOTPEnabled {
		t.Fatal("TOTP is marked enabled despite never having been confirmed")
	}
	if len(acct.RecoveryCodeHashes) != 0 {
		t.Fatal("recovery codes exist despite enrollment never having completed")
	}
}

// TestStartAdminEnrollmentUsesSubmittedPasswordNotAHardcodedDefault is the task's second required
// property, checked behaviorally: the stored password hash must verify against the password the
// caller actually submitted and against no common default credential, proving that no code path
// substitutes a fixed value regardless of input.
func TestStartAdminEnrollmentUsesSubmittedPasswordNotAHardcodedDefault(t *testing.T) {
	store := newFakeAdminAccountStore()
	const submitted = "a genuinely random operator-chosen passphrase"

	id, _, _, err := StartAdminEnrollment(context.Background(), store, fastTestParams, "admin@example.com", "Admin", submitted)
	if err != nil {
		t.Fatalf("StartAdminEnrollment: %v", err)
	}

	hash := store.accounts[id].PasswordHash
	ok, err := VerifyPassword(submitted, hash)
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if !ok {
		t.Fatal("the stored hash does not verify against the password that was actually submitted")
	}

	for _, guess := range []string{"admin", "password", "changeme", "admin123", "letmein", ""} {
		if guess == submitted {
			continue
		}
		if ok, _ := VerifyPassword(guess, hash); ok {
			t.Fatalf("the stored hash verifies against common default credential %q", guess)
		}
	}
}

// TestBootstrapSourceContainsNoHardcodedCredentialLiteral is a mechanical guard, in the same spirit
// as this codebase's other source-scanning tests (e.g. store's verification_status writer check):
// it greps this package's own non-test source for literal strings that would be a default
// credential if they ever showed up as a value instead of as documentation or a test fixture.
func TestBootstrapSourceContainsNoHardcodedCredentialLiteral(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}

	suspicious := []string{"admin123", "changeme", "letmein", "\"admin\"", "\"password\""}
	for _, f := range files {
		if f.IsDir() || strings.HasSuffix(f.Name(), "_test.go") || !strings.HasSuffix(f.Name(), ".go") {
			continue
		}
		data, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatalf("read %s: %v", f.Name(), err)
		}
		lower := strings.ToLower(string(data))
		for _, s := range suspicious {
			if strings.Contains(lower, strings.ToLower(s)) {
				t.Errorf("%s contains the suspicious literal %q, want no hardcoded default credential anywhere in this package's source", f.Name(), s)
			}
		}
	}
}
