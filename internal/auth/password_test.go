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

// TestVerifyPasswordAcceptsAFrozenWitnessHash is the only assertion here that can notice the Argon2id
// implementation itself changing output.
//
// Every other test in this file, TestVerifyPasswordAcceptsHashMadeWithOlderParameters included, hashes
// and verifies with the same library in the same run: if argon2.IDKey started deriving a different key
// for the same inputs, both ends would move together and they would all stay green, while every
// password already stored in an installation stopped validating and nobody could log in. The hash
// below was produced by HashPassword under DefaultPasswordParams and golang.org/x/crypto v0.54.0,
// pasted here before task THE-BUMP-LEAVES-A-WITNESS-BEHIND raised that dependency, and it is never
// recomputed: what VerifyPassword gets is these exact bytes, the way it gets them from the database.
//
// Frozen on DefaultPasswordParams rather than the fast test parameters the rest of the package uses,
// because what this stands in for is a row written by a real installation, and the parameters are part
// of what the string carries. One Argon2id call at m=19456,t=2,p=1 costs milliseconds.
//
// Changing it is not a maintenance chore to be done by regenerating it: a red here means either the
// derivation changed (and then stored passwords are the problem, not this literal) or PHC parsing
// changed (and then the format is the problem).
func TestVerifyPasswordAcceptsAFrozenWitnessHash(t *testing.T) {
	const (
		password = "witness-de-uma-senha-ja-armazenada"
		witness  = "$argon2id$v=19$m=19456,t=2,p=1$OoESU6isnc29loOwk5VU1Q$P6+HIBjvHyt5uCUco7id4qIz5fT3MbTkis1ujKI9cnU"
	)

	ok, err := VerifyPassword(password, witness)
	if err != nil {
		t.Fatalf("VerifyPassword on the frozen witness: %v", err)
	}
	if !ok {
		t.Fatal("VerifyPassword rejected the frozen witness hash. Either argon2.IDKey derives a" +
			" different key than it did when this literal was written, in which case every password" +
			" stored in an existing installation has stopped validating, or PHC decoding changed." +
			" Do not regenerate this string to make the test pass")
	}

	// The negative half, so the test cannot pass by VerifyPassword answering true to anything: the
	// same frozen string must refuse a password that is not the one it was made from.
	ok, err = VerifyPassword(password+"x", witness)
	if err != nil {
		t.Fatalf("VerifyPassword with a wrong password: %v", err)
	}
	if ok {
		t.Error("VerifyPassword accepted a wrong password against the frozen witness hash")
	}
}
