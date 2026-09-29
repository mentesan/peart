// SPDX-License-Identifier: AGPL-3.0-only

package domain

import (
	"testing"
	"time"
)

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func instant(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestDeriveVerificationStatus(t *testing.T) {
	cases := []struct {
		name    string
		retests []RetestOutcome
		want    VerificationStatus
	}{
		{
			name:    "no retest",
			retests: nil,
			want:    VerificationOpen,
		},
		{
			name: "single effective",
			retests: []RetestOutcome{
				{PerformedOn: day("2026-01-10"), CreatedAt: instant("2026-01-10T10:00:00Z"), Result: RetestEffective},
			},
			want: VerificationFixed,
		},
		{
			name: "single partially effective",
			retests: []RetestOutcome{
				{PerformedOn: day("2026-01-10"), CreatedAt: instant("2026-01-10T10:00:00Z"), Result: RetestPartiallyEffective},
			},
			want: VerificationPartiallyFixed,
		},
		{
			name: "single ineffective, nothing before it",
			retests: []RetestOutcome{
				{PerformedOn: day("2026-01-10"), CreatedAt: instant("2026-01-10T10:00:00Z"), Result: RetestIneffective},
			},
			want: VerificationOpen,
		},
		{
			name: "effective then ineffective: a real regression",
			retests: []RetestOutcome{
				{PerformedOn: day("2026-01-10"), CreatedAt: instant("2026-01-10T10:00:00Z"), Result: RetestEffective},
				{PerformedOn: day("2026-02-10"), CreatedAt: instant("2026-02-10T10:00:00Z"), Result: RetestIneffective},
			},
			want: VerificationReopened,
		},
		{
			name: "partially effective then ineffective: never truly fixed, so open, not reopened",
			// This is the case where the mermaid diagram in docs/data-model.md section 4.2, read
			// as a literal state walk (open -> partially_fixed -> reopened), disagrees with the
			// prose table, which the document calls "the complete rule" and which only promotes
			// to reopened when an actual effective retest preceded the last one. Implemented per
			// the table: "partially effective" is not "effective", and something that was never
			// confirmed fixed cannot regress from fixed.
			retests: []RetestOutcome{
				{PerformedOn: day("2026-01-10"), CreatedAt: instant("2026-01-10T10:00:00Z"), Result: RetestPartiallyEffective},
				{PerformedOn: day("2026-02-10"), CreatedAt: instant("2026-02-10T10:00:00Z"), Result: RetestIneffective},
			},
			want: VerificationOpen,
		},
		{
			name: "effective long ago, wobbling since, still counts as reopened",
			retests: []RetestOutcome{
				{PerformedOn: day("2026-01-01"), CreatedAt: instant("2026-01-01T10:00:00Z"), Result: RetestEffective},
				{PerformedOn: day("2026-02-01"), CreatedAt: instant("2026-02-01T10:00:00Z"), Result: RetestPartiallyEffective},
				{PerformedOn: day("2026-03-01"), CreatedAt: instant("2026-03-01T10:00:00Z"), Result: RetestIneffective},
			},
			want: VerificationReopened,
		},
		{
			name: "reopened, then fixed again",
			retests: []RetestOutcome{
				{PerformedOn: day("2026-01-01"), CreatedAt: instant("2026-01-01T10:00:00Z"), Result: RetestEffective},
				{PerformedOn: day("2026-02-01"), CreatedAt: instant("2026-02-01T10:00:00Z"), Result: RetestIneffective},
				{PerformedOn: day("2026-03-01"), CreatedAt: instant("2026-03-01T10:00:00Z"), Result: RetestEffective},
			},
			want: VerificationFixed,
		},
		{
			name: "same performed_on date, tie broken by created_at, input already in that order",
			retests: []RetestOutcome{
				{PerformedOn: day("2026-01-10"), CreatedAt: instant("2026-01-10T09:00:00Z"), Result: RetestEffective},
				{PerformedOn: day("2026-01-10"), CreatedAt: instant("2026-01-10T15:00:00Z"), Result: RetestIneffective},
			},
			// Same day; the 15:00 row was created after the 09:00 row, so it is the one that
			// counts as "last", and an effective row precedes it.
			want: VerificationReopened,
		},
		{
			name: "same performed_on date, tie broken by created_at, input given in reverse order",
			retests: []RetestOutcome{
				// Deliberately passed with the later-created row first, to prove the function
				// sorts by the timestamps and does not simply trust slice order.
				{PerformedOn: day("2026-01-10"), CreatedAt: instant("2026-01-10T15:00:00Z"), Result: RetestIneffective},
				{PerformedOn: day("2026-01-10"), CreatedAt: instant("2026-01-10T09:00:00Z"), Result: RetestEffective},
			},
			want: VerificationReopened,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := DeriveVerificationStatus(c.retests)
			if got != c.want {
				t.Errorf("DeriveVerificationStatus() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestDeriveVerificationStatusDoesNotMutateInput guards against a derivation that sorts the
// caller's slice in place. A caller displaying retest history in chronological order should not
// have that order silently rearranged by asking for the derived status.
func TestDeriveVerificationStatusDoesNotMutateInput(t *testing.T) {
	retests := []RetestOutcome{
		{PerformedOn: day("2026-03-01"), CreatedAt: instant("2026-03-01T10:00:00Z"), Result: RetestIneffective},
		{PerformedOn: day("2026-01-01"), CreatedAt: instant("2026-01-01T10:00:00Z"), Result: RetestEffective},
	}
	before := append([]RetestOutcome(nil), retests...)

	DeriveVerificationStatus(retests)

	for i := range retests {
		if retests[i] != before[i] {
			t.Fatalf("input slice was reordered: got %+v, want %+v", retests, before)
		}
	}
}
