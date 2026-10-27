// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
)

// unsavedGuardExpr reads what the beforeunload listener would act on. The prompt itself is
// deliberately left out of this suite: chromedp's own runner suppresses the dialog, so a test
// clicking through it would be asserting the runner's behaviour rather than the product's. What is
// provable, and what actually decides whether the question gets asked, is the registry's answer.
const unsavedGuardExpr = `(async () => {
	const guard = await import("/js/unsaved-guard.js");
	return guard.hasUnsavedWork();
})()`

// TestDrawerCloseSavesTypedTextIntoTheDraft is the loss this task is about: the draft finding already
// exists on the server the moment a title is blurred or a screenshot pasted, so closing the drawer
// has somewhere to put the text -- and used to drop it anyway, because only the annotator was asked
// to save on the way out.
func TestDrawerCloseSavesTypedTextIntoTheDraft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	const title = "Título que não pode sumir"
	const summary = "Resumo executivo digitado e nunca submetido."
	if err := browserrun.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+
			"&asset="+app.Demo.AssetID+"&step="+f.stepID+"&technique="+f.techniqueIDs[0]),
		chromedp.WaitVisible(".peart-cockpit-finding-open", chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-finding-open"),
		chromedp.WaitVisible(`peart-finding-create input[name="title"]`, chromedp.ByQuery),
		// The technique's own defaults arrive asynchronously and would overwrite a title typed before
		// they land.
		chromedp.Poll(`(document.querySelector('peart-finding-create input[name="title"]')?.value ?? "") !== ""`,
			nil),
		chromedp.Evaluate(`(() => {
			const input = document.querySelector('peart-finding-create input[name="title"]');
			input.value = "";
			input.dispatchEvent(new Event("input", { bubbles: true }));
			return true;
		})()`, nil),
		chromedp.SendKeys(`peart-finding-create input[name="title"]`, title, chromedp.ByQuery),
		// Blurring the title is what creates the draft; the summary is then typed after it exists,
		// which is exactly the text that used to be lost.
		chromedp.Evaluate(`document.querySelector('peart-finding-create input[name="title"]').blur()`, nil),
		// Typed immediately, without waiting for the draft creation the blur just started: text
		// written while that request is in flight was not in it, and is the text most easily lost --
		// a draft that recorded the element's state on the way back would count it as already saved.
		chromedp.SendKeys(`peart-finding-create textarea[name="executive_summary"]`, summary, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-drawer-foot .peart-finding-cancel-draft`, chromedp.ByQuery),
		// Closed the way a pentester closes it, not submitted.
		ClickWhenStill(".peart-drawer--finding .peart-drawer-close"),
		chromedp.WaitNotPresent(`dialog.peart-drawer--finding[open]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (type, then close the drawer): %v", err)
	}

	// Read from the server, which is the only thing that settles whether the text survived. Polled on
	// the value, not on the draft existing: the draft was created the moment the title lost focus and
	// already carries this title with an empty summary, so waiting for it to appear would read the
	// state from before the close even wrote anything.
	deadline := time.Now().Add(waitHelperLimit)
	var draft *store.Finding
	for {
		for _, finding := range storedFindings(t, app, app.Demo.EngagementID) {
			if finding.Title == title {
				found := finding
				draft = &found
			}
		}
		if (draft != nil && draft.ExecutiveSummary == summary) || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if draft == nil {
		t.Fatalf("no finding titled %q was written at all", title)
	}
	if draft.ExecutiveSummary != summary {
		t.Errorf("the draft's executive summary is %q, want the typed %q: closing the drawer has to write "+
			"what was typed into the draft that already exists", draft.ExecutiveSummary, summary)
	}
	if draft.PublishedRevisionID != nil {
		t.Error("closing the drawer published the finding; it only had to save the text")
	}
	watcher.Assert(t)
}

// TestDrawerCloseSavesTheEditorsPendingEdit is the same guarantee on the other panel: switching
// findings in the list already saved a pending edit, and closing the drawer did not.
func TestDrawerCloseSavesTheEditorsPendingEdit(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	const edited = "Título editado e não salvo à mão"
	var findingID string
	if err := browserrun.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+
			"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-cockpit-head-finding", chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-head-finding"),
		chromedp.WaitVisible(`dialog.peart-drawer--finding[open] .peart-finding-edit`, chromedp.ByQuery),
		chromedp.AttributeValue(`dialog.peart-drawer--finding[open] peart-finding-editor`, "finding-id",
			&findingID, nil),
		ClickWhenStill(`dialog.peart-drawer--finding[open] .peart-finding-edit`),
		chromedp.WaitVisible(`.peart-finding-field-title input`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const input = document.querySelector(".peart-finding-field-title input");
			input.value = "";
			input.dispatchEvent(new Event("input", { bubbles: true }));
			return true;
		})()`, nil),
		chromedp.SendKeys(`.peart-finding-field-title input`, edited, chromedp.ByQuery),
		ClickWhenStill(".peart-drawer--finding .peart-drawer-close"),
		chromedp.WaitNotPresent(`dialog.peart-drawer--finding[open]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (edit, then close the drawer): %v", err)
	}
	if findingID == "" {
		t.Fatal("no finding id on the editor: this test never opened one")
	}

	deadline := time.Now().Add(waitHelperLimit)
	for {
		finding, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
		if err != nil {
			t.Fatalf("GetFinding: %v", err)
		}
		if finding.Title == edited {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the finding's title is still %q after the drawer closed on a pending edit, want %q",
				finding.Title, edited)
		}
		time.Sleep(50 * time.Millisecond)
	}
	watcher.Assert(t)
}

