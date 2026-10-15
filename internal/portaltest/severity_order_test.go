// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webtest"
)

// TestEngagementListSeverityPillsOrderedByRankOverBrowser is task PORTAL-SEVERITY's own required
// proof: finding_counts is a JSON object, and Go's own encoding/json sorts map[string]int keys
// alphabetically when marshaling it, so Object.entries on the parsed result used to iterate
// alphabetically too -- "High, Informational, Low, Medium" instead of by severity. The fixture below
// seeds high (already present from seedDemo), medium, low and info -- never critical -- chosen so
// alphabetical order (high, info, low, medium) and rank order (high, medium, low, info) actually
// disagree across the middle three severities: a fixture where the two orders happened to coincide
// would not prove anything.
func TestEngagementListSeverityPillsOrderedByRankOverBrowser(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	engagementID := app.Demo.TenantA.EngagementID
	asset, err := app.Store.CreateAsset(context.Background(), engagementID, store.AssetInput{
		Name: "severity-order-fixture.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	for _, sev := range []domain.Severity{domain.SeverityMedium, domain.SeverityLow, domain.SeverityInfo} {
		f, err := app.Store.CreateFinding(context.Background(), engagementID, store.FindingInput{
			AssetID: asset.ID, Title: "Achado de severidade " + string(sev),
			Class: domain.FindingClassVulnerability, Severity: sev,
			ExecutiveSummary: "x", TechnicalDescription: "x", Recommendation: "x",
		}, nil)
		if err != nil {
			t.Fatalf("CreateFinding(%s): %v", sev, err)
		}
		if _, err := app.Store.Publish(context.Background(), engagementID, f.ID, "", nil); err != nil {
			t.Fatalf("Publish(%s): %v", sev, err)
		}
	}

	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var pillTexts []string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.peart-severity-badge--count`, chromedp.ByQuery),
		chromedp.Evaluate(
			`Array.from(document.querySelectorAll(".peart-severity-badge--count")).map((el) => el.textContent.trim())`,
			&pillTexts,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	wantOrder := []string{"High", "Medium", "Low", "Informational"}
	if len(pillTexts) != len(wantOrder) {
		t.Fatalf("pill count = %d (%v), want %d", len(pillTexts), pillTexts, len(wantOrder))
	}
	for i, want := range wantOrder {
		if !strings.HasPrefix(pillTexts[i], want+":") {
			t.Errorf("pill %d = %q, want it to start with %q (rank order, not alphabetical)", i, pillTexts[i], want+":")
		}
	}

	watcher.Assert(t)
}
