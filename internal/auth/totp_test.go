// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"strings"
	"testing"
	"time"
)

// TestHOTPMatchesRFC6238TestVector checks this package's HOTP core against RFC 6238 Appendix B's
// own published test vector: secret "12345678901234567890" (ASCII, 20 bytes), SHA1 mode, time 59
// seconds -> counter 1 (floor(59/30)), expected 8-digit code "94287082". Truncating to this
// package's 6 digits is just the low order 6 digits of that same value, so the vector still
// verifies the same dynamic truncation this package actually performs.
func TestHOTPMatchesRFC6238TestVector(t *testing.T) {
	secret := []byte("12345678901234567890")

	got8 := hotp(secret, 1, 8)
	if got8 != "94287082" {
		t.Fatalf("hotp(secret, 1, 8) = %q, want %q (RFC 6238 Appendix B)", got8, "94287082")
	}

	got6 := hotp(secret, 1, 6)
	if got6 != "287082" {
		t.Fatalf("hotp(secret, 1, 6) = %q, want %q", got6, "287082")
	}
}

func TestGenerateTOTPUsesRFC6238TimeStep(t *testing.T) {
	secret := []byte("12345678901234567890")
	// Unix time 59 falls in counter window 1 (floor(59/30)).
	got := GenerateTOTP(secret, time.Unix(59, 0).UTC())
	if got != "287082" {
		t.Fatalf("GenerateTOTP at t=59 = %q, want %q", got, "287082")
	}
}

func TestGenerateTOTPSecretProducesDistinctSecrets(t *testing.T) {
	a, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("generate a: %v", err)
	}
	b, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("generate b: %v", err)
	}
	if string(a) == string(b) {
		t.Fatal("two generated TOTP secrets are identical, want distinct random secrets")
	}
	if len(a) != totpSecretBytes {
		t.Fatalf("secret length = %d, want %d", len(a), totpSecretBytes)
	}
}

func TestVerifyTOTPAcceptsCurrentWindowCode(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("generate secret: %v", err)
	}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	code := GenerateTOTP(secret, now)

	counter, ok := VerifyTOTP(secret, code, now, 0)
	if !ok {
		t.Fatal("VerifyTOTP rejected the correct current-window code")
	}
	if counter != totpCounter(now) {
		t.Errorf("accepted counter = %d, want %d", counter, totpCounter(now))
	}
}

func TestVerifyTOTPRejectsWrongCode(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("generate secret: %v", err)
	}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	if _, ok := VerifyTOTP(secret, "000000", now, 0); ok {
		t.Fatal("VerifyTOTP accepted an arbitrary wrong code")
	}
}

// TestVerifyTOTPRejectsReusedCodeAndAcceptsPreviousWindowExactlyOnce is the task's required
// property, both halves: a code already accepted must be refused on a second presentation, and a
// code from the previous 30 second window must be accepted -- but, like the current window's code,
// only once.
func TestVerifyTOTPRejectsReusedCodeAndAcceptsPreviousWindowExactlyOnce(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("generate secret: %v", err)
	}
	now := time.Date(2026, 1, 1, 12, 0, 30, 0, time.UTC) // aligned to a 30s boundary

	currentCode := GenerateTOTP(secret, now)
	counter, ok := VerifyTOTP(secret, currentCode, now, 0)
	if !ok {
		t.Fatal("first use of the current code was rejected")
	}

	// The same code, presented again, is refused: it has already been used.
	if _, ok := VerifyTOTP(secret, currentCode, now, counter); ok {
		t.Fatal("a code already used was accepted again, want a refusal")
	}

	// A code from the previous window is still accepted once, since lastAcceptedCounter only
	// advanced to the current window's counter, not past the previous one.
	previousWindowTime := now.Add(-totpStep)
	previousCode := GenerateTOTP(secret, previousWindowTime)
	prevCounter, ok := VerifyTOTP(secret, previousCode, now, 0)
	if !ok {
		t.Fatal("a code from the previous window was rejected, want accepted once")
	}
	if prevCounter != totpCounter(previousWindowTime) {
		t.Errorf("accepted counter = %d, want %d", prevCounter, totpCounter(previousWindowTime))
	}

	// The previous window's code, presented again, is refused too.
	if _, ok := VerifyTOTP(secret, previousCode, now, prevCounter); ok {
		t.Fatal("a previous-window code already used was accepted again, want a refusal")
	}
}

func TestVerifyTOTPRejectsFutureWindowCode(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("generate secret: %v", err)
	}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	futureCode := GenerateTOTP(secret, now.Add(totpStep))

	if _, ok := VerifyTOTP(secret, futureCode, now, 0); ok {
		t.Fatal("VerifyTOTP accepted a code from the next window, want the tolerance to be one window (previous only)")
	}
}

func TestProvisioningURIContainsSecretAndIssuer(t *testing.T) {
	secret := []byte("12345678901234567890")
	uri := ProvisioningURI(secret, "PEART", "alice@example.com")

	if !strings.HasPrefix(uri, "otpauth://totp/") {
		t.Fatalf("uri = %q, want an otpauth://totp/ URI", uri)
	}
	if !strings.Contains(uri, "secret="+base32Encode(secret)) {
		t.Errorf("uri does not contain the expected encoded secret: %s", uri)
	}
	if !strings.Contains(uri, "issuer=PEART") {
		t.Errorf("uri does not contain issuer=PEART: %s", uri)
	}
}