// TestDrawerStaysOpenWhenTheSaveOnCloseFails is the rule the annotator's own close already had,
// extended to the text: a write that fails must not take the work with it. The drawer comes back, the
// error is on screen, and what was typed is still in the field.
func TestDrawerStaysOpenWhenTheSaveOnCloseFails(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	const title = "Rascunho cujo save vai falhar"
	const summary = "Texto que tem de continuar na tela."
	var state struct {
		DrawerOpen bool   `json:"drawerOpen"`
		Summary    string `json:"summary"`
		Error      string `json:"error"`
	}
	if err := browserrun.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+
			"&asset="+app.Demo.AssetID+"&step="+f.stepID+"&technique="+f.techniqueIDs[0]),
		chromedp.WaitVisible(".peart-cockpit-finding-open", chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-finding-open"),
		chromedp.WaitVisible(`peart-finding-create input[name="title"]`, chromedp.ByQuery),
		chromedp.Poll(`(document.querySelector('peart-finding-create input[name="title"]')?.value ?? "") !== ""`,
			nil),
		chromedp.Evaluate(`(() => {
			const input = document.querySelector('peart-finding-create input[name="title"]');
			input.value = "";
			input.dispatchEvent(new Event("input", { bubbles: true }));
			return true;
		})()`, nil),
		chromedp.SendKeys(`peart-finding-create input[name="title"]`, title, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('peart-finding-create input[name="title"]').blur()`, nil),
		chromedp.WaitVisible(`.peart-drawer-foot .peart-finding-cancel-draft`, chromedp.ByQuery),
		chromedp.SendKeys(`peart-finding-create textarea[name="executive_summary"]`, summary, chromedp.ByQuery),
		// The draft is deleted out from under the open form, so the PATCH on close is refused by the
		// server for its own reason rather than one staged inside the client -- every property a test
		// could corrupt on the element is re-set from the host on the next render.
		chromedp.ActionFunc(func(context.Context) error {
			for _, finding := range storedFindings(t, app, app.Demo.EngagementID) {
				if finding.Title == title {
					return app.Store.DeleteFinding(context.Background(), app.Demo.EngagementID, finding.ID,
						t.TempDir())
				}
			}
			t.Fatalf("no draft titled %q to delete: the test never reached the state it is about", title)
			return nil
		}),
		ClickWhenStill(".peart-drawer--finding .peart-drawer-close"),
		WaitFor("the refused save to put its error on the form", `(() => {
			const error = document.querySelector("peart-finding-create .peart-setup-error");
			return {
				done: !!error && error.textContent.trim() !== "",
				seen: {
					error: error ? error.textContent.trim() : null,
					drawerOpen: !!document.querySelector("dialog.peart-drawer--finding[open]"),
				},
			};
		})()`),
		chromedp.Evaluate(`(() => {
			const error = document.querySelector("peart-finding-create .peart-setup-error");
			return {
				drawerOpen: !!document.querySelector("dialog.peart-drawer--finding[open]"),
				summary: document.querySelector('peart-finding-create textarea[name="executive_summary"]')?.value
					?? "",
				error: error ? error.textContent.trim() : "",
			};
		})()`, &state),
	); err != nil {
		t.Fatalf("chromedp.Run (close over a save that fails): %v", err)
	}

	if !state.DrawerOpen {
		t.Error("the drawer closed even though saving the typed text failed: the work is gone with it")
	}
	if state.Summary != summary {
		t.Errorf("the summary field reads %q after a failed save on close, want the typed %q kept",
			state.Summary, summary)
	}
	if state.Error == "" {
		t.Error("a failed save on close showed no error at all")
	}
}

// TestUnsavedGuardAnswersForWhatIsOnScreen covers the page-exit half. The browser's own prompt is not
// driven here -- chromedp suppresses it, so a test clicking through would be asserting the runner --
// but what decides whether it appears is the registry, and that is read directly.
func TestUnsavedGuardAnswersForWhatIsOnScreen(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var onArrival, whileTyping, afterSaving, afterLeaving bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["high"]),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-finding-field-title input", chromedp.ByQuery),
		// Nothing typed yet: an editor merely open is not unsaved work.
		chromedp.Evaluate(unsavedGuardExpr, &onArrival, awaitPromise),
		chromedp.SendKeys(".peart-finding-field-title input", " editado", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector("peart-finding-editor")?.isDirty === true`, nil),
		chromedp.Evaluate(unsavedGuardExpr, &whileTyping, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (open the editor and type): %v", err)
	}
	if onArrival {
		t.Error("the guard reports unsaved work on an editor where nothing has been typed")
	}
	if !whileTyping {
		t.Error("the guard reports nothing unsaved while an edit is pending: leaving would take it away " +
			"without a question")
	}

	if err := browserrun.Run(ctx,
		ClickWhenStill(".peart-finding-save"),
		chromedp.Poll(`document.querySelector("peart-finding-editor")?.isDirty === false`, nil),
		// The provider reads the same state saveIfDirty does, so a successful save settles this with
		// nothing to reset: that is the claim, and this is what holds it.
		chromedp.Evaluate(unsavedGuardExpr, &afterSaving, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (save the edit): %v", err)
	}
	_ = afterLeaving
	if afterSaving {
		t.Error("the guard still reports unsaved work right after a successful save")
	}
	watcher.Assert(t)
}

// TestUnsavedGuardForgetsAPanelThatLeftTheScreen is the unregistering half, and it has to be a
// teardown inside one page: a full navigation throws the whole JS context away, registry included, so
// crossing pages would pass whether or not anything ever unregisters.
//
// The creation form is torn down here with work still in it -- a title typed and no draft created
// yet, so nothing saves it on the way out -- and that is exactly the case a leftover provider gets
// wrong: it keeps answering about an element nobody can see, and the browser then asks about work
// that no longer exists anywhere.
func TestUnsavedGuardForgetsAPanelThatLeftTheScreen(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID, assetID := newCreateFixture(t, app)
	if _, err := app.Store.CreateFinding(context.Background(), engagementID, store.FindingInput{
		AssetID: assetID, Title: "Achado já existente", Severity: "medium",
	}, &app.Demo.Admin.UserID); err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var whileTyping, afterTeardown, createGone bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagementID),
		chromedp.WaitVisible(".peart-findings-new", chromedp.ByQuery),
		OpenFindingCreate(),
		chromedp.WaitVisible(`peart-finding-create input[name="title"]`, chromedp.ByQuery),
		// Typed, never blurred: no draft exists, so nothing writes this anywhere on the way out.
		chromedp.SendKeys(`peart-finding-create input[name="title"]`, "Some typed title", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector("peart-finding-create")?.isDirty === true`, nil),
		chromedp.Evaluate(unsavedGuardExpr, &whileTyping, awaitPromise),
		// Selecting a finding replaces the creation pane with the editor, on the same page: the
		// creation element is disconnected, and its provider has to go with it.
		ClickWhenStill(".peart-findings-row"),
		chromedp.Poll(`!document.querySelector("peart-finding-create")`, nil),
		chromedp.Evaluate(`!document.querySelector("peart-finding-create")`, &createGone),
		chromedp.Evaluate(unsavedGuardExpr, &afterTeardown, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (type, then replace the creation pane): %v", err)
	}

	if !whileTyping {
		t.Fatal("the guard saw nothing unsaved with a title typed into the creation form: this test never " +
			"reached the state it is about")
	}
	if !createGone {
		t.Fatal("the creation pane is still mounted: nothing was torn down")
	}
	if afterTeardown {
		t.Error("the guard still reports unsaved work after the creation pane was replaced: its provider " +
			"outlived the element, and the browser would ask about work that is gone")
	}
	watcher.Assert(t)
}

// TestUnsavedGuardAnswersForTheCreationForm is the same registry, driven by the other panel: text
// typed into a creation that has not been submitted is unsaved work too, before any draft exists.
func TestUnsavedGuardAnswersForTheCreationForm(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID, _ := newCreateFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var onArrival, whileTyping, afterSubmit bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagementID),
		chromedp.WaitVisible(".peart-findings-new", chromedp.ByQuery),
		OpenFindingCreate(),
		chromedp.WaitVisible(`peart-finding-create input[name="title"]`, chromedp.ByQuery),
		chromedp.Evaluate(unsavedGuardExpr, &onArrival, awaitPromise),
		chromedp.SendKeys(`peart-finding-create input[name="title"]`, "Algo digitado", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector("peart-finding-create")?.isDirty === true`, nil),
		chromedp.Evaluate(unsavedGuardExpr, &whileTyping, awaitPromise),
		PickSeverity("peart-finding-create", "medium"),
		SubmitFinding(),
		chromedp.Poll(`document.querySelector('peart-finding-create input[name="title"]')?.value === ""`, nil),
		chromedp.Evaluate(unsavedGuardExpr, &afterSubmit, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (type into the creation form): %v", err)
	}

	if onArrival {
		t.Error("the guard reports unsaved work on an empty creation form")
	}
	if !whileTyping {
		t.Error("the guard reports nothing unsaved with a title typed and never submitted: before the draft " +
			"exists, leaving takes all of it")
	}
	if afterSubmit {
		t.Error("the guard still reports unsaved work after the form was submitted and reset")
	}
	watcher.Assert(t)
}

