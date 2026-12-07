// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// frameworkStaleDescriptionExpr reads, in one round trip taken beside the assertion's own, the whole
// accessibility contract of the warning that rides above stale rows: the table is there, it names a
// description, that description exists, it sits inside a role="alert", it says something, and it
// carries exactly one retry.
//
// Asked this way round, from the table outwards, rather than by looking the warning up by its own
// style class. A class answers "is it painted"; what this has to answer is "does a reader who lands
// on these rows find out they may be wrong", and the chain table -> aria-describedby -> role is that
// question. A warning that lost its id, or whose role was dropped to a colour, keeps its class and
// fails here (task THE-FAILED-REFRESH-KEEPS-THE-ROWS).
const frameworkStaleDescriptionExpr = `(() => {
	const host = document.querySelector("peart-framework-list");
	const table = host ? host.querySelector("table.peart-table--card") : null;
	if (!table) {
		return { table: false, describedBy: "(no table)", role: "(no table)", text: "(no table)" };
	}
	const id = table.getAttribute("aria-describedby");
	const described = id ? document.getElementById(id) : null;
	const notice = described ? described.closest('[role="alert"]') : null;
	return {
		table: true,
		describedBy: id || "(none)",
		describedExists: !!described,
		role: notice ? notice.getAttribute("role") : "(none)",
		text: described ? described.textContent.replace(/\s+/g, " ").trim() : "(none)",
		retryCount: notice ? notice.querySelectorAll("button").length : 0,
	};
})()`

// frameworkStaleDescription is what frameworkStaleDescriptionExpr returns.
type frameworkStaleDescription struct {
	Table           bool   `json:"table"`
	DescribedBy     string `json:"describedBy"`
	DescribedExists bool   `json:"describedExists"`
	Role            string `json:"role"`
	Text            string `json:"text"`
	RetryCount      int    `json:"retryCount"`
}

// waitFrameworkListReadFailed waits until a failed list read has been rendered for.
//
// It waits on _status reaching "error" and never on the rows the assertions then read, for the
// reason docs/browser-test-conventions.md's own "a espera é pelo efeito do gesto" gives: a wait
// written on the asserted value cannot fail, it can only expire. And it awaits updateComplete,
// because _load assigns _status synchronously in its own catch: read without that await it answers
// true before Lit has re-rendered, so an assertion taken there would pass over a table the template
// had not yet had the chance to remove, and would stay green under the mutation it exists to catch.
func waitFrameworkListReadFailed() chromedp.Action {
	return WaitFor("the framework list to have rendered for a failed list read", `(async () => {
		const host = document.querySelector("peart-framework-list");
		if (!host) return { done: false, seen: { host: false } };
		await host.updateComplete;
		const rows = document.querySelectorAll("peart-framework-list table.peart-table--card tbody tr");
		return {
			done: host._status === "error",
			seen: { status: host._status, items: host._items.length, rows: rows.length },
		};
	})()`)
}

// frameworkLoadCountKey is where the injected counter below keeps its tally.
//
// sessionStorage rather than a field on window, because this case navigates before the component
// exists: a window counter starts again at the document that brings the list, and the question a
// failure here has to answer is how many reads the list started since the case started.
const frameworkLoadCountKey = "__peart_webtest_framework_load_calls"

// frameworkLoadCounterScript counts every _load the framework list starts, by wrapping the
// registration of the element rather than the product's own source.
//
// Instrumentation of the run and never of the product, which is this task's own contract: nothing in
// web/js/ gains a counter, and nothing shipped can tell this script ran. It is wanted because
// _status says what the list is doing now and cannot say how many times it read: a list sitting in
// "ready" after one read and a list sitting in "ready" after three are the same field and opposite
// histories, and the second is a read that came after the failure and took the warning away.
//
// It wraps customElements.define, and that is why this has to be a script installed before the
// document rather than an evaluation taken once the page is up: define upgrades the matching
// elements already in the document synchronously, so connectedCallback has run and its own first
// _load has been started before any whenDefined callback or any later evaluation could reach the
// prototype. Wrapping the registration is what catches that first call.
//
// The wrapper calls through with the same receiver and the same arguments and returns what the
// original returns, so nothing about the component's behaviour changes. That is a claim and not a
// proof, and criterion 3 of this task is the repetition that measures it.
const frameworkLoadCounterScript = `(() => {
	const KEY = "` + frameworkLoadCountKey + `";
	const define = customElements.define.bind(customElements);
	customElements.define = (name, ctor, options) => {
		if (name === "peart-framework-list" && ctor && ctor.prototype &&
			typeof ctor.prototype._load === "function") {
			const inner = ctor.prototype._load;
			ctor.prototype._load = function (...args) {
				try {
					sessionStorage.setItem(KEY, String(Number(sessionStorage.getItem(KEY) || "0") + 1));
				} catch (err) {
					// A tally that cannot be written is a tally lost, never a call refused: this must
					// not be able to change what the component does.
				}
				return inner.apply(this, args);
			};
		}
		return define(name, ctor, options);
	};
})()`

