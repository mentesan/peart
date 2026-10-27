// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
)

// evidenceHeadingToggle is the evidence section's heading control (task EVIDENCE-HEADING-DISCLOSURE):
// the one place that shows whether the section is open and changes it.
const evidenceHeadingToggle = "peart-evidence-annotator .peart-evidence-heading-toggle"

// rerenderEditor makes the editor render once more, after any paste still uploading has settled,
// and waits for the annotator to finish rendering too. A host that pushed its own idea of the
// section's state down on every render -- as the editor did before this task -- would close the
// section again during exactly this render, so a reading taken without it cannot tell a reveal that
// holds from one about to be undone.
func rerenderEditor() chromedp.Action {
	return chromedp.Tasks{
		WaitFor("any paste still uploading to settle", `(() => {
			const editor = document.querySelector("peart-finding-editor");
			return {
				done: !!editor && !editor._evidencePasteUploading,
				seen: {editor: !!editor, uploading: editor ? editor._evidencePasteUploading : null},
			};
		})()`),
		chromedp.Evaluate(`(async () => {
			const editor = document.querySelector("peart-finding-editor");
			editor.requestUpdate();
			await editor.updateComplete;
			await document.querySelector("peart-evidence-annotator").updateComplete;
			return true;
		})()`, nil, awaitPromise),
	}
}

// evidenceSectionExpr reads the section as the pentester sees it: the heading's own state, whether
// the item list is there, how many evidence headings the page draws outside the rail's cards, and
// whether any show/hide toggle button is left anywhere.
const evidenceSectionExpr = `(() => {
	const toggle = document.querySelector("` + evidenceHeadingToggle + `");
	const label = toggle ? toggle.textContent.trim() : "";
	const headings = Array.from(document.querySelectorAll("h3"))
		.filter((h) => !h.closest(".peart-card-head") && h.textContent.trim() === label);
	return {
		expanded: toggle ? toggle.getAttribute("aria-expanded") : null,
		items: document.querySelectorAll("peart-evidence-annotator .peart-evidence-item").length,
		headings: headings.length,
		headingInsideAnnotator: headings.length === 1 && !!headings[0].closest("peart-evidence-annotator"),
		oldToggles: document.querySelectorAll(".peart-evidence-toggle-hidden").length,
	};
})()`

type evidenceSection struct {
	Expanded               *string `json:"expanded"`
	Items                  int     `json:"items"`
	Headings               int     `json:"headings"`
	HeadingInsideAnnotator bool    `json:"headingInsideAnnotator"`
	OldToggles             int     `json:"oldToggles"`
}

func (s evidenceSection) expanded() string {
	if s.Expanded == nil {
		return "<no heading control>"
	}
	return *s.Expanded
}

// headingExpanded waits for the heading's aria-expanded to read want and then reads it back into
// out. A state that never arrives is reported by what the heading says, which is why the read stays
// a read: the assertions compare the attribute's text, and a wait alone would take it with it.
func headingExpanded(want string, out *string) chromedp.Action {
	read := fmt.Sprintf(`(document.querySelector(%q)?.getAttribute("aria-expanded") ?? "<no heading control>")`,
		evidenceHeadingToggle)
	return chromedp.Tasks{
		WaitFor(fmt.Sprintf("the evidence heading to read aria-expanded=%q", want), `(() => {
			const expanded = `+read+`;
			return {done: expanded === `+fmt.Sprintf("%q", want)+`, seen: {expanded: expanded}};
		})()`),
		chromedp.Evaluate(read, out),
	}
}

// evidenceSectionSettled waits for the one reading the assertions judge: the heading's own state and
// the number of items listed, together, as a single signal.
//
// Together is the whole point, and it is docs/browser-test-conventions.md's first section applied to
// a test that was breaking it. The two facts do not arrive at the same moment: aria-expanded is local
// state the component flips on click, while an item depends on the evidence request coming back and
// on a render after it. Waiting for the attribute and then reading the count is waiting for one
// signal and asserting about another, and it read zero items once in eighty-nine gate runs, on the
// finding_drawer host, in 2.59s -- not a timeout, a reading taken a microtask too early.
//
// WaitFor rather than an in-page poll returning its last look, so an expiry arrives in the shape the
// rest of this suite uses: bounded by waitHelperLimit and naming the whole section reading it last
// saw, which is what turns a red into a diagnosis.
func evidenceSectionSettled(what, wantExpanded string, wantItems int) chromedp.Action {
	return WaitFor(what, fmt.Sprintf(`((() => {
		const s = %s;
		return { done: s.expanded === %q && s.items === %d, seen: s };
	})())`, evidenceSectionExpr, wantExpanded, wantItems))
}

