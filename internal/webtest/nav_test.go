// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
)

// selectOptionByText is setInputValue's own sibling for a <select>: a picker's <option> values are
// often server-assigned ids the test cannot predict in advance, so this finds the option by its
// visible text (a client's or user's own display_name) and dispatches a real "change" event for it,
// the same event a person choosing from the dropdown would produce.
//
// It polls for the option to exist before reading it, rather than failing the instant it is called:
// the option list itself is commonly populated from a separate async fetch (a client or user list
// loaded in the component's own connectedCallback) that can still be in flight even after the
// <select> element itself is visible and WaitVisible has already resolved against it.
func selectOptionByText(selector, optionText string) chromedp.Action {
	return WaitFor("the option "+optionText+" to be selectable in "+selector, fmt.Sprintf(`(() => {
		const el = document.querySelector(%q);
		const opt = el && Array.from(el.options).find((o) => o.textContent === %q);
		if (!opt) {
			return {done: false, seen: {
				controlThere: !!el,
				options: el ? Array.from(el.options).map((o) => o.textContent) : null,
			}};
		}
		el.value = opt.value;
		el.dispatchEvent(new Event("change", { bubbles: true }));
		return {done: true};
	})()`, selector, optionText))
}

// TestNavCreateClientAndEngagementOverBrowser is task 10.1's own end-to-end proof: <peart-nav>
// really moves the caller between pages (not just renders links), and both create forms it exists
// to lead to -- PeartClientList's own inline form, and (task PAINEL) PeartPortfolioDashboard's own
// "+ Novo engajamento" dialog -- actually reach POST /clients and POST /engagements. Creating an
// engagement now navigates straight to its own detail page rather than reloading the Painel's own
// list in place, so this reads the new engagement's own title field there instead of the old
// inline table. newLoginTestServer (task 9.21) is reused as-is: it already registers
// RegisterEngagementRoutes, the same routes POST /clients and POST /engagements need, and already
// seeds one active administrator to log in as.
func TestNavCreateClientAndEngagementOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, account := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(account.TOTPSecret, time.Now())
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, account.Email),
		setInputValue(`input[name="password"]`, account.Password),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),

		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),

		// Back on "/", now with a real session: PeartNav is only mounted once the panel is, so
		// waiting for its own "Clientes" link is also waiting for the whole login chain to have
		// worked, the same way login_test.go waits for the panel's own table.
		chromedp.WaitVisible(`a[href="/clients.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	const clientDisplayName = "Nova Cliente Ltda"
	if err := browserrun.Run(ctx,
		DesktopViewport(),
		// Clicked in the sidebar, which is simply there since task REDESIGN-NAV -- no gesture stands
		// between a caller and a link any more, which is the "menu presente e navegável" criterion
		// this test exists for.
		ClickWhenStill(`a[href="/clients.html"]`),
		// The URL first, from the Go side: a click that navigates tears down the execution context a
		// DOM-side wait polls in, and this repository has been bitten by that twice (see
		// WaitForLocationContaining's own doc comment). Wait for the new page, then for its content.
		WaitForLocationContaining("/clients.html"),
		// Task CLIENTS-REDESIGN: creating a client now opens a drawer (the toolbar's own "+ Novo
		// cliente" button) rather than an always-open inline form.
		chromedp.WaitVisible(`peart-client-list .peart-list-toolbar button.peart-button--primary`, chromedp.ByQuery),
		ClickWhenStill(`peart-client-list .peart-list-toolbar button.peart-button--primary`),
		chromedp.WaitVisible(`input[name="display_name"]`, chromedp.ByQuery),
		setInputValue(`input[name="display_name"]`, clientDisplayName),
		setInputValue(`input[name="legal_name"]`, "Nova Cliente Ltda ME"),
		ClickWhenStill(`peart-client-list .peart-drawer-foot button[type="submit"]`),
		// newLoginTestServer already seeds one client ("Acme"), so a table is already on screen
		// before this click: waiting on the second row, not the table itself, is what actually
		// waits for POST /clients and the reload it triggers to have finished.
		chromedp.WaitVisible("peart-client-list table tbody tr:nth-child(2)", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (create client): %v", err)
	}

	var clientListHTML string
	if err := browserrun.Run(ctx,
		chromedp.OuterHTML("peart-client-list", &clientListHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read client list): %v", err)
	}
	if !strings.Contains(clientListHTML, clientDisplayName) {
		t.Fatalf("client list does not contain the newly created client %q:\n%s", clientDisplayName, clientListHTML)
	}

	// Task PAINEL: the Painel's own "+ Novo engajamento" opens a dialog rather than an always-open
	// inline form, and a successful create navigates straight to the new engagement's own detail
	// page (the same "jump into configuring it" shape CLONE-B2b's own duplicate flow already
	// established) rather than reloading the list in place.
	const engagementTitle = "Teste de intrusão interna"
	var titleFieldValue, urlAfterCreate string
	if err := browserrun.Run(ctx,
		ClickWhenStill(`a[href="/"]`),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		ClickWhenStill(`.peart-portfolio-actions button`),
		chromedp.WaitVisible(`#portfolio-create-client`, chromedp.ByQuery),
		selectOptionByText(`#portfolio-create-client`, clientDisplayName),
		setInputValue(`#portfolio-create-title`, engagementTitle),
		ClickWhenStill(`.peart-portfolio-create-dialog button[type="submit"]`),
		WaitForLocationContaining("/engagement.html?id="),
		chromedp.WaitVisible(`peart-engagement-dashboard`, chromedp.ByQuery),
		chromedp.Location(&urlAfterCreate),
	); err != nil {
		t.Fatalf("chromedp.Run (create engagement): %v", err)
	}
	if !strings.Contains(urlAfterCreate, "/engagement.html?id=") {
		t.Fatalf("location after create = %q, want the new engagement's own detail page", urlAfterCreate)
	}

	// The edit drawer opens straight into the form now (task ENGAGEMENT-EDIT-DRAWER-RESET), so there
	// is no summary "Edit" button to click through first.
	if err := browserrun.Run(ctx,
		OpenEngagementEdit(),
		chromedp.WaitVisible(`peart-engagement-detail input[name="title"]`, chromedp.ByQuery),
		chromedp.Value(`peart-engagement-detail input[name="title"]`, &titleFieldValue, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read new engagement's own title): %v", err)
	}
	if titleFieldValue != engagementTitle {
		t.Errorf("new engagement's own title field = %q, want %q", titleFieldValue, engagementTitle)
	}

	watcher.Assert(t)
}

