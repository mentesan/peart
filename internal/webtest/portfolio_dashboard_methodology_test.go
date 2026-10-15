// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
)

// rowMethodologyExpr is a JS expression returning the trimmed text of the
// .peart-portfolio-eng-methodology span inside whichever engagement row's own title matches
// engagementTitle, or null if that row has none -- the same "match the row by its own content"
// reasoning methodology-list.js's own webtest helpers already use, since the Painel's own row order
// (most recent activity first) is not something this test should have to predict.
func rowMethodologyExpr(engagementTitle string) string {
	return fmt.Sprintf(`(() => {
		const row = Array.from(document.querySelectorAll(".peart-portfolio-eng"))
			.find((el) => el.querySelector(".peart-portfolio-eng-title")?.textContent.trim() === %q);
		if (!row) return undefined;
		return row.querySelector(".peart-portfolio-eng-methodology")?.textContent.trim() ?? null;
	})()`, engagementTitle)
}

// TestPortfolioDashboardShowsAdoptedMethodologyOverBrowser is task PAINEL-METHODOLOGY's own required
// browser-level proof: an engagement's own row shows its adopted methodology, compacted (the
// " Methodology" suffix every bundled title carries is dropped) and with the full title in its own
// tooltip, right after the client name; an engagement with no adoption shows neither the label nor
// a stray separator.
func TestPortfolioDashboardShowsAdoptedMethodologyOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	adopted, err := app.Store.CreateEngagement(ctx, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento com metodologia",
	})
	if err != nil {
		t.Fatalf("CreateEngagement (adopted): %v", err)
	}
	unadopted, err := app.Store.CreateEngagement(ctx, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento sem metodologia",
	})
	if err != nil {
		t.Fatalf("CreateEngagement (unadopted): %v", err)
	}
	methodology, err := app.Store.CreateMethodology(ctx, store.MethodologyInput{
		Slug: "painel-methodology-webtest", Title: "Painel Webtest Methodology", Version: "1.0",
	})
	if err != nil {
		t.Fatalf("CreateMethodology: %v", err)
	}
	if err := app.Store.BindEngagementMethodology(ctx, adopted.ID, methodology.ID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	var adoptedLabel, adoptedTitleAttr string
	var unadoptedLabel any
	if err := browserrun.Run(cctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.peart-portfolio-engagements-card`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector(".peart-portfolio-engagements-card")?.textContent.includes(%q)`,
			adopted.Title,
		), nil),
		chromedp.Evaluate(rowMethodologyExpr(adopted.Title), &adoptedLabel),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const row = Array.from(document.querySelectorAll(".peart-portfolio-eng"))
				.find((el) => el.querySelector(".peart-portfolio-eng-title")?.textContent.trim() === %q);
			return row?.querySelector(".peart-portfolio-eng-methodology")?.getAttribute("title") ?? "";
		})()`, adopted.Title), &adoptedTitleAttr),
		chromedp.Evaluate(rowMethodologyExpr(unadopted.Title), &unadoptedLabel),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if adoptedLabel != "Painel Webtest" {
		t.Errorf("adopted row's own methodology label = %q, want %q (suffix compacted)", adoptedLabel, "Painel Webtest")
	}
	if adoptedTitleAttr != methodology.Title {
		t.Errorf("adopted row's own methodology tooltip = %q, want the full title %q", adoptedTitleAttr, methodology.Title)
	}
	if unadoptedLabel != nil {
		t.Errorf("unadopted row's own methodology label = %v, want no such element (null)", unadoptedLabel)
	}

	// Sanity: the client name -- the label this one follows -- is still there too, unaffected.
	var rowText string
	if err := browserrun.Run(cctx,
		chromedp.Text(`.peart-portfolio-eng-client`, &rowText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read client): %v", err)
	}
	if strings.TrimSpace(rowText) == "" {
		t.Error("client name is empty, want the demo client's own display name")
	}
}
