// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
)

// autosaveIdleWait is longer than AUTOSAVE_CEILING_MS (web/js/components/finding-editor.js): a test
// asserting that nothing was written has to outlast the slower of the two timers, or it is only
// asserting that the faster one had not fired yet.
const autosaveIdleWait = 12 * time.Second

// typeIntoExecutiveSummary puts text in the field through the input event the component listens to,
// which is what a pentester typing produces. Not chromedp.SendKeys: the text is long enough that
// key-by-key entry would spend the test's budget on the typing rather than on what follows it.
func typeIntoExecutiveSummary(text string) chromedp.Action {
	return chromedp.Evaluate(`(() => {
		const ta = document.querySelector(".peart-finding-form textarea[name='executive_summary']")
			?? document.querySelector(".peart-finding-form textarea");
		if (!ta) return false;
		ta.value = `+jsString(text)+`;
		ta.dispatchEvent(new Event("input", { bubbles: true }));
		return true;
	})()`, nil)
}

// TestAutosaveWritesTypingWithoutAnyGestureAndSurvivesAReload is the net task
// THE-EDITOR-STOPS-LOSING-WHAT-WAS-TYPED exists to put under an edit in progress, measured end to
// end: text typed into the editor and never saved by hand reaches the server on its own, and is
// still there after the page is loaded again. Against the code before this task the first
// assertion fails, because nothing but Salvar, Ctrl/Cmd+Enter and "Concluir edicao" ever wrote.
func TestAutosaveWritesTypingWithoutAnyGestureAndSurvivesAReload(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID[domain.SeverityHigh]
	const typed = "Rascunho que ninguem salvou a mao."

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var typedOK bool
	var afterReload string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		OpenFindingForEditing(t, app, findingID),
		typeIntoExecutiveSummary(typed),
		chromedp.Evaluate(`document.querySelector(".peart-finding-form textarea") !== null`, &typedOK),

		// No click anywhere between the typing and this: the write has to come from the editor
		// itself or not at all.
		WaitFor("the finding on the server to carry what was typed", `((() => {
			const state = { dirty: document.querySelector("peart-finding-editor")?.isDirty };
			return { done: state.dirty === false, seen: state };
		})())`),

		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		clickFindingRow(t, app, findingID),
		WaitFor("the reloaded editor to show the finding", `((() => {
			const editor = document.querySelector("peart-finding-editor");
			const summary = editor?.finding?.executive_summary ?? "";
			return { done: summary.length > 0, seen: { summary } };
		})())`),
		chromedp.Evaluate(
			`document.querySelector("peart-finding-editor").finding.executive_summary`, &afterReload),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !typedOK {
		t.Fatal("no textarea to type into: the editor was not in the state this test needs")
	}
	stored := findingExecutiveSummary(t, app, findingID)
	if stored != typed {
		t.Errorf("the server holds %q after the editor sat with unsaved typing, want %q."+
			" Nothing was clicked, so this is the autosave or nothing.", stored, typed)
	}
	if afterReload != typed {
		t.Errorf("after reloading, the editor shows %q, want %q: the typing did not survive", afterReload, typed)
	}
}

// findingExecutiveSummary reads the field from the store, which is the only place that can say
// whether a write actually landed rather than whether the screen believes it did.
func findingExecutiveSummary(t *testing.T, app *App, findingID string) string {
	t.Helper()
	f, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	return f.ExecutiveSummary
}

// TestAutosaveWritesNothingWhileTheDraftMatchesTheServer is the other half of the net, and the one
// that keeps it from becoming a stream of requests against the installation: an editor open on an
// untouched finding, left alone for longer than either timer, writes nothing at all.
func TestAutosaveWritesNothingWhileTheDraftMatchesTheServer(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID[domain.SeverityHigh]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)
	writes := newRequestCounter(ctx, "/findings/"+findingID)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		OpenFindingForEditing(t, app, findingID),
		writes.settleFor("PATCH", autosaveIdleWait),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if got := writes.count("PATCH"); got != 0 {
		t.Errorf("%d write(s) from an editor nobody touched, want 0: an editor left open on a screen"+
			" must cost the installation nothing", got)
	}
}

