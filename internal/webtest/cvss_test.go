package webtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// cvssMetricSelectors picks metric X's own <select> by its title attribute (web/js/cvss.js's own
// cvssOptionTooltip: the metric's full name -- "Attack Vector", "Scope", etc -- until a value is
// chosen, then the chosen option's own decoded description) rather than a positional or name-based
// selector, since finding-editor.js and finding-create.js both render a picker with the same shape
// and can both be mounted on the same page (findings.html: the table's inline editor plus the
// always-visible create form below it) -- scoped to element, this only ever matches inside one.
func cvssMetricSet(element, title, value string) chromedp.Action {
	selector := fmt.Sprintf(`%s select[title=%q]`, element, title)
	return chromedp.Evaluate(fmt.Sprintf(`(() => {
		const el = document.querySelector(%q);
		el.value = %q;
		el.dispatchEvent(new Event("change", { bubbles: true }));
	})()`, selector, value), nil)
}

// TestFindingEditorCvssPickerBuildsVectorAndScore is Fase 22's own required proof for "criar um
// esquema listando as possibilidades de cada vetor para escolha": picking all 8 CVSS v3.1 base
// metrics through finding-editor.js's own picker assembles the vector string and computes the base
// score via the official CVSS v3.1 formula (web/js/cvss.js), without the pentester typing either by
// hand -- verified against FIRST.org's own canonical worked example (AV:N/AC:L/PR:N/UI:N/S:U all
// three impacts High = 9.8), and against what actually lands in the database after Save, not just
// what the form shows.
func TestFindingEditorCvssPickerBuildsVectorAndScore(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	rowButtonExpr := func(text, label string) string {
		return fmt.Sprintf(`Array.from(
			Array.from(document.querySelectorAll("table.peart-table tbody tr"))
				.find((tr) => tr.textContent.includes(%q))
				?.querySelectorAll("button") ?? []
		).find((b) => b.textContent.trim() === %q)`, text, label)
	}

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(rowButtonExpr("— high", "Edit")+".click()", nil),
		chromedp.WaitVisible(".peart-cvss-picker", chromedp.ByQuery),
		// A short settle: under concurrent load, the picker container can report visible a beat
		// before every one of its own 8 <select> children has finished attaching.
		chromedp.Sleep(150 * time.Millisecond),
		cvssMetricSet("peart-finding-editor", "Attack Vector", "N"),
		cvssMetricSet("peart-finding-editor", "Attack Complexity", "L"),
		cvssMetricSet("peart-finding-editor", "Privileges Required", "N"),
		cvssMetricSet("peart-finding-editor", "User Interaction", "N"),
		cvssMetricSet("peart-finding-editor", "Scope", "U"),
		cvssMetricSet("peart-finding-editor", "Confidentiality", "H"),
		cvssMetricSet("peart-finding-editor", "Integrity", "H"),
	); err != nil {
		t.Fatalf("chromedp.Run (pick first 7 metrics): %v", err)
	}

	var scoreBeforeComplete string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`document.querySelector('peart-finding-editor input[name="cvss_score"]')?.value ?? "MISSING"`, &scoreBeforeComplete),
	); err != nil {
		t.Fatalf("chromedp.Run (read incomplete score): %v", err)
	}
	if scoreBeforeComplete != "" {
		t.Errorf("cvss_score with 7 of 8 metrics picked = %q, want empty -- an incomplete pick must never submit a partial score", scoreBeforeComplete)
	}

	var scoreValue string
	if err := chromedp.Run(ctx,
		cvssMetricSet("peart-finding-editor", "Availability", "H"),
		chromedp.Poll(`document.querySelector('peart-finding-editor input[name="cvss_score"]')?.value === "9.8"`, nil),
		chromedp.Evaluate(`document.querySelector('peart-finding-editor input[name="cvss_score"]').value`, &scoreValue),
		chromedp.Click(`peart-finding-editor .peart-finding-save`, chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent === "All saved"`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (pick 8th metric and save): %v", err)
	}
	watcher.Assert(t)

	if scoreValue != "9.8" {
		t.Errorf("computed cvss_score = %q, want %q (FIRST.org's own canonical example)", scoreValue, "9.8")
	}

	saved, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, app.Demo.FindingID["high"])
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	const wantVector = "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"
	if saved.CVSSVector == nil || *saved.CVSSVector != wantVector {
		t.Errorf("stored cvss_vector = %v, want %q", saved.CVSSVector, wantVector)
	}
	if saved.CVSSScore == nil || *saved.CVSSScore != 9.8 {
		t.Errorf("stored cvss_score = %v, want 9.8", saved.CVSSScore)
	}
}

// TestFindingEditorCvssNonV31VectorStaysFreeText is the picker's own required safety net: a vector
// that does not parse as CVSS v3.1 (a v4.0 vector here, but the same applies to any hand-typed
// string the picker's own 8 metrics don't cover) must never be silently replaced by 8 blank selects
// the instant the pentester reopens the editor -- see finding-editor.js's own _renderCvssField doc
// comment for why picker mode is deliberately not the default in this case.
func TestFindingEditorCvssNonV31VectorStaysFreeText(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const v4Vector = "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N"

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	rowButtonExpr := func(text, label string) string {
		return fmt.Sprintf(`Array.from(
			Array.from(document.querySelectorAll("table.peart-table tbody tr"))
				.find((tr) => tr.textContent.includes(%q))
				?.querySelectorAll("button") ?? []
		).find((b) => b.textContent.trim() === %q)`, text, label)
	}

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
		chromedp.Evaluate(rowButtonExpr("— critical", "Edit")+".click()", nil),
		chromedp.WaitVisible(".peart-cvss-picker", chromedp.ByQuery),
		// A short settle: under concurrent load, the picker container can report visible a beat
		// before every one of its own 8 <select> children has finished attaching.
		chromedp.Sleep(150 * time.Millisecond),
		// No vector yet, so the picker is the default -- switch to free text explicitly to type one
		// the picker's own 8 metrics cannot represent.
		chromedp.Click("peart-finding-editor .peart-button--link", chromedp.ByQuery),
		chromedp.WaitVisible(`peart-finding-editor input[name="cvss_vector"]`, chromedp.ByQuery),
		setInputValue(`peart-finding-editor input[name="cvss_vector"]`, v4Vector),
		chromedp.Click("peart-finding-editor .peart-finding-save", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent === "All saved"`, nil),
		chromedp.Evaluate(rowButtonExpr("— critical", "Close")+".click()", nil),
		chromedp.WaitNotPresent("peart-finding-editor", chromedp.ByQuery),
		chromedp.Poll(`!!(`+rowButtonExpr("— critical", "Edit")+`)`, nil),
		chromedp.Evaluate(rowButtonExpr("— critical", "Edit")+".click()", nil),
		chromedp.WaitVisible(`peart-finding-editor input[name="cvss_vector"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	var vectorAfterReopen string
	var pickerPresent bool
	if err := chromedp.Run(ctx,
		chromedp.Value(`peart-finding-editor input[name="cvss_vector"]`, &vectorAfterReopen, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector('peart-finding-editor .peart-cvss-picker')`, &pickerPresent),
	); err != nil {
		t.Fatalf("chromedp.Run (read reopened state): %v", err)
	}

	if vectorAfterReopen != v4Vector {
		t.Errorf("cvss_vector after reopening = %q, want the original v4.0 vector %q preserved", vectorAfterReopen, v4Vector)
	}
	if pickerPresent {
		t.Error("picker mode is showing for a non-CVSS-v3.1 vector; it should have stayed in free-text mode")
	}
}
