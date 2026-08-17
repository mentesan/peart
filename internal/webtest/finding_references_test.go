package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/store"
)

// TestReferencesFieldPersistsAndShowsInReportStylePreviewOverBrowser is Fase 23's own required
// proof for "Faltou também o Campo 'Referências'... antes dos passos de exploração": the field
// lives in the extra-fields area (not always-visible), positioned as the first field "Extra fields"
// reveals -- ahead of Exploitation steps, per CONTENT_FIELD_KEYS' own ordering
// (web/js/components/finding-fields.js) -- persists through creation, and shows in the report-style
// preview both findings-list.js's own "Expandir" and finding.html's read-only view already use
// (renderFindingContentSections, finding-content-preview.js).
func TestReferencesFieldPersistsAndShowsInReportStylePreviewOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const findingTitle = "Achado com referências"
	const references = "https://owasp.org/www-community/attacks/SQL_Injection"

	var firstExtraFieldName string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(`#finding-title`, chromedp.ByQuery),
		setInputValue(`#finding-title`, findingTitle),
		chromedp.Click(`peart-finding-create .peart-finding-toggle-extra-fields`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-finding-create .peart-extra-fields-tier1 textarea`, chromedp.ByQuery),
		chromedp.Evaluate(
			`document.querySelector("peart-finding-create .peart-extra-fields-tier1 textarea").name`,
			&firstExtraFieldName,
		),
		setInputValue(`peart-finding-create textarea[name="references_note"]`, references),
		chromedp.Click(`peart-finding-create form button[type="submit"]`, chromedp.ByQuery),
		// Fase 23's own rework: submitting resets the form immediately, no intermediate screen to
		// wait out -- the title input going back to empty is what proves the round trip completed.
		chromedp.Poll(`document.querySelector('#finding-title')?.value === ""`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (create with references): %v", err)
	}
	watcher.Assert(t)

	if firstExtraFieldName != "references_note" {
		t.Errorf("first extra field revealed by \"Extra fields\" = %q, want references_note (ahead of exploitation_steps)", firstExtraFieldName)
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
	if err := chromedp.Run(ctx,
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
