// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestSettingsNarrativeSubrowSideBySideThenStackedOverBrowser is task EDITOR-ADJUST-7's own required
// proof for its settings item: scope_limitations_text and test_type_notes, both inside the engagement
// edit drawer's own "Report content" narrative column, sit in one row (equal top, different left) at a
// wide viewport, and stack (equal-ish left, different top) once the wide drawer itself narrows past
// .peart-narrative-subrow's own 45rem breakpoint (components.css).
func TestSettingsNarrativeSubrowSideBySideThenStackedOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const scopeLimSel = `#narrative-scope-limitations-text`
	const testTypeSel = `#narrative-test-type-notes`

	// Task ENGAGEMENT-EDIT-DRAWER-RESET: the drawer opens straight into the form now, so there is no
	// summary "Edit" button to click through first -- OpenEngagementEdit's own wait already means the
	// narrative fields below are on screen.
	rects := func(viewportW, viewportH int64) (scopeTop, scopeLeft, typeTop, typeLeft float64) {
		if err := browserrun.Run(ctx,
			chromedp.EmulateViewport(viewportW, viewportH),
			LoginAs(app.BaseURL(), app.Demo.Admin),
			chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
			OpenEngagementEdit(),
			chromedp.WaitVisible(scopeLimSel, chromedp.ByQuery),
			chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).getBoundingClientRect().top`, scopeLimSel), &scopeTop),
			chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).getBoundingClientRect().left`, scopeLimSel), &scopeLeft),
			chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).getBoundingClientRect().top`, testTypeSel), &typeTop),
			chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).getBoundingClientRect().left`, testTypeSel), &typeLeft),
		); err != nil {
			t.Fatalf("chromedp.Run: %v", err)
		}
		return
	}

	// Wide: the drawer is .peart-drawer--wide, min(56rem, 96vw) -- 1400px clears the 56rem cap, well
	// past .peart-narrative-subrow's own 45rem breakpoint.
	wideScopeTop, wideScopeLeft, wideTypeTop, wideTypeLeft := rects(1400, 1000)
	if math.Abs(wideScopeTop-wideTypeTop) > 2 {
		t.Errorf("wide viewport: scope top %.1f vs test-type top %.1f, want them level (same row)", wideScopeTop, wideTypeTop)
	}
	if wideTypeLeft <= wideScopeLeft {
		t.Errorf("wide viewport: test-type left %.1f is not right of scope left %.1f, want side by side",
			wideTypeLeft, wideScopeLeft)
	}

	// Narrow: 96vw of a 600px viewport is 576px, under the 45rem (720px) breakpoint, so the drawer
	// itself is narrower than the threshold regardless of its own width cap.
	narrowScopeTop, _, narrowTypeTop, _ := rects(600, 900)
	if narrowTypeTop <= narrowScopeTop+2 {
		t.Errorf("narrow viewport: test-type top %.1f is not below scope top %.1f, want stacked",
			narrowTypeTop, narrowScopeTop)
	}

	watcher.Assert(t)
}

