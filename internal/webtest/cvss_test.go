package webtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// cvssMetricSet picks metric index i's own <select> inside element's own .peart-cvss-dialog (0-7,
// in CVSS_V31_METRICS's own fixed order: AV, AC, PR, UI, S, C, I, A) -- positional, not by title or
// name, since web/js/cvss.js's own dialog metrics have no individually distinguishing attribute of
// their own once the picker's visible description text replaced the old hover-tooltip design
// (finding-editor.js's own _renderCvssField doc comment).
func cvssMetricSet(element string, index int, value string) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf(`(() => {
		const el = document.querySelectorAll(%q)[%d];
		el.value = %q;
		el.dispatchEvent(new Event("change", { bubbles: true }));
	})()`, element+" .peart-cvss-dialog-metric select", index, value), nil)
}

// TestFindingEditorCvssPickerBuildsVectorAndScore is Fase 22's own required proof for "criar um
// esquema listando as possibilidades de cada vetor para escolha": picking all 8 CVSS v3.1 base
// metrics through finding-editor.js's own picker dialog assembles the vector string and computes
// the base score via the official CVSS v3.1 formula (web/js/cvss.js), without the pentester typing
// either by hand -- verified against FIRST.org's own canonical worked example (AV:N/AC:L/PR:N/UI:N
// /S:U all three impacts High = 9.8), and against what actually lands in the database after Save,
// not just what the form shows. The row itself shows only the score (a later Fase 22 follow-up:
// "manter no achado somente o campo CVSS e ao clicar em cima dele abrir um popup"), so this opens
// that popup first.
func TestFindingEditorCvssPickerBuildsVectorAndScore(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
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
		chromedp.WaitVisible("peart-finding-editor .peart-cvss-summary", chromedp.ByQuery),
		chromedp.Click("peart-finding-editor .peart-cvss-summary", chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-editor .peart-cvss-dialog[open]", chromedp.ByQuery),
		// A short settle: under concurrent load, the dialog can report open a beat before every one
		// of its own 8 <select> children has finished attaching.
		chromedp.Sleep(150*time.Millisecond),
		cvssMetricSet("peart-finding-editor", 0, "N"), // AV: Network
		cvssMetricSet("peart-finding-editor", 1, "L"), // AC: Low
		cvssMetricSet("peart-finding-editor", 2, "N"), // PR: None
		cvssMetricSet("peart-finding-editor", 3, "N"), // UI: None
		cvssMetricSet("peart-finding-editor", 4, "U"), // S: Unchanged
		cvssMetricSet("peart-finding-editor", 5, "H"), // C: High
		cvssMetricSet("peart-finding-editor", 6, "H"), // I: High
	); err != nil {
		t.Fatalf("chromedp.Run (open dialog, pick first 7 metrics): %v", err)
	}

	var vectorBeforeComplete string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`document.querySelector('peart-finding-editor .peart-cvss-dialog-vector')?.textContent ?? "MISSING"`, &vectorBeforeComplete),
	); err != nil {
		t.Fatalf("chromedp.Run (read incomplete vector): %v", err)
	}
	if vectorBeforeComplete == "" || vectorBeforeComplete == "MISSING" {
		t.Fatalf("dialog's own vector text with 7 of 8 metrics picked = %q, want the incomplete-state message", vectorBeforeComplete)
	}
	if len(vectorBeforeComplete) > 3 && vectorBeforeComplete[:4] == "CVSS" {
		t.Errorf("dialog's own vector text with 7 of 8 metrics picked = %q, want it to still read as incomplete, not a real vector", vectorBeforeComplete)
	}

	var vectorText string
	if err := chromedp.Run(ctx,
		cvssMetricSet("peart-finding-editor", 7, "H"), // A: High
		chromedp.Poll(`document.querySelector('peart-finding-editor .peart-cvss-dialog-vector')?.textContent?.startsWith("CVSS:3.1")`, nil),
		chromedp.Evaluate(`document.querySelector('peart-finding-editor .peart-cvss-dialog-vector').textContent`, &vectorText),
		chromedp.Click("peart-finding-editor .peart-cvss-dialog .peart-button--secondary", chromedp.ByQuery),
		chromedp.WaitNotPresent("peart-finding-editor .peart-cvss-dialog[open]", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (pick 8th metric and close dialog): %v", err)
	}

	const wantVector = "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"
	if vectorText != wantVector {
		t.Errorf("dialog's own assembled vector = %q, want %q", vectorText, wantVector)
	}

	var scoreDisplay string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`document.querySelector('peart-finding-editor .peart-cvss-summary').textContent.trim()`, &scoreDisplay),
		chromedp.Click("peart-finding-editor .peart-finding-save", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent === "All saved"`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (read score, save): %v", err)
	}
	watcher.Assert(t)

	if scoreDisplay != "9.8" {
		t.Errorf("row's own CVSS summary button = %q, want %q (FIRST.org's own canonical example)", scoreDisplay, "9.8")
	}

	saved, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, app.Demo.FindingID["high"])
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if saved.CVSSVector == nil || *saved.CVSSVector != wantVector {
		t.Errorf("stored cvss_vector = %v, want %q", saved.CVSSVector, wantVector)
	}
	if saved.CVSSScore == nil || *saved.CVSSScore != 9.8 {
		t.Errorf("stored cvss_score = %v, want 9.8", saved.CVSSScore)
	}
}

// TestFindingCreateCvssSuggestsSeverityUntilManuallyChanged is the required proof for "a Severidade
// deve ser 'a princípio' calculada a partir do CVSS, mas passível de ser alterada/ajustada pelo
// pentester": completing the CVSS v3.1 picker on the new-finding form fills Severity with the
// official score-to-rating mapping (FIRST.org's own canonical 9.8 example is "critical"), but only
// as a starting suggestion -- the moment the pentester picks Severity themselves, a further CVSS
// change (lowering the score enough to imply a different rating) must never overwrite that choice
// again. finding-editor.js's own copy of the CVSS picker deliberately does not get this behavior at
// all (docs/prd.md section 4.1's "CVSS é documental... nunca sobrescreve a severidade
// automaticamente" is about a value already stored, not a fresh placeholder nobody has chosen yet).
func TestFindingCreateCvssSuggestsSeverityUntilManuallyChanged(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var severityAfterCvss string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible("peart-finding-create .peart-cvss-summary", chromedp.ByQuery),
		chromedp.Click("peart-finding-create .peart-cvss-summary", chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-create .peart-cvss-dialog[open]", chromedp.ByQuery),
		chromedp.Sleep(150*time.Millisecond),
		cvssMetricSet("peart-finding-create", 0, "N"), // AV: Network
		cvssMetricSet("peart-finding-create", 1, "L"), // AC: Low
		cvssMetricSet("peart-finding-create", 2, "N"), // PR: None
		cvssMetricSet("peart-finding-create", 3, "N"), // UI: None
		cvssMetricSet("peart-finding-create", 4, "U"), // S: Unchanged
		cvssMetricSet("peart-finding-create", 5, "H"), // C: High
		cvssMetricSet("peart-finding-create", 6, "H"), // I: High
		cvssMetricSet("peart-finding-create", 7, "H"), // A: High -- FIRST.org's own 9.8 example
		chromedp.Poll(`document.querySelector('peart-finding-create .peart-cvss-dialog-vector')?.textContent?.startsWith("CVSS:3.1")`, nil),
		chromedp.Click("peart-finding-create .peart-cvss-dialog .peart-button--secondary", chromedp.ByQuery),
		chromedp.WaitNotPresent("peart-finding-create .peart-cvss-dialog[open]", chromedp.ByQuery),
		chromedp.Value(`peart-finding-create select[name="severity"]`, &severityAfterCvss, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (complete CVSS picker): %v", err)
	}
	if severityAfterCvss != "critical" {
		t.Fatalf("severity after completing a 9.8 CVSS vector = %q, want %q (FIRST.org's own canonical example)", severityAfterCvss, "critical")
	}

	var severityAfterManualPick string
	if err := chromedp.Run(ctx,
		chromedp.SetValue(`peart-finding-create select[name="severity"]`, "low", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('peart-finding-create select[name="severity"]').dispatchEvent(new Event("change", { bubbles: true }))`, nil),
		chromedp.Value(`peart-finding-create select[name="severity"]`, &severityAfterManualPick, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (manually pick severity): %v", err)
	}
	if severityAfterManualPick != "low" {
		t.Fatalf("severity after the pentester's own manual pick = %q, want %q", severityAfterManualPick, "low")
	}

	var severityAfterSecondCvssChange string
	if err := chromedp.Run(ctx,
		chromedp.Click("peart-finding-create .peart-cvss-summary", chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-create .peart-cvss-dialog[open]", chromedp.ByQuery),
		chromedp.Sleep(150*time.Millisecond),
		// AV: Physical instead of Network drops the score well out of "critical" territory --
		// if the suggestion were still live, severity would move; it must not.
		cvssMetricSet("peart-finding-create", 0, "P"),
		chromedp.Poll(`document.querySelector('peart-finding-create .peart-cvss-dialog-vector')?.textContent?.startsWith("CVSS:3.1")`, nil),
		chromedp.Click("peart-finding-create .peart-cvss-dialog .peart-button--secondary", chromedp.ByQuery),
		chromedp.WaitNotPresent("peart-finding-create .peart-cvss-dialog[open]", chromedp.ByQuery),
		chromedp.Value(`peart-finding-create select[name="severity"]`, &severityAfterSecondCvssChange, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (change CVSS again after manual severity pick): %v", err)
	}
	if severityAfterSecondCvssChange != "low" {
		t.Errorf("severity after a further CVSS change = %q, want it to stay %q (the pentester's own manual pick, never overwritten again)", severityAfterSecondCvssChange, "low")
	}
	watcher.Assert(t)
}

// TestFindingEditorCvssNonV31VectorStaysFreeText is the picker's own required safety net: a vector
// that does not parse as CVSS v3.1 (a v4.0 vector here, but the same applies to any hand-typed
// string the picker's own 8 metrics don't cover) must never be silently replaced by 8 blank selects
// the instant the pentester reopens the dialog -- see finding-editor.js's own _renderCvssField doc
// comment for why picker mode is deliberately not the default in this case.
func TestFindingEditorCvssNonV31VectorStaysFreeText(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const v4Vector = "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N"

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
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
		chromedp.Evaluate(rowButtonExpr("— low", "Edit")+".click()", nil),
		chromedp.WaitVisible("peart-finding-editor .peart-cvss-summary", chromedp.ByQuery),
		chromedp.Click("peart-finding-editor .peart-cvss-summary", chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-editor .peart-cvss-dialog[open]", chromedp.ByQuery),
		chromedp.Sleep(150*time.Millisecond),
		// No vector yet, so the picker is the default -- switch to free text explicitly to type one
		// the picker's own 8 metrics cannot represent.
		chromedp.Click("peart-finding-editor .peart-cvss-dialog .peart-button--link", chromedp.ByQuery),
		chromedp.WaitVisible(`peart-finding-editor .peart-cvss-dialog input[name="cvss_vector"]`, chromedp.ByQuery),
		setInputValue(`peart-finding-editor .peart-cvss-dialog input[name="cvss_vector"]`, v4Vector),
		chromedp.Click("peart-finding-editor .peart-cvss-dialog .peart-button--secondary", chromedp.ByQuery),
		chromedp.WaitNotPresent("peart-finding-editor .peart-cvss-dialog[open]", chromedp.ByQuery),
		chromedp.Click("peart-finding-editor .peart-finding-save", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent === "All saved"`, nil),
		chromedp.Evaluate(rowButtonExpr("— low", "Close")+".click()", nil),
		chromedp.WaitNotPresent("peart-finding-editor", chromedp.ByQuery),
		chromedp.Poll(`!!(`+rowButtonExpr("— low", "Edit")+`)`, nil),
		chromedp.Evaluate(rowButtonExpr("— low", "Edit")+".click()", nil),
		chromedp.WaitVisible("peart-finding-editor .peart-cvss-summary", chromedp.ByQuery),
		chromedp.Click("peart-finding-editor .peart-cvss-summary", chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-editor .peart-cvss-dialog[open]", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	var vectorAfterReopen string
	var pickerPresent bool
	if err := chromedp.Run(ctx,
		chromedp.Value(`peart-finding-editor .peart-cvss-dialog input[name="cvss_vector"]`, &vectorAfterReopen, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector('peart-finding-editor .peart-cvss-dialog-metrics')`, &pickerPresent),
	); err != nil {
		t.Fatalf("chromedp.Run (read reopened dialog state): %v", err)
	}

	if vectorAfterReopen != v4Vector {
		t.Errorf("cvss_vector after reopening the dialog = %q, want the original v4.0 vector %q preserved", vectorAfterReopen, v4Vector)
	}
	if pickerPresent {
		t.Error("picker mode is showing for a non-CVSS-v3.1 vector; it should have stayed in free-text mode")
	}
}
