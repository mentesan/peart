package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// TestEngagementDetailEditAndPersistOverBrowser is task 12.1's own end-to-end proof for the
// "engagement precisa ser editável" half: PATCH /engagements/{id} has existed, tested, since Fase
// 5, but no screen anywhere read or wrote title, status or scope text before this task's own
// engagement.html.
func TestEngagementDetailEditAndPersistOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	const newTitle = "Teste de intrusão externo (revisado)"
	const newScope = "app.example.com e api.example.com"
	// Task ENGAGEMENT-EDIT-DRAWER-RESET: the drawer opens straight into the form now, so there is no
	// summary "Edit" button to click through first -- OpenEngagementEdit's own wait already means the
	// title input is on screen.
	if err := chromedp.Run(ctx,
		chromedp.Click(`a[href^="/engagement.html?id="]`, chromedp.ByQuery),
		OpenEngagementEdit(),
		chromedp.WaitVisible(`peart-engagement-detail input[name="title"]`, chromedp.ByQuery),
		setInputValue(`peart-engagement-detail input[name="title"]`, newTitle),
		selectOptionByText(`peart-engagement-detail select[name="status"]`, "In progress"),
		setInputValue(`peart-engagement-detail textarea[name="scope_text"]`, newScope),
		chromedp.Click(`peart-engagement-detail form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitReady(`peart-engagement-detail h2`, chromedp.ByQuery),
		chromedp.Poll(headingContainsTextExpr(newTitle), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (edit engagement): %v", err)
	}

	// The submit above set _editing = false, and the drawer was never closed in between, so
	// OpenEngagementEdit's own idempotent check (it clicks only when the drawer is closed) is a
	// no-op here -- this genuinely reads the summary the successful save just landed on, unaffected
	// by task ENGAGEMENT-EDIT-DRAWER-RESET (that only resets state on a real reopen, i.e. close then
	// open again, never on a call that finds the drawer already open).
	var pageText string
	if err := chromedp.Run(ctx,
		OpenEngagementEdit(),
		chromedp.Text(`peart-engagement-detail`, &pageText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read summary): %v", err)
	}
	if !strings.Contains(pageText, "In progress") {
		t.Errorf("summary does not show the updated status: %q", pageText)
	}
	if !strings.Contains(pageText, newScope) {
		t.Errorf("summary does not show the updated scope: %q", pageText)
	}

	// Reload from scratch: proves the edit persisted server-side, not only in the page's own
	// in-memory state. A fresh navigation's own first drawer open lands on the form directly (task
	// ENGAGEMENT-EDIT-DRAWER-RESET), not the summary the block above read -- the status check reads
	// the select's own selected option instead of raw page text for that reason: the <select>'s own
	// <option> labels list "In progress" regardless of which one is actually selected, so a plain
	// textContent check on the form would pass even for the wrong status.
	var url string
	if err := chromedp.Run(ctx, chromedp.Location(&url)); err != nil {
		t.Fatalf("chromedp.Run (read url): %v", err)
	}
	// The <h2> alone is not enough to wait on here: it renders unconditionally, summary or form
	// alike, but the edit drawer's own default-to-form (task ENGAGEMENT-EDIT-DRAWER-RESET) only
	// applies once _loadSession's own admin check resolves, an async round trip -- so the select
	// this reads may not exist in the DOM yet the instant the heading does. Waiting on the select
	// itself is what actually waits for the form, not merely for an element both views share.
	selectStatusSelected := `(document.querySelector(` +
		`'peart-engagement-detail select[name="status"] option:checked')?.textContent.trim() ?? "")`
	var selectedStatusAfterReload string
	if err := chromedp.Run(ctx,
		chromedp.Navigate(url),
		OpenEngagementEdit(),
		chromedp.WaitVisible(`peart-engagement-detail select[name="status"]`, chromedp.ByQuery),
		chromedp.Poll(headingContainsTextExpr(newTitle), nil),
		chromedp.Evaluate(selectStatusSelected, &selectedStatusAfterReload),
	); err != nil {
		t.Fatalf("chromedp.Run (reload): %v", err)
	}
	if selectedStatusAfterReload != "In progress" {
		t.Errorf("selected status after reload = %q, want %q", selectedStatusAfterReload, "In progress")
	}

	watcher.Assert(t)
}

// TestEngagementDetailReportLocaleSelectOverBrowser is task LOCALE-PICKER's own end-to-end proof.
// The report locale used to be a free-text input, and internal/report's ResolveLabels falls back to
// English for any locale it ships no catalogue for -- so a typo, or the lower case "pt-br" the
// technique catalogue itself used to declare, produced an English report and no error anywhere.
// What is checked here is the whole round trip a pentester actually performs: the field offers the
// supported locales by name, choosing one saves, and the choice survives a reload from the server.
func TestEngagementDetailReportLocaleSelectOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	// Task ENGAGEMENT-EDIT-DRAWER-RESET: the drawer opens straight into the form now, so there is no
	// summary "Edit" button to click through first -- OpenEngagementEdit's own wait already means
	// the report locale select is on screen.
	const selector = `peart-engagement-detail select[name="report_locale"]`
	var optionsText string
	if err := chromedp.Run(ctx,
		chromedp.Click(`a[href^="/engagement.html?id="]`, chromedp.ByQuery),
		OpenEngagementEdit(),
		chromedp.WaitVisible(selector, chromedp.ByQuery),
		chromedp.Text(selector, &optionsText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open the edit form): %v", err)
	}
	for _, want := range []string{"English", "Português (Brasil)"} {
		if !strings.Contains(optionsText, want) {
			t.Errorf("report locale options = %q, want them to include %q", optionsText, want)
		}
	}

	// task BROWSER-SUITE-GREEN: waiting on "peart-engagement-detail h2" here used to be a
	// deterministic false pass, not a flake -- _renderEditSection's own <h2>${e.title}</h2> is
	// rendered unconditionally, in and out of edit mode alike (engagement-detail.js), so it was
	// already satisfied the moment this test's own first chromedp.Run block opened the form, long
	// before this submit click. chromedp.Run returned as soon as that pre-existing element was
	// found, without ever actually waiting for _submitEdit's own async PATCH round trip to finish,
	// so the very next block's read-back GET raced the PATCH's own commit on the server -- most
	// runs won that race by a wide margin (PATCH commits fast), but not all: reproduced as a
	// consistent, non-load-dependent failure against a clean tree, confirmed by intercepting
	// window.fetch and finding the PATCH's own response already carried report_locale: "pt-BR" on
	// every failing run too, proving the server was never wrong -- only this wait was. Polling for
	// the select itself to be gone is what actually waits for _submitEdit's own success path
	// (_editing = false, closing the form) to have run, the same "wait for the real state
	// transition, not an element that was already there" fix TestEngagementLeadAssignmentOverBrowser
	// already applies to an analogous race in this same file's own package.
	//
	// OpenEngagementEdit() here is a no-op (the drawer is still open from the block above, and
	// OpenEngagementDrawer only clicks its trigger when the dialog is closed) -- task
	// ENGAGEMENT-EDIT-DRAWER-RESET's own resetForReopen() never runs, so the "Português (Brasil)"
	// selection just made survives untouched into the submit below.
	if err := chromedp.Run(ctx,
		selectOptionByText(selector, "Português (Brasil)"),
		OpenEngagementEdit(),
		chromedp.Click(`peart-engagement-detail form button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(`!document.querySelector(%q)`, selector), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (save the report locale): %v", err)
	}

	// Asked of the server, from the page, rather than by reloading and reopening the form: what
	// has to be proven is that the choice reached storage, and a second full page load plus a
	// second render of the edit form costs more than half of this package's own 60s per-test
	// budget (BrowserTestTimeout) to prove the same thing one fetch does.
	var saved string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`(async () => {
			const id = new URLSearchParams(location.search).get("id");
			const res = await fetch("/api/v1/engagements/" + id, { credentials: "same-origin" });
			if (!res.ok) throw new Error("GET engagement: " + res.status);
			return (await res.json()).report_locale;
		})()`, &saved, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
	); err != nil {
		t.Fatalf("chromedp.Run (read the saved engagement): %v", err)
	}
	if saved != "pt-BR" {
		t.Errorf("stored report_locale = %q, want pt-BR", saved)
	}

	watcher.Assert(t)
}

