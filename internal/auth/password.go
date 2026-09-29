// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// maxPasswordLen bounds what HashPassword will hash. Argon2id's memory cost is independent of
// password length, but hashing time still grows with it; an unbounded length is a trivial
// resource-exhaustion vector at the one endpoint every anonymous request can reach. 512 bytes is far
// past any password a person types or a password manager generates.
const maxPasswordLen = 512

// PasswordParams configures Argon2id. docs/security.md section 3.2 requires the parameters live in
// configuration with secure defaults documented in config.example; that file and the
// internal/config wiring to read it do not exist yet (config.example is a stub in a later task),
// so for now a caller passes PasswordParams explicitly, or DefaultPasswordParams, the same way
// internal/evidence.Ingest takes a Limits instead of reading configuration itself.
type PasswordParams struct {
	// Time is Argon2id's iteration count.
	Time uint32
	// MemoryKiB is Argon2id's memory cost, in kibibytes.
	MemoryKiB uint32
	// Threads is Argon2id's parallelism, both the degree of computation and the number of lanes the
	// memory is split into: changing it changes the hash Argon2id produces, not just how fast it
	// runs, so it is stored alongside Time and MemoryKiB, not treated as a runtime-only knob.
	Threads uint8
	// KeyLen is the derived key length, in bytes.
	KeyLen uint32
	// SaltLen is the random salt length, in bytes, generated fresh by HashPassword every call.
	SaltLen uint32
}

// DefaultPasswordParams is OWASP's Password Storage Cheat Sheet Argon2id recommendation "m=19456
// (19 MiB), t=2, p=1": the second of its five listed options, and the one it calls out as the
// recommended default rather than the minimum-memory or maximum-memory ends of that list. 19 MiB
// per concurrent login attempt is deliberately modest, because PEART is meant to run on whatever
// hardware a consultancy already has, not a machine provisioned for this workload specifically.
var DefaultPasswordParams = PasswordParams{
	Time:      2,
	MemoryKiB: 19 * 1024,
	Threads:   1,
	KeyLen:    32,
	SaltLen:   16,
}

// ErrPasswordTooLong means a password argument exceeded maxPasswordLen. It is a rejection, not a
// truncation: silently hashing only a prefix would make two different passwords that happen to
// share that prefix compare as equal.
var ErrPasswordTooLong = errors.New("auth: password exceeds the maximum accepted length")

// ErrMalformedPasswordHash means a stored value was not something HashPassword produced: wrong
// number of fields, a non-numeric parameter, or salt/hash that does not decode as base64.
var ErrMalformedPasswordHash = errors.New("auth: malformed password hash")

// ErrUnsupportedPasswordHash means a stored value parses as a PHC-style hash but names a variant or
// Argon2 version this package does not implement verification for.
var ErrUnsupportedPasswordHash = errors.New("auth: unsupported password hash variant or version")

// HashPassword derives an Argon2id hash of password under params, with a freshly generated random
// salt, and returns it encoded in the PHC string format ("$argon2id$v=19$m=...,t=...,p=...$salt$hash"):
// self-describing, so VerifyPassword rehydrates the exact parameters a hash was created with
// instead of assuming today's DefaultPasswordParams, and NeedsRehash can tell a hash made under
// retired parameters from one already current. Every call uses a fresh salt (crypto/rand, never a
// value supplied by the caller and never shared across calls), so hashing the same password twice
// never produces the same stored value.
func HashPassword(password string, params PasswordParams) (string, error) {
	if len(password) > maxPasswordLen {
		return "", fmt.Errorf("%w: %d bytes", ErrPasswordTooLong, len(password))
	}

	salt := make([]byte, params.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: hash password: generate salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, params.Time, params.MemoryKiB, params.Threads, params.KeyLen)
	return encodePHC(params, salt, hash), nil
}

// VerifyPassword reports whether password matches encoded, a value HashPassword previously
// produced. It reads the Argon2id parameters and salt out of encoded itself rather than from any
// caller-supplied PasswordParams, which is what makes a hash created under retired parameters still
// validate correctly after DefaultPasswordParams changes: see
// TestVerifyPasswordAcceptsHashMadeWithOlderParameters. The final comparison is
// crypto/subtle.ConstantTimeCompare, per docs/security.md section 3.2's "comparação de hash... usa
// comparação em tempo constante" -- a plain byte-slice equality check would let response timing
// leak how many leading bytes of the derived key were correct.
func VerifyPassword(password, encoded string) (bool, error) {
	if len(password) > maxPasswordLen {
		return false, fmt.Errorf("%w: %d bytes", ErrPasswordTooLong, len(password))
	}

	params, salt, hash, err := decodePHC(encoded)
	if err != nil {
		return false, err
	}
	// G115 false positive: len() of a decoded byte slice is never negative, and hash here came from
	// decodePHC's own base64 decode of one PHC field -- nowhere near uint32's range.
	computed := argon2.IDKey(
		[]byte(password), salt, params.Time, params.MemoryKiB, params.Threads, uint32(len(hash)), //nolint:gosec
	)
	return subtle.ConstantTimeCompare(computed, hash) == 1, nil
}