func TestGenerateRecoveryCodeProducesDistinctCodes(t *testing.T) {
	a, err := GenerateRecoveryCode()
	if err != nil {
		t.Fatalf("generate a: %v", err)
	}
	b, err := GenerateRecoveryCode()
	if err != nil {
		t.Fatalf("generate b: %v", err)
	}
	if a == b {
		t.Fatal("two generated recovery codes are identical, want distinct random codes")
	}
}

func TestRecoveryCodeMatchesAcceptsCorrectAndRejectsWrong(t *testing.T) {
	code, err := GenerateRecoveryCode()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	hash := HashRecoveryCode(code)

	if !RecoveryCodeMatches(code, hash) {
		t.Fatal("RecoveryCodeMatches rejected the code that produced the hash")
	}
	other, err := GenerateRecoveryCode()
	if err != nil {
		t.Fatalf("generate other: %v", err)
	}
	if RecoveryCodeMatches(other, hash) {
		t.Fatal("RecoveryCodeMatches accepted a different code against the hash")
	}
}

func TestConsumeRecoveryCodeMarksUsedAndRejectsSecondUse(t *testing.T) {
	code, err := GenerateRecoveryCode()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	codes := []RecoveryCode{{ID: "rc1", CodeHash: HashRecoveryCode(code)}}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	updated, ok := ConsumeRecoveryCode(codes, code, now)
	if !ok {
		t.Fatal("ConsumeRecoveryCode did not find the matching code")
	}
	if updated[0].UsedAt == nil || !updated[0].UsedAt.Equal(now) {
		t.Fatalf("UsedAt = %v, want %v", updated[0].UsedAt, now)
	}
	if codes[0].UsedAt != nil {
		t.Fatal("ConsumeRecoveryCode mutated the input slice in place")
	}

	// The same code is now used; presenting it again must not match.
	_, ok = ConsumeRecoveryCode(updated, code, now.Add(time.Minute))
	if ok {
		t.Fatal("ConsumeRecoveryCode accepted an already-used recovery code")
	}
}

func TestConsumeRecoveryCodeRejectsUnknownCode(t *testing.T) {
	code, err := GenerateRecoveryCode()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	codes := []RecoveryCode{{ID: "rc1", CodeHash: HashRecoveryCode(code)}}

	if _, ok := ConsumeRecoveryCode(codes, "WRONGCODE-NOTREAL", time.Now()); ok {
		t.Fatal("ConsumeRecoveryCode accepted a code that was never issued")
	}
}

func TestEnrollTOTPProducesUsableSecretAndRecoveryCodes(t *testing.T) {
	secret, uri, codes, err := EnrollTOTP("PEART", "alice@example.com")
	if err != nil {
		t.Fatalf("EnrollTOTP: %v", err)
	}
	if len(secret) != totpSecretBytes {
		t.Errorf("secret length = %d, want %d", len(secret), totpSecretBytes)
	}
	if !strings.Contains(uri, base32Encode(secret)) {
		t.Errorf("uri does not encode the returned secret: %s", uri)
	}
	if len(codes) != defaultRecoveryCodeCount {
		t.Fatalf("len(codes) = %d, want %d", len(codes), defaultRecoveryCodeCount)
	}
	seen := make(map[string]bool, len(codes))
	for _, c := range codes {
		if seen[c] {
			t.Fatalf("EnrollTOTP issued the same recovery code twice: %s", c)
		}
		seen[c] = true
	}

	// The secret returned actually works with VerifyTOTP: the "lost device" enrollment produces a
	// fully functional replacement, not just placeholder data.
	now := time.Now()
	code := GenerateTOTP(secret, now)
	if _, ok := VerifyTOTP(secret, code, now, 0); !ok {
		t.Fatal("a code generated from EnrollTOTP's own secret was rejected by VerifyTOTP")
	}
}

// TestEnrollTOTPCalledTwiceProducesIndependentReplacements is the "lost device" flow's core
// property: re-enrolling produces a secret and recovery codes that share nothing with the previous
// ones, so a lost device's codes and secret stop working the moment the caller persists the new
// values, without needing to individually revoke the old ones.
func TestEnrollTOTPCalledTwiceProducesIndependentReplacements(t *testing.T) {
	secretA, _, codesA, err := EnrollTOTP("PEART", "alice@example.com")
	if err != nil {
		t.Fatalf("first EnrollTOTP: %v", err)
	}
	secretB, _, codesB, err := EnrollTOTP("PEART", "alice@example.com")
	if err != nil {
		t.Fatalf("second EnrollTOTP: %v", err)
	}

	if string(secretA) == string(secretB) {
		t.Fatal("two calls to EnrollTOTP produced the same secret")
	}
	for _, a := range codesA {
		for _, b := range codesB {
			if a == b {
				t.Fatalf("recovery code %q was issued by both enrollments", a)
			}
		}
	}
}
