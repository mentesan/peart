// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // HMAC-SHA1 is RFC 6238's own default algorithm, not a hash used alone
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// totpSecretBytes is 160 bits (20 bytes), RFC 4226's recommended HOTP secret length and what every
// major authenticator app (Google Authenticator, Authy, 1Password) assumes when scanning a
// provisioning QR code.
const totpSecretBytes = 20

// totpDigits is the code length this package generates and verifies. RFC 6238 allows other
// lengths; 6 is what every widely deployed authenticator app displays.
const totpDigits = 6

// totpStep is RFC 6238's time step, docs/security.md section 3.2's explicit "passo de 30 segundos."
const totpStep = 30 * time.Second

// GenerateTOTPSecret returns a new random 160-bit TOTP secret from crypto/rand. This function only
// ever produces plaintext bytes; encrypting it for storage in user_account.totp_secret_enc is the
// caller's job, and only for an internal account (ConfirmAdminEnrollment, ConfirmAccountEnrollment,
// task C-02, docs/security.md section 3.2 and ADR 0009): the installation master identity encrypts
// it via crypto.EncryptForMaster. A portal (client) account's own secret is never encrypted this
// way -- the portal does not hold the master identity by design, ADR 0007 -- and stays in claro, an
// asymmetry ADR 0009 now documents rather than a gap.
func GenerateTOTPSecret() ([]byte, error) {
	secret := make([]byte, totpSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("auth: generate totp secret: %w", err)
	}
	return secret, nil
}

// ProvisioningURI returns the otpauth:// URI an authenticator app scans (as a QR code) or accepts
// pasted to enrol secret for accountName under issuer, in the key URI format Google Authenticator
// originated and every other authenticator app now also reads.
func ProvisioningURI(secret []byte, issuer, accountName string) string {
	label := issuer + ":" + accountName
	u := url.URL{
		Scheme: "otpauth",
		Host:   "totp",
		Path:   "/" + label,
	}
	q := url.Values{}
	q.Set("secret", base32Encode(secret))
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprintf("%d", totpDigits))
	q.Set("period", fmt.Sprintf("%d", int(totpStep.Seconds())))
	u.RawQuery = q.Encode()
	return u.String()
}

func base32Encode(secret []byte) string {
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
}

// GenerateTOTP returns the current RFC 6238 code for secret at t. It exists mainly for tests and
// for whatever administrative tooling needs to display "what code should the app be showing right
// now" during support; normal verification is VerifyTOTP, not this.
func GenerateTOTP(secret []byte, t time.Time) string {
	return hotp(secret, totpCounter(t), totpDigits)
}

func totpCounter(t time.Time) int64 {
	return t.Unix() / int64(totpStep.Seconds())
}

// hotp implements RFC 4226 section 5.3's dynamic truncation over HMAC-SHA1(secret, counter),
// exactly what RFC 6238 layers a time based counter on top of. This is a direct, small
// implementation against the RFC's own pseudocode rather than a dependency: the algorithm is fully
// specified, has official test vectors (RFC 6238 Appendix B, which TestGenerateTOTPMatchesRFC6238TestVector
// checks this implementation against directly), and has none of the subtle chaining or nonce reuse
// pitfalls that make CLAUDE.md prefer a reviewed library for constructions like AES-GCM streaming or
// Argon2id.
func hotp(secret []byte, counter int64, digits int) string {
	// G115 false positive: counter is totpCounter's own t.Unix()/totpStep -- negative only if the
	// system clock reads before 1970, a misconfiguration this package has no business defending
	// against, not an attacker-controlled input.
	var counterBytes [8]byte
	binary.BigEndian.PutUint64(counterBytes[:], uint64(counter)) //nolint:gosec

	mac := hmac.New(sha1.New, secret)
	mac.Write(counterBytes[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	truncated := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff

	mod := uint32(1)
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, truncated%mod)
}

// VerifyTOTP checks code against secret at time t, tolerating the previous 30 second window in
// addition to the current one -- docs/security.md section 3.2's "tolerância de uma janela" -- to
// absorb normal clock drift and the time a person takes to type six digits, without accepting a
// code from the future.
//
// lastAcceptedCounter is the counter value most recently accepted for this account, 0 if none yet;
// any counter at or before it is refused even if the code is otherwise correct, because RFC 6238
// does not defend against replaying a code that is still within its valid window by itself. A
// successful call returns the counter that matched; the caller persists it as the new
// lastAcceptedCounter (internal/store's job, once account persistence exists -- this package holds
// no state of its own), so the identical code presented again, even a second later, is refused. See
// TestVerifyTOTPRejectsReusedCodeAndAcceptsPreviousWindowExactlyOnce.
func VerifyTOTP(secret []byte, code string, t time.Time, lastAcceptedCounter int64) (acceptedCounter int64, ok bool) {
	current := totpCounter(t)
	for _, counter := range [2]int64{current, current - 1} {
		if counter <= lastAcceptedCounter {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(code), []byte(hotp(secret, counter, totpDigits))) == 1 {
			return counter, true
		}
	}
	return 0, false
}

// recoveryCodeBytes is 10 random bytes (80 bits), base32 encoded to 16 characters: short enough to
// type from a printed sheet, long enough that guessing one is not a realistic attack even limited
// only by ordinary request overhead, let alone the rate limiting task 4.4 adds on top.
const recoveryCodeBytes = 10

// defaultRecoveryCodeCount is how many codes EnrollTOTP issues. Ten is the common convention (GitHub,
// Google): enough that losing a few to normal use over the life of an account does not itself force
// a re-enrolment, without printing an unwieldy sheet.
const defaultRecoveryCodeCount = 10

// GenerateRecoveryCode returns one new random recovery code: 10 random bytes, base32 encoded to 16
// characters with no padding, formatted "XXXXXXXX-XXXXXXXX" for readability on a printed sheet.
// Callers needing a full set for enrolment use EnrollTOTP.
func GenerateRecoveryCode() (string, error) {
	buf := make([]byte, recoveryCodeBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: generate recovery code: %w", err)
	}
	encoded := base32Encode(buf)
	mid := len(encoded) / 2
	return encoded[:mid] + "-" + encoded[mid:], nil
}

// HashRecoveryCode returns the hex SHA-256 of code: recovery_code.code_hash's stored form. A
// recovery code, like a session token, already carries enough of its own entropy that a fast,
// deterministic hash is the right tool, not Argon2id; see HashSessionToken's comment for the same
// reasoning.
func HashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte(strings.ToUpper(code)))
	return hex.EncodeToString(sum[:])
}

