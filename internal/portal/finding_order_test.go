// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// severitiesOf reads the effective severity of each summary in the order they came back, which is
// what the client sees down the screen.
func severitiesOf(got []PortalFindingSummary) []string {
	out := make([]string, 0, len(got))
	for _, s := range got {
		if s.SeverityAdjusted != nil {
			out = append(out, *s.SeverityAdjusted)
			continue
		}
		out = append(out, s.Severity)
	}
	return out
}

// TestListFindingsPutsTheWorstFirst is criteria 1 and 2. The default was fr.created_at, the order
// things were published in, and a real delivery came out Medium, Informational, Low, Low, Low,
// Informational: the client opened the portal and the first thing on screen was not the worst thing
// found.
//
// The severities here are deliberately chosen so that alphabetical order and severity order
// disagree. Sorted as text, "critical" < "high" < "info" < "low" < "medium", which puts
// info third and medium last; by gravity, info is last. A list of only critical
// and high would pass both ways and prove nothing.
func TestListFindingsPutsTheWorstFirst(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)

	// Published in an order that is neither severity order nor its reverse, so passing cannot be an
	// accident of insertion.
	for _, sev := range []domain.Severity{
		domain.SeverityMedium, domain.SeverityInfo, domain.SeverityCritical,
		domain.SeverityLow, domain.SeverityHigh,
	} {
		s := sev
		mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) {
			in.Severity = s
			in.Title = "Finding " + string(s)
		})
	}

	got, err := rs.ListFindings(context.Background(), testActor(client.ID), e.ID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}

	want := []string{"critical", "high", "medium", "low", "info"}
	gotSev := severitiesOf(got)
	if len(gotSev) != len(want) {
		t.Fatalf("got %d findings %v, want %d", len(gotSev), gotSev, len(want))
	}
	for i := range want {
		if gotSev[i] != want[i] {
			t.Fatalf("the list came back %v, want %v. The client opens the portal and reads down the"+
				" screen: the first row has to be the worst thing found, and sorting the labels as"+
				" text would put info third", gotSev, want)
		}
	}
}

// TestListFindingsOrdersByTheSeverityTheClientSees is criterion 3. Severity can be adjusted after the
// fact, and the adjusted value is what the screen shows; ordering by the original would put a finding
// somewhere its own row contradicts.
func TestListFindingsOrdersByTheSeverityTheClientSees(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)

	// Filed low, adjusted to critical: by its filed severity it sorts last, by the one the client
	// reads it sorts first.
	adjusted := domain.SeverityCritical
	mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) {
		in.Severity = domain.SeverityLow
		in.SeverityAdjusted = &adjusted
		// The schema refuses an adjustment with no reason (CHECK severity_adjusted IS NULL OR
		// severity_adjust_reason <> ''), which is the database insisting that a severity change
		// carries why.
		in.SeverityAdjustReason = "escalated after review"
		in.Title = "Filed low, adjusted critical"
	})
	mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) {
		in.Severity = domain.SeverityHigh
		in.Title = "Plain high"
	})

	got, err := rs.ListFindings(context.Background(), testActor(client.ID), e.ID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	gotSev := severitiesOf(got)
	want := []string{"critical", "high"}
	for i := range want {
		if i >= len(gotSev) || gotSev[i] != want[i] {
			t.Fatalf("the list came back %v, want %v: a finding adjusted to critical has to sort where"+
				" its own row says it is, not where it was first filed", gotSev, want)
		}
	}
}

// TestListFindingsOrderIsStableAcrossLoads is what the display_id tie-break is for. Two loads of the
// same list must come out the same, or the screen looks shuffled for a reason no reader can name.
func TestListFindingsOrderIsStableAcrossLoads(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)

	for i := 0; i < 5; i++ {
		mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) {
			in.Severity = domain.SeverityMedium
		})
	}

	first, err := rs.ListFindings(context.Background(), testActor(client.ID), e.ID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings (first): %v", err)
	}
	second, err := rs.ListFindings(context.Background(), testActor(client.ID), e.ID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings (second): %v", err)
	}
	for i := range first {
		if first[i].DisplayID != second[i].DisplayID {
			t.Fatalf("two loads of the same list disagree at position %d: %q then %q. Five findings of"+
				" the same severity have to break their tie the same way every time",
				i, first[i].DisplayID, second[i].DisplayID)
		}
	}
}
