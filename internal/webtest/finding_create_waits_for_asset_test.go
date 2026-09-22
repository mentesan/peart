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

	formError, pasteError := errorSlotsOf(t, errorSlots)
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

// readBothErrorSlotsExpr returns the form's general error and the evidence card's own, as JSON, so a
// test never waits on one slot and thereby turns "the message went to the other one" into a mute
// timeout.
const readBothErrorSlotsExpr = `(() => JSON.stringify({
	form: document.querySelector("peart-finding-create .peart-setup-error")?.textContent?.trim() ?? "",
	paste: document.querySelector(
		"peart-finding-create .peart-finding-evidence-card .peart-field-error")?.textContent?.trim() ?? "",
}))()`

// errorSlotsOf unpacks what readBothErrorSlotsExpr returned.
func errorSlotsOf(t *testing.T, raw string) (form, paste string) {
	t.Helper()
	var slots struct{ Form, Paste string }
	if err := json.Unmarshal([]byte(raw), &slots); err != nil {
		t.Fatalf("reading the two error slots back: %v (raw %q)", err, raw)
	}
	return slots.Form, slots.Paste
}

// TestAssetListFailureIsSaid is task ASSET-LIST-FAILURE-IS-SAID's own proof. Task
// DRAFT-WAITS-FOR-ITS-ASSET stopped the form from creating a finding it could not place, and left
// the failing case mute: the list came back as an error, _loadAssets swallowed it, and the form drew
// itself as though the engagement simply had an asset nobody had picked yet.
//
// Two states that look alike and are not: "this engagement has no asset" is the bootstrap form's own
// turn, and "the list could not be read" is a sentence the pentester needs. This holds the list,
// answers it with a network failure, and reads what the form says and offers.
func TestAssetListFailureIsSaid(t *testing.T) {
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

	var slotsAfterFailure string
	var bootstrapFormPresent, retryOffered bool
	steps := openCreatePaneAndTypeATitle(app.BaseURL(), engagementID, app.Demo.Admin)
	steps = append(steps, Step{"hold the asset list", hold.holdPatterns(assetsReadPattern(engagementID))})
	steps = append(steps,
		Step{"open the creation pane", ClickWhenStill(".peart-findings-new")},
		Step{"the form asked for its assets", hold.waitPausedN(1)},
		Step{"answer the asset list with a network failure", hold.fail()},
		// Either slot, never the one this test hopes for: a wait on the general error alone would
		// turn "the message went to the paste card" into a timeout that names nothing.
		Step{"one of the two error slots speaks", chromedp.Evaluate(`(async () => {
			const read = () => `+readBothErrorSlotsExpr+`;
			const deadline = Date.now() + 10000;
			while (Date.now() < deadline) {
				const slots = JSON.parse(read());
				if (slots.form !== "" || slots.paste !== "") return read();
				await new Promise((r) => setTimeout(r, 50));
			}
			return read();
		})()`, &slotsAfterFailure, awaitPromise)},
		Step{"is the first-asset form on screen?", chromedp.Evaluate(
			`!!document.querySelector("peart-finding-create form.peart-finding-form #asset-name")`,
			&bootstrapFormPresent)},
		Step{"is a retry offered?", chromedp.Evaluate(
			`!!document.querySelector("peart-finding-create .peart-finding-assets-retry")`, &retryOffered)},
	)
	RunSteps(ctx, t, steps...)
	watcher.Assert(t)

	formError, pasteError := errorSlotsOf(t, slotsAfterFailure)
	if formError == "" {
		t.Fatalf("the form said nothing when its asset list failed (the paste card says %q): a pentester "+
			"typing into a form that cannot create anything deserves to be told why", pasteError)
	}
	if pasteError != "" {
		t.Errorf("the paste card says %q about a list that failed to load: that slot is for evidence "+
			"the pentester pasted, not for the form's own data", pasteError)
	}
	if strings.Contains(formError, "asset_id") || strings.Contains(formError, "404") {
		t.Errorf("the form's error reads %q, which is the API talking, not the catalogue", formError)
	}
	if bootstrapFormPresent {
		t.Error("the first-asset form is on screen after the list failed to load: that invites the " +
			"pentester to create an asset that may well already exist, which is why a failure and an " +
			"empty engagement must not look alike")
	}
	if !retryOffered {
		t.Error("nothing on screen offers to load the assets again, and the message does not say to " +
			"reopen the pane either: the pentester is left with no way forward")
	}
	if requests.creates() != 0 {
		t.Errorf("%d finding creation(s) went out while the asset list was unreadable, want none",
			requests.creates())
	}
}

