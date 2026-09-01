package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestFindingRailAdjustmentRowShowsNoneWhenEmptyOverBrowser is task SEVERITY-ADJUSTMENT's own
// required proof that the rail's own "Ajuste" row (mockups/peart-finding-editor.html) exists and
// reads correctly for a finding that carries no adjustment: not the field this task set out to
// build (severity_adjusted/severity_adjust_reason already existed, store through report, since task
// 9.19 -- see this task's own commit message), but the one thing that was actually missing, a
// control anywhere in web/js/ that could set it.
func TestFindingRailAdjustmentRowShowsNoneWhenEmptyOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	finding, err := app.Store.CreateFinding(ctx, app.Demo.EngagementID, store.FindingInput{
		AssetID: app.Demo.AssetID, Title: "Adjustment row, no adjustment yet", Severity: domain.SeverityHigh,
	}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctxB, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var summaryText string
	if err := chromedp.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+finding.ID),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.Click(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-severity-adjustment-summary`, chromedp.ByQuery),
		chromedp.Text(`.peart-severity-adjustment-summary`, &summaryText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if strings.TrimSpace(summaryText) != "None" {
		t.Errorf("adjustment summary = %q, want %q for a finding with no adjustment", summaryText, "None")
	}
}

// TestFindingRailAdjustmentSaveAndClearOverBrowser is task SEVERITY-ADJUSTMENT's own end-to-end
// proof: picking a severity and typing a reason in the rail's own dialog actually reaches
// store.SetSeverityAdjustment (PUT /findings/{id}/severity-adjustment, unchanged since task 9.19),
// and removing it actually reaches store.ClearSeverityAdjustment (DELETE, same route) -- both read
// back from the store directly, not merely from what the dialog claims.
func TestFindingRailAdjustmentSaveAndClearOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	finding, err := app.Store.CreateFinding(ctx, app.Demo.EngagementID, store.FindingInput{
		AssetID: app.Demo.AssetID, Title: "Adjustment save and clear", Severity: domain.SeverityMedium,
	}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctxB, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	const reason = "Elevado por contexto de negócio: exposição de PII"
	var summaryAfterSave string
	if err := chromedp.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+finding.ID),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.Click(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-severity-adjustment-summary`, chromedp.ByQuery),
		chromedp.Click(`.peart-severity-adjustment-summary`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-severity-adjustment-dialog[open]`, chromedp.ByQuery),
		chromedp.Click(`.peart-severity-adjustment-dialog .peart-sevpick-btn--critical`, chromedp.ByQuery),
		setInputValue(`.peart-severity-adjustment-dialog textarea`, reason),
		chromedp.Click(`.peart-severity-adjustment-dialog .peart-button--primary`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`.peart-severity-adjustment-dialog[open]`, chromedp.ByQuery),
		chromedp.Text(`.peart-severity-adjustment-summary`, &summaryAfterSave, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (save): %v", err)
	}
	watcher.Assert(t)

	if strings.TrimSpace(summaryAfterSave) != "Critical" {
		t.Errorf("adjustment summary after save = %q, want %q", summaryAfterSave, "Critical")
	}

	afterSave, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, finding.ID)
	if err != nil {
		t.Fatalf("GetFinding after save: %v", err)
	}
	if afterSave.SeverityAdjusted == nil || *afterSave.SeverityAdjusted != domain.SeverityCritical {
		t.Errorf("stored SeverityAdjusted = %v, want %q", afterSave.SeverityAdjusted, domain.SeverityCritical)
	}
	if afterSave.SeverityAdjustReason != reason {
		t.Errorf("stored SeverityAdjustReason = %q, want %q", afterSave.SeverityAdjustReason, reason)
	}
	if afterSave.SeverityAdjustedBy == nil || *afterSave.SeverityAdjustedBy != app.Demo.Admin.UserID {
		t.Errorf("stored SeverityAdjustedBy = %v, want %q", afterSave.SeverityAdjustedBy, app.Demo.Admin.UserID)
	}

	var summaryAfterClear string
	if err := chromedp.Run(ctxB,
		chromedp.Click(`.peart-severity-adjustment-summary`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-severity-adjustment-dialog[open]`, chromedp.ByQuery),
		chromedp.Click(`.peart-severity-adjustment-dialog .peart-button--danger`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`.peart-severity-adjustment-dialog[open]`, chromedp.ByQuery),
		chromedp.Text(`.peart-severity-adjustment-summary`, &summaryAfterClear, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (clear): %v", err)
	}
	watcher.Assert(t)

	if strings.TrimSpace(summaryAfterClear) != "None" {
		t.Errorf("adjustment summary after clear = %q, want %q", summaryAfterClear, "None")
	}

	afterClear, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, finding.ID)
	if err != nil {
		t.Fatalf("GetFinding after clear: %v", err)
	}
	if afterClear.SeverityAdjusted != nil {
		t.Errorf("stored SeverityAdjusted after clear = %v, want nil", afterClear.SeverityAdjusted)
	}
	if afterClear.SeverityAdjustReason != "" {
		t.Errorf("stored SeverityAdjustReason after clear = %q, want empty", afterClear.SeverityAdjustReason)
	}
}

