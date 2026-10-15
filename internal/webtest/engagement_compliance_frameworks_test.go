// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
)

// complianceCheckboxSelector finds the checkbox belonging to a compliance-framework label rendered
// exactly as PeartEngagementDetail's own _renderComplianceFrameworks names it ("NIST 800-53", "LGPD"
// or "GDPR"), mirroring framework_link_test.go's own frameworkCheckboxSelector for the taxonomy
// checklist -- the label text lives on the <label> itself, not the <input>, so this walks up from
// the input to its own label and matches on that. Scoped to .peart-compliance-framework-checklist, a
// class distinct from the taxonomy adoption list's own .peart-framework-checklist on purpose (task
// SELECTION-3), so the two checklists' own inputs never collide under a shared selector.
// complianceFrameworksSettled and complianceFrameworksNow are the same query read two ways: whether
// the engagement's saved compliance frameworks have reached a given count, and what they are. WaitFor
// answers the first, and the read that follows answers the second, once there is a settled answer to
// read (task WAITS-GIVE-UP-SAYING-WHAT-THEY-SAW).
const complianceFrameworksFetch = `(async () => {
	const page = await fetch("/api/v1/engagements?limit=50", { credentials: "same-origin" }).then((r) => r.json());
	const eng = page.items.find((e) => e.title === %[1]q);
	if (!eng) return null;
	const result = await fetch(
		"/api/v1/engagements/" + eng.id + "/compliance-frameworks", { credentials: "same-origin" },
	).then((r) => r.json());
	return result.frameworks;
})()`

// complianceFrameworksSettledFmt takes the title and the count it waits for.
const complianceFrameworksSettledFmt = `(async () => {
	const frameworks = await ` + complianceFrameworksFetch + `;
	return {done: !!frameworks && frameworks.length === %[2]d, seen: frameworks};
})()`