// TestTitleBlurInTheFailedStateKeepsTheMessage is the second half of the same contract, and it is a
// separate test on purpose rather than more steps on the first one. A regression that puts the
// bootstrap form on screen takes the title field away with it, so a single test would stall on the
// gesture and never reach the reads about the message -- the failure would be a mute timeout instead
// of the sentence naming what went wrong.
func TestTitleBlurInTheFailedStateKeepsTheMessage(t *testing.T) {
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

	var slotsBefore, slotsAfterBlur string
	var titleReachedElement bool
	steps := openCreatePaneAndTypeATitle(app.BaseURL(), engagementID, app.Demo.Admin)
	steps = append(steps, Step{"hold the asset list", hold.holdPatterns(assetsReadPattern(engagementID))})
	steps = append(steps,
		Step{"open the creation pane", ClickWhenStill(".peart-findings-new")},
		Step{"the form asked for its assets", hold.waitPausedN(1)},
		Step{"answer the asset list with a network failure", hold.fail()},
		Step{"one of the two error slots speaks", chromedp.Evaluate(`(async () => {
			const read = () => `+readBothErrorSlotsExpr+`;
			const deadline = Date.now() + 10000;
			while (Date.now() < deadline) {
				const slots = JSON.parse(read());
				if (slots.form !== "" || slots.paste !== "") return read();
				await new Promise((r) => setTimeout(r, 50));
			}
			return read();
		})()`, &slotsBefore, awaitPromise)},
		Step{"the title field is there",
			chromedp.WaitVisible("peart-finding-create #finding-title", chromedp.ByQuery)},
		Step{"type a title", chromedp.SendKeys("peart-finding-create #finding-title", "Rascunho", chromedp.ByQuery)},
		Step{"leave the field", chromedp.Blur("peart-finding-create #finding-title", chromedp.ByQuery)},
		// The blur really happened and the typing really landed: without this the read below could
		// pass over a gesture the page never saw.
		//
		// And it is enough, measured rather than assumed (task READS-AFTER-GESTURES-CLASSIFIED).
		// _onTitleBlur fires _ensureDraftFinding without awaiting it, so the worry was a false green:
		// a regression clearing _error after that await would land after the read. Planting exactly
		// that clear showed this test still failing on it, naming the message it lost -- because the
		// await there is a settled promise, a microtask, and any round trip from this side outlasts
		// it. If that path ever awaits a real request, this needs the attempt's own promise instead.
		Step{"the element took the title and lost the focus", chromedp.Poll(
			`document.querySelector("peart-finding-create")?._title === "Rascunho" &&
			 document.activeElement !== document.querySelector("peart-finding-create #finding-title")`,
			nil)},
		Step{"read the element's own title back", chromedp.Evaluate(
			`document.querySelector("peart-finding-create")._title === "Rascunho"`, &titleReachedElement)},
		Step{"read both slots again", chromedp.Evaluate(readBothErrorSlotsExpr, &slotsAfterBlur)},
	)
	RunSteps(ctx, t, steps...)
	watcher.Assert(t)

	if !titleReachedElement {
		t.Fatal("the title never reached the element, so this run never made the gesture it is about")
	}
	formBefore, _ := errorSlotsOf(t, slotsBefore)
	formAfterBlur, _ := errorSlotsOf(t, slotsAfterBlur)
	if formBefore == "" {
		t.Fatal("the form said nothing when its asset list failed, so there was no message for the " +
			"blur to keep or lose: this run never reached the state it is about")
	}
	if formAfterBlur == "" {
		t.Errorf("the message was cleared by a title blur that itself created nothing: the form went "+
			"back to looking fine while still being unable to create anything (it said %q before)",
			formBefore)
	}
	// Already guaranteed by DRAFT-WAITS-FOR-ITS-ASSET's own wait, kept as the regression guard for it:
	// the failing state must never become a state that POSTs without an asset.
	if requests.creates() != 0 {
		t.Errorf("%d finding creation(s) went out while the asset list was unreadable, want none",
			requests.creates())
	}
	if found := storedFindings(t, app, engagementID); len(found) != 0 {
		t.Errorf("the engagement holds %d finding(s), want none", len(found))
	}
}

// TestRetryingTheAssetListRecoversTheForm is the other half of the contract: the way out. The retry
// asks for the list again in place, so a blip does not cost the pentester the title already typed --
// which reopening the pane would.
func TestRetryingTheAssetListRecoversTheForm(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	engagementID, assetID := newCreateFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := watchClassificationRequests(ctx)
	requests := watchCreateRequests(ctx)

	var slotsAfterRetry, draftID string
	steps := openCreatePaneAndTypeATitle(app.BaseURL(), engagementID, app.Demo.Admin)
	steps = append(steps, Step{"hold the asset list", hold.holdPatterns(assetsReadPattern(engagementID))})
	steps = append(steps,
		Step{"open the creation pane", ClickWhenStill(".peart-findings-new")},
		Step{"the form asked for its assets", hold.waitPausedN(1)},
		// fail() disables interception on its way out, so the retry below goes to the real server.
		Step{"answer the asset list with a network failure", hold.fail()},
		Step{"the retry is offered",
			chromedp.WaitVisible(".peart-finding-assets-retry", chromedp.ByQuery)},
		Step{"ask for the list again", ClickWhenStill(".peart-finding-assets-retry")},
		// The form's own recovery, read as the element knowing its asset again rather than as the
		// button disappearing: the asset is what a draft cannot be created without.
		Step{"the form knows its asset again", chromedp.Poll(
			`document.querySelector("peart-finding-create")?._assetId !== ""`, nil)},
		Step{"read both slots", chromedp.Evaluate(readBothErrorSlotsExpr, &slotsAfterRetry)},
		Step{"type a title", chromedp.SendKeys("peart-finding-create #finding-title", "Rascunho", chromedp.ByQuery)},
		Step{"leave the field, which is what creates the draft",
			chromedp.Blur("peart-finding-create #finding-title", chromedp.ByQuery)},
		Step{"the draft exists on the server", chromedp.Poll(
			`document.querySelector("peart-finding-create")?._draftFindingId !== ""`, nil)},
		Step{"read the draft's own id", chromedp.Evaluate(
			`document.querySelector("peart-finding-create")._draftFindingId`, &draftID)},
	)
	RunSteps(ctx, t, steps...)
	watcher.Assert(t)

	formError, pasteError := errorSlotsOf(t, slotsAfterRetry)
	if formError != "" || pasteError != "" {
		t.Errorf("after a retry that worked the form still shows %q / %q, want both cleared: a message "+
			"that outlives its own cause teaches the pentester to ignore messages", formError, pasteError)
	}
	if draftID == "" {
		t.Fatal("the blur after a successful retry created nothing: recovering the list has to recover " +
			"the form's own ability to create, not merely its looks")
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
		t.Errorf("%d finding creation(s) in total, want exactly 1", requests.creates())
	}
}
