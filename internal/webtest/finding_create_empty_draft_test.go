package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// emptyDraftFixture gives the engagement a real finding that must still be on screen at the end of
// every test here.
//
// It is the control every one of these assertions needs. "The draft is not in the list" is equally
// true of a list that never loaded, of a filter that hid it, and of a screen that failed outright, so
// each check names a finding that has to be visible beside the one that has to be gone -- same
// engagement, same filters, same list.
type emptyDraftFixture struct {
	engagementID string
	assetID      string
	keeperTitle  string
}

func newEmptyDraftFixture(t *testing.T, app *App) emptyDraftFixture {
	t.Helper()
	ctx := context.Background()

	engagement, err := app.Store.CreateEngagement(ctx, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento dos rascunhos",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	asset, err := app.Store.CreateAsset(ctx, engagement.ID, store.AssetInput{
		Name: "rascunho.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	const keeper = "Achado que tem de continuar na lista"
	if _, err := app.Store.CreateFinding(ctx, engagement.ID, store.FindingInput{
		AssetID: asset.ID, Title: keeper, Severity: domain.SeverityHigh,
	}, &app.Demo.Admin.UserID); err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	return emptyDraftFixture{engagementID: engagement.ID, assetID: asset.ID, keeperTitle: keeper}
}

// listedTitlesExpr reads the title of every finding row on screen, in either shape the screen has.
const listedTitlesExpr = `Array.from(
	document.querySelectorAll(".peart-findings-overview-row, .peart-findings-row"),
).map((row) => (row.querySelector(".peart-findings-row-title") ?? row.children[1])?.textContent.trim())`

// openCreateAndMakeADraft opens the creation pane and leaves a real draft finding on the server.
//
// The gesture is typing a title and blurring, which is what _ensureDraftFinding reacts to -- blurring
// an empty title creates nothing, deliberately, or opening the form would be enough to make a
// finding. Callers that want the draft to be EMPTY call clearTitleExpr afterwards: a title typed and
// then erased is how a pentester starts naming a finding, thinks better of it and leaves, and it is
// the state the reported "Untitled finding" rows are in.
func openCreateAndMakeADraft(baseURL, engagementID string, admin DemoUser) chromedp.Tasks {
	return chromedp.Tasks{
		chromedp.EmulateViewport(1440, 900),
		LoginAs(baseURL, admin),
		chromedp.Navigate(baseURL + "/findings.html?engagement=" + engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		ClickWhenStill(".peart-findings-new"),
		chromedp.WaitVisible("peart-finding-create #finding-title", chromedp.ByQuery),
		chromedp.SendKeys("peart-finding-create #finding-title", "Rascunho", chromedp.ByQuery),
		chromedp.Blur("peart-finding-create #finding-title", chromedp.ByQuery),
		// The draft exists once the element is holding its id. Waited on rather than slept past: the
		// POST is what these tests need to have happened before they can watch the row disappear.
		chromedp.Poll(`(() => {
			const create = document.querySelector("peart-finding-create");
			return !!create && create._draftFindingId !== "";
		})()`, nil),
	}
}

// clearTitleExpr erases the title again, leaving the draft with nothing of its own.
const clearTitleExpr = `(() => {
	const input = document.querySelector("peart-finding-create #finding-title");
	input.value = "";
	input.dispatchEvent(new Event("input", { bubbles: true }));
	input.dispatchEvent(new Event("blur", { bubbles: true }));
})()`

// draftCountInStore is the honest end of every assertion here: the list on screen can lie in several
// ways, and the store cannot.
func draftCountInStore(t *testing.T, app *App, engagementID string) int {
	t.Helper()
	findings, err := app.Store.ListFindings(context.Background(), engagementID, store.FindingFilter{}, "", "", 100)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	return len(findings)
}

// TestClosingTheCreatePaneDeletesAnEmptyDraft is the reported defect: a draft created only so
// evidence would have somewhere to attach, abandoned by closing the pane rather than by cancelling,
// left a row reading "Untitled finding" in the list forever.
func TestClosingTheCreatePaneDeletesAnEmptyDraft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newEmptyDraftFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var titles []string
	if err := chromedp.Run(ctx,
		openCreateAndMakeADraft(app.BaseURL(), fx.engagementID, app.Demo.Admin),
		chromedp.Evaluate(clearTitleExpr, nil),
		// Two findings now: the keeper and the draft.
		chromedp.ActionFunc(func(context.Context) error {
			if got := draftCountInStore(t, app, fx.engagementID); got != 2 {
				t.Fatalf("the store holds %d findings, want the keeper plus the draft -- without a draft "+
					"there is nothing for this test to watch being deleted", got)
			}
			return nil
		}),
		ClickWhenStill(".peart-findings-detail-close"),
		chromedp.Poll(`!document.querySelector("peart-finding-create")`, nil),
		chromedp.Poll(`(() => {
			const titles = `+listedTitlesExpr+`;
			return titles.length === 1;
		})()`, nil),
		chromedp.Evaluate(listedTitlesExpr, &titles),
	); err != nil {
		var last []string
		_ = chromedp.Run(ctx, chromedp.Evaluate(listedTitlesExpr, &last))
		t.Fatalf("chromedp.Run: %v (rows on screen: %v)", err, last)
	}
	watcher.Assert(t)

	if !contains(titles, fx.keeperTitle) {
		t.Fatalf("rows = %v, want the real finding %q still there: without it, an empty list would "+
			"satisfy the check below for entirely the wrong reason", titles, fx.keeperTitle)
	}
	if got := draftCountInStore(t, app, fx.engagementID); got != 1 {
		t.Errorf("the store holds %d findings after closing the pane, want only the keeper: an empty "+
			"draft must not survive being left behind", got)
	}
}

// TestClosingTheCreatePaneKeepsADraftWithContent is the other half, and the one that matters more.
// Leaving is not cancelling: anything substantive stays, and nothing is asked.
func TestClosingTheCreatePaneKeepsADraftWithContent(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newEmptyDraftFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var dialogsSeen int
	if err := chromedp.Run(ctx,
		openCreateAndMakeADraft(app.BaseURL(), fx.engagementID, app.Demo.Admin),
		// window.confirm answers true and counts itself. If leaving ever asks, the draft would be
		// deleted here and the count would say who asked.
		chromedp.Evaluate(`(() => {
			window.__peartConfirms = 0;
			window.confirm = () => { window.__peartConfirms++; return true; };
		})()`, nil),
		// A content field, filled the way a pentester would.
		chromedp.SendKeys(`peart-finding-create textarea[name="executive_summary"]`,
			"Resumo executivo escrito antes de fechar", chromedp.ByQuery),
		chromedp.Blur(`peart-finding-create textarea[name="executive_summary"]`, chromedp.ByQuery),
		ClickWhenStill(".peart-findings-detail-close"),
		chromedp.Poll(`!document.querySelector("peart-finding-create")`, nil),
		chromedp.Evaluate(`window.__peartConfirms`, &dialogsSeen),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if dialogsSeen != 0 {
		t.Errorf("%d confirmation dialog(s) on the way out, want none: leaving is not cancelling, and "+
			"asking on every close would be worse than the rows this task removes", dialogsSeen)
	}
	if got := draftCountInStore(t, app, fx.engagementID); got != 2 {
		t.Errorf("the store holds %d findings, want the keeper plus the draft that had content written "+
			"into it: leaving never destroys anything substantive", got)
	}
}

// TestClosingTheCreatePaneKeepsADraftWithEvidence is the race the rule has to respect: listEvidence
// can answer "none" while a paste is still in flight, and pasting a screenshot then closing the
// drawer is an ordinary gesture rather than a contrived one.
func TestClosingTheCreatePaneKeepsADraftWithEvidence(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newEmptyDraftFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Named steps (task READS-WAIT-FOR-THE-EFFECT): this one has two Polls, and its recorded failure
	// -- "waiting for function failed: timeout", thirty-two seconds -- named neither.
	RunSteps(ctx, t,
		Step{"open the creation pane and make a draft",
			openCreateAndMakeADraft(app.BaseURL(), fx.engagementID, app.Demo.Admin)},
		// Title erased too, so the screenshot is the ONLY thing keeping this draft alive: with a title
		// left in place the test would pass without evidence ever being consulted.
		Step{"erase the title", chromedp.Evaluate(clearTitleExpr, nil)},
		Step{"the paste zone is there", chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery)},
		Step{"paste a screenshot", chromedp.Evaluate(pasteScreenshotExpr, nil, awaitPromise)},
		Step{"the thumbnail is on the card", chromedp.Poll(
			`document.querySelectorAll(".peart-finding-evidence-thumbs img").length === 1`, nil)},
		Step{"close the annotation drawer", ClickWhenStill(".peart-evidence-drawer .peart-drawer-close")},
		Step{"the canvas is gone", chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery)},
		Step{"close the creation pane", ClickWhenStill(".peart-findings-detail-close")},
		Step{"the creation pane is gone", chromedp.Poll(
			`!document.querySelector("peart-finding-create")`, nil)},
	)
	watcher.Assert(t)

	findings, err := app.Store.ListFindings(context.Background(), fx.engagementID, store.FindingFilter{}, "", "", 100)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(findings) != 2 {
		t.Fatalf("the store holds %d findings, want the keeper plus the draft carrying the screenshot",
			len(findings))
	}
	var withEvidence int
	for _, f := range findings {
		items, err := app.Store.ListEvidence(context.Background(), fx.engagementID, f.ID)
		if err != nil {
			t.Fatalf("ListEvidence: %v", err)
		}
		withEvidence += len(items)
	}
	if withEvidence != 1 {
		t.Errorf("%d evidence items survive, want the one that was pasted: deleting the draft would "+
			"take the capture with it", withEvidence)
	}
}

