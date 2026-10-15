// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
)

// TestReportActionsRaiseToastsOverBrowser is task TOAST-3's own end-to-end proof: generate (once
// the polled row actually reaches "ready", not merely "accepted"), release and withdraw each raise
// the right success toast. Generate reuses TestReportGenerateFlowFromSubmitToReady's own real poll
// against the fake sidecar (internal/webtest/report.go); release and withdraw reuse
// TestReportReleaseAndWithdraw's own seeded-ready-report shortcut, since neither one's own concern
// is generation. Only phase 2's own toast is dismissed before the next phase: task TABLE-POLISH gave
// .peart-toaster pointer-events: none, so a click in the gap around a toast (phase 1's own, still
// fading when phase 2 navigates away) now reaches its real target on its own -- but phase 2 and 3
// share one page with no navigation between them, and TestReportReleaseAndWithdraw's own comment
// already confirms, directly with elementFromPoint, that the Withdraw button really does sit under
// the toast's own card there, not just in the gap beside it; a same-page click still needs the toast
// gone first, that dismiss is not the workaround pointer-events made obsolete.
func TestReportActionsRaiseToastsOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	r, err := app.Store.CreateGeneratedReport(
		ctx0, app.Demo.EngagementID, nil, "x", "pdf", domain.ReportDocumentKindFull, "pt-BR", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := app.Store.FinalizeGeneratedReport(ctx0, app.Demo.EngagementID, r.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Phase 1: generate, polled to "ready", raises the generated toast.
	var generatedToastText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/reports.html?engagement="+app.Demo.EngagementID),
		// Task REDESIGN-REPORTS: generating happens in a side drawer, and the versions are cards.
		chromedp.WaitVisible(".peart-page-head .peart-button--primary", chromedp.ByQuery),
		ClickWhenStill(".peart-page-head .peart-button--primary"),
		chromedp.WaitVisible(`.peart-drawer[open] select[name="profile_id"]`, chromedp.ByQuery),
		ClickWhenStill(`.peart-drawer[open] button[type="submit"]`),
		chromedp.WaitVisible(".peart-report-list .peart-report-card", chromedp.ByQuery),
		WaitFor("the report card to read Ready", `({
			done: !!document.querySelector(".peart-report-card")?.textContent.includes("Ready"),
			seen: document.querySelector(".peart-report-card")?.textContent?.trim()?.slice(0, 120) ?? null,
		})`),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
		chromedp.Text(".peart-toast--success .peart-toast-message", &generatedToastText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (generate toast): %v", err)
	}
	if generatedToastText == "" {
		t.Error("generated toast has no message")
	}

	// Phase 2: release (the seeded report from above, still unreleased) raises the released toast.
	var releasedToastText string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/reports.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-report-list .peart-report-card", chromedp.ByQuery),
		ClickWhenStill(".peart-report-actions button.peart-button--secondary"),
		chromedp.WaitVisible(".peart-report-release-dialog[open]", chromedp.ByQuery),
		ClickWhenStill(".peart-report-release-dialog .peart-finding-publish-dialog-actions .peart-button--primary"),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
		chromedp.Text(".peart-toast--success .peart-toast-message", &releasedToastText, chromedp.ByQuery),
		ClickWhenStill(".peart-toast--success .peart-toast-dismiss"),
		chromedp.Poll(`document.querySelectorAll(".peart-toast--success").length === 0`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (release toast): %v", err)
	}
	if releasedToastText == "" {
		t.Error("released toast has no message")
	}

	// Phase 3: withdraw raises the withdrawn toast.
	var withdrawnToastText string
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		ClickWhenStill(".peart-report-actions button.peart-button--secondary"),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
		chromedp.Text(".peart-toast--success .peart-toast-message", &withdrawnToastText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (withdraw toast): %v", err)
	}
	if withdrawnToastText == "" {
		t.Error("withdrawn toast has no message")
	}
	if withdrawnToastText == releasedToastText {
		t.Errorf("withdrawn toast text = %q, want it distinct from the released toast text", withdrawnToastText)
	}

	watcher.Assert(t)
}
