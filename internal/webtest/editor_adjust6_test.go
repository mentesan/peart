package webtest

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestFindingTopStacksTechniquesThenTitleOverBrowser is task EDITOR-ADJUST-6's own required proof
// for "Título na própria linha, abaixo das Técnicas": .peart-finding-top is Técnicas then the title,
// in that DOM order, stacked (not a shared row) -- checked on both screens, since the ticket names
// both explicitly ("vale para criação e edição, o rail único"). Order alone would not catch a
// side-by-side row that merely reordered its two children, so this also compares bounding rects: the
// title's own top must be at or below the technique card's own bottom, never beside it.
func TestFindingTopStacksTechniquesThenTitleOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	cases := []struct {
		name     string
		navigate chromedp.Action
		openIt   chromedp.Action
		scope    string
	}{
		{
			name:     "editor",
			navigate: chromedp.Navigate(app.BaseURL() + "/finding.html?id=" + app.Demo.FindingID[domain.SeverityCritical]),
			openIt: chromedp.ActionFunc(func(ctx context.Context) error {
				return chromedp.Run(ctx,
					chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
					chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
					chromedp.WaitVisible(".peart-finding-save", chromedp.ByQuery),
				)
			}),
			scope: "peart-finding-editor",
		},
		{
			name:     "create",
			navigate: chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID),
			openIt:   OpenFindingCreate(),
			scope:    "peart-finding-create",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var titleFollowsTechniques bool
			var techniquesBottom, titleTop float64
			techniquesSel := tc.scope + " .peart-finding-techniques"
			titleSel := tc.scope + " .peart-finding-field-title"
			if err := chromedp.Run(ctx,
				chromedp.EmulateViewport(1400, 1000),
				LoginAs(app.BaseURL(), app.Demo.Admin),
				tc.navigate,
				tc.openIt,
				chromedp.WaitVisible(techniquesSel, chromedp.ByQuery),
				chromedp.WaitVisible(titleSel, chromedp.ByQuery),
				// The technique card's own .peart-finding-techniques class lives inside
				// <peart-finding-techniques>'s own light-DOM render, not on that host tag itself, so
				// this checks actual document order (Node.compareDocumentPosition) rather than
				// .peart-finding-top's direct children -- true whatever depth either one nests at.
				chromedp.Evaluate(fmt.Sprintf(`(() => {
					const techniques = document.querySelector(%q);
					const title = document.querySelector(%q);
					return !!(techniques.compareDocumentPosition(title) & Node.DOCUMENT_POSITION_FOLLOWING);
				})()`, techniquesSel, titleSel), &titleFollowsTechniques),
				chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).getBoundingClientRect().bottom`, techniquesSel),
					&techniquesBottom),
				chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).getBoundingClientRect().top`, titleSel),
					&titleTop),
			); err != nil {
				t.Fatalf("chromedp.Run (%s): %v", tc.name, err)
			}
			if !titleFollowsTechniques {
				t.Errorf("[%s] title does not come after the technique card in document order, want it to", tc.name)
			}
			// A sliver of rounding slack, never a real side-by-side overlap.
			if titleTop < techniquesBottom-1 {
				t.Errorf("[%s] title top (%.1f) is above the technique card's own bottom (%.1f), want it stacked below",
					tc.name, titleTop, techniquesBottom)
			}
		})
	}
	watcher.Assert(t)
}

