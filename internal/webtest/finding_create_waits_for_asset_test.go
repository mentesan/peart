package webtest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/store"
)

// assetsReadPattern holds one engagement's own asset list, the read a draft cannot be created
// without.
func assetsReadPattern(engagementID string) []*fetch.RequestPattern {
	return []*fetch.RequestPattern{{URLPattern: "*/api/v1/engagements/" + engagementID + "/assets*"}}
}

// findingCreatePattern holds the creation itself, so a test can answer it with a network failure.
//
// The engagement's own list GET shares this URL when it carries no cursor, so the pattern alone does
// not say "the POST". What does is when it is armed: after the screen has loaded and before anything
// reloads the list, the creation is the only request that goes there. The counter each caller keeps
// is what proves it afterwards, rather than the pattern being trusted to be precise.
func findingCreatePattern(engagementID string) []*fetch.RequestPattern {
	return []*fetch.RequestPattern{{URLPattern: "*/api/v1/engagements/" + engagementID + "/findings"}}
}

// openCreatePaneAndTypeATitle stops one gesture short of draftCreationSteps: it types the title and
// leaves the field, and says nothing about a draft existing afterwards. These tests are about
// whether that gesture creates anything at all, so waiting for the draft here would beg the question.
func openCreatePaneAndTypeATitle(baseURL, engagementID string, admin DemoUser) []Step {
	return []Step{
		{"size the window", chromedp.EmulateViewport(1440, 900)},
		{"log in", LoginAs(baseURL, admin)},
		{"open the findings screen", chromedp.Navigate(baseURL + "/findings.html?engagement=" + engagementID)},
		// The New button, never the overview's own rows: these engagements hold no finding yet, which
		// is the point -- every count in these tests is a count of what the test itself did.
		{"the findings screen is there", chromedp.WaitVisible(".peart-findings-new", chromedp.ByQuery)},
	}
}

// typeATitleAndLeave is the gesture itself, apart from the opening so the hold can be armed between
// the two.
func typeATitleAndLeave() []Step {
	return []Step{
		{"open the creation pane", ClickWhenStill(".peart-findings-new")},
		{"the title field is there",
			chromedp.WaitVisible("peart-finding-create #finding-title", chromedp.ByQuery)},
		{"type a title", chromedp.SendKeys("peart-finding-create #finding-title", "Rascunho", chromedp.ByQuery)},
		{"leave the field, which is what asks for the draft",
			chromedp.Blur("peart-finding-create #finding-title", chromedp.ByQuery)},
	}
}

// newAssetlessFixture is an engagement with no asset at all, the state whose own bootstrap form is
// what the pentester needs next.
func newAssetlessFixture(t *testing.T, app *App) string {
	t.Helper()
	engagement, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento sem ativo",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	return engagement.ID
}

