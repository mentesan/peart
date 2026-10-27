// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// These four are the same experiment as late_answer_discarded_test.go's, on the four screens where
// the late write is only shown: nothing is saved through it and nothing acts on it, so each test
// ends at the screen instead of going on to assert what reached the server (task
// THE-ANSWER-IS-DROPPED-WHEN-NOBODY-ASKED-ANY-MORE, step 2c).
//
// Only shown is not the same as harmless, and the cut that picked these four out of the eight that
// remained says why: the wrong display is persistent, because no interaction the reader would
// naturally make next re-reads, and in three of the four it is indistinguishable from a correct
// one. A number, an empty table and a compliance review all read as answers, not as failures.
//
// Three of the four hide rather than add -- the engagement-wide count replaced by a narrower one,
// a framework's inactive test cases gone, the portfolio under a scope nobody asked for -- which is
// the direction that cannot be seen, because what is missing leaves nothing on screen to doubt.

// TestTheReleaseDialogDropsTheReviewOfTheReportItLeft covers the release checkpoint, which is the
// one of the four whose reader acts right after reading: the DPO opens the dialog to read every
// finding in the report's manifest with its live compliance controls, and then releases.
//
// The review of a report the dialog has left used to land in the dialog of the one it moved to,
// and both lists are findings of the same engagement, so nothing about the wrong one reads as
// wrong. The release itself goes to _releaseReportId, which is the report that was clicked, so the
// document released is right and the screen is the only thing that lied.
func TestTheReleaseDialogDropsTheReviewOfTheReportItLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	left := unreleasedReportOverFinding(t, app, app.Demo.FindingID[domain.SeverityCritical], "Perfil do deixado")
	stay := unreleasedReportOverFinding(t, app, app.Demo.FindingID[domain.SeverityLow], "Perfil do escolhido")

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	openRelease := func(reportID string) chromedp.Action {
		return ClickFoundSeeing("the release button of report "+reportID,
			`document.querySelector('.peart-report-card[data-report-id="`+reportID+`"]')
				?.querySelector(".peart-report-actions button")`,
			`Array.from(document.querySelectorAll(".peart-report-card")).map((c) => c.dataset.reportId)`)
	}
	// The dialog is only in the tree while _releaseReportId is set, so this reads both at once:
	// which report it is about, and the findings it is offering for review.
	reviewOnScreen := `(() => {
		const el = document.querySelector("peart-reports-list");
		const titles = Array.from(document.querySelectorAll(".peart-compliance-review-finding-title"))
			.map((n) => n.textContent.trim());
		return {report: el ? el._releaseReportId : null, titles};
	})()`

	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the reports screen", chromedp.Navigate(
			app.BaseURL() + "/reports.html?engagement=" + app.Demo.EngagementID)},
		Step{"the cards are listed", chromedp.WaitVisible(".peart-report-card", chromedp.ByQuery)},
		Step{"hold the compliance review of the report that will be left",
			hold.holdPatterns(exactRead("*://*:*/api/v1/reports/" + left + "/compliance-review"))},
		Step{"press Liberar on the report that will be left", openRelease(left)},
		Step{"its review is in flight", hold.waitPausedN(1)},
		// The dialog has to actually be shut before the other one is opened: showModal() on an open
		// dialog throws, and _openReleaseDialog does not check. Esc is how a reader closes it, and
		// it is the path that clears _releaseReportId through the dialog's own close event.
		Step{"close the dialog", chromedp.KeyEvent("\u001b")},
		// The close event of a <dialog> is queued, not dispatched inline, so _releaseReportId is
		// still the first report for a task after Esc. Clicking the second button inside that
		// window lets _onReleaseDialogClose land after _openReleaseDialog and clear the report it
		// just set, which is a race the test introduces and a reader never produces.
		Step{"the dialog is on no report any more",
			WaitFor("the dialog closed", `(() => {
			const el = document.querySelector("peart-reports-list");
			return {done: !!el && el._releaseReportId === "", seen: el ? el._releaseReportId : null};
		})()`)},
		Step{"press Liberar on the other report", openRelease(stay)},
		// The other report's own review has to have landed before the held one is let go, or the
		// held one is not the late answer at all (late_answer_discarded_test.go's own note on the
		// race this ordering exists to prevent).
		Step{"the other report's own review has landed",
			hold.waitGetsFinished("/reports/"+stay+"/compliance-review", 1)},
		Step{"the dialog is on the other report and shows its finding",
			WaitFor("the review of the report on screen", `(() => {
			const s = `+reviewOnScreen+`;
			return {
				done: s.report === "`+stay+`" && s.titles.some((t) => t.includes("low")),
				seen: s,
			};
		})()`)},
		Step{"let the review of the report left through", hold.release()},
		Step{"that late answer has arrived", hold.waitReleasedFinished()},
		// The network having answered is not the write having run: asserting a negative right after
		// waitReleasedFinished would be satisfied by the state from before the late write.
		Step{"give the late write its chance to land", chromedp.Sleep(1500 * time.Millisecond)},
		Step{"the dialog still offers only the review of the report on screen",
			WaitFor("the review of the report on screen, after the late answer", `(() => {
			const s = `+reviewOnScreen+`;
			return {
				done: s.report === "`+stay+`" && s.titles.some((t) => t.includes("low")) &&
					!s.titles.some((t) => t.includes("critical")),
				seen: s,
			};
		})()`)},
	)
	watcher.Assert(t)
}

