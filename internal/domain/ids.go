// SPDX-License-Identifier: AGPL-3.0-only

package domain

import (
	"crypto/rand"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"
)

// IDGenerator produces primary key identifiers. It holds the monotonic entropy state a ULID needs
// to guarantee that two identifiers generated in the same millisecond still sort in the order they
// were generated, not in whatever order fresh random bytes happened to land in: see NewULID.
//
// That state is exactly why this is a type instead of a package-level function. CLAUDE.md forbids
// mutable global state, and a monotonic entropy source is mutable state by definition, so it is
// constructed once by the caller and passed around like any other dependency, never hidden behind
// a package-level variable.
type IDGenerator struct {
	entropy *ulid.LockedMonotonicReader
}

// NewIDGenerator returns an IDGenerator that reads randomness from crypto/rand and is safe for
// concurrent use by multiple goroutines calling NewULID on the same instance.
func NewIDGenerator() *IDGenerator {
	return &IDGenerator{
		entropy: &ulid.LockedMonotonicReader{MonotonicReader: ulid.Monotonic(rand.Reader, 0)},
	}
}

// NewULID returns a new identifier timestamped at t, encoded as 26 characters of Crockford
// base32. Comparing two ID strings from calls to NewULID on the same *IDGenerator with the usual
// string "<" operator agrees with the order t was passed in, including when several calls share
// the same millisecond, because the entropy source increments instead of drawing fresh random
// bits within a millisecond.
//
// t is a parameter rather than read internally from the wall clock so that ordering can be
// asserted deterministically in a test instead of depending on real elapsed time between calls;
// callers pass time.Now().UTC() when creating a real row.
func (g *IDGenerator) NewULID(t time.Time) string {
	return ulid.MustNew(ulid.Timestamp(t), g.entropy).String()
}

// EngagementCode returns the human readable code for the seq-th engagement created in year, in
// the <YEAR>-<SEQ> format docs/prd.md section 4.3 documents, e.g. "2026-014" for the 14th
// engagement of 2026. seq is padded to at least three digits, matching that example, and grows
// past three digits without truncating or wrapping if a single year ever has more than 999
// engagements: %03d only ever adds leading zeros, it never drops a digit.
//
// seq is supplied by the caller, never computed here. Assigning the next sequence number for a
// year means reading how many engagements that year already has, which is a database query and
// therefore internal/store's job (task 2.4), not this package's; this function only formats an
// already-decided number.
func EngagementCode(year int, seq int) string {
	return fmt.Sprintf("%04d-%03d", year, seq)
}

// FindingDisplayID returns the identifier the client sees and quotes back in email and meetings:
// <engagement code>-<seq>, e.g. "2026-014-07" for the 7th finding raised in engagement "2026-014".
// seq is padded to at least two digits and grows past that once an engagement has more than 99
// findings, e.g. "2026-014-107". docs/data-model.md section 5 fixes this explicitly: there is no
// ceiling of 99 and no CHECK suggesting one, because %02d never truncates, only pads.
//
// engagementCode and seq are both supplied by the caller. seq comes from
// engagement.finding_seq, a monotonic counter that never decrements even after a finding is
// deleted; assigning it is internal/store's job (task 2.5), not this package's. The identifier
// this function returns is immutable forever once assigned: nothing in this package recomputes
// it, and no caller should either.
func FindingDisplayID(engagementCode string, seq int) string {
	return fmt.Sprintf("%s-%02d", engagementCode, seq)
}
