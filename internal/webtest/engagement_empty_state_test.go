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

// newEmptyEngagement creates an engagement with nothing in it, under the seeded client. The demo
// fixture's own engagement already has an asset and five findings, and what this task is about is
// the state a person actually meets: the one right after "create engagement" returns.
func newEmptyEngagement(t *testing.T, app *App) string {
	t.Helper()
	e, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento recem-criado",
		Status: domain.EngagementInProgress, Timezone: "America/Sao_Paulo", ReportLocale: "pt-BR",
	})
	if err != nil {
		t.Fatalf("webtest: create an empty engagement: %v", err)
	}
	return e.ID
}

// waitForScopeCard waits until the scope card has painted, named so that a dashboard that never
// renders says which card was missing instead of spending the deadline on a context expiry.
func waitForScopeCard() chromedp.Action {
	return WaitFor("the scope card on the engagement dashboard", `(() => {
		const cards = Array.from(document.querySelectorAll(".peart-card"));
		return {
			done: cards.length > 0 && cards.some((c) => c.querySelector(".peart-card-empty, .peart-card-row")),
			seen: cards.map((c) => (c.querySelector("h2") || {}).textContent).join(" | ") || null,
		};
	})()`)
}

// scopeCardExpr is the scope card, found by the drawer its own action opens rather than by position
// among the cards. Position would move the day a card is added above it, and silently: the test
// would then measure the findings card and still pass.
const scopeCardExpr = `Array.from(document.querySelectorAll(".peart-card"))
	.find((c) => c.querySelector('[data-drawer="assets"]'))`

// TestEmptyScopeOffersTheFirstAssetOverBrowser is criterion 1, and what it asserts is that the asset
// exists at the end -- not that the invitation appeared at the start. An offer that leads nowhere
// would satisfy a check for the text and leave the person exactly where the report found them.
func TestEmptyScopeOffersTheFirstAssetOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID := newEmptyEngagement(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+engagementID),
		waitForScopeCard(),
		ClickFoundSeeing("the scope card's own offer to add the first asset",
			scopeCardExpr+`?.querySelector(".peart-card-empty-action")`,
			scopeCardExpr+`?.textContent.replace(/\s+/g, " ").trim()`),
		WaitFor("the asset form inside the drawer the offer opened", `(() => {
			const drawer = document.querySelector("dialog.peart-drawer[open]");
			const form = drawer && drawer.querySelector('input[name="name"]');
			return {
				done: !!form,
				seen: drawer ? drawer.textContent.replace(/\s+/g, " ").trim().slice(0, 300) : "no drawer open",
			};
		})()`),
	); err != nil {
		t.Fatalf("chromedp.Run (reach the asset form from the empty scope card): %v", err)
	}

	if err := browserrun.Run(ctx,
		setInputValue(`dialog.peart-drawer[open] input[name="name"]`, "alvo.exemplo.test"),
		ClickFoundSeeing("the drawer's own submit button for the new asset",
			`Array.from(document.querySelectorAll('dialog.peart-drawer[open] button[type="submit"]'))[0]`,
			`Array.from(document.querySelectorAll("dialog.peart-drawer[open] button"))
				.map((b) => b.textContent.trim()).join(" | ")`),
		ClickFoundSeeing("the drawer's own close button",
			`document.querySelector("dialog.peart-drawer[open] .peart-drawer-close")`,
			`"drawer open: " + !!document.querySelector("dialog.peart-drawer[open]")`),
		WaitFor("the new asset listed in the scope card it was created from", `(() => {
			const card = `+scopeCardExpr+`;
			return {
				done: !!card && card.textContent.includes("alvo.exemplo.test"),
				seen: card ? card.textContent.replace(/\s+/g, " ").trim().slice(0, 300) : null,
			};
		})()`),
	); err != nil {
		t.Fatalf("chromedp.Run (create the asset and see it in the card): %v", err)
	}

	// The API, not the screen: the card could in principle be showing something it never persisted.
	assets, err := app.Store.ListAssets(context.Background(), engagementID)
	if err != nil {
		t.Fatalf("ListAssets: %v", err)
	}
	if len(assets) != 1 || assets[0].Name != "alvo.exemplo.test" {
		t.Errorf("the engagement has %d asset(s) %v, want the one the offer created", len(assets), assets)
	}
	watcher.Assert(t)
}