// TestEngagementDetailAssetsTableFollowsHeadingDirectly is the required proof for a reported
// layout fix: the "New asset" form used to sit between the "Ativos" heading and the assets table
// itself, pushing the table below it; the table now comes directly after the heading, with the
// create form moved to after it instead. Checked from the table's own side (its previous sibling is
// an h3) rather than "the first h3 on the page", which Part C2's own new "Report branding" section
// (its own, legitimate h3, earlier on the page) would otherwise make this pick up instead.
func TestEngagementDetailAssetsTableFollowsHeadingDirectly(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var tablePreviousIsHeading bool
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementAssets(),
		chromedp.WaitVisible(`peart-engagement-detail table.peart-table`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const table = document.querySelector("peart-engagement-detail table.peart-table");
			return table?.previousElementSibling?.tagName === "H3";
		})()`, &tablePreviousIsHeading),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !tablePreviousIsHeading {
		t.Error("the assets table's own previous sibling is not an h3, want the heading directly above it")
	}
	watcher.Assert(t)
}

// TestEngagementDetailAssetCreateEditDeleteOverBrowser is task 12.1's own end-to-end proof for the
// "nele é que devemos criar o Asset" half: GET/POST/PATCH/DELETE /engagements/{id}/assets/{assetId}
// have existed, tested, since Fase 5, but only creation ever had an interface path
// (web/js/components/finding-create.js, task 11.1), and only as a forced first step inside creating
// a finding, never its own screen.
func TestEngagementDetailAssetCreateEditDeleteOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		chromedp.Click(`a[href^="/engagement.html?id="]`, chromedp.ByQuery),
		OpenEngagementAssets(),
		chromedp.WaitVisible(`peart-engagement-detail input[name="name"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and navigate): %v", err)
	}

	const assetName = "app.example.com"
	if err := chromedp.Run(ctx,
		OpenEngagementAssets(),
		setInputValue(`peart-engagement-detail input[name="name"]`, assetName),
		chromedp.Click(`peart-engagement-detail form button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(elementContainsTextExpr("peart-engagement-detail", assetName), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (create asset): %v", err)
	}

	const editedAssetName = "app2.example.com"
	if err := chromedp.Run(ctx,
		OpenEngagementAssets(),
		chromedp.Click(`peart-engagement-detail tbody button`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-engagement-detail tbody input[name="name"]`, chromedp.ByQuery),
		setInputValue(`peart-engagement-detail tbody input[name="name"]`, editedAssetName),
		chromedp.Click(`peart-engagement-detail tbody button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(elementContainsTextExpr("peart-engagement-detail", editedAssetName), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (edit asset): %v", err)
	}

	var tableHTML string
	if err := chromedp.Run(ctx,
		OpenEngagementAssets(),
		chromedp.OuterHTML(`peart-engagement-detail`, &tableHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read table): %v", err)
	}
	if strings.Contains(tableHTML, assetName) && !strings.Contains(tableHTML, editedAssetName) {
		t.Errorf("table still contains the original asset name after editing:\n%s", tableHTML)
	}

	// window.confirm blocks chromedp's own event loop until answered; patching it to auto-accept is
	// the standard way to drive a native confirmation dialog from a test, the same as choosing not
	// to wire up CDP's own Page.handleJavaScriptDialog for a single, simple yes/no prompt.
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		OpenEngagementAssets(),
		chromedp.Click(`peart-engagement-detail tbody tr:first-child button:nth-of-type(2)`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-list-state--empty, .peart-list-state[state="empty"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (delete asset): %v", err)
	}

	watcher.Assert(t)
}

// elementContainsTextExpr mirrors library_test.go's own tableContainsTextExpr: a chromedp.Poll
// predicate, true once the first element matching selector's own text contains want.
func elementContainsTextExpr(selector, want string) string {
	return fmt.Sprintf(`document.querySelector(%q)?.textContent.includes(%q)`, selector, want)
}

// headingContainsTextExpr is elementContainsTextExpr specialised to
// peart-engagement-detail's own <h2>, which is always the engagement's title -- the one element
// _submitEdit's own re-render actually changes, so polling it is what waits for that specific
// update to land rather than any other reactive change PeartEngagementDetail might be mid-way
// through.
func headingContainsTextExpr(want string) string {
	return elementContainsTextExpr("peart-engagement-detail h2", want)
}
