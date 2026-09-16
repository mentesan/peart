package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestFindingEditorCvssVectorDisplayHasNoPrefix is task EDITOR-ADJUST-4's own required proof for the
// severity card's own vector readout: the CVSS:x.x/ prefix is redundant next to the card's own
// title and the note right above it, so it is stripped from the DISPLAY only -- the stored and
// submitted value keeps it, which store.GetFinding is what this test reads back to confirm.
func TestFindingEditorCvssVectorDisplayHasNoPrefix(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	vector := "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"
	score := 9.8
	finding, err := app.Store.CreateFinding(ctx, app.Demo.EngagementID, store.FindingInput{
		AssetID: app.Demo.AssetID, Title: "CVSS vector display", Severity: domain.SeverityCritical,
		Class: domain.FindingClassVulnerability, CVSSVector: &vector, CVSSScore: &score,
	}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var vectorText string
	if err := chromedp.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+finding.ID),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.Click(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-finding-cvss-vector`, chromedp.ByQuery),
		chromedp.Text(`.peart-finding-cvss-vector`, &vectorText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	vectorText = strings.TrimSpace(vectorText)
	if strings.HasPrefix(vectorText, "CVSS:") {
		t.Errorf("displayed vector = %q, want the CVSS:x.x/ prefix stripped", vectorText)
	}
	if !strings.Contains(vectorText, "AV:N/AC:L") {
		t.Errorf("displayed vector = %q, want the rest of the vector intact", vectorText)
	}

	stored, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, finding.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if stored.CVSSVector == nil || *stored.CVSSVector != vector {
		t.Errorf("stored CVSSVector = %v, want the full %q -- display-only stripping must never reach storage",
			stored.CVSSVector, vector)
	}
}

// TestFindingRailDispositionLabelsAndOrder is task EDITOR-ADJUST-4's own required proof for the
// disposition card: the mockup's own labels (Status, not Verification; Publication, not the shared
// findingsList.stateLabel "State") in the mockup's own order -- Status, remediation window,
// Publication, Class last.
func TestFindingRailDispositionLabelsAndOrder(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	findingID := app.Demo.FindingID[domain.SeverityCritical]

	var labels []string
	if err := chromedp.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.Click(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-finding-save`, chromedp.ByQuery),
		chromedp.Evaluate(`Array.from(
			document.querySelectorAll('.peart-finding-rail .peart-card-row .peart-card-row-meta')
		).map((el) => el.textContent.trim())`, &labels),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	// The severity card's own row ("CVSS") comes first in document order, ahead of the disposition
	// card this test is actually about; the four rows after it are Status/Due/Publication/Class.
	if len(labels) < 5 {
		t.Fatalf("rail row labels = %v, want at least 5 (CVSS + the four disposition rows)", labels)
	}
	disposition := labels[len(labels)-4:]
	want := []string{"Status", "Due", "Publication", "Class"}
	for i, w := range want {
		if !strings.HasPrefix(disposition[i], w) {
			t.Errorf("disposition row %d = %q, want it to start with %q (order: %v)", i, disposition[i], w, disposition)
		}
	}
}

// TestFindingRailMappingsCardHasNoLiveLegend is task EDITOR-ADJUST-4's own required proof: the
// caption under the mapping chips ("live, from the linked techniques...") is gone, the chips
// themselves are not -- created from a real technique so the card actually has mappings to show,
// not the empty state.
func TestFindingRailMappingsCardHasNoLiveLegend(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	findingID, err := app.Store.CreateFindingFromTechnique(
		ctx, app.Demo.EngagementID, app.Demo.AssetID, f.stepID, f.techniqueIDs[0],
		store.FindingInput{AssetID: app.Demo.AssetID, Title: "Mappings legend check", Severity: domain.SeverityHigh},
		&app.Demo.Admin.UserID,
	)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	var chipCount int
	var legendPresent bool
	if err := chromedp.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.Click(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-finding-mapping-chip`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-finding-mapping-chip").length`, &chipCount),
		chromedp.Evaluate(`document.querySelector(".peart-finding-mappings-live") !== null`, &legendPresent),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if chipCount == 0 {
		t.Fatal("no mapping chips rendered, want at least one from the technique's own catalogue mapping")
	}
	if legendPresent {
		t.Error("the 'live, from the linked techniques' legend is still present under the mapping chips")
	}
}

