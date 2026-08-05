package crypto

import (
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
