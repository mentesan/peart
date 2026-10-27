// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/browserrun"
)

// railThumbSelector is the evidence card's own thumbnail button, in the editor's rail. Scoped to the
// card because .peart-evidence-thumb is also the class the annotator's own list and the kit gallery
// render, and an unscoped selector would silently start matching one of those instead.
const railThumbSelector = `.peart-finding-evidence-thumbs .peart-evidence-thumb-button`

// awaitPromise is the option every pasteScreenshotExpr call needs, since that expression is an async
// IIFE: without it chromedp reads the pending Promise and moves on before the upload lands.
func awaitPromise(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }

// pasteTwoScreenshotsAndCloseCanvas pastes two screenshots into the editor's rail card and leaves the
// annotate canvas closed, which is the state this file's tests all start from: the canvas is a modal
// <dialog>, so with it open the rail behind it is inert and no thumbnail could be clicked at all.
func pasteTwoScreenshotsAndCloseCanvas(baseURL, findingID string, admin DemoUser) chromedp.Tasks {
	return chromedp.Tasks{
		LoginAs(baseURL, admin),
		chromedp.Navigate(baseURL + "/finding.html?id=" + findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		pasteScreenshot(),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-drawer .peart-drawer-close"),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		pasteScreenshot(),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-drawer .peart-drawer-close"),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		// Polls the images, not the buttons: the buttons are the thing under test, and waiting on them
		// here would turn "the host never passed onOpenThumb" into an unnamed timeout inside a helper.
		// requireTwoRailThumbButtons, below, is where that is asserted and named.
		chromedp.Poll(`document.querySelectorAll(".peart-finding-evidence-thumbs .peart-evidence-thumb").length === 2`, nil),
	}
}

// requireRailThumbButtons fails with what actually diverged when the card's thumbnails are not
// interactive -- a plain <img> is what renderEvidenceCard falls back to when its host passes no
// onOpenThumb, and nothing else about the page looks wrong when that happens.
func requireRailThumbButtons(ctx context.Context, t *testing.T, want int) {
	t.Helper()
	var buttons int
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`document.querySelectorAll("`+railThumbSelector+`").length`, &buttons),
	); err != nil {
		t.Fatalf("chromedp.Run (count the rail's thumbnail buttons): %v", err)
	}
	if buttons != want {
		t.Fatalf("rail thumbnail buttons = %d, want %d -- the thumbnails rendered, but not as buttons, "+
			"so the editor is not passing onOpenThumb to renderEvidenceCard", buttons, want)
	}
}