// unreleasedReportOverFinding puts a ready, unreleased document into the demo engagement whose
// manifest is exactly one finding, which is what the compliance review reads
// (store.ComplianceReviewForRelease joins generated_report_revision). Straight through the store
// rather than through the queue, the same reason report_withdraw_cascade_test.go's own fixture
// gives: what is being tested is the screen.
func unreleasedReportOverFinding(t *testing.T, app *App, findingID, profileName string) string {
	t.Helper()
	ctx := context.Background()
	published, err := app.Store.Publish(ctx, app.Demo.EngagementID, findingID, "", nil)
	if err != nil {
		t.Fatalf("Publish(%s): %v", findingID, err)
	}
	r, err := app.Store.CreateGeneratedReport(ctx, app.Demo.EngagementID, nil, profileName,
		domain.ReportFormatPDF, domain.ReportDocumentKindFull, "pt-BR", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport(%s): %v", profileName, err)
	}
	if _, err := app.Store.FinalizeGeneratedReport(ctx, app.Demo.EngagementID, r.ID, []byte("documento"),
		[]string{published.Revision.ID}, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport(%s): %v", profileName, err)
	}
	return r.ID
}

// TestTheFindingsHeaderDropsTheCountOfTheAssetItLeft covers the one number on the findings screen
// that is read as the context of everything below it. Clearing the asset chip widens the list and
// calls _loadHeaderRollup again, so the narrow scan and the wide one are in flight together; the
// narrow one landing last used to leave the engagement-wide screen counting one asset.
//
// Nothing re-reads it afterwards: the count deliberately does not move when the severity, class or
// state filters are toggled (_loadHeaderRollup's own doc comment), so only a severity edit or a
// reload would ever correct it. And a count cannot be checked by looking at it.
func TestTheFindingsHeaderDropsTheCountOfTheAssetItLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	// The demo seed puts all five findings on one asset, which would make the scoped count and the
	// engagement-wide one identical and the test unable to tell them apart. A sixth finding on a
	// second asset is the whole difference: 5 under the chip, 6 without it.
	other, err := app.Store.CreateAsset(ctx0, app.Demo.EngagementID, store.AssetInput{
		Name: "Segundo ativo", Kind: domain.AssetKindAPI, TestType: domain.TestTypeGrayBox,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	if _, err := app.Store.CreateFinding(ctx0, app.Demo.EngagementID, store.FindingInput{
		AssetID: other.ID, Title: "Achado do segundo ativo", Class: domain.FindingClassVulnerability,
		Severity: domain.SeverityCritical, Disposition: domain.DispositionNone,
		ExecutiveSummary: "Resumo.", TechnicalDescription: "Descrição.", Recommendation: "Recomendação.",
	}, &app.Demo.Admin.UserID); err != nil {
		t.Fatalf("CreateFinding on the second asset: %v", err)
	}

	ctx, cancel := newBrowserContext(ctx0)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	// The visible number first, because that is what this test is about, with the element's own
	// counts beside it so a failure says which scan won rather than only that a digit is wrong.
	headerOnScreen := `(() => {
		const el = document.querySelector("peart-findings-list");
		const metric = document.querySelector(".peart-findings-header-rollup .peart-rollup-metric-value");
		return {
			total: metric ? metric.textContent.trim() : null,
			counts: el ? el._headerCounts : null,
			asset: el ? el.assetId : null,
		};
	})()`

	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		// Held before navigating, not after: the scoped scan is part of the screen's own load, so
		// there is no moment after it in which to install the hold.
		Step{"hold the scan scoped to the asset the screen arrives on",
			hold.holdPatterns(exactRead(
				"*://*:*/api/v1/engagements/" + app.Demo.EngagementID + "/findings?asset_id=" + app.Demo.AssetID))},
		Step{"open the findings screen filtered by that asset", chromedp.Navigate(
			app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID +
				"&asset=" + app.Demo.AssetID)},
		Step{"the scoped scan is in flight", hold.waitPausedN(1)},
		Step{"the asset chip is there", chromedp.WaitVisible(".peart-findings-asset-chip", chromedp.ByQuery)},
		Step{"clear the asset chip", ClickWhenStill(".peart-findings-asset-chip-clear")},
		// The engagement-wide scan is the only read whose URL ends at /findings: the list's own
		// reads carry sort, and the held one carries asset_id.
		Step{"the engagement-wide scan has landed", hold.waitGetsFinished("/findings", 1)},
		Step{"the header counts the whole engagement",
			WaitFor("the header rollup after the chip was cleared", `(() => {
			const s = `+headerOnScreen+`;
			return {done: s.total === "6" && s.counts && s.counts.critical === 2, seen: s};
		})()`)},
		Step{"let the scoped scan through", hold.release()},
		Step{"that late answer has arrived", hold.waitReleasedFinished()},
		Step{"give the late write its chance to land", chromedp.Sleep(1500 * time.Millisecond)},
		Step{"the header still counts the whole engagement",
			WaitFor("the header rollup after the late answer", `(() => {
			const s = `+headerOnScreen+`;
			return {done: s.total === "6" && s.counts && s.counts.critical === 2, seen: s};
		})()`)},
	)
	watcher.Assert(t)
}

