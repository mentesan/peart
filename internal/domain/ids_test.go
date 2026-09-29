// SPDX-License-Identifier: AGPL-3.0-only

package domain

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestNewULIDOrdersByGenerationTime is the property the task exists to prove: comparing ID
// strings lexicographically reproduces the order they were generated in, across distinct
// timestamps spread over real time.
func TestNewULIDOrdersByGenerationTime(t *testing.T) {
	g := NewIDGenerator()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	var generated []string
	for i := 0; i < 50; i++ {
		generated = append(generated, g.NewULID(base.Add(time.Duration(i)*time.Millisecond)))
	}

	sorted := append([]string(nil), generated...)
	sort.Strings(sorted)

	for i := range generated {
		if generated[i] != sorted[i] {
			t.Fatalf("index %d: generated order %v, lexicographic order %v", i, generated, sorted)
		}
	}
}

// TestNewULIDOrdersWithinTheSameMillisecond is the sharper form of the same property: several IDs
// timestamped at the exact same instant must still sort in call order, which only holds because
// the entropy source increments instead of drawing fresh random bytes within a millisecond. This
// is the realistic case, not the edge case: a bulk coverage action can mint hundreds of rows
// inside a single millisecond.
func TestNewULIDOrdersWithinTheSameMillisecond(t *testing.T) {
	g := NewIDGenerator()
	instant := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	var generated []string
	for i := 0; i < 2000; i++ {
		generated = append(generated, g.NewULID(instant))
	}

	sorted := append([]string(nil), generated...)
	sort.Strings(sorted)

	for i := range generated {
		if generated[i] != sorted[i] {
			t.Fatalf("index %d: generated order diverges from lexicographic order", i)
		}
	}
}

// TestNewULIDConcurrentUseIsRaceFree exercises the reason IDGenerator wraps a
// LockedMonotonicReader instead of the bare monotonic source, which the oklog/ulid docs state is
// not safe for concurrent use. Run with -race, which make check already does for every package.
func TestNewULIDConcurrentUseIsRaceFree(t *testing.T) {
	g := NewIDGenerator()
	now := time.Now()

	var mu sync.Mutex
	seen := make(map[string]bool)
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := g.NewULID(now)
			mu.Lock()
			defer mu.Unlock()
			if seen[id] {
				t.Errorf("duplicate id generated concurrently: %s", id)
			}
			seen[id] = true
		}()
	}
	wg.Wait()

	if len(seen) != 200 {
		t.Fatalf("got %d distinct ids, want 200", len(seen))
	}
}

func TestNewULIDLength(t *testing.T) {
	g := NewIDGenerator()
	id := g.NewULID(time.Now())
	if len(id) != 26 {
		t.Errorf("len(%q) = %d, want 26 (Crockford base32 ULID)", id, len(id))
	}
}

func TestEngagementCode(t *testing.T) {
	cases := []struct {
		year int
		seq  int
		want string
	}{
		{2026, 1, "2026-001"},
		{2026, 14, "2026-014"},
		{2026, 99, "2026-099"},
		{2026, 100, "2026-100"},
		{2026, 999, "2026-999"},
		// Growth past three digits: still unambiguous, still parses back correctly by splitting
		// on the last hyphen, never truncated to fit a fixed width.
		{2026, 1000, "2026-1000"},
		{2026, 12345, "2026-12345"},
	}
	for _, c := range cases {
		t.Run(c.want, func(t *testing.T) {
			got := EngagementCode(c.year, c.seq)
			if got != c.want {
				t.Errorf("EngagementCode(%d, %d) = %q, want %q", c.year, c.seq, got, c.want)
			}
		})
	}
}

func TestFindingDisplayID(t *testing.T) {
	cases := []struct {
		engagementCode string
		seq            int
		want           string
	}{
		{"2026-014", 1, "2026-014-01"},
		{"2026-014", 7, "2026-014-07"},
		{"2026-014", 99, "2026-014-99"},
		// The boundary the task calls out explicitly: past 99, the format grows instead of
		// wrapping to "00" or truncating to a single digit.
		{"2026-014", 100, "2026-014-100"},
		{"2026-014", 107, "2026-014-107"},
		{"2026-014", 1234, "2026-014-1234"},
	}
	for _, c := range cases {
		t.Run(c.want, func(t *testing.T) {
			got := FindingDisplayID(c.engagementCode, c.seq)
			if got != c.want {
				t.Errorf("FindingDisplayID(%q, %d) = %q, want %q",
					c.engagementCode, c.seq, got, c.want)
			}
		})
	}
}

// TestFindingDisplayIDNoCollisionAcrossTheHundredBoundary is the concrete, mechanical proof of
// "does not break the format ambiguously": every seq from 1 to 500 must produce a distinct
// display ID for the same engagement. A padding scheme that wrapped, truncated or otherwise lost
// information at the 99/100 boundary would show up here as a duplicate.
func TestFindingDisplayIDNoCollisionAcrossTheHundredBoundary(t *testing.T) {
	seen := make(map[string]int)
	for seq := 1; seq <= 500; seq++ {
		id := FindingDisplayID("2026-014", seq)
		if prev, ok := seen[id]; ok {
			t.Fatalf("seq %d and seq %d both produced %q", prev, seq, id)
		}
		seen[id] = seq
	}
}

// TestFindingDisplayIDSplitsUnambiguouslyOnTheLastHyphen documents and checks the actual parsing
// rule this format relies on: everything after the last hyphen is the finding sequence,
// everything before it is the engagement code, regardless of how many digits either side has.
// Fixed-width slicing would be the wrong way to parse this and is not what any part of the system
// does; splitting on the last hyphen is.
func TestFindingDisplayIDSplitsUnambiguouslyOnTheLastHyphen(t *testing.T) {
	cases := []struct {
		engagementCode string
		seq            int
	}{
		{"2026-014", 7},
		{"2026-014", 107},
		{"2026-1000", 7},
		{"2026-1000", 107},
	}
	for _, c := range cases {
		id := FindingDisplayID(c.engagementCode, c.seq)
		i := strings.LastIndexByte(id, '-')
		gotCode, gotSeq := id[:i], id[i+1:]
		wantSeq := fmt.Sprintf("%02d", c.seq)
		if gotCode != c.engagementCode || gotSeq != wantSeq {
			t.Errorf("splitting %q on the last hyphen gave (%q, %q), want (%q, %q)",
				id, gotCode, gotSeq, c.engagementCode, wantSeq)
		}
	}
}
