package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestFindingEditorTechniqueLinksAndComposeTabs is task FINAL-3a's own end-to-end proof, and it
// follows the whole point of multi-linking rather than checking that some markup appeared: a finding
// created from one technique has no tabs, because one technique's text is already its content;
// linking a second one gives every inheritable field a reference tab carrying that technique's own
// current words; copying pulls those words into the editable field, which is the pentester's to keep
// or change; and unlinking takes the tab away without touching a character of what was written.
func TestFindingEditorTechniqueLinksAndComposeTabs(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)

	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	findingID, err := app.Store.CreateFindingFromTechnique(
		ctx, app.Demo.EngagementID, app.Demo.AssetID, f.stepID, f.techniqueIDs[0],
		store.FindingInput{
			AssetID: app.Demo.AssetID, Title: "Composed finding", Severity: domain.SeverityHigh,
			Recommendation: "The pentester's own wording.",
		}, &app.Demo.Admin.UserID,
	)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}

	browserCtx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	// One technique: the editor is exactly what it was, no tabs around any field.
	var tabsWithOneLink int
	if err := chromedp.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-techniques", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-compose-tabs").length`, &tabsWithOneLink),
	); err != nil {
		t.Fatalf("chromedp.Run (open the finding): %v", err)
	}
	if tabsWithOneLink != 0 {
		t.Errorf("compose tab strips with a single linked technique = %d, want none", tabsWithOneLink)
	}

	// Link a second technique through the section's own picker, the way a pentester would. The tabs
	// live around the editable fields, so they exist in edit mode -- in the read-only view the
	// content renders as the report-style preview, which has no fields to compose into.
	var tabsAfterLink int
	var referenceText, recommendationAfterCopy string
	if err := chromedp.Run(browserCtx,
		// The picker's own options come from the engagement's methodology, fetched after the links
		// themselves, so the control exists before it has anything to offer.
		chromedp.Poll(`(() => {
			const select = document.querySelector("select[name='link_technique']");
			return !!select && select.options.length > 1;
		})()`, nil),
		chromedp.Evaluate(`(() => {
			const select = document.querySelector("select[name='link_technique']");
			select.value = select.options[1].value;
			select.dispatchEvent(new Event("change", { bubbles: true }));
		})()`, nil),
		chromedp.Click(`.peart-finding-technique-add button`, chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-finding-technique-list li").length === 2`, nil),
		chromedp.Evaluate(`Array.from(document.querySelectorAll("peart-finding-editor button"))
			.find((b) => b.textContent.trim() === "Edit").click()`, nil),
		chromedp.WaitVisible(`peart-finding-editor textarea[name="recommendation"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-compose-tabs").length`, &tabsAfterLink),
		// One strip per inheritable field is asserted below; here we read the recommendation's own
		// second tab, which is the newly linked technique's reference.
		chromedp.Evaluate(`(() => {
			const strip = document.querySelector("textarea[name='recommendation']")
				.closest(".peart-compose").querySelector(".peart-compose-tabs");
			strip.querySelectorAll("[role='tab']")[1].click();
		})()`, nil),
		// The reference is fetched when the technique is linked, so the panel can be on screen before
		// its text is: the copy button enables itself only once there is something to copy, which is
		// the same fact this needs to wait for.
		chromedp.Poll(`(() => {
			const copy = document.querySelector(".peart-compose-copy");
			return !!copy && !copy.disabled;
		})()`, nil),
		chromedp.Text(`.peart-compose-reference-text`, &referenceText, chromedp.ByQuery),
		chromedp.Click(`.peart-compose-copy`, chromedp.ByQuery),
		chromedp.Value(`peart-finding-editor textarea[name="recommendation"]`, &recommendationAfterCopy,
			chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (compose from the reference tab): %v", err)
	}
	// One strip per inheritable field: title, technical description, recommendation, references.
	if tabsAfterLink != 4 {
		t.Errorf("compose tab strips after linking a second technique = %d, want one per inheritable field",
			tabsAfterLink)
	}
	if strings.TrimSpace(referenceText) == "" {
		t.Fatal("the reference tab shows nothing; it must carry the linked technique's own current text")
	}
	if strings.TrimSpace(recommendationAfterCopy) != strings.TrimSpace(referenceText) {
		t.Errorf("recommendation after copying = %q, want the reference's own text %q",
			recommendationAfterCopy, referenceText)
	}

	// Save, then unlink the primary technique: the promotion happens in the store, and what has to
	// hold here is that the content the pentester composed is not touched by it.
	if err := chromedp.Run(browserCtx,
		chromedp.Evaluate(`Array.from(document.querySelectorAll("peart-finding-editor button"))
			.find((b) => b.textContent.trim() === "Save").click()`, nil),
		chromedp.Sleep(700*time.Millisecond),
	); err != nil {
		t.Fatalf("chromedp.Run (save): %v", err)
	}
	saved, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding after save: %v", err)
	}
	if strings.TrimSpace(saved.Recommendation) != strings.TrimSpace(referenceText) {
		t.Fatalf("saved recommendation = %q, want the composed text %q", saved.Recommendation, referenceText)
	}

	if err := chromedp.Run(browserCtx,
		chromedp.Evaluate(`document.querySelectorAll(".peart-finding-technique-list li button")[0].click()`, nil),
		chromedp.Poll(`document.querySelectorAll(".peart-finding-technique-list li").length === 1`, nil),
		chromedp.Poll(`document.querySelectorAll(".peart-compose-tabs").length === 0`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (unlink the primary technique): %v", err)
	}

	after, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding after unlinking: %v", err)
	}
	if after.Recommendation != saved.Recommendation || after.Title != saved.Title {
		t.Errorf("unlinking the primary technique changed the finding's content:\nbefore=%+v\nafter=%+v",
			saved, after)
	}

	watcher.Assert(t)
}