// TestSwitchingFindingDeletesAnEmptyDraft covers the other family of exits -- the findings list
// leaving creation for something else -- rather than the drawer's own close.
func TestSwitchingFindingDeletesAnEmptyDraft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newEmptyDraftFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var titles []string
	if err := chromedp.Run(ctx,
		openCreateAndMakeADraft(app.BaseURL(), fx.engagementID, app.Demo.Admin),
		chromedp.Evaluate(clearTitleExpr, nil),
		// Selecting the real finding is one of the six exits, and it is the one a pentester takes most.
		chromedp.Evaluate(`(() => {
			const row = Array.from(document.querySelectorAll(".peart-findings-overview-row, .peart-findings-row"))
				.find((r) => r.textContent.includes(`+"`"+fx.keeperTitle+"`"+`));
			row.click();
		})()`, nil),
		chromedp.Poll(`!document.querySelector("peart-finding-create")`, nil),
		chromedp.Poll(`(() => {
			const titles = `+listedTitlesExpr+`;
			return titles.length === 1;
		})()`, nil),
		chromedp.Evaluate(listedTitlesExpr, &titles),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !contains(titles, fx.keeperTitle) {
		t.Fatalf("rows = %v, want the real finding still listed", titles)
	}
	if got := draftCountInStore(t, app, fx.engagementID); got != 1 {
		t.Errorf("the store holds %d findings after switching away, want only the keeper", got)
	}
}

