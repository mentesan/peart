package webtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// compliancePattern is the engagement's own compliance-framework read, the request these cases hold
// and fail on purpose.
const compliancePattern = "*://*:*/api/v1/engagements/*/compliance-frameworks"

// complianceListExpr reads the compliance section the way the two questions it has to answer are
// asked: what the read-only list claims, and what the edit checklist lets an admin do.
//
// The optional frameworks are read from the summary list alone. The edit checklist repeats NIST, so
// a reading taken over the whole section would find "NIST 800-53" twice and say nothing about which
// list said it.
const complianceListExpr = `(() => {
	const el = document.querySelector("peart-engagement-detail");
	const lists = document.querySelectorAll(".peart-compliance-framework-checklist");
	const summary = lists[0];
	const edit = lists[1];
	const count = (root, cls) => (root ? root.querySelectorAll(cls).length : 0);
	const save = document.querySelector(".peart-compliance-framework-checklist ~ button.peart-button--primary");
	const text = summary ? summary.textContent : "";
	return {
		status: el ? el._complianceStatus : "",
		pageStatus: el ? el._status : "",
		nist: text.includes("NIST 800-53"),
		optional: text.includes("LGPD") || text.includes("GDPR"),
		pending: count(summary, ".peart-compliance-framework-unknown--pending"),
		failed: count(summary, ".peart-compliance-framework-unknown--failed"),
		editPending: count(edit, ".peart-compliance-framework-unknown--pending"),
		editFailed: count(edit, ".peart-compliance-framework-unknown--failed"),
		offered: document.querySelectorAll(
			".peart-compliance-framework-checklist input:not([disabled])").length,
		saveDisabled: save ? save.disabled : null,
		freezeNote: !!document.querySelector(".peart-compliance-framework-freeze-note"),
	};
})()`

type complianceList struct {
	Status       string `json:"status"`
	PageStatus   string `json:"pageStatus"`
	NIST         bool   `json:"nist"`
	Optional     bool   `json:"optional"`
	Pending      int    `json:"pending"`
	Failed       int    `json:"failed"`
	EditPending  int    `json:"editPending"`
	EditFailed   int    `json:"editFailed"`
	Offered      int    `json:"offered"`
	SaveDisabled *bool  `json:"saveDisabled"`
	FreezeNote   bool   `json:"freezeNote"`
}

func (c complianceList) saveIsDisabled() bool { return c.SaveDisabled != nil && *c.SaveDisabled }

