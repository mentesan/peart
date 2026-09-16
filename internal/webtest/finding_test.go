package webtest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// acquireLockOverHTTP acquires findingID's edit lock as user, over plain net/http rather than a
// browser: a state-changing request needs the CSRF dance too (internal/httpapi/middleware.go), so
// this first does a safe GET to receive the peart_csrf cookie the server sets on any request, then
// echoes its value back as the X-CSRF-Token header the CSRF middleware requires on the POST -- the
// same double-submit exchange web/js/api.js performs for a real page.
func acquireLockOverHTTP(t *testing.T, app *App, user DemoUser, findingID string) {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New: %v", err)
	}
	base, err := url.Parse(app.BaseURL())
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	jar.SetCookies(base, []*http.Cookie{user.Cookie})
	client := &http.Client{Jar: jar}

	if _, err := client.Get(app.BaseURL() + "/api/v1/healthz"); err != nil {
		t.Fatalf("prime CSRF cookie: %v", err)
	}
	var csrfToken string
	for _, c := range jar.Cookies(base) {
		if c.Name == "peart_csrf" {
			csrfToken = c.Value
		}
	}
	if csrfToken == "" {
		t.Fatal("server did not set a peart_csrf cookie")
	}

	req, err := http.NewRequest(http.MethodPost, app.BaseURL()+"/api/v1/findings/"+findingID+"/lock", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("X-CSRF-Token", csrfToken)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("acquire lock as %s: %v", user.UserID, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("acquire lock as %s: status = %d", user.UserID, resp.StatusCode)
	}
}

// TestFindingEditorShowsReadOnlyDetail is task 8.7's own first requirement: opening a finding shows
// its published state, without the editor being reachable before "Editar" is clicked. Fase 22's own
// follow-up ("a tela de apresentação deve ser sempre esse novo formato") also requires the content
// fields themselves to render through the same report-style preview findings-list.js's own
// "Expandir" already used -- renderFindingContentSections's own .peart-finding-preview-text
// paragraphs, not finding-editor.js's old flat <dl class="peart-finding-content">, which this test
// never actually asserted against one way or the other before this fix.
func TestFindingEditorShowsReadOnlyDetail(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var headerText, publicationText, previewText string
	var oldDlCount int
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["critical"]),
		chromedp.WaitVisible(".peart-finding-header h2", chromedp.ByQuery),
		chromedp.Text(".peart-finding-header h2", &headerText, chromedp.ByQuery),
		chromedp.Text(".peart-finding-meta", &publicationText, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-finding-preview .peart-finding-preview-text", chromedp.ByQuery),
		chromedp.Text(".peart-finding-preview", &previewText, chromedp.ByQuery),
		// The seeded finding has none of PENTESTER_ONLY_FIELD_KEYS filled in, so the old flat <dl>
		// (still legitimately used elsewhere, for the pentester-only block) must not appear at all
		// here -- its presence would mean the read-only view fell back to the pre-fix rendering.
		chromedp.Evaluate(`document.querySelectorAll(".peart-finding-content").length`, &oldDlCount),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(headerText, "Achado de demonstração") {
		t.Errorf("header = %q, want it to contain the seeded title", headerText)
	}
	if !strings.Contains(publicationText, "Draft") {
		t.Errorf("meta = %q, want it to show the draft publication state (never published)", publicationText)
	}
	if !strings.Contains(publicationText, "Never published") {
		t.Errorf("meta = %q, want it to say the finding was never published", publicationText)
	}
	if !strings.Contains(previewText, "Resumo executivo de demonstração.") {
		t.Errorf("report-style preview = %q, want it to contain the seeded executive summary", previewText)
	}
	if oldDlCount != 0 {
		t.Errorf("old-style .peart-finding-content dl count = %d, want 0 (report-style preview only)", oldDlCount)
	}
	watcher.Assert(t)
}

