// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/webtest"
)

// openDeclarationForm logs in as tenant A, opens its published finding, and waits for the
// declaration form to be on screen.
func openDeclarationForm(t *testing.T, app *App, ctx context.Context) {
	t.Helper()
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.TenantA.PublishedFindingID),
		chromedp.WaitVisible(`.peart-declaration #declaration-note`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-declaration #declaration-state`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("open the declaration form: %v", err)
	}
}

// fieldBox is what the layout assertions read: the geometry of one field, its label and its control,
// plus the panel they sit in.
type fieldBox struct {
	PanelWidth      float64 `json:"panelWidth"`
	PanelLeft       float64 `json:"panelLeft"`
	ControlWidth    float64 `json:"controlWidth"`
	ControlLeft     float64 `json:"controlLeft"`
	ControlTop      float64 `json:"controlTop"`
	LabelTop        float64 `json:"labelTop"`
	LabelBottom     float64 `json:"labelBottom"`
	ControlHeight   float64 `json:"controlHeight"`
	ControlRows     float64 `json:"controlRows"`
	RowsAttribute   float64 `json:"rowsAttribute"`
	FieldDisplay    string  `json:"fieldDisplay"`
	FieldDirection  string  `json:"fieldDirection"`
	ControlBoxSizng string  `json:"controlBoxSizing"`
}

// measureField reads the geometry of one control inside the declaration panel.
//
// getBoundingClientRect and not offsetWidth: the assertion is about what the reader sees, and a
// fractional width that rounds to the same integer as the panel would hide a control overflowing by
// half a pixel. offsetTop is what the criterion names, and bottom-of-label against top-of-control is
// the sharper form of the same question -- a label beside its control has them overlapping
// vertically, and that is what has to be false.
func measureField(ctx context.Context, t *testing.T, controlID string) fieldBox {
	t.Helper()
	var box fieldBox
	expr := fmt.Sprintf(`(() => {
		const control = document.querySelector("peart-finding-detail #%s");
		const field = control.closest(".peart-field");
		const panel = control.closest(".peart-declaration");
		const label = field.querySelector("label");
		const c = control.getBoundingClientRect();
		const p = panel.getBoundingClientRect();
		const l = label.getBoundingClientRect();
		const fs = getComputedStyle(field);
		const cs = getComputedStyle(control);
		// How many lines of its own text the box shows, which is the question "is it tall enough"
		// actually asks. Against the content box, so padding and border do not count as a line.
		const line = parseFloat(cs.lineHeight) || parseFloat(cs.fontSize) * 1.2;
		const inner = c.height
			- parseFloat(cs.paddingTop) - parseFloat(cs.paddingBottom)
			- parseFloat(cs.borderTopWidth) - parseFloat(cs.borderBottomWidth);
		return {
			controlRows: inner / line,
			rowsAttribute: Number(control.getAttribute("rows") || 0),
			panelWidth: p.width, panelLeft: p.left,
			controlWidth: c.width, controlLeft: c.left, controlTop: c.top, controlHeight: c.height,
			labelTop: l.top, labelBottom: l.bottom,
			fieldDisplay: fs.display, fieldDirection: fs.flexDirection,
			controlBoxSizing: getComputedStyle(control).boxSizing,
		};
	})()`, controlID)
	if err := browserrun.Run(ctx, chromedp.Evaluate(expr, &box)); err != nil {
		t.Fatalf("measure %s: %v", controlID, err)
	}
	return box
}

// TestDeclarationFieldsStackLabelAboveControl is criterion 1. It fails on the tree as it stood before
// this task, because the portal had no rule for .peart-field at all and the label flowed inline.
func TestDeclarationFieldsStackLabelAboveControl(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	openDeclarationForm(t, app, ctx)

	for _, control := range []string{"declaration-state", "declaration-note"} {
		box := measureField(ctx, t, control)
		if box.ControlTop <= box.LabelTop {
			t.Errorf("%s: the control starts at y=%.1f and its label at y=%.1f, so the label is beside"+
				" the control and not above it", control, box.ControlTop, box.LabelTop)
		}
		if box.ControlTop < box.LabelBottom {
			t.Errorf("%s: the control's top (y=%.1f) is above the label's bottom (y=%.1f): the two"+
				" overlap vertically, which is what a label beside its control looks like",
				control, box.ControlTop, box.LabelBottom)
		}
	}
	watcher.Assert(t)
}