// TestRailThumbnailOpensThatEvidenceOnTheCanvas is the proof for the report that started this task:
// clicking a thumbnail in the rail's "Evidências" card did nothing at all, so the only way to open a
// screenshot that had just been pasted was to walk down to the annotator's own list and click the
// same image there.
//
// Both thumbnails are clicked, in the order that makes the assertion mean something: second, then
// first. A handler that ignored the id it was given and always opened the first item would satisfy a
// single click on the first one, so the second click is what proves the id is actually carried
// through -- the capture counter in the canvas header names which item is open, by position.
func TestRailThumbnailOpensThatEvidenceOnTheCanvas(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		pasteTwoScreenshotsAndCloseCanvas(app.BaseURL(), findingID, app.Demo.Admin),
	); err != nil {
		t.Fatalf("chromedp.Run (two screenshots pasted, canvas closed): %v", err)
	}
	requireRailThumbButtons(ctx, t, 2)

	// pickerPressedExpr reads one picker item's own aria-pressed by position, which is what names
	// which evidence the canvas is actually showing.
	pickerPressedExpr := func(nth int) string {
		return fmt.Sprintf(`document.querySelector(".peart-evidence-picker li:nth-child(%d) `+
			`.peart-evidence-picker-item").getAttribute("aria-pressed")`, nth)
	}

	var counter, firstPressed, secondPressed string
	if err := browserrun.Run(ctx,
		ClickWhenStill(railThumbSelector+`:nth-of-type(2)`),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.Text(".peart-evidence-modal-sub", &counter, chromedp.ByQuery),
		chromedp.Evaluate(pickerPressedExpr(1), &firstPressed),
		chromedp.Evaluate(pickerPressedExpr(2), &secondPressed),
	); err != nil {
		t.Fatalf("chromedp.Run (click the second rail thumbnail): %v", err)
	}
	if counter != "capture 2 of 2" {
		t.Errorf("capture counter after clicking the second thumbnail = %q, want %q", counter, "capture 2 of 2")
	}
	if secondPressed != "true" {
		t.Errorf("second picker item aria-pressed = %q, want true after its own thumbnail was clicked", secondPressed)
	}
	if firstPressed != "false" {
		t.Errorf("first picker item aria-pressed = %q, want false after the second thumbnail was clicked", firstPressed)
	}

	if err := browserrun.Run(ctx,
		ClickWhenStill(".peart-evidence-drawer .peart-drawer-close"),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		ClickWhenStill(railThumbSelector+`:nth-of-type(1)`),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.Text(".peart-evidence-modal-sub", &counter, chromedp.ByQuery),
		chromedp.Evaluate(pickerPressedExpr(1), &firstPressed),
	); err != nil {
		t.Fatalf("chromedp.Run (click the first rail thumbnail): %v", err)
	}
	if counter != "capture 1 of 2" {
		t.Errorf("capture counter after clicking the first thumbnail = %q, want %q", counter, "capture 1 of 2")
	}
	if firstPressed != "true" {
		t.Errorf("first picker item aria-pressed = %q, want true after its own thumbnail was clicked", firstPressed)
	}
	watcher.Assert(t)
}

// TestRailThumbnailIsReachableByTabAndOpensOnEnter is the keyboard half of the same gesture. The
// thumbnail is a real <button>, not an image carrying a click handler, precisely so this works: Tab
// moves from one thumbnail to the next in document order, and Enter does what the click does.
//
// Focus is seeded on the first thumbnail and Tab is pressed from there, so what the assertion reads
// is the browser's own tab order over these elements, not a programmatic focus() of the element the
// test wants to end up on.
func TestRailThumbnailIsReachableByTabAndOpensOnEnter(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		pasteTwoScreenshotsAndCloseCanvas(app.BaseURL(), findingID, app.Demo.Admin),
	); err != nil {
		t.Fatalf("chromedp.Run (two screenshots pasted, canvas closed): %v", err)
	}
	requireRailThumbButtons(ctx, t, 2)

	var focusedTag, focusedIsSecondThumb, counter string
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`document.querySelectorAll("`+railThumbSelector+`")[0].focus()`, nil),
		chromedp.KeyEvent(kb.Tab),
		// No wait, on purpose: focus moves during the browser's own key dispatch, before this command
		// is answered. Measured across a frame as {"immediately":"BUTTON","afterRender":"BUTTON"}.
		chromedp.Evaluate(`document.activeElement.tagName`, &focusedTag),
		chromedp.Evaluate(`String(document.activeElement === `+
			`document.querySelectorAll("`+railThumbSelector+`")[1])`, &focusedIsSecondThumb),
	); err != nil {
		t.Fatalf("chromedp.Run (Tab between thumbnails): %v", err)
	}
	if focusedTag != "BUTTON" {
		t.Errorf("focused element after Tab is a %s, want BUTTON -- an <img> is not in the tab order at all", focusedTag)
	}
	if focusedIsSecondThumb != "true" {
		t.Error("Tab from the first thumbnail did not land on the second one")
	}

	// Named rather than a WaitVisible for the same reason the collapsed test reads its own list: an
	// Enter that activates nothing is a defect this test is here to name, and WaitVisible would
	// report it as the whole run's deadline. The state is still read back, because that word is what
	// the assertion below prints.
	var canvasState string
	if err := browserrun.Run(ctx,
		chromedp.KeyEvent(kb.Enter),
		WaitFor("Enter on the focused thumbnail to open the annotate canvas", `(() => {
			const canvas = document.querySelector(".peart-evidence-canvas");
			const thumbs = document.querySelectorAll(".peart-evidence-rail-thumb").length;
			return {done: !!canvas, seen: {canvas: !!canvas, thumbs: thumbs}};
		})()`),
		chromedp.Evaluate(`document.querySelector(".peart-evidence-canvas") ? "open" : "closed"`, &canvasState),
	); err != nil {
		t.Fatalf("chromedp.Run (Enter on the focused thumbnail): %v", err)
	}
	if canvasState != "open" {
		t.Fatalf("annotate canvas is %s after Enter on a focused thumbnail, want open", canvasState)
	}
	if err := browserrun.Run(ctx,
		chromedp.Text(".peart-evidence-modal-sub", &counter, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read the capture counter): %v", err)
	}
	if counter != "capture 2 of 2" {
		t.Errorf("capture counter after Enter on the second thumbnail = %q, want %q", counter, "capture 2 of 2")
	}
	watcher.Assert(t)
}

