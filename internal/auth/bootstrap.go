// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mentesan/peart/internal/crypto"
)

// bootstrapIssuer is the otpauth:// issuer name for the very first administrator's TOTP enrolment.
// Configuration wiring to make this the installation's own display name does not exist yet
// (internal/config is still a stub); "PEART" is what every other installation's first admin sees
// until that lands.
const bootstrapIssuer = "PEART"

// AdminAccountStore is what the first-boot flow needs from persistence: whether an administrator
// already exists, and the two writes bootstrap performs. internal/store implements this against
// user_account once account persistence exists; tests in this package use an in-memory fake, which
// is what actually makes the reload-mid-flow safety property below testable at all -- it depends on
// state surviving between two separate calls, not on the shape of any single function's return
// value.
type AdminAccountStore interface {
	// HasAdminAccount reports whether any internal account already exists, active or not. Even an
	// inactive, half-enrolled admin from an interrupted attempt counts: this is what stops
	// StartAdminEnrollment from ever running twice and either violating email uniqueness or quietly
	// creating a second privileged account nobody asked for. Resuming an interrupted enrollment,
	// rather than the operator being stuck once this reports true, is not something this file
	// solves; see the package's task report.
	HasAdminAccount(ctx context.Context) (bool, error)

	// CreateInactiveAdmin inserts a new internal admin account with is_active = 0 and
	// totp_enabled = 0. user_account's own CHECK accepts this shape specifically -- an internal
	// account only has to have TOTP enabled while it is active -- which is what makes "enrollment
	// started but not finished" a real, valid row instead of needing a separate staging table.
	// Returns the new account's id.
	CreateInactiveAdmin(ctx context.Context, email, displayName, passwordHash string) (id string, err error)

	// ActivateAdminWithTOTP is the single write that finishes enrollment: it sets totp_secret_enc to
	// secret exactly as given, totp_enabled = 1, is_active = 1, and every recovery_code row from
	// recoveryCodeHashes, together. Nothing about the account is queryable as active before this
	// call returns successfully, and nothing after it needs a second write to be fully enrolled.
	//
	// secret arrives already encrypted against the installation master identity (ConfirmAdminEnrollment,
	// task C-02): the encryption happens in this package, on the internal-only enrollment path, never
	// in internal/store, which is shared with the portal and must stay agnostic to bytes it cannot
	// itself decrypt (the portal never holds the master identity, ADR 0007). An implementation of
	// this interface writes secret exactly as given, with no crypto awareness of its own.
	ActivateAdminWithTOTP(ctx context.Context, id string, secret []byte, recoveryCodeHashes []string) error
}

var (
	// ErrAdminAlreadyExists means HasAdminAccount already reported true. docs/ux-flows.md section
	// 3's gatilho is "sem administrador"; once one exists, first-boot is over, and a further "create
	// the admin" attempt would either violate email uniqueness or create a second privileged account
	// nobody asked for.
	ErrAdminAlreadyExists = errors.New("auth: an administrator account already exists")

	// ErrIncompleteAdminEnrollment means email, displayName or password was empty.
	ErrIncompleteAdminEnrollment = errors.New("auth: admin enrollment is missing a required field")

	// ErrTOTPConfirmationFailed means the code presented did not verify against the secret just
	// generated. docs/ux-flows.md section 3: "Código TOTP inválido mantém a etapa e não cria a
	// conta" -- ActivateAdminWithTOTP is never called on a wrong code, so the account this leaves
	// behind is exactly the same inactive row StartAdminEnrollment created, unchanged.
	ErrTOTPConfirmationFailed = errors.New("auth: totp confirmation code did not verify")
)

// StartAdminEnrollment is docs/ux-flows.md section 3 steps 1 through 3's beginning: it refuses
// outright if an administrator already exists, then creates the very first one, inactive, with a
// freshly generated TOTP secret ready to enrol. email, displayName and password are exactly what
// step 2's form collects.
//
// The returned secret is not persisted by this function. Encrypting it and storing it is
// ConfirmAdminEnrollment's job, once the operator has actually proven -- by typing back a valid
// code -- that they can generate codes from it; a secret nobody has confirmed working yet is not
// worth persisting as though it were.
func StartAdminEnrollment(ctx context.Context, store AdminAccountStore, params PasswordParams, email, displayName, password string) (accountID string, secret []byte, provisioningURI string, err error) {
	if email == "" || displayName == "" || password == "" {
		return "", nil, "", ErrIncompleteAdminEnrollment
	}

	exists, err := store.HasAdminAccount(ctx)
	if err != nil {
		return "", nil, "", fmt.Errorf("auth: start admin enrollment: %w", err)
	}
	if exists {
		return "", nil, "", ErrAdminAlreadyExists
	}

	passwordHash, err := HashPassword(password, params)
	if err != nil {
		return "", nil, "", fmt.Errorf("auth: start admin enrollment: %w", err)
	}

	accountID, err = store.CreateInactiveAdmin(ctx, email, displayName, passwordHash)
	if err != nil {
		return "", nil, "", fmt.Errorf("auth: start admin enrollment: %w", err)
	}

	secret, err = GenerateTOTPSecret()
	if err != nil {
		return "", nil, "", fmt.Errorf("auth: start admin enrollment: %w", err)
	}
	return accountID, secret, ProvisioningURI(secret, bootstrapIssuer, email), nil
}

// ConfirmAdminEnrollment verifies code against secret at now and, only if it matches, finishes
// enrollment: it generates a fresh batch of recovery codes -- docs/ux-flows.md section 3 step 4's
// one-time display -- encrypts secret against master (task C-02, docs/security.md section 3.2's
// "segredo cifrado em repouso com a chave mestra"), and calls AdminAccountStore.ActivateAdminWithTOTP
// with everything needed to write totp_secret_enc, totp_enabled, is_active and every recovery_code
// row together, in whatever single transaction the real implementation uses. A wrong code returns
// ErrTOTPConfirmationFailed without calling ActivateAdminWithTOTP at all, leaving the account exactly
// as inactive as StartAdminEnrollment left it.
//
// This ordering -- generate and verify first, write once, activation as the very last operation --
// is what TestReloadMidFlowNeverLeavesActiveAccountWithoutSecondFactor exists to check: whatever
// happens between StartAdminEnrollment and a successful call here (the operator closing the tab,
// the process restarting), there is no intermediate persisted state where the account is active but
// lacks TOTP, because activating and enabling TOTP are the same write.
func ConfirmAdminEnrollment(
	ctx context.Context, store AdminAccountStore, master *crypto.MasterIdentity, accountID string, secret []byte, code string, now time.Time,
) ([]string, error) {
	if _, ok := VerifyTOTP(secret, code, now, 0); !ok {
		return nil, ErrTOTPConfirmationFailed
	}

	encSecret, err := crypto.EncryptForMaster(secret, master)
	if err != nil {
		return nil, fmt.Errorf("auth: confirm admin enrollment: %w", err)
	}

	recoveryCodes := make([]string, defaultRecoveryCodeCount)
	hashes := make([]string, defaultRecoveryCodeCount)
	for i := range recoveryCodes {
		rc, err := GenerateRecoveryCode()
		if err != nil {
			return nil, fmt.Errorf("auth: confirm admin enrollment: %w", err)
		}
		recoveryCodes[i] = rc
		hashes[i] = HashRecoveryCode(rc)
	}

	if err := store.ActivateAdminWithTOTP(ctx, accountID, encSecret, hashes); err != nil {
		return nil, fmt.Errorf("auth: confirm admin enrollment: %w", err)
	}
	return recoveryCodes, nil
}
