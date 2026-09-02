package webtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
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

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-list-pane", chromedp.ByQuery),
		OpenFindingEditor("— high"),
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
		// The Save button lives in the detail pane's own real footer (task FINDINGS-REDESIGN,
		// formerly the drawer's, task EDITOR-ADJUST-4), a sibling of peart-finding-editor, not a
		// descendant of it.
		chromedp.Click(".peart-findings-detail-actions .peart-finding-save", chromedp.ByQuery),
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

	// The severity the form will submit: the hidden input the pill control carries, which is the same
	// name the <select> it replaced used (task EDITOR-RAIL-UNIFY).
	const severityValueExpr = `document.querySelector(
		'peart-finding-create .peart-sevpick input[name="severity"]'
	).value`

	var severityAfterCvss string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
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
		chromedp.Evaluate(severityValueExpr, &severityAfterCvss),
	); err != nil {
		t.Fatalf("chromedp.Run (complete CVSS picker): %v", err)
	}
	if severityAfterCvss != "critical" {
		t.Fatalf("severity after completing a 9.8 CVSS vector = %q, want %q (FIRST.org's own canonical example)", severityAfterCvss, "critical")
	}

	var severityAfterManualPick string
	if err := chromedp.Run(ctx,
		// The pill control since task EDITOR-RAIL-UNIFY. It runs the same _setSeverity the select ran,
		// which is what marks the pick as the pentester's own and stops the CVSS suggestion.
		PickSeverity("peart-finding-create", "low"),
		chromedp.Evaluate(severityValueExpr, &severityAfterManualPick),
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
		chromedp.Evaluate(severityValueExpr, &severityAfterSecondCvssChange),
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

	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-list-pane", chromedp.ByQuery),
		OpenFindingEditor("— low"),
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
		// The Save button lives in the detail pane's own real footer (task FINDINGS-REDESIGN,
		// formerly the drawer's, task EDITOR-ADJUST-4), a sibling of peart-finding-editor, not a
		// descendant of it.
		chromedp.Click(".peart-findings-detail-actions .peart-finding-save", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-finding-dirty-indicator")?.textContent === "All saved"`, nil),
		CloseFindingDrawer(),
		chromedp.WaitNotPresent("peart-finding-editor", chromedp.ByQuery),
		OpenFindingEditor("— low"),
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

// TestFindingEditorCvssDrivesSeverityOverBrowser is task EDITOR-ADJUST-3's own behaviour change, and
// the only one in that ticket: editing a finding's CVSS moves its severity with it. Reported
// directly -- "ao alterar o código CVSS a severidade e a cor não acompanham" -- and true, because
// this element used to refuse to derive at all.
//
// The refusal moved rather than disappeared, and that is the second half of what this proves: merely
// opening a finding never touches its stored severity, and a severity picked by hand stays picked
// until the CVSS is edited again, which is the gesture that hands the decision back to the score.
func TestFindingEditorCvssDrivesSeverityOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const severityValue = `document.querySelector('peart-finding-editor .peart-sevpick input[name="severity"]').value`
	var onOpen, afterCvss, afterManualPick, afterSecondCvss string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-editor .peart-sevpick", chromedp.ByQuery),
		// Opening changes nothing: the stored severity is somebody's decision until an edit says so.
		chromedp.Evaluate(severityValue, &onOpen),
		chromedp.Click("peart-finding-editor .peart-cvss-summary", chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-editor .peart-cvss-dialog[open]", chromedp.ByQuery),
		chromedp.Sleep(150*time.Millisecond),
		cvssMetricSet("peart-finding-editor", 0, "N"), // AV: Network
		cvssMetricSet("peart-finding-editor", 1, "L"), // AC: Low
		cvssMetricSet("peart-finding-editor", 2, "N"), // PR: None
		cvssMetricSet("peart-finding-editor", 3, "N"), // UI: None
		cvssMetricSet("peart-finding-editor", 4, "U"), // S: Unchanged
		cvssMetricSet("peart-finding-editor", 5, "H"), // C: High
		cvssMetricSet("peart-finding-editor", 6, "H"), // I: High
		cvssMetricSet("peart-finding-editor", 7, "H"), // A: High -- FIRST.org's own 9.8 example
		chromedp.Poll(`document.querySelector('peart-finding-editor .peart-cvss-dialog-vector')
			?.textContent?.startsWith("CVSS:3.1")`, nil),
		chromedp.Evaluate(severityValue, &afterCvss),
		chromedp.Click("peart-finding-editor .peart-cvss-dialog .peart-button--secondary", chromedp.ByQuery),
		chromedp.WaitNotPresent("peart-finding-editor .peart-cvss-dialog[open]", chromedp.ByQuery),
		PickSeverity("peart-finding-editor", "low"),
		chromedp.Evaluate(severityValue, &afterManualPick),
		// One more CVSS edit, and the score decides again: that is what "until the CVSS changes"
		// means, and it is why this is not the creation form's permanent latch.
		chromedp.Click("peart-finding-editor .peart-cvss-summary", chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-editor .peart-cvss-dialog[open]", chromedp.ByQuery),
		chromedp.Sleep(150*time.Millisecond),
		cvssMetricSet("peart-finding-editor", 5, "L"), // C: Low, dropping the score out of critical
		chromedp.Poll(`document.querySelector('peart-finding-editor .peart-cvss-dialog-vector')
			?.textContent?.includes("C:L")`, nil),
		chromedp.Evaluate(severityValue, &afterSecondCvss),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if onOpen != string(domain.SeverityLow) {
		t.Errorf("severity on opening = %q, want the stored %q untouched", onOpen, domain.SeverityLow)
	}
	if afterCvss != string(domain.SeverityCritical) {
		t.Errorf("severity after a 9.8 vector = %q, want %q: the score decides once the CVSS is edited",
			afterCvss, domain.SeverityCritical)
	}
	if afterManualPick != string(domain.SeverityLow) {
		t.Errorf("severity after picking a pill = %q, want %q", afterManualPick, domain.SeverityLow)
	}
	if afterSecondCvss == string(domain.SeverityLow) || afterSecondCvss == "" {
		t.Errorf("severity after editing the CVSS again = %q, want it to follow the new score", afterSecondCvss)
	}
}

// TestFindingRailSeverityAndCvssPresentationOverBrowser pins the two things task EDITOR-ADJUST-3
// changed about how severity looks, both of which have to survive a CSP that forbids inline styles:
// the CVSS score is a coloured number rather than a filled box, and the five pills sit on one line.
func TestFindingRailSeverityAndCvssPresentationOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var scoreBackground string
	var pillRows int
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 950),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		chromedp.Click(".peart-finding-edit", chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-editor .peart-sevpick", chromedp.ByQuery),
		chromedp.Evaluate(`getComputedStyle(
			document.querySelector("peart-finding-editor .peart-finding-rail .peart-cvss-summary")
		).backgroundColor`, &scoreBackground),
		// One line: every pill shares one top edge. Filtered away from
		// .peart-severity-adjustment-dialog specifically, not from "any dialog" -- the whole drawer
		// this element is mounted in is itself a <dialog> (dialog.peart-drawer--finding), so a bare
		// closest("dialog") would exclude the rail's own real pills too. Task SEVERITY-ADJUSTMENT's own
		// adjustment dialog reuses renderSeverityPills, a second set of .peart-sevpick-btn that exists
		// in the DOM (zero-sized, at 0,0) even while that dialog is closed -- an unfiltered query would
		// count that lone {top: 0} as its own row, on top of the real one, regardless of whether the
		// rail's own pills actually wrapped.
		chromedp.Evaluate(`new Set(Array.from(
			document.querySelectorAll("peart-finding-editor .peart-sevpick-btn")
		).filter((el) => !el.closest(".peart-severity-adjustment-dialog"))
			.map((el) => Math.round(el.getBoundingClientRect().top))).size`,
			&pillRows),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if scoreBackground != "rgba(0, 0, 0, 0)" {
		t.Errorf("CVSS score background = %q, want it transparent: the number carries the colour, not a box",
			scoreBackground)
	}
	if pillRows != 1 {
		t.Errorf("severity pills span %d rows, want them all on one", pillRows)
	}
}
