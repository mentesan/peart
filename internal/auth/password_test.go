// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"errors"
	"strings"
	"testing"
)

// fastTestParams keeps tests quick: the security property tested is the logic, not that
// DefaultPasswordParams' real memory/time cost survives a hundred test runs.
var fastTestParams = PasswordParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1, KeyLen: 32, SaltLen: 16}

func TestHashPasswordTwiceProducesDifferentHashes(t *testing.T) {
	a, err := HashPassword("correct horse battery staple", fastTestParams)
	if err != nil {
		t.Fatalf("hash a: %v", err)
	}
	b, err := HashPassword("correct horse battery staple", fastTestParams)
	if err != nil {
		t.Fatalf("hash b: %v", err)
	}
	if a == b {
		t.Fatal("hashing the same password twice produced identical output, want distinct salts to make them differ")
	}
}

func TestVerifyPasswordAcceptsCorrectPassword(t *testing.T) {
	encoded, err := HashPassword("correct horse battery staple", fastTestParams)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	ok, err := VerifyPassword("correct horse battery staple", encoded)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !ok {
		t.Fatal("VerifyPassword rejected the correct password")
	}
}

func TestVerifyPasswordRejectsWrongPassword(t *testing.T) {
	encoded, err := HashPassword("correct horse battery staple", fastTestParams)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	ok, err := VerifyPassword("wrong password entirely", encoded)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if ok {
		t.Fatal("VerifyPassword accepted an incorrect password")
	}
}

// TestVerifyPasswordAcceptsHashMadeWithOlderParameters is the task's third required property: a
// hash produced under one set of Argon2id parameters must still verify correctly after the
// parameters an installation uses have moved on, because the parameters actually used travel with
// the hash itself (encodePHC/decodePHC), not from whatever PasswordParams the caller of
// VerifyPassword happens to have lying around.
func TestVerifyPasswordAcceptsHashMadeWithOlderParameters(t *testing.T) {
	oldParams := PasswordParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1, KeyLen: 32, SaltLen: 16}
	newParams := PasswordParams{Time: 3, MemoryKiB: 32 * 1024, Threads: 2, KeyLen: 32, SaltLen: 16}
	if oldParams == newParams {
		t.Fatal("test fixture assumption broken: old and new params must differ")
	}

	encoded, err := HashPassword("correct horse battery staple", oldParams)
	if err != nil {
		t.Fatalf("hash with old params: %v", err)
	}

	// VerifyPassword is never told which params were used; it must recover that from encoded.
	ok, err := VerifyPassword("correct horse battery staple", encoded)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !ok {
		t.Fatal("VerifyPassword rejected a correct password hashed under retired parameters")
	}

	needsRehash, err := NeedsRehash(encoded, newParams)
	if err != nil {
		t.Fatalf("NeedsRehash: %v", err)
	}
	if !needsRehash {
		t.Fatal("NeedsRehash = false for a hash made under different parameters, want true")
	}
	needsRehash, err = NeedsRehash(encoded, oldParams)
	if err != nil {
		t.Fatalf("NeedsRehash: %v", err)
	}
	if needsRehash {
		t.Fatal("NeedsRehash = true comparing a hash against the exact parameters it was made with, want false")
	}
}

func TestHashPasswordRefusesOverlongPassword(t *testing.T) {
	huge := strings.Repeat("a", maxPasswordLen+1)
	if _, err := HashPassword(huge, fastTestParams); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("HashPassword with an overlong password: err = %v, want ErrPasswordTooLong", err)
	}
}

func TestVerifyPasswordRefusesOverlongPassword(t *testing.T) {
	encoded, err := HashPassword("correct horse battery staple", fastTestParams)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	huge := strings.Repeat("a", maxPasswordLen+1)
	if _, err := VerifyPassword(huge, encoded); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("VerifyPassword with an overlong password: err = %v, want ErrPasswordTooLong", err)
	}
}

func TestVerifyPasswordRejectsMalformedHash(t *testing.T) {
	cases := map[string]string{
		"empty":              "",
		"wrong field count":  "$argon2id$v=19$m=8192,t=1,p=1$onlyonemorefield",
		"wrong variant":      "$argon2i$v=19$m=8192,t=1,p=1$c2FsdA$aGFzaA",
		"wrong version":      "$argon2id$v=1$m=8192,t=1,p=1$c2FsdA$aGFzaA",
		"non numeric memory": "$argon2id$v=19$m=x,t=1,p=1$c2FsdA$aGFzaA",
		"bad base64 salt":    "$argon2id$v=19$m=8192,t=1,p=1$not-base64!!$aGFzaA",
	}
	for name, encoded := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := VerifyPassword("anything", encoded); err == nil {
				t.Fatalf("VerifyPassword accepted a malformed hash (%s), want an error", name)
			}
		})
	}
}

func TestHashPasswordUsesRequestedParameters(t *testing.T) {
	params := PasswordParams{Time: 2, MemoryKiB: 12 * 1024, Threads: 1, KeyLen: 24, SaltLen: 12}
	encoded, err := HashPassword("correct horse battery staple", params)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	decoded, _, _, err := decodePHC(encoded)
	if err != nil {
		t.Fatalf("decodePHC: %v", err)
	}
	if decoded != params {
		t.Fatalf("decoded params = %+v, want %+v", decoded, params)
	}
}