// TestFindingEditorAcquireEditSaveTracksDirtyState is the plan's own acceptance line for the other
// two thirds: editing acquires the lock, the dirty indicator flips the moment a field changes and
// flips back only once the save round-trips, and the saved title is what a fresh load shows. It also
// covers the exact regression reported after Fase 22's own read-only rework landed: "Concluir
// edição" (.peart-finding-stop-editing) used to drop back to finding-editor.js's own old flat <dl>
// read-only view, a visibly older screen than the report-style preview "Expandir" already showed --
// afterStopEditing below must show that same report-style preview instead.
func TestFindingEditorAcquireEditSaveTracksDirtyState(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const newTitle = "Título editado pelo teste"
	var beforeEdit, afterEdit, afterSave, afterStopEditing string
	var oldDlCountAfterStopEditing int
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["high"]),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		chromedp.Text(".peart-finding-dirty-indicator", &beforeEdit, chromedp.ByQuery),
		// A real input event, not chromedp.Clear+SendKeys: Clear only sets the "value" DOM attribute
		// (dom.SetAttributeValue), which does not update the live property an already-rendered input
		// reads from and fires no input event either, so Lit's own @input binding would never see it.
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const input = document.querySelector('input[name="title"]');
			input.value = %q;
			input.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, newTitle), nil),
		chromedp.Text(".peart-finding-dirty-indicator", &afterEdit, chromedp.ByQuery),
		chromedp.Click(".peart-finding-save", chromedp.ByQuery),
		// Poll the dirty indicator's own text directly, not the save button's disabled state as a
		// timing proxy for it: both properties change in the same synchronous continuation once the
		// PATCH resolves, but only this is the actual condition the test cares about.
		chromedp.Evaluate(`(async () => {
			const el = document.querySelector(".peart-finding-dirty-indicator");
			const deadline = Date.now() + 5000;
			while (el.textContent !== "All saved" && Date.now() < deadline) {
				await new Promise((resolve) => setTimeout(resolve, 20));
			}
			return el.textContent;
		})()`, &afterSave, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.Click(".peart-finding-stop-editing", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-finding-preview .peart-finding-preview-text", chromedp.ByQuery),
		chromedp.Text(".peart-finding-preview", &afterStopEditing, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-finding-content").length`, &oldDlCountAfterStopEditing),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(afterStopEditing, "Resumo executivo de demonstração.") {
		t.Errorf("report-style preview after Finish editing = %q, want it to contain the seeded executive summary", afterStopEditing)
	}
	if oldDlCountAfterStopEditing != 0 {
		t.Errorf("old-style .peart-finding-content dl count after Finish editing = %d, want 0 (report-style preview only)", oldDlCountAfterStopEditing)
	}

	if beforeEdit != "All saved" {
		t.Errorf("dirty indicator right after acquiring the lock = %q, want %q", beforeEdit, "All saved")
	}
	if afterEdit != "Unsaved" {
		t.Errorf("dirty indicator after typing = %q, want %q", afterEdit, "Unsaved")
	}
	if afterSave != "All saved" {
		t.Errorf("dirty indicator after saving = %q, want %q", afterSave, "All saved")
	}

	updated, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, app.Demo.FindingID["high"])
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if updated.Title != newTitle {
		t.Errorf("persisted title = %q, want %q", updated.Title, newTitle)
	}
	watcher.Assert(t)
}