// TestNavSidebarStatesOverBrowser is task REDESIGN-NAV's own proof for the two states the sidebar
// has, which are deliberately not the same control: collapsing is a desktop preference remembered
// per browser, and the drawer is a narrow-screen gesture that is never remembered.
//
// The retractable top panel this replaced had one control for one state, and that is what the test
// it replaces covered.
func TestNavSidebarStatesOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// The sidebar is simply there: no gesture stands between a caller and a navigation link.
	var collapsedAtRest, collapsedAfterClick, rememberedAfterReload, chevronButtonExists bool
	var currentHref, pressedAtRest, pressedAfterClick string
	if err := browserrun.Run(ctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Evaluate(`document.documentElement.classList.contains("app--nav-collapsed")`, &collapsedAtRest),
		// Task NAV-2: no separate chevron button beside the mark any more.
		chromedp.Evaluate(`!!document.querySelector(".app-sidebar-collapse")`, &chevronButtonExists),
		chromedp.Evaluate(`document.querySelector(".app-sidebar-mark").getAttribute("aria-pressed")`, &pressedAtRest),
		// The mark itself is the collapse/expand toggle now.
		ClickWhenStill(".app-sidebar-mark"),
		// No wait, on purpose, for both reads below. setNavCollapsed (nav-state.js) writes the class on
		// documentElement synchronously inside the handler; aria-pressed is rendered by Lit from
		// _collapsed, so that one does sit behind a render. Both are already settled when this click is
		// answered: measured right here as
		// {"immediately":{"cls":true,"pressed":"true"},"afterRender":{"cls":true,"pressed":"true"}}.
		chromedp.Evaluate(`document.documentElement.classList.contains("app--nav-collapsed")`, &collapsedAfterClick),
		chromedp.Evaluate(`document.querySelector(".app-sidebar-mark").getAttribute("aria-pressed")`,
			&pressedAfterClick),
		// Remembered per browser, which is what makes it a preference rather than a toggle: the class
		// is back before anything upgrades, applied by the shell itself from storage.
		chromedp.Reload(),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Evaluate(`document.documentElement.classList.contains("app--nav-collapsed")`, &rememberedAfterReload),
		chromedp.Evaluate(`document.querySelector('.app-nav-item[aria-current="page"]')?.getAttribute("href") ?? ""`,
			&currentHref),
	); err != nil {
		t.Fatalf("chromedp.Run (collapse): %v", err)
	}
	if collapsedAtRest {
		t.Error("the rail starts collapsed; it must start expanded until someone asks otherwise")
	}
	if chevronButtonExists {
		t.Error(".app-sidebar-collapse still exists; the mark is the toggle now, with no separate chevron")
	}
	if pressedAtRest != "false" {
		t.Errorf("mark's aria-pressed while expanded = %q, want %q", pressedAtRest, "false")
	}
	if !collapsedAfterClick {
		t.Error("clicking the mark did not collapse the rail")
	}
	if pressedAfterClick != "true" {
		t.Errorf("mark's aria-pressed while collapsed = %q, want %q", pressedAfterClick, "true")
	}
	if !rememberedAfterReload {
		t.Error("the collapsed rail was not remembered across a reload")
	}
	if currentHref != "/clients.html" {
		t.Errorf("current item = %q, want the page being shown: aria-current follows the path", currentHref)
	}

	// Narrow: the sidebar is a drawer the burger opens and Escape closes. Its own browser context,
	// because the viewport is a property of the whole session and this half is about the other one.
	narrowCtx, cancelNarrow := newBrowserContext(context.Background())
	defer cancelNarrow()
	narrowCtx, cancelNarrowTimeout := context.WithTimeout(narrowCtx, BrowserTestTimeout)
	defer cancelNarrowTimeout()

	narrowWatcher := NewWatcher(narrowCtx, t)

	var openAfterBurger, openAfterEscape bool
	if err := browserrun.Run(narrowCtx,
		chromedp.EmulateViewport(720, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible(".app-burger", chromedp.ByQuery),
		ClickWhenStill(".app-burger"),
		chromedp.WaitVisible(".app-nav-scrim", chromedp.ByQuery),
		chromedp.Evaluate(`document.documentElement.classList.contains("app--nav-open")`, &openAfterBurger),
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotPresent(".app-nav-scrim", chromedp.ByQuery),
		chromedp.Evaluate(`document.documentElement.classList.contains("app--nav-open")`, &openAfterEscape),
	); err != nil {
		t.Fatalf("chromedp.Run (drawer): %v", err)
	}
	if !openAfterBurger {
		t.Error("the burger did not open the drawer")
	}
	if openAfterEscape {
		t.Error("Escape did not close the drawer")
	}

	watcher.Assert(t)
	narrowWatcher.Assert(t)
}

