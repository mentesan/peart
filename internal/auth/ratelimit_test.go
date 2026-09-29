// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"errors"
	"sort"
	"testing"
	"time"
)

func TestProgressiveDelayDoublesAndCaps(t *testing.T) {
	cases := []struct {
		count int
		want  time.Duration
	}{
		{0, 0},
		{1, time.Second},
		{2, 2 * time.Second},
		{3, 4 * time.Second},
		{4, 8 * time.Second},
	}
	for _, c := range cases {
		if got := ProgressiveDelay(c.count); got != c.want {
			t.Errorf("ProgressiveDelay(%d) = %v, want %v", c.count, got, c.want)
		}
	}
	if got := ProgressiveDelay(1000); got != 15*time.Minute {
		t.Errorf("ProgressiveDelay(1000) = %v, want the 15 minute cap", got)
	}
}

func TestRecordFailureIncrementsAndLocks(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s := AttemptState{}

	s = RecordFailure(s, now)
	if s.Count != 1 {
		t.Fatalf("Count = %d, want 1", s.Count)
	}
	if s.LockedUntil == nil {
		t.Fatal("LockedUntil is nil after a recorded failure")
	}
	if !s.IsLocked(now.Add(500 * time.Millisecond)) {
		t.Error("state is not locked immediately after the first failure, want locked for ProgressiveDelay(1) = 1s")
	}
	if s.IsLocked(now.Add(2 * time.Second)) {
		t.Error("state is still locked well past its 1 second delay")
	}
}

func TestRecordSuccessClearsState(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s := AttemptState{}
	for i := 0; i < 5; i++ {
		s = RecordFailure(s, now)
	}
	if s.Count == 0 {
		t.Fatal("test fixture assumption broken: state has no recorded failures")
	}

	s = RecordSuccess()
	if s.Count != 0 || s.LockedUntil != nil {
		t.Fatalf("state after RecordSuccess = %+v, want zero value", s)
	}
	if s.IsLocked(now) {
		t.Error("a freshly reset state reports itself as locked")
	}
}

// TestCredentialCheckerSameErrorForMissingAccountAndWrongPassword is half of the property the task
// explicitly names: docs/security.md section 3.2's "mensagens de erro são genéricas e idênticas
// para usuário inexistente e senha incorreta."
func TestCredentialCheckerSameErrorForMissingAccountAndWrongPassword(t *testing.T) {
	checker, err := NewCredentialChecker(fastTestParams)
	if err != nil {
		t.Fatalf("NewCredentialChecker: %v", err)
	}
	realHash, err := HashPassword("correct horse battery staple", fastTestParams)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	errWrongPassword := checker.Check("not the right password", true, realHash)
	errMissingAccount := checker.Check("not the right password", false, "")

	if !errors.Is(errWrongPassword, ErrInvalidCredentials) {
		t.Fatalf("wrong password: err = %v, want ErrInvalidCredentials", errWrongPassword)
	}
	if !errors.Is(errMissingAccount, ErrInvalidCredentials) {
		t.Fatalf("missing account: err = %v, want ErrInvalidCredentials", errMissingAccount)
	}
	if errWrongPassword != errMissingAccount {
		t.Fatalf("the two cases returned different error values: %v vs %v, want the identical error", errWrongPassword, errMissingAccount)
	}
}

func TestCredentialCheckerAcceptsCorrectPasswordOnRealAccount(t *testing.T) {
	checker, err := NewCredentialChecker(fastTestParams)
	if err != nil {
		t.Fatalf("NewCredentialChecker: %v", err)
	}
	realHash, err := HashPassword("correct horse battery staple", fastTestParams)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	if err := checker.Check("correct horse battery staple", true, realHash); err != nil {
		t.Fatalf("Check with the correct password on a real account: %v, want nil", err)
	}
}