// TestFindingEditorRiskFieldSavesAndAppearsInPreview is task FIELD-RISK's own required webtest
// proof: filling the primary block's own Risk textarea, saving, and finishing editing must both
// persist the value (GetFinding, server side) and show it in the report-style preview
// (renderFindingContentSections, client side) the same way every other primary content field
// already does -- TestFindingEditorAcquireEditSaveTracksDirtyState's own title-field version of
// this round trip, but for the field this task adds.
func TestFindingEditorRiskFieldSavesAndAppearsInPreview(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const riskText = "Client data exposure and reputational damage if exploited."
	var afterStopEditing, afterSave string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["high"]),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`textarea[name="risk"]`, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const el = document.querySelector('textarea[name="risk"]');
			el.value = %q;
			el.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, riskText), nil),
		chromedp.Click(".peart-finding-save", chromedp.ByQuery),
		chromedp.Evaluate(`(async () => {
			const el = document.querySelector(".peart-finding-dirty-indicator");
			const deadline = Date.now() + 5000;
			while (el.textContent !== "All saved" && Date.now() < deadline) {
				await new Promise((resolve) => setTimeout(resolve, 20));
			}
			return el.textContent;
		})()`, &afterSave, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
		chromedp.Click(".peart-finding-stop-editing", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-finding-preview .peart-finding-preview-text", chromedp.ByQuery),
		chromedp.Text(".peart-finding-preview", &afterStopEditing, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if afterSave != "All saved" {
		t.Errorf("dirty indicator after saving = %q, want %q", afterSave, "All saved")
	}
	if !strings.Contains(afterStopEditing, riskText) {
		t.Errorf("report-style preview = %q, want it to contain the saved risk text", afterStopEditing)
	}

	updated, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, app.Demo.FindingID["high"])
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if updated.Risk != riskText {
		t.Errorf("persisted Risk = %q, want %q", updated.Risk, riskText)
	}
	watcher.Assert(t)
}

// TestFindingEditorStopEditingSavesUnsavedChangeFirst is the required proof for a real bug found
// while explaining these two buttons' own logic: "Concluir edição" used to call neither _save nor
// anything else that persisted the form, so a pentester who typed something and clicked it without
// ever clicking "Salvar" first lost that edit silently. This clicks "Concluir edição" directly, with
// no ".peart-finding-save" click anywhere in the test, and requires the edit to have reached the
// server anyway.
func TestFindingEditorStopEditingSavesUnsavedChangeFirst(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const newTitle = "Título editado sem clicar em Salvar"
	var afterStopEditingText string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const input = document.querySelector('input[name="title"]');
			input.value = %q;
			input.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, newTitle), nil),
		// No click on .peart-finding-save anywhere in this test: "Concluir edição" alone must persist
		// this on its own.
		chromedp.Click(".peart-finding-stop-editing", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Text(".peart-finding-header", &afterStopEditingText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.Contains(afterStopEditingText, newTitle) {
		t.Errorf("finding header after Concluir edição = %q, want it to contain %q", afterStopEditingText, newTitle)
	}

	updated, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if updated.Title != newTitle {
		t.Errorf("persisted title = %q, want %q -- Concluir edição must save an unsaved change, not discard it", updated.Title, newTitle)
	}
	watcher.Assert(t)
}

// TestFindingEditorExtraFieldsToggle is task EDITOR-ADJUST-6's own required proof, replacing Fase
// 22's own two-tier version (which this same seeded finding, all seven extra fields empty, used to
// exercise tier by tier): one toggle now, since a filled field never depends on it to render at all
// (TestFindingEditorExtraFieldsFilledFirstOverBrowser, below, is what proves the filled-first split
// itself). references_note renders always-visible alongside the three primary fields, not among the
// seven this toggle reveals -- see TestFindingEditorTechnicalDescriptionLayout for its own dedicated
// proof.
//
// Typing into exploitation_steps moves it into the filled group on the very next render -- the same
// mechanism TestFindingEditorExtraFieldsFilledFirstOverBrowser proves from a seeded finding, exercised
// here live -- so "collapsing" afterward does not drop it: it stays visible unconditionally, while
// the other six (still empty) leave the DOM, the "não devem ocupar espaço" requirement for exactly
// those. A field is only ever hidden, never dropped from the form's own state: exploitation_steps
// still carries what was typed once the toggle reopens the rest.
func TestFindingEditorExtraFieldsToggle(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const exploitationStepsText = "Passos digitados pelo teste"
	var alwaysVisibleCount, collapsedCount, extraCountWhenOpen, extraCountAfterCollapse int
	var exploitationStepsAfterReexpand string
	var otherSixPresentAfterCollapse bool
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["high"]),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`textarea[name="executive_summary"]`, chromedp.ByQuery),
		// references_note now renders always-visible alongside these three, not behind the toggle.
		// Scoped to .peart-finding-main, the editor's own column. peart-library-item-dialog is mounted
		// inside peart-finding-editor as a closed <dialog> that is always in the DOM, and its form
		// carries textareas with these very names -- so an unscoped query counted each field twice.
		// The same trap SubmitFinding's own doc comment records for that dialog's submit button, which
		// bit three tests in this package before anyone noticed it applies to fields too.
		chromedp.Evaluate(`document.querySelectorAll(
			'.peart-finding-main textarea[name="executive_summary"], ' +
			'.peart-finding-main textarea[name="technical_description"], ' +
			'.peart-finding-main textarea[name="recommendation"]'
		).length`, &alwaysVisibleCount),
		chromedp.Evaluate(`document.querySelectorAll(".peart-extra-fields textarea").length`, &collapsedCount),
		chromedp.Click(".peart-finding-toggle-extra-fields", chromedp.ByQuery),
		chromedp.WaitVisible(`textarea[name="exploitation_steps"]`, chromedp.ByQuery),
		// All seven at once now, not a first tier of two: exploitation_steps, reproduction_checklist,
		// defense_note, deepening_impact, chain_note, objection_draft, presentation_notes.
		chromedp.Evaluate(`document.querySelectorAll(".peart-extra-fields textarea").length`, &extraCountWhenOpen),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const textarea = document.querySelector('textarea[name="exploitation_steps"]');
			textarea.value = %q;
			textarea.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, exploitationStepsText), nil),
		chromedp.Click(".peart-finding-toggle-extra-fields", chromedp.ByQuery),
		chromedp.WaitNotPresent(`textarea[name="reproduction_checklist"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-extra-fields textarea").length`, &extraCountAfterCollapse),
		// Scoped for the same reason: the library dialog carries its own defense_note, so the unscoped
		// query answered "present" no matter what the editor's own extra fields were doing.
		chromedp.Evaluate(`document.querySelector('.peart-extra-fields textarea[name="defense_note"]') !== null`,
			&otherSixPresentAfterCollapse),
		chromedp.Click(".peart-finding-toggle-extra-fields", chromedp.ByQuery),
		chromedp.WaitVisible(`textarea[name="reproduction_checklist"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('textarea[name="exploitation_steps"]').value`, &exploitationStepsAfterReexpand),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if alwaysVisibleCount != 3 {
		t.Errorf("always-visible textareas found = %d, want 3", alwaysVisibleCount)
	}
	if collapsedCount != 0 {
		t.Error("an extra-field textarea is in the DOM before the toggle was ever clicked, want collapsed by default")
	}
	if extraCountWhenOpen != 7 {
		t.Errorf("extra-field textareas found after the toggle = %d, want 7", extraCountWhenOpen)
	}
	if extraCountAfterCollapse != 1 {
		t.Errorf("extra-field textareas after collapsing = %d, want exactly 1 (exploitation_steps, now filled)",
			extraCountAfterCollapse)
	}
	if otherSixPresentAfterCollapse {
		t.Error("a still-empty extra field is in the DOM after collapsing, want only the filled one left")
	}
	if exploitationStepsAfterReexpand != exploitationStepsText {
		t.Errorf("exploitation_steps value after collapse and re-expand = %q, want %q", exploitationStepsAfterReexpand, exploitationStepsText)
	}
	watcher.Assert(t)
}