// RecoveryCodeMatches reports whether code hashes to storedHash, compared in constant time, per
// docs/security.md section 3.2's rule for token comparison generally.
func RecoveryCodeMatches(code, storedHash string) bool {
	computed := HashRecoveryCode(code)
	return subtle.ConstantTimeCompare([]byte(computed), []byte(storedHash)) == 1
}

// RecoveryCode mirrors the columns of one recovery_code row that ConsumeRecoveryCode needs.
type RecoveryCode struct {
	ID       string
	CodeHash string
	UsedAt   *time.Time
}

// ConsumeRecoveryCode looks for the one entry in codes, not already used, whose hash matches
// presented, and returns a copy of codes with that entry's UsedAt set to now -- docs/security.md
// section 3.2's "códigos de recuperação... invalidados no uso." Every unused entry is compared,
// never skipped once a match is found partway through, so how long this takes does not depend on
// which code, if any, matched. codes is left untouched; the caller persists the returned slice
// (internal/store's job), the same "return a new value, do not mutate the argument" convention
// RevokeAll uses for sessions.
func ConsumeRecoveryCode(codes []RecoveryCode, presented string, now time.Time) ([]RecoveryCode, bool) {
	out := make([]RecoveryCode, len(codes))
	copy(out, codes)

	matchIndex := -1
	for i, c := range out {
		if c.UsedAt != nil {
			continue
		}
		if RecoveryCodeMatches(presented, c.CodeHash) && matchIndex == -1 {
			matchIndex = i
		}
	}
	if matchIndex == -1 {
		return out, false
	}
	usedAt := now
	out[matchIndex].UsedAt = &usedAt
	return out, true
}

// ErrEnrollmentFailed wraps a crypto/rand failure during EnrollTOTP. It is a distinct sentinel
// because EnrollTOTP is the lost-device recovery path as much as it is first-time setup, and a
// caller retrying it after a failure needs to tell "the entropy source is broken" apart from any
// other error a future account-persistence layer might raise around it.
var ErrEnrollmentFailed = errors.New("auth: totp enrollment failed")

// EnrollTOTP generates everything a fresh TOTP enrolment needs: a new secret, its provisioning URI
// for accountName under issuer, and a full set of recovery codes. It is also, unchanged, the "lost
// device" flow ADR 0009 requires exist from v1: an administrator invoking this again for an account
// -- after verifying the request through whatever channel a later task defines -- produces a
// complete, independent replacement. Nothing from the previous enrolment is reused or needed;
// discarding the old secret and the old codes' hashes (internal/store's job, in the same
// transaction that stores what this returns) is what makes the previous device's codes stop working
// without them ever needing to be enumerated or individually revoked.
func EnrollTOTP(issuer, accountName string) (secret []byte, uri string, recoveryCodes []string, err error) {
	secret, err = GenerateTOTPSecret()
	if err != nil {
		return nil, "", nil, fmt.Errorf("%w: %v", ErrEnrollmentFailed, err)
	}
	uri = ProvisioningURI(secret, issuer, accountName)

	recoveryCodes = make([]string, defaultRecoveryCodeCount)
	for i := range recoveryCodes {
		code, err := GenerateRecoveryCode()
		if err != nil {
			return nil, "", nil, fmt.Errorf("%w: %v", ErrEnrollmentFailed, err)
		}
		recoveryCodes[i] = code
	}
	return secret, uri, recoveryCodes, nil
}