// TestFindingCreateAssetChipSwitcherOverBrowser is task EDITOR-ADJUST-6's own required proof for
// "Ativo: seletor em chip, não dropbox de uma opção só": the selected asset is a chip in the header,
// and opening it offers chips for a handful of assets (ASSET_CHIP_THRESHOLD, finding-create.js) or a
// search list past that -- the "poucos vs muitos" resolved as one number, checked on both sides of
// it with real seeded assets rather than assumed from the source alone.
func TestFindingCreateAssetChipSwitcherOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	cases := []struct {
		name       string
		assetCount int
		wantSearch bool
	}{
		{"few assets: chips, no search", 3, false},
		{"many assets: search, no chip wall", 10, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engagement, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
				ClientID: app.Demo.ClientID, Title: "EDITOR-ADJUST-6 asset switcher: " + tc.name,
			})
			if err != nil {
				t.Fatalf("CreateEngagement: %v", err)
			}
			for i := 0; i < tc.assetCount; i++ {
				name := fmt.Sprintf("asset-%02d.example.com", i)
				if _, err := app.Store.CreateAsset(context.Background(), engagement.ID, store.AssetInput{
					Name: name, Kind: domain.AssetKindWebApp,
				}); err != nil {
					t.Fatalf("CreateAsset(%s): %v", name, err)
				}
			}

			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()

			watcher := NewWatcher(ctx, t)

			var chipText string
			var searchInputCount, chipCountInSwitcher int
			if err := chromedp.Run(ctx,
				LoginAs(app.BaseURL(), app.Demo.Admin),
				chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagement.ID),
				OpenFindingCreate(),
				chromedp.WaitVisible(".peart-finding-create-asset-header .peart-asset-chip--selected", chromedp.ByQuery),
				chromedp.Text(".peart-finding-create-asset-header .peart-asset-chip-name", &chipText, chromedp.ByQuery),
				chromedp.Click(".peart-finding-create-asset-header .peart-asset-chip--selected", chromedp.ByQuery),
				chromedp.WaitVisible(".peart-asset-switcher", chromedp.ByQuery),
				chromedp.Evaluate(`document.querySelectorAll(".peart-asset-switcher-search").length`, &searchInputCount),
				chromedp.Evaluate(
					`document.querySelectorAll(".peart-asset-switcher-chips .peart-asset-chip").length`, &chipCountInSwitcher,
				),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			if chipText == "" {
				t.Error("selected asset chip has no name, want the first asset's own name")
			}
			hasSearch := searchInputCount > 0
			if hasSearch != tc.wantSearch {
				t.Errorf("search mode present = %v, want %v (%d assets)", hasSearch, tc.wantSearch, tc.assetCount)
			}
			if !tc.wantSearch && chipCountInSwitcher != tc.assetCount {
				t.Errorf("chips offered in the switcher = %d, want all %d assets", chipCountInSwitcher, tc.assetCount)
			}
			watcher.Assert(t)
		})
	}
}

