// SPDX-License-Identifier: AGPL-3.0-only

package crypto

import (
	"bytes"
	"fmt"
	"io"

	"filippo.io/age"
)

// redactedEngagementPlaceholder is what EngagementIdentity prints instead of key material,
// everywhere it can. See redactedPlaceholder's comment on MasterIdentity for why; a distinct string
// only so a leak, if one ever slipped past both String and GoString, would say which type it came
// from.
const redactedEngagementPlaceholder = "crypto.EngagementIdentity{REDACTED}"

// EngagementIdentity is one engagement's own age identity: ADR 0008's key hierarchy gives every
// engagement its own key, wrapped by the installation's MasterIdentity and stored, still
// ciphertext, in engagement.data_key_enc. Task 3.3 encrypts evidence files to its Recipient; the
// purge command (task 3.7) clears data_key_enc, and WrapEngagementIdentity's ciphertext is the
// only place this identity's private key material ever persists -- clearing it is what makes the
// engagement's files, including ones encrypted long before the purge, permanently unreadable. See
// TestDestroyingWrappedEngagementIdentityMakesPriorCiphertextUnreadable.
//
// Like MasterIdentity, it wraps age.HybridIdentity, not X25519Identity, for the same reason: no
// compatibility cost, and pentest findings can carry confidentiality needs measured in years.
type EngagementIdentity struct {
	identity *age.HybridIdentity
}

// GenerateEngagementIdentity creates a brand new engagement identity. It does not persist it;
// WrapEngagementIdentity produces the ciphertext a caller stores in engagement.data_key_enc.
func GenerateEngagementIdentity() (*EngagementIdentity, error) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		return nil, fmt.Errorf("crypto: generate engagement identity: %w", err)
	}
	return &EngagementIdentity{identity: id}, nil
}

// Recipient returns e's public recipient: what evidence, rendition, report and backup encryption
// (tasks 3.3 onward) encrypts to, so that only this engagement's identity can decrypt the result.
func (e *EngagementIdentity) Recipient() *age.HybridRecipient {
	return e.identity.Recipient()
}

// String implements fmt.Stringer. It never prints key material, whether e is formatted directly or
// as a field of another struct, for the same reason and by the same mechanism as
// MasterIdentity.String.
func (e *EngagementIdentity) String() string {
	return redactedEngagementPlaceholder
}

// GoString implements fmt.GoStringer, the interface the %#v verb prefers.
func (e *EngagementIdentity) GoString() string {
	return redactedEngagementPlaceholder
}

// WrapEngagementIdentity encrypts e's private key material to master's recipient, using age's own
// stream construction (the same one file encryption uses, ADR 0008), and returns the ciphertext:
// exactly what a caller persists in engagement.data_key_enc. Only master can ever unwrap it again.
func WrapEngagementIdentity(master *MasterIdentity, e *EngagementIdentity) ([]byte, error) {
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, master.Recipient())
	if err != nil {
		return nil, fmt.Errorf("crypto: wrap engagement identity: %w", err)
	}
	if _, err := io.WriteString(w, e.identity.String()); err != nil {
		return nil, fmt.Errorf("crypto: wrap engagement identity: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("crypto: wrap engagement identity: %w", err)
	}
	return buf.Bytes(), nil
}

// UnwrapEngagementIdentity decrypts wrapped -- produced by WrapEngagementIdentity and read back
// from engagement.data_key_enc -- into a usable EngagementIdentity. master must be the same
// installation identity that wrapped it; any other input, including the empty or garbage bytes
// data_key_enc holds once the purge command clears it, is refused rather than guessed at.
func UnwrapEngagementIdentity(master *MasterIdentity, wrapped []byte) (*EngagementIdentity, error) {
	r, err := age.Decrypt(bytes.NewReader(wrapped), master.identity)
	if err != nil {
		return nil, fmt.Errorf("crypto: unwrap engagement identity: %w", err)
	}
	plaintext, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("crypto: unwrap engagement identity: %w", err)
	}
	identity, err := age.ParseHybridIdentity(string(plaintext))
	if err != nil {
		return nil, fmt.Errorf("crypto: unwrap engagement identity: %w", err)
	}
	return &EngagementIdentity{identity: identity}, nil
}
