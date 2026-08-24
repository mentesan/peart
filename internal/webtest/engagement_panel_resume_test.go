package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// mustCreateEngagementWithFindings creates an engagement of the given status, with one finding per
// entry of severities (asset created only when severities is non-empty), through app.Store directly
// -- the same store-level fixture shortcut internal/store/engagement_test.go's own mustCreateFinding
// takes, since driving the create form through the browser for every fixture engagement these tests
// need would only slow the test down without exercising anything TestEngagementLeadAssignmentOverBrowser
// and TestNavCreateClientAndEngagementOverBrowser do not already cover.
func mustCreateEngagementWithFindings(
	t *testing.T, app *App, title string, status domain.EngagementStatus, severities []domain.Severity,
) store.Engagement {
	t.Helper()
	ctx := context.Background()
	e, err := app.Store.CreateEngagement(ctx, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: title, Status: status,
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	if len(severities) == 0 {
		return e
	}
	asset, err := app.Store.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Asset", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	for _, sev := range severities {
		if _, err := app.Store.CreateFinding(ctx, e.ID, store.FindingInput{
			AssetID: asset.ID, Title: "Finding", Severity: sev,
		}, nil); err != nil {
			t.Fatalf("CreateFinding: %v", err)
		}
	}
	return e
}

// setFindingsUpdatedAt back- or forward-dates every finding of engagementID directly through
// app.DB: internal/store has no method to control finding.updated_at (nor should it -- nothing in
// production ever needs to), and App.DB's own doc comment names exactly this kind of gap as what it
// exists for. RFC3339 in UTC, the same format internal/store's own formatTime produces.
func setFindingsUpdatedAt(t *testing.T, app *App, engagementID, updatedAt string) {
	t.Helper()
	if _, err := app.DB.ExecContext(context.Background(),
		`UPDATE finding SET updated_at = ? WHERE engagement_id = ?`, updatedAt, engagementID,
	); err != nil {
		t.Fatalf("backdate finding.updated_at: %v", err)
	}
}

// TestEngagementPanelDashboardResumeOverBrowser is task UI-05b's own required proof, all three
// target assertions the task names in one page load: the resume card highlights the active
// engagement with the greatest last_activity_at (UI-05a), a closed engagement never appears in the
// active table and only in the collapsed <details>, and an item with varied severity_counts renders
// badges with the right counts. A far-future finding.updated_at on the "recent" engagement and a
// far-past one on "older" makes the ordering deterministic regardless of wall-clock timing or the
// demo seed's own engagement, whose activity sits at "now", between the two.
func TestEngagementPanelDashboardResumeOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const recentTitle = "Engajamento mais recente"
	const olderTitle = "Engajamento mais antigo"
	const closedTitle = "Engajamento encerrado"

	recent := mustCreateEngagementWithFindings(t, app, recentTitle, domain.EngagementInProgress,
		[]domain.Severity{domain.SeverityCritical, domain.SeverityCritical, domain.SeverityMedium})
	setFindingsUpdatedAt(t, app, recent.ID, "2099-01-01T00:00:00Z")

	older := mustCreateEngagementWithFindings(t, app, olderTitle, domain.EngagementPlanning,
		[]domain.Severity{domain.SeverityLow})
	setFindingsUpdatedAt(t, app, older.ID, "2001-01-01T00:00:00Z")

	mustCreateEngagementWithFindings(t, app, closedTitle, domain.EngagementClosed, nil)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var resumeCardText, activeTableText, closedTableText, closedDetailsOpen string
	var criticalBadgeText, criticalBadgeAria string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible("peart-engagement-panel table", chromedp.ByQuery),
		chromedp.Text(".peart-resume-card", &resumeCardText, chromedp.ByQuery),
		chromedp.Text("peart-engagement-panel > table", &activeTableText, chromedp.ByQuery),
		// chromedp.Text reads innerText, empty for anything inside a still-collapsed <details> since
		// it has no rendered box; textContent ignores that and is exactly what this needs to prove --
		// the closed engagement's row exists in that table's markup regardless of visibility.
		chromedp.Evaluate(`document.querySelector(".peart-closed-engagements table").textContent`, &closedTableText),
		chromedp.AttributeValue(".peart-closed-engagements", "open", &closedDetailsOpen, nil, chromedp.ByQuery),
		chromedp.Text(".peart-resume-card .peart-severity-badge--critical", &criticalBadgeText, chromedp.ByQuery),
		chromedp.AttributeValue(".peart-resume-card .peart-severity-badge--critical", "aria-label",
			&criticalBadgeAria, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !containsAll(resumeCardText, recentTitle, recent.Code) {
		t.Errorf("resume card text = %q, want it to contain %q and %q", resumeCardText, recentTitle, recent.Code)
	}

	if !containsAll(activeTableText, recentTitle, olderTitle) {
		t.Errorf("active table text = %q, want it to contain both %q and %q", activeTableText, recentTitle, olderTitle)
	}
	if containsAll(activeTableText, closedTitle) {
		t.Errorf("active table text = %q, must not contain the closed engagement %q", activeTableText, closedTitle)
	}

	if !containsAll(closedTableText, closedTitle) {
		t.Errorf("closed <details> table text = %q, want it to contain %q", closedTableText, closedTitle)
	}
	if closedDetailsOpen != "" {
		t.Errorf("closed <details> open attribute = %q, want absent: it must start collapsed", closedDetailsOpen)
	}

	if criticalBadgeText != "2" {
		t.Errorf("resume card critical badge text = %q, want %q", criticalBadgeText, "2")
	}
	if criticalBadgeAria != "2 Critical" {
		t.Errorf("resume card critical badge aria-label = %q, want %q", criticalBadgeAria, "2 Critical")
	}
}

// containsAll reports whether s contains every one of subs.
func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}
