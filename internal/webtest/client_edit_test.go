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

// TestEditClientOverBrowser is task 14.2's own required proof: PATCH /clients/{id} existed, tested,
// since task 10.1, with nothing in the interface ever calling it. Edits the seeded "Acme" client's
// own display name and notes through the edit drawer client-list.js now renders (task
// CLIENTS-REDESIGN replaced the original inline edit row with it), and confirms the change lands in
// the same table without a page reload.
//
// Logs in through the real form, not LoginAs: clients.html mounts <peart-header-identity>, whose own
// GET /auth/session call races LoginAs's CDP-injected cookie and loses on this page specifically --
// no existing LoginAs-based test hits a header-identity page for the same reason. Real login has no
// such race, the same reason nav_test.go's own TestNavCreateClientAndEngagementOverBrowser already
// uses it to reach this exact page.
func TestEditClientOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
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
		chromedp.WaitVisible(`a[href="/clients.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	const newName = "Acme Consultoria Renomeada"
	const newNotes = "Cliente reativado após revisão de contrato."
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Click(`a[href="/clients.html"]`, chromedp.ByQuery),
		// The row's own first button is "Editar" (client-list.js's own _renderRow order: Editar, Logo,
		// Excluir), which opens the edit drawer rather than an inline row any more.
		chromedp.WaitVisible("peart-client-list table tbody tr button", chromedp.ByQuery),
		chromedp.Click("peart-client-list table tbody tr button", chromedp.ByQuery),
		chromedp.WaitVisible(`input[id="client-display-name"]`, chromedp.ByQuery),
		setInputValue(`input[id="client-display-name"]`, newName),
		setInputValue(`input[id="client-notes"]`, newNotes),
		// Scoped through .peart-drawer-foot: the toolbar's own "+ Novo cliente" button is also a
		// .peart-button--primary and comes first in DOM order, so an unscoped selector would match it
		// instead of the drawer's own submit.
		chromedp.Click(`peart-client-list .peart-drawer-foot button[type="submit"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	// The edit row's own submit reloads the whole list (this._load()); polling its own text content
	// waits for that round trip to finish, rather than assuming the click alone was enough.
	if err := chromedp.Run(ctx,
		chromedp.Poll(`document.querySelector("peart-client-list")?.textContent.includes(`+
			"`"+newName+"`"+`)`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (poll for updated name): %v", err)
	}

	var tableHTML string
	if err := chromedp.Run(ctx, chromedp.OuterHTML("peart-client-list", &tableHTML, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (read table): %v", err)
	}
	if !strings.Contains(tableHTML, newName) {
		t.Errorf("client list does not show the edited display name %q:\n%s", newName, tableHTML)
	}

	// notes never renders in the table row itself, so the only way to prove it really reached
	// PATCH /clients/{id} (not just display_name, which the table would show either way) is to read
	// it back from the API directly.
	var body string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(
			`fetch("/api/v1/clients", { credentials: "same-origin" }).then((r) => r.text())`,
			&body,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) },
		),
	); err != nil {
		t.Fatalf("chromedp.Run (fetch clients): %v", err)
	}
	if !strings.Contains(body, newNotes) {
		t.Errorf("GET /clients does not contain the edited notes %q:\n%s", newNotes, body)
	}
	watcher.Assert(t)
}

// TestDeleteClientOverBrowser is task 15.1's own browser-level proof: DELETE /clients/{id} existed,
// tested, since task 10.1, with nothing in the interface ever calling it. Creates a fresh client
// with no engagement -- exactly the case store.DeleteClient succeeds for -- and deletes it,
// confirming the row is really gone from the table.
func TestDeleteClientOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`a[href="/clients.html"]`, chromedp.ByQuery),
		chromedp.Click(`a[href="/clients.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and navigate): %v", err)
	}

	const disposableName = "Cliente Descartável"
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`peart-client-list .peart-list-toolbar button.peart-button--primary`, chromedp.ByQuery),
		chromedp.Click(`peart-client-list .peart-list-toolbar button.peart-button--primary`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="display_name"]`, chromedp.ByQuery),
		setInputValue(`input[name="display_name"]`, disposableName),
		setInputValue(`input[name="legal_name"]`, "Cliente Descartável ME"),
		chromedp.Click(`peart-client-list .peart-drawer-foot button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector("peart-client-list table tbody")?.textContent.includes(%q)`, disposableName,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (create client): %v", err)
	}

	// Matched by its own row's text, not a positional selector: newLoginTestServer already seeds
	// one client ("Acme"), so a positional "first button" would be ambiguous the moment row order
	// is not what the test expects.
	deleteButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("peart-client-list table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, disposableName, "Delete")

	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Evaluate(deleteButtonExpr+`.click()`, nil),
		chromedp.Poll(fmt.Sprintf(
			`!document.querySelector("peart-client-list table tbody")?.textContent.includes(%q)`, disposableName,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (delete client): %v", err)
	}
	watcher.Assert(t)
}
