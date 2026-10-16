// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// attributionFixture is one engagement with one asset and one internal account, which is all every
// case below needs before it starts changing exactly one thing.
type attributionFixture struct {
	store        *Store
	engagementID string
	assetID      string
	userID       string
}

func newAttributionFixture(t *testing.T) attributionFixture {
	t.Helper()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	eng := mustCreateEngagement(t, s, client.ID)
	asset := mustCreateAsset(t, s, eng.ID)
	return attributionFixture{
		store:        s,
		engagementID: eng.ID,
		assetID:      asset.ID,
		userID:       mustCreateAccount(t, s, "pentester@example.com", "Pentester"),
	}
}

func mustCreateAccount(t *testing.T, s *Store, email, name string) string {
	t.Helper()
	id, err := s.CreateInternalAccount(context.Background(), CLIActor(), email, name,
		domain.UserRolePentester, "placeholder-hash", "token-"+email, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateInternalAccount(%s): %v", email, err)
	}
	// An internal account is born inactive, because the schema makes TOTP mandatory for an active
	// one and enrolment has not happened yet. These cases are about an account that has been
	// working, so it is activated here and the deactivation case below turns it off again.
	if _, err := s.db.ExecContext(context.Background(),
		`UPDATE user_account SET totp_enabled = 1, is_active = 1 WHERE id = ?`, id); err != nil {
		t.Fatalf("activate account: %v", err)
	}
	return id
}

// mustPublishForAttribution gives the finding a revision and points published_revision_id at it, which is what
// the first condition of the count reads.
func mustPublishForAttribution(t *testing.T, s *Store, findingID string) {
	t.Helper()
	revID := findingID + "-rev"
	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(context.Background(), `
		INSERT INTO finding_revision (id, finding_id, number, snapshot, content_hash, note, created_at)
		VALUES (?, ?, 1, '{}', ?, '', ?)`, revID, findingID, revID+"-hash", now); err != nil {
		t.Fatalf("insert finding revision: %v", err)
	}
	if _, err := s.db.ExecContext(context.Background(),
		`UPDATE finding SET published_revision_id = ? WHERE id = ?`, revID, findingID); err != nil {
		t.Fatalf("set published_revision_id: %v", err)
	}
}

// mustReleaseReport gives the engagement a released report, the second condition, and returns its
// id so a case can withdraw it again.
func mustReleaseReport(t *testing.T, s *Store, engagementID, userID string) string {
	t.Helper()
	id := "report-" + engagementID
	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(context.Background(), `
		INSERT INTO generated_report (
			id, engagement_id, profile_name, format, locale, status,
			storage_path, size_bytes, sha256, generated_by, generated_at, released_at, released_by
		) VALUES (?, ?, 'Profile', 'pdf', 'en', 'ready', 'p', 1, 'h', ?, ?, ?, ?)`,
		id, engagementID, userID, now, now, userID); err != nil {
		t.Fatalf("insert released report: %v", err)
	}
	return id
}

// countFor sums every bucket of one account's record, for the cases that only care whether the
// finding counted at all. The profile itself is asserted by the severity cases.
func countFor(t *testing.T, s *Store, userID string) int {
	t.Helper()
	rec, err := s.FindingAttributionForUser(context.Background(), userID)
	if err != nil {
		t.Fatalf("FindingAttributionForUser: %v", err)
	}
	total := 0
	for _, c := range rec.Counts {
		total += c.Count
	}
	return total
}