// TestRailThumbnailRevealsACollapsedAnnotator covers the state the card is actually in most of the
// time: the section mounts collapsed, and the card's thumbnails show anyway. Opening an evidence from
// there has to reveal the area too, the same way a successful paste already does -- otherwise closing
// the canvas drops the pentester back onto a card that gives no sign the item list exists.
//
// The section's state is the annotator's own (task EVIDENCE-HEADING-DISCLOSURE), and the editor
// writes to it from outside. The editor is made to render once more before the final reading: a host
// that pushed its own idea of the state down on every render, as the editor once did, would close the
// section again right there, and a reading taken before that render could not tell.
func TestRailThumbnailRevealsACollapsedAnnotator(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var expandedWhileCollapsed, expandedAfterOpen string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		pasteScreenshot(),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-drawer .peart-drawer-close"),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		// Put the evidence area away, the way the pentester does once a screenshot is attached and
		// the rail's own thumbnail is all they still want to see of it. Clicked only if it is open: the
		// paste opened it, but a host still pushing its own state down would already have closed it
		// again, and a blind click would then reopen it and fail this setup instead of the reveal below.
		chromedp.Evaluate(`(() => {
			const toggle = document.querySelector("`+evidenceHeadingToggle+`");
			if (toggle.getAttribute("aria-expanded") === "true") toggle.click();
		})()`, nil),
		headingExpanded("false", &expandedWhileCollapsed),
		chromedp.WaitNotPresent(".peart-evidence-list", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (paste, then collapse the evidence area): %v", err)
	}
	if expandedWhileCollapsed != "false" {
		t.Fatalf("aria-expanded after collapsing = %q, want false -- the test never reached the state it is about",
			expandedWhileCollapsed)
	}
	requireRailThumbButtons(ctx, t, 1)

	// Waited for by name rather than by WaitVisible: a reveal that never happens is the exact defect
	// this test exists for, and WaitVisible would report it as the whole run's deadline expiring,
	// naming nothing. The word is still read back, because that is what the assertion prints.
	var listState string
	if err := browserrun.Run(ctx,
		ClickWhenStill(railThumbSelector),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		rerenderEditor(),
		WaitFor("the evidence list to be revealed by opening from a collapsed card", `(() => {
			const list = document.querySelector(".peart-evidence-list");
			const toggle = document.querySelector("`+evidenceHeadingToggle+`");
			return {
				done: !!list,
				seen: {list: !!list, expanded: toggle ? toggle.getAttribute("aria-expanded") : "<no heading control>"},
			};
		})()`),
		chromedp.Evaluate(`document.querySelector(".peart-evidence-list") ? "present" : "absent"`, &listState),
		chromedp.AttributeValue(evidenceHeadingToggle, "aria-expanded", &expandedAfterOpen, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (open the evidence from a collapsed card): %v", err)
	}
	if listState != "present" {
		t.Errorf("evidence item list is %s after opening an evidence from the rail, want present -- "+
			"the canvas opened over an area that is still collapsed behind it", listState)
	}
	if expandedAfterOpen != "true" {
		t.Errorf("aria-expanded after opening an evidence from the rail = %q, want true", expandedAfterOpen)
	}
	watcher.Assert(t)
}

// TestEvidenceThumbnailDoesNotGrowOnHover is the proof that the hover zoom is gone and stays gone.
// It grew the thumbnail 2.6x with a transform, which does not enlarge the layout box: whatever
// spilled past the nearest scrolling ancestor was clipped, and the scrollbar that appeared could not
// reach it. Both thumbnails the same class renders are hovered -- the rail card's and the annotator
// list's -- since the rule that did this was the shared base rule, not a scoped one.
//
// A real CDP mouse move, not a synthetic MouseEvent: :hover is a browser state, and a dispatched
// event never enters it. getBoundingClientRect reflects transforms, so an unchanged width is a
// direct reading of the thing that was wrong, and the computed transform names it if it regresses.
func TestEvidenceThumbnailDoesNotGrowOnHover(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		pasteScreenshot(),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-drawer .peart-drawer-close"),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-evidence-list .peart-evidence-thumb", chromedp.ByQuery),
		chromedp.WaitVisible(railThumbSelector, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (paste one screenshot, canvas closed): %v", err)
	}

	for _, tc := range []struct {
		name     string
		selector string
	}{
		{"rail card", `.peart-finding-evidence-thumbs .peart-evidence-thumb`},
		{"annotator list", `.peart-evidence-list .peart-evidence-thumb`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			el := "document.querySelector(" + strconv.Quote(tc.selector) + ")"
			boxExpr := "(() => { const r = " + el + `.getBoundingClientRect();
				return r.width.toFixed(2) + "x" + r.height.toFixed(2); })()`

			var before, after, transform string
			var hovered bool
			var x, y float64
			if err := browserrun.Run(ctx,
				// The rail card sits well down a long editor: without this the coordinates below are
				// real but off-screen, the pointer lands on whatever is actually at them, and the
				// assertions read a thumbnail nothing is hovering.
				chromedp.Evaluate(el+`.scrollIntoView({block: "center"})`, nil),
				chromedp.Evaluate(boxExpr, &before),
				chromedp.Evaluate("(() => { const r = "+el+".getBoundingClientRect(); return r.left + r.width / 2; })()", &x),
				chromedp.Evaluate("(() => { const r = "+el+".getBoundingClientRect(); return r.top + r.height / 2; })()", &y),
			); err != nil {
				t.Fatalf("chromedp.Run (read the resting box): %v", err)
			}

			if err := browserrun.Run(ctx,
				chromedp.MouseEvent(input.MouseMoved, x, y),
				chromedp.Poll(el+`.matches(":hover")`, nil),
				chromedp.Evaluate(el+`.matches(":hover")`, &hovered),
				chromedp.Evaluate("getComputedStyle("+el+").transform", &transform),
				chromedp.Evaluate(boxExpr, &after),
			); err != nil {
				t.Fatalf("chromedp.Run (hover the thumbnail): %v", err)
			}
			if !hovered {
				t.Fatal("the pointer never reached the thumbnail -- :hover did not match, so nothing below " +
					"was actually measured under hover")
			}
			if transform != "none" {
				t.Errorf("computed transform under hover = %q, want none", transform)
			}
			if before != after {
				t.Errorf("thumbnail box under hover = %s, want it unchanged at %s", after, before)
			}
		})
	}
	watcher.Assert(t)
}
