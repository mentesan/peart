// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// attributionSeed gives userID one finding of each (class, severity) pair asked for, publishes
// every one of them, and releases a report for the engagement, which is the whole condition the
// count reads. The pairs are created against the demo engagement, so the record that shows up on
// screen is the one this function decided.
//
// severityAdjusted, when set on a pair, is what makes the test able to tell the effective severity
// from the raw one: the finding is created at severity and adjusted to severityAdjusted, and the
// screen has to show the adjusted band and never both.
type attributionPair struct {
	class            domain.FindingClass
	severity         domain.Severity
	severityAdjusted domain.Severity
}

func attributionSeed(t *testing.T, app *App, userID string, pairs ...attributionPair) {
	t.Helper()
	ctx := context.Background()
	for i, p := range pairs {
		f, err := app.Store.CreateFinding(ctx, app.Demo.EngagementID, store.FindingInput{
			AssetID:  app.Demo.AssetID,
			Title:    fmt.Sprintf("Attribution fixture %d", i),
			Class:    p.class,
			Severity: p.severity,
		}, &userID)
		if err != nil {
			t.Fatalf("CreateFinding(%d): %v", i, err)
		}
		if p.severityAdjusted != "" {
			if _, err := app.DB.ExecContext(ctx, `UPDATE finding
				SET severity_adjusted = ?, severity_adjust_reason = 'fixture'
				WHERE id = ?`, string(p.severityAdjusted), f.ID); err != nil {
				t.Fatalf("adjust severity(%d): %v", i, err)
			}
		}
		rev := fmt.Sprintf("rev-attrib-%d", i)
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := app.DB.ExecContext(ctx, `
			INSERT INTO finding_revision (id, finding_id, number, snapshot, content_hash, note, created_at)
			VALUES (?, ?, 1, '{}', ?, '', ?)`, rev, f.ID, rev, now); err != nil {
			t.Fatalf("insert revision(%d): %v", i, err)
		}
		if _, err := app.DB.ExecContext(ctx,
			`UPDATE finding SET published_revision_id = ? WHERE id = ?`, rev, f.ID); err != nil {
			t.Fatalf("publish(%d): %v", i, err)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := app.DB.ExecContext(ctx, `
		INSERT INTO generated_report (
			id, engagement_id, profile_name, format, locale, status,
			storage_path, size_bytes, sha256, generated_by, generated_at, released_at, released_by
		) VALUES ('report-attrib', ?, 'P', 'pdf', 'en', 'ready', 'p', 1, 'h', ?, ?, ?, ?)`,
		app.Demo.EngagementID, userID, now, now, userID); err != nil {
		t.Fatalf("release report: %v", err)
	}
}

// TestProfileShowsOwnAttributionRecordOverBrowser is criterion 1: the pentester's own record on
// their own profile, separated by class and showing the effective severity. The third fixture is
// created high and adjusted to low, so a screen reading finding.severity instead of the effective
// one would show High here and fail.
func TestProfileShowsOwnAttributionRecordOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	attributionSeed(t, app, app.Demo.Pentester.UserID,
		attributionPair{class: domain.FindingClassVulnerability, severity: domain.SeverityCritical},
		attributionPair{class: domain.FindingClassObservation, severity: domain.SeverityInfo},
		attributionPair{
			class: domain.FindingClassVulnerability, severity: domain.SeverityHigh,
			severityAdjusted: domain.SeverityLow,
		},
	)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var record string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Pentester),
		chromedp.Navigate(app.BaseURL()+"/profile.html"),
		chromedp.WaitVisible(`peart-attribution-record .peart-attribution-record`, chromedp.ByQuery),
		chromedp.Text(`peart-attribution-record`, &record, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("browserrun.Run: %v", err)
	}

	for _, want := range []string{"Vulnerability", "Critical: 1", "Low: 1", "Observation", "Informational: 1"} {
		if !strings.Contains(record, want) {
			t.Errorf("the profile record does not contain %q.\nrecord = %q", want, record)
		}
	}
	if strings.Contains(record, "High") {
		t.Errorf("the record shows High, so it is reading finding.severity and not the effective"+
			" severity: the third fixture was created high and adjusted to low.\nrecord = %q", record)
	}
	watcher.Assert(t)
}