// TestFindingRailEvidenceBeforeMappingsOverBrowser is task EDITOR-ADJUST-7's own required proof for
// "Evidências vem antes de Mapeamentos no rail" (finding-editor.js), extended by task EDITOR-ADJUST-8
// to prove the same holds for finding-create.js: the rail is shared by design, and the two consumers
// had drifted apart (create still had Mapeamentos above Evidências) -- table-driven over both is what
// a silent regression in either one, or a fix landing in only one, now fails loudly on. Both cards
// share the same .peart-finding-rail-card class (finding-rail.js has no per-card class to select each
// individually by), so this locates each by its own <h3> heading text and compares their index within
// the rail's own card list, the ordering a reader and a screen reader alike would actually encounter.
func TestFindingRailEvidenceBeforeMappingsOverBrowser(t *testing.T) {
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
	}{
		{
			name:     "editor",
			navigate: chromedp.Navigate(app.BaseURL() + "/finding.html?id=" + app.Demo.FindingID[domain.SeverityCritical]),
			// _renderRail (finding-editor.js), which the rail cards come from, is only ever called
			// from _renderEditor -- absent from the read-only view entirely, so this must actually
			// enter editing before either card can exist to compare.
			openIt: chromedp.ActionFunc(func(ctx context.Context) error {
				return browserrun.Run(ctx,
					chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
					ClickWhenStill(".peart-finding-edit"),
				)
			}),
		},
		{
			name:     "create",
			navigate: chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID),
			openIt:   OpenFindingCreate(),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var evidenceIndex, mappingsIndex int
			if err := browserrun.Run(ctx,
				LoginAs(app.BaseURL(), app.Demo.Admin),
				tc.navigate,
				tc.openIt,
				chromedp.WaitVisible(".peart-finding-rail .peart-finding-rail-card", chromedp.ByQuery),
				chromedp.Evaluate(`(() => {
					const cards = Array.from(document.querySelectorAll(".peart-finding-rail .peart-finding-rail-card"));
					return cards.findIndex((c) => (c.querySelector("h3")?.textContent ?? "").trim() === "Evidence");
				})()`, &evidenceIndex),
				chromedp.Evaluate(`(() => {
					const cards = Array.from(document.querySelectorAll(".peart-finding-rail .peart-finding-rail-card"));
					return cards.findIndex((c) => (c.querySelector("h3")?.textContent ?? "").trim() === "Mappings");
				})()`, &mappingsIndex),
			); err != nil {
				t.Fatalf("chromedp.Run (%s): %v", tc.name, err)
			}
			if evidenceIndex < 0 {
				t.Fatalf("[%s] Evidence card not found in the rail", tc.name)
			}
			if mappingsIndex < 0 {
				t.Fatalf("[%s] Mappings card not found in the rail", tc.name)
			}
			if evidenceIndex >= mappingsIndex {
				t.Errorf("[%s] Evidence card index %d, Mappings card index %d, want Evidence to come first",
					tc.name, evidenceIndex, mappingsIndex)
			}
		})
	}
	watcher.Assert(t)
}

// TestExtraFieldsReorderOnBlurNotInputOverBrowser is task EDITOR-ADJUST-7's own required proof for
// finding-editor.js: typing into an empty extra field leaves every field exactly where it started
// (both the DOM order and the caret's own node), and only blurring it moves it up among the filled
// fields, right after Referências.
func TestExtraFieldsReorderOnBlurNotInputOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	engagement, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "EDITOR-ADJUST-7 reorder on blur",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	asset, err := app.Store.CreateAsset(context.Background(), engagement.ID, store.AssetInput{
		Name: "reorder-on-blur.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	finding, err := app.Store.CreateFinding(context.Background(), engagement.ID, store.FindingInput{
		AssetID: asset.ID, Title: "Reorder on blur, not on input", Severity: domain.SeverityHigh,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const orderScript = `Array.from(document.querySelectorAll("peart-finding-editor .peart-extra-fields textarea"))
		.map((t) => t.name).join(",")`
	const initialOrder = "exploitation_steps,reproduction_checklist,defense_note,deepening_impact,chain_note," +
		"objection_draft,presentation_notes"

	var orderAfterOpen, orderAfterTyping, valueAfterTyping, orderAfterBlur string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+finding.ID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-finding-toggle-extra-fields", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-toggle-extra-fields"),
		chromedp.WaitVisible(`textarea[name="deepening_impact"]`, chromedp.ByQuery),
		chromedp.Evaluate(orderScript, &orderAfterOpen),
	); err != nil {
		t.Fatalf("chromedp.Run (open extra fields): %v", err)
	}
	if orderAfterOpen != initialOrder {
		t.Fatalf("order after opening = %q, want %q", orderAfterOpen, initialOrder)
	}

	const typedText = "Already filled mid-typing, still in its own spot"
	if err := browserrun.Run(ctx,
		// Focus first: .blur() below is a no-op on an element that was never the activeElement, and
		// setInputValue's own synthetic "input" event does not itself focus anything.
		chromedp.Focus(`textarea[name="deepening_impact"]`, chromedp.ByQuery),
		// One synthetic "input" event, this codebase's own established idiom (bootstrap_test.go's
		// setInputValue) for what Lit's @input binding actually reacts to -- deliberately no blur.
		setInputValue(`textarea[name="deepening_impact"]`, typedText),
		chromedp.Evaluate(orderScript, &orderAfterTyping),
		chromedp.Value(`textarea[name="deepening_impact"]`, &valueAfterTyping, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (type, no blur): %v", err)
	}
	if orderAfterTyping != orderAfterOpen {
		t.Errorf("order right after typing (no blur) = %q, want unchanged from %q -- reorder must wait for blur",
			orderAfterTyping, orderAfterOpen)
	}
	if valueAfterTyping != typedText {
		t.Errorf("deepening_impact value after typing = %q, want %q -- text must land in the field it was typed into",
			valueAfterTyping, typedText)
	}

	const firstExtraFieldIsDeepeningImpact = `Array.from(document.querySelectorAll(
		"peart-finding-editor .peart-extra-fields textarea"))[0]?.name === "deepening_impact"`
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`document.querySelector('textarea[name="deepening_impact"]').blur()`, nil),
		chromedp.Poll(firstExtraFieldIsDeepeningImpact, nil),
		chromedp.Evaluate(orderScript, &orderAfterBlur),
	); err != nil {
		t.Fatalf("chromedp.Run (blur): %v", err)
	}
	if !strings.HasPrefix(orderAfterBlur, "deepening_impact,") {
		t.Errorf("order after blur = %q, want deepening_impact first (the only filled field)", orderAfterBlur)
	}
	watcher.Assert(t)
}