// TestThePortfolioDropsTheScopeItLeft covers the Painel, where the race is the ordinary one: the
// scope select is deliberately live while the panel loads (_renderActions says so), so the first
// load and a scope change are in flight together on every visit that starts with one.
//
// The direction that matters is this one, "mine" asked for and "all" answered, because the demo
// administrator is a member of no engagement: the panel then shows work that is not theirs under a
// selector that says it is only theirs. The other direction hides.
func TestThePortfolioDropsTheScopeItLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	panelOnScreen := `(() => {
		const el = document.querySelector("peart-portfolio-dashboard");
		return {
			scope: el ? el._scope : null,
			status: el ? el._status : null,
			engagements: Array.from(document.querySelectorAll(".peart-portfolio-eng-title"))
				.map((n) => n.textContent.trim()),
		};
	})()`

	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"hold the dashboard of the scope the page opens on",
			hold.holdPatterns(exactRead("*://*:*/api/v1/portfolio/dashboard?scope=all"))},
		Step{"open the Painel", chromedp.Navigate(app.BaseURL() + "/")},
		Step{"its first load is in flight", hold.waitPausedN(1)},
		Step{"narrow the scope to só os meus", SelectOptionWithValuePrefix(".peart-portfolio-scope", "mine")},
		Step{"the narrowed dashboard has landed", hold.waitGetsFinished("scope=mine", 1)},
		Step{"the panel shows no engagement, which is what this administrator is a member of",
			WaitFor("the panel under the narrowed scope", `(() => {
			const s = `+panelOnScreen+`;
			return {done: s.scope === "mine" && s.status === "ready" && s.engagements.length === 0, seen: s};
		})()`)},
		Step{"let the wider dashboard through", hold.release()},
		Step{"that late answer has arrived", hold.waitReleasedFinished()},
		Step{"give the late write its chance to land", chromedp.Sleep(1500 * time.Millisecond)},
		Step{"the panel still answers the scope on the selector",
			WaitFor("the panel after the late answer", `(() => {
			const s = `+panelOnScreen+`;
			return {done: s.scope === "mine" && s.engagements.length === 0, seen: s};
		})()`)},
	)
	watcher.Assert(t)
}

