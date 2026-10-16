// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"
)

// TestFindingAttributionCostAtTenThousandFindings is criterion 6 of task
// THE-FINDING-COUNT-FOLLOWS-THE-FINDING: the number instead of a claim. It seeds roughly ten
// thousand findings across engagements and accounts, each published and released, and times both
// queries. It asserts nothing about the duration on purpose, because a timing assertion on a
// shared machine is a flake generator; it logs the two numbers, and a reading in the hundreds of
// milliseconds is the signal to go and look.
//
// Skipped under -short: it writes ten thousand rows and the routine loop does not need it.
func TestFindingAttributionCostAtTenThousandFindings(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds ten thousand findings; the cost measurement is not part of the short loop")
	}
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	const engagements, accounts, perEngagement = 20, 8, 500
	userIDs := make([]string, 0, accounts)
	for i := 0; i < accounts; i++ {
		userIDs = append(userIDs, mustCreateAccount(t, s, fmt.Sprintf("cost%d@example.com", i),
			fmt.Sprintf("Person %d", i)))
	}
	client := mustCreateClient(t, s)

	now := formatTime(time.Now().UTC())
	total := 0
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	for e := 0; e < engagements; e++ {
		eng := mustCreateEngagementInTx(t, tx, client.ID, e, now)
		asset := fmt.Sprintf("asset-%d", e)
		mustExec(t, tx, `INSERT INTO asset (id, engagement_id, name, kind, created_at, updated_at)
			VALUES (?, ?, ?, 'web_app', ?, ?)`, asset, eng, "host", now, now)
		mustExec(t, tx, `INSERT INTO generated_report (
				id, engagement_id, profile_name, format, locale, status,
				storage_path, size_bytes, sha256, generated_by, generated_at, released_at, released_by
			) VALUES (?, ?, 'P', 'pdf', 'en', 'ready', 'p', 1, 'h', ?, ?, ?, ?)`,
			"report-"+eng, eng, userIDs[0], now, now, userIDs[0])

		for n := 0; n < perEngagement; n++ {
			total++
			fid := fmt.Sprintf("f-%d-%d", e, n)
			rid := "rev-" + fid
			owner := userIDs[(e+n)%len(userIDs)]
			sev := []string{"critical", "high", "medium", "low", "info"}[n%5]
			cls := []string{"vulnerability", "observation", "defect"}[n%3]
			mustExec(t, tx, `INSERT INTO finding (
					id, engagement_id, asset_id, seq, display_id, title, class, severity,
					created_by, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, 'T', ?, ?, ?, ?, ?)`,
				fid, eng, asset, n+1, fid, cls, sev, owner, now, now)
			mustExec(t, tx, `INSERT INTO finding_revision
				(id, finding_id, number, snapshot, content_hash, note, created_at)
				VALUES (?, ?, 1, '{}', ?, '', ?)`, rid, fid, rid, now)
			mustExec(t, tx, `UPDATE finding SET published_revision_id = ? WHERE id = ?`, rid, fid)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	start := time.Now()
	all, err := s.FindingAttributionForAllAccounts(ctx)
	allTook := time.Since(start)
	if err != nil {
		t.Fatalf("FindingAttributionForAllAccounts: %v", err)
	}

	start = time.Now()
	one, err := s.FindingAttributionForUser(ctx, userIDs[0])
	oneTook := time.Since(start)
	if err != nil {
		t.Fatalf("FindingAttributionForUser: %v", err)
	}

	counted := 0
	for _, rec := range all {
		for _, c := range rec.Counts {
			counted += c.Count
		}
	}
	if counted != total {
		t.Errorf("counted %d of %d seeded findings: the measurement has to be over the whole set",
			counted, total)
	}
	t.Logf("seeded %d findings across %d engagements and %d accounts", total, engagements, len(userIDs))
	t.Logf("GET /finding-stats      (all accounts): %s, %d account record(s)", allTook, len(all))
	t.Logf("GET /auth/finding-stats (one account):  %s, %d bucket(s)", oneTook, len(one.Counts))
}

func mustCreateEngagementInTx(t *testing.T, tx *sql.Tx, clientID string, n int, now string) string {
	t.Helper()
	id := fmt.Sprintf("eng-%d", n)
	mustExec(t, tx, `INSERT INTO engagement (id, client_id, code, title, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'planning', ?, ?)`, id, clientID, fmt.Sprintf("2026-%03d", n), "E", now, now)
	return id
}

func mustExec(t *testing.T, tx *sql.Tx, query string, args ...any) {
	t.Helper()
	if _, err := tx.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("exec %.60s: %v", query, err)
	}
}