// TestEvidenceHeadingTogglesTheSectionOnEachHost covers the heading as the section's control on both
// places a finding is read: the findings screen's docked pane and the drawer finding.html opens. Each
// host mounts the section closed, with evidence attached, so "closed" is the host's choice and not an
// empty list; clicking the heading opens it and clicking again closes it, aria-expanded following.
//
// The same reading counts the evidence headings the page draws outside the rail's cards -- one, and
// inside the annotator, now that neither host draws its own -- and the old show/hide buttons, which
// must be gone.
func TestEvidenceHeadingTogglesTheSectionOnEachHost(t *testing.T) {
	RequireChrome(t)

	tests := []struct {
		name string
		open func(t *testing.T, app *App, findingID string) chromedp.Tasks
	}{
		{
			name: "findings screen pane",
			open: func(t *testing.T, app *App, findingID string) chromedp.Tasks {
				return chromedp.Tasks{
					chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID),
					chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
					clickFindingRow(t, app, findingID),
				}
			},
		},
		{
			name: "finding drawer",
			open: func(_ *testing.T, app *App, findingID string) chromedp.Tasks {
				return chromedp.Tasks{chromedp.Navigate(app.BaseURL() + "/finding.html?id=" + findingID)}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := New(t)
			findingID := app.Demo.FindingID[domain.SeverityHigh]
			app.SeedEvidence(t, findingID, "first.png", 10, 10)

			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()
			watcher := NewWatcher(ctx, t)

			var mounted, opened, closed evidenceSection
			if err := browserrun.Run(ctx,
				LoginAs(app.BaseURL(), app.Demo.Admin),
				tt.open(t, app, findingID),
				chromedp.WaitVisible(evidenceHeadingToggle, chromedp.ByQuery),
				chromedp.Evaluate(`document.querySelector("peart-evidence-annotator").updateComplete.then(() => true)`,
					nil, awaitPromise),
				chromedp.Evaluate(evidenceSectionExpr, &mounted),
				ClickWhenStill(evidenceHeadingToggle),
				evidenceSectionSettled("the section open with its one item listed", "true", 1),
				chromedp.Evaluate(evidenceSectionExpr, &opened),
				ClickWhenStill(evidenceHeadingToggle),
				// The close pair had the same shape and gets the same fix. Its gap is narrower, since
				// nothing has to come back from the server to make an item disappear, but narrower is
				// not absent and the two sides of a toggle are not worth reasoning about separately.
				evidenceSectionSettled("the section closed with no item listed", "false", 0),
				chromedp.Evaluate(evidenceSectionExpr, &closed),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			watcher.Assert(t)

			if mounted.expanded() != "false" || mounted.Items != 0 {
				t.Errorf("on mount the section is expanded=%s with %d items listed, want closed with none: the "+
					"host mounts it closed", mounted.expanded(), mounted.Items)
			}
			if mounted.Headings != 1 || !mounted.HeadingInsideAnnotator {
				t.Errorf("%d evidence headings outside the rail cards (inside the annotator: %v), want exactly "+
					"one, the annotator's", mounted.Headings, mounted.HeadingInsideAnnotator)
			}
			if mounted.OldToggles != 0 {
				t.Errorf("%d show/hide toggle buttons left on the page, want none", mounted.OldToggles)
			}
			// Read from the same struct the wait settled on, rather than from a second reading of
			// aria-expanded taken separately: one source for one fact. The demand is unchanged --
			// exactly one item with the section open, none with it closed.
			if opened.expanded() != "true" || opened.Items != 1 {
				t.Errorf("after clicking the heading aria-expanded=%s with %d items listed, want true with the "+
					"one attached", opened.expanded(), opened.Items)
			}
			if closed.expanded() != "false" || closed.Items != 0 {
				t.Errorf("after clicking the heading again aria-expanded=%s with %d items listed, want false "+
					"with none", closed.expanded(), closed.Items)
			}
		})
	}
}

