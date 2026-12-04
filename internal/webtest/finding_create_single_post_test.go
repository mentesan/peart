// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// createRequestCounter watches this browser context for the requests a creation makes, split by the
// two routes that create a finding. Counted through CDP network events rather than by wrapping
// window.fetch from a test: that was tried on this codebase and intercepted none of the
// application's own requests, for a reason never pinned down -- the wrapper installs, and counts
// zero. Network events observe what the browser actually sent, which is the question anyway.
type createRequestCounter struct {
	mu            sync.Mutex
	plainCreates  int
	fromTechnique int
	patches       int
}

func watchCreateRequests(ctx context.Context) *createRequestCounter {
	c := &createRequestCounter{}
	chromedp.ListenTarget(ctx, func(ev any) {
		sent, ok := ev.(*network.EventRequestWillBeSent)
		if !ok {
			return
		}
		url := sent.Request.URL
		c.mu.Lock()
		defer c.mu.Unlock()
		switch {
		case sent.Request.Method == "POST" && strings.HasSuffix(url, "/findings"):
			c.plainCreates++
		case sent.Request.Method == "POST" && strings.HasSuffix(url, "/findings/from-technique"):
			c.fromTechnique++
		case sent.Request.Method == "PATCH" && strings.Contains(url, "/findings/"):
			c.patches++
		}
	})
	return c
}

func (c *createRequestCounter) creates() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.plainCreates + c.fromTechnique
}

func (c *createRequestCounter) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.plainCreates, c.fromTechnique, c.patches = 0, 0, 0
}

// createRuns is how many times each of these tests repeats its own body. The defect this file exists
// for is a race decided by latency -- a title blur firing an unawaited create while the click that
// caused the blur reads the not-yet-written id -- and it reproduced in two runs out of six. One pass
// would not tell a fix from a fast network.
const createRuns = 6

