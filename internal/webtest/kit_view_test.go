// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
)

// TestKitViewShowsDraftAndPublishedFindingsWithEvidence is peart-kit-view's own required proof: the
// manual assembly kit ("apoio de rascunho do pentester", GenerateKit's own doc comment) is a live
// view now, not a downloaded file, and has to show a finding regardless of publication state -- a
// drafting aid that only showed published findings would hide exactly the work still in progress.
// Also proves the one thing the old download never did: an image evidence item actually renders as a
// real <img> in the page, not just referenced by ID.
func TestKitViewShowsDraftAndPublishedFindingsWithEvidence(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// "high" stays published (already the case coming out of the seed for what Publish below
	// actually needs -- a real finding row to snapshot); "critical" stays a draft, and gets the
	// image evidence, so the test proves both publication states show up together.
	if _, err := app.Store.Publish(context.Background(), app.Demo.EngagementID, app.Demo.FindingID["high"], "seeded for kit view test", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	var pageText string
	var imgSrc string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		// Selecting the row is enough (task FINDINGS-REDESIGN): the detail pane mounts
		// peart-evidence-annotator alongside the editor regardless of edit/view mode, unlike the old
		// table's own per-row toggle-edit sub-row. Specifically the critical one (task
		// FINDINGS-LAYOUT-OVERVIEW's own SelectFindingFromOverview, matching the seed's own "—
		// critical" title suffix): that is the row this test's own setup left as a draft, the one
		// that stays a draft after Publish above only touches "high".
		SelectFindingFromOverview("— critical"),
		chromedp.WaitVisible(`peart-findings-list peart-evidence-annotator`, chromedp.ByQuery),
		chromedp.Evaluate(`(async () => {
			const annotator = document.querySelector('peart-findings-list peart-evidence-annotator');
			const canvas = document.createElement("canvas");
			canvas.width = 100;
			canvas.height = 100;
			canvas.getContext("2d").fillRect(0, 0, 100, 100);
			const blob = await new Promise((resolve) => canvas.toBlob(resolve, "image/png"));
			const file = new File([blob], "kit-test.png", { type: "image/png" });
			await annotator.uploadFile(file);
		})()`, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.Navigate(app.BaseURL()+"/kit.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(`peart-kit-view .peart-kit-finding`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-kit-view .peart-evidence-thumb`, chromedp.ByQuery),
		chromedp.Text(`peart-kit-view`, &pageText, chromedp.ByQuery),
		chromedp.AttributeValue(`peart-kit-view .peart-evidence-thumb`, "src", &imgSrc, nil),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	all, err := app.Store.ListFindings(context.Background(), app.Demo.EngagementID, store.FindingFilter{}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	var publishedTitle, draftTitle string
	for _, f := range all {
		if f.ID == app.Demo.FindingID["high"] {
			publishedTitle = f.Title
		}
		if f.ID == app.Demo.FindingID["critical"] {
			draftTitle = f.Title
		}
	}
	if publishedTitle == "" || draftTitle == "" {
		t.Fatalf("could not resolve both finding titles from the seed")
	}
	if !strings.Contains(pageText, publishedTitle) {
		t.Errorf("kit view text does not contain the published finding's own title %q", publishedTitle)
	}
	if !strings.Contains(pageText, draftTitle) {
		t.Errorf("kit view text does not contain the draft finding's own title %q", draftTitle)
	}
	if !strings.Contains(imgSrc, "/evidence/") || !strings.Contains(imgSrc, "/content") {
		t.Errorf("evidence <img> src = %q, want it to resolve through the evidence content endpoint", imgSrc)
	}

	// The format picker on reports.html must no longer offer "kit" as a generation option.
	//
	// task BROWSER-SUITE-GREEN: #report-format has lived inside the "Gerar relatório" side drawer
	// since task REDESIGN-REPORTS, closed by default -- WaitVisible on it directly, with nothing
	// ever opening the drawer, waited out this test's own full BrowserTestTimeout every time,
	// deterministically, not a load-dependent flake. This test predates REDESIGN-REPORTS and was
	// never updated when that task landed; TestReportGenerateFlowFromSubmitToReady
	// (reports_test.go) is what already opens the identical drawer correctly, and is the sequence
	// mirrored here.
	var formatOptions string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/reports.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-page-head .peart-button--primary", chromedp.ByQuery),
		ClickWhenStill(".peart-page-head .peart-button--primary"),
		chromedp.WaitVisible(`.peart-drawer[open] #report-format`, chromedp.ByQuery),
		chromedp.Evaluate(`Array.from(document.querySelectorAll('#report-format option')).map((o) => o.value).join(',')`, &formatOptions),
	); err != nil {
		t.Fatalf("chromedp.Run (reports.html): %v", err)
	}
	for _, value := range strings.Split(formatOptions, ",") {
		if value == "kit" {
			t.Errorf("report format options = %q, want no \"kit\" entry", formatOptions)
		}
	}
}