// TestTitleBlurWaitsForTheAssetListBeforeCreatingTheDraft is task DRAFT-WAITS-FOR-ITS-ASSET's own
// proof, and it is deterministic rather than repeated: the asset list is held at the network layer,
// so the window between the form being typeable and the form knowing its asset is the whole test.
//
// The defect it exists for: a blur inside that window POSTed with asset_id "", took the server's
// "asset_id is required", parked the message in the paste card and left _draftFindingId empty for
// good. Nothing retried on its own, so the draft the pane promises to keep simply never existed.
//
// Read on both sides of the release, and the POST count is what settles it: nothing goes out while
// the list is held, and the draft appears once it arrives, with no second gesture from the test.
func TestTitleBlurWaitsForTheAssetListBeforeCreatingTheDraft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID, assetID := newCreateFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	// Reused rather than copied: watchClassificationRequests' own hold/release is generic, only its
	// name says classification (the same reuse evidence_heading_survives_load_test.go documents).
	hold := watchClassificationRequests(ctx)
	requests := watchCreateRequests(ctx)

	var createsWhileHeld int
	var draftIDAfterRelease, errorWhileHeld string
	steps := openCreatePaneAndTypeATitle(app.BaseURL(), engagementID, app.Demo.Admin)
	steps = append(steps, Step{"hold the asset list", hold.holdPatterns(assetsReadPattern(engagementID))})
	steps = append(steps, typeATitleAndLeave()...)
	steps = append(steps,
		Step{"the form did ask for its assets", hold.waitPausedN(1)},
		// The element is holding the gesture, not ignoring it: _draftCreating says a creation is under
		// way, which is what distinguishes waiting from having done nothing at all. Without this the
		// count below would be vacuous -- zero creations proves nothing if the blur never had time to
		// make one.
		//
		// Bounded and thrown back with the state rather than polled mute, the shape task
		// DRAFT-HELPER-NAMES-ITS-STEPS settled on: this is the step a regression trips first, and
		// "waiting for function failed" would say nothing about which way the pane went wrong.
		Step{"the pane is waiting on the creation", chromedp.Evaluate(`(async () => {
			const pane = () => document.querySelector("peart-finding-create");
			const deadline = Date.now() + 10000;
			while (!(pane()?._draftCreating === true) && Date.now() < deadline) {
				await new Promise((r) => setTimeout(r, 50));
			}
			if (pane()?._draftCreating === true) return "";
			const el = pane();
			throw new Error(JSON.stringify({
				paneMounted: !!el,
				draftCreating: el ? el._draftCreating : null,
				draftFindingId: el ? el._draftFindingId : null,
				assetId: el ? el._assetId : null,
				elementTitle: el ? el._title : null,
				formError: el ? el._error : null,
				pasteError: el ? el._pasteError : null,
			}));
		})()`, nil, awaitPromise)},
		Step{"count the creations made while the list was held", chromedp.ActionFunc(
			func(context.Context) error { createsWhileHeld = requests.creates(); return nil })},
		Step{"nothing is on screen as an error", chromedp.Evaluate(
			`(document.querySelector("peart-finding-create .peart-setup-error")?.textContent ?? "") +
			 (document.querySelector("peart-finding-create .peart-finding-evidence-card .peart-field-error")
				?.textContent ?? "")`, &errorWhileHeld)},
		Step{"let the asset list through", hold.release()},
		// No further gesture: the release alone has to be enough, which is the half of the contract a
		// test that clicked again would never see.
		Step{"the draft exists on the server", chromedp.Poll(
			`document.querySelector("peart-finding-create")?._draftFindingId !== ""`, nil)},
		Step{"read the draft's own id", chromedp.Evaluate(
			`document.querySelector("peart-finding-create")._draftFindingId`, &draftIDAfterRelease)},
	)
	RunSteps(ctx, t, steps...)
	watcher.Assert(t)

	if createsWhileHeld != 0 {
		t.Errorf("%d finding creation(s) went out while the asset list was still held, want none: a "+
			"creation without the asset the server requires is the defect this test exists for",
			createsWhileHeld)
	}
	if errorWhileHeld != "" {
		t.Errorf("the form showed %q while it was merely waiting for its asset list, want nothing: "+
			"waiting is not failing", errorWhileHeld)
	}
	if draftIDAfterRelease == "" {
		t.Fatal("the draft never came into existence after the asset list arrived, and no second " +
			"gesture was made: the wait has to end in a creation, not in silence")
	}

	stored := storedFindings(t, app, engagementID)
	if len(stored) != 1 {
		t.Fatalf("the engagement holds %d finding(s) after one title blur, want exactly 1", len(stored))
	}
	if stored[0].AssetID != assetID {
		t.Errorf("the draft was created against asset %q, want the engagement's own %q",
			stored[0].AssetID, assetID)
	}
	if requests.creates() != 1 {
		t.Errorf("%d finding creation(s) in total, want exactly 1: waiting must not turn into retrying",
			requests.creates())
	}
}