// TestFindingCreateExtraFieldsReorderOnBlurNotInputOverBrowser mirrors
// TestExtraFieldsReorderOnBlurNotInputOverBrowser for finding-create.js, which duplicates the same
// filled-first split (task EDITOR-ADJUST-6) and so needed the identical blur-not-input fix.
func TestFindingCreateExtraFieldsReorderOnBlurNotInputOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const orderScript = `Array.from(document.querySelectorAll("peart-finding-create .peart-extra-fields textarea"))
		.map((t) => t.name).join(",")`
	const initialOrder = "exploitation_steps,reproduction_checklist,defense_note,deepening_impact,chain_note," +
		"objection_draft,presentation_notes"

	var orderAfterOpen, orderAfterTyping, orderAfterBlur string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitVisible(`#finding-title`, chromedp.ByQuery),
		setInputValue(`#finding-title`, "Create: reorder on blur, not on input"),
		ClickWhenStill(`.peart-finding-toggle-extra-fields`),
		chromedp.WaitVisible(`textarea[name="chain_note"]`, chromedp.ByQuery),
		chromedp.Evaluate(orderScript, &orderAfterOpen),
	); err != nil {
		t.Fatalf("chromedp.Run (open extra fields): %v", err)
	}
	if orderAfterOpen != initialOrder {
		t.Fatalf("order after opening = %q, want %q", orderAfterOpen, initialOrder)
	}

	if err := browserrun.Run(ctx,
		chromedp.Focus(`textarea[name="chain_note"]`, chromedp.ByQuery),
		setInputValue(`textarea[name="chain_note"]`, "Filled mid-typing on create, not yet blurred"),
		chromedp.Evaluate(orderScript, &orderAfterTyping),
	); err != nil {
		t.Fatalf("chromedp.Run (type, no blur): %v", err)
	}
	if orderAfterTyping != orderAfterOpen {
		t.Errorf("order right after typing (no blur) = %q, want unchanged from %q", orderAfterTyping, orderAfterOpen)
	}

	const firstExtraFieldIsChainNote = `Array.from(document.querySelectorAll(
		"peart-finding-create .peart-extra-fields textarea"))[0]?.name === "chain_note"`
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`document.querySelector('textarea[name="chain_note"]').blur()`, nil),
		chromedp.Poll(firstExtraFieldIsChainNote, nil),
		chromedp.Evaluate(orderScript, &orderAfterBlur),
	); err != nil {
		t.Fatalf("chromedp.Run (blur): %v", err)
	}
	if !strings.HasPrefix(orderAfterBlur, "chain_note,") {
		t.Errorf("order after blur = %q, want chain_note first (the only filled field)", orderAfterBlur)
	}
	watcher.Assert(t)
}

// parseRGBComponents parses a getComputedStyle-resolved "rgb(r, g, b)" or "rgba(r, g, b, a)" string
// into its three 0-255 components. A browser never reports a resolved color back as "var(--...)" or
// as a hex literal, only as one of these two forms.
func parseRGBComponents(t *testing.T, s string) (r, g, b float64) {
	t.Helper()
	inner := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s, "rgba("), "rgb("), ")")
	parts := strings.Split(inner, ",")
	if len(parts) < 3 {
		t.Fatalf("parseRGBComponents(%q): not enough components", s)
	}
	nums := make([]float64, 3)
	for i := 0; i < 3; i++ {
		v, err := strconv.ParseFloat(strings.TrimSpace(parts[i]), 64)
		if err != nil {
			t.Fatalf("parseRGBComponents(%q): %v", s, err)
		}
		nums[i] = v
	}
	return nums[0], nums[1], nums[2]
}