// TestFindingAttributionCountsAPublishedReleasedFinding is the positive case, and the second half
// is the one that would pass with the wrong column: the effective severity is the adjusted one when
// it is set, so a finding created as high and adjusted to low counts as low and never as both.
func TestFindingAttributionCountsAPublishedReleasedFinding(t *testing.T) {
	ctx := context.Background()
	f := newAttributionFixture(t)
	finding := mustCreateFindingWith(t, f.store, f.engagementID, f.assetID,
		FindingInput{Severity: domain.SeverityHigh})
	if _, err := f.store.db.ExecContext(ctx,
		`UPDATE finding SET created_by = ? WHERE id = ?`, f.userID, finding.ID); err != nil {
		t.Fatalf("set created_by: %v", err)
	}
	mustPublishForAttribution(t, f.store, finding.ID)
	mustReleaseReport(t, f.store, f.engagementID, f.userID)

	rec, err := f.store.FindingAttributionForUser(ctx, f.userID)
	if err != nil {
		t.Fatalf("FindingAttributionForUser: %v", err)
	}
	if len(rec.Counts) != 1 || rec.Counts[0].Severity != "high" ||
		rec.Counts[0].Class != "vulnerability" || rec.Counts[0].Count != 1 {
		t.Fatalf("counts = %+v, want one vulnerability/high/1", rec.Counts)
	}
	if rec.DisplayName != "Pentester" || !rec.IsActive {
		t.Errorf("record = %+v, want the account's own name and is_active true", rec)
	}

	const adjust = `UPDATE finding
		SET severity_adjusted = 'low', severity_adjust_reason = 'measured'
		WHERE id = ?`
	if _, err := f.store.db.ExecContext(ctx, adjust, finding.ID); err != nil {
		t.Fatalf("adjust severity: %v", err)
	}
	rec, err = f.store.FindingAttributionForUser(ctx, f.userID)
	if err != nil {
		t.Fatalf("FindingAttributionForUser after adjustment: %v", err)
	}
	if len(rec.Counts) != 1 || rec.Counts[0].Severity != "low" {
		t.Fatalf("counts after adjusting high to low = %+v, want one bucket at low: the count reads"+
			" COALESCE(severity_adjusted, severity), not severity", rec.Counts)
	}
}

// TestFindingAttributionConditionsEachBiteAlone is criterion 2: one case per condition, each
// changing exactly one thing away from the positive case, so a condition that stopped working
// cannot hide behind another that still does.
func TestFindingAttributionConditionsEachBiteAlone(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name   string
		mutate func(t *testing.T, f attributionFixture, findingID, reportID string)
		want   int
		why    string
	}{
		{
			name: "an unpublished finding does not count",
			mutate: func(t *testing.T, f attributionFixture, findingID, _ string) {
				if _, err := f.store.db.ExecContext(ctx,
					`UPDATE finding SET published_revision_id = NULL WHERE id = ?`, findingID); err != nil {
					t.Fatalf("unpublish: %v", err)
				}
			},
			want: 0,
			why:  "a draft is not something anyone reported yet",
		},
		{
			name: "an engagement with no released report does not count",
			mutate: func(t *testing.T, f attributionFixture, _, reportID string) {
				if _, err := f.store.db.ExecContext(ctx,
					`DELETE FROM generated_report WHERE id = ?`, reportID); err != nil {
					t.Fatalf("delete report: %v", err)
				}
			},
			want: 0,
			why:  "the metric sits behind the review, so nothing counts before a report reached the client",
		},
		{
			name: "a finding declared false_positive does not count",
			mutate: func(t *testing.T, f attributionFixture, findingID, _ string) {
				const sql = `UPDATE finding
					SET disposition = 'false_positive', disposition_reason = 'not reproducible'
					WHERE id = ?`
				if _, err := f.store.db.ExecContext(ctx, sql, findingID); err != nil {
					t.Fatalf("set disposition: %v", err)
				}
			},
			want: 0,
			why:  "this is the condition that inverts the incentive, from how much was reported to how much held up",
		},
		{
			name: "a deactivated account keeps its record",
			mutate: func(t *testing.T, f attributionFixture, _, _ string) {
				if _, err := f.store.db.ExecContext(ctx,
					`UPDATE user_account SET is_active = 0 WHERE id = ?`, f.userID); err != nil {
					t.Fatalf("deactivate: %v", err)
				}
			},
			want: 1,
			why:  "keeping the record of someone who left is the reason this exists at all",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newAttributionFixture(t)
			finding := mustCreateFindingWith(t, f.store, f.engagementID, f.assetID,
				FindingInput{Severity: domain.SeverityHigh})
			if _, err := f.store.db.ExecContext(ctx,
				`UPDATE finding SET created_by = ? WHERE id = ?`, f.userID, finding.ID); err != nil {
				t.Fatalf("set created_by: %v", err)
			}
			mustPublishForAttribution(t, f.store, finding.ID)
			reportID := mustReleaseReport(t, f.store, f.engagementID, f.userID)
			if got := countFor(t, f.store, f.userID); got != 1 {
				t.Fatalf("the case did not start from a counted finding: count = %d, want 1", got)
			}

			tt.mutate(t, f, finding.ID, reportID)

			if got := countFor(t, f.store, f.userID); got != tt.want {
				t.Errorf("count = %d, want %d: %s", got, tt.want, tt.why)
			}
		})
	}
}

