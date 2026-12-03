// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// engagementDashboardMountReads is every read peart-engagement-dashboard fires on mount whose answer
// can move the findings card's own import link, as a list of URL suffixes.
//
// Task THE-MISSED-CLICK-SAYS-WHETHER-IT-MOVED: the click on that link missed twice on the runner, on
// receivers that differ between the two runs, which is a target that moved rather than one something
// covers. The link sits in a .peart-card-head inside .peart-card-grid, under the hero and the KPI
// row, and each of these reads lands on its own and reflows what is above it: the client read puts a
// meta segment in the hero chip row, the findings read writes the findings KPI and the severity
// tiles, the reports read writes the reports KPI, and the assets and methodology reads decide
// between a progress bar with a sub-line and a dash with another, which are different heights.
//
// So the wait is for these answers and not for the link being visible, which it already was in the
// layout that preceded the one the test means to act on -- ClickWhenStill's own doc comment names
// that trap, and its two samples a tenth of a second apart are quietness, not a signal: a network
// answer fits inside them.
//
// Two reads the dashboard fires are deliberately absent. The members read feeds the team card, which
// lives in the grid's second column, and a column never moves the other one's cards: in two columns
// they are side by side, and in one the second renders whole below the first. The per-asset coverage
// reads come after the methodology read inside the same chain and only when it succeeds, which on
// this fixture it does not, because seedDemo binds no methodology -- the day it does, they belong
// here, and the coverage KPI is where that would show.
func engagementDashboardMountReads(engagementID, clientID string) []string {
	return []string{
		"/engagements/" + engagementID,
		"/engagements/" + engagementID + "/assets",
		"/engagements/" + engagementID + "/methodology",
		"/engagements/" + engagementID + "/findings",
		"/engagements/" + engagementID + "/reports",
		"/clients/" + clientID,
	}
}

