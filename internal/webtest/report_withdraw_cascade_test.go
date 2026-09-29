// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
)

// releasedReportOfKind puts a released document of kind into the demo engagement, straight through
// the store: what this test is about is the screen, and generating two documents through the queue
// would only make it slower and less certain about what exists.
func releasedReportOfKind(t *testing.T, app *App, kind domain.ReportDocumentKind) string {
	t.Helper()
	ctx := context.Background()
	r, err := app.Store.CreateGeneratedReport(
		ctx, app.Demo.EngagementID, nil, "Perfil", domain.ReportFormatPDF, kind, "pt-BR", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := app.Store.FinalizeGeneratedReport(
		ctx, app.Demo.EngagementID, r.ID, []byte("documento"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := app.Demo.Admin.UserID
	if _, err := app.Store.ReleaseGeneratedReport(
		ctx, app.Demo.EngagementID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}
	return r.ID
}

// TestWithdrawConfirmationSaysHowManySummariesGoWithIt is contract 6: the cascade turns one gesture
// into changes the consultant did not click, so the count is said before the confirmation, not
// discovered afterwards in the list.
//
// Both cases in one run, in this order: with two released summaries the confirmation names two, and
// after they are gone the next confirmation says nothing extra. Asserted by capturing the text
// window.confirm was called with, because that text is the whole feature.
func TestWithdrawConfirmationSaysHowManySummariesGoWithIt(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	full := releasedReportOfKind(t, app, domain.ReportDocumentKindFull)
	releasedReportOfKind(t, app, domain.ReportDocumentKindRetestSummary)
	releasedReportOfKind(t, app, domain.ReportDocumentKindRetestSummary)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// window.confirm blocks chromedp's own event loop until answered, so it is replaced by one that
	// records what it was asked and answers yes.
	const captureConfirm = `(() => {
		window.__peartConfirms = [];
		window.confirm = (message) => { window.__peartConfirms.push(message); return true; };
		return true;
	})()`
	var firstConfirm, secondConfirm string
	var installed bool
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the reports screen", chromedp.Navigate(
			app.BaseURL() + "/reports.html?engagement=" + app.Demo.EngagementID)},
		Step{"the cards are listed", chromedp.WaitVisible(".peart-report-card", chromedp.ByQuery)},
		Step{"capture what the confirmation says", chromedp.Evaluate(captureConfirm, &installed)},
		Step{"withdraw the full report", ClickWhenStill(withdrawSelectorFor(app, full))},
		Step{"the confirmation was asked", chromedp.Poll(
			`(window.__peartConfirms || []).length === 1`, nil)},
		Step{"read it", chromedp.Evaluate(`window.__peartConfirms[0]`, &firstConfirm)},
		// Waited for the write to land, and for the screen to reflect what the cascade did to
		// documents nobody clicked: with three released and all three gone, no card offers to
		// withdraw any more.
		Step{"the cascade landed on screen", chromedp.Poll(
			`document.querySelectorAll(".peart-report-withdraw").length === 0`, nil)},
	)

	if !strings.Contains(firstConfirm, "2") {
		t.Errorf("the confirmation said %q, want it to name the two released summaries that would go "+
			"with the report: the consultant is about to change documents they did not click",
			firstConfirm)
	}

	// Release a full report again, with no summary released anywhere, and confirm the extra sentence
	// is simply absent rather than saying zero.
	secondFull := releasedReportOfKind(t, app, domain.ReportDocumentKindFull)
	RunSteps(ctx, t,
		Step{"reload once more", chromedp.Reload()},
		Step{"the cards are listed", chromedp.WaitVisible(".peart-report-card", chromedp.ByQuery)},
		Step{"capture the confirmation", chromedp.Evaluate(captureConfirm, &installed)},
		Step{"withdraw the second full report", ClickWhenStill(withdrawSelectorFor(app, secondFull))},
		Step{"the confirmation was asked", chromedp.Poll(
			`(window.__peartConfirms || []).length === 1`, nil)},
		Step{"read it", chromedp.Evaluate(`window.__peartConfirms[0]`, &secondConfirm)},
	)
	watcher.Assert(t)

	if strings.Contains(secondConfirm, "2") || strings.Contains(strings.ToLower(secondConfirm), "resumo") {
		t.Errorf("with no released summary the confirmation still talks about them: %q", secondConfirm)
	}
}

// withdrawSelectorFor names the withdraw button of one report's own card.
func withdrawSelectorFor(app *App, reportID string) string {
	return `.peart-report-card[data-report-id="` + reportID + `"] .peart-report-withdraw`
}
