package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/store"
)

// TestCreateAssetAndFindingOverBrowser is task 11.1's own end-to-end proof: PeartFindingCreate
// really reaches POST /engagements/{id}/assets and POST /engagements/{id}/findings, and the second
// (previously undiscoverable) gap the same investigation found -- an engagement with no asset yet
// has nothing for the finding form's own asset picker to offer -- is what this test deliberately
// exercises, using a fresh engagement rather than app.Demo.EngagementID, which already has an asset
// seeded. Ends with <peart-finding-editor> embedded in place of the create form (a later fix,
// replacing an earlier redirect to finding.html -- see finding-create.js's own doc comment), not
// this element trying to own the finding's full content form itself. Since task 13.3 removed the
// toggle that used to hide this form, the form (asset step first, since no asset exists yet) is
// expected to already be visible on navigation, with no click needed to reveal it.
func TestCreateAssetAndFindingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	engagement, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento sem ativo ainda",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const assetName = "app.example.com"
	const findingTitle = "SQL injection no login"
	var finalURL string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagement.ID),

		// No asset exists yet on this engagement: the asset creation form must be what shows first,
		// never the finding form with an empty, unusable asset picker.
		chromedp.WaitVisible(`input[name="name"]`, chromedp.ByQuery),
		setInputValue(`input[name="name"]`, assetName),
		chromedp.Click(`peart-finding-create form button[type="submit"]`, chromedp.ByQuery),

		// Once the asset is created, the finding form itself replaces it.
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		setInputValue(`input[name="title"]`, findingTitle),
		chromedp.Click(`peart-finding-create form button[type="submit"]`, chromedp.ByQuery),

		// peart-finding-editor itself exists in the DOM well before its own async getFinding call
		// resolves; waiting on it alone would be vacuously true. .peart-finding-header only renders
		// once the fetched finding's own title is available to show.
		chromedp.WaitVisible("peart-finding-editor .peart-finding-header", chromedp.ByQuery),
		chromedp.Location(&finalURL),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.HasPrefix(finalURL, app.BaseURL()+"/findings.html") {
		t.Errorf("final URL = %q, want to have stayed on findings.html", finalURL)
	}

	var editorHTML string
	if err := chromedp.Run(ctx, chromedp.OuterHTML("peart-finding-editor", &editorHTML, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (read editor): %v", err)
	}
	if !strings.Contains(editorHTML, findingTitle) {
		t.Errorf("finding editor does not show the newly created finding's title %q:\n%s", findingTitle, editorHTML)
	}

	assets, err := app.Store.ListAssets(context.Background(), engagement.ID)
	if err != nil {
		t.Fatalf("ListAssets: %v", err)
	}
	if len(assets) != 1 || assets[0].Name != assetName {
		t.Errorf("assets = %+v, want exactly one named %q", assets, assetName)
	}

	watcher.Assert(t)
}

// TestNewAssetNameFieldOpensAssetFormOverBrowser is task 17.5's own required proof: the "New asset"
// trigger, previously a button that looked enough like a text box to be mistaken for one, is now a
// real text input living on the same row as "Create finding" (task 17.4) -- typing a name and
// pressing Enter opens the (now condensed, one-row) asset creation form with that name already
// carried over, no second trigger needed.
func TestNewAssetNameFieldOpensAssetFormOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const assetName = "api.example.com"
	var carriedName string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(`#finding-new-asset-name`, chromedp.ByQuery),
		setInputValue(`#finding-new-asset-name`, assetName),
		chromedp.Evaluate(`document.querySelector('#finding-new-asset-name')
			.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }))`, nil),
		chromedp.WaitVisible(`#asset-name`, chromedp.ByQuery),
		chromedp.Value(`#asset-name`, &carriedName, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if carriedName != assetName {
		t.Errorf("asset name field after opening the form = %q, want the typed name %q carried over", carriedName, assetName)
	}
	watcher.Assert(t)
}