// newCreateFixture is an engagement with one asset and no findings, so every count in these tests is
// a count of what the test itself did.
func newCreateFixture(t *testing.T, app *App) (engagementID, assetID string) {
	t.Helper()
	ctx := context.Background()
	engagement, err := app.Store.CreateEngagement(ctx, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento para criação de achado",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	asset, err := app.Store.CreateAsset(ctx, engagement.ID, store.AssetInput{
		Name: "create.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	return engagement.ID, asset.ID
}

// storedFindings is what the engagement actually holds, which is the only thing that settles whether
// a duplicate was written.
func storedFindings(t *testing.T, app *App, engagementID string) []store.Finding {
	t.Helper()
	found, err := app.Store.ListFindings(context.Background(), engagementID, store.FindingFilter{}, "", "", 200)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	return found
}

// waitForStoredTitle polls the engagement until a finding with this title exists, so an assertion
// about what was written never runs before the write has landed. Returns how many carry it, which is
// the number the duplicate defect moves from one to two.
func waitForStoredTitle(t *testing.T, app *App, engagementID, title string) int {
	t.Helper()
	deadline := time.Now().Add(waitHelperLimit)
	for {
		matching := 0
		for _, f := range storedFindings(t, app, engagementID) {
			if f.Title == title {
				matching++
			}
		}
		if matching > 0 || time.Now().After(deadline) {
			return matching
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestCreateFindingSendsExactlyOnePost is the regression this task exists for: clicking "create" is
// what blurs the title field, the blur starts an unawaited draft creation, and the submit used to
// read the still-empty _draftFindingId and POST a second, identical finding.
//
// Three orders are exercised, because the race depends on which event lands first: a plain click
// straight after typing (the reported one), a click after the field has already been blurred by
// hand, and submitting with Enter. Each is repeated, since a single green run cannot tell a fix from
// a fast round trip.
func TestCreateFindingSendsExactlyOnePost(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID, _ := newCreateFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	requests := watchCreateRequests(ctx)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagementID),
		chromedp.WaitVisible(".peart-findings-new", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open the findings screen): %v", err)
	}

	for _, tc := range []struct {
		name   string
		submit func(scope string) chromedp.Tasks
	}{
		{
			// The reported order: type, then click. The click itself blurs the field.
			name: "click straight after typing",
			submit: func(string) chromedp.Tasks {
				return chromedp.Tasks{SubmitFinding()}
			},
		},
		{
			// The title already blurred by hand, so the draft is created and settled before the
			// click: the path that used to work by luck, and must keep working.
			name: "click after the title was already blurred",
			submit: func(scope string) chromedp.Tasks {
				return chromedp.Tasks{
					chromedp.Evaluate(`document.querySelector(`+jsString(scope+` input[name="title"]`)+`).blur()`, nil),
					SubmitFinding(),
				}
			},
		},
		{
			// Enter in the title submits the form, and blurs nothing: the same two doors, reached by
			// a different gesture.
			name: "enter in the title field",
			submit: func(scope string) chromedp.Tasks {
				return chromedp.Tasks{
					chromedp.SendKeys(scope+` input[name="title"]`, kb.Enter, chromedp.ByQuery),
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for run := 0; run < createRuns; run++ {
				title := fmt.Sprintf("%s %d", tc.name, run)
				requests.reset()
				before := len(storedFindings(t, app, engagementID))

				if err := browserrun.Run(ctx,
					OpenFindingCreate(),
					chromedp.WaitVisible(`peart-finding-create input[name="title"]`, chromedp.ByQuery),
					chromedp.SendKeys(`peart-finding-create input[name="title"]`, title, chromedp.ByQuery),
					PickSeverity("peart-finding-create", "medium"),
					tc.submit("peart-finding-create"),
					// The form resets itself on success, which is the signal that the submit finished.
					chromedp.Poll(`document.querySelector('peart-finding-create input[name="title"]')?.value === ""`,
						nil),
				); err != nil {
					t.Fatalf("run %d: chromedp.Run: %v", run, err)
				}

				if got := requests.creates(); got != 1 {
					t.Errorf("run %d sent %d create requests, want exactly 1: a blur and a submit must not "+
						"both POST", run, got)
				}
				stored := storedFindings(t, app, engagementID)
				if len(stored) != before+1 {
					var titles []string
					for _, f := range stored {
						titles = append(titles, f.Title)
					}
					t.Errorf("run %d left %d findings, want %d: %v", run, len(stored), before+1, titles)
				}
				matching := 0
				for _, f := range stored {
					if f.Title == title {
						matching++
					}
				}
				if matching != 1 {
					t.Errorf("run %d wrote %d findings titled %q, want 1", run, matching, title)
				}
			}
		})
	}
	watcher.Assert(t)
}

// TestCreateFindingWithNoTitleSendsExactlyOnePost covers the branch the fix moved: a draft created
// before any title was typed takes the untitled placeholder, and submitting must finalize that draft
// rather than create a second finding -- and must not PATCH the placeholder back to the empty string
// with an input built a moment too early.
//
// Reached by pasting a screenshot rather than by submitting an empty form: the title input is
// `required`, so the browser refuses that submit before any of this code runs. The paste is what
// creates a finding with no title in the real product too.
func TestCreateFindingWithNoTitleSendsExactlyOnePost(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID, _ := newCreateFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	requests := watchCreateRequests(ctx)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagementID),
		chromedp.WaitVisible(".peart-findings-new", chromedp.ByQuery),
		OpenFindingCreate(),
		chromedp.WaitVisible("peart-finding-create .peart-evidence-paste-zone", chromedp.ByQuery),
		pasteSizedScreenshot(200, 150),
		// The draft exists once the cancel control appears -- the same signal
		// finding_create_from_evidence_test.go waits on for exactly this.
		chromedp.WaitVisible(".peart-findings-detail-actions .peart-finding-cancel-draft", chromedp.ByQuery),
		CloseEvidenceDrawer(),
		PickSeverity("peart-finding-create", "low"),
		SubmitFinding(),
	); err != nil {
		t.Fatalf("chromedp.Run (paste, then submit with no title typed): %v", err)
	}

	// One create for the draft, none for the submit: the submit finalizes what the paste made.
	if got := requests.creates(); got != 1 {
		t.Errorf("a paste followed by a submit sent %d create requests, want exactly 1: the submit has to "+
			"finalize the draft the paste created, not make a second finding", got)
	}

	deadline := time.Now().Add(waitHelperLimit)
	var stored []store.Finding
	for {
		stored = storedFindings(t, app, engagementID)
		if len(stored) > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(stored) != 1 {
		var titles []string
		for _, f := range stored {
			titles = append(titles, f.Title)
		}
		t.Fatalf("the engagement holds %d findings, want 1: %v", len(stored), titles)
	}
	if strings.TrimSpace(stored[0].Title) == "" {
		t.Error("the finding was written with an empty title: the untitled placeholder the draft was given " +
			"was PATCHed back to nothing by an input built before the draft existed")
	}
	watcher.Assert(t)
}

// TestCreateFindingFromTechniqueSendsExactlyOnePost is the worse half of the same defect: the
// technique-seeded route also links the technique and turns its coverage row tested_with_finding, so
// a duplicate there brings a second link and a second coverage row with it.
func TestCreateFindingFromTechniqueSendsExactlyOnePost(t *testing.T) {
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
	requests := watchCreateRequests(browserCtx)

	const title = "Achado semeado pela técnica"
	if err := browserrun.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+
			"&asset="+app.Demo.AssetID+"&step="+f.stepID+"&technique="+f.techniqueIDs[0]),
		chromedp.WaitVisible(".peart-cockpit-finding-open", chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-finding-open"),
		chromedp.WaitVisible(`peart-finding-create input[name="title"]`, chromedp.ByQuery),
		// The seeded title arrives asynchronously, with the technique's own defaults: clearing before
		// it lands lets it overwrite whatever this test typed, which is a flake, not a defect.
		chromedp.Poll(`(document.querySelector('peart-finding-create input[name="title"]')?.value ?? "") !== ""`,
			nil),
		// Cleared first: the technique-seeded form arrives with the technique's own title already in
		// the field, and typing would append to it. Dispatching input is what typing does, so the
		// component's own _title follows.
		chromedp.Evaluate(`(() => {
			const input = document.querySelector('peart-finding-create input[name="title"]');
			input.value = "";
			input.dispatchEvent(new Event("input", { bubbles: true }));
			return true;
		})()`, nil),
		chromedp.SendKeys(`peart-finding-create input[name="title"]`, title, chromedp.ByQuery),
		PickSeverity("peart-finding-create", "high"),
		SubmitFinding(),
	); err != nil {
		t.Fatalf("chromedp.Run (create from a technique): %v", err)
	}

	// Waited on the store rather than on the form resetting: the drawer stays open here, so there is
	// no DOM signal that separates "submitted" from "written".
	if matching := waitForStoredTitle(t, app, app.Demo.EngagementID, title); matching == 0 {
		t.Fatal("the technique-seeded creation wrote nothing")
	}

	requests.mu.Lock()
	fromTechnique, plain := requests.fromTechnique, requests.plainCreates
	requests.mu.Unlock()
	if fromTechnique+plain != 1 {
		t.Errorf("the technique-seeded creation sent %d from-technique and %d plain create requests, want "+
			"exactly one request in total", fromTechnique, plain)
	}

	var created []store.Finding
	for _, finding := range storedFindings(t, app, app.Demo.EngagementID) {
		if finding.Title == title {
			created = append(created, finding)
		}
	}
	if len(created) != 1 {
		t.Fatalf("%d findings titled %q, want 1", len(created), title)
	}

	links, err := app.Store.ListFindingTechniques(ctx, created[0].ID)
	if err != nil {
		t.Fatalf("ListFindingTechniques: %v", err)
	}
	if len(links) != 1 {
		t.Errorf("the finding carries %d technique links, want 1: a duplicated creation brings its own", len(links))
	}

	coverage, err := app.Store.GetExecutionCoverage(ctx, app.Demo.EngagementID, app.Demo.AssetID)
	if err != nil {
		t.Fatalf("GetExecutionCoverage: %v", err)
	}
	rows := 0
	for _, row := range coverage {
		if row.TechniqueID == f.techniqueIDs[0] && row.MethodologyStepID == f.stepID {
			rows++
		}
	}
	if rows != 1 {
		t.Errorf("%d coverage rows for the seeded technique, want 1", rows)
	}
	watcher.Assert(t)
}

// TestCreateFindingKeepsTheFormWhenCreationFails is the failure path the single door made possible to
// get wrong: _ensureDraftFinding reports its own failure and hands back "", and a submit that pressed
// on from there would announce a finding that does not exist and wipe what the pentester typed.
func TestCreateFindingKeepsTheFormWhenCreationFails(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID, assetID := newCreateFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	// No Watcher assertion here: a refused request is an expected console error on this path.
	requests := watchCreateRequests(ctx)
	if err := browserrun.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin)); err != nil {
		t.Fatalf("chromedp.Run (log in): %v", err)
	}

	// After the login and before the navigation, so a read the login's own landing page happened to
	// make cannot answer the one below in advance -- import_findings_test.go places its own two holds
	// here for that reason.
	reads := newRequestHold(ctx)

	const title = "Criação que vai falhar"
	var state struct {
		Error        string `json:"error"`
		TitleValue   string `json:"titleValue"`
		CreatedEvent int    `json:"createdEvent"`
	}
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagementID),
		chromedp.WaitVisible(".peart-findings-new", chromedp.ByQuery),
		OpenFindingCreate(),
		chromedp.WaitVisible(`peart-finding-create input[name="title"]`, chromedp.ByQuery),
		// Counted on the page itself, not through CDP: this asserts the absence of an event the
		// application dispatches, which only the page can observe.
		chromedp.Evaluate(`(() => {
			window.__createdEvents = 0;
			document.addEventListener("peart-finding-created", () => { window.__createdEvents += 1; });
			return true;
		})()`, nil),
		// Waited for before the delete, and this is the whole of task
		// THE-CREATION-TEST-DELETES-AFTER-THE-FORM-KNOWS: the asset list is the read that decides
		// which form is on screen, and until it has been answered this test is racing it.
		//
		// peart-finding-create renders the finding form optimistically, with _assets empty and
		// _showAssetForm false from its own constructor, so both the title input above and the
		// severity pills below are on screen before the list arrives. When the list then arrives
		// saying zero -- which is what it says if this delete got in first -- finding-create.js's own
		// render swaps the whole finding form for the bootstrap "create the first asset" form, and the
		// pills this test clicks two lines down cease to exist. Nothing re-reads the list afterwards
		// except the retry button on the read-failed path, so the swap is final and the click has no
		// target for the rest of the test: twenty seconds of ClickWhenStill, in two of five gate runs.
		//
		// This one read is enough, and the other half of that condition is why. The branch is
		// `_showAssetForm && _assets.length === 0`, and _assets is assigned only from this response.
		// Once it has arrived carrying the asset, the second term is false for good and the branch
		// cannot be reached whatever the session read does afterwards.
		//
		// Answered is the right signal rather than rendered: the response the browser has already
		// received was computed by the server before this delete ran, so what it says cannot change.
		reads.waitGetsAllFinished("/engagements/"+engagementID+"/assets"),
		// The asset the open form is pointed at is deleted out from under it, so every creation it
		// attempts is refused by the server for its own reason. Not by corrupting a property on the
		// element: every one of those is re-set from the host on the next render, and the click that
		// submits causes one.
		//
		// Before anything blurs the title, deliberately, and the wait above does not move that.
		// Picking a severity blurs it, and a blur is what starts the draft: with the asset still there
		// that draft succeeds, and this test would end up watching an update fail rather than a
		// creation.
		chromedp.ActionFunc(func(context.Context) error {
			return app.Store.DeleteAsset(context.Background(), engagementID, assetID, true, t.TempDir())
		}),
		chromedp.SendKeys(`peart-finding-create input[name="title"]`, title, chromedp.ByQuery),
		PickSeverity("peart-finding-create", "medium"),
		SubmitFinding(),
		WaitFor("the refused creation to put its error on the form", `(() => {
			const error = document.querySelector("peart-finding-create .peart-setup-error");
			return {
				done: !!error && error.textContent.trim() !== "",
				seen: {error: error ? error.textContent.trim() : null},
			};
		})()`),
		chromedp.Evaluate(`(() => {
			const error = document.querySelector("peart-finding-create .peart-setup-error");
			return {
				error: error ? error.textContent.trim() : "",
				titleValue: document.querySelector('peart-finding-create input[name="title"]')?.value ?? "",
				createdEvent: window.__createdEvents ?? -1,
			};
		})()`, &state),
	); err != nil {
		t.Fatalf("chromedp.Run (a creation that fails): %v", err)
	}

	if state.Error == "" {
		t.Error("a failed creation showed no error at all")
	}
	if state.CreatedEvent != 0 {
		t.Errorf("peart-finding-created fired %d time(s) for a creation that failed", state.CreatedEvent)
	}
	if state.TitleValue != title {
		t.Errorf("the title field reads %q after a failed creation, want the typed %q kept",
			state.TitleValue, title)
	}
	if found := storedFindings(t, app, engagementID); len(found) != 0 {
		t.Errorf("%d findings were written by a creation that failed", len(found))
	}
	// Nothing is PATCHed either. Without the early return the submit falls through and sends an
	// update for an id it never got -- a request to a malformed URL whose failure then masks the real
	// one, so the pentester reads the wrong reason for what went wrong.
	requests.mu.Lock()
	patches := requests.patches
	requests.mu.Unlock()
	if patches != 0 {
		t.Errorf("%d update request(s) were sent after a creation that never produced an id", patches)
	}
}