// TestDeclarationNoteFillsTheCard is the other half of criterion 1: the textarea takes the width of
// the panel it sits in, within the margins the panel declares.
//
// The tolerance is one pixel, and it is for sub-pixel layout rather than for slack: the field has no
// horizontal padding of its own, so with the rule in place the control's box is the panel's content
// box. Anything larger would let the old intrinsic rows="3" width pass on a narrow viewport.
func TestDeclarationNoteFillsTheCard(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	openDeclarationForm(t, app, ctx)

	const tolerance = 1.0
	for _, control := range []string{"declaration-state", "declaration-note"} {
		box := measureField(ctx, t, control)
		if diff := box.PanelWidth - box.ControlWidth; diff > tolerance || diff < -tolerance {
			t.Errorf("%s is %.1fpx wide inside a %.1fpx panel, a difference of %.1fpx: the control"+
				" does not fill the card. With no rule for .peart-field the control sits at its"+
				" intrinsic width instead, which is the defect this measures",
				control, box.ControlWidth, box.PanelWidth, diff)
		}
		if diff := box.ControlLeft - box.PanelLeft; diff > tolerance || diff < -tolerance {
			t.Errorf("%s starts at x=%.1f and the panel at x=%.1f: the control is not aligned with"+
				" the card it sits in", control, box.ControlLeft, box.PanelLeft)
		}
		if box.ControlBoxSizng != "border-box" {
			t.Errorf("%s has box-sizing %q: with width 100%% and padding, anything but border-box"+
				" overflows the card by exactly the padding and the border", control, box.ControlBoxSizng)
		}
	}
	watcher.Assert(t)
}

// TestDeclarationNoteIsTallerThanThreeRows covers the second symptom the ticket names: the box was at
// the intrinsic height of rows="3" and a declaration is usually longer than that.
func TestDeclarationNoteIsTallerThanThreeRows(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	openDeclarationForm(t, app, ctx)

	note := measureField(ctx, t, "declaration-note")
	// In lines of its own text and not in pixels: a pixel count drifts with the font stack, and the
	// claim is about how much of a declaration the writer can see at once. rows="3" is the markup's
	// own request, and the rule has to beat it -- the element still carries that attribute, so the
	// comparison is against what the page itself asks for rather than against a number chosen here.
	if note.RowsAttribute == 0 {
		t.Fatal("the note has no rows attribute, so there is nothing to compare the rule against and" +
			" this test would be asserting a number someone picked")
	}
	if note.ControlRows <= note.RowsAttribute {
		t.Errorf("the note box shows %.1f lines and its rows attribute asks for %.0f: the rule did not"+
			" make it taller than the intrinsic size, which is the symptom this task exists to leave"+
			" behind", note.ControlRows, note.RowsAttribute)
	}
	if note.ControlRows < 4 {
		t.Errorf("the note box shows %.1f lines: a declaration is usually a sentence or three about"+
			" what was changed, and a box that needs scrolling to re-read it is a box people write"+
			" less in", note.ControlRows)
	}
	watcher.Assert(t)
}

// declareAndWait fills the form, submits it, and waits for the component to finish: it reloads the
// finding after a successful declaration, so the screen settles only once that second read is back.
func declareAndWait(ctx context.Context, t *testing.T, note string) {
	t.Helper()
	if err := browserrun.Run(ctx,
		chromedp.SetValue(`peart-finding-detail #declaration-note`, note, chromedp.ByQuery),
		webtest.ClickWhenStill(`peart-finding-detail .peart-declaration button[type="submit"]`),
	); err != nil {
		t.Fatalf("submit the declaration: %v", err)
	}
}

// confirmationState is what the confirmation assertions read.
type confirmationState struct {
	Present bool   `json:"present"`
	Text    string `json:"text"`
	Error   string `json:"error"`
}

// readConfirmation asks the page whether the receipt is on screen and what it says.
func readConfirmation(ctx context.Context, t *testing.T) confirmationState {
	t.Helper()
	var got confirmationState
	expr := `(() => {
		const box = document.querySelector("peart-finding-detail .peart-declaration-confirmed");
		// .peart-setup-error with role=alert is what base.js's formError emits -- the one place that
		// attribute is applied, so a failed submission is announced and not only drawn.
		const err = document.querySelector("peart-finding-detail .peart-declaration [role=alert]");
		return {
			present: !!box,
			text: box ? box.textContent.replace(/\s+/g, " ").trim() : "",
			error: err ? err.textContent.trim() : "",
		};
	})()`
	if err := browserrun.Run(ctx, chromedp.Evaluate(expr, &got)); err != nil {
		t.Fatalf("read the confirmation: %v", err)
	}
	return got
}

