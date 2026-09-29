// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// AttemptState tracks consecutive authentication failures and the resulting lockout window. It has
// the same shape whether it counts failures per account -- user_account.failed_attempts and
// locked_until, which this mirrors column for column -- or per origin (source IP), which has no
// dedicated table yet: the caller decides how to store and key each dimension (internal/store for
// the per-account case, once account persistence exists; an in-memory map keyed by IP is a
// reasonable choice for the per-origin case, since state an attacker can wait out across a process
// restart has already lost most of its value). Nothing in this file reads or writes either.
type AttemptState struct {
	Count       int
	LockedUntil *time.Time
}

// IsLocked reports whether s is still within its lockout window at now.
func (s AttemptState) IsLocked(now time.Time) bool {
	return s.LockedUntil != nil && now.Before(*s.LockedUntil)
}

// RecordFailure returns s with Count incremented and LockedUntil set to now plus
// ProgressiveDelay(Count): docs/security.md section 3.2's "atraso progressivo" applies from the
// first failure, not after some free allowance -- there is no threshold parameter here because the
// document names none, and inventing one would be an arbitrary number nothing asked for.
func RecordFailure(s AttemptState, now time.Time) AttemptState {
	s.Count++
	until := now.Add(ProgressiveDelay(s.Count))
	s.LockedUntil = &until
	return s
}

// RecordSuccess returns the zero AttemptState: a successful authentication clears the failure count
// and any lockout, the same way a correct password resets user_account.failed_attempts to 0.
func RecordSuccess() AttemptState {
	return AttemptState{}
}

// ProgressiveDelay returns how long an account or origin locks out after count consecutive
// failures: a 1 second base that doubles with each additional failure, capped at 15 minutes so a
// very large count -- an attacker deliberately failing over and over specifically to keep a
// legitimate user locked out -- does not produce an effectively permanent denial of service against
// that account.
func ProgressiveDelay(count int) time.Duration {
	const base = time.Second
	const maxDelay = 15 * time.Minute
	if count <= 0 {
		return 0
	}
	shift := count - 1
	if shift > 20 { // 2^20 seconds is already far past maxDelay; stop before any risk of overflow.
		return maxDelay
	}
	d := base * time.Duration(int64(1)<<uint(shift))
	if d > maxDelay {
		return maxDelay
	}
	return d
}

// ErrInvalidCredentials is the single, generic error CredentialChecker.Check returns whether the
// account did not exist or the password was simply wrong. docs/security.md section 3.2: "mensagens
// de erro são genéricas e idênticas para usuário inexistente e senha incorreta." A caller that
// returns any other message, or a different one for the two cases, undoes what this type exists to
// prevent -- this package can guarantee identical error value and identical work done, not what an
// HTTP handler three layers up chooses to write into a response body.
var ErrInvalidCredentials = errors.New("auth: invalid credentials")

// CredentialChecker verifies a submitted password against an account's stored hash without letting
// whether the account existed leak through response timing. It holds a dummy password hash,
// computed once at construction under the same Argon2id parameters real accounts are hashed with,
// so Check pays the same cost whether the account it was asked about is real or not.
//
// It is a type, not a package level dummy hash, for the reason domain.IDGenerator is a type and not
// a package level entropy source: CLAUDE.md forbids hidden mutable global state, and the dummy hash
// needs to be computed exactly once and then reused, which means holding it somewhere explicit,
// constructed by the caller and passed around, never behind a package variable.
type CredentialChecker struct {
	dummyHash string
}

// NewCredentialChecker computes a dummy password hash under params and returns a CredentialChecker
// ready to use. Construct one once per process (or once per PasswordParams value actually in use,
// if NeedsRehash-driven rotation means more than one is ever live at once) and reuse it; Check never
// recomputes the dummy hash itself.
func NewCredentialChecker(params PasswordParams) (*CredentialChecker, error) {
	dummyHash, err := HashPassword("this is not a real account's password", params)
	if err != nil {
		return nil, fmt.Errorf("auth: new credential checker: %w", err)
	}
	return &CredentialChecker{dummyHash: dummyHash}, nil
}

// Check verifies submittedPassword against storedHash if accountExists, or against c's dummy hash
// if it does not, so the Argon2id work Check performs -- and therefore how long it takes -- does not
// depend on accountExists. It returns nil only when accountExists is true and submittedPassword
// matches storedHash; ErrInvalidCredentials in every other case, identically. See
// TestCredentialCheckerSameErrorForMissingAccountAndWrongPassword and
// TestCredentialCheckerComparableTimingForMissingAccountAndWrongPassword.
func (c *CredentialChecker) Check(submittedPassword string, accountExists bool, storedHash string) error {
	hashToVerify := storedHash
	if !accountExists {
		hashToVerify = c.dummyHash
	}
	ok, err := VerifyPassword(submittedPassword, hashToVerify)
	if err != nil || !ok || !accountExists {
		return ErrInvalidCredentials
	}
	return nil
}

// InMemoryAttemptTracker holds an AttemptState per string key for exactly as long as the process
// holding it stays up. This file's own AttemptState comment anticipated exactly this from the
// start for the per-origin dimension ("an in-memory map keyed by IP is a reasonable choice... state
// an attacker can wait out across a process restart has already lost most of its value");
// internal/portal's login (task 6.2) extends the same reasoning to the per-account dimension too,
// because the portal process can only ever write the session and audit_event tables
// (api/openapi-portal.yaml's own header), never user_account.failed_attempts or .locked_until --
// the columns docs/security.md section 3.2 names, which stay available to whichever task builds the
// internal surface's own login, where a read-write connection makes that the natural choice
// instead.
//
// It is a type, not a package level map, for the same CLAUDE.md reason CredentialChecker is a type
// and not a package level dummy hash: constructed once by the caller and passed around, never
// hidden mutable global state.
type InMemoryAttemptTracker struct {
	mu    sync.Mutex
	state map[string]AttemptState
}

// NewInMemoryAttemptTracker returns an empty tracker, ready to use.
func NewInMemoryAttemptTracker() *InMemoryAttemptTracker {
	return &InMemoryAttemptTracker{state: make(map[string]AttemptState)}
}

// IsLocked reports whether key is currently within its lockout window at now.
func (t *InMemoryAttemptTracker) IsLocked(key string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state[key].IsLocked(now)
}

// RecordFailure records one more failure for key at now.
func (t *InMemoryAttemptTracker) RecordFailure(key string, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.state[key] = RecordFailure(t.state[key], now)
}

// RecordSuccess clears key's failure count and lockout.
func (t *InMemoryAttemptTracker) RecordSuccess(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.state[key] = RecordSuccess()
}
