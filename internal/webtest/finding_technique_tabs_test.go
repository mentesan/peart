// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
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

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	// One technique: the editor is exactly what it was, no tabs around any field.
	var tabsWithOneLink int
	if err := browserrun.Run(browserCtx,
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
	var referenceText, recommendationAfterCopy, referenceProblem string
	// Step by step, each named: this sequence is long, and a timeout inside one chromedp.Run reported
	// only that the whole thing expired -- which is how it arrived from the gate, naming nothing (task
	// BROWSER-WAITS-MATCH-ASSERTIONS).
	RunSteps(browserCtx, t,
		// The picker is behind its own dashed button since task MULTILINK-CREATE -- what has to be
		// present before a finding exists is the affordance, not a select nobody asked for yet.
		Step{"the picker's own button appears",
			chromedp.WaitVisible(".peart-finding-technique-add-toggle", chromedp.ByQuery)},
		Step{"open the picker", ClickWhenStill(".peart-finding-technique-add-toggle")},
		// The options come from the engagement's own methodology, so the control can exist a beat
		// before it has anything to offer.
		Step{"the picker offers the engagement's own pairs", chromedp.Poll(`(() => {
			const select = document.querySelector("select[name='link_technique']");
			return !!select && select.options.length > 1;
		})()`, nil)},
		Step{"choose the second technique", chromedp.Evaluate(`(() => {
			const select = document.querySelector("select[name='link_technique']");
			select.value = select.options[1].value;
			select.dispatchEvent(new Event("change", { bubbles: true }));
		})()`, nil)},
		Step{"link it", ClickWhenStill(`.peart-finding-technique-add button`)},
		Step{"the finding lists two techniques",
			chromedp.Poll(`document.querySelectorAll(".peart-finding-technique-list li").length === 2`, nil)},
		// Task EDITOR-ADJUST-4 moved the actions into the drawer's own real footer
		// (.peart-drawer-foot), a sibling of peart-finding-editor rather than a descendant of it, so
		// the click has to reach past the editor element to find them.
		Step{"enter edit mode", ClickWhenStill(".peart-drawer-foot .peart-finding-edit")},
		Step{"the editable fields are on screen",
			chromedp.WaitVisible(`peart-finding-editor textarea[name="recommendation"]`, chromedp.ByQuery)},
		Step{"count the tab strips",
			chromedp.Evaluate(`document.querySelectorAll(".peart-compose-tabs").length`, &tabsAfterLink)},
		// One strip per inheritable field is asserted below; here we read the recommendation's own
		// second tab, which is the newly linked technique's reference.
		// By id (the editor's own compose-<finding>-<field>-<tab>), so every step below says which field
		// it acts on. Measured, so the comment does not claim more: today only the open tab's panel is
		// rendered, so the shared classes would resolve to the same node -- the ids are precision for
		// the reader and for the day a second panel is open, not the fix for anything.
		Step{"open the recommendation's reference tab",
			ClickWhenStill(`#compose-` + findingID + `-recommendation-1`)},
		// The reference is fetched when the technique is linked, so the panel can be on screen before
		// its text is: the copy button enables itself only once there is something to copy, which is
		// the same fact this needs to wait for.
		//
		// Bounded and read back rather than polled to the context's deadline: this is the step that
		// expired on the gate, and "a function never became true" says nothing about why. What comes
		// back names which technique was linked, which references the editor holds, and what the panel
		// is showing, which is what a reader needs to tell a slow fetch from one that failed and was
		// swallowed (finding-editor.js's own _loadReference catches and leaves the panel loading).
		Step{"the reference text arrives", chromedp.Evaluate(`(async () => {
			// Scoped to the recommendation's own panel, by id, for the same reason the tab click above is.
			const block = () => document.querySelector("#compose-panel-`+findingID+`-recommendation-1");
			const ready = () => {
				const copy = block()?.querySelector(".peart-compose-copy");
				return !!copy && !copy.disabled;
			};
			const deadline = Date.now() + 10000;
			while (!ready() && Date.now() < deadline) {
				await new Promise((r) => setTimeout(r, 50));
			}
			if (ready()) return "";
			const editor = document.querySelector("peart-finding-editor");
			return JSON.stringify({
				links: (editor?._links ?? []).map((l) => l.technique_id),
				referencesLoaded: Array.from(editor?._references?.keys() ?? []),
				editing: editor?._editing,
				panelText: block()?.querySelector(".peart-compose-reference-text")?.textContent?.trim() ?? null,
			});
		})()`, &referenceProblem, awaitPromise)},
		Step{"read the reference", chromedp.Evaluate(`document.querySelector(
			"#compose-panel-`+findingID+`-recommendation-1 .peart-compose-reference-text").textContent.trim()`,
			&referenceText)},
		Step{"copy it into the finding's own field",
			ClickWhenStill(`#compose-panel-` + findingID + `-recommendation-1 .peart-compose-copy`)},
		// _copyToPrimary does two things from one handler: it writes the field and it selects the
		// finding's own tab back. The selection is the effect to wait for; the field's text is what
		// the assertion compares, and waiting for that would be waiting for the answer.
		// What was measured, corrected by task CLICK-LANDS-ON-ITS-TARGET. In page the window exists: the
		// field still reads "" in the same tick as the click and carries the reference only after the
		// update. From here it does not: read right after this very ClickWhenStill, the field already
		// held the reference's full text on both sides of a frame, because the reply to the click only
		// comes back once the JS stack empties, and that drains the render. The wait stays: it is free,
		// and still right the day the copy waits on a request.
		Step{"the finding's own tab is selected again",
			chromedp.WaitReady(`#compose-`+findingID+`-recommendation-0[aria-selected="true"]`, chromedp.ByQuery)},
		Step{"read the field after the copy", chromedp.Value(`peart-finding-editor textarea[name="recommendation"]`,
			&recommendationAfterCopy, chromedp.ByQuery)},
	)
	if referenceProblem != "" {
		t.Fatalf("the linked technique's own reference never became copyable: %s", referenceProblem)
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
	if err := browserrun.Run(browserCtx,
		ClickWhenStill(".peart-drawer-foot .peart-finding-save"),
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

	if err := browserrun.Run(browserCtx,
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

// TestFindingTechniquesVisibleWhileCreatingOverBrowser is task EDITOR-REDESIGN's own answer to the
// reported "o multivínculo não é descobrível na interface": the section that says which techniques a
// finding covers used to be a private part of the editor, so it existed while editing an existing
// finding and nowhere else -- least of all in the cockpit's own create-from-technique, where the
// finding is linked the moment it exists and the screen said nothing about it.
//
// One element now, mounted by both surfaces. This drives the creation path from the cockpit and
// asserts three things it could not assert before: the section is there before the finding exists, it
// names the technique the creation was seeded from, and once the finding is created the same section
// on the editor shows that technique as the primary link.
func TestFindingTechniquesVisibleWhileCreatingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	target := f.techniqueIDs[0]

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	const section = `dialog.peart-drawer--finding[open] peart-finding-techniques`
	var seedText, primaryBadge string
	var originTestCaseInPrimary int
	var fieldOrder []string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(cockpitTechniqueRowSelector(target), chromedp.ByQuery),
		ClickWhenStill(cockpitTechniqueRowSelector(target)),
		chromedp.WaitVisible(".peart-cockpit-finding-open", chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-finding-open"),
		// The chip is rendered before the technique's own name has been read back, so this waits for
		// the name rather than for the element -- the same distinction the cockpit's own prefill test
		// makes, and for the same reason. .peart-finding-tchip-code, not .peart-report-chip: task
		// EDITOR-ADJUST-5's compact chip carries only the code in its own class now.
		chromedp.Poll(`document.querySelector("`+section+` .peart-finding-tchip-code")?.textContent.includes("TECH-")`, nil),
		chromedp.Text(section, &seedText, chromedp.ByQuery),
		chromedp.Text(section+" .peart-finding-tchip-star", &primaryBadge, chromedp.ByQuery),
		// The optional framework test case is not in the primary block any more, which is the other
		// half of the same report: a field reading "not tied to a methodology step" beside a finding
		// that is tied to a technique read as a contradiction.
		chromedp.Evaluate(
			`document.querySelectorAll('.peart-primary-fields-flex select[name="origin_test_case_id"]').length`,
			&originTestCaseInPrimary),
		// The four always-visible content fields, in the order task EDITOR-REDESIGN fixed: what was
		// found, what it means, the risk, what to do about it.
		chromedp.Evaluate(`Array.from(
			document.querySelectorAll('.peart-primary-fields-flex textarea[name]')
		).map((el) => el.name).filter((name) => ["technical_description", "executive_summary", "risk",
			"recommendation"].includes(name))`, &fieldOrder),
	); err != nil {
		t.Fatalf("chromedp.Run (create from the cockpit): %v", err)
	}
	watcher.Assert(t)

	technique, err := app.Store.GetTechnique(ctx, target, "en")
	if err != nil {
		t.Fatalf("GetTechnique: %v", err)
	}
	if !strings.Contains(seedText, technique.ExternalID) {
		t.Errorf("techniques section while creating = %q, want it to name the seeded technique %q",
			seedText, technique.ExternalID)
	}
	if strings.TrimSpace(primaryBadge) == "" {
		t.Error("the seeded technique carries no primary badge; the section must say it is the primary one")
	}
	if originTestCaseInPrimary != 0 {
		t.Errorf("origin_test_case_id still renders in the primary block (%d times); it belongs with the extra fields",
			originTestCaseInPrimary)
	}
	wantOrder := []string{"technical_description", "executive_summary", "risk", "recommendation"}
	if len(fieldOrder) != len(wantOrder) {
		t.Fatalf("primary content fields = %v, want exactly %v", fieldOrder, wantOrder)
	}
	for i := range wantOrder {
		if fieldOrder[i] != wantOrder[i] {
			t.Errorf("primary content field %d = %q, want %q (order fixed by EDITOR-REDESIGN)",
				i, fieldOrder[i], wantOrder[i])
		}
	}
}

// TestFindingCreateRendersTheSharedRail is task EDITOR-RAIL-UNIFY's own acceptance line: the creation
// screen and the editor draw the same rail, from the same functions.
//
// It asserts what was actually missing on the new-finding screen -- the mappings card, the evidence
// card, and the disposition's publication and verification rows -- rather than that some markup
// exists: those three were absent precisely because that rail was a hand-mirrored copy that had
// fallen behind. It also pins the two controls the mockup asked for, both of which have to carry
// their colour through a class since this product's CSP forbids an inline style.
func TestFindingCreateRendersTheSharedRailOverBrowser(t *testing.T) {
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

	const create = "dialog.peart-drawer--finding[open] peart-finding-create"
	var hasMappings, hasEvidence, hasPublication, hasVerification bool
	var activePillClass, submittedSeverity string
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(cockpitTechniqueRowSelector(f.techniqueIDs[0]), chromedp.ByQuery),
		ClickWhenStill(cockpitTechniqueRowSelector(f.techniqueIDs[0])),
		chromedp.WaitVisible(".peart-cockpit-finding-open", chromedp.ByQuery),
		ClickWhenStill(".peart-cockpit-finding-open"),
		chromedp.WaitVisible(create+" .peart-finding-rail", chromedp.ByQuery),
		// Seeded from a technique, so the mappings card has that technique's own mappings to show.
		chromedp.Poll(`document.querySelectorAll("`+create+` .peart-finding-mapping-chip").length > 0`, nil),
		chromedp.Evaluate(`!!document.querySelector("`+create+` .peart-finding-mapping-chip")`, &hasMappings),
		chromedp.Evaluate(`!!document.querySelector("`+create+` .peart-finding-evidence-card .peart-evidence-paste-zone")`,
			&hasEvidence),
		chromedp.Evaluate(`Array.from(document.querySelectorAll("`+create+` .peart-card-row-meta"))
			.some((el) => el.textContent.trim() === "Publication")`, &hasPublication),
		chromedp.Evaluate(`Array.from(document.querySelectorAll("`+create+` .peart-card-row-meta"))
			.some((el) => el.textContent.trim() === "Status")`, &hasVerification),
		PickSeverity(create, "high"),
		chromedp.Evaluate(`document.querySelector("`+create+` .peart-sevpick-btn[aria-checked='true']").className`,
			&activePillClass),
		chromedp.Evaluate(`document.querySelector('`+create+` .peart-sevpick input[name="severity"]').value`,
			&submittedSeverity),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !hasMappings {
		t.Error("the creation rail has no mappings card; it renders the shared one now")
	}
	if !hasEvidence {
		t.Error("the creation rail has no evidence card")
	}
	if !hasPublication || !hasVerification {
		t.Errorf("disposition rows: publication=%v status=%v, want both -- the old creation rail had neither",
			hasPublication, hasVerification)
	}
	if !strings.Contains(activePillClass, "peart-sevpick-btn--high") || !strings.Contains(activePillClass, "is-on") {
		t.Errorf("active severity pill class = %q, want the high pill marked on: the colour rides a class",
			activePillClass)
	}
	if submittedSeverity != "high" {
		t.Errorf("hidden severity input = %q, want %q: the pills changed the control, not the submission",
			submittedSeverity, "high")
	}
}

// TestFindingCreateLinksASecondTechniqueBeforeSavingOverBrowser is task MULTILINK-CREATE's own proof,
// for something reported three times: on the new-finding screen there was no way to link a second
// technique.
//
// It was not a layout problem. The pairs a link may name were loaded from inside the link list, which
// only ran once a finding existed, and the picker rendered only when there were pairs -- so on a
// screen whose finding does not exist yet, the control was absent, and whether it ever appeared
// depended on some unrelated gesture (blurring the title, pasting a screenshot) having produced a
// draft by accident.
//
// So this drives exactly that: open the creation drawer, touch nothing else, and link. The affordance
// has to be there with no finding behind it, using it has to bring the finding into being, and the
// seeded technique has to stay the primary one with the newly linked one after it.
func TestFindingCreateLinksASecondTechniqueBeforeSavingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()
	f := setupCockpitFixture(t, app)
	if err := app.Store.BindEngagementMethodology(ctx, app.Demo.EngagementID, f.methodologyID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}
	seeded := f.techniqueIDs[0]

	ctxB, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctxB, cancel = context.WithTimeout(ctxB, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctxB, t)

	const create = "dialog.peart-drawer--finding[open] peart-finding-create"
	var toggleBeforeAnyDraft bool
	if err := browserrun.Run(ctxB,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(cockpitTechniqueRowSelector(seeded), chromedp.ByQuery),
		ClickWhenStill(cockpitTechniqueRowSelector(seeded)),
		// The button sits under this technique's own findings list, which is still loading when the
		// button first becomes visible: it moves down as the list fills in, and a click read from the
		// earlier position lands on nothing, leaving the drawer shut for the full deadline.
		ClickWhenStill(".peart-cockpit-finding-open"),
		chromedp.WaitVisible(create+" peart-finding-techniques", chromedp.ByQuery),
		// Nothing has been typed, pasted or blurred, so no draft exists: the element's own finding-id
		// is still empty and the affordance still has to be there.
		chromedp.Poll(`!!document.querySelector("`+create+` .peart-finding-technique-add-toggle")`, nil),
		chromedp.Evaluate(`document.querySelector("`+create+` peart-finding-techniques").findingId === ""`,
			&toggleBeforeAnyDraft),
		ClickWhenStill(create+" .peart-finding-technique-add-toggle"),
		chromedp.Poll(`(() => {
			const select = document.querySelector("`+create+` select[name='link_technique']");
			return !!select && select.options.length > 1;
		})()`, nil),
		chromedp.Evaluate(`(() => {
			const select = document.querySelector("`+create+` select[name='link_technique']");
			select.value = select.options[1].value;
			select.dispatchEvent(new Event("change", { bubbles: true }));
		})()`, nil),
		ClickWhenStill(create+" .peart-finding-technique-add button"),
		chromedp.Poll(`document.querySelectorAll("`+create+` .peart-finding-technique-list li").length === 2`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !toggleBeforeAnyDraft {
		t.Error("the creation form already had a draft finding; this test means to link without one")
	}

	// The link went through the server, on a finding the link itself created.
	findings, err := app.Store.ListFindings(ctx, app.Demo.EngagementID, store.FindingFilter{}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	var draftID string
	for _, finding := range findings {
		if finding.AssetID == app.Demo.AssetID && finding.OriginTechniqueID != nil && *finding.OriginTechniqueID == seeded {
			draftID = finding.ID
		}
	}
	if draftID == "" {
		t.Fatal("no finding was created by linking a technique")
	}
	links, err := app.Store.ListFindingTechniques(ctx, draftID)
	if err != nil {
		t.Fatalf("ListFindingTechniques: %v", err)
	}
	if len(links) != 2 {
		t.Fatalf("links = %+v, want the seeded technique plus the one just linked", links)
	}
	if links[0].TechniqueID != seeded {
		t.Errorf("primary link = %q, want the seeded technique %q: creating from a technique links it first",
			links[0].TechniqueID, seeded)
	}
	if links[1].TechniqueID == seeded {
		t.Errorf("second link = %q, want a different technique from the seeded one", links[1].TechniqueID)
	}
}
