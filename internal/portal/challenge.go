// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ChallengeTTL is how long a TOTP challenge stays redeemable after a correct password: long enough
// to type a six digit code, short enough that a challenge sitting in a browser tab or a proxy log
// is not a standing risk.
const ChallengeTTL = 5 * time.Minute

// ChallengeSigner issues and verifies the challenge_id api/openapi-portal.yaml's /auth/login and
// /auth/totp exchange between them: proof that a password already checked out, for an account whose
// second factor is still pending.
//
// It is never persisted, in memory or in the database. api/openapi-portal.yaml's own header says
// this process writes nothing except the session and the audit trail, and a signed, self-contained
// value is what makes a two-step login possible without a third table to write to. This is a
// deliberately different choice from account_enrollment_token (docs/data-model.md section 8), which
// is stored by hash specifically so an administrator can revoke it before its own, much longer,
// natural expiry -- a property nobody needs for a login attempt that simply expires in minutes if
// it is not finished, and administrators have no reason to reach into anyway.
//
// key is generated fresh every time the portal process starts and lives only in memory: a challenge
// in flight when the process restarts is lost, and the person logs in again. That is an acceptable,
// already-established tradeoff -- internal/auth's own InMemoryAttemptTracker (ratelimit.go) takes
// the same one for lockout state, for the same reason.
type ChallengeSigner struct {
	key []byte
}

// NewChallengeSigner returns a ChallengeSigner with a fresh, random 256 bit key from crypto/rand.
func NewChallengeSigner() (*ChallengeSigner, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("portal: new challenge signer: %w", err)
	}
	return &ChallengeSigner{key: key}, nil
}

// Issue returns a challenge_id proving subject's password already checked out, redeemable until now
// plus ChallengeTTL. subject is the portal login's own email, never re-looked-up by id: the
// challenge is opaque to the client either way, and using email avoids a second store method just
// to translate a user id back to the email GetPortalCredential already takes.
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
var ErrInvalidChallenge = errors.New("portal: invalid or expired challenge")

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