// countFrameworkListLoads installs frameworkLoadCounterScript for every document this case loads.
// It goes first in the sequence: a script registered after a navigation does not apply to the
// document that navigation already brought.
func countFrameworkListLoads() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		if _, err := page.AddScriptToEvaluateOnNewDocument(frameworkLoadCounterScript).Do(ctx); err != nil {
			return fmt.Errorf("install the framework list's own _load counter: %w", err)
		}
		return nil
	})
}

// frameworkListGiveUpExpr reads, as one JSON string, everything about the list that tells the ways of
// giving up apart: the status it is in, the rows it holds, the rows it rendered, whether any
// role="alert" exists under the host at all and what it says, which full-width states are on screen,
// and how many _load calls the counter has seen.
//
// Absence is text here and never an exception, deliberately: a diagnosis taken on the way to a
// failure that is already decided must not be able to fail. A missing host, an _items that is not an
// array and a sessionStorage that refuses all answer as values, and the whole read is wrapped, so
// even a throw arrives as the reading rather than as a second error on top of the first.
const frameworkListGiveUpExpr = `(() => {
	const tally = (() => {
		try {
			const n = sessionStorage.getItem("` + frameworkLoadCountKey + `");
			return n === null ? "(never counted)" : n;
		} catch (err) {
			return "(unreadable: " + String(err) + ")";
		}
	})();
	try {
		const host = document.querySelector("peart-framework-list");
		if (!host) {
			return JSON.stringify({ host: "(absent)", loads: tally });
		}
		const alerts = Array.from(host.querySelectorAll('[role="alert"]'));
		return JSON.stringify({
			host: "(present)",
			status: host._status,
			items: Array.isArray(host._items) ? host._items.length : "(not an array)",
			rows: host.querySelectorAll("table.peart-table--card tbody tr").length,
			alerts: alerts.length,
			alertSays: alerts.map((a) => a.textContent.replace(/\s+/g, " ").trim().slice(0, 120)),
			listStates: Array.from(host.querySelectorAll("peart-list-state")).map((el) => el.getAttribute("state")),
			loads: tally,
		});
	} catch (err) {
		return JSON.stringify({ read: "threw", error: String(err), loads: tally });
	}
})()`

// frameworkListGaveUp is the reading this test hands the runner for a step of its own that gave up.
//
// Three sources, because they go blind in different ways and the reading worth having is the one
// that still carries the other two. The page's own state is what answers which state swallowed the
// warning, and it is the half that a browser which stopped answering takes with it. The hold's
// record of the list GETs answers whether a read went out and whether it came back, which the
// component cannot say once its own status has moved past it. And the reads the earlier steps
// already took answer whether the warning ever existed, which is this task's hypothesis 3 against
// its hypothesis 4: that was in the test's hands all along and was thrown away, because RunSteps'
// own Fatalf never reaches the assertions that would have printed it.
func frameworkListGaveUp(
	hold *requestHold, described *frameworkStaleDescription, placeholder *string,
) stepDiagnosis {
	const listRead = "/api/v1/frameworks"
	return func(ctx context.Context) string {
		live := "(not read)"
		if err := browserrun.Run(ctx, chromedp.Evaluate(frameworkListGiveUpExpr, &live)); err != nil {
			live = fmt.Sprintf(`{"read":"the page did not answer","error":%q}`, err.Error())
		}
		return fmt.Sprintf("%s; the hold saw %d GET(s) to %s, %d of them answered; the steps before it "+
			"read placeholder=%q described=%+v", live, hold.sentGets(listRead), listRead,
			hold.finishedGets(listRead), *placeholder, *described)
	}
}