// TestTheFrameworkDrawerDropsTheQuestionItLeft covers the one place a deactivated test case can be
// seen at all. Expanding a framework loads its active-only cases, so ticking "mostrar casos de
// teste inativos" right after puts two reads of the same framework in flight asking different
// questions; the active-only one landing last used to empty the table while the box stayed ticked.
//
// What makes it worse than a wrong row is the conclusion it invites. The table reads as "there is
// no inactive test case here", and _toggleShowInactive's own comment says what follows from
// believing it: ListTestCases alone never surfaces a deactivated case again, so it stays
// unreachable for good.
func TestTheFrameworkDrawerDropsTheQuestionItLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const frameworkID = "webtest-stale-framework"
	const frameworkName = "Framework com caso desativado"
	seedFrameworkWithDeactivatedCase(t, app, frameworkID, frameworkName)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	// The box and the table together, because the defect is the contradiction between them: a
	// ticked box over a table with no inactive case in it.
	drawerOnScreen := `(() => {
		const box = document.querySelector('dialog.peart-drawer .peart-filter-check input[type="checkbox"]');
		const codes = Array.from(document.querySelectorAll("dialog.peart-drawer table.peart-table tbody tr"))
			.map((row) => row.children[0].textContent.trim());
		return {showInactive: box ? box.checked : null, codes};
	})()`

	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the frameworks screen", chromedp.Navigate(app.BaseURL() + "/frameworks.html")},
		Step{"the framework is listed", WaitFor("the seeded framework in the table", `(() => {
			const names = Array.from(document.querySelectorAll("peart-framework-list tbody tr"))
				.map((row) => row.children[0].textContent.trim());
			return {done: names.includes("`+frameworkName+`"), seen: names};
		})()`)},
		Step{"hold the active-only read the drawer opens with",
			hold.holdPatterns(exactRead("*://*:*/api/v1/frameworks/" + frameworkID + "/test-cases"))},
		// Found by selector and not by the button's own label: the row carries exactly one button,
		// and matching on text would tie this test to whichever locale the screen happens to be in.
		Step{"open the framework drawer",
			ClickFoundSeeing("the view button of the seeded framework's row",
				RowChildExpr("peart-framework-list tbody tr", frameworkName, "button"),
				RowTextsExpr("peart-framework-list tbody tr"))},
		Step{"its active-only read is in flight", hold.waitPausedN(1)},
		Step{"ask for the inactive cases too",
			ClickWhenStill(`dialog.peart-drawer .peart-filter-check input[type="checkbox"]`)},
		Step{"the read that includes them has landed", hold.waitGetsFinished("include_inactive=true", 1)},
		Step{"the deactivated case is on the table",
			WaitFor("the drawer under the ticked box", `(() => {
			const s = `+drawerOnScreen+`;
			return {done: s.showInactive === true && s.codes.includes("TC-INATIVO"), seen: s};
		})()`)},
		Step{"let the active-only read through", hold.release()},
		Step{"that late answer has arrived", hold.waitReleasedFinished()},
		Step{"give the late write its chance to land", chromedp.Sleep(1500 * time.Millisecond)},
		Step{"the deactivated case is still on the table",
			WaitFor("the drawer after the late answer", `(() => {
			const s = `+drawerOnScreen+`;
			return {done: s.showInactive === true && s.codes.includes("TC-INATIVO"), seen: s};
		})()`)},
	)
	watcher.Assert(t)
}

// seedFrameworkWithDeactivatedCase writes a framework nobody adopted, with one active test case and
// one deactivated, straight through the database: there is no production path to create either
// outside a catalogue import (App.DB's own doc comment, the same gap coverage_test.go's own fixture
// names). Not adopted matters, because that is what leaves the drawer's own edit affordances, the
// show-inactive box among them, on screen.
func seedFrameworkWithDeactivatedCase(t *testing.T, app *App, frameworkID, name string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := app.DB.ExecContext(ctx, `
		INSERT INTO framework (id, slug, name, version, is_seed, is_active, created_at, updated_at)
		VALUES (?, ?, ?, '1.0', 0, 1, ?, ?)`,
		frameworkID, frameworkID, name, now, now,
	); err != nil {
		t.Fatalf("seed framework: %v", err)
	}
	categoryID := frameworkID + "-cat"
	if _, err := app.DB.ExecContext(ctx, `
		INSERT INTO test_case_category (id, framework_id, code, name, position) VALUES (?, ?, 'A', 'Categoria A', 0)`,
		categoryID, frameworkID,
	); err != nil {
		t.Fatalf("seed category: %v", err)
	}
	cases := []struct {
		id, code, title string
		active          int
	}{
		{frameworkID + "-tc-1", "TC-ATIVO", "Caso de teste ativo", 1},
		{frameworkID + "-tc-2", "TC-INATIVO", "Caso de teste desativado", 0},
	}
	for i, c := range cases {
		if _, err := app.DB.ExecContext(ctx, `
			INSERT INTO test_case (id, framework_id, category_id, code, title, position, is_active)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			c.id, frameworkID, categoryID, c.code, c.title, i, c.active,
		); err != nil {
			t.Fatalf("seed test case %s: %v", c.code, err)
		}
	}
}