// TestFindingEditorExtraFieldsFilledFirstOverBrowser is task EDITOR-ADJUST-6's own required proof for
// "os campos extra preenchidos se deslocam para cima, logo abaixo de Referências; os vazios ficam
// abaixo (ou recolhidos)": a finding seeded with content in deepening_impact and presentation_notes
// (both tier 2 under Fase 22's own likeliest-first ranking, and neither the first of the seven in
// CONTENT_FIELD_KEYS' own declared order) shows both, unconditionally, ahead of every field still
// empty -- proving the split is genuinely by content, not a relabelled tier boundary that happens to
// still put the same two fields first.
func TestFindingEditorExtraFieldsFilledFirstOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	engagement, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "EDITOR-ADJUST-6 filled-first",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	asset, err := app.Store.CreateAsset(context.Background(), engagement.ID, store.AssetInput{
		Name: "filled-first.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	finding, err := app.Store.CreateFinding(context.Background(), engagement.ID, store.FindingInput{
		AssetID: asset.ID, Title: "Filled-first extra fields", Severity: domain.SeverityHigh,
		DeepeningImpact:   "Já preenchido: aprofundamento",
		PresentationNotes: "Já preenchido: notas de apresentação",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var filledNamesBeforeToggle string
	var toggleVisibleBeforeClick bool
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+finding.ID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`textarea[name="deepening_impact"]`, chromedp.ByQuery),
		// The two filled fields, in DOM order, no click needed to see either.
		chromedp.Evaluate(
			`Array.from(document.querySelectorAll(".peart-extra-fields textarea")).map((t) => t.name).join(",")`,
			&filledNamesBeforeToggle,
		),
		chromedp.Evaluate(`document.querySelector(".peart-finding-toggle-extra-fields") !== null`, &toggleVisibleBeforeClick),
		chromedp.Click(".peart-finding-toggle-extra-fields", chromedp.ByQuery),
		chromedp.WaitVisible(`textarea[name="exploitation_steps"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if filledNamesBeforeToggle != "deepening_impact,presentation_notes" {
		t.Errorf("extra-field textareas before the toggle = %q, want exactly the two filled ones, in that order",
			filledNamesBeforeToggle)
	}
	if !toggleVisibleBeforeClick {
		t.Error("the extra-fields toggle is not present, want it -- five empty fields are still left to reveal")
	}
	watcher.Assert(t)
}

// TestFindingEditorTechnicalDescriptionLayout is the required proof for two things reported
// together: references_note now renders always-visible directly below Recommendation, in the right
// column (not behind either extra-fields tier, unlike finding-create.js and
// finding-content-preview.js, which still group it behind tier 1 -- CONTENT_FIELD_KEYS itself is
// unchanged, only finding-editor.js's own tier1Keys filters it out), and Technical description's own
// textarea is resizable like every other one in this form, which it previously was not (a plain CSS
// resize: none, needed at the time only to stop a manual drag from fighting its flex: 1 1 auto
// auto-fill sizing -- resize: vertical coexists with that sizing fine, a manual drag simply overrides
// the flex-computed height the same way it would outside a flex column). Technical description moved
// into the left column, alongside Title and Executive summary, in a later pass (reported directly:
// the edit screen has to mirror the New Finding screen's own column order) -- references_note's own
// sibling is Recommendation now, not Technical description.
func TestFindingEditorTechnicalDescriptionLayout(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var referencesVisible bool
	var techdescResize string
	var referencesFollowsRecommendation bool
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["high"]),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`textarea[name="technical_description"]`, chromedp.ByQuery),
		// No click on .peart-finding-toggle-extra-fields anywhere in this test: references_note must
		// already be there.
		chromedp.Evaluate(`document.querySelector('textarea[name="references_note"]') !== null`, &referencesVisible),
		chromedp.Evaluate(`getComputedStyle(document.querySelector('textarea[name="technical_description"]')).resize`, &techdescResize),
		// The DOM order this component actually renders in, not just "both present somewhere":
		// references_note's own field has to be recommendation's very next sibling. A field is a
		// <div class="peart-finding-field"> since task EDITOR-REDESIGN, not a <label>: the label row
		// carries the composition tabs beside the label, and a <label> wrapping its own tab strip
		// would hand every tab click to the control instead.
		chromedp.Evaluate(`document.querySelector('textarea[name="recommendation"]')
			.closest(".peart-finding-field").nextElementSibling
			?.querySelector('textarea[name="references_note"]') !== null`, &referencesFollowsRecommendation),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !referencesVisible {
		t.Error("references_note's textarea is not present without ever clicking Campos extra, want it always visible in the edit screen")
	}
	if techdescResize != "vertical" {
		t.Errorf("technical_description's own computed resize = %q, want %q", techdescResize, "vertical")
	}
	if !referencesFollowsRecommendation {
		t.Error("references_note does not immediately follow recommendation in the DOM, want it directly below")
	}
	watcher.Assert(t)
}

// TestFindingEditorRemediationDueDaysDefaultsAndIsEditable is task 16.7's own required proof: the
// edit form shows a days input, auto-defaulted by severity (the demo "critical" finding), that the
// pentester can change and save -- the "sempre personalizável" half of the design. It does not cover
// remediation_due_on becoming a real date, which internal/store's own release tests already prove at
// the layer that actually computes it.
func TestFindingEditorRemediationDueDaysDefaultsAndIsEditable(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["critical"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var defaultValue string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="remediation_due_days"]`, chromedp.ByQuery),
		chromedp.Value(`input[name="remediation_due_days"]`, &defaultValue, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open editor): %v", err)
	}
	wantDefault := fmt.Sprintf("%d", domain.SeverityCritical.DefaultRemediationDueDays())
	if defaultValue != wantDefault {
		t.Errorf("remediation_due_days default = %q, want %q (domain.SeverityCritical's own default)", defaultValue, wantDefault)
	}

	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`(() => {
			const input = document.querySelector('input[name="remediation_due_days"]');
			input.value = "3";
			input.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, nil),
		chromedp.Click(".peart-finding-save", chromedp.ByQuery),
		chromedp.Evaluate(`(async () => {
			const el = document.querySelector(".peart-finding-dirty-indicator");
			const deadline = Date.now() + 5000;
			while (el.textContent !== "All saved" && Date.now() < deadline) {
				await new Promise((resolve) => setTimeout(resolve, 20));
			}
			return el.textContent;
		})()`, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }),
	); err != nil {
		t.Fatalf("chromedp.Run (edit and save): %v", err)
	}

	updated, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if updated.RemediationDueDays == nil || *updated.RemediationDueDays != 3 {
		t.Errorf("persisted RemediationDueDays = %v, want a pointer to 3", updated.RemediationDueDays)
	}
	watcher.Assert(t)
}

// TestFindingEditorSeverityChangeOverwritesRemediationDueDays is Fase 21's own required proof: "ao
// trocar a severidade o default deve sobrepor esse campo" -- changing Severity must overwrite
// remediation_due_days with the new severity's own default (DEFAULT_REMEDIATION_DUE_DAYS,
// finding-editor.js), even over a value the pentester had already typed themselves, since a window
// left over from the old severity is misleading, not a preference worth preserving across the
// change.
func TestFindingEditorSeverityChangeOverwritesRemediationDueDays(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["critical"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var valueAfterSeverityChange string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="remediation_due_days"]`, chromedp.ByQuery),
		// A custom value first, standing in for whatever the pentester had already typed -- it must
		// not survive the severity change below.
		chromedp.Evaluate(`(() => {
			const input = document.querySelector('input[name="remediation_due_days"]');
			input.value = "3";
			input.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, nil),
		// The pill control since task EDITOR-RAIL-UNIFY; the hidden input under it still carries the
		// value, and _setField still rewrites the window on every severity change, which is the
		// behaviour this test is about.
		PickSeverity("peart-finding-editor", "info"),
		chromedp.Value(`input[name="remediation_due_days"]`, &valueAfterSeverityChange, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	wantDefault := fmt.Sprintf("%d", domain.SeverityInfo.DefaultRemediationDueDays())
	if valueAfterSeverityChange != wantDefault {
		t.Errorf("remediation_due_days after switching to info severity = %q, want %q (info's own default, overwriting the custom 3)", valueAfterSeverityChange, wantDefault)
	}
	watcher.Assert(t)
}

// TestFindingEditorShowsHolderWhenLockedByAnotherUser is docs/ux-flows.md section 5's own
// requirement: "a tela mostra quem e desde quando." The pentester demo user acquires the lock over
// plain HTTP first (faster and just as real as a second browser tab, since the session cookie
// authenticates identically either way); the admin then hits "Editar" in a real browser and must see
// the pentester's display name.
func TestFindingEditorShowsHolderWhenLockedByAnotherUser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	acquireLockOverHTTP(t, app, app.Demo.Pentester, app.Demo.FindingID["medium"])

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var conflictText string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["medium"]),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-finding-lock-conflict", chromedp.ByQuery),
		chromedp.Text(".peart-finding-lock-conflict", &conflictText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(conflictText, "Pentester de demonstração") {
		t.Errorf("conflict text = %q, want it to name the holder (Pentester de demonstração)", conflictText)
	}
	watcher.Assert(t)
}

// TestFindingEditorLockedNoticeDistinguishesOwnLockFromAnothers is the required proof for a real
// bug found and reported directly: the meta strip's own "locked" badge (.peart-finding-locked-
// notice, fed straight off f.locked_by -- distinct from .peart-finding-lock-conflict above, which
// only ever appears when acquiring the lock failed) used to read "Being edited by another user" the
// moment ANY lock existed, including the pentester's own -- saving mid-edit refetches the finding,
// which is what first surfaced it, since f.locked_by only ever gets populated at that point.
// f.locked_by carries the plain holder user id either way; the fix compares it against the caller's
// own session (GET /auth/session) to tell the two cases apart.
func TestFindingEditorLockedNoticeDistinguishesOwnLockFromAnothers(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	// Someone else's lock: the badge must still say so -- this is the case the bug never got wrong,
	// kept here as the control half of the same proof.
	acquireLockOverHTTP(t, app, app.Demo.Pentester, app.Demo.FindingID["medium"])

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var noticeForOtherUser string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["medium"]),
		chromedp.WaitVisible(".peart-finding-locked-notice", chromedp.ByQuery),
		chromedp.Text(".peart-finding-locked-notice", &noticeForOtherUser, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (someone else's lock): %v", err)
	}
	if !strings.Contains(noticeForOtherUser, "another user") {
		t.Errorf("notice for the pentester's own lock, read by the admin = %q, want it to say \"another user\"", noticeForOtherUser)
	}

	// The admin's own lock, on a different finding: saving mid-edit is what refetches the finding
	// with f.locked_by populated for the first time (_save's own this._finding = await
	// api.updateFinding(...)) -- the exact moment the bug appeared.
	var noticeForOwnLock string
	if err := chromedp.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["low"]),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-finding-save", chromedp.ByQuery),
		chromedp.Click(".peart-finding-save", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-finding-locked-notice", chromedp.ByQuery),
		chromedp.Text(".peart-finding-locked-notice", &noticeForOwnLock, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (admin's own lock): %v", err)
	}
	if strings.Contains(noticeForOwnLock, "another user") {
		t.Errorf("notice for the admin's own lock = %q, want it to say the lock is the admin's own, not another user's", noticeForOwnLock)
	}
	watcher.Assert(t)
}

// findingEditorRenewProbeExpr calls the editor's own renewal method directly instead of waiting on
// its real interval (LOCK_RENEWAL_INTERVAL_MS is five minutes, far too slow for a test): it exercises
// the exact code path the timer would fire, and reports whether editing survived it -- a failed
// renewal drops out of edit mode and sets an error, which this checks did not happen.
const findingEditorRenewProbeExpr = `(async () => {
  const el = document.querySelector("peart-finding-editor");
  await el._renew();
  return { stillEditing: el._editing, saveError: el._saveError };
})()`

// TestFindingEditorRenewalKeepsEditingAlive is the plan's own "renovação da trava" line: calling the
// same renewal the periodic timer would call must keep the session in edit mode, not drop it.
func TestFindingEditorRenewalKeepsEditingAlive(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	type renewResult struct {
		StillEditing bool   `json:"stillEditing"`
		SaveError    string `json:"saveError"`
	}
	var got renewResult
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["low"]),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(findingEditorRenewProbeExpr, &got, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !got.StillEditing {
		t.Error("editor left edit mode after a renewal that should have succeeded")
	}
	if got.SaveError != "" {
		t.Errorf("saveError after renewal = %q, want empty", got.SaveError)
	}
	watcher.Assert(t)
}

// TestFindingEditorMissingIdShowsError mirrors findings.html's own missing-engagement error state:
// no id in the query string must show a clear message, not a blank page.
func TestFindingEditorMissingIdShowsError(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var errorText string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html"),
		chromedp.WaitVisible(".peart-list-state--error", chromedp.ByQuery),
		chromedp.Text(".peart-list-state--error", &errorText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(errorText, "No finding selected") {
		t.Errorf("error text = %q, want it to mention the missing finding", errorText)
	}
	watcher.Assert(t)
}

// TestDeleteFindingOverBrowser is task 15.2's own browser-level proof: DELETE /findings/{id}
// (task 14.9) existed, tested, only reachable from the interface via the "cancel and delete
// everything" draft path -- nothing let a pentester delete an already-saved, still-unpublished
// finding. Deletes one of the seeded draft findings (never published, the case the delete button
// is offered for) and confirms it is gone both from the page and the store.
func TestDeleteFindingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["info"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var locationAfterDelete string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-delete", chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Click(".peart-finding-delete", chromedp.ByQuery),
		chromedp.WaitVisible("peart-findings-list", chromedp.ByQuery),
		chromedp.Location(&locationAfterDelete),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.Contains(locationAfterDelete, "/findings.html?engagement="+app.Demo.EngagementID) {
		t.Errorf("location after delete = %q, want the engagement's own findings list", locationAfterDelete)
	}

	if _, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID); err == nil {
		t.Error("GetFinding: want an error (finding deleted), got nil")
	}
	watcher.Assert(t)
}

// TestFindingEditorShowsOneTitleWhileEditing is task EDITOR-RAIL-UNIFY's own proof for the
// duplication the side-by-side caught: while editing, the finding's name was on screen twice -- once
// as a heading and again in the field that holds it. The editable field is the title now, with the
// display_id as a chip beside it, exactly as the mockup draws it.
//
// The read-only view keeps its heading and is deliberately not covered here: there is no editable
// field on that screen, so the heading is the only title it has.
func TestFindingEditorShowsOneTitleWhileEditingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var headings int
	var chipText, titleValue string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`peart-finding-editor input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll("peart-finding-editor .peart-finding-header h2").length`, &headings),
		chromedp.Text("peart-finding-editor .peart-finding-id-chip", &chipText, chromedp.ByQuery),
		chromedp.Value(`peart-finding-editor input[name="title"]`, &titleValue, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if headings != 0 {
		t.Errorf("%d headings in the editor's own header while editing, want none: the field below is the title",
			headings)
	}
	finding, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if strings.TrimSpace(chipText) != finding.DisplayID {
		t.Errorf("id chip = %q, want the finding's own display_id %q", chipText, finding.DisplayID)
	}
	if titleValue != finding.Title {
		t.Errorf("title field = %q, want %q", titleValue, finding.Title)
	}
}

// TestFindingCreateHasTheSameStickyFooterOverBrowser is task EDITOR-ADJUST-3's own footer point,
// carried forward by task EDITOR-ADJUST-4 and then task FINDINGS-REDESIGN: the editor's actions
// used to be sticky and the creation form's were not, so "Create finding" scrolled away with the
// form. EDITOR-ADJUST-4 replaced that sticky-inside-the-scrolling-body trick with a real footer --
// a flex sibling of the scrolling body, outside its scrollport entirely -- which is a stronger
// version of the same guarantee: nothing can scroll the button out of view because it is not part
// of what scrolls. That footer lived in the modal drawer's own .peart-drawer-foot until
// FINDINGS-REDESIGN docked peart-finding-create directly in findings.html's own detail pane, whose
// equivalent structure is .peart-findings-detail-body (scrolls) and .peart-findings-detail-actions
// (does not). This proves that for the creation screen specifically (finding_drawer_test.go and
// editor_adjust4_test.go already prove it for the editor's own two modes, still behind the drawer
// on finding.html and Cockpit).
func TestFindingCreateHasTheSameStickyFooterOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var submitInFoot, submitInBody bool
	var submitLabel string
	var footerTop, viewportHeight float64
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 950),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(".peart-findings-detail-actions button[type=\"submit\"]", chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector(".peart-findings-detail-actions button[type='submit']")`, &submitInFoot),
		chromedp.Evaluate(
			`!!document.querySelector("peart-finding-create .peart-findings-detail-body button[type='submit']")`,
			&submitInBody),
		chromedp.Text(`.peart-findings-detail-actions button[type="submit"]`, &submitLabel, chromedp.ByQuery),
		// Scroll the body all the way down, then read the footer's own position: a footer that were
		// still inside the scrollport would scroll along and move off past the viewport bottom.
		chromedp.Evaluate(`(() => {
			const body = document.querySelector(".peart-findings-detail-body");
			body.scrollTop = body.scrollHeight;
		})()`, nil),
		chromedp.Evaluate(
			`document.querySelector(".peart-findings-detail-actions").getBoundingClientRect().top`, &footerTop),
		chromedp.Evaluate(`window.innerHeight`, &viewportHeight),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !submitInFoot {
		t.Error("the creation form's submit button is not in .peart-findings-detail-actions")
	}
	if submitInBody {
		t.Error("the creation form's submit button is still inside .peart-findings-detail-body, want it out of the" +
			" scrollport")
	}
	if strings.TrimSpace(submitLabel) == "" {
		t.Error("the creation footer carries no submit button")
	}
	if footerTop <= 0 || footerTop >= viewportHeight {
		t.Errorf("footer top = %v after scrolling the body to its end, want it still within the viewport (0, %v)",
			footerTop, viewportHeight)
	}
}
