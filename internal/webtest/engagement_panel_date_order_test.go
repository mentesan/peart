// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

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

// TestEngagementPanelDashboardOrdersByRecentActivityOverBrowser is task PAINEL's own browser-level
// proof that the Painel's own "Engajamentos ativos" list reflects GET /portfolio/dashboard's own
// ordering faithfully: most recently active first, where activity follows a finding write inside
// the engagement (store.PortfolioDashboard's own LastActivityAt, proven exhaustively at the store
// layer by TestPortfolioDashboardEngagementsOrderedByRecentActivity), not merely when the
// engagement row itself was last edited. This replaces task DATA-ORDER's own former proof (effective
// date plus a code tiebreak, PeartEngagementPanel's own sort, retired along with that element) --
// the new list has no "effective date" concept at all, only recent activity, per task PAINEL's own
// design.
func TestEngagementPanelDashboardOrdersByRecentActivityOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	// olderRow is created FIRST (so its own engagement.updated_at is the oldest of the two) but its
	// finding is backdated far into the future -- proving the list follows finding activity, not
	// engagement row creation order, the same property the store-level test proves without a
	// browser, exercised here only to prove the API response actually reaches the rendered DOM in
	// the right order.
	olderRow, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento mais antigo",
	})
	if err != nil {
		t.Fatalf("CreateEngagement (older): %v", err)
	}
	asset, err := app.Store.CreateAsset(ctx0, olderRow.ID, store.AssetInput{Name: "Asset", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	if _, err := app.Store.CreateFinding(ctx0, olderRow.ID, store.FindingInput{
		AssetID: asset.ID, Title: "Finding", Severity: domain.SeverityLow,
	}, nil); err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	setFindingsUpdatedAt(t, app, olderRow.ID, "2099-01-01T00:00:00Z")

	newerRow, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento sem atividade",
	})
	if err != nil {
		t.Fatalf("CreateEngagement (newer): %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var titles []string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		chromedp.Evaluate(
			`Array.from(document.querySelectorAll(".peart-portfolio-eng-title")).map((el) => el.textContent.trim())`,
			&titles,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	indexOf := func(title string) int {
		for i, got := range titles {
			if got == title {
				return i
			}
		}
		t.Fatalf("no row found with title %q, titles = %+v", title, titles)
		return -1
	}
	if indexOf(olderRow.Title) >= indexOf(newerRow.Title) {
		t.Errorf("row order = %+v, want %q (backdated finding activity) before %q (no activity)",
			titles, olderRow.Title, newerRow.Title)
	}
}