// NeedsRehash reports whether encoded was made under parameters other than current -- Time,
// MemoryKiB, Threads or KeyLen any different from what current specifies now. A caller that just
// verified a password successfully can use this to decide whether to call HashPassword again with
// current and overwrite the stored value: docs/security.md section 3.2's "formato de armazenamento
// que carregue os parâmetros, para permitir reidratação quando eles mudarem" is this exact
// transparent-upgrade path, not a migration script run once against every row.
func NeedsRehash(encoded string, current PasswordParams) (bool, error) {
	params, _, _, err := decodePHC(encoded)
	if err != nil {
		return false, err
	}
	return params != current, nil
}

const (
	argon2idVariant = "argon2id"
	phcFieldCount   = 6 // "", "argon2id", "v=19", "m=...,t=...,p=...", salt, hash
)

func encodePHC(params PasswordParams, salt, hash []byte) string {
	return fmt.Sprintf("$%s$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2idVariant, argon2.Version, params.MemoryKiB, params.Time, params.Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	)
}

func decodePHC(encoded string) (params PasswordParams, salt, hash []byte, err error) {
	fields := strings.Split(encoded, "$")
	if len(fields) != phcFieldCount || fields[0] != "" {
		return PasswordParams{}, nil, nil, fmt.Errorf("%w: wrong number of fields", ErrMalformedPasswordHash)
	}
	if fields[1] != argon2idVariant {
		return PasswordParams{}, nil, nil, fmt.Errorf("%w: %q", ErrUnsupportedPasswordHash, fields[1])
	}

	version, err := parseUintField(fields[2], "v")
	if err != nil {
		return PasswordParams{}, nil, nil, err
	}
	if version != argon2.Version {
		return PasswordParams{}, nil, nil, fmt.Errorf("%w: version %d", ErrUnsupportedPasswordHash, version)
	}

	memTimeThreads := strings.Split(fields[3], ",")
	if len(memTimeThreads) != 3 {
		return PasswordParams{}, nil, nil, fmt.Errorf("%w: malformed parameter list", ErrMalformedPasswordHash)
	}
	m, err := parseUintField(memTimeThreads[0], "m")
	if err != nil {
		return PasswordParams{}, nil, nil, err
	}
	t, err := parseUintField(memTimeThreads[1], "t")
	if err != nil {
		return PasswordParams{}, nil, nil, err
	}
	p, err := parseUintField(memTimeThreads[2], "p")
	if err != nil {
		return PasswordParams{}, nil, nil, err
	}
	// Task SECURITY-MAKE-CHECK, gosec G115: PasswordParams.Threads is uint8, but parseUintField
	// parses any field it names as a plain uint32, so a "p" this large has to be refused explicitly
	// -- uint8(p) below would otherwise wrap it silently (p=300 becoming 44) rather than erroring,
	// which is exactly the "fail loud, not silently wrong" this codebase's own convention on error
	// handling asks for. A hash this codebase itself produced always round-trips within range; only
	// a corrupted or hand-crafted PHC string could ever reach this.
	if p > math.MaxUint8 {
		return PasswordParams{}, nil, nil, fmt.Errorf("%w: p=%d exceeds uint8", ErrMalformedPasswordHash, p)
	}

	salt, err = base64.RawStdEncoding.DecodeString(fields[4])
	if err != nil {
		return PasswordParams{}, nil, nil, fmt.Errorf("%w: salt: %v", ErrMalformedPasswordHash, err)
	}
	hash, err = base64.RawStdEncoding.DecodeString(fields[5])
	if err != nil {
		return PasswordParams{}, nil, nil, fmt.Errorf("%w: hash: %v", ErrMalformedPasswordHash, err)
	}

	params = PasswordParams{
		Time:      t,
		MemoryKiB: m,
		Threads:   uint8(p), //nolint:gosec // G115: bounds-checked above (p > math.MaxUint8 already refused)
		// G115 false positive on both: len() of a decoded byte slice is never negative, and could
		// only exceed uint32's own range at a hash/salt field literally gigabytes long -- not a
		// shape base64.DecodeString on a PHC field ever produces.
		KeyLen:  uint32(len(hash)), //nolint:gosec
		SaltLen: uint32(len(salt)), //nolint:gosec
	}
	return params, salt, hash, nil
}

// parseUintField parses "<name>=<digits>" as it appears within a PHC field, e.g. "v=19" or the
// "m", "t", "p" pieces of "m=19456,t=2,p=1", and returns the numeric value.
func parseUintField(field, name string) (uint32, error) {
	prefix := name + "="
	if !strings.HasPrefix(field, prefix) {
		return 0, fmt.Errorf("%w: expected %q, got %q", ErrMalformedPasswordHash, prefix, field)
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(field, prefix), 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%w: %s: %v", ErrMalformedPasswordHash, name, err)
	}
	return uint32(n), nil
}
