// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// severityEncodings is what a failure of either test below has to name, because the point of binding
// two of them is that whoever changes one learns where the others are instead of finding out from a
// red build months later.
const severityEncodings = "gravity order is encoded in three places: domain.Severity.Rank()" +
	" (internal/domain/types.go), the CASE in findingSortExprs (internal/store/finding.go), and the" +
	" portal's own table (web/portal/js, held to the portal contract by severity-rank-guard)"

// rankOrder returns values sorted the way domain.Severity.Rank() orders them, worst first.
func rankOrder(values []string) []string {
	out := append([]string(nil), values...)
	sort.Slice(out, func(i, j int) bool {
		return domain.Severity(out[i]).Rank() < domain.Severity(out[j]).Rank()
	})
	return out
}

// TestSeveritySortedListingFollowsRank is the first half of item 4 of task
// THE-GATE-CLOSES-ITS-LAST-FOUR-GAPS, and it goes through the production path: real rows, the real
// ListFindings, the real sort key.
//
// findingSortExprs' own comment says the CASE mirrors Rank() and that "If Rank() ever changes, this
// must change with it", and until now nothing held it to that. A test that compared the CASE against
// a list written out here would only say the CASE equals what this file believes; comparing it
// against Rank() is what makes one of them moving a failure.
func TestSeveritySortedListingFollowsRank(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	// Deliberately not in gravity order, so a listing that merely returned insertion order would
	// differ from the expected one.
	inserted := []domain.Severity{
		domain.SeverityLow, domain.SeverityCritical, domain.SeverityInfo,
		domain.SeverityHigh, domain.SeverityMedium,
	}
	values := make([]string, 0, len(inserted))
	for _, sev := range inserted {
		if _, err := s.CreateFinding(ctx, e.ID, FindingInput{
			AssetID: a.ID, Title: "finding " + string(sev), Severity: sev,
		}, nil); err != nil {
			t.Fatalf("CreateFinding(%s): %v", sev, err)
		}
		values = append(values, string(sev))
	}

	found, err := s.ListFindings(ctx, e.ID, FindingFilter{}, FindingSortSeverity, "", 100)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	got := make([]string, 0, len(found))
	for _, f := range found {
		got = append(got, string(f.Severity))
	}

	want := rankOrder(values)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("the severity sort returned %v and Rank() orders them %v.\n%s",
			got, want, severityEncodings)
	}
}

// TestSeverityCaseRanksAnUnknownValueLast is the other half, and it exists because the row the
// contract asks for cannot be written.
//
// migrations/0001_init.sql constrains the column with CHECK (severity IN ('critical', 'high',
// 'medium', 'low', 'info')), so a finding carrying an unknown severity is refused by the database
// and the ELSE arm of the CASE is unreachable through any insert. Rank() still has a default arm,
// documented as "an invalid Severity ranks past the last valid one, never first", and the two arms
// agreeing is exactly the kind of thing that rots unobserved. So the expression is applied here to
// values supplied directly, which is the only way to reach it, and it is the production expression
// text and not a copy of it.
func TestSeverityCaseRanksAnUnknownValueLast(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	values := []string{"low", "critical", "not-a-severity", "info", "high", "medium"}
	placeholders := make([]string, len(values))
	args := make([]any, len(values))
	for i, v := range values {
		placeholders[i] = "(?)"
		args[i] = v
	}
	// The expression comes from the allowlist rather than being retyped: a retyped copy would pass
	// while production diverged, which is the failure this whole test is against.
	//
	// #nosec G202 -- the two things concatenated are both written in this package and neither can be
	// influenced from outside it: the placeholder list is one "?" per value, built in the loop above,
	// and the ordering expression is read from findingSortExprs, the allowlist CLAUDE.md invariant 5
	// requires an ordering column to come from. Every value travels bound, in args. Reading the
	// expression instead of retyping it is the point of the test, so there is no version of this that
	// avoids the concatenation and still proves anything.
	query := `WITH s(severity) AS (VALUES ` + strings.Join(placeholders, ",") + `) ` +
		`SELECT severity FROM s ORDER BY ` + findingSortExprs[FindingSortSeverity].expr

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		t.Fatalf("order by the severity expression: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var got []string
	for rows.Next() {
		var sev string
		if err := rows.Scan(&sev); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got = append(got, sev)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}

	want := rankOrder(values)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("the CASE orders %v and Rank() orders them %v.\n%s", got, want, severityEncodings)
	}
	if got[len(got)-1] != "not-a-severity" {
		t.Errorf("an unknown severity sorted to position %d of %d, not last: a value that slipped past"+
			" validation must never jump ahead of a real one", len(got), len(got))
	}
}