// TestNavSidebarItemsAndAdminGateOverBrowser is task REDESIGN-NAV's own proof that the sidebar
// carries the same navigation the retractable panel did, under the same rule: the two admin screens
// are there for an administrator and absent for a pentester.
//
// The gate itself is the server's -- GET /users and the settings routes are AdminOnly -- so what this
// covers is that the interface agrees with it instead of offering a link that answers 403.
func TestNavSidebarItemsAndAdminGateOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	read := func(t *testing.T, user DemoUser) (hrefs []string, labels []string) {
		t.Helper()
		ctx, cancel := newBrowserContext(context.Background())
		defer cancel()
		ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
		defer cancel()

		watcher := NewWatcher(ctx, t)

		if err := browserrun.Run(ctx,
			DesktopViewport(),
			LoginAs(app.BaseURL(), user),
			chromedp.Navigate(app.BaseURL()+"/clients.html"),
			chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
			// The admin items arrive with the session fetch, a beat after the first four, so this waits
			// for the list to settle rather than reading whichever render happened to be current.
			chromedp.Sleep(1500*time.Millisecond),
			chromedp.Evaluate(`Array.from(document.querySelectorAll(".app-sidebar .app-nav-item"))
				.map((a) => a.getAttribute("href"))`, &hrefs),
			chromedp.Evaluate(`Array.from(document.querySelectorAll(".app-sidebar .app-nav-item-label"))
				.map((el) => el.textContent.trim())`, &labels),
		); err != nil {
			t.Fatalf("chromedp.Run: %v", err)
		}
		watcher.Assert(t)
		return hrefs, labels
	}

	// Cockpit's and Findings' own hrefs are both "/" here, same as Painel's: each read() runs in a
	// fresh browser context with nothing yet in localStorage for nav-state.js's own lastEngagementId
	// to return, so each item falls back to the engagement panel exactly as task NAV-2 (Cockpit) and
	// task FINDINGS-NAV-ITEM (Findings) specify for that case. The three "/" entries are not a typo.
	//
	// task FRAMEWORKS-RENAME: index 4 is the item this task renamed (web/methodologies.html ->
	// web/frameworks.html, "Metodologias" -> "Frameworks") -- frameworksItemIndex names it once so
	// both the href list below and the label check that follows agree on which position it is,
	// rather than a magic 4 repeated in two places.
	const frameworksItemIndex = 4

	adminItems, adminLabels := read(t, app.Demo.Admin)
	wantAdmin := []string{
		"/", "/clients.html", "/", "/", "/frameworks.html", "/methodologies.html", "/library.html",
		"/users.html", "/settings.html",
	}
	if len(adminItems) != len(wantAdmin) {
		t.Fatalf("admin sidebar items = %v, want %v", adminItems, wantAdmin)
	}
	for i := range wantAdmin {
		if adminItems[i] != wantAdmin[i] {
			t.Errorf("admin sidebar items = %v, want %v", adminItems, wantAdmin)
			break
		}
	}
	// The rest of this test reads by position, not label text, deliberately (this file's own
	// TestNavCockpitItemOpensLastVisitedEngagementOverBrowser doc comment explains why: it keeps
	// every other assertion here locale-independent). This one item is the exception: the whole
	// point of task FRAMEWORKS-RENAME was the label itself, not only the URL, so it is worth
	// pinning down explicitly, against the English fixture this suite already runs under
	// (TestHeaderShowsPeartAndScreenTitleOverBrowser asserts the same locale-specific English text
	// for the page title this item leads to).
	if adminLabels[frameworksItemIndex] != "Frameworks" {
		t.Errorf("nav item %d label = %q, want %q", frameworksItemIndex, adminLabels[frameworksItemIndex], "Frameworks")
	}

	pentesterItems, pentesterLabels := read(t, app.Demo.Pentester)
	wantPentester := []string{
		"/", "/clients.html", "/", "/", "/frameworks.html", "/methodologies.html", "/library.html",
	}
	if len(pentesterItems) != len(wantPentester) {
		t.Fatalf("pentester sidebar items = %v, want %v (no admin screens)", pentesterItems, wantPentester)
	}
	for i := range wantPentester {
		if pentesterItems[i] != wantPentester[i] {
			t.Errorf("pentester sidebar items = %v, want %v", pentesterItems, wantPentester)
			break
		}
	}
	if pentesterLabels[frameworksItemIndex] != "Frameworks" {
		t.Errorf("nav item %d label = %q, want %q", frameworksItemIndex, pentesterLabels[frameworksItemIndex], "Frameworks")
	}
}

