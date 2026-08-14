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
//
// Fase 20 extends this same scenario for its own required proof: "ao clicar em Criar achado, ela
// abre outro formulário e aí tem que clicar em editar, não pode ser assim" -- the embedded editor
// used to mount read-only (a static <dl>, "Editar" a separate click away) until finding-create.js
// started passing it auto-edit. What follows the original assertions checks that fix directly:
// the edit form's own content fields are on screen immediately, with no .peart-finding-edit button
// anywhere to click.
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

	// The edit form's own content fields, not the read-only <dl> summary: title, executive summary,
	// technical description and recommendation are always visible; the rest (Defense note and the
	// like) are collapsed behind an Expand button, not simply absent.
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`peart-finding-editor input[name="title"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-finding-editor textarea[name="executive_summary"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-finding-editor textarea[name="technical_description"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-finding-editor textarea[name="recommendation"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-finding-editor .peart-finding-toggle-extra-fields`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (edit fields visible with no click): %v", err)
	}
	var editButtonCount int
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(
			`document.querySelectorAll("peart-finding-editor .peart-finding-edit").length`, &editButtonCount,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (count edit buttons): %v", err)
	}
	if editButtonCount != 0 {
		t.Errorf("peart-finding-editor still shows %d .peart-finding-edit button(s); a freshly created finding should start already editable", editButtonCount)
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

// TestNewAssetFormDoesNotHideFindingFormOverBrowser is Fase 18's own required proof for "ao
// adicionar um novo ativo, ele encolhe/esconde o formulário de novo achado": opening the inline
// "New asset" panel from an engagement that already has one (app.Demo.EngagementID does) must leave
// the finding form -- and whatever the pentester already typed into it -- fully in place, and the
// asset just created must show up in that same form's own asset picker afterwards.
func TestNewAssetFormDoesNotHideFindingFormOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const findingTitle = "Path traversal no upload de arquivos"
	const assetName = "files.example.com"
	var titleWhileAssetFormOpen string
	var assetOptions string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(`#finding-title`, chromedp.ByQuery),
		setInputValue(`#finding-title`, findingTitle),

		setInputValue(`#finding-new-asset-name`, assetName),
		chromedp.Evaluate(`document.querySelector('#finding-new-asset-name')
			.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }))`, nil),
		chromedp.WaitVisible(`.peart-finding-inline-asset #asset-name`, chromedp.ByQuery),

		// The finding form -- title included, still carrying what was typed above -- must still be on
		// the page, not replaced by the asset panel the way it used to be.
		chromedp.WaitVisible(`#finding-title`, chromedp.ByQuery),
		chromedp.Value(`#finding-title`, &titleWhileAssetFormOpen, chromedp.ByQuery),

		chromedp.Click(`.peart-finding-inline-asset button[type="button"].peart-button--primary`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`.peart-finding-inline-asset`, chromedp.ByQuery),
		chromedp.Poll(elementContainsTextExpr("select#finding-asset", assetName), nil),
		chromedp.Evaluate(`document.querySelector("#finding-asset").outerHTML`, &assetOptions),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if titleWhileAssetFormOpen != findingTitle {
		t.Errorf("finding title while the asset panel was open = %q, want %q still there", titleWhileAssetFormOpen, findingTitle)
	}
	if !strings.Contains(assetOptions, assetName) {
		t.Errorf("asset picker after creating %q = %s, want it listed", assetName, assetOptions)
	}
	watcher.Assert(t)
}

// TestCreateFormContentFieldsPersistOnSubmitOverBrowser is Fase 21's own required proof for "os
// campos devem estar todos lá": Executive summary, Technical description and Recommendation are
// reachable on the pre-submit create form itself now, not only after the finding already exists,
// and CreateFinding actually sends them along with title/asset/severity in one call -- there is no
// separate save step for content typed before the finding exists.
func TestCreateFormContentFieldsPersistOnSubmitOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const findingTitle = "Achado com conteúdo preenchido de cara"
	const summary = "Resumo executivo preenchido antes de criar"
	const techDesc = "Descrição técnica preenchida antes de criar"
	const recommendation = "Recomendação preenchida antes de criar"

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(`#finding-title`, chromedp.ByQuery),
		setInputValue(`#finding-title`, findingTitle),
		setInputValue(`textarea[name="executive_summary"]`, summary),
		setInputValue(`textarea[name="technical_description"]`, techDesc),
		setInputValue(`textarea[name="recommendation"]`, recommendation),
		chromedp.Click(`peart-finding-create form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-editor .peart-finding-header", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	all, err := app.Store.ListFindings(context.Background(), app.Demo.EngagementID, store.FindingFilter{}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	var found *store.Finding
	for i, f := range all {
		if f.Title == findingTitle {
			found = &all[i]
		}
	}
	if found == nil {
		t.Fatalf("no finding titled %q found among %d listed", findingTitle, len(all))
	}
	full, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, found.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if full.ExecutiveSummary != summary {
		t.Errorf("ExecutiveSummary = %q, want %q", full.ExecutiveSummary, summary)
	}
	if full.TechnicalDescription != techDesc {
		t.Errorf("TechnicalDescription = %q, want %q", full.TechnicalDescription, techDesc)
	}
	if full.Recommendation != recommendation {
		t.Errorf("Recommendation = %q, want %q", full.Recommendation, recommendation)
	}
}
