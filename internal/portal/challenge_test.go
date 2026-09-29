// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func mustNewChallengeSigner(t *testing.T) *ChallengeSigner {
	t.Helper()
	s, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	return s
}

func TestChallengeSignerIssueThenVerifyRoundTrips(t *testing.T) {
	s := mustNewChallengeSigner(t)
	now := time.Now()

	id := s.Issue("alice@example.com", now)
	if id == "" {
		t.Fatal("Issue returned an empty challenge_id")
	}

	subject, err := s.Verify(id, now)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if subject != "alice@example.com" {
		t.Errorf("subject = %q, want alice@example.com", subject)
	}
}

func TestChallengeSignerVerifyExpired(t *testing.T) {
	s := mustNewChallengeSigner(t)
	now := time.Now()
	id := s.Issue("alice@example.com", now)

	if _, err := s.Verify(id, now.Add(ChallengeTTL+time.Second)); !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("err = %v, want ErrInvalidChallenge", err)
	}
}

func TestChallengeSignerVerifyJustBeforeExpiryStillValid(t *testing.T) {
	s := mustNewChallengeSigner(t)
	now := time.Now()
	id := s.Issue("alice@example.com", now)

	if _, err := s.Verify(id, now.Add(ChallengeTTL-time.Second)); err != nil {
		t.Fatalf("Verify just before expiry: %v", err)
	}
}

// TestChallengeSignerVerifyRejectsTamperedPayload proves the signature is actually checked, not
// just present: swapping the subject after issuance -- the attack this whole mechanism exists to
// prevent, since the challenge_id is a bearer credential the client holds between the two login
// steps -- must not verify as the new subject, or as anything at all.
func TestChallengeSignerVerifyRejectsTamperedPayload(t *testing.T) {
	s := mustNewChallengeSigner(t)
	now := time.Now()
	legitimate := s.Issue("alice@example.com", now)
	forged := s.Issue("mallory@example.com", now)

	// Splice mallory's payload onto alice's signature: neither original challenge_id, and it must
	// not verify as either subject.
	legitPayload, _, _ := strings.Cut(legitimate, ".")
	_, forgedSig, _ := strings.Cut(forged, ".")
	tampered := legitPayload + "." + forgedSig

	if _, err := s.Verify(tampered, now); !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("Verify(tampered) = %v, want ErrInvalidChallenge", err)
	}
}

func TestChallengeSignerVerifyRejectsMalformed(t *testing.T) {
	s := mustNewChallengeSigner(t)
	now := time.Now()

	cases := []string{"", "no-dot-at-all", "not-base64!.also-not-base64!", "."}
	for _, c := range cases {
		if _, err := s.Verify(c, now); !errors.Is(err, ErrInvalidChallenge) {
			t.Errorf("Verify(%q) = %v, want ErrInvalidChallenge", c, err)
		}
	}
}

// TestChallengeSignerDifferentSignersDoNotCrossVerify: each ChallengeSigner has its own random key
// (a fresh one per process start, per its own doc comment), so a challenge_id issued by one process
// must not verify under a different process's signer.
func TestChallengeSignerDifferentSignersDoNotCrossVerify(t *testing.T) {
	s1 := mustNewChallengeSigner(t)
	s2 := mustNewChallengeSigner(t)
	now := time.Now()

	id := s1.Issue("alice@example.com", now)
	if _, err := s2.Verify(id, now); !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("err = %v, want ErrInvalidChallenge", err)
	}
}