// srgbChannelToLinear and relativeLuminance implement WCAG 2's own contrast formula
// (https://www.w3.org/TR/WCAG21/#dfn-relative-luminance), the same math this task's own colour choice
// was measured with before it went into web/tokens.css.
func srgbChannelToLinear(c float64) float64 {
	c = c / 255.0
	if c <= 0.03928 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func relativeLuminance(r, g, b float64) float64 {
	return 0.2126*srgbChannelToLinear(r) + 0.7152*srgbChannelToLinear(g) + 0.0722*srgbChannelToLinear(b)
}

func contrastRatio(r1, g1, b1, r2, g2, b2 float64) float64 {
	l1, l2 := relativeLuminance(r1, g1, b1), relativeLuminance(r2, g2, b2)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

// TestCriticalCVSSScoreColorOverBrowser is task EDITOR-ADJUST-7's own required "medição/elemento-
// sonda" proof for its CVSS-note item: --color-severity-critical-on-surface, the tone the critical
// CVSS score is written in, clears WCAG AA (>=4.5:1) against both dark surfaces the ticket names
// (--color-surface and --color-surface-sunk), and is now measurably closer to the active pill's own
// base tone (--color-severity-critical) than the value this task replaced.
func TestCriticalCVSSScoreColorOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var resultJSON string
	if err := browserrun.Run(ctx,
		setPrefersColorScheme("dark"),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.FindingID[domain.SeverityCritical]),
		// The CVSS score badge, like the rest of the rail, only exists once editing (_renderRail is
		// _renderEditor's own, absent from the read-only view).
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-finding-cvss-score--critical", chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const score = document.querySelector(".peart-finding-cvss-score--critical");
			const scoreRGB = getComputedStyle(score).color;
			const probe = document.createElement("div");
			probe.style.position = "absolute";
			probe.style.visibility = "hidden";
			document.body.appendChild(probe);
			probe.style.backgroundColor = "var(--color-surface)";
			const surfaceRGB = getComputedStyle(probe).backgroundColor;
			probe.style.backgroundColor = "var(--color-surface-sunk)";
			const sunkRGB = getComputedStyle(probe).backgroundColor;
			probe.style.backgroundColor = "var(--color-severity-critical)";
			const pillRGB = getComputedStyle(probe).backgroundColor;
			document.body.removeChild(probe);
			return JSON.stringify({ scoreRGB, surfaceRGB, sunkRGB, pillRGB });
		})()`, &resultJSON),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	var result struct {
		ScoreRGB, SurfaceRGB, SunkRGB, PillRGB string
	}
	if err := json.Unmarshal([]byte(resultJSON), &result); err != nil {
		t.Fatalf("json.Unmarshal(%q): %v", resultJSON, err)
	}

	scoreR, scoreG, scoreB := parseRGBComponents(t, result.ScoreRGB)
	surfaceR, surfaceG, surfaceB := parseRGBComponents(t, result.SurfaceRGB)
	sunkR, sunkG, sunkB := parseRGBComponents(t, result.SunkRGB)
	pillR, pillG, pillB := parseRGBComponents(t, result.PillRGB)

	if ratio := contrastRatio(scoreR, scoreG, scoreB, surfaceR, surfaceG, surfaceB); ratio < 4.5 {
		t.Errorf("critical CVSS score vs --color-surface contrast = %.2f:1, want >= 4.5:1", ratio)
	}
	if ratio := contrastRatio(scoreR, scoreG, scoreB, sunkR, sunkG, sunkB); ratio < 4.5 {
		t.Errorf("critical CVSS score vs --color-surface-sunk contrast = %.2f:1, want >= 4.5:1", ratio)
	}

	// The colour this task replaced, #fca5a5 -- kept here as the baseline "how far apart were pill
	// and note before" this task's own approximation is measured against, not as a token any code
	// still reads.
	const oldR, oldG, oldB = 252, 165, 165
	oldDistance := math.Hypot(math.Hypot(oldR-pillR, oldG-pillG), oldB-pillB)
	newDistance := math.Hypot(math.Hypot(scoreR-pillR, scoreG-pillG), scoreB-pillB)
	if newDistance >= oldDistance {
		t.Errorf("new critical note colour (%.0f,%.0f,%.0f) is not closer to the pill (%.0f,%.0f,%.0f) than the old "+
			"one (%d,%d,%d) was: new distance %.1f, old distance %.1f",
			scoreR, scoreG, scoreB, pillR, pillG, pillB, int(oldR), int(oldG), int(oldB), newDistance, oldDistance)
	}
}
