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
		// The link itself is opened first: task 15.5's own retractable nav panel keeps its links
		// translateX(100%) off-screen until the toggle button is clicked, so a click on the link
		// alone -- the "menu presente e navegável" acceptance criterion this test exists for, not
		// just a page that happens to work if loaded directly -- has nothing to land on otherwise.
		chromedp.Click(".app-nav-toggle", chromedp.ByQuery),
		chromedp.Click(`a[href="/clients.html"]`, chromedp.ByQuery),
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
		chromedp.Click(".app-nav-toggle", chromedp.ByQuery),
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

// TestNavDrawerOpensAndClosesOverBrowser is task 15.5's own proof for the retractable panel itself,
// not just that a link inside it still navigates once opened (every other test above and elsewhere
// that clicks a nav link already exercises that half). Covers the toggle button's own open/close
// state and both ways to dismiss it without navigating: Escape and clicking the backdrop.
func TestNavDrawerOpensAndClosesOverBrowser(t *testing.T) {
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
		chromedp.WaitVisible(".app-nav-toggle", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	var expandedAfterOpen, expandedAfterEscape string
	if err := chromedp.Run(ctx,
		chromedp.AttributeValue(".app-nav-toggle", "aria-expanded", &expandedAfterOpen, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read initial aria-expanded): %v", err)
	}
	if expandedAfterOpen != "false" {
		t.Errorf("aria-expanded before ever opening = %q, want false", expandedAfterOpen)
	}

	if err := chromedp.Run(ctx,
		chromedp.Click(".app-nav-toggle", chromedp.ByQuery),
		chromedp.WaitVisible(".app-nav--open", chromedp.ByQuery),
		chromedp.WaitVisible(".app-nav-backdrop", chromedp.ByQuery),
		chromedp.AttributeValue(".app-nav-toggle", "aria-expanded", &expandedAfterOpen, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open): %v", err)
	}
	if expandedAfterOpen != "true" {
		t.Errorf("aria-expanded after opening = %q, want true", expandedAfterOpen)
	}

	// Escape closes it without navigating anywhere.
	if err := chromedp.Run(ctx,
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotPresent(".app-nav--open", chromedp.ByQuery),
		chromedp.AttributeValue(".app-nav-toggle", "aria-expanded", &expandedAfterEscape, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (escape): %v", err)
	}
	if expandedAfterEscape != "false" {
		t.Errorf("aria-expanded after Escape = %q, want false", expandedAfterEscape)
	}

	// Clicking the backdrop closes it too.
	if err := chromedp.Run(ctx,
		chromedp.Click(".app-nav-toggle", chromedp.ByQuery),
		chromedp.WaitVisible(".app-nav-backdrop", chromedp.ByQuery),
		chromedp.Click(".app-nav-backdrop", chromedp.ByQuery),
		chromedp.WaitNotPresent(".app-nav--open", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (backdrop click): %v", err)
	}

	watcher.Assert(t)
}