// TestFindingAttributionFallsWhenTheReportIsWithdrawn is criterion 3, and it is the case that
// proves the statistic follows the state instead of remembering it. Withdrawal clears released_at
// and nothing else; a materialised counter would need to be told.
func TestFindingAttributionFallsWhenTheReportIsWithdrawn(t *testing.T) {
	ctx := context.Background()
	f := newAttributionFixture(t)
	finding := mustCreateFindingWith(t, f.store, f.engagementID, f.assetID,
		FindingInput{Severity: domain.SeverityHigh})
	if _, err := f.store.db.ExecContext(ctx,
		`UPDATE finding SET created_by = ? WHERE id = ?`, f.userID, finding.ID); err != nil {
		t.Fatalf("set created_by: %v", err)
	}
	mustPublishForAttribution(t, f.store, finding.ID)
	reportID := mustReleaseReport(t, f.store, f.engagementID, f.userID)

	if got := countFor(t, f.store, f.userID); got != 1 {
		t.Fatalf("count before withdrawal = %d, want 1", got)
	}
	if _, err := f.store.db.ExecContext(ctx,
		`UPDATE generated_report SET released_at = NULL, released_by = NULL WHERE id = ?`,
		reportID); err != nil {
		t.Fatalf("withdraw report: %v", err)
	}
	if got := countFor(t, f.store, f.userID); got != 0 {
		t.Errorf("count after withdrawal = %d, want 0: the count is derived from released_at, and"+
			" withdrawing a report has to lower it with no further logic", got)
	}
}

// TestFindingAttributionForAllAccountsSeparatesThem checks the admin-side query keeps one record
// per account rather than folding everyone into one, and that an account with nothing counted is
// absent from the list while still answering its own route with an empty record.
func TestFindingAttributionForAllAccountsSeparatesThem(t *testing.T) {
	ctx := context.Background()
	f := newAttributionFixture(t)
	other := mustCreateAccount(t, f.store, "other@example.com", "Other")
	silent := mustCreateAccount(t, f.store, "silent@example.com", "Silent")

	for _, owner := range []string{f.userID, f.userID, other} {
		finding := mustCreateFindingWith(t, f.store, f.engagementID, f.assetID,
			FindingInput{Severity: domain.SeverityHigh})
		if _, err := f.store.db.ExecContext(ctx,
			`UPDATE finding SET created_by = ? WHERE id = ?`, owner, finding.ID); err != nil {
			t.Fatalf("set created_by: %v", err)
		}
		mustPublishForAttribution(t, f.store, finding.ID)
	}
	mustReleaseReport(t, f.store, f.engagementID, f.userID)

	all, err := f.store.FindingAttributionForAllAccounts(ctx)
	if err != nil {
		t.Fatalf("FindingAttributionForAllAccounts: %v", err)
	}
	got := map[string]int{}
	for _, rec := range all {
		for _, c := range rec.Counts {
			got[rec.UserID] += c.Count
		}
	}
	if got[f.userID] != 2 || got[other] != 1 || len(all) != 2 {
		t.Errorf("records = %+v, want two accounts with 2 and 1", all)
	}
	if _, listed := got[silent]; listed {
		t.Errorf("an account with nothing counted appears in the list: %+v", all)
	}

	rec, err := f.store.FindingAttributionForUser(ctx, silent)
	if err != nil {
		t.Fatalf("FindingAttributionForUser(silent): %v", err)
	}
	if len(rec.Counts) != 0 {
		t.Errorf("the silent account's own record = %+v, want an empty one and not an error", rec)
	}
}
