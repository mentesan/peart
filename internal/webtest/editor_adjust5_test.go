// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestFindingTechniquesIsChildOfMainColumnOverBrowser is task EDITOR-ADJUST-5's own required proof
// for the editor: <peart-finding-techniques> is contained in .peart-finding-main, the content
// column, not a full-width band above .peart-finding-grid -- which is what let the rail's own
// Severity card start a row below Técnicas instead of level with the content column's own top.
// Containment is checked two ways: .contains() (structural) and the technique card's own right edge
// staying inside the content column's own right edge (it does not cross into the rail).
func TestFindingTechniquesIsChildOfMainColumnOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	findingID := app.Demo.FindingID[domain.SeverityCritical]

	var isChildOfMain bool
	var mainRight, techniquesRight float64
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1400, 1000),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		ClickWhenStill(`.peart-finding-edit`),
		// .peart-finding-techniques alone would not discriminate: _renderReadOnly renders it too
		// (unconditionally, "whether or not the finding is being edited"), outside .peart-finding-main
		// entirely, so waiting on it can resolve on that still-visible copy before the click above has
		// actually finished the async transition into edit mode. .peart-finding-save only ever renders
		// while editing.
		chromedp.WaitVisible(`.peart-finding-save`, chromedp.ByQuery),
		chromedp.Evaluate(
			`document.querySelector(".peart-finding-main").contains(document.querySelector(".peart-finding-techniques"))`,
			&isChildOfMain),
		chromedp.Evaluate(`document.querySelector(".peart-finding-main").getBoundingClientRect().right`, &mainRight),
		chromedp.Evaluate(`document.querySelector(".peart-finding-techniques").getBoundingClientRect().right`,
			&techniquesRight),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !isChildOfMain {
		t.Error(".peart-finding-techniques is not contained in .peart-finding-main")
	}
	// A pixel of sub-pixel rounding slack, never a real overflow into the rail.
	if techniquesRight > mainRight+1 {
		t.Errorf("Técnicas own right edge (%.1f) crosses past the content column's own (%.1f)",
			techniquesRight, mainRight)
	}
}

// TestFindingCreateTechniquesIsChildOfMainColumnOverBrowser is the same proof as
// TestFindingTechniquesIsChildOfMainColumnOverBrowser, for the creation screen: task
// EDITOR-ADJUST-5 moved <peart-finding-techniques> from a full-width band rendered before
// <form class="... peart-finding-grid"> entirely into .peart-finding-top, the same wrapper
// finding-editor.js's own _renderEditor already used, inside .peart-finding-main.
func TestFindingCreateTechniquesIsChildOfMainColumnOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var isChildOfMain bool
	var mainRight, techniquesRight float64
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1400, 1000),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(`peart-finding-create .peart-finding-techniques`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector("peart-finding-create .peart-finding-main")
			.contains(document.querySelector("peart-finding-create .peart-finding-techniques"))`, &isChildOfMain),
		chromedp.Evaluate(
			`document.querySelector("peart-finding-create .peart-finding-main").getBoundingClientRect().right`,
			&mainRight),
		chromedp.Evaluate(
			`document.querySelector("peart-finding-create .peart-finding-techniques").getBoundingClientRect().right`,
			&techniquesRight),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !isChildOfMain {
		t.Error("peart-finding-create's own .peart-finding-techniques is not contained in .peart-finding-main")
	}
	if techniquesRight > mainRight+1 {
		t.Errorf("Técnicas own right edge (%.1f) crosses past the content column's own (%.1f)",
			techniquesRight, mainRight)
	}
}

// TestFindingTechniqueChipOmitsFullTitleFromBodyOverBrowser is task EDITOR-ADJUST-5's own required
// proof for the compact chip: the chip's own body carries the code and the step, never the
// technique's full name -- that name is still reachable, in the chip's own title attribute, a
// tooltip away.
func TestFindingTechniqueChipOmitsFullTitleFromBodyOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	findingID, err := app.Store.CreateFindingFromTechnique(
		ctx, app.Demo.EngagementID, app.Demo.AssetID, f.stepID, f.techniqueIDs[0],
		store.FindingInput{AssetID: app.Demo.AssetID, Title: "Compact chip check", Severity: domain.SeverityHigh},
		&app.Demo.Admin.UserID,
	)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}
	technique, err := app.Store.GetTechnique(ctx, f.techniqueIDs[0], "en")
	if err != nil {
		t.Fatalf("GetTechnique: %v", err)
	}
	if technique.Title == "" || technique.ExternalID == "" {
		t.Fatalf("fixture technique has no title/external_id to assert against: %+v", technique)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var chipBodyText, chipTitleAttr string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		ClickWhenStill(`.peart-finding-edit`),
		// Scoped to the editing form. The Techniques card is rendered by the read-only view too, and
		// switching to editing swaps one whole template for another, so lit discards that subtree and
		// builds a new one: the bare selector resolves to the read-only chip, which is gone by the
		// time its text is read -- "No node with given id found", twice in ten runs.
		chromedp.WaitVisible(`.peart-finding-form .peart-finding-tchip`, chromedp.ByQuery),
		chromedp.Text(`.peart-finding-form .peart-finding-tchip`, &chipBodyText, chromedp.ByQuery),
		chromedp.AttributeValue(`.peart-finding-form .peart-finding-tchip`, "title", &chipTitleAttr, nil,
			chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if strings.Contains(chipBodyText, technique.Title) {
		t.Errorf("chip body = %q, want it to not carry the full technique title %q", chipBodyText, technique.Title)
	}
	if !strings.Contains(chipBodyText, technique.ExternalID) {
		t.Errorf("chip body = %q, want it to carry the technique's own code %q", chipBodyText, technique.ExternalID)
	}
	if !strings.Contains(chipBodyText, "·") {
		t.Errorf("chip body = %q, want the step marker \"·\"", chipBodyText)
	}
	if chipTitleAttr != technique.Title {
		t.Errorf("chip title attribute = %q, want the full technique title %q", chipTitleAttr, technique.Title)
	}
}

// TestFindingRemediationDaysInputHasNoSpinnerAppearanceOverBrowser is task EDITOR-ADJUST-5's own
// required proof: the remediation window is still type="number", still editable and still
// submitting a bare number, but the browser's own spinner arrows are hidden by CSS
// (appearance: textfield, mirrored by -moz-appearance).
func TestFindingRemediationDaysInputHasNoSpinnerAppearanceOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	findingID := app.Demo.FindingID[domain.SeverityCritical]

	var inputType, appearance string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		ClickWhenStill(`.peart-finding-edit`),
		chromedp.WaitVisible(`input[name="remediation_due_days"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('input[name="remediation_due_days"]').type`, &inputType),
		chromedp.Evaluate(
			`getComputedStyle(document.querySelector('input[name="remediation_due_days"]')).appearance`,
			&appearance),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if inputType != "number" {
		t.Errorf("remediation_due_days input type = %q, want %q -- still editable, still a bare number", inputType, "number")
	}
	if appearance != "textfield" {
		t.Errorf("remediation_due_days computed appearance = %q, want %q (spinner arrows hidden)", appearance, "textfield")
	}
}