// focusBeforeHeadingExpr focuses whatever the browser's own tab order puts right before the heading
// control, inside the same dialog, and says what it focused. Tab is then pressed for real, so the
// heading has to be reachable by the keyboard itself: a tabindex attribute read off the element would
// be satisfied by a control nothing can actually tab to.
const focusBeforeHeadingExpr = `(() => {
	const toggle = document.querySelector("` + evidenceHeadingToggle + `");
	const scope = toggle.closest("dialog") ?? document;
	const candidates = Array.from(scope.querySelectorAll("a[href], button, input, select, textarea, [tabindex]"))
		.filter((el) => el !== toggle && !el.disabled && el.tabIndex >= 0 && el.getClientRects().length > 0)
		.filter((el) => el.compareDocumentPosition(toggle) & Node.DOCUMENT_POSITION_FOLLOWING);
	const previous = candidates[candidates.length - 1];
	if (!previous) return "nothing before the heading";
	previous.focus();
	return document.activeElement === previous ? "" : "could not focus " + previous.outerHTML.slice(0, 80);
})()`

const headingHasFocusExpr = `document.activeElement === document.querySelector("` + evidenceHeadingToggle + `")`

// TestEvidenceHeadingWorksFromTheKeyboard is the disclosure's keyboard contract, exercised with real
// key presses: Tab reaches the heading from the control before it, Enter opens the section, Space
// closes it.
func TestEvidenceHeadingWorksFromTheKeyboard(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID[domain.SeverityHigh]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var focusProblem, afterEnter, afterSpace string
	var focusedByTab bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(evidenceHeadingToggle, chromedp.ByQuery),
		chromedp.Evaluate(focusBeforeHeadingExpr, &focusProblem),
		chromedp.KeyEvent(kb.Tab),
		// No wait, on purpose. Focus is moved by the browser while it dispatches the key, before the
		// reply to this command comes back, and nothing renders in between: reading both sides of a
		// frame right here gave {"immediately":true,"afterRender":true}. A wait would only turn "Tab
		// never reached the heading" into a mute timeout.
		chromedp.Evaluate(headingHasFocusExpr, &focusedByTab),
		chromedp.KeyEvent(kb.Enter),
		headingExpanded("true", &afterEnter),
		chromedp.KeyEvent(" "),
		headingExpanded("false", &afterSpace),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if focusProblem != "" {
		t.Fatalf("could not place focus before the heading: %s", focusProblem)
	}
	if !focusedByTab {
		t.Fatal("Tab from the control before the heading did not land on the heading control")
	}
	if afterEnter != "true" {
		t.Errorf("after Enter on the heading aria-expanded=%s, want true", afterEnter)
	}
	if afterSpace != "false" {
		t.Errorf("after Space on the heading aria-expanded=%s, want false", afterSpace)
	}
}

// railShortcutExpr reads the rail card's shortcut to the section: its label, and whether it carries
// aria-expanded -- which a control holding no state must not.
const railShortcutExpr = `(() => {
	const button = document.querySelector("peart-finding-editor .peart-evidence-go-to");
	return button ? { label: button.textContent.trim(), hasExpanded: button.hasAttribute("aria-expanded") } : null;
})()`

type railShortcut struct {
	Label       string `json:"label"`
	HasExpanded bool   `json:"hasExpanded"`
}