// TestCreatingAFindingThenClosingKeepsIt is the case a blanket wiring would break: a successful
// creation stays in creation with a fresh form, and closing after it must not take the finding just
// made. _resetForm has already released the draft id by then, so there is nothing for the discard to
// find -- this is what says so.
func TestCreatingAFindingThenClosingKeepsIt(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newEmptyDraftFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const created = "Achado criado de verdade"
	var titles []string
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		ClickWhenStill(".peart-findings-new"),
		chromedp.WaitVisible("peart-finding-create #finding-title", chromedp.ByQuery),
		chromedp.SendKeys("peart-finding-create #finding-title", created, chromedp.ByQuery),
		chromedp.SendKeys(`peart-finding-create textarea[name="executive_summary"]`, "Resumo.", chromedp.ByQuery),
		// The submit button lives in the host's own footer, reaching the form through form=, not inside
		// peart-finding-create's subtree.
		ClickWhenStill(`button[type="submit"][form="finding-create-form"]`),
		// Waited on the created finding reaching the list, which only a real creation produces. Polling
		// for "the form is blank again" would have been satisfied before the click ever landed -- a
		// fresh form is blank -- and this test would have passed having created nothing at all.
		chromedp.Poll(`(() => {
			const titles = `+listedTitlesExpr+`;
			return titles.includes("`+created+`");
		})()`, nil),
		ClickWhenStill(".peart-findings-detail-close"),
		chromedp.Poll(`!document.querySelector("peart-finding-create")`, nil),
		chromedp.Poll(`(() => {
			const titles = `+listedTitlesExpr+`;
			return titles.length === 2;
		})()`, nil),
		chromedp.Evaluate(listedTitlesExpr, &titles),
	); err != nil {
		var last []string
		_ = chromedp.Run(ctx, chromedp.Evaluate(listedTitlesExpr, &last))
		t.Fatalf("chromedp.Run: %v (rows on screen: %v)", err, last)
	}
	watcher.Assert(t)

	if !contains(titles, created) {
		t.Errorf("rows = %v, want the finding just created (%q) still there: closing after a successful "+
			"creation must never delete it", titles, created)
	}
	if got := draftCountInStore(t, app, fx.engagementID); got != 2 {
		t.Errorf("the store holds %d findings, want the keeper plus the one just created", got)
	}
}

