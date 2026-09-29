// SPDX-License-Identifier: AGPL-3.0-only

package domain

import (
	"sort"
	"time"
)

// RetestOutcome is the minimal view of a retest that DeriveVerificationStatus needs: when it was
// performed, when the row was created (the tiebreaker for two retests on the same date), and what
// it found. It is not the full retest entity; internal/store owns that shape and the columns that
// do not matter to this derivation.
type RetestOutcome struct {
	PerformedOn time.Time
	CreatedAt   time.Time
	Result      RetestResult
}

// DeriveVerificationStatus computes a finding's verification status from its full retest history,
// exactly per the table in docs/data-model.md section 4.2: the outcome depends on the most recent
// retest, ordered by PerformedOn and then by CreatedAt, and, when that outcome is ineffective, on
// whether an effective retest precedes it anywhere in the history.
//
// A partially effective result does not count as effective for that check. Something that was
// only ever partially fixed and then fails a later retest was never confirmed fixed, so it cannot
// regress from fixed; it stays open, it does not reopen.
//
// This is the only place in the system that decides verification status. Persisting the result is
// exclusively the retest service's job, in the same transaction as the retest mutation that
// changed the history (task 2.8); no function here writes anything, because this package does no
// I/O and has nowhere to write it to.
func DeriveVerificationStatus(retests []RetestOutcome) VerificationStatus {
	if len(retests) == 0 {
		return VerificationOpen
	}

	sorted := append([]RetestOutcome(nil), retests...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].PerformedOn.Equal(sorted[j].PerformedOn) {
			return sorted[i].PerformedOn.Before(sorted[j].PerformedOn)
		}
		return sorted[i].CreatedAt.Before(sorted[j].CreatedAt)
	})

	earlier := sorted[:len(sorted)-1]
	last := sorted[len(sorted)-1]

	switch last.Result {
	case RetestEffective:
		return VerificationFixed
	case RetestPartiallyEffective:
		return VerificationPartiallyFixed
	case RetestIneffective:
		for _, r := range earlier {
			if r.Result == RetestEffective {
				return VerificationReopened
			}
		}
		return VerificationOpen
	default:
		// Unreachable for a RetestOutcome built from a validated RetestResult; see ParseRetestResult.
		// Not a panic: an invalid Result here is a caller bug, not a data condition this package
		// can prove impossible by construction, since RetestResult is a string underneath.
		return VerificationOpen
	}
}