// TestComplianceChecklistDoesNotClaimCompleteness is task
// COMPLIANCE-CHECKLIST-DOES-NOT-CLAIM-COMPLETENESS' own proof, over the three states the same list
// used to draw identically.
//
// "NIST 800-53" alone meant both "this engagement opted into nothing" and "the read has not come
// back", on the screen that decides which crosswalks the delivered report presents. It cost a full
// investigation round in ENGAGEMENT-COMPLIANCE-FRAMEWORKS-SAVE-LANDS, where a browser test asserting
// on the render before the load looked exactly like a server losing a write.
//
// NIST itself is never in question: it is the installation's own always-on baseline, true before any
// read, and it appears in all three states. What must not be claimed before it is known is the
// absence of the opt-in frameworks.
func TestComplianceChecklistDoesNotClaimCompleteness(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := watchClassificationRequests(ctx)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	RunSteps(ctx, t,
		Step{"open the login page", chromedp.Navigate(baseURL + "/")},
		Step{"the login form is there", chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery)},
		Step{"type the email", setInputValue(`input[name="email"]`, admin.Email)},
		Step{"type the password", setInputValue(`input[name="password"]`, admin.Password)},
		Step{"submit the credentials", chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery)},
		Step{"the second factor is asked", chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery)},
		Step{"type the code", setInputValue(`input[name="code"]`, code)},
		Step{"submit the code", chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery)},
		Step{"the portfolio is there", chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery)},
	)

	rowLinkSel := fmt.Sprintf(
		`Array.from(document.querySelectorAll(".peart-portfolio-engagements-card a")).find(
			(a) => a.closest(".peart-portfolio-eng").textContent.includes(%q) && a.textContent.includes("Details")
		)`, admin.EngagementTitle,
	)

	var whileLoading, whenReady, whenFailed complianceList
	RunSteps(ctx, t,
		Step{"hold the compliance read", hold.holdPatterns(
			[]*fetch.RequestPattern{{URLPattern: compliancePattern}})},
		Step{"open the engagement", chromedp.Evaluate(rowLinkSel+".click()", nil)},
		Step{"the engagement page is up", WaitForLocationContaining("/engagement.html?id=")},
		Step{"open its settings", OpenEngagementSettings()},
		Step{"the compliance section is on screen",
			chromedp.WaitVisible(".peart-compliance-framework-checklist", chromedp.ByQuery)},
		Step{"the page asked for the set", hold.waitPausedN(1)},
		// Expanded while the answer is still held: this is the state an admin can reach and act in,
		// and criterion 4 is about what the screen lets them do there.
		Step{"open the edit checklist", ClickWhenStill(
			".peart-compliance-framework-checklist ~ button.peart-button--secondary")},
		Step{"the checklist is open", chromedp.WaitVisible(
			".peart-compliance-framework-checklist ~ button.peart-button--primary", chromedp.ByQuery)},
		Step{"read the list while the answer is held", chromedp.Evaluate(complianceListExpr, &whileLoading)},

		Step{"let the read through", hold.release()},
		Step{"the read answered", chromedp.Poll(
			`document.querySelector("peart-engagement-detail")._complianceStatus === "ready"`, nil)},
		Step{"read the list once answered", chromedp.Evaluate(complianceListExpr, &whenReady)},

		Step{"make the next read fail", chromedp.ActionFunc(func(ctx context.Context) error {
			return network.SetBlockedURLs().WithURLPatterns(
				[]*network.BlockPattern{{URLPattern: compliancePattern, Block: true}}).Do(ctx)
		})},
		Step{"load the page again", chromedp.Reload()},
		Step{"open its settings again", OpenEngagementSettings()},
		Step{"the compliance section is on screen again",
			chromedp.WaitVisible(".peart-compliance-framework-checklist", chromedp.ByQuery)},
		// Waited on after the drawer is opened, never before: the detail element is mounted by the
		// drawer itself (engagement-dashboard.js mounts one per section, lazily), so there is nothing
		// to ask until then. And what is waited for is the read having settled, not the state the
		// assertion is about: waiting for "error" would turn a failure treated as an answer into a
		// mute timeout instead of a report saying the list called it ready.
		Step{"the read settled", chromedp.Poll(
			`document.querySelector("peart-engagement-detail")._complianceStatus !== "loading"`, nil)},
		Step{"open the edit checklist again", ClickWhenStill(
			".peart-compliance-framework-checklist ~ button.peart-button--secondary")},
		Step{"the checklist is open again", chromedp.WaitVisible(
			".peart-compliance-framework-checklist ~ button.peart-button--primary", chromedp.ByQuery)},
		Step{"read the list after the failure", chromedp.Evaluate(complianceListExpr, &whenFailed)},
	)
	watcher.Assert(t)

	// Criterion 5, asked of every state before anything else: NIST is a fact of the model, not an
	// answer, and hiding it while a read is in flight would be the opposite mistake.
	for _, tc := range []struct {
		state string
		got   complianceList
	}{{"loading", whileLoading}, {"ready", whenReady}, {"error", whenFailed}} {
		if !tc.got.NIST {
			t.Errorf("%s: the list does not name NIST 800-53, want the always-on baseline shown in every "+
				"state", tc.state)
		}
	}

	// Criterion 1: an unanswered read is not an answer about LGPD and GDPR.
	if whileLoading.Status != "loading" {
		t.Fatalf("the list was in %q while its read was held, want loading: this run never reached the "+
			"state it is about", whileLoading.Status)
	}
	if whileLoading.Optional {
		t.Error("the list names an opt-in framework while its read is still in flight, want none claimed " +
			"either way yet")
	}
	if whileLoading.Pending != 1 || whileLoading.EditPending != 1 {
		t.Errorf("pending rows while the read is held = %d in the summary and %d in the edit checklist, "+
			"want one each: without it this state is the same pixel as an engagement that opted into "+
			"nothing", whileLoading.Pending, whileLoading.EditPending)
	}
	if whileLoading.Failed+whileLoading.EditFailed != 0 {
		t.Errorf("failed rows while the read is merely slow = %d, want 0",
			whileLoading.Failed+whileLoading.EditFailed)
	}
	// Criterion 4: nothing to tick, and nothing to save, over a set that has not arrived.
	if whileLoading.Offered != 0 {
		t.Errorf("%d opt-in checkbox(es) offered while the set is unknown, want 0: ticking one and saving "+
			"writes what the screen guessed", whileLoading.Offered)
	}
	if !whileLoading.saveIsDisabled() {
		t.Error("the save button is enabled while the set is unknown, want it refused: this write replaces " +
			"the whole set, so saving now drops whatever was already opted in")
	}

	// Criterion 2: once answered, NIST alone is the answer, and it says so by no longer saying it does
	// not know.
	if whenReady.Optional {
		t.Errorf("the answered list names an opt-in framework for an engagement that has none: %+v", whenReady)
	}
	if whenReady.Pending+whenReady.EditPending != 0 || whenReady.Failed+whenReady.EditFailed != 0 {
		t.Errorf("answered lists still carry %d pending and %d failed row(s), want none: the answer arrived",
			whenReady.Pending+whenReady.EditPending, whenReady.Failed+whenReady.EditFailed)
	}
	if whenReady.Offered != 2 {
		t.Errorf("opt-in checkboxes offered once the set is known = %d, want 2 (LGPD and GDPR)",
			whenReady.Offered)
	}
	if whenReady.saveIsDisabled() {
		t.Error("the save button is still refused once the set is known, want it usable")
	}

	// Criterion 3: a failure is its own state, told apart from both, and the screen still works.
	if whenFailed.Status != "error" {
		t.Fatalf("the list settled on %q with its read blocked, want error: a read that never happened is "+
			"being presented as this engagement's answer", whenFailed.Status)
	}
	if whenFailed.Failed != 1 || whenFailed.EditFailed != 1 {
		t.Errorf("failed rows after a blocked read = %d in the summary and %d in the edit checklist, want "+
			"one each: a read that did not happen is neither a pending one nor an engagement with no "+
			"opt-in", whenFailed.Failed, whenFailed.EditFailed)
	}
	if whenFailed.Pending+whenFailed.EditPending != 0 {
		t.Errorf("pending rows after the read already failed = %d, want 0: it is not going to resolve",
			whenFailed.Pending)
	}
	if whenFailed.Optional {
		t.Error("the list names an opt-in framework after a read that failed, want nothing claimed")
	}
	if whenFailed.Offered != 0 || !whenFailed.saveIsDisabled() {
		t.Errorf("after a failed read the checklist offers %d checkbox(es) with save disabled=%v, want 0 "+
			"and true: saving here would write the screen's guess over the real set",
			whenFailed.Offered, whenFailed.saveIsDisabled())
	}
	if whenFailed.PageStatus != "ready" || !whenFailed.FreezeNote {
		t.Errorf("after a failed read the page is in %q with the section's own note present=%v, want the "+
			"rest of the screen still usable", whenFailed.PageStatus, whenFailed.FreezeNote)
	}
}