// TestImportFindingsForRetestOverBrowser is task CLONE-B2a's own end-to-end proof for POST
// .../import-findings (task CLONE-B1): a second engagement of the demo client is seeded with two
// findings, one on an asset sharing the target's own asset name ("Aplicação web principal", the
// exact name seedDemo already gives app.Demo.AssetID) and one on an asset with no counterpart in the
// target -- the two paths store.ImportFindingsForRetest's own doc comment names, imported and
// skipped, both exercised for real rather than assumed from the store-level test alone.
//
// Task ENGAGEMENT-DASH-2 moved the picker into the settings drawer, which made this test's own
// original `chromedp.Navigate` + `chromedp.WaitVisible("#import-findings-source")` false: the picker
// only mounts once a drawer opens, so navigation alone never showed it, and the test had been quietly
// asserting a page that no longer existed. Task IMPORT-RETEST-DISCOVERABILITY restored a real path to
// it (the findings card's own ".peart-findings-card-import-link", not a relocation of the picker
// itself -- see that task's own commit for why DASH-2's placement in Settings stands), so this opens
// the drawer through that link now, the way a person actually reaches the picker.
// TestFindingsCardImportEntryPointGatedByRoleOverBrowser, below, covers that the entry point's own
// role gate still holds.
func TestImportFindingsForRetestOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	source, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "CLONE-B2a retest source", Status: domain.EngagementInProgress,
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	matchingAsset, err := app.Store.CreateAsset(ctx0, source.ID, store.AssetInput{
		Name: "Aplicação web principal", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset (matching): %v", err)
	}
	orphanAsset, err := app.Store.CreateAsset(ctx0, source.ID, store.AssetInput{
		Name: "Ativo sem par no destino", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset (orphan): %v", err)
	}
	if _, err := app.Store.CreateFinding(ctx0, source.ID, store.FindingInput{
		AssetID: matchingAsset.ID, Title: "CLONE-B2a importable finding", Severity: domain.SeverityHigh,
	}, nil); err != nil {
		t.Fatalf("CreateFinding (importable): %v", err)
	}
	skipped, err := app.Store.CreateFinding(ctx0, source.ID, store.FindingInput{
		AssetID: orphanAsset.ID, Title: "CLONE-B2a skipped finding", Severity: domain.SeverityLow,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding (skipped): %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx, LoginAs(app.BaseURL(), app.Demo.Admin)); err != nil {
		t.Fatalf("chromedp.Run (log in): %v", err)
	}

	// After the login and before the navigation, so a read the login's own landing page happened to
	// make cannot answer one of the reads below in advance.
	reads := newRequestHold(ctx)

	// Task IMPORT-RETEST-DISCOVERABILITY: the picker lives in the settings drawer (task
	// ENGAGEMENT-DASH-2 put it there on purpose, alongside report images and the danger zone), so it
	// is not on screen on navigation any more -- reaching it starts from the findings card's own
	// task-named entry point, the same click a person actually gets, not a direct wait on a selector
	// the drawer only mounts once opened.
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		reads.waitGetsAllFinished(engagementDashboardMountReads(app.Demo.EngagementID, app.Demo.ClientID)...),
		ClickWhenStill(`.peart-findings-card-import-link`),
		chromedp.WaitVisible(
			`dialog[data-section="settings"][open] peart-import-findings`, chromedp.ByQuery,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (open settings from the findings card's own entry point): %v", err)
	}

	// Accessibility: <label for> on the source select, the findings list as a <fieldset>/<legend>,
	// the result panel as role="status" -- task's own explicit requirement, checked directly rather
	// than assumed from the markup alone.
	var hasLabelFor, hasFieldsetLegend bool
	var checkboxCount int
	var selectAllChecked bool
	if err := browserrun.Run(ctx,
		chromedp.WaitVisible(`#import-findings-source`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('label[for="import-findings-source"]') !== null`, &hasLabelFor),
		chromedp.Poll(
			fmt.Sprintf(`Array.from(document.querySelector("#import-findings-source").options).some((o) => o.textContent.includes(%q))`, source.Code),
			nil,
		),
		chromedp.SetValue(`#import-findings-source`, source.ID, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector("#import-findings-source").dispatchEvent(new Event("change", { bubbles: true }))`, nil),
		chromedp.WaitVisible(`.peart-import-findings-fieldset`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-import-findings-fieldset legend") !== null`, &hasFieldsetLegend),
		chromedp.Evaluate(`document.querySelectorAll(".peart-import-findings-list input[type=checkbox]").length`, &checkboxCount),
		chromedp.Evaluate(`document.querySelector(".peart-import-findings-select-all input").checked`, &selectAllChecked),
	); err != nil {
		t.Fatalf("chromedp.Run (open picker): %v", err)
	}
	if !hasLabelFor {
		t.Error("no <label for> pointing at the source select")
	}
	if !hasFieldsetLegend {
		t.Error("findings list is not a <fieldset> with a <legend>")
	}
	if checkboxCount != 2 {
		t.Errorf("checkbox count = %d, want 2 (one per source finding)", checkboxCount)
	}
	if !selectAllChecked {
		t.Error("select-all is not checked by default")
	}

	// Unchecking every finding disables the import button; re-checking select-all re-enables it --
	// task's own "botão desabilitado sem seleção."
	var disabledWithNoneSelected, enabledWithAllSelected bool
	if err := browserrun.Run(ctx,
		ClickWhenStill(`.peart-import-findings-select-all input`),
		// No wait, on purpose. The button's disabled state is derived at render from _selectedIds, so
		// there is a render between gesture and read -- and it has already happened when the click is
		// answered. Measured right here as {"immediately":true,"afterRender":true,"selected":0}.
		chromedp.Evaluate(
			`document.querySelector(".peart-import-findings-fieldset button.peart-button--primary").disabled`,
			&disabledWithNoneSelected,
		),
		ClickWhenStill(`.peart-import-findings-select-all input`),
		// Same render, same measurement as the read above: no wait needed between the click and this.
		chromedp.Evaluate(
			`!document.querySelector(".peart-import-findings-fieldset button.peart-button--primary").disabled`,
			&enabledWithAllSelected,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (toggle select-all): %v", err)
	}
	if !disabledWithNoneSelected {
		t.Error("import button is not disabled with nothing selected")
	}
	if !enabledWithAllSelected {
		t.Error("import button did not re-enable after select-all was re-checked")
	}

	var resultText, skippedText string
	var hasStatusRole bool
	if err := browserrun.Run(ctx,
		ClickWhenStill(`.peart-import-findings-fieldset button.peart-button--primary`),
		chromedp.WaitVisible(`.peart-import-findings-result`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('.peart-import-findings-result[role="status"]') !== null`, &hasStatusRole),
		chromedp.Text(`.peart-import-findings-result p`, &resultText, chromedp.ByQuery),
		chromedp.Text(`.peart-import-findings-result ul`, &skippedText, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-toast--success`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (import): %v", err)
	}
	if !hasStatusRole {
		t.Error("result panel is missing role=\"status\"")
	}
	if !containsAll(resultText, "1") {
		t.Errorf("result text = %q, want it to say 1 finding imported", resultText)
	}
	if !containsAll(skippedText, skipped.DisplayID) || !containsAll(skippedText, "No matching asset") {
		t.Errorf("skipped text = %q, want it to name %s and the localized no-match reason", skippedText, skipped.DisplayID)
	}

	watcher.Assert(t)

	// The imported finding really landed in the target engagement, not just claimed to in the
	// result panel: navigate to findings.html and read it back through the real list. Nothing is
	// selected here, so this reads it off the overview table (task FINDINGS-LAYOUT-OVERVIEW's own
	// entry-state table) rather than the master-detail list-pane a selection would be needed for.
	var findingsPageText string
	if err := browserrun.Run(ctx,
		DesktopViewport(),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(`.peart-findings-overview-row`, chromedp.ByQuery),
		chromedp.Text(`body`, &findingsPageText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (verify findings list): %v", err)
	}
	if !containsAll(findingsPageText, "CLONE-B2a importable finding") {
		t.Error("target engagement's findings list does not show the imported finding")
	}
	if containsAll(findingsPageText, "CLONE-B2a skipped finding") {
		t.Error("target engagement's findings list shows the skipped finding, want it absent")
	}
}

// TestFindingsCardImportEntryPointGatedByRoleOverBrowser is task IMPORT-RETEST-DISCOVERABILITY's own
// proof that the new findings-card entry point does not loosen the picker's own gate: the ticket is
// explicit that "quem não pode importar não vê/não consegue" stays exactly what the server and
// peart-engagement-detail already enforce (its own `_isAdmin` check around <peart-import-findings>,
// the same one that already hides the danger zone from a pentester, task PURGE-UI's own
// TestEngagementDetailDangerZoneOverBrowser). The link itself stays unconditional -- it opens
// Settings, nothing more, the same as the hero's own Settings button and the team card's own
// "manage" already do for every role -- so a pentester sees and can click it too; what must not
// happen is the picker appearing once they do.
func TestFindingsCardImportEntryPointGatedByRoleOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	cases := []struct {
		name       string
		user       DemoUser
		wantPicker bool
	}{
		{"admin: entry point opens Settings and the picker mounts", app.Demo.Admin, true},
		{"pentester: entry point opens Settings but the picker stays absent", app.Demo.Pentester, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()

			watcher := NewWatcher(ctx, t)

			if err := browserrun.Run(ctx, LoginAs(app.BaseURL(), tc.user)); err != nil {
				t.Fatalf("chromedp.Run (log in): %v", err)
			}

			// After the login and before the navigation, for the reason the sibling above gives: a
			// read the login's own landing page happened to make must not answer one of the reads
			// below in advance.
			reads := newRequestHold(ctx)

			var linkPresent bool
			if err := browserrun.Run(ctx,
				chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
				chromedp.WaitVisible(`.peart-findings-card-import-link`, chromedp.ByQuery),
				chromedp.Evaluate(
					`document.querySelector(".peart-findings-card-import-link") !== null`, &linkPresent,
				),
				// Task THE-GATED-ENTRY-TEST-WAITS-LIKE-ITS-SIBLING. This waits for the grid to settle,
				// never for the content to be right: the link is already visible in the layout that
				// precedes the one this test means to act on, and each of these answers reflows what is
				// above it. ClickWhenStill cannot stand in for this, because holding still means two
				// readings of getBoundingClientRect a tenth of a second apart, and on a loaded runner
				// the gap between two mount reads is wider than that.
				//
				// This is a palliative with a named end: it comes out, together with the sibling's own
				// copy, the day peart-engagement-dashboard emits one ready signal for the whole panel
				// instead of deciding _status from the engagement read alone. The defect it works around
				// is in the component, not here.
				reads.waitGetsAllFinished(
					engagementDashboardMountReads(app.Demo.EngagementID, app.Demo.ClientID)...,
				),
				ClickWhenStill(`.peart-findings-card-import-link`),
				// Report images render in Settings regardless of role (_renderSettingsSection's own
				// unconditional first half), so this waits on that rather than on the gated picker,
				// which a pentester run would never see and so never satisfy.
				chromedp.WaitVisible(
					`dialog[data-section="settings"][open] peart-engagement-detail h3`, chromedp.ByQuery,
				),
				// No positive element to wait for in the pentester case, the same reason
				// TestEngagementDetailDangerZoneOverBrowser sleeps rather than polls: giving the
				// drawer's own async load a moment settles this before the count below is read either
				// way, without a fixed wait standing in for a real signal on the admin side too.
				chromedp.Sleep(300*time.Millisecond),
			); err != nil {
				t.Fatalf("chromedp.Run (open via entry point): %v", err)
			}
			if !linkPresent {
				t.Fatal("findings-card import entry point is not present for this role")
			}

			var pickerCount int
			if err := browserrun.Run(ctx,
				chromedp.Evaluate(
					`document.querySelectorAll("peart-import-findings").length`, &pickerCount,
				),
			); err != nil {
				t.Fatalf("chromedp.Run (count picker instances): %v", err)
			}
			gotPicker := pickerCount > 0
			if gotPicker != tc.wantPicker {
				t.Errorf("picker mounted = %v (count %d), want %v", gotPicker, pickerCount, tc.wantPicker)
			}

			watcher.Assert(t)
		})
	}
}