// TestDraftCreationFailureIsNotAPasteError covers the other half of the same defect's face: the
// message. A failed creation used to arrive as api.apiErrorMessage's own field-level wording, in the
// paste card, over a paste the pentester never made.
func TestDraftCreationFailureIsNotAPasteError(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID, _ := newCreateFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := watchClassificationRequests(ctx)
	requests := watchCreateRequests(ctx)

	var errorSlots string
	steps := openCreatePaneAndTypeATitle(app.BaseURL(), engagementID, app.Demo.Admin)
	steps = append(steps, Step{"hold the creation itself", hold.holdPatterns(findingCreatePattern(engagementID))})
	steps = append(steps, typeATitleAndLeave()...)
	steps = append(steps,
		Step{"the creation was attempted", hold.waitPausedN(1)},
		Step{"answer it with a network failure", hold.fail()},
		// The message, not merely the absence of a draft: this test is about where a failure speaks.
		//
		// Both slots are read, and the wait is for either of them to say something -- never for the
		// form's own slot alone. A wait on the right slot would turn "the message went to the wrong
		// place" into a mute timeout, which is exactly the answer this test exists to give.
		Step{"one of the two error slots speaks", chromedp.Evaluate(`(async () => {
			const form = () => document.querySelector(
				"peart-finding-create .peart-setup-error")?.textContent?.trim() ?? "";
			const paste = () => document.querySelector(
				"peart-finding-create .peart-finding-evidence-card .peart-field-error")
					?.textContent?.trim() ?? "";
			const deadline = Date.now() + 10000;
			while (form() === "" && paste() === "" && Date.now() < deadline) {
				await new Promise((r) => setTimeout(r, 50));
			}
			return JSON.stringify({form: form(), paste: paste()});
		})()`, &errorSlots, awaitPromise)},
	)
	RunSteps(ctx, t, steps...)
	watcher.Assert(t)

	var slots struct{ Form, Paste string }
	if err := json.Unmarshal([]byte(errorSlots), &slots); err != nil {
		t.Fatalf("reading the two error slots back: %v (raw %q)", err, errorSlots)
	}
	formError, pasteError := slots.Form, slots.Paste
	if strings.TrimSpace(formError) == "" {
		t.Fatalf("a creation that failed said nothing in the form's own error (the paste card says %q): "+
			"silence is how the draft went missing without anyone noticing", pasteError)
	}
	if strings.Contains(formError, "asset_id") {
		t.Errorf("the form's error reads %q: a pentester who typed a title is shown the name of an API "+
			"field nobody on this screen has heard of", formError)
	}
	if strings.TrimSpace(pasteError) != "" {
		t.Errorf("the paste card shows %q after a title blur, want nothing: the gesture was not a paste, "+
			"and a message there points at a thumbnail that was never asked for", pasteError)
	}
	if found := storedFindings(t, app, engagementID); len(found) != 0 {
		t.Errorf("the engagement holds %d finding(s) after a creation that failed, want none", len(found))
	}
	// What was held and failed really was the creation, not the engagement's own list GET, which
	// shares that URL. Asserted rather than assumed, because a test that failed the list instead
	// would still see an error on screen and would still find no finding stored.
	if requests.creates() != 1 {
		t.Errorf("%d finding creation(s) reached the network, want exactly 1: this test only means "+
			"what it says if the request it failed was the creation", requests.creates())
	}
}

// TestTitleBlurCreatesNothingWhenTheEngagementHasNoAsset is the quiet case. A finding belongs to an
// asset, so an engagement with none has nothing to create against -- and that is not a failure to
// report, it is the bootstrap form's own turn.
func TestTitleBlurCreatesNothingWhenTheEngagementHasNoAsset(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID := newAssetlessFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := watchClassificationRequests(ctx)
	requests := watchCreateRequests(ctx)

	var onScreenError string
	steps := openCreatePaneAndTypeATitle(app.BaseURL(), engagementID, app.Demo.Admin)
	// Held for the same reason as the first test: the title field only exists in the window before
	// the empty list arrives and the bootstrap form takes the pane, so the gesture has to be made
	// inside it.
	steps = append(steps, Step{"hold the asset list", hold.holdPatterns(assetsReadPattern(engagementID))})
	steps = append(steps, typeATitleAndLeave()...)
	steps = append(steps,
		Step{"the form did ask for its assets", hold.waitPausedN(1)},
		Step{"let the empty list through", hold.release()},
		Step{"the bootstrap form took the pane", chromedp.WaitVisible(
			`peart-finding-create form.peart-finding-form #asset-name`,
			chromedp.ByQuery)},
		Step{"read anything the form is saying", chromedp.Evaluate(
			`(document.querySelector("peart-finding-create .peart-setup-error")?.textContent ?? "") +
			 (document.querySelector("peart-finding-create .peart-finding-evidence-card .peart-field-error")
				?.textContent ?? "")`, &onScreenError)},
	)
	RunSteps(ctx, t, steps...)
	watcher.Assert(t)

	if requests.creates() != 0 {
		t.Errorf("%d finding creation(s) in an engagement with no asset, want none", requests.creates())
	}
	if strings.TrimSpace(onScreenError) != "" {
		t.Errorf("the form showed %q in an engagement that simply has no asset yet, want nothing: an "+
			"empty engagement is a state, not an error", onScreenError)
	}
	if found := storedFindings(t, app, engagementID); len(found) != 0 {
		t.Errorf("the engagement holds %d finding(s), want none", len(found))
	}
}