// TestFindingCreateAssetSwitcherSearchFiltersAndPicksOverBrowser exercises the search path itself,
// past ASSET_CHIP_THRESHOLD: typing filters the list to a matching asset, and clicking it both
// closes the switcher and updates the chip -- the actual pick, not just which mode rendered.
func TestFindingCreateAssetSwitcherSearchFiltersAndPicksOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	engagement, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "EDITOR-ADJUST-6 asset search pick",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	const targetName = "payments.example.com"
	for i := 0; i < 9; i++ {
		if _, err := app.Store.CreateAsset(context.Background(), engagement.ID, store.AssetInput{
			Name: fmt.Sprintf("filler-%02d.example.com", i), Kind: domain.AssetKindWebApp,
		}); err != nil {
			t.Fatalf("CreateAsset(filler-%02d): %v", i, err)
		}
	}
	if _, err := app.Store.CreateAsset(context.Background(), engagement.ID, store.AssetInput{
		Name: targetName, Kind: domain.AssetKindWebApp,
	}); err != nil {
		t.Fatalf("CreateAsset(%s): %v", targetName, err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var visibleRowCount int
	var switcherPresentAfterPick bool
	var chipTextAfterPick string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagement.ID),
		OpenFindingCreate(),
		chromedp.WaitVisible(".peart-finding-create-asset-header .peart-asset-chip--selected", chromedp.ByQuery),
		chromedp.Click(".peart-finding-create-asset-header .peart-asset-chip--selected", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-asset-switcher-search", chromedp.ByQuery),
		setInputValue(".peart-asset-switcher-search", "payments"),
		chromedp.Poll(`document.querySelectorAll(".peart-asset-switcher-row").length === 1`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-asset-switcher-row").length`, &visibleRowCount),
		chromedp.Click(".peart-asset-switcher-row", chromedp.ByQuery),
		chromedp.WaitNotPresent(".peart-asset-switcher", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-asset-switcher") !== null`, &switcherPresentAfterPick),
		chromedp.Text(".peart-finding-create-asset-header .peart-asset-chip-name", &chipTextAfterPick, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if visibleRowCount != 1 {
		t.Errorf("rows matching %q = %d, want 1", "payments", visibleRowCount)
	}
	if switcherPresentAfterPick {
		t.Error("switcher is still open after picking a row, want it closed")
	}
	if chipTextAfterPick != targetName {
		t.Errorf("chip after picking from search = %q, want %q", chipTextAfterPick, targetName)
	}
	watcher.Assert(t)
}

// TestFindingCreateExtraFieldsFilledFirstOverBrowser is finding-create.js's own side of task
// EDITOR-ADJUST-6's filled-first requirement (finding-editor.js's own is
// TestFindingEditorExtraFieldsFilledFirstOverBrowser): a draft with content already typed into
// chain_note shows it unconditionally, ahead of the still-empty fields the toggle reveals.
func TestFindingCreateExtraFieldsFilledFirstOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const chainNoteText = "Já preenchido: cadeia de exploração"
	var extraFieldNamesBeforeToggle string
	var toggleVisibleBeforeClick bool
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(`#finding-title`, chromedp.ByQuery),
		setInputValue(`#finding-title`, "Filled-first on create"),
		// Reaches chain_note directly through the toggle once, types into it, then collapses again --
		// after which it must reappear on its own, unconditionally, since it now has content.
		chromedp.Click(`.peart-finding-toggle-extra-fields`, chromedp.ByQuery),
		chromedp.WaitVisible(`textarea[name="chain_note"]`, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const textarea = document.querySelector('textarea[name="chain_note"]');
			textarea.value = %q;
			textarea.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, chainNoteText), nil),
		chromedp.Click(`.peart-finding-toggle-extra-fields`, chromedp.ByQuery),
		// Scoped: peart-library-item-dialog, mounted inside peart-finding-create as an always-present
		// closed <dialog>, carries its own textarea of this name, so the unscoped wait could never come
		// true and spent the whole browser deadline finding that out.
		chromedp.WaitNotPresent(`peart-finding-create .peart-extra-fields textarea[name="exploitation_steps"]`,
			chromedp.ByQuery),
		chromedp.WaitVisible(`textarea[name="chain_note"]`, chromedp.ByQuery),
		chromedp.Evaluate(
			`Array.from(document.querySelectorAll("peart-finding-create .peart-extra-fields textarea"))
				.map((t) => t.name).join(",")`,
			&extraFieldNamesBeforeToggle,
		),
		chromedp.Evaluate(`document.querySelector("peart-finding-create .peart-finding-toggle-extra-fields") !== null`,
			&toggleVisibleBeforeClick),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if extraFieldNamesBeforeToggle != "chain_note" {
		t.Errorf("extra-field textareas visible with the toggle collapsed = %q, want exactly chain_note",
			extraFieldNamesBeforeToggle)
	}
	if !toggleVisibleBeforeClick {
		t.Error("the extra-fields toggle is not present, want it -- six empty fields are still left to reveal")
	}
	watcher.Assert(t)
}

// TestSeverityPillActiveColorIsBaseNotOnSurfaceOverBrowser is task EDITOR-ADJUST-6's own required
// proof that the dark-theme harmonization (task EDITOR-ADJUST-4) is reverted: the active severity
// pill's own fill resolves to --color-severity-critical (the base, dark-by-design tone), not
// --color-severity-critical-on-surface (the text-contrast-tuned, lightened one that made critical
// read as the LEAST intense pill). Compares resolved rgb() strings through a probe element rather
// than the raw custom-property text, since a browser never reports getComputedStyle().backgroundColor
// back as "var(--...)" -- only as the colour it actually resolved to.
func TestSeverityPillActiveColorIsBaseNotOnSurfaceOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var resultJSON string
	if err := chromedp.Run(ctx,
		setPrefersColorScheme("dark"),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(`.peart-sevpick-btn--critical`, chromedp.ByQuery),
		PickSeverity("peart-finding-create", string(domain.SeverityCritical)),
		chromedp.Evaluate(`(() => {
			const probe = document.createElement("div");
			probe.style.position = "absolute";
			probe.style.visibility = "hidden";
			document.body.appendChild(probe);
			probe.style.backgroundColor = "var(--color-severity-critical)";
			const baseRGB = getComputedStyle(probe).backgroundColor;
			probe.style.backgroundColor = "var(--color-severity-critical-on-surface)";
			const onSurfaceRGB = getComputedStyle(probe).backgroundColor;
			document.body.removeChild(probe);
			const pill = document.querySelector("peart-finding-create .peart-sevpick-btn--critical.is-on");
			const pillRGB = getComputedStyle(pill).backgroundColor;
			return JSON.stringify({
				pillRGB, baseRGB, onSurfaceRGB,
				matchesBase: pillRGB === baseRGB,
				matchesOnSurface: pillRGB === onSurfaceRGB,
			});
		})()`, &resultJSON),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	var result struct {
		PillRGB          string `json:"pillRGB"`
		BaseRGB          string `json:"baseRGB"`
		OnSurfaceRGB     string `json:"onSurfaceRGB"`
		MatchesBase      bool   `json:"matchesBase"`
		MatchesOnSurface bool   `json:"matchesOnSurface"`
	}
	if err := json.Unmarshal([]byte(resultJSON), &result); err != nil {
		t.Fatalf("json.Unmarshal(%q): %v", resultJSON, err)
	}
	if result.BaseRGB == result.OnSurfaceRGB {
		t.Fatalf("base and on-surface critical tones resolved identically (%s) in the dark theme, "+
			"this test cannot distinguish them", result.BaseRGB)
	}
	if !result.MatchesBase {
		t.Errorf("active critical pill background = %s, want the base tone %s", result.PillRGB, result.BaseRGB)
	}
	if result.MatchesOnSurface {
		t.Errorf("active critical pill background = %s, matches the lightened -on-surface tone %s -- "+
			"the harmonization override is still in effect", result.PillRGB, result.OnSurfaceRGB)
	}
}
