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
)

// selectOptionByText is setInputValue's own sibling for a <select>: PeartEngagementPanel's client
// picker binds @change, not @input, and its <option> values are server-assigned client ids the test
// cannot predict in advance, so this finds the option by its visible text (the client's own
// display_name) and dispatches a real "change" event for it, the same event a person choosing from
// the dropdown would produce.
func selectOptionByText(selector, optionText string) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf(`(() => {
		const el = document.querySelector(%q);
		const opt = Array.from(el.options).find((o) => o.textContent === %q);
		if (!opt) throw new Error("no option with text " + %q);
		el.value = opt.value;
		el.dispatchEvent(new Event("change", { bubbles: true }));
	})()`, selector, optionText, optionText), nil)
}

// TestNavCreateClientAndEngagementOverBrowser is task 10.1's own end-to-end proof: <peart-nav>
// really moves the caller between pages (not just renders links), and both create forms it exists
// to lead to -- PeartClientList's and PeartEngagementPanel's own, both AdminOnly() on the backend
// -- actually reach POST /clients and POST /engagements and the panel shows the result, none of
// which had any path through the interface before this task. newLoginTestServer (task 9.21) is
// reused as-is: it already registers RegisterEngagementRoutes, the same routes POST /clients and
// POST /engagements need, and already seeds one active administrator to log in as.
func TestNavCreateClientAndEngagementOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, account := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(account.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, account.Email),
		setInputValue(`input[name="password"]`, account.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),

		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),

		// Back on "/", now with a real session: PeartNav is only mounted once the panel is, so
		// waiting for its own "Clientes" link is also waiting for the whole login chain to have
		// worked, the same way login_test.go waits for the panel's own table.
		chromedp.WaitVisible(`a[href="/clients.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	const clientDisplayName = "Nova Cliente Ltda"
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		// Clicked in the sidebar, which is simply there since task REDESIGN-NAV -- no gesture stands
		// between a caller and a link any more, which is the "menu presente e navegável" criterion
		// this test exists for.
		chromedp.Click(`a[href="/clients.html"]`, chromedp.ByQuery),
		// The URL first, from the Go side: a click that navigates tears down the execution context a
		// DOM-side wait polls in, and this repository has been bitten by that twice (see
		// WaitForLocationContaining's own doc comment). Wait for the new page, then for its content.
		WaitForLocationContaining("/clients.html"),
		chromedp.WaitVisible(`input[name="display_name"]`, chromedp.ByQuery),
		setInputValue(`input[name="display_name"]`, clientDisplayName),
		setInputValue(`input[name="legal_name"]`, "Nova Cliente Ltda ME"),
		chromedp.Click(`peart-client-list button[type="submit"]`, chromedp.ByQuery),
		// newLoginTestServer already seeds one client ("Acme"), so a table is already on screen
		// before this click: waiting on the second row, not the table itself, is what actually
		// waits for POST /clients and the reload it triggers to have finished.
		chromedp.WaitVisible("peart-client-list table tbody tr:nth-child(2)", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (create client): %v", err)
	}

	var clientListHTML string
	if err := chromedp.Run(ctx,
		chromedp.OuterHTML("peart-client-list", &clientListHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read client list): %v", err)
	}
	if !strings.Contains(clientListHTML, clientDisplayName) {
		t.Fatalf("client list does not contain the newly created client %q:\n%s", clientDisplayName, clientListHTML)
	}

	const engagementTitle = "Teste de intrusão interna"
	var panelHTML string
	if err := chromedp.Run(ctx,
		chromedp.Click(`a[href="/"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`select[name="client_id"]`, chromedp.ByQuery),
		selectOptionByText(`select[name="client_id"]`, clientDisplayName),
		setInputValue(`input[name="title"]`, engagementTitle),
		chromedp.Click(`peart-engagement-panel button[type="submit"]`, chromedp.ByQuery),
		// The table with the seeded engagement is already on screen before this click: waiting on
		// it alone would be vacuously true and race the actual POST /engagements round trip, the
		// same mistake nav-menu's own predecessor (enroll_test.go) already made once with
		// .app-header. Waiting on the second row is waiting for the reload this submit triggers to
		// have actually finished.
		chromedp.WaitVisible("peart-engagement-panel table tbody tr:nth-child(2)", chromedp.ByQuery),
		chromedp.OuterHTML("peart-engagement-panel", &panelHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (create engagement): %v", err)
	}
	if !strings.Contains(panelHTML, engagementTitle) {
		t.Errorf("panel does not contain the newly created engagement %q:\n%s", engagementTitle, panelHTML)
	}
	if !strings.Contains(panelHTML, account.EngagementTitle) {
		t.Errorf("panel lost the seeded engagement %q after creating a new one:\n%s", account.EngagementTitle, panelHTML)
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// The sidebar is simply there: no gesture stands between a caller and a navigation link.
	var collapsedAtRest, collapsedAfterClick, rememberedAfterReload bool
	var currentHref string
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
		chromedp.Evaluate(`document.documentElement.classList.contains("app--nav-collapsed")`, &collapsedAtRest),
		chromedp.Click(".app-sidebar-collapse", chromedp.ByQuery),
		chromedp.Evaluate(`document.documentElement.classList.contains("app--nav-collapsed")`, &collapsedAfterClick),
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
	if !collapsedAfterClick {
		t.Error("clicking collapse did not collapse the rail")
	}
	if !rememberedAfterReload {
		t.Error("the collapsed rail was not remembered across a reload")
	}
	if currentHref != "/clients.html" {
		t.Errorf("current item = %q, want the page being shown: aria-current follows the path", currentHref)
	}

	// Narrow: the sidebar is a drawer the burger opens and Escape closes. Its own browser context,
	// because the viewport is a property of the whole session and this half is about the other one.
	narrowCtx, cancelNarrow := chromedp.NewContext(context.Background())
	defer cancelNarrow()
	narrowCtx, cancelNarrowTimeout := context.WithTimeout(narrowCtx, BrowserTestTimeout)
	defer cancelNarrowTimeout()

	narrowWatcher := NewWatcher(narrowCtx, t)

	var openAfterBurger, openAfterEscape bool
	if err := chromedp.Run(narrowCtx,
		chromedp.EmulateViewport(720, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible(".app-burger", chromedp.ByQuery),
		chromedp.Click(".app-burger", chromedp.ByQuery),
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

	read := func(t *testing.T, user DemoUser) []string {
		t.Helper()
		ctx, cancel := chromedp.NewContext(context.Background())
		defer cancel()
		ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
		defer cancel()

		watcher := NewWatcher(ctx, t)

		var hrefs []string
		if err := chromedp.Run(ctx,
			DesktopViewport(),
			LoginAs(app.BaseURL(), user),
			chromedp.Navigate(app.BaseURL()+"/clients.html"),
			chromedp.WaitVisible(".app-sidebar .app-nav-item", chromedp.ByQuery),
			// The admin items arrive with the session fetch, a beat after the first four, so this waits
			// for the list to settle rather than reading whichever render happened to be current.
			chromedp.Sleep(1500*time.Millisecond),
			chromedp.Evaluate(`Array.from(document.querySelectorAll(".app-sidebar .app-nav-item"))
				.map((a) => a.getAttribute("href"))`, &hrefs),
		); err != nil {
			t.Fatalf("chromedp.Run: %v", err)
		}
		watcher.Assert(t)
		return hrefs
	}

	adminItems := read(t, app.Demo.Admin)
	wantAdmin := []string{"/", "/clients.html", "/methodologies.html", "/library.html", "/users.html", "/settings.html"}
	if len(adminItems) != len(wantAdmin) {
		t.Fatalf("admin sidebar items = %v, want %v", adminItems, wantAdmin)
	}
	for i := range wantAdmin {
		if adminItems[i] != wantAdmin[i] {
			t.Errorf("admin sidebar items = %v, want %v", adminItems, wantAdmin)
			break
		}
	}

	pentesterItems := read(t, app.Demo.Pentester)
	wantPentester := []string{"/", "/clients.html", "/methodologies.html", "/library.html"}
	if len(pentesterItems) != len(wantPentester) {
		t.Fatalf("pentester sidebar items = %v, want %v (no admin screens)", pentesterItems, wantPentester)
	}
	for i := range wantPentester {
		if pentesterItems[i] != wantPentester[i] {
			t.Errorf("pentester sidebar items = %v, want %v", pentesterItems, wantPentester)
			break
		}
	}
}
