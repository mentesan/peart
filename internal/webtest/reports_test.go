// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
)

// TestReportRoutesReachableThroughApp is the harness's own required proof, ahead of any UI that
// depends on it: report.go's fake sidecar plus app.go's own wiring (RegisterReportRoutes,
// RegisterReportProfileRoutes) must actually answer through a real App before the report generation
// screen is written against it. Calls web/js/api.js's own generateReport directly, via a dynamic
// import in the page -- the same function the real UI will eventually call, with zero test-only CSRF
// handling: api.js's request() already reads the session's own CSRF cookie. A route that is not
// actually wired makes the promise reject, which chromedp.Run surfaces as this test's own error.
func TestReportRoutesReachableThroughApp(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	type generatedReport struct {
		Status string `json:"status"`
	}
	var result generatedReport
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/index.html"),
		// task BROWSER-SUITE-GREEN: waiting on peart-nav itself, not one of its own children, can
		// never succeed -- web/shell.css's own ".app-sidebar peart-nav { display: contents; }" (with
		// its own comment explaining why: without it, peart-nav would take a grid cell of its own in
		// the frame's column) means the element structurally never has a box of its own, so its
		// offsetHeight is 0 forever, by specification, no matter how long it renders content for.
		// Confirmed by dumping it mid-run: peart-nav existed, fully rendered, sidebar itself visible
		// -- WaitVisible could never have passed. Every other test in this package already waits on
		// a real descendant instead (a nav link); this one is what a wordmark span, present
		// regardless of role, gives without tying the wait to which links the signed-in account
		// happens to see.
		chromedp.WaitVisible(".app-sidebar-wordmark", chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(async () => {
			const api = await import("/js/api.js");
			return api.generateReport(%q, { profile_id: "builtin-executivo", format: "pdf" });
		})()`, app.Demo.EngagementID), &result,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) },
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if result.Status != "pending" && result.Status != "failed" {
		t.Errorf("generateReport status = %q, want %q or %q (queue backlog full)", result.Status, "pending", "failed")
	}
}

// TestReportGenerateFlowFromSubmitToReady is docs/ux-flows.md section 8's own required proof, steps
// 1 through 5: choosing a profile and format, confirming, and the row's own status cell following
// the generation from pending to ready through peart-reports-list.js's own poll loop -- not a fixed
// sleep, a real Poll against the fake sidecar (internal/webtest/report.go) actually finishing the
// job -- ending with a working download link.
func TestReportGenerateFlowFromSubmitToReady(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var downloadHref string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/reports.html?engagement="+app.Demo.EngagementID),
		// Task REDESIGN-REPORTS: generating happens in a side drawer now. Opening it is part of the
		// flow, and the drawer closing again once generation is under way is part of what the flow
		// has to leave behind -- the version it just created is on the page behind it.
		chromedp.WaitVisible(".peart-page-head .peart-button--primary", chromedp.ByQuery),
		ClickWhenStill(".peart-page-head .peart-button--primary"),
		chromedp.WaitVisible(`.peart-drawer[open] select[name="profile_id"]`, chromedp.ByQuery),
		ClickWhenStill(`.peart-drawer[open] button[type="submit"]`),
		chromedp.WaitNotPresent(".peart-drawer[open]", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-report-list .peart-report-card", chromedp.ByQuery),
		WaitFor("the report card to read Ready", `({
			done: !!document.querySelector(".peart-report-card")?.textContent.includes("Ready"),
			seen: document.querySelector(".peart-report-card")?.textContent?.trim()?.slice(0, 120) ?? null,
		})`),
		chromedp.AttributeValue(
			`.peart-report-card a.peart-button`, "href", &downloadHref, nil, chromedp.ByQuery,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	// Task REPORTS-POLISH: the breadcrumb names where this screen sits, and the subtitle must not
	// claim a delivery that has not happened -- this engagement has a generated version and no
	// released one.
	var crumbText, subtitleText string
	if err := browserrun.Run(ctx,
		chromedp.Text(".peart-crumbs", &crumbText, chromedp.ByQuery),
		chromedp.Text(".peart-page-head-sub", &subtitleText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read crumbs and subtitle): %v", err)
	}
	watcher.Assert(t)

	for _, want := range []string{"Acme", "Teste de intrusão de demonstração", "Reports"} {
		if !strings.Contains(crumbText, want) {
			t.Errorf("breadcrumb = %q, want it to contain %q", crumbText, want)
		}
	}
	if !strings.Contains(subtitleText, "no delivery yet") {
		t.Errorf("subtitle = %q, want it to say there has been no delivery yet", subtitleText)
	}
	if strings.Contains(subtitleText, "last delivery") {
		t.Errorf("subtitle = %q claims a delivery for an engagement that has released nothing", subtitleText)
	}

	if !strings.Contains(downloadHref, "/api/v1/reports/") || !strings.HasSuffix(downloadHref, "/download") {
		t.Errorf("download link href = %q, want it to point at /api/v1/reports/{id}/download", downloadHref)
	}
}

// TestReportReleaseAndWithdraw is the required proof for release and withdraw, mirroring
// TestFindingPublishDialogShowsIrreversibleWarningAndClosesOnCancel's own shape for the warning
// check: seeds a ready report directly (release/withdraw's own concern is the action, not
// generation, already covered above), releases it through the dialog, confirms the row shows
// released, withdraws it, confirms it no longer does.
func TestReportReleaseAndWithdraw(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	r, err := app.Store.CreateGeneratedReport(
		ctx, app.Demo.EngagementID, nil, "x", "pdf", domain.ReportDocumentKindFull, "pt-BR", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := app.Store.FinalizeGeneratedReport(ctx, app.Demo.EngagementID, r.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	var warningText string
	if err := browserrun.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/reports.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-report-list .peart-report-card", chromedp.ByQuery),
		ClickWhenStill(".peart-report-actions button.peart-button--secondary"),
		chromedp.WaitVisible(".peart-report-release-dialog[open]", chromedp.ByQuery),
		chromedp.Text(".peart-report-release-dialog .peart-finding-publish-warning", &warningText, chromedp.ByQuery),
		chromedp.SendKeys("#release-notes", "Fixed the CVSS score on finding 01.", chromedp.ByQuery),
		ClickWhenStill(".peart-report-release-dialog .peart-finding-publish-dialog-actions .peart-button--primary"),
		chromedp.WaitNotPresent(".peart-report-release-dialog[open]", chromedp.ByQuery),
		chromedp.Poll(
			`document.querySelector(".peart-report-card")?.textContent.includes("Withdraw")`, nil,
		),
		// Task TOAST-3: release now raises a toast too. Dismissed here, before the withdraw phase
		// below, so it can never visually sit over -- and intercept a click meant for -- the same
		// bottom-right corner of a table this short in a small enough viewport (confirmed directly:
		// elementFromPoint at the Withdraw button's own center otherwise returns the toast itself).
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
		ClickWhenStill(".peart-toast--success .peart-toast-dismiss"),
		chromedp.Poll(`document.querySelectorAll(".peart-toast--success").length === 0`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (release): %v", err)
	}
	if !strings.Contains(warningText, "portal") {
		t.Errorf("release dialog warning = %q, want it to mention the client portal", warningText)
	}

	released, err := app.Store.GetGeneratedReport(ctx, app.Demo.EngagementID, r.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport after release: %v", err)
	}
	if released.ReleasedAt == nil {
		t.Error("ReleasedAt = nil after releasing through the dialog, want it set")
	}
	if released.ReleaseNotes != "Fixed the CVSS score on finding 01." {
		t.Errorf("ReleaseNotes = %q, want the text typed into the dialog's own textarea", released.ReleaseNotes)
	}

	// Task REPORTS-POLISH: with a version released, the subtitle names the delivery -- relative for
	// reading, absolute for precision -- where before the release it said there had been none. The
	// relative half is Intl's ("today" for one released a moment ago), so this asserts the fixed
	// wording around it and the absolute timestamp rather than restating what Intl produces.
	var subtitleText string
	if err := browserrun.Run(browserCtx,
		chromedp.Text(".peart-page-head-sub", &subtitleText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read subtitle after release): %v", err)
	}
	if !strings.Contains(subtitleText, "last delivery") {
		t.Errorf("subtitle = %q, want it to name the delivery once a version is released", subtitleText)
	}
	if want := (*released.ReleasedAt)[:10]; !strings.Contains(subtitleText, want) {
		t.Errorf("subtitle = %q, want it to carry the absolute release date %q", subtitleText, want)
	}

	if err := browserrun.Run(browserCtx,
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		ClickWhenStill(".peart-report-actions button.peart-button--secondary"),
		chromedp.Poll(
			`!document.querySelector(".peart-report-card")?.textContent.includes("Withdraw")`, nil,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (withdraw): %v", err)
	}
	watcher.Assert(t)

	withdrawn, err := app.Store.GetGeneratedReport(ctx, app.Demo.EngagementID, r.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport after withdrawal: %v", err)
	}
	if withdrawn.ReleasedAt != nil {
		t.Error("ReleasedAt is still set after withdrawing through the table, want nil")
	}
}

// TestReportGenerateShowsUnpublishedChangesWarning is docs/ux-flows.md section 8 step 3's own
// required proof: a finding still in draft must produce the warning, with a working shortcut to
// findings.html, before the pentester generates a report that would otherwise silently leave it out.
func TestReportGenerateShowsUnpublishedChangesWarning(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var warningVisible bool
	var linkHref string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/reports.html?engagement="+app.Demo.EngagementID),
		// The warning moved into the generate drawer with task REDESIGN-REPORTS: it is a caution
		// about what a report would contain, so it belongs where the decision to generate one is
		// made, not on a page someone opened to check an old version.
		chromedp.WaitVisible(".peart-page-head .peart-button--primary", chromedp.ByQuery),
		ClickWhenStill(".peart-page-head .peart-button--primary"),
		chromedp.WaitVisible(".peart-drawer[open]", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-drawer .peart-finding-publish-warning") !== null`, nil),
		chromedp.Evaluate(`document.querySelector(".peart-drawer .peart-finding-publish-warning") !== null`, &warningVisible),
		chromedp.AttributeValue(
			".peart-drawer .peart-finding-publish-warning a", "href", &linkHref, nil, chromedp.ByQuery,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !warningVisible {
		t.Fatal("unpublished-changes warning did not appear for an engagement whose only findings are drafts")
	}
	want := "/findings.html?engagement=" + app.Demo.EngagementID
	if linkHref != want {
		t.Errorf("warning link href = %q, want %q", linkHref, want)
	}
}

// TestGenerateRetestSummaryFromTheDrawerOverBrowser is criterion 9: the choice between the full
// report and the retest summary exists on screen, only for PDF, and a summary asked for there really
// reaches ready.
//
// The kind picker appearing only for PDF is asserted on both sides -- present with PDF, gone after
// switching to xlsx -- because a picker that was always there would satisfy the first half alone,
// and the summary exists in no other encoding.
func TestGenerateRetestSummaryFromTheDrawerOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const drawerKindSel = `.peart-drawer[open] #report-document-kind`
	var kindWithXLSX int
	var generatedKind, generatedStatus string
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the reports screen", chromedp.Navigate(
			app.BaseURL() + "/reports.html?engagement=" + app.Demo.EngagementID)},
		Step{"the generate button is there",
			chromedp.WaitVisible(".peart-page-head .peart-button--primary", chromedp.ByQuery)},
		Step{"open the generate drawer", ClickWhenStill(".peart-page-head .peart-button--primary")},
		Step{"the drawer offers the format", chromedp.WaitVisible(
			`.peart-drawer[open] #report-format`, chromedp.ByQuery)},
		Step{"and, for pdf, the document kind", chromedp.WaitVisible(drawerKindSel, chromedp.ByQuery)},

		Step{"choose a format the summary cannot use", chromedp.SetValue(
			`.peart-drawer[open] #report-format`, "xlsx", chromedp.ByQuery)},
		Step{"the kind picker is gone", chromedp.Poll(
			`document.querySelector("`+drawerKindSel+`") === null`, nil)},
		Step{"count it", chromedp.Evaluate(
			`document.querySelectorAll("`+drawerKindSel+`").length`, &kindWithXLSX)},

		Step{"go back to pdf", chromedp.SetValue(
			`.peart-drawer[open] #report-format`, "pdf", chromedp.ByQuery)},
		Step{"the kind picker is back", chromedp.WaitVisible(drawerKindSel, chromedp.ByQuery)},
		Step{"ask for the retest summary", chromedp.SetValue(
			drawerKindSel, "retest_summary", chromedp.ByQuery)},
		Step{"submit", ClickWhenStill(`.peart-drawer[open] button[type="submit"]`)},

		// Read from the API rather than from the row on screen: what this proves is that a summary
		// asked for through this form really generates, and the document's own kind is what says so.
		Step{"the summary reaches ready", WaitFor("the retest summary to reach ready", `(async () => {
			const list = await fetch("/api/v1/engagements/`+app.Demo.EngagementID+`/reports",
				{ credentials: "same-origin" }).then((r) => r.json());
			const summary = (list.items ?? list).find((r) => r.document_kind === "retest_summary");
			return {done: !!summary && summary.status === "ready",
				seen: summary ? {status: summary.status} : {summaries: 0}};
		})()`)},
		Step{"read what was generated", chromedp.Evaluate(`(async () => {
			const list = await fetch("/api/v1/engagements/`+app.Demo.EngagementID+`/reports",
				{ credentials: "same-origin" }).then((r) => r.json());
			const summary = (list.items ?? list).find((r) => r.document_kind === "retest_summary");
			return summary.document_kind + "|" + summary.status;
		})()`, &generatedKind, awaitPromise)},
	)
	watcher.Assert(t)

	if kindWithXLSX != 0 {
		t.Errorf("the document-kind picker is on screen with xlsx chosen (%d), want it offered only for "+
			"pdf: the summary exists in no other encoding", kindWithXLSX)
	}
	parts := strings.SplitN(generatedKind, "|", 2)
	if len(parts) == 2 {
		generatedKind, generatedStatus = parts[0], parts[1]
	}
	if generatedKind != "retest_summary" || generatedStatus != "ready" {
		t.Errorf("the generated document is %q in status %q, want a retest_summary that reached ready",
			generatedKind, generatedStatus)
	}
}