// TestAutosaveKeepsOneWriteInFlight holds the first write open and changes the draft again
// underneath it. The second change must wait for the first to finish rather than go out beside it:
// two PATCHes racing on the same finding can land in either order, and the loser silently wins.
func TestAutosaveKeepsOneWriteInFlight(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID[domain.SeverityHigh]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)
	writes := newRequestCounter(ctx, "/findings/"+findingID)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		OpenFindingForEditing(t, app, findingID),
		hold.holdPatterns([]*fetch.RequestPattern{
			{URLPattern: "*/api/v1/findings/" + findingID, RequestStage: fetch.RequestStageRequest},
		}),
		typeIntoExecutiveSummary("primeiro trecho"),
		hold.waitPausedN(1),

		// The draft moves again while the first write is still paused on the wire.
		typeIntoExecutiveSummary("primeiro trecho, e mais um"),
		writes.settleFor("PATCH", 4*time.Second),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if got := writes.count("PATCH"); got != 1 {
		t.Errorf("%d writes while one was still in flight, want 1: a trigger during a write has to"+
			" wait for the next pause, never queue a second one", got)
	}
}

// TestAutosaveStopsWhenEditingDoes is contract 2 measured: leaving edit mode takes the net down
// with it. "Concluir edicao" saves once on the way out, which is the gesture it always was; what
// must not happen is another write afterwards from a timer that outlived the mode.
func TestAutosaveStopsWhenEditingDoes(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID[domain.SeverityHigh]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)
	writes := newRequestCounter(ctx, "/findings/"+findingID)

	var editingAfter bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		OpenFindingForEditing(t, app, findingID),

		// Typed and then left at once, so a timer is certainly armed when the mode ends.
		typeIntoExecutiveSummary("digitado e abandonado"),
		ClickWhenStill(".peart-finding-stop-editing"),
		WaitFor("the editor to leave edit mode", `((() => {
			const editing = document.querySelector("peart-finding-editor")?.isEditing;
			return { done: editing === false, seen: { editing } };
		})())`),
		chromedp.Evaluate(`document.querySelector("peart-finding-editor").isEditing`, &editingAfter),
		writes.settleFor("PATCH", autosaveIdleWait),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if editingAfter {
		t.Fatal("the editor is still in edit mode: this test never reached the state it is about")
	}
	if got := writes.count("PATCH"); got != 1 {
		t.Errorf("%d writes, want exactly 1: the one \"Concluir edicao\" makes on the way out, and"+
			" none from a timer that outlived edit mode", got)
	}
}

// TestAutosaveDoesNotRewriteWhatSalvarAlreadyWrote covers the refusal the other four cannot reach.
// Typing arms both timers; a manual Salvar right after writes the draft and makes it match the
// server again, but the ceiling is still armed and is deliberately never reset. What stops it from
// writing the same thing a second time is the one check that the draft still differs, so that check
// needs a case of its own or it is a guard nobody ever exercises.
func TestAutosaveDoesNotRewriteWhatSalvarAlreadyWrote(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID[domain.SeverityHigh]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)
	writes := newRequestCounter(ctx, "/findings/"+findingID)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		OpenFindingForEditing(t, app, findingID),

		typeIntoExecutiveSummary("salvo a mao logo em seguida"),
		ClickWhenStill(".peart-finding-save"),
		WaitFor("the manual save to land and leave the draft matching the server", `((() => {
			const editor = document.querySelector("peart-finding-editor");
			const state = { dirty: editor?.isDirty, saving: editor?._saving };
			return { done: state.dirty === false && state.saving === false, seen: state };
		})())`),
		writes.settleFor("PATCH", autosaveIdleWait),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if got := writes.count("PATCH"); got != 1 {
		t.Errorf("%d writes, want exactly 1: Salvar wrote the draft, and the ceiling armed by the"+
			" typing before it must not write the very same thing again", got)
	}
}
