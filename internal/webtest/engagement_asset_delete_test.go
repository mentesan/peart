// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestEngagementDetailAssetDeleteCascadesDraftFindingsOverBrowser is Fase 18's own proof of the
// middle outcome store.DeleteAsset (internal/store/engagement.go) and _deleteAsset
// (web/js/components/engagement-detail.js) both implement: an asset with only draft findings is
// refused until the user confirms, and the confirmation prompt names the finding it is about to
// take down with it. A fresh engagement, not app.Demo.EngagementID, so the only asset on the page
// is the one this test creates -- the existing delete-button selectors assume a single row.
func TestEngagementDetailAssetDeleteCascadesDraftFindingsOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	engagement, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento com ativo e achado em rascunho",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	asset, err := app.Store.CreateAsset(context.Background(), engagement.ID, store.AssetInput{
		Name: "draft.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	const findingTitle = "XSS refletido no formulário de busca"
	finding, err := app.Store.CreateFinding(context.Background(), engagement.ID, store.FindingInput{
		AssetID: asset.ID, Title: findingTitle, Severity: domain.SeverityHigh,
	}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var confirmMessage string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+engagement.ID),
		OpenEngagementAssets(),
		chromedp.WaitVisible(`peart-engagement-detail tbody button`, chromedp.ByQuery),

		// window.confirm blocks chromedp's own event loop until answered; capturing the message it
		// was called with, then auto-accepting, is the standard way to both observe and drive a
		// native confirmation dialog from a test.
		chromedp.Evaluate(`window.confirm = (msg) => { window.__confirmMessage = msg; return true; }`, nil),
		ClickWhenStill(`peart-engagement-detail tbody tr:first-child button:nth-of-type(2)`),
		chromedp.WaitVisible(`.peart-list-state--empty, .peart-list-state[state="empty"]`, chromedp.ByQuery),
		chromedp.Evaluate(`window.__confirmMessage`, &confirmMessage),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(confirmMessage, findingTitle) {
		t.Errorf("confirm message = %q, want it to list the draft finding %q", confirmMessage, findingTitle)
	}

	if _, err := app.Store.GetAsset(context.Background(), engagement.ID, asset.ID); err == nil {
		t.Error("asset still exists after confirmed cascade delete")
	}
	if _, err := app.Store.GetFinding(context.Background(), engagement.ID, finding.ID); err == nil {
		t.Error("draft finding still exists after confirmed cascade delete")
	}
}

// TestEngagementDetailAssetDeleteBlockedByPublishedFindingOverBrowser is Fase 18's own proof of the
// third outcome: a published finding blocks the asset delete unconditionally, and the browser is
// told why -- by name, not just "refused" -- instead of silently doing nothing.
func TestEngagementDetailAssetDeleteBlockedByPublishedFindingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	engagement, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento com ativo e achado publicado",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	asset, err := app.Store.CreateAsset(context.Background(), engagement.ID, store.AssetInput{
		Name: "published.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	const findingTitle = "Injeção de SQL no login"
	finding, err := app.Store.CreateFinding(context.Background(), engagement.ID, store.FindingInput{
		AssetID:              asset.ID,
		Title:                findingTitle,
		Severity:             domain.SeverityCritical,
		ExecutiveSummary:     "O endpoint de login é vulnerável a injeção de SQL.",
		TechnicalDescription: "O parâmetro senha é concatenado diretamente na consulta.",
		Recommendation:       "Usar consultas parametrizadas.",
	}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := app.Store.Publish(context.Background(), engagement.ID, finding.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var alertMessage string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+engagement.ID),
		OpenEngagementAssets(),
		chromedp.WaitVisible(`peart-engagement-detail tbody button`, chromedp.ByQuery),

		// window.alert blocks the event loop the same way window.confirm does; capturing its message
		// instead of letting it hang is the same technique, one-way rather than yes/no.
		chromedp.Evaluate(`window.alert = (msg) => { window.__alertMessage = msg; }`, nil),
		ClickWhenStill(`peart-engagement-detail tbody tr:first-child button:nth-of-type(2)`),
		chromedp.Poll(`window.__alertMessage !== undefined`, nil),
		chromedp.Evaluate(`window.__alertMessage`, &alertMessage),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(alertMessage, findingTitle) {
		t.Errorf("alert message = %q, want it to list the published finding %q", alertMessage, findingTitle)
	}

	if _, err := app.Store.GetAsset(context.Background(), engagement.ID, asset.ID); err != nil {
		t.Errorf("asset was removed despite the published finding blocking it: GetAsset: %v", err)
	}
}
