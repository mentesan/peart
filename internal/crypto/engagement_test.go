// SPDX-License-Identifier: AGPL-3.0-only

package crypto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"filippo.io/age"
)

func TestGenerateEngagementIdentityProducesDistinctIdentities(t *testing.T) {
	a, err := GenerateEngagementIdentity()
	if err != nil {
		t.Fatalf("generate a: %v", err)
	}
	b, err := GenerateEngagementIdentity()
	if err != nil {
		t.Fatalf("generate b: %v", err)
	}
	if a.Recipient().String() == b.Recipient().String() {
		t.Fatal("two generated engagement identities have the same recipient, want distinct keys")
	}
}

func TestWrapThenUnwrapRoundTrips(t *testing.T) {
	master, err := GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("generate master: %v", err)
	}
	original, err := GenerateEngagementIdentity()
	if err != nil {
		t.Fatalf("generate engagement: %v", err)
	}

	wrapped, err := WrapEngagementIdentity(master, original)
	if err != nil {
		t.Fatalf("wrap: %v", err)
	}

	unwrapped, err := UnwrapEngagementIdentity(master, wrapped)
	if err != nil {
		t.Fatalf("unwrap: %v", err)
	}
	if unwrapped.Recipient().String() != original.Recipient().String() {
		t.Fatal("unwrapped identity has a different recipient than the one wrapped, round trip did not preserve the key")
	}
}

func TestUnwrapEngagementIdentityRejectsWrongMaster(t *testing.T) {
	master, err := GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("generate master: %v", err)
	}
	otherMaster, err := GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("generate other master: %v", err)
	}
	engagement, err := GenerateEngagementIdentity()
	if err != nil {
		t.Fatalf("generate engagement: %v", err)
	}

	wrapped, err := WrapEngagementIdentity(master, engagement)
	if err != nil {
		t.Fatalf("wrap: %v", err)
	}

	if _, err := UnwrapEngagementIdentity(otherMaster, wrapped); err == nil {
		t.Fatal("UnwrapEngagementIdentity succeeded with a master identity that did not wrap the ciphertext, want a refusal")
	}
}

func TestUnwrapEngagementIdentityRejectsDestroyedOrGarbageBytes(t *testing.T) {
	master, err := GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("generate master: %v", err)
	}

	cases := map[string][]byte{
		"nil":     nil,
		"empty":   {},
		"garbage": []byte("not an age file"),
	}
	for name, wrapped := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := UnwrapEngagementIdentity(master, wrapped); err == nil {
				t.Fatalf("UnwrapEngagementIdentity accepted %s bytes, want a refusal", name)
			}
		})
	}
}

// TestDestroyingWrappedEngagementIdentityMakesPriorCiphertextUnreadable is task 3.2's required
// property: destroying an engagement's key -- in production, the purge command (task 3.7) clearing
// engagement.data_key_enc -- must render that engagement's material illegible, including a file
// that was encrypted to the engagement's recipient before the destruction. This is the retention
// purge mechanism ADR 0008 describes, exercised here without any dependency on task 3.7's store
// code: WrapEngagementIdentity's ciphertext is the only place the private key persists, exactly as
// data_key_enc is in the real schema, so discarding it here is equivalent to the purge command
// clearing that column.
func TestDestroyingWrappedEngagementIdentityMakesPriorCiphertextUnreadable(t *testing.T) {
	master, err := GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("generate master: %v", err)
	}
	engagement, err := GenerateEngagementIdentity()
	if err != nil {
		t.Fatalf("generate engagement: %v", err)
	}

	wrapped, err := WrapEngagementIdentity(master, engagement)
	if err != nil {
		t.Fatalf("wrap: %v", err)
	}

	const plaintext = "evidence: screenshot of an authenticated admin session"
	fileCiphertext := encryptTo(t, engagement.Recipient(), plaintext)

	// Sanity check the pre-destruction path actually works, so the assertions below prove
	// destruction broke something real rather than a path that was never reachable.
	unwrapped, err := UnwrapEngagementIdentity(master, wrapped)
	if err != nil {
		t.Fatalf("unwrap before destruction: %v", err)
	}
	if got := decryptWith(t, unwrapped.identity, fileCiphertext); got != plaintext {
		t.Fatalf("decrypted evidence before destruction = %q, want %q", got, plaintext)
	}

	// Destroy the key: what the purge command does to engagement.data_key_enc.
	destroyed := []byte(nil)

	if _, err := UnwrapEngagementIdentity(master, destroyed); err == nil {
		t.Fatal("UnwrapEngagementIdentity succeeded against destroyed key bytes, want a refusal")
	}

	// The master identity alone, without the now-destroyed wrapped engagement key, must not be
	// able to decrypt content that was encrypted to the engagement's own recipient: that would mean
	// the master key is a skeleton key over every engagement's evidence, which defeats the entire
	// point of a per-engagement key in the first place.
	if _, err := age.Decrypt(bytes.NewReader(fileCiphertext), master.identity); err == nil {
		t.Fatal("the master identity alone decrypted evidence encrypted to the engagement's recipient, want a refusal")
	}
}

func encryptTo(t *testing.T, recipient age.Recipient, plaintext string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, recipient)
	if err != nil {
		t.Fatalf("age.Encrypt: %v", err)
	}
	if _, err := io.WriteString(w, plaintext); err != nil {
		t.Fatalf("write plaintext: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return buf.Bytes()
}

func decryptWith(t *testing.T, identity age.Identity, ciphertext []byte) string {
	t.Helper()
	r, err := age.Decrypt(bytes.NewReader(ciphertext), identity)
	if err != nil {
		t.Fatalf("age.Decrypt: %v", err)
	}
	plaintext, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read plaintext: %v", err)
	}
	return string(plaintext)
}

// See TestMasterIdentityNeverLeaksThroughConfigDump for why this shape of test exists: it
// simulates whatever this installation's eventual config-dump command would print, with an
// EngagementIdentity embedded instead of a MasterIdentity.
type engagementConfigDump struct {
	EngagementCode string
	Engagement     *EngagementIdentity
	Nested         nestedEngagementConfig
}

type nestedEngagementConfig struct {
	Engagement *EngagementIdentity
}

func TestEngagementIdentityNeverLeaksThroughConfigDump(t *testing.T) {
	identity, err := GenerateEngagementIdentity()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	secret := identity.identity.String()
	if !strings.HasPrefix(secret, "AGE-SECRET-KEY-") {
		t.Fatalf("test fixture assumption broken: identity does not look like an age key: %q", secret)
	}

	dump := engagementConfigDump{
		EngagementCode: "2026-014",
		Engagement:     identity,
		Nested:         nestedEngagementConfig{Engagement: identity},
	}

	jsonBytes, err := json.Marshal(dump)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	rendered := map[string]string{
		"%v":        fmt.Sprintf("%v", dump),
		"%+v":       fmt.Sprintf("%+v", dump),
		"%#v":       fmt.Sprintf("%#v", dump),
		"Sprintln":  fmt.Sprintln(dump),
		"direct %v": fmt.Sprintf("%v", identity),
		"json":      string(jsonBytes),
	}

	for label, output := range rendered {
		if strings.Contains(output, secret) {
			t.Errorf("rendering %s leaked the engagement identity's key material: %s", label, output)
		}
		if label != "json" && !strings.Contains(output, redactedEngagementPlaceholder) {
			t.Errorf("rendering %s did not contain the expected redaction placeholder %q: %s", label, redactedEngagementPlaceholder, output)
		}
	}
}
