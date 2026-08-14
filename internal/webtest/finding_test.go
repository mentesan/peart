package webtest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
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
// its published state, without the editor being reachable before "Editar" is clicked.
func TestFindingEditorShowsReadOnlyDetail(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var headerText, publicationText string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["critical"]),
		chromedp.WaitVisible(".peart-finding-header h2", chromedp.ByQuery),
		chromedp.Text(".peart-finding-header h2", &headerText, chromedp.ByQuery),
		chromedp.Text(".peart-finding-meta", &publicationText, chromedp.ByQuery),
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
	watcher.Assert(t)
}

// TestFindingEditorAcquireEditSaveTracksDirtyState is the plan's own acceptance line for the other
// two thirds: editing acquires the lock, the dirty indicator flips the moment a field changes and
// flips back only once the save round-trips, and the saved title is what a fresh load shows.
func TestFindingEditorAcquireEditSaveTracksDirtyState(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const newTitle = "Título editado pelo teste"
	var beforeEdit, afterEdit, afterSave string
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
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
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

// TestFindingEditorExtraFieldsToggleExpandsAllSevenTogether is Fase 21's own required proof,
// replacing task 16.5's per-field version now that a single "Campos extra" button opens or closes
// all seven at once (finding-editor.js's own _renderExtraFieldsToggle doc comment) instead of one
// button per field: the three always-visible content fields render open textareas immediately, the
// other seven start collapsed (no textarea in the DOM at all, only the one toggle button), clicking
// it opens all seven together, and typing into one then collapsing and re-expanding the group does
// not lose the typed value -- a field is only ever hidden from the DOM, never dropped from the
// form's own state.
func TestFindingEditorExtraFieldsToggleExpandsAllSevenTogether(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const noteText = "Nota de defesa digitada pelo teste"
	var alwaysVisibleCount, collapsedTextareaCount, extraFieldsCountWhenOpen int
	var textAfterCollapseAndReexpand string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["high"]),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible(`textarea[name="executive_summary"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(
			'textarea[name="executive_summary"], textarea[name="technical_description"], textarea[name="recommendation"]'
		).length`, &alwaysVisibleCount),
		chromedp.Evaluate(`document.querySelector('textarea[name="defense_note"]') ? 1 : 0`, &collapsedTextareaCount),
		chromedp.Click(".peart-finding-toggle-extra-fields", chromedp.ByQuery),
		chromedp.WaitVisible(`textarea[name="defense_note"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(
			'textarea[name="defense_note"], textarea[name="deepening_impact"], textarea[name="chain_note"], textarea[name="exploitation_steps"], textarea[name="reproduction_checklist"], textarea[name="objection_draft"], textarea[name="presentation_notes"]'
		).length`, &extraFieldsCountWhenOpen),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const textarea = document.querySelector('textarea[name="defense_note"]');
			textarea.value = %q;
			textarea.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, noteText), nil),
		// Collapse the whole group again (same button, now aria-expanded=false) and confirm every one
		// of the seven leaves the DOM entirely -- this is the "não devem ocupar espaço" requirement,
		// not just visually hidden.
		chromedp.Click(".peart-finding-toggle-extra-fields", chromedp.ByQuery),
		chromedp.WaitNotPresent(`textarea[name="defense_note"]`, chromedp.ByQuery),
		// Expand it a third time: the typed value must still be there, proving _form kept it.
		chromedp.Click(".peart-finding-toggle-extra-fields", chromedp.ByQuery),
		chromedp.WaitVisible(`textarea[name="defense_note"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('textarea[name="defense_note"]').value`, &textAfterCollapseAndReexpand),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if alwaysVisibleCount != 3 {
		t.Errorf("always-visible textareas found = %d, want 3", alwaysVisibleCount)
	}
	if collapsedTextareaCount != 0 {
		t.Error("defense_note's textarea is in the DOM before the extra-fields toggle was ever clicked, want collapsed by default")
	}
	if extraFieldsCountWhenOpen != 7 {
		t.Errorf("extra textareas found after the toggle = %d, want all 7 to open together", extraFieldsCountWhenOpen)
	}
	if textAfterCollapseAndReexpand != noteText {
		t.Errorf("defense_note value after collapse and re-expand = %q, want %q", textAfterCollapseAndReexpand, noteText)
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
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
		chromedp.SetValue(`select[name="severity"]`, "info", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('select[name="severity"]').dispatchEvent(new Event("change", { bubbles: true }))`, nil),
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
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
