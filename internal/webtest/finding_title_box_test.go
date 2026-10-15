// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// titleFieldStyleExpr reads the title input's own resolved appearance. Computed style, not a pixel
// comparison: the contract is that the editor looks the same in both hosts, and the styles are what
// say so -- a screenshot would also change with the theme, the font and the window.
const titleFieldStyleExpr = `(() => {
	const input = document.querySelector(".peart-finding-field-title input");
	if (!input) return null;
	const style = getComputedStyle(input);
	return {
		background: style.backgroundColor,
		borderColor: style.borderTopColor,
		borderWidth: style.borderTopWidth,
		fontSize: style.fontSize,
		fontWeight: style.fontWeight,
	};
})()`

// titleFieldStyle is what titleFieldStyleExpr returns.
type titleFieldStyle struct {
	Background  string `json:"background"`
	BorderColor string `json:"borderColor"`
	BorderWidth string `json:"borderWidth"`
	FontSize    string `json:"fontSize"`
	FontWeight  string `json:"fontWeight"`
}

// transparentColors are the two ways a computed backgroundColor says "nothing painted here".
func isTransparent(colour string) bool {
	return colour == "rgba(0, 0, 0, 0)" || colour == "transparent"
}

// TestFindingTitleHasTheSameBoxInBothEditorHosts is the contract this change exists for: the same
// peart-finding-editor mounts in two places -- the findings screen's docked detail pane, bare, and
// the cockpit's drawer, inside .peart-drawer--finding -- and the two must look alike.
//
// They did not. The title was borderless and unpainted, showing its box only under the pointer,
// while the drawer's own .peart-finding-field input rule (two classes, beating the title rule's one)
// painted it permanently in the cockpit. The findings screen has no such wrapper, so the same field
// was a box there and a bare line here, and that is what was reported.
//
// Nothing hovers anywhere in this test. The point is precisely that the box is there before the
// pointer arrives.
func TestFindingTitleHasTheSameBoxInBothEditorHosts(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(context.Background(), app.Demo.EngagementID,
		f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Host one: findings.html's docked detail pane, which mounts the editor with no drawer wrapper.
	var docked *titleFieldStyle
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-findings-overview-row").click()`, nil),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-finding-field-title input", chromedp.ByQuery),
		chromedp.Evaluate(titleFieldStyleExpr, &docked),
	); err != nil {
		t.Fatalf("chromedp.Run (the findings screen's docked editor): %v", err)
	}
	if docked == nil {
		t.Fatal("no title input in the docked editor: this test is not measuring what it claims to")
	}

	// Host two: the cockpit's own finding drawer, where the editor sits inside .peart-drawer--finding.
	var drawer *titleFieldStyle
	var insideDrawer bool
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+
			"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-cockpit-head-finding", chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-head-finding"),
		// The drawer opens on the finding as read, the same as the docked pane: the title is an
		// editable input only in edit mode, which is the state both halves of this comparison measure.
		chromedp.WaitVisible(`dialog.peart-drawer--finding[open] .peart-finding-edit`, chromedp.ByQuery),
		ClickWhenStill(`dialog.peart-drawer--finding[open] .peart-finding-edit`),
		chromedp.WaitVisible(`dialog.peart-drawer--finding[open] .peart-finding-field-title input`,
			chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector(
			"dialog.peart-drawer--finding .peart-finding-field-title input")`, &insideDrawer),
		chromedp.Evaluate(titleFieldStyleExpr, &drawer),
	); err != nil {
		t.Fatalf("chromedp.Run (the cockpit's finding drawer): %v", err)
	}
	if drawer == nil {
		t.Fatal("no title input in the drawer editor")
	}
	if !insideDrawer {
		t.Fatal("the drawer's title input is not inside .peart-drawer--finding: the two hosts this test " +
			"compares are not the two it means")
	}

	// A painted box, with no pointer anywhere near it.
	if isTransparent(docked.Background) {
		t.Errorf("the title field on the findings screen has no background (%s) before it is hovered: an "+
			"editable control that does not look like one is the defect this change is about", docked.Background)
	}
	// Colour, not merely width: `border: 1px solid transparent` is a full-width border nobody can see,
	// which is exactly what this field used to have.
	if docked.BorderWidth == "0px" || isTransparent(docked.BorderColor) {
		t.Errorf("the title field on the findings screen has no visible border before it is hovered "+
			"(%s %s): a transparent border is still a border the pentester cannot see",
			docked.BorderWidth, docked.BorderColor)
	}

	// The same box in both hosts, which is the contract.
	if docked.Background != drawer.Background {
		t.Errorf("title background is %q docked in the findings pane and %q in the finding drawer: the editor "+
			"has to look the same in both hosts", docked.Background, drawer.Background)
	}
	if docked.BorderColor != drawer.BorderColor || docked.BorderWidth != drawer.BorderWidth {
		t.Errorf("title border is %s %s docked and %s %s in the drawer",
			docked.BorderWidth, docked.BorderColor, drawer.BorderWidth, drawer.BorderColor)
	}

	// The heading typography is what carries the hierarchy, and it does not move.
	for _, tc := range []struct {
		host  string
		style *titleFieldStyle
	}{{"docked", docked}, {"drawer", drawer}} {
		if tc.style.FontSize != "22px" {
			t.Errorf("%s title font-size = %s, want 22px (1.375rem): the title keeps the heading's own size",
				tc.host, tc.style.FontSize)
		}
		if tc.style.FontWeight != "700" {
			t.Errorf("%s title font-weight = %s, want 700", tc.host, tc.style.FontWeight)
		}
	}
	watcher.Assert(t)
}

// TestFindingTitleHoverOnlyChangesTheBorder is the other half of the decision: hover stops being
// what reveals the control and becomes emphasis, the same emphasis every other field's focus already
// gives. A background that appears and disappears under the pointer is what made the field read as
// not-a-field in the first place.
func TestFindingTitleHoverOnlyChangesTheBorder(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var resting, hovered titleFieldStyle
	var hoverReached bool
	var x, y float64
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID["high"]),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-finding-field-title input", chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const input = document.querySelector(".peart-finding-field-title input");
			input.scrollIntoView({block: "center"});
			return true;
		})()`, nil),
		chromedp.Evaluate(titleFieldStyleExpr, &resting),
		chromedp.Evaluate(`(() => {
			const r = document.querySelector(".peart-finding-field-title input").getBoundingClientRect();
			return r.left + r.width / 2;
		})()`, &x),
		chromedp.Evaluate(`(() => {
			const r = document.querySelector(".peart-finding-field-title input").getBoundingClientRect();
			return r.top + r.height / 2;
		})()`, &y),
	); err != nil {
		t.Fatalf("chromedp.Run (open the editor and read the resting title): %v", err)
	}

	if err := browserrun.Run(ctx,
		chromedp.MouseEvent("mouseMoved", x, y),
		chromedp.Poll(`document.querySelector(".peart-finding-field-title input").matches(":hover")`, nil),
		chromedp.Evaluate(`document.querySelector(".peart-finding-field-title input").matches(":hover")`,
			&hoverReached),
		chromedp.Evaluate(titleFieldStyleExpr, &hovered),
	); err != nil {
		t.Fatalf("chromedp.Run (hover the title): %v", err)
	}
	if !hoverReached {
		t.Fatal("the pointer never reached the title field, so nothing below was measured under hover")
	}

	if resting.Background != hovered.Background {
		t.Errorf("title background changes on hover, from %q to %q: the box must already be there, and hover "+
			"must not flash it in", resting.Background, hovered.Background)
	}
	if resting.BorderColor == hovered.BorderColor {
		t.Errorf("title border colour is %q both at rest and hovered: hover still has to give the same border "+
			"emphasis every other field's focus does", resting.BorderColor)
	}
	watcher.Assert(t)
}
