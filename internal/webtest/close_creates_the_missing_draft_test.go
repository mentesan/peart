// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/store"
)

// This file is stage 2a of task THE-ESCAPE-DOES-NOT-TAKE-THE-TITLE-WITH-IT: what the creation
// drawer keeps when it is closed rather than submitted.
//
// Stage 1 measured the loss and found the title was never the thing at risk -- blurring it creates
// the draft and the POST carries it. Two other things were: content typed with no title at all,
// which reached the close with no draft to PATCH and was dropped with zero requests sent, and
// content typed while the creation the blur started was still in the air, which saveIfDirty read
// past because _draftFindingId was still empty.
//
// unsaved_work_test.go holds the half that already worked (the drawer asking the panel to save, and
// staying open when that save fails). These are the two it could not reach.

// cockpitCreationDrawer opens the cockpit's creation drawer on a technique and stops once the
// technique's own defaults have landed.
//
// The cockpit is the only surface that mounts peart-finding-create inside a real dialog, so it is
// the only one where Escape is an exit at all. It is also the surface that seeds the form: waiting
// for the seeded title is not politeness, it is the difference between typing into the form and
// typing into a form that is about to overwrite what was typed.
func cockpitCreationDrawer(baseURL string, app *App, f cockpitFixture) []Step {
	return []Step{
		{"log in", LoginAs(baseURL, app.Demo.Admin)},
		{"open the cockpit on a technique", chromedp.Navigate(baseURL + "/cockpit.html?engagement=" +
			app.Demo.EngagementID + "&asset=" + app.Demo.AssetID + "&step=" + f.stepID +
			"&technique=" + f.techniqueIDs[0])},
		{"the create control is there", chromedp.WaitVisible(".peart-cockpit-finding-open", chromedp.ByQuery)},
		{"open the creation drawer", ClickWhenStill(".peart-cockpit-finding-open")},
		{"the title field is there",
			chromedp.WaitVisible(`peart-finding-create input[name="title"]`, chromedp.ByQuery)},
		{"the technique's defaults have landed", WaitFor("the technique defaults to fill the title",
			`(() => {
				const v = document.querySelector('peart-finding-create input[name="title"]')?.value ?? "";
				return {done: v.trim() !== "", seen: {title: v}};
			})()`)},
	}
}

// drawerClosingFinished is the one observable that means the whole closing flow is over: the cockpit
// unmounts the drawer on peart-finding-drawer-closed, which _onClose dispatches only after
// saveIfDirty and discardEmptyDraft have both finished. Waiting for the dialog to stop being open
// returns while the save is still being decided, and a reading taken there sees the server from
// before the write that the next millisecond sends.
func drawerClosingFinished() Step {
	return Step{"the drawer's closing flow finished", WaitFor("the finding drawer to be unmounted",
		`(() => {
			const d = document.querySelector("dialog.peart-drawer--finding");
			return {done: d === null, seen: d === null ? "unmounted" : {open: d.open}};
		})()`)}
}

// retypeTitle clears whatever the technique seeded and types this title instead, the way a pentester
// does: through real input events, so the element sees the same thing it sees from a keyboard.
func retypeTitle(title string) []Step {
	return []Step{
		{"erase the seeded title", chromedp.Evaluate(`(() => {
			const input = document.querySelector('peart-finding-create input[name="title"]');
			input.value = "";
			input.dispatchEvent(new Event("input", { bubbles: true }));
			return true;
		})()`, nil)},
		{"type the title", chromedp.SendKeys(`peart-finding-create input[name="title"]`, title,
			chromedp.ByQuery)},
	}
}

// fromTechniqueCreatePattern holds the creation itself. The defaults read this form opened with goes
// to .../findings/from-technique/defaults, which this pattern does not match: no trailing wildcard,
// so only the POST is caught -- and it is armed after that read has already been answered anyway.
func fromTechniqueCreatePattern(engagementID string) []*fetch.RequestPattern {
	return []*fetch.RequestPattern{
		{URLPattern: "*/api/v1/engagements/" + engagementID + "/findings/from-technique"},
	}
}