// TestUserListShowsAttributionPerAccountOverBrowser is criterion 2: one record per account in the
// roster the page already has, with a deactivated account marked and its record intact. The
// pentester is deactivated after the fixtures are created, which is the case the whole idea came
// from: an account is deactivated and never deleted, and the record does not go with it.
func TestUserListShowsAttributionPerAccountOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	attributionSeed(t, app, app.Demo.Pentester.UserID,
		attributionPair{class: domain.FindingClassVulnerability, severity: domain.SeverityCritical},
		attributionPair{class: domain.FindingClassVulnerability, severity: domain.SeverityCritical},
	)
	// The demo accounts are both born inactive (session.go's own comment: the harness skips
	// enrolment), so the admin is activated here and only the pentester left off. Without that, the
	// "marked as deactivated" assertion below would pass against a screen that marked every row.
	if _, err := app.DB.ExecContext(context.Background(),
		`UPDATE user_account SET totp_enabled = 1, is_active = 1 WHERE id = ?`,
		app.Demo.Admin.UserID); err != nil {
		t.Fatalf("activate the admin: %v", err)
	}
	// Through DeactivateAccount, not an UPDATE of is_active: since task
	// THE-ROSTER-SCREEN-ASKS-THE-SAME-QUESTION-THREE-TIMES the note asks deactivated_at, which only
	// that command writes. An UPDATE would leave this test asserting a mark the screen no longer
	// has any reason to draw.
	if err := app.Store.DeactivateAccount(context.Background(), store.CLIActor(),
		app.Demo.Pentester.UserID); err != nil {
		t.Fatalf("deactivate the pentester: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var rows string
	var marked int
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/users.html"),
		chromedp.WaitVisible(`.peart-user-attribution-row peart-attribution-record`, chromedp.ByQuery),
		WaitFor("the deactivated account's own record to render", `(() => {
			const rows = [...document.querySelectorAll(".peart-user-attribution-row")];
			const marked = rows.filter((r) => r.querySelector("em"));
			return {
				done: marked.length > 0 && marked.some((r) => r.textContent.includes("Critical: 2")),
				seen: {
					attributionRows: rows.length,
					markedDeactivated: marked.length,
					text: rows.map((r) => r.textContent.replace(/\s+/g, " ").trim()),
				},
			};
		})()`),
		chromedp.Text(`table.peart-table`, &rows, chromedp.ByQuery),
		chromedp.Evaluate(
			`document.querySelectorAll(".peart-user-attribution-row em").length`, &marked),
	); err != nil {
		t.Fatalf("browserrun.Run: %v", err)
	}

	if marked != 1 {
		t.Errorf("%d account(s) carry the deactivated mark, want exactly 1: with two accounts and one"+
			" of them active, a screen that marks every row would pass the assertions below", marked)
	}

	if !strings.Contains(rows, "Deactivated account; the record is kept.") {
		t.Errorf("the deactivated account is not marked as such.\ntable = %q", rows)
	}
	if !strings.Contains(rows, "Critical: 2") {
		t.Errorf("the deactivated account's record is missing: it has to be kept, which is the whole"+
			" reason this exists.\ntable = %q", rows)
	}
	watcher.Assert(t)
}

// TestAttributionEmptyStateExplainsWhatIsCountedOverBrowser is criterion 3: an account with
// nothing counted gets the explanation and not a bare empty table. Zero here is neither a failure
// nor a merit, and a reader who is not told what the filter was will invent one.
func TestAttributionEmptyStateExplainsWhatIsCountedOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var empty string
	if err := browserrun.Run(ctx,
		// The demo pentester creates none of the seeded findings, and nothing is published or
		// released in a fresh app, so this account genuinely has nothing counted.
		LoginAs(app.BaseURL(), app.Demo.Pentester),
		chromedp.Navigate(app.BaseURL()+"/profile.html"),
		chromedp.WaitVisible(`peart-attribution-record .peart-attribution-empty`, chromedp.ByQuery),
		chromedp.Text(`peart-attribution-record .peart-attribution-empty`, &empty, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("browserrun.Run: %v", err)
	}

	for _, want := range []string{"Nothing counted yet", "published", "released report"} {
		if !strings.Contains(empty, want) {
			t.Errorf("the empty state does not say %q, so it does not say what was counted.\ntext = %q",
				want, empty)
		}
	}
	watcher.Assert(t)
}

// TestUserListDoesNotOrderByAttributionCountOverBrowser is the proof of contract 3, and it exists
// because the directed mutation of criterion 4 found nothing to fail: sorting the roster by count
// passed every other test here, which meant the restriction was written down and not covered.
//
// The setup inverts the two orders on purpose. The roster is ordered by created_at DESC, id DESC,
// the same order GET /users returns, and the account that lands *second* there is the one given
// every finding. A screen that ordered by count would put it first, and the assertion below is the
// roster order and nothing else.
//
// No total, no position and no highlight either: those are absences, and the one that a mutation
// can reach is the ordering, which is why this test is about order.
func TestUserListDoesNotOrderByAttributionCountOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	rows, err := app.DB.QueryContext(context.Background(),
		`SELECT id, display_name FROM user_account WHERE kind = 'internal'
		 ORDER BY created_at DESC, id DESC`)
	if err != nil {
		t.Fatalf("read the roster order: %v", err)
	}
	var ids, names []string
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			t.Fatalf("scan: %v", err)
		}
		ids, names = append(ids, id), append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("the demo has %d internal accounts, and this case needs exactly 2", len(ids))
	}

	// Everything goes to the account the roster puts last.
	attributionSeed(t, app, ids[1],
		attributionPair{class: domain.FindingClassVulnerability, severity: domain.SeverityCritical},
		attributionPair{class: domain.FindingClassVulnerability, severity: domain.SeverityCritical},
		attributionPair{class: domain.FindingClassVulnerability, severity: domain.SeverityHigh},
	)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var shown []string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/users.html"),
		WaitFor("both accounts and their records to render", `(() => {
			const names = [...document.querySelectorAll("table.peart-table tbody tr")]
				.filter((r) => !r.classList.contains("peart-user-attribution-row"))
				.map((r) => r.children[1]?.textContent.trim());
			const records = document.querySelectorAll(".peart-user-attribution-row peart-attribution-record");
			return {
				done: names.length === 2 && records.length === 2,
				seen: { names, records: records.length },
			};
		})()`),
		chromedp.Evaluate(`[...document.querySelectorAll("table.peart-table tbody tr")]
			.filter((r) => !r.classList.contains("peart-user-attribution-row"))
			.map((r) => r.children[1].textContent.trim())`, &shown),
	); err != nil {
		t.Fatalf("browserrun.Run: %v", err)
	}

	if len(shown) != len(names) || shown[0] != names[0] || shown[1] != names[1] {
		t.Errorf("the roster is in the order %v and the screen shows %v: the list must keep the order"+
			" it already had, and nothing may order it by how much anyone created. %q was given every"+
			" finding in this case precisely so that a count-ordered screen would float it to the top",
			names, shown, names[1])
	}
	watcher.Assert(t)
}