// TestDeclarationConfirmsWhatItMeans is criterion 3: after declaring, the panel says the three things
// the contract allows and the client is not left guessing whether the statement reached anyone.
func TestDeclarationConfirmsWhatItMeans(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	openDeclarationForm(t, app, ctx)

	if before := readConfirmation(ctx, t); before.Present {
		t.Fatal("the confirmation is on screen before anything was declared, so its presence" +
			" afterwards would say nothing")
	}

	declareAndWait(ctx, t, "rotated the credential and redeployed")
	if err := browserrun.Run(ctx,
		chromedp.WaitVisible(`peart-finding-detail .peart-declaration-confirmed`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the confirmation never appeared: %v", err)
	}

	got := readConfirmation(ctx, t)
	for _, want := range []string{"recorded", "reverify", "report"} {
		if !strings.Contains(strings.ToLower(got.Text), want) {
			t.Errorf("the confirmation does not say anything about %q:\n%s", want, got.Text)
		}
	}
	// What it must NOT say, which is the half the contract spends its words on: no deadline, no claim
	// that a person has read it, no ticket number. A client who read "someone has seen this" and waited
	// a week would be right to complain.
	for _, forbidden := range []string{"hour", "day", "week", "soon", "shortly", "seen", "read it", "#"} {
		if strings.Contains(strings.ToLower(got.Text), forbidden) {
			t.Errorf("the confirmation promises something the system does not control (%q):\n%s",
				forbidden, got.Text)
		}
	}
	watcher.Assert(t)
}

// TestDeclarationConfirmationGoesWhenWritingAgain is criterion 4: the receipt is about the statement
// that was stored, and once a new one is being typed it describes a state that is no longer on screen.
func TestDeclarationConfirmationGoesWhenWritingAgain(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	openDeclarationForm(t, app, ctx)

	declareAndWait(ctx, t, "first statement")
	if err := browserrun.Run(ctx,
		chromedp.WaitVisible(`peart-finding-detail .peart-declaration-confirmed`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the confirmation never appeared, so this test cannot watch it go: %v", err)
	}

	if err := browserrun.Run(ctx,
		chromedp.SendKeys(`peart-finding-detail #declaration-note`, "a", chromedp.ByQuery),
		chromedp.WaitNotPresent(`peart-finding-detail .peart-declaration-confirmed`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the confirmation stayed on screen while a new declaration was being typed: %v", err)
	}
	watcher.Assert(t)
}

// TestDeclarationConfirmationStaysAwayWhenTheWriteFails is criterion 5, and it is the case that
// separates confirming from "the button was clicked".
//
// The write is failed through CDP's Fetch domain rather than by wrapping window.fetch: this codebase
// has tried that and recorded that it intercepts none of the requests the modules make
// (internal/webtest/evidence_close_saves_test.go says so). The route is failed for real as far as the
// page is concerned.
func TestDeclarationConfirmationStaysAwayWhenTheWriteFails(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	openDeclarationForm(t, app, ctx)

	failed := make(chan string, 4)
	chromedp.ListenTarget(ctx, func(ev any) {
		paused, ok := ev.(*fetch.EventRequestPaused)
		if !ok {
			return
		}
		go func() {
			ectx := cdp.WithExecutor(ctx, chromedp.FromContext(ctx).Target)
			if strings.Contains(paused.Request.URL, "/fix-declaration") {
				_ = fetch.FailRequest(paused.RequestID, network.ErrorReasonFailed).Do(ectx)
				select {
				case failed <- paused.Request.URL:
				default:
				}
				return
			}
			_ = fetch.ContinueRequest(paused.RequestID).Do(ectx)
		}()
	})
	if err := browserrun.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		return fetch.Enable().WithPatterns([]*fetch.RequestPattern{
			{URLPattern: "*", RequestStage: fetch.RequestStageRequest},
		}).Do(c)
	})); err != nil {
		t.Fatalf("enable request interception: %v", err)
	}

	declareAndWait(ctx, t, "this one never arrives")

	select {
	case <-failed:
	case <-time.After(20 * time.Second):
		t.Fatal("the declaration request was never intercepted, so nothing was failed and this test" +
			" would be asserting about a write that succeeded")
	}

	if err := browserrun.Run(ctx,
		chromedp.WaitVisible(`peart-finding-detail .peart-declaration [role="alert"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the failure produced no message on screen: %v", err)
	}
	got := readConfirmation(ctx, t)
	if got.Present {
		t.Errorf("the confirmation is on screen after the write failed: %q. It would tell the client"+
			" their statement is recorded when it is not", got.Text)
	}
	if got.Error == "" {
		t.Error("no error message on screen after a failed declaration")
	}
	watcher.Assert(t)
}