// TestRailShortcutTakesThePentesterToTheSection covers the rail card's button once it stopped being a
// second show/hide control: it holds no state, so its label is the same before and after and it has
// no aria-expanded, and pressing it opens the closed section and puts focus on its heading. The label
// is read again after the editor renders once more, so a label computed from the section's state on
// render would be caught changing.
func TestRailShortcutTakesThePentesterToTheSection(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID[domain.SeverityHigh]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var before, after *railShortcut
	var expandedBefore, expandedAfter string
	var headingFocused bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible("peart-finding-editor .peart-evidence-go-to", chromedp.ByQuery),
		chromedp.Evaluate(railShortcutExpr, &before),
		chromedp.AttributeValue(evidenceHeadingToggle, "aria-expanded", &expandedBefore, nil),
		ClickWhenStill("peart-finding-editor .peart-evidence-go-to"),
		headingExpanded("true", &expandedAfter),
		rerenderEditor(),
		chromedp.Evaluate(headingHasFocusExpr, &headingFocused),
		chromedp.Evaluate(railShortcutExpr, &after),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if before == nil || after == nil {
		t.Fatal("the rail card has no shortcut to the evidence section")
	}
	if expandedBefore != "false" {
		t.Fatalf("the section is expanded=%s before the shortcut, want closed: opening it would prove nothing",
			expandedBefore)
	}
	if before.HasExpanded || after.HasExpanded {
		t.Errorf("the shortcut carries aria-expanded (before %v, after %v), want none: it controls no state",
			before.HasExpanded, after.HasExpanded)
	}
	if before.Label != after.Label {
		t.Errorf("the shortcut's label went from %q to %q, want it fixed", before.Label, after.Label)
	}
	if expandedAfter != "true" {
		t.Errorf("after the shortcut the section is expanded=%s, want true", expandedAfter)
	}
	if !headingFocused {
		t.Error("after the shortcut focus is not on the section's heading")
	}
}

// TestPastingAScreenshotRevealsAClosedSection covers the reveal a successful paste does: read closed
// before, open after, and still open once the editor has rendered again -- the render in which a
// host pushing its own state down would have closed it.
func TestPastingAScreenshotRevealsAClosedSection(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID[domain.SeverityHigh]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var expandedBefore string
	var after evidenceSection
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-evidence-paste-zone", chromedp.ByQuery),
		chromedp.AttributeValue(evidenceHeadingToggle, "aria-expanded", &expandedBefore, nil),
		pasteScreenshot(),
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		rerenderEditor(),
		chromedp.Evaluate(evidenceSectionExpr, &after),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if expandedBefore != "false" {
		t.Fatalf("the section is expanded=%s before the paste, want closed: revealing it would prove nothing",
			expandedBefore)
	}
	if after.expanded() != "true" || after.Items != 1 {
		t.Errorf("after pasting the section is expanded=%s with %d items listed, want open with the one pasted",
			after.expanded(), after.Items)
	}
}

// TestCreationMountsTheSectionClosedAndItsShortcutWorksBeforeADraft covers the creation screen, which
// has no evidence section until a draft exists. Before it, the rail card's shortcut has nothing to
// open and takes focus to the card's own paste zone, without an error and without creating anything.
// Once a draft exists the section mounts, closed, like on every other host.
func TestCreationMountsTheSectionClosedAndItsShortcutWorksBeforeADraft(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	const create = "peart-finding-create"
	var pasteZoneFocused, annotatorBeforeDraft bool
	var mounted evidenceSection
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		ClickWhenStill(create+" .peart-evidence-go-to"),
		// No wait, on purpose. _goToEvidence (finding-create.js) calls focus() on the paste zone
		// synchronously inside the click handler, with no await and no render between: measured here
		// as {"immediately":true,"afterRender":true}.
		chromedp.Evaluate(`document.activeElement === document.querySelector(
			"`+create+` .peart-finding-evidence-card .peart-evidence-paste-zone")`, &pasteZoneFocused),
		chromedp.Evaluate(`!!document.querySelector("`+create+` peart-evidence-annotator")`, &annotatorBeforeDraft),

		chromedp.SendKeys(create+" #finding-title", "Rascunho", chromedp.ByQuery),
		chromedp.Blur(create+" #finding-title", chromedp.ByQuery),
		chromedp.WaitVisible(evidenceHeadingToggle, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector("peart-evidence-annotator").updateComplete.then(() => true)`,
			nil, awaitPromise),
		chromedp.Evaluate(evidenceSectionExpr, &mounted),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if annotatorBeforeDraft {
		t.Fatal("an evidence section is mounted before any draft exists: the shortcut's no-section path was " +
			"never exercised")
	}
	if !pasteZoneFocused {
		t.Error("before a draft, the shortcut did not put focus on the card's paste zone")
	}
	if mounted.expanded() != "false" {
		t.Errorf("once the draft exists the section mounts expanded=%s, want closed", mounted.expanded())
	}
}