// TestNavCockpitItemOpensLastVisitedEngagementOverBrowser is task NAV-2's own required proof:
// Cockpit has no engagement of its own to lead to (nav-menu.js's own doc comment explains why one
// global item cannot), so it opens whichever one a page's own URL most recently named, remembered by
// browser -- never invented, only echoed back the way a bookmark would be. Cockpit is always the
// third item (Painel, Clientes, Cockpit, ...), the same fixed order TestNavSidebarItemsAndAdminGate
// already reads by position rather than by label text, which would tie this to one locale.
func TestNavCockpitItemOpensLastVisitedEngagementOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const cockpitItemExpr = `document.querySelectorAll(".app-sidebar .app-nav-item")[2]`

	var hrefBeforeVisit, hrefAfterFindingsVisit, currentOnCockpitPage string
	if err := browserrun.Run(ctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Evaluate(cockpitItemExpr+`.getAttribute("href")`, &hrefBeforeVisit),

		// A page whose own URL already names an engagement is what teaches the nav item which one to
		// open next -- findings.html?engagement=, the same convention cockpit.html and
		// coverage.html share.
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Evaluate(cockpitItemExpr+`.getAttribute("href")`, &hrefAfterFindingsVisit),

		// aria-current follows the path alone, not the query string it now carries.
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Evaluate(cockpitItemExpr+`.getAttribute("aria-current")`, &currentOnCockpitPage),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if hrefBeforeVisit != "/" {
		t.Errorf("Cockpit href with nothing remembered yet = %q, want the engagement panel \"/\"", hrefBeforeVisit)
	}
	wantHref := "/cockpit.html?engagement=" + app.Demo.EngagementID
	if hrefAfterFindingsVisit != wantHref {
		t.Errorf("Cockpit href after visiting findings.html?engagement=... = %q, want %q",
			hrefAfterFindingsVisit, wantHref)
	}
	if currentOnCockpitPage != "page" {
		t.Errorf("Cockpit item's aria-current while on cockpit.html = %q, want %q", currentOnCockpitPage, "page")
	}
}

