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

// TestCreateAssetAndFindingOverBrowser is task 11.1's own end-to-end proof: PeartFindingCreate
// really reaches POST /engagements/{id}/assets and POST /engagements/{id}/findings, and the second
// (previously undiscoverable) gap the same investigation found -- an engagement with no asset yet
// has nothing for the finding form's own asset picker to offer -- is what this test deliberately
// exercises, using a fresh engagement rather than app.Demo.EngagementID, which already has an asset
// seeded. Since task 13.3 removed the toggle that used to hide this form, the form (asset step
// first, since no asset exists yet) is expected to already be visible on navigation, with no click
// needed to reveal it.
//
// Fase 23's own rework replaced the embedded-editor screen this test used to end on ("Criar achado"
// then a required "Concluir" click, reported directly as redundant for the common case) with an
// immediate finish: submitting resets the form straight back to blank and tells the table to reload,
// with no intermediate screen at all. What follows the submit here checks that directly -- the title
// input empty again, and the finding itself real, in the table and in the store.
func TestCreateAssetAndFindingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	engagement, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento sem ativo ainda",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const assetName = "app.example.com"
	const findingTitle = "SQL injection no login"
	var finalURL, titleAfterSubmit string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagement.ID),
		OpenFindingCreate(),
		// No asset exists yet on this engagement: the asset creation form must be what shows first,
		// never the finding form with an empty, unusable asset picker.
		chromedp.WaitVisible(`input[name="name"]`, chromedp.ByQuery),
		setInputValue(`input[name="name"]`, assetName),
		ClickWhenStill(`peart-finding-create form button[type="submit"]`),

		// Once the asset is created, the finding form itself replaces it. Its own Create button lives
		// in the drawer's real footer (task EDITOR-ADJUST-4), a sibling of peart-finding-create rather
		// than a descendant of it -- submit="finding-create-form" is what still reaches the form from
		// out there. SubmitFinding (task HYGIENE-2) is what scopes to that footer.
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		setInputValue(`input[name="title"]`, findingTitle),
		SubmitFinding(),

		// Polling, not WaitVisible: the title input never leaves the DOM (there is no intermediate
		// screen to wait out anymore), it just goes back to empty once _resetForm runs.
		chromedp.Poll(`document.querySelector('input[name="title"]')?.value === ""`, nil),
		chromedp.Value(`input[name="title"]`, &titleAfterSubmit, chromedp.ByQuery),
		chromedp.Poll(elementContainsTextExpr(".peart-findings-list-pane", findingTitle), nil),
		chromedp.Location(&finalURL),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.HasPrefix(finalURL, app.BaseURL()+"/findings.html") {
		t.Errorf("final URL = %q, want to have stayed on findings.html", finalURL)
	}
	if titleAfterSubmit != "" {
		t.Errorf("title input after submit = %q, want the form reset back to blank with no further click", titleAfterSubmit)
	}

	assets, err := app.Store.ListAssets(context.Background(), engagement.ID)
	if err != nil {
		t.Fatalf("ListAssets: %v", err)
	}
	if len(assets) != 1 || assets[0].Name != assetName {
		t.Errorf("assets = %+v, want exactly one named %q", assets, assetName)
	}

	findings, err := app.Store.ListFindings(context.Background(), engagement.ID, store.FindingFilter{}, store.FindingSortDisplayID, "", 10)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(findings) != 1 || findings[0].Title != findingTitle {
		t.Errorf("findings = %+v, want exactly one titled %q", findings, findingTitle)
	}

	watcher.Assert(t)
}

// assetPanelWait is the wait that follows the synthetic Enter, in the two tests that dispatch one.
// They are the only two in the suite that do, and both are in the ceiling family (task
// THE-GESTURE-SAYS-WHAT-IT-LEFT-BEHIND). done is exactly what the chromedp.WaitVisible it replaces
// asked: the field the assertion goes on to read is rendered.
//
// seen is the reason this stopped being a WaitVisible. The 2026-10-15 measurement put the stall on
// this one action, about 59s in flight with the seven before it summing some 300ms, and left three
// hypotheses that need different states to tell apart: the Enter produced nothing (no panel,
// _showAssetForm false), the panel came but the field had not rendered yet (panel, no field), or the
// field never received the name (typedValue and _assetName empty, so the gesture was dispatched
// against a state the handler refuses, since it reads this._assetName and not the field).
//
// Absent is never reported as empty. The handler reading _assetName makes an empty _assetName a real
// and interesting state, so a missing component collapsing to "" would hide the very difference being
// measured: every nullable field carries its own presence boolean, and undefined becomes null rather
// than disappearing from the JSON.
func assetPanelWait(what, fieldSelector string) chromedp.Action {
	return WaitFor(what, fmt.Sprintf(`(() => {
		const visible = (el) => !!el && el.getClientRects().length > 0;
		const orNull = (v) => (v === undefined ? null : v);
		const host = document.querySelector("peart-finding-create");
		const panel = document.querySelector(".peart-finding-inline-asset");
		const field = document.querySelector(%q);
		const typed = document.querySelector("#finding-new-asset-name");
		return {
			done: visible(field),
			seen: {
				panelPresent: !!panel,
				fieldPresent: !!field,
				fieldVisible: visible(field),
				typedFieldPresent: !!typed,
				typedValue: typed ? orNull(typed.value) : null,
				componentPresent: !!host,
				showAssetForm: host ? orNull(host._showAssetForm) : null,
				assetName: host ? orNull(host._assetName) : null,
			},
		};
	})()`, fieldSelector))
}

