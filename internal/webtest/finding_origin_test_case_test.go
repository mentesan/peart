// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
)

// TestCreateFindingFromCoverageOverBrowser is task 14.8's own end-to-end proof: the coverage
// matrix's "Create finding" link carries the asset and the test case into findings.html, the
// create form pre-selects both instead of asking the pentester to pick either again, and the
// resulting finding shows its own origin test case back on finding.html -- pentester-only, since
// internal/portal/read.go already excludes origin_test_case_id from the portal's own response.
//
// seedCoverageFixture's own first seeded test case (TC-A1, category A) is always id
// "webtest-tc-1" -- the first entry of its own `seeds` slice, at loop index 0 -- so this test
// targets it directly through data-test-case-id rather than a text-content walk-up.
func TestCreateFindingFromCoverageOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seedCoverageFixture(t, app, app.Demo.EngagementID)

	const createFindingLinkSelector = `tr[data-test-case-id="webtest-tc-1"] a`

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var createFindingHref string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/coverage.html?engagement="+app.Demo.EngagementID+"&asset="+app.Demo.AssetID),
		chromedp.WaitVisible(".peart-coverage-category", chromedp.ByQuery),
		chromedp.AttributeValue(createFindingLinkSelector, "href", &createFindingHref, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read coverage matrix): %v", err)
	}
	if !strings.Contains(createFindingHref, "asset="+app.Demo.AssetID) || !strings.Contains(createFindingHref, "test_case=webtest-tc-1") {
		t.Fatalf("Create finding link href = %q, want it to carry both asset and test_case", createFindingHref)
	}

	var assetSelectValue, testCaseSelectText string
	if err := browserrun.Run(ctx,
		ClickWhenStill(createFindingLinkSelector),
		// No OpenFindingCreate() here on purpose, and that is half of what this test proves since
		// task FINAL-3b: the create form is behind a button now, and arriving with ?asset= and
		// ?test_case= has to open it on its own, or this link would land one step short of the
		// context it carries. Task FINDINGS-REDESIGN docks that form directly in findings.html's own
		// detail pane rather than a modal drawer, so it is simply on the page, not scoped under a
		// dialog[open] any more.
		chromedp.WaitVisible(`peart-finding-create form`, chromedp.ByQuery),
		// origin_test_case_id is an optional reference to a framework's own test case, and it left the
		// primary block (task EDITOR-REDESIGN) precisely so it would stop being read as a statement
		// about the technique links, which have their own section. Preselected here, it renders with
		// the always-visible fields now (task EDITOR-ADJUST-6, filled-first): no "Campos extra" click
		// needed to see it, unlike an origin test case nobody preselected.
		chromedp.WaitVisible(`select[name="origin_test_case_id"]`, chromedp.ByQuery),
		// asset_id is a hidden input now (task EDITOR-ADJUST-6, the asset chip), not a <select>.
		chromedp.Evaluate(`document.querySelector('input[name="asset_id"]').value`, &assetSelectValue),
		chromedp.Evaluate(
			`document.querySelector('select[name="origin_test_case_id"]').selectedOptions[0].textContent`,
			&testCaseSelectText,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (navigate to findings.html): %v", err)
	}
	if assetSelectValue != app.Demo.AssetID {
		t.Errorf("asset_id hidden input value = %q, want %q", assetSelectValue, app.Demo.AssetID)
	}
	if !strings.Contains(testCaseSelectText, "TC-A1") {
		t.Errorf("origin_test_case_id select's own selected option text = %q, want it to mention TC-A1", testCaseSelectText)
	}

	// Deliberately does not mention "TC-A1" or the framework's own name: the poll below waits for
	// that text specifically, and a title that already contained it would make the poll trivially
	// true before _resolveOriginTestCase's own async chain (listEngagementFrameworks then
	// listTestCases) had actually finished -- exactly the false-pass this test's own first version
	// had, caught only under a loaded machine slow enough for the two to fall out of lockstep.
	// Fase 23's own rework: submitting resets the form immediately (no intermediate embedded-editor
	// screen to read the header off of anymore), so the finding is looked up by title afterward and
	// its origin test case badge checked on finding.html instead.
	const findingTitle = "SQL injection found in the login form"
	var finalURL, titleAfterSubmit string
	if err := browserrun.Run(ctx,
		setInputValue(`input[name="title"]`, findingTitle),
		// The Create button lives in the drawer's real footer (task EDITOR-ADJUST-4), a sibling of
		// peart-finding-create, not a descendant of it. SubmitFinding (task HYGIENE-2) scopes to it.
		SubmitFinding(),
		chromedp.Poll(`document.querySelector('input[name="title"]')?.value === ""`, nil),
		chromedp.Value(`input[name="title"]`, &titleAfterSubmit, chromedp.ByQuery),
		chromedp.Location(&finalURL),
	); err != nil {
		t.Fatalf("chromedp.Run (create finding): %v", err)
	}
	if !strings.HasPrefix(finalURL, app.BaseURL()+"/findings.html") {
		t.Fatalf("final URL = %q, want to have stayed on findings.html", finalURL)
	}
	if titleAfterSubmit != "" {
		t.Errorf("title input after submit = %q, want the form reset back to blank with no further click", titleAfterSubmit)
	}

	findings, err := app.Store.ListFindings(context.Background(), app.Demo.EngagementID, store.FindingFilter{}, store.FindingSortDisplayID, "", 20)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	var findingID string
	for _, f := range findings {
		if f.Title == findingTitle {
			findingID = f.ID
		}
	}
	if findingID == "" {
		t.Fatalf("no finding titled %q found among %d listed", findingTitle, len(findings))
	}

	// The poll expression itself returns the header's own text once it satisfies the condition,
	// rather than a bare boolean followed by a separate Text() read: two round trips would leave a
	// window between "condition observed true" and "text actually read" for the DOM to have moved
	// on in between, exactly the class of race the title fix above already removed one cause of.
	//
	// Fase 22's own "não mostre a string inicial 'OWASP Web Security Testing Guide -'" drops the
	// framework's own name from this badge (finding-editor.js's own _renderMeta doc comment): only
	// the test case's code and title show now, so this polls for the code, not the framework name.
	var headerText string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.Poll(`(() => {
			const text = document.querySelector(".peart-finding-header")?.textContent ?? "";
			return text.includes("TC-A1") ? text : false;
		})()`, &headerText),
	); err != nil {
		t.Fatalf("chromedp.Run (read finding header): %v", err)
	}
	if !strings.Contains(headerText, "TC-A1") {
		t.Errorf("finding header = %q, want it to name the origin test case", headerText)
	}

	watcher.Assert(t)
}