// TestEmptyScopeOfferDisappearsOnceScopeExistsOverBrowser is criterion 3, and it is the one that
// separates an empty state that invites from a button that was always there. The next person to
// touch this screen will have a reasonable argument for making the offer permanent; this is what
// says no.
func TestEmptyScopeOfferDisappearsOnceScopeExistsOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var seen struct {
		HasOffer bool   `json:"hasOffer"`
		HasRows  bool   `json:"hasRows"`
		Text     string `json:"text"`
	}
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		// The seeded engagement, which has an asset from the start.
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		WaitFor("the scope card showing the seeded asset", `(() => {
			const card = `+scopeCardExpr+`;
			return {
				done: !!card && !!card.querySelector(".peart-card-row"),
				seen: card ? card.textContent.replace(/\s+/g, " ").trim().slice(0, 200) : null,
			};
		})()`),
		chromedp.Evaluate(`(() => {
			const card = `+scopeCardExpr+`;
			return {
				hasOffer: !!card.querySelector(".peart-card-empty-action"),
				hasRows: !!card.querySelector(".peart-card-row"),
				text: card.textContent.replace(/\s+/g, " ").trim().slice(0, 200),
			};
		})()`, &seen),
	); err != nil {
		t.Fatalf("chromedp.Run (read the scope card with an asset in it): %v", err)
	}

	if !seen.HasRows {
		t.Fatalf("the scope card shows no asset row at all, so this proves nothing: %q", seen.Text)
	}
	if seen.HasOffer {
		t.Errorf("the scope card still offers to add the first asset although the scope is not empty:"+
			" %q. An empty state that invites is not a button the card always carries", seen.Text)
	}
	watcher.Assert(t)
}

// TestEmptyMethodologyOffersTheBindingOverBrowser is criterion 2. The binding lives in the cockpit,
// and the cockpit answers "no asset" before it offers its picker, so the offer is only a door once
// something is in scope -- with an empty scope the card names the order instead. Both halves are
// asserted here, because offering a shut door is the defect this task removes, one screen along.
func TestEmptyMethodologyOffersTheBindingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID := newEmptyEngagement(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// The methodology card, identified by its HEAD's own cockpit link. Not by any cockpit link in
	// the card: every asset row in the scope card carries one too, so the looser expression finds
	// the scope card first and the test measures the wrong one while still passing.
	const methodologyCardExpr = `Array.from(document.querySelectorAll(".peart-card"))
		.find((c) => c.querySelector('.peart-card-head a[href*="cockpit.html"]'))`

	var empty struct {
		HasOffer bool   `json:"hasOffer"`
		Text     string `json:"text"`
	}
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+engagementID),
		WaitFor("the methodology card on an engagement with nothing bound", `(() => {
			const card = `+methodologyCardExpr+`;
			return {
				done: !!card && !!card.querySelector(".peart-card-empty"),
				seen: Array.from(document.querySelectorAll(".peart-card h2"))
					.map((h) => h.textContent.trim()).join(" | ") || null,
			};
		})()`),
		chromedp.Evaluate(`(() => {
			const card = `+methodologyCardExpr+`;
			return {
				hasOffer: !!card.querySelector(".peart-card-empty-action"),
				text: card.textContent.replace(/\s+/g, " ").trim(),
			};
		})()`, &empty),
	); err != nil {
		t.Fatalf("chromedp.Run (read the methodology card with an empty scope): %v", err)
	}

	// With no asset the cockpit cannot show its picker, so the card says which step comes first
	// rather than offering a link that lands on "this engagement has no assets yet".
	if empty.HasOffer {
		t.Errorf("the methodology card offers the binding while the scope is empty, and the cockpit"+
			" answers \"no asset\" before it ever offers its picker, so the offer is a dead end: %q", empty.Text)
	}
	if !strings.Contains(empty.Text, "cockpit") {
		t.Errorf("the empty methodology card does not say where the binding happens: %q", empty.Text)
	}

	// Now give it an asset, and the same card must turn into a real door.
	if _, err := app.Store.CreateAsset(context.Background(), engagementID, store.AssetInput{
		Name: "alvo.exemplo.test", Kind: domain.AssetKindWebApp,
	}); err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}

	var bound struct {
		Href string `json:"href"`
		Text string `json:"text"`
	}
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+engagementID),
		WaitFor("the methodology card's own offer to bind, now that the scope has an asset", `(() => {
			const card = `+methodologyCardExpr+`;
			const offer = card && card.querySelector(".peart-card-empty-action");
			return {
				done: !!offer,
				seen: card ? card.textContent.replace(/\s+/g, " ").trim() : null,
			};
		})()`),
		chromedp.Evaluate(`(() => {
			const card = `+methodologyCardExpr+`;
			const offer = card.querySelector(".peart-card-empty-action");
			return {href: offer.getAttribute("href") || "", text: card.textContent.replace(/\s+/g, " ").trim()};
		})()`, &bound),
	); err != nil {
		t.Fatalf("chromedp.Run (read the methodology card with an asset in scope): %v", err)
	}

	if !strings.Contains(bound.Href, "cockpit.html") {
		t.Errorf("the methodology offer points at %q, want the cockpit, which is where the binding"+
			" actually happens", bound.Href)
	}
	if !strings.Contains(bound.Href, engagementID) {
		t.Errorf("the methodology offer points at %q, which does not name this engagement: one"+
			" methodology per engagement is the model, and the link has to carry which one", bound.Href)
	}
	watcher.Assert(t)
}