// TestCreateFindingDisablesSubmitWhileCreating covers the other way to submit twice, independent of
// the blur race: a second click while the first is still in flight.
func TestCreateFindingDisablesSubmitWhileCreating(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID, _ := newCreateFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var disabledWhileCreating bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagementID),
		chromedp.WaitVisible(".peart-findings-new", chromedp.ByQuery),
		OpenFindingCreate(),
		chromedp.WaitVisible(`peart-finding-create input[name="title"]`, chromedp.ByQuery),
		chromedp.SendKeys(`peart-finding-create input[name="title"]`, "Enquanto envia", chromedp.ByQuery),
		PickSeverity("peart-finding-create", "medium"),
		// Driven off the element's own _creating flag rather than by trying to catch a real in-flight
		// moment, which is a race this test would lose more often than not.
		chromedp.Evaluate(`(() => {
			const element = document.querySelector("peart-finding-create");
			element._creating = true;
			return true;
		})()`, nil),
		// Named rather than polled to the context's deadline: a button that never disables would
		// otherwise expire the whole browser context and report a deadline instead of the fact.
		WaitFor("the create button to refuse a second click while one creation is in flight", `(() => {
			const button = document.querySelector('.peart-findings-detail-actions button[type="submit"], '+
				'.peart-drawer-foot button[type="submit"]');
			return {done: !!button && button.disabled, seen: {button: !!button, disabled: button ? button.disabled : null}};
		})()`),
		chromedp.Evaluate(`(() => {
			const button = document.querySelector('.peart-findings-detail-actions button[type="submit"], '+
				'.peart-drawer-foot button[type="submit"]');
			return !!button && button.disabled;
		})()`, &disabledWhileCreating),
	); err != nil {
		t.Fatalf("chromedp.Run (submit disabled while creating): %v", err)
	}
	if !disabledWhileCreating {
		t.Error("the create button stays enabled while a creation is in flight: a second click sends a " +
			"second creation, which is the same duplicate by a different route")
	}
	watcher.Assert(t)
}
