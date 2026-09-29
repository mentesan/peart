// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/domain"
)

// mustCreateAccountWithRecoveryCode creates one active internal account enrolled with exactly one
// real recovery code -- generated and hashed through the same auth package functions the real
// enrollment path uses, not a literal placeholder string the way mustCreateActiveAccount's own
// recoveryCodeHashes argument elsewhere in this package gets away with, since these tests need to
// present the plaintext code back and have it genuinely match.
func mustCreateAccountWithRecoveryCode(t *testing.T, s *Store) (userID, code string) {
	t.Helper()
	ctx := context.Background()

	email := fmt.Sprintf("recovery-%d@example.com", time.Now().UnixNano())
	token := email + "-token"
	id, err := s.CreateInternalAccount(
		ctx, CLIActor(),
		email, "Recovery Test", domain.UserRolePentester, "placeholder-hash", token, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}

	rc, err := auth.GenerateRecoveryCode()
	if err != nil {
		t.Fatalf("GenerateRecoveryCode: %v", err)
	}
	if err := s.CompleteEnrollment(ctx, id, token, "real-hash", []byte("totp-secret"), []string{auth.HashRecoveryCode(rc)}); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}
	return id, rc
}

// TestConsumeRecoveryCodeMarksUsedAndReturnsTrue is task C-05's own required proof #1: presenting a
// real, unused recovery code is accepted, reported as consumed, and the row backing it is marked
// used in the database -- not merely accepted in memory.
func TestConsumeRecoveryCodeMarksUsedAndReturnsTrue(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID, code := mustCreateAccountWithRecoveryCode(t, s)

	consumed, err := s.ConsumeRecoveryCode(ctx, userID, code, time.Now().UTC())
	if err != nil {
		t.Fatalf("ConsumeRecoveryCode: %v", err)
	}
	if !consumed {
		t.Fatal("ConsumeRecoveryCode = false, want true for a real, unused code")
	}

	var usedAt sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT used_at FROM recovery_code WHERE user_id = ?`, userID).Scan(&usedAt); err != nil {
		t.Fatalf("query recovery_code: %v", err)
	}
	if !usedAt.Valid {
		t.Error("recovery_code.used_at is still NULL after a successful consume")
	}
}

// TestConsumeRecoveryCodeSameCodeTwiceFailsSecondTime is task C-05's own required proof: single use.
// Presenting the identical code a second time, sequentially, must be refused -- the row is already
// marked used from the first call.
func TestConsumeRecoveryCodeSameCodeTwiceFailsSecondTime(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID, code := mustCreateAccountWithRecoveryCode(t, s)

	first, err := s.ConsumeRecoveryCode(ctx, userID, code, time.Now().UTC())
	if err != nil {
		t.Fatalf("first ConsumeRecoveryCode: %v", err)
	}
	if !first {
		t.Fatal("first ConsumeRecoveryCode = false, want true")
	}

	second, err := s.ConsumeRecoveryCode(ctx, userID, code, time.Now().UTC())
	if err != nil {
		t.Fatalf("second ConsumeRecoveryCode: %v", err)
	}
	if second {
		t.Fatal("second ConsumeRecoveryCode = true, want false: the code was already used")
	}
}

// TestConsumeRecoveryCodeWrongCodeReturnsFalseNoWrite is task C-05's own required proof: a code that
// never matches any stored hash is refused, and refusing it never writes to the row that does exist.
func TestConsumeRecoveryCodeWrongCodeReturnsFalseNoWrite(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID, _ := mustCreateAccountWithRecoveryCode(t, s)

	consumed, err := s.ConsumeRecoveryCode(ctx, userID, "WRONGCODE-NOTREAL", time.Now().UTC())
	if err != nil {
		t.Fatalf("ConsumeRecoveryCode: %v", err)
	}
	if consumed {
		t.Fatal("ConsumeRecoveryCode = true for a code that was never issued, want false")
	}

	var usedAt sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT used_at FROM recovery_code WHERE user_id = ?`, userID).Scan(&usedAt); err != nil {
		t.Fatalf("query recovery_code: %v", err)
	}
	if usedAt.Valid {
		t.Error("recovery_code.used_at was set by a wrong code, want it left NULL")
	}
}

// TestConsumeRecoveryCodeConcurrentConsumptionOnlyOneWins is task C-05's own required proof of the
// property the whole conditional-UPDATE design exists for: two goroutines presenting the identical
// valid code at the same time must not both succeed. Exactly one ConsumeRecoveryCode call returns
// true; the other returns false, not an error -- the same outcome a genuinely wrong code produces,
// which is what makes the recovery code single-use under real concurrency rather than only under the
// ordinary case of one request at a time.
func TestConsumeRecoveryCodeConcurrentConsumptionOnlyOneWins(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	userID, code := mustCreateAccountWithRecoveryCode(t, s)

	const attempts = 8
	results := make([]bool, attempts)
	errs := make([]error, attempts)

	var wg sync.WaitGroup
	wg.Add(attempts)
	for i := 0; i < attempts; i++ {
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = s.ConsumeRecoveryCode(ctx, userID, code, time.Now().UTC())
		}(i)
	}
	wg.Wait()

	successes := 0
	for i, err := range errs {
		if err != nil {
			t.Fatalf("ConsumeRecoveryCode(goroutine %d): %v", i, err)
		}
		if results[i] {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("successes = %d across %d concurrent identical requests, want exactly 1", successes, attempts)
	}
}
