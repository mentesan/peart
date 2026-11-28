// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
)

// frameworkListReadPatterns is the list read and nothing else. One pattern is enough and two would
// be wrong: CDP's own URLPattern reads "?" as a wildcard for exactly one character, so a pattern
// written to also catch a cursor page ("*/api/v1/frameworks?*") would catch /frameworks/bundled and
// /frameworks/import as well, which is every read this file deliberately leaves alone. A cursor page
// never arises here: these tests import two catalogues and the first page carries both.
var frameworkListReadPatterns = []*fetch.RequestPattern{{URLPattern: "*/api/v1/frameworks"}}

// catalogueYAML is minimalCatalogueYAML's own shape with the identity fields filled in, so one test
// can import two catalogues that idx_framework_identity (family, version, locale) accepts side by
// side rather than refusing the second as a duplicate.
func catalogueYAML(family, name string) string {
	return fmt.Sprintf(`
schema: peart.framework/v1
family: %s
version: "1.0"
locale: en
name: %s
categories:
  - code: CAT1
    name: Category One
    tests:
      - code: T1
        title: First test
`, family, name)
}

// importCatalogueFile uploads path through the list's own import form and submits it. The submit
// button is unambiguous while the detail drawer is closed: every other form PeartFrameworkList
// renders lives inside it.
func importCatalogueFile(path string) chromedp.Tasks {
	return chromedp.Tasks{
		chromedp.SetUploadFiles(`input[name="catalogue"]`, []string{path}, chromedp.ByQuery),
		ClickWhenStill(`peart-framework-list button[type="submit"]`),
	}
}

// frameworkListStateAttrExpr reads the state the list's own peart-list-state placeholder is in, or
// "(none)" when it is not rendering one at all -- which is itself the answer these tests need:
// "(none)" over a table is a list showing its rows, and the contract is that a read in flight over
// rows already on screen produces exactly that.
const frameworkListStateAttrExpr = `(() => {
	const placeholder = document.querySelector("peart-framework-list peart-list-state");
	return placeholder ? placeholder.getAttribute("state") : "(none)";
})()`

// frameworkTableBusyExpr reads the table's own aria-busy, or "(no table)" when there is no table to
// read it from. The two have to be told apart: "not busy" and "not there" are the opposite answers
// to what a held read does to the list.
const frameworkTableBusyExpr = `(() => {
	const table = document.querySelector("peart-framework-list table.peart-table--card");
	return table ? table.getAttribute("aria-busy") : "(no table)";
})()`

// waitFrameworkListReadInFlight waits until a list read is both in flight and rendered for.
//
// Reading _status alone would answer true too early: _load sets it synchronously at the top, before
// the fetch it then awaits, so the hold being installed already proves _status is "loading" without
// proving Lit has re-rendered once for it. An assertion taken there would pass over a table the
// template had not yet had the chance to remove, and would stay green under the very mutation it
// exists to catch. updateComplete is what makes this a rendered signal rather than a field read.
//
// It is deliberately not a wait on the rows this test asserts about: that would be the wait that
// cannot fail, and docs/browser-test-conventions.md's own "a espera é pelo efeito do gesto" names
// the shape. The window is the signal; what the window shows is the assertion.
func waitFrameworkListReadInFlight() chromedp.Action {
	return WaitFor("the framework list to have rendered with a list read in flight", `(async () => {
		const host = document.querySelector("peart-framework-list");
		if (!host) return { done: false, seen: { host: false } };
		await host.updateComplete;
		const rows = document.querySelectorAll("peart-framework-list table.peart-table--card tbody tr");
		return {
			done: host._status === "loading",
			seen: { status: host._status, items: host._items.length, rows: rows.length },
		};
	})()`)
}

// waitFrameworkRowToArrive waits until name is among the list's own rows. Setup only, never an
// assertion's own wait: both tests below need rows on screen before they can say anything about what
// a read in flight does to them, and a first import that never landed has to fail as the setup it is.
func waitFrameworkRowToArrive(name string) chromedp.Action {
	return WaitFor(fmt.Sprintf("the framework list to have a row for %q", name), fmt.Sprintf(`(() => {
		const rows = Array.from(document.querySelectorAll(%q));
		return { done: rows.some((r) => r.textContent.includes(%q)),
			seen: rows.map((r) => r.textContent.trim().slice(0, 40)) };
	})()`, frameworkRowsSel, name))
}

// loginUnseededAdmin is the enrolled administrator's own real login, inline in every test in this
// package that needs one.
func loginUnseededAdmin(baseURL string, account UnseededAccount) chromedp.Tasks {
	return chromedp.Tasks{
		chromedp.Navigate(baseURL + "/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, account.Email),
		setInputValue(`input[name="password"]`, account.Password),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, auth.GenerateTOTP(account.TOTPSecret, time.Now())),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`a[href="/frameworks.html"]`, chromedp.ByQuery),
	}
}

func rowsInclude(rows []string, want string) bool {
	for _, row := range rows {
		if strings.Contains(row, want) {
			return true
		}
	}
	return false
}