// TestClosingTheCreatePaneKeepsADraftWhoseUploadIsStillInFlight reaches the branch the other evidence
// test cannot: there, the screenshot has already landed by the time the pane closes, so listEvidence
// answers truthfully and the in-flight flag is never consulted.
//
// The flag is set directly rather than by racing a real upload. It is the element's own record of
// "a paste is being sent", which is exactly the contract under test -- listEvidence can honestly
// answer "none" while that is true, and a draft deleted on that answer takes the capture with it.
// Pausing a real request at the protocol layer would test the same rule through more machinery.
//
// The two halves run on the same gesture with only the flag differing, so neither can pass for a
// reason other than the flag: with it set the draft survives, and with it clear the very same draft
// is deleted.
func TestClosingTheCreatePaneKeepsADraftWhoseUploadIsStillInFlight(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	for _, tc := range []struct {
		name       string
		uploading  bool
		wantStored int
	}{
		{name: "an upload in flight keeps the draft", uploading: true, wantStored: 2},
		{name: "the same draft with nothing in flight is deleted", uploading: false, wantStored: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newEmptyDraftFixture(t, app)

			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()

			watcher := NewWatcher(ctx, t)

			var flagSet bool
			// Named steps (task GATE-RUN-SHOWS-ITS-TIMES): making the draft is itself a sequence of waits,
			// and a red here said only "waiting for function failed", which fits four of them.
			RunSteps(ctx, t,
				Step{"open the creation pane and make a draft",
					openCreateAndMakeADraft(app.BaseURL(), fx.engagementID, app.Demo.Admin)},
				Step{"erase the title again", chromedp.Evaluate(clearTitleExpr, nil)},
				Step{"set the in-flight flag", chromedp.Evaluate(`(() => {
					const create = document.querySelector("peart-finding-create");
					create._pasteUploading = `+boolLiteral(tc.uploading)+`;
					return create._pasteUploading === `+boolLiteral(tc.uploading)+`;
				})()`, &flagSet)},
				Step{"close the pane", ClickWhenStill(".peart-findings-detail-close")},
				Step{"the pane is gone", chromedp.Poll(`!document.querySelector("peart-finding-create")`, nil)},
			)
			watcher.Assert(t)

			if !flagSet {
				t.Fatal("the in-flight flag did not take: this case proves nothing about it")
			}
			if got := draftCountInStore(t, app, fx.engagementID); got != tc.wantStored {
				t.Errorf("the store holds %d findings, want %d", got, tc.wantStored)
			}
		})
	}
}

// boolLiteral writes a Go bool as the JavaScript literal, so the expression above reads as the one
// thing that differs between the two cases.
func boolLiteral(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
