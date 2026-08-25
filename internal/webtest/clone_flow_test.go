package webtest

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestCloneEngagementOpensInEditWithImportPreselectedOverBrowser is task CLONE-B2b's own end-to-end
// proof: clicking Duplicate on a real engagement with a real finding lands on the clone already in
// edit mode, with the duplicate notice showing and <peart-import-findings> already pointed at the
// source -- CLONE-B2a's own picker, findings and all, with no extra click.
func TestCloneEngagementOpensInEditWithImportPreselectedOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	source, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "CLONE-B2b source", Status: domain.EngagementInProgress,
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	asset, err := app.Store.CreateAsset(ctx0, source.ID, store.AssetInput{
		Name: "CLONE-B2b asset", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	if _, err := app.Store.CreateFinding(ctx0, source.ID, store.FindingInput{
		AssetID: asset.ID, Title: "CLONE-B2b carried-over finding", Severity: domain.SeverityHigh,
	}, nil); err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Without clonedFrom, an ordinary visit still lands on the read-only summary: the pre-existing
	// behavior task CLONE-B2b's own acceptance criteria requires stays untouched.
	// input[name="title"] is unique to the engagement's own edit form (_renderEditForm) -- the new
	// asset form below it (_renderCreateAssetForm) shares .peart-admin-create-form but uses name="name".
	var editFormVisible, noticeVisible bool
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+source.ID),
		chromedp.WaitVisible(`a[href*="findings.html"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('input[name="title"]') !== null`, &editFormVisible),
		chromedp.Evaluate(`document.querySelector(".peart-clone-notice") !== null`, &noticeVisible),
	); err != nil {
		t.Fatalf("chromedp.Run (plain visit): %v", err)
	}
	if editFormVisible {
		t.Error("a plain visit (no clonedFrom) has a title input visible, want the summary only")
	}
	if noticeVisible {
		t.Error("a plain visit (no clonedFrom) shows the clone notice, want none")
	}

	// Click Duplicate on the source engagement's own summary view. a[href*="findings.html"] is
	// already present on the source's own page too, so waiting for it alone would not actually wait
	// for the navigation; polling window.location while the navigation is in flight throws its own
	// "Inspected target navigated or closed" instead. input[name="title"] is the reliable signal:
	// absent from the source's own summary view (confirmed above), present only once the clone lands
	// already in edit mode -- exactly this task's own point.
	var urlAfterClone string
	if err := chromedp.Run(ctx,
		chromedp.Poll(`Array.from(document.querySelectorAll(".peart-button--secondary")).some((b) => b.textContent.trim() === "Duplicate")`, nil),
		chromedp.Evaluate(`Array.from(document.querySelectorAll(".peart-button--secondary"))
			.find((b) => b.textContent.trim() === "Duplicate").click()`, nil),
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		chromedp.Location(&urlAfterClone),
	); err != nil {
		t.Fatalf("chromedp.Run (click Duplicate): %v", err)
	}
	parsed, err := url.Parse(urlAfterClone)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", urlAfterClone, err)
	}
	q := parsed.Query()
	if q.Get("edit") != "1" {
		t.Errorf("clone url edit param = %q, want %q", q.Get("edit"), "1")
	}
	if q.Get("clonedFrom") != source.ID {
		t.Errorf("clone url clonedFrom param = %q, want %q", q.Get("clonedFrom"), source.ID)
	}
	cloneID := q.Get("id")
	if cloneID == "" || cloneID == source.ID {
		t.Fatalf("clone url id param = %q, want a new engagement id", cloneID)
	}

	var noticeText string
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		chromedp.Text(`.peart-clone-notice`, &noticeText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (clone landing): %v", err)
	}
	if !containsAll(noticeText, "duplicate") {
		t.Errorf("clone notice text = %q, want it to mention the duplicate", noticeText)
	}

	// <peart-import-findings> should already have the source preselected, with its own finding
	// already listed -- no extra click needed.
	var preselected string
	var findingListed bool
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`.peart-import-findings-fieldset`, chromedp.ByQuery),
		chromedp.Value(`#import-findings-source`, &preselected, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-import-findings-list").textContent.includes("CLONE-B2b carried-over finding")`, &findingListed),
	); err != nil {
		t.Fatalf("chromedp.Run (import-findings preselected): %v", err)
	}
	if preselected != source.ID {
		t.Errorf("preselected source = %q, want %q", preselected, source.ID)
	}
	if !findingListed {
		t.Error("import-findings checkbox list does not show the source's own finding")
	}

	watcher.Assert(t)
}
