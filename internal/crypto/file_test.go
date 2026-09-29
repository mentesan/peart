// SPDX-License-Identifier: AGPL-3.0-only

package crypto

import (
	"bytes"
	"crypto/rand"
	"testing"
)

func TestEncryptFileThenDecryptFileRoundTrips(t *testing.T) {
	engagement, err := GenerateEngagementIdentity()
	if err != nil {
		t.Fatalf("generate engagement: %v", err)
	}

	plaintext := []byte("evidence: curl -v https://target.example/admin -H 'Authorization: Bearer redacted'")

	var ciphertext bytes.Buffer
	if err := EncryptFile(&ciphertext, engagement.Recipient(), bytes.NewReader(plaintext)); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if bytes.Contains(ciphertext.Bytes(), plaintext) {
		t.Fatal("ciphertext contains the plaintext verbatim, encryption did not actually happen")
	}

	var decrypted bytes.Buffer
	if err := DecryptFile(&decrypted, engagement, bytes.NewReader(ciphertext.Bytes())); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if !bytes.Equal(decrypted.Bytes(), plaintext) {
		t.Fatalf("decrypted = %q, want %q", decrypted.Bytes(), plaintext)
	}
}

// TestEncryptFileThenDecryptFileRoundTripsLargerThanReadBuffer uses plaintext well past age's own
// 64KiB STREAM chunk size, so the round trip spans multiple chunks and multiple io.Copy internal
// buffer fills, not just the single small write most other tests exercise. This is the shape of bug
// a naive block-by-block implementation gets wrong (task 3.3's whole reason to use age instead of
// hand chaining AES-GCM): correct behavior here isn't provable by a one-chunk test.
func TestEncryptFileThenDecryptFileRoundTripsLargerThanReadBuffer(t *testing.T) {
	engagement, err := GenerateEngagementIdentity()
	if err != nil {
		t.Fatalf("generate engagement: %v", err)
	}

	plaintext := make([]byte, 3*64*1024+12345) // several age STREAM chunks plus a partial one
	if _, err := rand.Read(plaintext); err != nil {
		t.Fatalf("generate plaintext: %v", err)
	}

	var ciphertext bytes.Buffer
	if err := EncryptFile(&ciphertext, engagement.Recipient(), bytes.NewReader(plaintext)); err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	var decrypted bytes.Buffer
	if err := DecryptFile(&decrypted, engagement, bytes.NewReader(ciphertext.Bytes())); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if !bytes.Equal(decrypted.Bytes(), plaintext) {
		t.Fatal("decrypted large file does not match the original plaintext byte for byte")
	}
}

// TestDecryptFileRejectsTamperedCiphertext is task 3.3's other required property: a single byte
// flipped in the middle of the ciphertext must make DecryptFile fail, never return corrupted data
// as if nothing were wrong. The plaintext is large enough to span several age STREAM chunks so the
// flipped byte lands inside the authenticated body, not just the unauthenticated-looking header.
func TestDecryptFileRejectsTamperedCiphertext(t *testing.T) {
	engagement, err := GenerateEngagementIdentity()
	if err != nil {
		t.Fatalf("generate engagement: %v", err)
	}

	plaintext := make([]byte, 3*64*1024+12345)
	if _, err := rand.Read(plaintext); err != nil {
		t.Fatalf("generate plaintext: %v", err)
	}

	var ciphertext bytes.Buffer
	if err := EncryptFile(&ciphertext, engagement.Recipient(), bytes.NewReader(plaintext)); err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	tampered := ciphertext.Bytes()
	mid := len(tampered) / 2
	tampered[mid] ^= 0xFF

	var decrypted bytes.Buffer
	err = DecryptFile(&decrypted, engagement, bytes.NewReader(tampered))
	if err == nil {
		t.Fatal("DecryptFile succeeded against ciphertext with a byte flipped in the middle, want a failure")
	}
	if bytes.Equal(decrypted.Bytes(), plaintext) {
		t.Fatal("decrypted output matches the original plaintext despite tampering, corruption was not detected")
	}
}

func TestDecryptFileRejectsWrongIdentity(t *testing.T) {
	engagement, err := GenerateEngagementIdentity()
	if err != nil {
		t.Fatalf("generate engagement: %v", err)
	}
	other, err := GenerateEngagementIdentity()
	if err != nil {
		t.Fatalf("generate other engagement: %v", err)
	}

	var ciphertext bytes.Buffer
	if err := EncryptFile(&ciphertext, engagement.Recipient(), bytes.NewReader([]byte("evidence"))); err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	var decrypted bytes.Buffer
	if err := DecryptFile(&decrypted, other, bytes.NewReader(ciphertext.Bytes())); err == nil {
		t.Fatal("DecryptFile succeeded with an identity other than the one encryption targeted, want a refusal")
	}
}