// TestCredentialCheckerComparableTimingForMissingAccountAndWrongPassword is the other half of the
// task's named property, and the one it warns is easy to forget: response time itself must not
// distinguish the two cases, docs/security.md section 3.2's "o tempo de resposta não deve permitir
// enumeração de contas."
//
// It interleaves the two cases call by call, rather than timing one block and then the other, so a
// system-wide slowdown partway through the run (scheduling jitter, thermal throttling, a GC pause)
// hits both cases' samples rather than skewing whichever case happened to run first. It compares
// medians rather than sums or means, for the same reason: one outlier sample should not decide the
// result. The tolerance is generous, to stay stable on a loaded machine, but nowhere close to
// absorbing the actual bug this guards against -- a naive implementation that skips Argon2id
// entirely for a nonexistent account responds in microseconds instead of the milliseconds a real
// verification costs under fastTestParams, easily two or three orders of magnitude apart.
func TestCredentialCheckerComparableTimingForMissingAccountAndWrongPassword(t *testing.T) {
	checker, err := NewCredentialChecker(fastTestParams)
	if err != nil {
		t.Fatalf("NewCredentialChecker: %v", err)
	}
	realHash, err := HashPassword("correct horse battery staple", fastTestParams)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	const rounds = 25
	var wrongPasswordSamples, missingAccountSamples []time.Duration
	for i := 0; i < rounds; i++ {
		wrongPasswordSamples = append(wrongPasswordSamples, timeOnce(func() {
			_ = checker.Check("not the right password", true, realHash)
		}))
		missingAccountSamples = append(missingAccountSamples, timeOnce(func() {
			_ = checker.Check("not the right password", false, "")
		}))
	}

	wrongPasswordMedian := median(wrongPasswordSamples)
	missingAccountMedian := median(missingAccountSamples)

	ratio := float64(missingAccountMedian) / float64(wrongPasswordMedian)
	if ratio < 0.4 || ratio > 2.5 {
		t.Fatalf("median wrong-password check = %v, median missing-account check = %v (ratio %.2f), want within 0.4x-2.5x of each other",
			wrongPasswordMedian, missingAccountMedian, ratio)
	}
}

func timeOnce(fn func()) time.Duration {
	start := time.Now()
	fn()
	return time.Since(start)
}

func median(samples []time.Duration) time.Duration {
	sorted := append([]time.Duration(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	return sorted[len(sorted)/2]
}

// ---------------------------------------------------------------------------------------------
// InMemoryAttemptTracker
// ---------------------------------------------------------------------------------------------

func TestInMemoryAttemptTrackerLocksAfterFailure(t *testing.T) {
	tr := NewInMemoryAttemptTracker()
	now := time.Now()

	if tr.IsLocked("alice@example.com", now) {
		t.Fatal("a key nothing was ever recorded against is locked")
	}
	tr.RecordFailure("alice@example.com", now)
	if !tr.IsLocked("alice@example.com", now) {
		t.Fatal("IsLocked = false right after a recorded failure")
	}
}

func TestInMemoryAttemptTrackerKeysAreIndependent(t *testing.T) {
	tr := NewInMemoryAttemptTracker()
	now := time.Now()

	tr.RecordFailure("alice@example.com", now)
	if tr.IsLocked("bob@example.com", now) {
		t.Fatal("a failure recorded against one key locked a different one")
	}
}

func TestInMemoryAttemptTrackerRecordSuccessClearsLockout(t *testing.T) {
	tr := NewInMemoryAttemptTracker()
	now := time.Now()

	tr.RecordFailure("alice@example.com", now)
	if !tr.IsLocked("alice@example.com", now) {
		t.Fatal("expected locked after a failure")
	}
	tr.RecordSuccess("alice@example.com")
	if tr.IsLocked("alice@example.com", now) {
		t.Fatal("IsLocked = true right after RecordSuccess")
	}
}

func TestInMemoryAttemptTrackerLockoutExpires(t *testing.T) {
	tr := NewInMemoryAttemptTracker()
	now := time.Now()

	tr.RecordFailure("alice@example.com", now)
	later := now.Add(ProgressiveDelay(1) + time.Second)
	if tr.IsLocked("alice@example.com", later) {
		t.Fatal("IsLocked = true after the lockout window has passed")
	}
}

// TestInMemoryAttemptTrackerConcurrentUse is the reason this type holds a mutex at all: two
// goroutines recording failures for the same key must never race, the shape a shared HTTP handler
// actually exercises it under.
func TestInMemoryAttemptTrackerConcurrentUse(t *testing.T) {
	tr := NewInMemoryAttemptTracker()
	now := time.Now()

	done := make(chan struct{})
	for i := 0; i < 50; i++ {
		go func() {
			tr.RecordFailure("shared-key", now)
			tr.IsLocked("shared-key", now)
			done <- struct{}{}
		}()
	}
	for i := 0; i < 50; i++ {
		<-done
	}
}
