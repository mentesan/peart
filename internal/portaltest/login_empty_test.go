// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webtest"
)

// TestPortalLoginHasBrandPanelOverBrowser is task PORTAL-LOGIN-EMPTY's own required proof for
// MUDANÇA 1: the login page's own two-column layout renders a decorative brand panel (the wordmark,
// aria-hidden -- the header's own <h1> already carries the accessible name) alongside the form
// column, and the form itself still works.
func TestPortalLoginHasBrandPanelOverBrowser(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	var brandHidden, brandImgAlt string
	var formColPresent bool
	if err := browserrun.Run(ctx,
		// The brand panel collapses at 48rem (MUDANÇA 2's own breakpoint, mirroring the internal
		// surface's own .peart-login-layout); chromedp's default headless viewport is narrower than
		// that, so a desktop-width viewport is forced here to actually see the panel this test is
		// about, the same reasoning a real client on a laptop would.
		chromedp.EmulateViewport(1024, 768),
		chromedp.Navigate(app.BaseURL()+"/login.html"),
		chromedp.WaitVisible(`.peart-portal-login-brand`, chromedp.ByQuery),
		chromedp.AttributeValue(`.peart-portal-login-brand`, "aria-hidden", &brandHidden, nil, chromedp.ByQuery),
		chromedp.AttributeValue(`.peart-portal-login-brand img`, "alt", &brandImgAlt, nil, chromedp.ByQuery),
		chromedp.Evaluate(
			`document.querySelector(".peart-portal-login-form-col peart-login-form") !== null`, &formColPresent,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if brandHidden != "true" {
		t.Errorf(".peart-portal-login-brand aria-hidden = %q, want %q (the header's own <h1> already carries the name)",
			brandHidden, "true")
	}
	if brandImgAlt != "" {
		t.Errorf("brand wordmark alt = %q, want empty (decorative, aria-hidden ancestor)", brandImgAlt)
	}
	if !formColPresent {
		t.Error("peart-login-form is not inside .peart-portal-login-form-col")
	}

	// Regression: the form itself must still actually work inside the new layout.
	var url string
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), app.Demo.TenantA.Email, app.Demo.TenantA.Password),
		chromedp.Location(&url),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}
	if url != app.BaseURL()+"/" {
		t.Errorf("url after login = %q, want the engagement list at the origin root", url)
	}
	watcher.Assert(t)
}

// TestEngagementCardEmptyStateOverBrowser is task PORTAL-LOGIN-EMPTY's own required proof for
// MUDANÇA 3: an engagement with no published finding shows panel.noFindingsYet instead of a blank
// area, and never renders a severity pill; a sibling engagement that does have a published finding
// shows the pill and never the empty-state text -- both checked in the same list so neither
// assertion could pass by accident from the other card's own markup leaking into the query.
func TestEngagementCardEmptyStateOverBrowser(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	// app.Demo.TenantA.EngagementID already has one published high-severity finding (seed.go); a
	// second, fresh engagement for the same client, with no finding at all, is the empty case.
	empty, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.TenantA.ClientID, Title: "Engajamento sem achados",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}

	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	type cardState struct {
		HasPill      bool `json:"hasPill"`
		HasEmptyText bool `json:"hasEmptyText"`
	}
	var withFindings, withoutFindings cardState
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.peart-engagement-card`, chromedp.ByQuery),
		chromedp.Evaluate(cardStateExpr(app.Demo.TenantA.EngagementID), &withFindings),
		chromedp.Evaluate(cardStateExpr(empty.ID), &withoutFindings),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !withFindings.HasPill {
		t.Error("engagement with a published finding has no severity pill, want one")
	}
	if withFindings.HasEmptyText {
		t.Error("engagement with a published finding shows the empty-state text, want none")
	}
	if withoutFindings.HasPill {
		t.Error("engagement with no published finding renders a severity pill, want none")
	}
	if !withoutFindings.HasEmptyText {
		t.Error("engagement with no published finding does not show panel.noFindingsYet, want it shown")
	}
	watcher.Assert(t)
}

// cardStateExpr reads whether the engagement card linking to engagementID has a severity pill and/or
// the empty-state text, in one round trip so both assertions read the same DOM snapshot.
func cardStateExpr(engagementID string) string {
	return `(() => {
		const card = document.querySelector('a.peart-engagement-card[href*="id=` + engagementID + `"]');
		return {
			hasPill: card.querySelector(".peart-severity-badge--count") !== null,
			hasEmptyText: card.querySelector(".peart-engagement-counts--empty") !== null,
		};
	})()`
}