// TestFindingRailAdjustmentRequiresReasonOverBrowser is task SEVERITY-ADJUSTMENT's own required
// proof for the failure path: severityAdjustmentBody.validate() (internal/httpapi/finding.go) has
// required a non-empty reason since task 9.19; the dialog now enforces the same rule client-side,
// before ever sending the request, and neither path leaves a partial adjustment behind.
func TestFindingRailAdjustmentRequiresReasonOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	finding, err := app.Store.CreateFinding(ctx, app.Demo.EngagementID, store.FindingInput{
		AssetID: app.Demo.AssetID, Title: "Adjustment without a reason", Severity: domain.SeverityLow,
	}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctxB, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var errorText string
	var dialogStillOpen bool
	if err := chromedp.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+finding.ID),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.Click(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-severity-adjustment-summary`, chromedp.ByQuery),
		chromedp.Click(`.peart-severity-adjustment-summary`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-severity-adjustment-dialog[open]`, chromedp.ByQuery),
		chromedp.Click(`.peart-severity-adjustment-dialog .peart-sevpick-btn--low`, chromedp.ByQuery),
		// No reason typed: Save must refuse, inline, without ever reaching the network -- checked
		// below against this element's own client-side message text, not merely "some error appeared",
		// since severityAdjustmentBody.validate() (internal/httpapi/finding.go) would reject an empty
		// reason too, with a differently worded message; a network round trip's own latency would also
		// make this a slow, flaky wait instead of the same-tick rejection a client-side guard gives.
		chromedp.Click(`.peart-severity-adjustment-dialog .peart-button--primary`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-severity-adjustment-dialog .peart-field-error`, chromedp.ByQuery),
		chromedp.Text(`.peart-severity-adjustment-dialog .peart-field-error`, &errorText, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector(".peart-severity-adjustment-dialog[open]")`, &dialogStillOpen),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	const wantClientSideMessage = "A reason is required to save an adjustment."
	if strings.TrimSpace(errorText) != wantClientSideMessage {
		t.Errorf("inline error = %q, want the client-side message %q (a server round trip would read differently)",
			errorText, wantClientSideMessage)
	}
	if !dialogStillOpen {
		t.Error("dialog closed on a rejected save, want it to stay open so the reason can be typed")
	}

	stored, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, finding.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if stored.SeverityAdjusted != nil {
		t.Errorf("stored SeverityAdjusted = %v, want nil: a rejected save must not persist anything",
			stored.SeverityAdjusted)
	}
}

// TestFindingCreateAdjustmentSavesAgainstDraftOverBrowser is task SEVERITY-ADJUSTMENT's own required
// proof that the rail is genuinely shared: saving an adjustment before the finding being created has
// ever been submitted creates the draft first (_ensureDraftFinding, the same path
// peart-finding-techniques already uses to link a technique before a title exists), the same PUT
// then landing against that draft's own real id.
func TestFindingCreateAdjustmentSavesAgainstDraftOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	const title = "Adjustment saved from the creation screen"
	const reason = "Rebaixado, não explorável sem credencial interna"

	ctxB, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	if err := chromedp.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(`peart-finding-create input#finding-title`, chromedp.ByQuery),
		setInputValue(`peart-finding-create input#finding-title`, title),
		chromedp.WaitVisible(`peart-finding-create .peart-severity-adjustment-summary`, chromedp.ByQuery),
		chromedp.Click(`peart-finding-create .peart-severity-adjustment-summary`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-finding-create .peart-severity-adjustment-dialog[open]`, chromedp.ByQuery),
		chromedp.Click(`peart-finding-create .peart-severity-adjustment-dialog .peart-sevpick-btn--low`, chromedp.ByQuery),
		setInputValue(`peart-finding-create .peart-severity-adjustment-dialog textarea`, reason),
		chromedp.Click(`peart-finding-create .peart-severity-adjustment-dialog .peart-button--primary`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`peart-finding-create .peart-severity-adjustment-dialog[open]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	findings, err := app.Store.ListFindings(
		ctx, app.Demo.EngagementID, store.FindingFilter{}, store.FindingSortDisplayID, "", 50,
	)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	var found *store.Finding
	for i := range findings {
		if findings[i].Title == title {
			found = &findings[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("no finding titled %q found; saving the adjustment should have created the draft", title)
	}
	if found.SeverityAdjusted == nil || *found.SeverityAdjusted != domain.SeverityLow {
		t.Errorf("draft's own SeverityAdjusted = %v, want %q", found.SeverityAdjusted, domain.SeverityLow)
	}
	if found.SeverityAdjustReason != reason {
		t.Errorf("draft's own SeverityAdjustReason = %q, want %q", found.SeverityAdjustReason, reason)
	}
}