// findingCarrying polls the engagement until a finding holds this executive summary, and returns it.
//
// Polled on the text rather than on the finding existing: the draft is created the moment the title
// loses focus and already carries a title with an empty summary, so waiting for it to appear would
// read the state from before the close wrote anything.
func findingCarrying(t *testing.T, app *App, engagementID, summary string) *store.Finding {
	t.Helper()
	deadline := time.Now().Add(waitHelperLimit)
	for {
		for _, finding := range storedFindings(t, app, engagementID) {
			if finding.ExecutiveSummary == summary {
				found := finding
				return &found
			}
		}
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// cockpitWithMethodology is the fixture every test here starts from: the bundled execution plane,
// bound to the demo engagement so the cockpit has a technique to create a finding on.
func cockpitWithMethodology(t *testing.T, app *App) cockpitFixture {
	t.Helper()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(
		context.Background(), app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	return f
}

// TestEscapeKeepsContentTypedAfterTheTitle is criterion 1. The close button is already covered by
// unsaved_work_test.go's own TestDrawerCloseSavesTypedTextIntoTheDraft; Escape is the gesture the
// task is named for, and it is the one that cannot be refused.
func TestEscapeKeepsContentTypedAfterTheTitle(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	f := cockpitWithMethodology(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	const title = "Título digitado antes do conteúdo"
	const summary = "Resumo executivo escrito depois que o rascunho já existia."
	steps := cockpitCreationDrawer(app.BaseURL(), app, f)
	steps = append(steps, retypeTitle(title)...)
	RunSteps(ctx, t, append(steps,
		Step{"leave the title, which creates the draft",
			chromedp.Evaluate(`document.querySelector('peart-finding-create input[name="title"]').blur()`, nil)},
		// Typed without waiting for that creation: text written while the POST is in flight was not
		// in it, and is the text most easily lost.
		Step{"type an executive summary", chromedp.SendKeys(
			`peart-finding-create textarea[name="executive_summary"]`, summary, chromedp.ByQuery)},
		Step{"press Escape", chromedp.KeyEvent(kb.Escape)},
		drawerClosingFinished(),
	)...)
	watcher.Assert(t)

	draft := findingCarrying(t, app, app.Demo.EngagementID, summary)
	if draft == nil {
		t.Fatalf("no finding carries the typed summary %q: Escape took the content with it", summary)
	}
	if draft.Title != title {
		t.Errorf("the saved draft is titled %q, want the typed %q", draft.Title, title)
	}
	if draft.PublishedRevisionID != nil {
		t.Error("closing the drawer published the finding; it only had to save the text")
	}
}

// TestClosingWaitsForTheCreationStillInFlight is criterion 2, and it is the one that judges the
// race. Criterion 1 passes two runs in three without it: stage 1 measured exactly that, and nothing
// about it is random -- it is the POST still being in the air when the close reads _draftFindingId.
//
// The creation is held at the network layer, so the window between asking and answering is the whole
// test rather than a few milliseconds nobody can aim at.
func TestClosingWaitsForTheCreationStillInFlight(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	f := cockpitWithMethodology(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	const title = "Título cujo POST fica preso"
	const summary = "Resumo digitado enquanto a criação ainda estava no ar."
	steps := cockpitCreationDrawer(app.BaseURL(), app, f)
	steps = append(steps, retypeTitle(title)...)
	RunSteps(ctx, t, append(steps,
		Step{"hold the creation", hold.holdPatterns(fromTechniqueCreatePattern(app.Demo.EngagementID))},
		Step{"leave the title, which asks for the draft",
			chromedp.Evaluate(`document.querySelector('peart-finding-create input[name="title"]').blur()`, nil)},
		Step{"the creation is in flight", hold.waitPausedN(1)},
		Step{"type an executive summary", chromedp.SendKeys(
			`peart-finding-create textarea[name="executive_summary"]`, summary, chromedp.ByQuery)},
		// Read before releasing, so the state this test is about is on the record rather than
		// inferred: no draft id yet, and a creation still pending.
		Step{"the close really does happen with no draft id yet", WaitFor(
			"the element to hold a pending creation and no id", `(() => {
				const el = document.querySelector("peart-finding-create");
				return {
					done: !!el && el._draftFindingId === "" && !!el._draftCreatingPromise,
					seen: {draftId: el?._draftFindingId, pending: !!el?._draftCreatingPromise},
				};
			})()`)},
		Step{"press Escape", chromedp.KeyEvent(kb.Escape)},
		Step{"let the creation through", hold.release()},
		drawerClosingFinished(),
	)...)
	watcher.Assert(t)

	draft := findingCarrying(t, app, app.Demo.EngagementID, summary)
	if draft == nil {
		t.Fatalf("no finding carries %q: the close read past a creation that was still in flight",
			summary)
	}
	if draft.Title != title {
		t.Errorf("the saved draft is titled %q, want the typed %q", draft.Title, title)
	}
}

// TestContentWithNoTitleIsCreatedOnClose is criterion 3, and the case stage 1 found losing
// everything in every path of both mounts, with no request sent at all: only four gestures create a
// draft and typing into a content field is not one of them, so there was nothing to PATCH.
func TestContentWithNoTitleIsCreatedOnClose(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	f := cockpitWithMethodology(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	const summary = "Resumo executivo de um achado que nunca teve título."
	var placeholder string
	steps := cockpitCreationDrawer(app.BaseURL(), app, f)
	RunSteps(ctx, t, append(steps,
		Step{"erase the seeded title and leave it empty", chromedp.Evaluate(clearTitleExpr, nil)},
		Step{"the title really is empty", WaitFor("the element to hold no title", `(() => {
			const el = document.querySelector("peart-finding-create");
			return {done: !!el && el._title === "", seen: {title: el?._title, draftId: el?._draftFindingId}};
		})()`)},
		Step{"type an executive summary", chromedp.SendKeys(
			`peart-finding-create textarea[name="executive_summary"]`, summary, chromedp.ByQuery)},
		// The catalogue's own string, read from the catalogue the page loaded: asserting the sentence
		// here would make this a test of the copywriting.
		Step{"read what the catalogue calls an untitled draft", chromedp.Evaluate(
			`(async () => (await import("/js/i18n.js")).t("findingCreate.untitledPlaceholder"))()`,
			&placeholder, awaitPromise)},
		Step{"press Escape", chromedp.KeyEvent(kb.Escape)},
		drawerClosingFinished(),
	)...)
	watcher.Assert(t)

	if placeholder == "" {
		t.Fatal("the catalogue has no findingCreate.untitledPlaceholder, so the title check below " +
			"would pass for the wrong reason")
	}
	draft := findingCarrying(t, app, app.Demo.EngagementID, summary)
	if draft == nil {
		t.Fatalf("no finding carries %q: content typed with no title is still being dropped", summary)
	}
	if draft.Title != placeholder {
		t.Errorf("the created draft is titled %q, want the catalogue's own %q for a draft with no "+
			"title of its own", draft.Title, placeholder)
	}
}

// emptyEverythingExpr clears every text field of the creation form through real input events, which
// is a pentester opening the drawer from a technique, clearing what it offered to start fresh, and
// then thinking better of it. It leaves the element having been typed into and holding nothing.
const emptyEverythingExpr = `(() => {
	const form = document.querySelector("peart-finding-create");
	const fields = form.querySelectorAll('input[name="title"], textarea[name]');
	for (const field of fields) {
		field.value = "";
		field.dispatchEvent(new Event("input", { bubbles: true }));
	}
	return fields.length;
})()`

// TestClosingAnUntouchedFormCreatesNothing is criterion 4, the fence that keeps the repair from
// becoming the opposite defect: closing a form must not leave a finding behind.
//
// It runs on the drawer the cockpit seeds, which is the hard case rather than the easy one. The
// technique fills the title and three content fields, so this form is dirty on arrival with nobody
// having entered anything, and creating on isDirty alone would leave a draft behind every time
// somebody opened the drawer and changed their mind.
//
// Two cases, because the two conditions that stop the creation answer different questions and a
// single case would leave one of them unjudged. Nothing typed is refused by _textEntered, with
// isDirty true throughout. Everything typed and then emptied is refused by isDirty, with
// _textEntered true throughout. Either condition removed, one of these two goes red.
func TestClosingAnUntouchedFormCreatesNothing(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	for _, tc := range []struct {
		name string
		// gesture is what happens between the drawer opening and Escape. Empty for the case whose
		// whole point is that nothing happens at all.
		gesture []Step
		// wantDirty and wantEntered are the state the case claims to be in, recorded rather than
		// assumed: a case that silently stopped being the state it was written for would still pass
		// while proving something far weaker than it claims.
		wantDirty   bool
		wantEntered bool
	}{
		{name: "a form nobody touched", wantDirty: true, wantEntered: false},
		{
			name: "a form typed into and emptied again",
			gesture: []Step{
				{"clear every field the technique seeded", chromedp.Evaluate(emptyEverythingExpr, nil)},
				{"the element holds nothing", WaitFor("every field to read empty", `(() => {
					const el = document.querySelector("peart-finding-create");
					const content = Object.values(el?._content ?? {}).join("");
					return {done: el?._title === "" && content === "", seen: {title: el?._title, content}};
				})()`)},
			},
			wantDirty: false, wantEntered: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := cockpitWithMethodology(t, app)

			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()
			watcher := NewWatcher(ctx, t)
			requests := watchCreateRequests(ctx)

			before := len(storedFindings(t, app, app.Demo.EngagementID))
			var state struct {
				Dirty   bool `json:"dirty"`
				Entered bool `json:"entered"`
			}
			steps := append(cockpitCreationDrawer(app.BaseURL(), app, f), tc.gesture...)
			RunSteps(ctx, t, append(steps,
				Step{"record the state this case claims to be in", chromedp.Evaluate(`(() => {
					const el = document.querySelector("peart-finding-create");
					return {dirty: el.isDirty, entered: el._textEntered};
				})()`, &state)},
				Step{"press Escape", chromedp.KeyEvent(kb.Escape)},
				drawerClosingFinished(),
			)...)
			watcher.Assert(t)

			if state.Dirty != tc.wantDirty || state.Entered != tc.wantEntered {
				t.Errorf("the form closed with isDirty=%v and _textEntered=%v, want %v and %v: this case "+
					"no longer covers the condition it was written to judge",
					state.Dirty, state.Entered, tc.wantDirty, tc.wantEntered)
			}
			if got := requests.creates(); got != 0 {
				t.Errorf("%d creation request(s) went out, want none", got)
			}
			if got := len(storedFindings(t, app, app.Demo.EngagementID)); got != before {
				t.Errorf("the engagement holds %d findings after the drawer closed, want the %d it "+
					"started with", got, before)
			}
		})
	}
}