// TestFrameworkListKeepsItsRowsWhileItRevalidates is task
// THE-LIST-KEEPS-WHAT-IT-HAS-WHILE-IT-REVALIDATES' own proof of the defect that produced the run of
// 27/11's red: PeartFrameworkList took its table off screen for the whole of every reload, because
// its template showed the loading placeholder on _status alone and _load sets that synchronously
// before awaiting anything. A reader saw a flicker; TestImportAndLinkFrameworkOverBrowser saw the
// catalogue it had just polled for disappear between the poll and the read.
//
// Holding the list read is what turns that window from a round trip into the whole test, so the
// assertion inside it cannot pass by arriving late.
func TestFrameworkListKeepsItsRowsWhileItRevalidates(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := NewUnseeded(t)

	const kept = "Kept Catalogue"
	const arriving = "Arriving Catalogue"
	dir := UploadFixtureDir(t)
	keptFile := filepath.Join(dir, "kept.yaml")
	arrivingFile := filepath.Join(dir, "arriving.yaml")
	if err := os.WriteFile(keptFile, []byte(catalogueYAML("kept-family", kept)), 0o600); err != nil {
		t.Fatalf("write the first catalogue file: %v", err)
	}
	if err := os.WriteFile(arrivingFile, []byte(catalogueYAML("arriving-family", arriving)), 0o600); err != nil {
		t.Fatalf("write the second catalogue file: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	var rowsWhileHeld, rowsAfter []string
	var busyWhileHeld, placeholderWhileHeld string
	if err := browserrun.Run(ctx,
		DesktopViewport(),
		loginUnseededAdmin(baseURL, admin),
		ClickWhenStill(`a[href="/frameworks.html"]`),
		chromedp.WaitVisible(`input[name="catalogue"]`, chromedp.ByQuery),
		importCatalogueFile(keptFile),
		waitFrameworkRowToArrive(kept),

		hold.holdPatterns(frameworkListReadPatterns),
		importCatalogueFile(arrivingFile),
		hold.waitPausedN(1),
		waitFrameworkListReadInFlight(),
		chromedp.Evaluate(RowTextsExpr(frameworkRowsSel), &rowsWhileHeld),
		chromedp.Evaluate(frameworkTableBusyExpr, &busyWhileHeld),
		chromedp.Evaluate(frameworkListStateAttrExpr, &placeholderWhileHeld),

		hold.release(),
		hold.waitReleasedFinished(),
		waitFrameworkRowToArrive(arriving),
		chromedp.Evaluate(RowTextsExpr(frameworkRowsSel), &rowsAfter),
	); err != nil {
		t.Fatalf("chromedp.Run (import, then revalidate with the list read held): %v", err)
	}

	if !rowsInclude(rowsWhileHeld, kept) {
		t.Errorf("with the list read held the table showed %v, want the row it already had (%q) still on "+
			"screen: a read in flight is not a reason to take the content off the screen", rowsWhileHeld, kept)
	}
	if busyWhileHeld != "true" {
		t.Errorf("with the list read held the table reported aria-busy=%q, want \"true\": the revalidation "+
			"signals beside the content it keeps, and %q is what a table reports when it is not there at all",
			busyWhileHeld, "(no table)")
	}
	if placeholderWhileHeld != "(none)" {
		t.Errorf("with the list read held the list rendered a peart-list-state in state %q, want none at all: "+
			"the full-width indicator is for when there is nothing to show", placeholderWhileHeld)
	}
	// Without this the test would also pass over a list that never reloads at all, which is the other
	// way to keep a table on screen and the wrong one.
	if !rowsInclude(rowsAfter, kept) || !rowsInclude(rowsAfter, arriving) {
		t.Errorf("after the held read was released the table showed %v, want both %q and %q", rowsAfter, kept, arriving)
	}

	watcher.Assert(t)
}

// TestFrameworkListShowsLoadingWhileItHasNothingToShow is the other half of the same contract, and
// it exists so the fix above cannot become "never show a loading state". With nothing imported and
// the very first list read in flight, there are no rows to keep and the full-width indicator is
// exactly what the screen should carry.
func TestFrameworkListShowsLoadingWhileItHasNothingToShow(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := NewUnseeded(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	var placeholderWhileHeld, busyWhileHeld, placeholderAfter string
	var rowsWhileHeld []string
	if err := browserrun.Run(ctx,
		DesktopViewport(),
		loginUnseededAdmin(baseURL, admin),
		hold.holdPatterns(frameworkListReadPatterns),
		ClickWhenStill(`a[href="/frameworks.html"]`),
		hold.waitPausedN(1),
		waitFrameworkListReadInFlight(),
		chromedp.Evaluate(frameworkListStateAttrExpr, &placeholderWhileHeld),
		chromedp.Evaluate(frameworkTableBusyExpr, &busyWhileHeld),
		chromedp.Evaluate(RowTextsExpr(frameworkRowsSel), &rowsWhileHeld),

		hold.release(),
		hold.waitReleasedFinished(),
		WaitFor("the empty state to replace the loading indicator", `(() => {
			const placeholder = document.querySelector("peart-framework-list peart-list-state");
			const state = placeholder ? placeholder.getAttribute("state") : "(none)";
			return { done: state === "empty", seen: { state } };
		})()`),
		chromedp.Evaluate(frameworkListStateAttrExpr, &placeholderAfter),
	); err != nil {
		t.Fatalf("chromedp.Run (open the frameworks page with its first list read held): %v", err)
	}

	if placeholderWhileHeld != "loading" {
		t.Errorf("with the installation's first list read held the list rendered %q, want the loading "+
			"indicator: there are no rows to keep, so this is the case the indicator is for",
			placeholderWhileHeld)
	}
	if busyWhileHeld != "(no table)" {
		t.Errorf("with the installation's first list read held the list rendered a table reporting "+
			"aria-busy=%q, want no table at all: there is nothing to put in it", busyWhileHeld)
	}
	if len(rowsWhileHeld) != 0 {
		t.Errorf("with the installation's first list read held the table showed %v, want no rows", rowsWhileHeld)
	}
	if placeholderAfter != "empty" {
		t.Errorf("after the held read was released the list rendered %q, want the empty state", placeholderAfter)
	}

	watcher.Assert(t)
}