// TestDrawerStaysOpenWhenTheEditorSaveOnCloseFails is the same rule through the editor. It was once a
// second contract: finding-editor's saveIfDirty resolved false where the other two threw, and a close
// that only caught throws would sail past a failed editor save and take the edit with it. Since task
// HYGIENE-2 all three reject on failure, so the one catch in finding-drawer.js's _onClose covers the
// editor as well -- and this is what says so, through the panel nobody was watching.
func TestDrawerStaysOpenWhenTheEditorSaveOnCloseFails(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	const edited = "Edição que não pode ser perdida"
	var findingID string
	var state struct {
		DrawerOpen bool   `json:"drawerOpen"`
		Title      string `json:"title"`
		Error      string `json:"error"`
	}
	if err := browserrun.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+
			"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-cockpit-head-finding", chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-head-finding"),
		chromedp.WaitVisible(`dialog.peart-drawer--finding[open] .peart-finding-edit`, chromedp.ByQuery),
		chromedp.AttributeValue(`dialog.peart-drawer--finding[open] peart-finding-editor`, "finding-id",
			&findingID, nil),
		ClickWhenStill(`dialog.peart-drawer--finding[open] .peart-finding-edit`),
		chromedp.WaitVisible(`.peart-finding-field-title input`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const input = document.querySelector(".peart-finding-field-title input");
			input.value = "";
			input.dispatchEvent(new Event("input", { bubbles: true }));
			return true;
		})()`, nil),
		chromedp.SendKeys(`.peart-finding-field-title input`, edited, chromedp.ByQuery),
		// The finding is deleted out from under the open editor, so its own save is refused by the
		// server rather than by anything staged in the client.
		chromedp.ActionFunc(func(context.Context) error {
			return app.Store.DeleteFinding(context.Background(), app.Demo.EngagementID, findingID, t.TempDir())
		}),
		ClickWhenStill(".peart-drawer--finding .peart-drawer-close"),
		// The editor shows a failed save on .peart-finding-lock-conflict, the same line a lock
		// conflict uses -- see its own render for why the two share one place.
		WaitFor("the refused save to put its error on the editor", `(() => {
			const error = document.querySelector("peart-finding-editor .peart-finding-lock-conflict");
			return {
				done: !!error,
				seen: {
					error: error ? error.textContent.trim() : null,
					drawerOpen: !!document.querySelector("dialog.peart-drawer--finding[open]"),
				},
			};
		})()`),
		chromedp.Evaluate(`(() => {
			const error = document.querySelector("peart-finding-editor .peart-finding-lock-conflict");
			return {
				drawerOpen: !!document.querySelector("dialog.peart-drawer--finding[open]"),
				title: document.querySelector(".peart-finding-field-title input")?.value ?? "",
				error: error ? error.textContent.trim() : "",
			};
		})()`, &state),
	); err != nil {
		t.Fatalf("chromedp.Run (edit, delete the finding, close): %v", err)
	}

	if !state.DrawerOpen {
		t.Error("the drawer closed even though the editor's save failed: the close has to catch the editor's " +
			"rejection the way it catches the annotator's and the creation form's, or the edit is lost")
	}
	if state.Title != edited {
		t.Errorf("the title field reads %q after a failed save on close, want the typed %q kept",
			state.Title, edited)
	}
	if state.Error == "" {
		t.Error("a failed editor save on close showed no error at all")
	}
}