// TestFrameworkListKeepsItsRowsWhenARefreshFails is task THE-FAILED-REFRESH-KEEPS-THE-ROWS' own
// proof of the other half of the contract THE-LIST-KEEPS-WHAT-IT-HAS-WHILE-IT-REVALIDATES wrote.
// There, the list stopped blanking its rows while it revalidates. Here it stops blanking them when
// the revalidation fails: _load's own catch never cleared _items, so the rows were always still in
// hand, and only the template swapped a whole usable list for one sentence.
//
// The failed read deliberately follows a write, which is the uncomfortable case and the one the
// decision has to survive: the second catalogue did import, so the rows kept on screen are missing
// it, and they contradict something that just happened. Of the three answers available, an empty
// screen is not usable, keeping the rows silently is the only one that misleads, and keeping them
// under a warning that says the list may be out of date is usable and honest.
//
// Deterministic by construction: requestHold answers the read with a network failure, so nothing
// here depends on a server being taken down or on a timing that happens to hold.
func TestFrameworkListKeepsItsRowsWhenARefreshFails(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := NewUnseeded(t)

	const kept = "Kept Catalogue"
	const imported = "Imported Catalogue"
	dir := UploadFixtureDir(t)
	keptFile := filepath.Join(dir, "kept.yaml")
	importedFile := filepath.Join(dir, "imported.yaml")
	if err := os.WriteFile(keptFile, []byte(catalogueYAML("kept-family", kept)), 0o600); err != nil {
		t.Fatalf("write the first catalogue file: %v", err)
	}
	if err := os.WriteFile(importedFile, []byte(catalogueYAML("imported-family", imported)), 0o600); err != nil {
		t.Fatalf("write the second catalogue file: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	var rowsWhileFailed, rowsAfterRetry []string
	var placeholderWhileFailed, placeholderAfterRetry string
	var describedWhileFailed, describedAfterRetry frameworkStaleDescription
	runStepsDiagnosing(ctx, t, frameworkListGaveUp(hold, &describedWhileFailed, &placeholderWhileFailed),
		Step{"count every list read the component starts", countFrameworkListLoads()},
		Step{"log in as the enrolled administrator",
			chromedp.Tasks{DesktopViewport(), loginUnseededAdmin(baseURL, admin)}},
		Step{"open the frameworks screen", ClickWhenStill(`a[href="/frameworks.html"]`)},
		Step{"the import form is on screen",
			chromedp.WaitVisible(`input[name="catalogue"]`, chromedp.ByQuery)},
		Step{"import the catalogue whose row has to survive", importCatalogueFile(keptFile)},
		Step{"its row arrives", waitFrameworkRowToArrive(kept)},

		Step{"hold every further list read", hold.holdPatterns(frameworkListReadPatterns)},
		Step{"import a second catalogue, whose refresh will fail", importCatalogueFile(importedFile)},
		Step{"the list asked to refresh", hold.waitPausedN(1)},
		Step{"answer that refresh with a network failure", hold.fail()},
		Step{"the list rendered for the failure", waitFrameworkListReadFailed()},
		Step{"read the rows it kept", chromedp.Evaluate(RowTextsExpr(frameworkRowsSel), &rowsWhileFailed)},
		Step{"read the warning's own accessibility chain",
			chromedp.Evaluate(frameworkStaleDescriptionExpr, &describedWhileFailed)},
		Step{"read whether a full-width state took the screen",
			chromedp.Evaluate(frameworkListStateAttrExpr, &placeholderWhileFailed)},

		Step{"retry from the warning", ClickWhenStill(`peart-framework-list [role="alert"] button`)},
		Step{"the second catalogue's row arrives", waitFrameworkRowToArrive(imported)},
		Step{"read the rows after the retry", chromedp.Evaluate(RowTextsExpr(frameworkRowsSel), &rowsAfterRetry)},
		Step{"read the warning after the retry",
			chromedp.Evaluate(frameworkStaleDescriptionExpr, &describedAfterRetry)},
		Step{"read the placeholder after the retry",
			chromedp.Evaluate(frameworkListStateAttrExpr, &placeholderAfterRetry)},
	)
	watcher.Assert(t)

	if !rowsInclude(rowsWhileFailed, kept) {
		t.Errorf("with the refresh failed the table showed %v, want the row it already had (%q) still on "+
			"screen: a read that did not come back is not a reason to take usable content off the screen",
			rowsWhileFailed, kept)
	}
	if placeholderWhileFailed != "(none)" {
		t.Errorf("with the refresh failed the list rendered a peart-list-state in state %q, want none at "+
			"all: the full-width error state is for when there is nothing a warning could qualify",
			placeholderWhileFailed)
	}
	if !describedWhileFailed.Table {
		t.Errorf("with the refresh failed there was no table at all to describe: %+v", describedWhileFailed)
	}
	if !describedWhileFailed.DescribedExists || describedWhileFailed.Role != "alert" {
		t.Errorf("with the refresh failed the table pointed aria-describedby at %q, which resolved to "+
			"exists=%t inside role=%q; want an element that exists and carries role=\"alert\", so the "+
			"contradiction is announced and not merely painted",
			describedWhileFailed.DescribedBy, describedWhileFailed.DescribedExists, describedWhileFailed.Role)
	}
	if describedWhileFailed.Text == "" || describedWhileFailed.Text == "(none)" {
		t.Errorf("the warning describing the stale rows said %q, want a sentence: an alert with no text "+
			"announces nothing", describedWhileFailed.Text)
	}
	if describedWhileFailed.RetryCount != 1 {
		t.Errorf("the warning carried %d retry button(s), want exactly 1: the rows stay usable only if "+
			"there is a way to ask again from where the warning is", describedWhileFailed.RetryCount)
	}

	// Criterion 4, and also what keeps the assertions above from passing over a list that simply never
	// refreshes: the retry has to actually reach the server and replace the rows.
	if !rowsInclude(rowsAfterRetry, kept) || !rowsInclude(rowsAfterRetry, imported) {
		t.Errorf("after retrying from the warning the table showed %v, want both %q and %q",
			rowsAfterRetry, kept, imported)
	}
	if describedAfterRetry.DescribedBy != "(none)" {
		t.Errorf("after a successful retry the table still pointed aria-describedby at %q, want nothing: "+
			"the rows are no longer stale, so the warning has to go with the staleness",
			describedAfterRetry.DescribedBy)
	}
	if placeholderAfterRetry != "(none)" {
		t.Errorf("after a successful retry the list rendered a peart-list-state in state %q, want none",
			placeholderAfterRetry)
	}
}

// TestFrameworkListShowsTheErrorStateWhenItHasNothingToShow is the other half of this contract, and
// it exists so the fix above cannot become "never show an error". With nothing imported and the
// installation's very first list read failing, there are no rows for a warning to qualify, and the
// full-width error state with its own retry is exactly what the screen should carry.
func TestFrameworkListShowsTheErrorStateWhenItHasNothingToShow(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := NewUnseeded(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	var placeholderWhileFailed, busyWhileFailed string
	var rowsWhileFailed []string
	var retryButtons int
	RunSteps(ctx, t,
		Step{"log in as the enrolled administrator",
			chromedp.Tasks{DesktopViewport(), loginUnseededAdmin(baseURL, admin)}},
		Step{"hold the installation's first list read", hold.holdPatterns(frameworkListReadPatterns)},
		Step{"open the frameworks screen", ClickWhenStill(`a[href="/frameworks.html"]`)},
		Step{"the page asked for the list", hold.waitPausedN(1)},
		Step{"answer it with a network failure", hold.fail()},
		Step{"the list rendered for the failure", waitFrameworkListReadFailed()},
		Step{"read the state it rendered", chromedp.Evaluate(frameworkListStateAttrExpr, &placeholderWhileFailed)},
		Step{"read whether a table was rendered at all",
			chromedp.Evaluate(frameworkTableBusyExpr, &busyWhileFailed)},
		Step{"read the rows", chromedp.Evaluate(RowTextsExpr(frameworkRowsSel), &rowsWhileFailed)},
		Step{"count the retries on screen", chromedp.Evaluate(
			`document.querySelectorAll("peart-framework-list peart-list-state[state=error] button").length`,
			&retryButtons)},
	)
	watcher.Assert(t)

	if placeholderWhileFailed != "error" {
		t.Errorf("with the installation's first list read failed the list rendered %q, want the error "+
			"state: there are no rows to keep, so this is the case the full-width state is for",
			placeholderWhileFailed)
	}
	if busyWhileFailed != "(no table)" {
		t.Errorf("with the installation's first list read failed the list rendered a table reporting "+
			"aria-busy=%q, want no table at all: there is nothing to put in it", busyWhileFailed)
	}
	if len(rowsWhileFailed) != 0 {
		t.Errorf("with the installation's first list read failed the table showed %v, want no rows",
			rowsWhileFailed)
	}
	if retryButtons != 1 {
		t.Errorf("the full-width error state carried %d retry button(s), want exactly 1", retryButtons)
	}
}