// TestFindingTechniqueAddPickerContainedInCard is task EDITOR-ADJUST-4's own required proof for the
// picker containment fix: opened, the select's own right edge must not cross past the Techniques
// card's own right edge -- the exact "estoura a largura e invade o card de Severidade" reported.
func TestFindingTechniqueAddPickerContainedInCard(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	findingID := app.Demo.FindingID[domain.SeverityCritical]

	var cardRight, selectRight float64
	if err := chromedp.Run(ctxB,
		chromedp.EmulateViewport(1400, 1000),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.Click(`.peart-finding-edit`, chromedp.ByQuery),
		// Scoped to the editing form, and clicked only once still. The Techniques card is rendered by
		// the read-only view too, so the bare toggle selector is already satisfied in the layout this
		// test is leaving -- measured at y=441 there against y=213 once editing, which sent the click
		// two hundred pixels past the button and left the picker closed for the full deadline.
		ClickWhenStill(`.peart-finding-form .peart-finding-technique-add-toggle`),
		chromedp.WaitVisible(`.peart-finding-technique-add select`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-finding-techniques").getBoundingClientRect().right`,
			&cardRight),
		chromedp.Evaluate(`document.querySelector(".peart-finding-technique-add select").getBoundingClientRect().right`,
			&selectRight),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	// A pixel of sub-pixel rounding slack, never a real overflow.
	if selectRight > cardRight+1 {
		t.Errorf("add-technique select's own right edge (%.1f) crosses past the Techniques card's own (%.1f)",
			selectRight, cardRight)
	}
}

// TestFindingDrawerActionsLiveInRealFooter is task EDITOR-ADJUST-4's own required proof that the
// action buttons moved out of the scrolling body and into the drawer's own real .peart-drawer-foot,
// for both the read-only view and the editing one.
func TestFindingDrawerActionsLiveInRealFooter(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	findingID := app.Demo.FindingID[domain.SeverityCritical]

	var editInFoot, editInBody bool
	var saveInFoot, saveInBody bool
	if err := chromedp.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-drawer-foot .peart-finding-edit") !== null`, &editInFoot),
		chromedp.Evaluate(`document.querySelector(".peart-drawer-body .peart-finding-edit") !== null`, &editInBody),
		chromedp.Click(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-finding-save`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-drawer-foot .peart-finding-save") !== null`, &saveInFoot),
		chromedp.Evaluate(`document.querySelector(".peart-drawer-body .peart-finding-save") !== null`, &saveInBody),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !editInFoot {
		t.Error("Edit button not found in .peart-drawer-foot")
	}
	if editInBody {
		t.Error("Edit button found inside .peart-drawer-body, want it only in the footer")
	}
	if !saveInFoot {
		t.Error("Save button not found in .peart-drawer-foot")
	}
	if saveInBody {
		t.Error("Save button found inside .peart-drawer-body, want it only in the footer")
	}
}

// TestFindingRailDraftBadgeCarriesWarningClass is task EDITOR-ADJUST-4's own required proof for the
// draft publication badge: the translucent amber wash (.peart-status-badge--draft), not the neutral
// gray every other read-only status row still gets.
func TestFindingRailDraftBadgeCarriesWarningClass(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	findingID := app.Demo.FindingID[domain.SeverityCritical]

	var draftBadgeClass string
	if err := chromedp.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.Click(`.peart-finding-edit`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-status-badge--draft`, chromedp.ByQuery),
		chromedp.AttributeValue(`.peart-status-badge--draft`, "class", &draftBadgeClass, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(draftBadgeClass, "peart-status-badge--draft") {
		t.Errorf("draft publication badge class = %q, want peart-status-badge--draft", draftBadgeClass)
	}
}
