// SPDX-License-Identifier: AGPL-3.0-only

package crypto

import (
	"bytes"
	"fmt"
	"io"

	"filippo.io/age"
)

// EncryptFile streams src through age's own STREAM construction, writing ciphertext to dst so that
// only the identity matching recipient can decrypt it. docs/security.md section 7.2 requires this
// construction specifically, rather than a hand chained AES-GCM, because correctly partitioning a
// large file into blocks with a per-block nonce is exactly where homegrown implementations fail;
// age has already had that reviewed. Neither src nor the ciphertext is buffered whole in memory, so
// this is safe to call on evidence files far larger than what fits comfortably in RAM.
func EncryptFile(dst io.Writer, recipient age.Recipient, src io.Reader) error {
	w, err := age.Encrypt(dst, recipient)
	if err != nil {
		return fmt.Errorf("crypto: encrypt file: %w", err)
	}
	if _, err := io.Copy(w, src); err != nil {
		return fmt.Errorf("crypto: encrypt file: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("crypto: encrypt file: %w", err)
	}
	return nil
}

// DecryptFile streams src, ciphertext produced by EncryptFile, writing the recovered plaintext to
// dst. identity takes the engagement's own wrapper type rather than a bare age identity so that,
// like every other function in this package, nothing here ever hands a caller key material capable
// of leaking through an accidental fmt or log call.
//
// age's STREAM construction authenticates every chunk before releasing its plaintext: a ciphertext
// altered anywhere, including a single flipped byte, fails the chunk it falls in rather than
// producing corrupted plaintext. DecryptFile returns that failure as an error; it never returns a
// dst with silently wrong bytes in it.
func DecryptFile(dst io.Writer, identity *EngagementIdentity, src io.Reader) error {
	r, err := age.Decrypt(src, identity.identity)
	if err != nil {
		return fmt.Errorf("crypto: decrypt file: %w", err)
	}
	if _, err := io.Copy(dst, r); err != nil {
		return fmt.Errorf("crypto: decrypt file: %w", err)
	}
	return nil
}

// EncryptWriter returns an io.WriteCloser that age-encrypts everything written to it for recipient,
// writing ciphertext to dst as it goes. It exists alongside EncryptFile for a caller composing
// encryption into a larger writer chain -- internal/store/backup.go's tar → gzip → age → file
// pipeline -- where the caller, not this function, owns when the chain finishes and controls the
// order the outer writers close in. Closing the returned writer finalizes the STREAM construction's
// own MAC, exactly as EncryptFile's own Close call does internally.
func EncryptWriter(dst io.Writer, recipient age.Recipient) (io.WriteCloser, error) {
	w, err := age.Encrypt(dst, recipient)
	if err != nil {
		return nil, fmt.Errorf("crypto: encrypt writer: %w", err)
	}
	return w, nil
}

// DecryptReader wraps src -- ciphertext produced by EncryptFile or EncryptWriter, encrypted to m's
// recipient -- returning a reader that yields the recovered plaintext as it is read. It takes the
// installation's own MasterIdentity rather than an EngagementIdentity because a backup artifact
// (internal/store/backup.go) spans every engagement plus the database itself: only the identity that
// covers the whole installation can be the one it is encrypted to. Unlike DecryptFile, this does not
// take ownership of a destination writer, so a caller composing it into a larger reader chain --
// backup.go's file → age → gzip → tar pipeline -- can read incrementally instead of buffering the
// whole plaintext first. age's STREAM construction authenticates as it goes, the same guarantee
// DecryptFile's own doc comment describes: a caller that never finishes reading never learns whether
// the tail of the ciphertext was tampered with, which is why extractVerified's own SHA-256 check over
// the fully-read plaintext is still the property callers here rely on, not this reader alone.
func DecryptReader(m *MasterIdentity, src io.Reader) (io.Reader, error) {
	r, err := age.Decrypt(src, m.identity)
	if err != nil {
		return nil, fmt.Errorf("crypto: decrypt reader: %w", err)
	}
	return r, nil
}

// EncryptForMaster age-encrypts a small secret -- task C-02's own TOTP secret for an internal
// account, 20 bytes -- for m's own recipient, returning the ciphertext as a single blob rather than
// through a file or a writer chain. Built directly on EncryptFile: a secret this small gains only
// age's own STREAM header and MAC, small enough to hold in memory without a second thought, unlike
// the backup artifact that motivated EncryptWriter's own streaming shape.
func EncryptForMaster(secret []byte, m *MasterIdentity) ([]byte, error) {
	var buf bytes.Buffer
	if err := EncryptFile(&buf, m.Recipient(), bytes.NewReader(secret)); err != nil {
		return nil, fmt.Errorf("crypto: encrypt for master: %w", err)
	}
	return buf.Bytes(), nil
}

// DecryptForMaster reverses EncryptForMaster. m must be the same master identity the secret was
// encrypted to; any other input, including plaintext that was never encrypted at all -- an internal
// account enrolled before task C-02 -- is refused rather than misread, the same authentication
// guarantee DecryptReader's own doc comment describes.
func DecryptForMaster(ciphertext []byte, m *MasterIdentity) ([]byte, error) {
	r, err := DecryptReader(m, bytes.NewReader(ciphertext))
	if err != nil {
		return nil, fmt.Errorf("crypto: decrypt for master: %w", err)
	}
	plaintext, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("crypto: decrypt for master: %w", err)
	}
	return plaintext, nil
}