// TestNavFindingsItemOpensLastVisitedEngagementOverBrowser is task FINDINGS-NAV-ITEM's own required
// proof, the same shape TestNavCockpitItemOpensLastVisitedEngagementOverBrowser already gives
// Cockpit: Findings has no engagement of its own to lead to either, so it opens whichever one a
// page's own URL most recently named. Findings is always the fourth item (Painel, Clientes, Cockpit,
// Achados, ...), read by position for the same locale-independence reason.
func TestNavFindingsItemOpensLastVisitedEngagementOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const findingsItemExpr = `document.querySelectorAll(".app-sidebar .app-nav-item")[3]`

	var hrefBeforeVisit, hrefAfterCockpitVisit, currentOnFindingsPage string
	if err := browserrun.Run(ctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Evaluate(findingsItemExpr+`.getAttribute("href")`, &hrefBeforeVisit),

		// A page whose own URL already names an engagement is what teaches the nav item which one to
		// open next -- cockpit.html?engagement=, the same convention findings.html and coverage.html
		// share, exercised the other direction from the Cockpit test above.
		chromedp.Navigate(app.BaseURL()+"/cockpit.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Evaluate(findingsItemExpr+`.getAttribute("href")`, &hrefAfterCockpitVisit),

		// aria-current follows the path alone, not the query string it now carries.
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Evaluate(findingsItemExpr+`.getAttribute("aria-current")`, &currentOnFindingsPage),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if hrefBeforeVisit != "/" {
		t.Errorf("Findings href with nothing remembered yet = %q, want the engagement panel \"/\"", hrefBeforeVisit)
	}
	wantHref := "/findings.html?engagement=" + app.Demo.EngagementID
	if hrefAfterCockpitVisit != wantHref {
		t.Errorf("Findings href after visiting cockpit.html?engagement=... = %q, want %q",
			hrefAfterCockpitVisit, wantHref)
	}
	if currentOnFindingsPage != "page" {
		t.Errorf("Findings item's aria-current while on findings.html = %q, want %q", currentOnFindingsPage, "page")
	}
}

// TestNavEngagementDetailPageRemembersItsOwnIDForCockpitOverBrowser covers the one exception
// nav-state.js's own rememberEngagementFromURL carries a comment for: engagement.html spells the id
// `?id=`, not `?engagement=` like every other per-engagement page (task 9.21's own pre-existing
// convention), so the shared helper needs its own pathname check to pick that up without also
// misreading `?id=` on some other page where it means something else entirely -- finding.html's own
// `?id=` names a finding, not an engagement.
func TestNavEngagementDetailPageRemembersItsOwnIDForCockpitOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const cockpitItemExpr = `document.querySelectorAll(".app-sidebar .app-nav-item")[2]`

	var href string
	if err := browserrun.Run(ctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Evaluate(cockpitItemExpr+`.getAttribute("href")`, &href),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	want := "/cockpit.html?engagement=" + app.Demo.EngagementID
	if href != want {
		t.Errorf("Cockpit href after visiting engagement.html?id=... = %q, want %q", href, want)
	}
}
