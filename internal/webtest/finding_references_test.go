// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
)

// TestReferencesFieldPersistsAndShowsInReportStylePreviewOverBrowser is Fase 23's own required
// proof for "Faltou também o Campo 'Referências'... antes dos passos de exploração", updated for the
// reported "vamos... acrescentar o campo Recomendação [sic: Referências] à tela padrão de novo
// achado": the field is always visible now (the second column, alongside Recomendação), no longer
// behind "Extra fields" -- _extraFieldsState (finding-create.js) filters it out of the extra-field
// list for exactly that reason, the same way finding-editor.js's own _extraFieldKeys already does.
// This still confirms exploitation_steps is what "Extra fields" reveals first (in an otherwise-empty
// finding, task EDITOR-ADJUST-6's own filled-first order leaves the declared order as the tiebreaker)
// now that references_note no longer occupies that slot.
func TestReferencesFieldPersistsAndShowsInReportStylePreviewOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const findingTitle = "Achado com referências"
	const references = "https://owasp.org/www-community/attacks/SQL_Injection"

	var firstExtraFieldName string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(`#finding-title`, chromedp.ByQuery),
		setInputValue(`#finding-title`, findingTitle),
		setInputValue(`peart-finding-create textarea[name="references_note"]`, references),
		ClickWhenStill(`peart-finding-create .peart-finding-toggle-extra-fields`),
		chromedp.WaitVisible(`peart-finding-create .peart-extra-fields textarea`, chromedp.ByQuery),
		chromedp.Evaluate(
			`document.querySelector("peart-finding-create .peart-extra-fields textarea").name`,
			&firstExtraFieldName,
		),
		// The Create button lives in the drawer's real footer (task EDITOR-ADJUST-4), a sibling of
		// peart-finding-create, not a descendant of it. SubmitFinding (task HYGIENE-2) scopes to it.
		SubmitFinding(),
		// Fase 23's own rework: submitting resets the form immediately, no intermediate screen to
		// wait out -- the title input going back to empty is what proves the round trip completed.
		chromedp.Poll(`document.querySelector('#finding-title')?.value === ""`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (create with references): %v", err)
	}
	watcher.Assert(t)

	if firstExtraFieldName != "exploitation_steps" {
		t.Errorf("first extra field revealed by \"Extra fields\" = %q, want exploitation_steps (references_note is always visible now)", firstExtraFieldName)
	}

	all, err := app.Store.ListFindings(context.Background(), app.Demo.EngagementID, store.FindingFilter{}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	var findingID string
	for _, f := range all {
		if f.Title == findingTitle {
			findingID = f.ID
		}
	}
	if findingID == "" {
		t.Fatalf("no finding titled %q found among %d listed", findingTitle, len(all))
	}
	full, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if full.ReferencesNote != references {
		t.Errorf("ReferencesNote = %q, want %q", full.ReferencesNote, references)
	}

	var previewText string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-preview .peart-finding-preview-text", chromedp.ByQuery),
		chromedp.Text(".peart-finding-preview", &previewText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read report-style preview): %v", err)
	}
	if !strings.Contains(previewText, references) {
		t.Errorf("report-style preview = %q, want it to contain the references text %q", previewText, references)
	}
}