func complianceCheckboxSelector(label string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll(".peart-compliance-framework-checklist input")).find(
		(el) => el.closest("label")?.textContent.includes(%q)
	)`, label)
}

// complianceLoadWatcher reports when a GET of an engagement's own compliance-framework set has
// finished, which is what this test settles on before reading the read-only summary.
//
// PeartEngagementDetail renders that summary from its constructor's own always-on-NIST default and
// replaces it when _loadComplianceFrameworks resolves, with no state in between: "NIST 800-53"
// alone is what a card that is still loading and a card whose engagement has no opt-in both say.
// Reading the card the instant it becomes visible therefore asserts on whichever of the two arrived
// first, which is how this test failed three times in five (task
// ENGAGEMENT-COMPLIANCE-FRAMEWORKS-SAVE-LANDS: the PUT went out, the API held LGPD, and the summary
// had been read one render too early).
//
// What it waits for is the answer having arrived, never the text it is about to assert on -- the
// same settle signal requestHold (request_hold_test.go) uses. Waiting for
// the summary to say "LGPD" would make the assertion unable to fail: a product that stopped
// rendering what it loaded would time out mutely instead of reporting a wrong summary.
type complianceLoadWatcher struct {
	mu       sync.Mutex
	pending  map[network.RequestID]bool
	finished int
}

func newComplianceLoadWatcher(ctx context.Context) *complianceLoadWatcher {
	w := &complianceLoadWatcher{pending: map[network.RequestID]bool{}}
	chromedp.ListenTarget(ctx, func(ev any) {
		w.mu.Lock()
		defer w.mu.Unlock()
		switch e := ev.(type) {
		case *network.EventRequestWillBeSent:
			if e.Request.Method == "GET" && strings.HasSuffix(e.Request.URL, "/compliance-frameworks") {
				w.pending[e.RequestID] = true
			}
		case *network.EventLoadingFinished:
			if w.pending[e.RequestID] {
				delete(w.pending, e.RequestID)
				w.finished++
			}
		case *network.EventLoadingFailed:
			// Counted too: a load that failed is still an answer, and the summary's own catch leaves
			// the default in place. Swallowing it here would turn that into a mute timeout.
			if w.pending[e.RequestID] {
				delete(w.pending, e.RequestID)
				w.finished++
			}
		}
	})
	return w
}

// loads is how many compliance-framework reads have finished so far, the mark a wait is taken against.
func (w *complianceLoadWatcher) loads() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.finished
}

// waitForLoadSince blocks until a read that started after *mark has finished and the element has
// rendered it. The mark is read when the action runs, not when it is built, so it can be taken by an
// earlier action in the same chromedp.Tasks.
func (w *complianceLoadWatcher) waitForLoadSince(mark *int) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		for w.loads() <= *mark {
			select {
			case <-ctx.Done():
				return fmt.Errorf("no compliance-framework read finished after load #%d: %w", *mark, ctx.Err())
			case <-time.After(20 * time.Millisecond):
			}
		}
		return chromedp.Evaluate(
			`document.querySelector("peart-engagement-detail").updateComplete.then(() => true)`,
			nil, awaitPromise,
		).Do(ctx)
	})
}

// waitForCompliancePUT blocks until the save's own write has been sent, and names its absence when it
// never is.
//
// It runs before the poll that reads the API back, because the two failures are opposite repairs and
// the slower one used to hide the faster: a click swallowed by a re-render and a write that did not
// stick both ended as the poll expiring on "waiting for function failed: timeout", which points at
// neither (task ENGAGEMENT-COMPLIANCE-FRAMEWORKS-SAVE-LANDS).
func waitForCompliancePUT(requests *lockRequestCounter, want int) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.After(5 * time.Second)
		for requests.count("PUT") < want {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-deadline:
				return fmt.Errorf("no PUT /compliance-frameworks went out (%d sent, want %d): the save click "+
					"never reached the button", requests.count("PUT"), want)
			case <-time.After(20 * time.Millisecond):
			}
		}
		return nil
	})
}

// TestEngagementComplianceFrameworksToggleAndSave is task SELECTION-3's own end-to-end proof, the
// last piece of the compliance-framework-selection line (SELECTION-1 foundation, SELECTION-2 live
// report, SELECTION-2-FREEZE, PRIVACY-CROSSWALK): an admin can see and change which compliance
// frameworks an engagement's own report presents, NIST-800-53 always on and never a toggle, LGPD/GDPR
// opt-in -- the same toggle-checklist-save shape TestImportAndLinkFrameworkOverBrowser already proves
// for taxonomy adoption, against the real GET/PUT /engagements/{id}/compliance-frameworks routes
// (task SELECTION-1), never mocked.
func TestEngagementComplianceFrameworksToggleAndSave(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	// The PUT count separates a save that never left the page from one that left and did not stick
	// (task ENGAGEMENT-COMPLIANCE-FRAMEWORKS-SAVE-LANDS' own first question). It stays asserted: a
	// click swallowed by a re-render has to fail here, naming the missing request, rather than thirty
	// seconds later as an empty summary.
	requests := newRequestCounter(ctx, "/compliance-frameworks")
	loads := newComplianceLoadWatcher(ctx)
	var loadMark int

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := browserrun.Run(ctx,
		DesktopViewport(),
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	// The seeded engagement's own "Details" link, the same navigation a real admin would use --
	// mirrors framework_link_test.go's own frameworkRowLinkSel.

	var nistDisabled, nistChecked bool
	var readOnlyBeforeSave, freezeNoteText, alwaysOnNoteText string
	if err := browserrun.Run(ctx,
		chromedp.ActionFunc(func(context.Context) error { loadMark = loads.loads(); return nil }),
		ClickEngagementDetailsLink(admin.EngagementTitle),
		WaitForLocationContaining("/engagement.html?id="),
		OpenEngagementSettings(),
		chromedp.WaitVisible(`.peart-compliance-framework-checklist`, chromedp.ByQuery),
		loads.waitForLoadSince(&loadMark),
		chromedp.Text(`.peart-compliance-framework-checklist`, &readOnlyBeforeSave, chromedp.ByQuery),
		chromedp.Text(`.peart-compliance-framework-freeze-note`, &freezeNoteText, chromedp.ByQuery),
		ClickWhenStill(`.peart-compliance-framework-checklist ~ button.peart-button--secondary`),
		chromedp.WaitVisible(`.peart-compliance-framework-checklist input`, chromedp.ByQuery),
		chromedp.Evaluate(complianceCheckboxSelector("NIST 800-53")+".disabled", &nistDisabled),
		chromedp.Evaluate(complianceCheckboxSelector("NIST 800-53")+".checked", &nistChecked),
		chromedp.Text(`.peart-compliance-framework-note`, &alwaysOnNoteText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open settings, expand): %v", err)
	}

	if !strings.Contains(readOnlyBeforeSave, "NIST 800-53") {
		t.Errorf("read-only summary = %q, want it to mention NIST 800-53 (always on)", readOnlyBeforeSave)
	}
	if strings.Contains(readOnlyBeforeSave, "LGPD") {
		t.Errorf("read-only summary = %q, want no LGPD yet -- nothing has been saved", readOnlyBeforeSave)
	}
	if strings.TrimSpace(freezeNoteText) == "" {
		t.Error("freeze note is empty, want the one-line caveat about an already-released report")
	}
	if strings.TrimSpace(alwaysOnNoteText) == "" {
		t.Error("always-on note beside NIST is empty, want a short explanation it cannot be turned off")
	}
	if !nistDisabled {
		t.Error("NIST checkbox is not disabled, want it permanently checked and unclickable")
	}
	if !nistChecked {
		t.Error("NIST checkbox is not checked, want it always on")
	}

	// Check LGPD and save. The poll hits the real API directly, the same pattern
	// TestImportAndLinkFrameworkOverBrowser uses, since chromedp has no direct way to await a fetch
	// this test's own JS triggered via a click.
	var savedFrameworks []string
	if err := browserrun.Run(ctx,
		ClickFoundSeeing("the compliance checkbox labelled LGPD", complianceCheckboxSelector("LGPD"),
			RowTextsExpr(".peart-compliance-framework-checklist label")),
		ClickWhenStill(`.peart-compliance-framework-checklist ~ button.peart-button--primary`),
		waitForCompliancePUT(requests, 1),
		// Waited on and then read, rather than waited on by a poll that also captured the value: WaitFor
		// says what it saw when it gives up, and the read that follows is the same query once the answer
		// has settled.
		// Waited on and then read, rather than by a poll that also captured the value: WaitFor says what
		// it saw when it gives up, and the read that follows is the same query once the answer settled.
		WaitFor("the engagement to have two compliance frameworks saved",
			fmt.Sprintf(complianceFrameworksSettledFmt, admin.EngagementTitle, 2)),
		chromedp.Evaluate(fmt.Sprintf(complianceFrameworksFetch, admin.EngagementTitle), &savedFrameworks,
			awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (check LGPD, save): %v", err)
	}
	if got := requests.count("PUT"); got != 1 {
		t.Fatalf("PUT /compliance-frameworks went out %d time(s), want exactly 1 -- the save click never "+
			"reached the button, so nothing below says anything about persistence", got)
	}
	wantSaved := map[string]bool{"NIST-800-53": true, "LGPD": true}
	if len(savedFrameworks) != 2 || !wantSaved[savedFrameworks[0]] || !wantSaved[savedFrameworks[1]] {
		t.Fatalf("saved frameworks = %v, want exactly {NIST-800-53, LGPD} -- GDPR must never have been sent", savedFrameworks)
	}

	// Reopen settings (the drawer closed itself on save) and confirm the reload reflects the get:
	// LGPD now appears in the read-only summary, and reopening the checklist shows it checked.
	var readOnlyAfterSave string
	var lgpdCheckedAfterReload bool
	if err := browserrun.Run(ctx,
		chromedp.ActionFunc(func(context.Context) error { loadMark = loads.loads(); return nil }),
		chromedp.Reload(),
		OpenEngagementSettings(),
		chromedp.WaitVisible(`.peart-compliance-framework-checklist`, chromedp.ByQuery),
		loads.waitForLoadSince(&loadMark),
		chromedp.Text(`.peart-compliance-framework-checklist`, &readOnlyAfterSave, chromedp.ByQuery),
		ClickWhenStill(`.peart-compliance-framework-checklist ~ button.peart-button--secondary`),
		chromedp.WaitVisible(`.peart-compliance-framework-checklist input`, chromedp.ByQuery),
		chromedp.Evaluate(complianceCheckboxSelector("LGPD")+".checked", &lgpdCheckedAfterReload),
	); err != nil {
		t.Fatalf("chromedp.Run (reload, verify persisted): %v", err)
	}
	if !strings.Contains(readOnlyAfterSave, "LGPD") {
		t.Errorf("read-only summary after reload = %q, want it to mention the saved LGPD", readOnlyAfterSave)
	}
	if !lgpdCheckedAfterReload {
		t.Error("LGPD checkbox after reload = unchecked, want it checked -- the load must reflect what the get returned")
	}

	// Uncheck LGPD and save again: the set reverts to {NIST-800-53} alone.
	var revertedFrameworks []string
	if err := browserrun.Run(ctx,
		ClickFoundSeeing("the compliance checkbox labelled LGPD", complianceCheckboxSelector("LGPD"),
			RowTextsExpr(".peart-compliance-framework-checklist label")),
		ClickWhenStill(`.peart-compliance-framework-checklist ~ button.peart-button--primary`),
		waitForCompliancePUT(requests, 2),
		WaitFor("the engagement to be back to one compliance framework",
			fmt.Sprintf(complianceFrameworksSettledFmt, admin.EngagementTitle, 1)),
		chromedp.Evaluate(fmt.Sprintf(complianceFrameworksFetch, admin.EngagementTitle), &revertedFrameworks,
			awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (uncheck LGPD, save): %v", err)
	}
	if got := requests.count("PUT"); got != 2 {
		t.Errorf("PUT /compliance-frameworks went out %d time(s) in total, want 2 -- the second save's own "+
			"click was swallowed", got)
	}
	if len(revertedFrameworks) != 1 || revertedFrameworks[0] != "NIST-800-53" {
		t.Errorf("frameworks after unchecking LGPD = %v, want exactly [NIST-800-53]", revertedFrameworks)
	}

	watcher.Assert(t)
}
