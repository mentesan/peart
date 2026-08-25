package webtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestImportFindingsForRetestOverBrowser is task CLONE-B2a's own end-to-end proof for POST
// .../import-findings (task CLONE-B1): a second engagement of the demo client is seeded with two
// findings, one on an asset sharing the target's own asset name ("Aplicação web principal", the
// exact name seedDemo already gives app.Demo.AssetID) and one on an asset with no counterpart in the
// target -- the two paths store.ImportFindingsForRetest's own doc comment names, imported and
// skipped, both exercised for real rather than assumed from the store-level test alone.
func TestImportFindingsForRetestOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	source, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "CLONE-B2a retest source", Status: domain.EngagementInProgress,
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	matchingAsset, err := app.Store.CreateAsset(ctx0, source.ID, store.AssetInput{
		Name: "Aplicação web principal", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset (matching): %v", err)
	}
	orphanAsset, err := app.Store.CreateAsset(ctx0, source.ID, store.AssetInput{
		Name: "Ativo sem par no destino", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset (orphan): %v", err)
	}
	if _, err := app.Store.CreateFinding(ctx0, source.ID, store.FindingInput{
		AssetID: matchingAsset.ID, Title: "CLONE-B2a importable finding", Severity: domain.SeverityHigh,
	}, nil); err != nil {
		t.Fatalf("CreateFinding (importable): %v", err)
	}
	skipped, err := app.Store.CreateFinding(ctx0, source.ID, store.FindingInput{
		AssetID: orphanAsset.ID, Title: "CLONE-B2a skipped finding", Severity: domain.SeverityLow,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding (skipped): %v", err)
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Accessibility: <label for> on the source select, the findings list as a <fieldset>/<legend>,
	// the result panel as role="status" -- task's own explicit requirement, checked directly rather
	// than assumed from the markup alone.
	var hasLabelFor, hasFieldsetLegend bool
	var checkboxCount int
	var selectAllChecked bool
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		chromedp.WaitVisible(`#import-findings-source`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('label[for="import-findings-source"]') !== null`, &hasLabelFor),
		chromedp.Poll(
			fmt.Sprintf(`Array.from(document.querySelector("#import-findings-source").options).some((o) => o.textContent.includes(%q))`, source.Code),
			nil,
		),
		chromedp.SetValue(`#import-findings-source`, source.ID, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector("#import-findings-source").dispatchEvent(new Event("change", { bubbles: true }))`, nil),
		chromedp.WaitVisible(`.peart-import-findings-fieldset`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-import-findings-fieldset legend") !== null`, &hasFieldsetLegend),
		chromedp.Evaluate(`document.querySelectorAll(".peart-import-findings-list input[type=checkbox]").length`, &checkboxCount),
		chromedp.Evaluate(`document.querySelector(".peart-import-findings-select-all input").checked`, &selectAllChecked),
	); err != nil {
		t.Fatalf("chromedp.Run (open picker): %v", err)
	}
	if !hasLabelFor {
		t.Error("no <label for> pointing at the source select")
	}
	if !hasFieldsetLegend {
		t.Error("findings list is not a <fieldset> with a <legend>")
	}
	if checkboxCount != 2 {
		t.Errorf("checkbox count = %d, want 2 (one per source finding)", checkboxCount)
	}
	if !selectAllChecked {
		t.Error("select-all is not checked by default")
	}

	// Unchecking every finding disables the import button; re-checking select-all re-enables it --
	// task's own "botão desabilitado sem seleção."
	var disabledWithNoneSelected, enabledWithAllSelected bool
	if err := chromedp.Run(ctx,
		chromedp.Click(`.peart-import-findings-select-all input`, chromedp.ByQuery),
		chromedp.Evaluate(
			`document.querySelector(".peart-import-findings-fieldset button.peart-button--primary").disabled`,
			&disabledWithNoneSelected,
		),
		chromedp.Click(`.peart-import-findings-select-all input`, chromedp.ByQuery),
		chromedp.Evaluate(
			`!document.querySelector(".peart-import-findings-fieldset button.peart-button--primary").disabled`,
			&enabledWithAllSelected,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (toggle select-all): %v", err)
	}
	if !disabledWithNoneSelected {
		t.Error("import button is not disabled with nothing selected")
	}
	if !enabledWithAllSelected {
		t.Error("import button did not re-enable after select-all was re-checked")
	}

	var resultText, skippedText string
	var hasStatusRole bool
	if err := chromedp.Run(ctx,
		chromedp.Click(`.peart-import-findings-fieldset button.peart-button--primary`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-import-findings-result`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('.peart-import-findings-result[role="status"]') !== null`, &hasStatusRole),
		chromedp.Text(`.peart-import-findings-result p`, &resultText, chromedp.ByQuery),
		chromedp.Text(`.peart-import-findings-result ul`, &skippedText, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-toast--success`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (import): %v", err)
	}
	if !hasStatusRole {
		t.Error("result panel is missing role=\"status\"")
	}
	if !containsAll(resultText, "1") {
		t.Errorf("result text = %q, want it to say 1 finding imported", resultText)
	}
	if !containsAll(skippedText, skipped.DisplayID) || !containsAll(skippedText, "No matching asset") {
		t.Errorf("skipped text = %q, want it to name %s and the localized no-match reason", skippedText, skipped.DisplayID)
	}

	watcher.Assert(t)

	// The imported finding really landed in the target engagement, not just claimed to in the
	// result panel: navigate to findings.html and read it back through the real list.
	var findingsPageText string
	if err := chromedp.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(`table.peart-table`, chromedp.ByQuery),
		chromedp.Text(`body`, &findingsPageText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (verify findings list): %v", err)
	}
	if !containsAll(findingsPageText, "CLONE-B2a importable finding") {
		t.Error("target engagement's findings list does not show the imported finding")
	}
	if containsAll(findingsPageText, "CLONE-B2a skipped finding") {
		t.Error("target engagement's findings list shows the skipped finding, want it absent")
	}
}