// browserSays renders what the Watcher collected, for a failure that aborts before watcher.Assert
// would run. A render that did not happen is the suspect here, and what the browser complained about
// is the cheapest evidence there is; on the t.Fatalf path it was being thrown away.
func browserSays(w *Watcher) string {
	violations := w.Violations()
	if len(violations) == 0 {
		return "the browser reported no CSP violation, console error or uncaught exception"
	}
	return fmt.Sprintf("the browser reported %d problem(s):\n%s", len(violations), strings.Join(violations, "\n"))
}

// TestNewAssetNameFieldOpensAssetFormOverBrowser is task 17.5's own required proof: the "New asset"
// trigger, previously a button that looked enough like a text box to be mistaken for one, is now a
// real text input living on the same row as "Create finding" (task 17.4) -- typing a name and
// pressing Enter opens the (now condensed, one-row) asset creation form with that name already
// carried over, no second trigger needed.
func TestNewAssetNameFieldOpensAssetFormOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const assetName = "api.example.com"
	var carriedName string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(`#finding-new-asset-name`, chromedp.ByQuery),
		setInputValue(`#finding-new-asset-name`, assetName),
		chromedp.Evaluate(`document.querySelector('#finding-new-asset-name')
			.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }))`, nil),
		assetPanelWait("the asset form to open after the synthetic Enter", "#asset-name"),
		chromedp.Value(`#asset-name`, &carriedName, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("browserrun.Run: %v\n%s", err, browserSays(watcher))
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

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const findingTitle = "Path traversal no upload de arquivos"
	const assetName = "files.example.com"
	var titleWhileAssetFormOpen string
	var assetOptions string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(`#finding-title`, chromedp.ByQuery),
		setInputValue(`#finding-title`, findingTitle),

		setInputValue(`#finding-new-asset-name`, assetName),
		chromedp.Evaluate(`document.querySelector('#finding-new-asset-name')
			.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }))`, nil),
		assetPanelWait("the inline asset panel to open after the synthetic Enter",
			".peart-finding-inline-asset #asset-name"),

		// The finding form -- title included, still carrying what was typed above -- must still be on
		// the page, not replaced by the asset panel the way it used to be.
		chromedp.WaitVisible(`#finding-title`, chromedp.ByQuery),
		chromedp.Value(`#finding-title`, &titleWhileAssetFormOpen, chromedp.ByQuery),

		ClickWhenStill(`.peart-finding-inline-asset button[type="button"].peart-button--primary`),
		chromedp.WaitNotPresent(`.peart-finding-inline-asset`, chromedp.ByQuery),
		// The asset picker is a chip now (task EDITOR-ADJUST-6), not a <select>; _submitAsset auto-
		// selects the asset it just created, so the newly-created name is what the chip shows.
		chromedp.Poll(elementContainsTextExpr(".peart-finding-create-asset-header .peart-asset-chip-name", assetName), nil),
		chromedp.Text(".peart-finding-create-asset-header .peart-asset-chip-name", &assetOptions, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("browserrun.Run: %v\n%s", err, browserSays(watcher))
	}

	if titleWhileAssetFormOpen != findingTitle {
		t.Errorf("finding title while the asset panel was open = %q, want %q still there", titleWhileAssetFormOpen, findingTitle)
	}
	if !strings.Contains(assetOptions, assetName) {
		t.Errorf("asset chip after creating %q = %q, want it selected", assetName, assetOptions)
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

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const findingTitle = "Achado com conteúdo preenchido de cara"
	const summary = "Resumo executivo preenchido antes de criar"
	const techDesc = "Descrição técnica preenchida antes de criar"
	const recommendation = "Recomendação preenchida antes de criar"

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(`#finding-title`, chromedp.ByQuery),
		setInputValue(`#finding-title`, findingTitle),
		setInputValue(`textarea[name="executive_summary"]`, summary),
		setInputValue(`textarea[name="technical_description"]`, techDesc),
		setInputValue(`textarea[name="recommendation"]`, recommendation),
		// The Create button lives in the drawer's real footer (task EDITOR-ADJUST-4), a sibling of
		// peart-finding-create, not a descendant of it. SubmitFinding (task HYGIENE-2) scopes to it.
		SubmitFinding(),
		// Fase 23's own rework: submitting resets the form immediately, no intermediate screen to
		// wait out -- the title input going back to empty is what proves the round trip completed.
		chromedp.Poll(`document.querySelector('#finding-title')?.value === ""`, nil),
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
