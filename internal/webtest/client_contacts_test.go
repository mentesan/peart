package webtest

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// contactWire and clientWire mirror just the JSON fields these tests read back, api/openapi.yaml's
// own ClientContact and ClientListItem shapes -- httpapi's own clientContactResponse and
// clientListItemResponse are unexported and package-local, so a black-box browser test in this
// package decodes the wire format itself rather than importing internal/httpapi's own DTOs.
type contactWire struct {
	Name         string `json:"name"`
	IsAuthorizer bool   `json:"is_authorizer"`
}

type clientWire struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

// loginThroughForm is client_edit_test.go's own login sequence, duplicated rather than shared: this
// package has no login-helper file to add it to short of inventing one, and every existing browser
// test in this package that reaches a <peart-header-identity> page (clients.html among them)
// already inlines the same steps rather than factoring a "helpers" file CLAUDE.md forbids. LoginAs
// is not usable here -- its own doc comment says clients.html specifically loses the race between
// its GET /auth/session and the CDP-injected cookie -- so this drives the real form instead.
func loginThroughForm(baseURL string, account loginTestAccount) []chromedp.Action {
	code := auth.GenerateTOTP(account.TOTPSecret, time.Now())
	return []chromedp.Action{
		chromedp.Navigate(baseURL + "/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, account.Email),
		setInputValue(`input[name="password"]`, account.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`a[href="/clients.html"]`, chromedp.ByQuery),
	}
}

// openCreateClientDrawer navigates to /clients.html and opens the "+ New client" drawer -- the
// sequence every create-flow test in this file continues with once loginThroughForm has run.
func openCreateClientDrawer(baseURL string) []chromedp.Action {
	return []chromedp.Action{
		chromedp.Navigate(baseURL + "/clients.html"),
		chromedp.WaitVisible(`peart-client-list .peart-list-toolbar button.peart-button--primary`, chromedp.ByQuery),
		chromedp.Click(`peart-client-list .peart-list-toolbar button.peart-button--primary`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="display_name"]`, chromedp.ByQuery),
	}
}

// setContactFieldValue sets the value of the input labeled ariaLabel inside the rowIndex-th
// .peart-contact-row and dispatches "input", the same event client-list.js's own contact field
// handlers listen for -- setInputValue's own idiom (bootstrap_test.go), scoped to one row among
// several rather than a single page-unique selector, since every contact row repeats the same four
// aria-labels.
func setContactFieldValue(rowIndex int, ariaLabel, value string) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf(`(() => {
		const row = document.querySelectorAll(".peart-contact-row")[%d];
		const el = row.querySelector('input[aria-label=%q]');
		el.value = %q;
		el.dispatchEvent(new Event("input", { bubbles: true }));
	})()`, rowIndex, ariaLabel, value), nil)
}

// setContactAuthorizer checks or unchecks the rowIndex-th contact row's own "Authorizer" checkbox.
func setContactAuthorizer(rowIndex int, checked bool) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf(`(() => {
		const row = document.querySelectorAll(".peart-contact-row")[%d];
		const el = row.querySelector('input[type="checkbox"]');
		el.checked = %t;
		el.dispatchEvent(new Event("change", { bubbles: true }));
	})()`, rowIndex, checked), nil)
}

// clickContactRemove clicks the rowIndex-th contact row's own "Remove" button.
func clickContactRemove(rowIndex int) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf(
		`document.querySelectorAll(".peart-contact-row")[%d].querySelector(".peart-contact-remove").click()`, rowIndex,
	), nil)
}

// fetchJSON drives a same-origin fetch against path and decodes the JSON body into out -- the same
// "read the API back directly, since a table cell would not prove the write landed" reasoning
// TestEditClientOverBrowser's own notes check already uses.
func fetchJSON(ctx context.Context, t *testing.T, path string, out any) {
	t.Helper()
	var body string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(
			fmt.Sprintf(`fetch(%q, { credentials: "same-origin" }).then((r) => r.text())`, path),
			&body,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) },
		),
	); err != nil {
		t.Fatalf("chromedp.Run (fetch %s): %v", path, err)
	}
	if err := json.Unmarshal([]byte(body), out); err != nil {
		t.Fatalf("decode response from %s (%q): %v", path, body, err)
	}
}

// findClientIDByDisplayName reads GET /clients and returns the id of the first item whose
// display_name matches -- the create drawer never surfaces the new id directly (the table reloads
// in place, task CLIENTS-REDESIGN), so this is how a test recovers it to then read the client's own
// contacts back.
func findClientIDByDisplayName(ctx context.Context, t *testing.T, displayName string) string {
	t.Helper()
	var page struct {
		Items []clientWire `json:"items"`
	}
	fetchJSON(ctx, t, "/api/v1/clients?limit=100", &page)
	for _, c := range page.Items {
		if c.DisplayName == displayName {
			return c.ID
		}
	}
	t.Fatalf("no client named %q in %+v", displayName, page.Items)
	return ""
}

// TestClientCreateDrawerAddsContactsOverBrowser is task CLIENTS-REDESIGN's own required proof for
// the create flow's second HTTP call: creating a client with contacts already added in the drawer
// results in POST /clients followed by PUT /clients/{id}/contacts, both landing -- the new client
// exists and its contacts, including the authorizer flag on the one row that set it, read back
// exactly as entered.
func TestClientCreateDrawerAddsContactsOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const displayName = "Contacts Proof Co"
	actions := append(loginThroughForm(baseURL, admin), openCreateClientDrawer(baseURL)...)
	actions = append(actions,
		setInputValue(`input[name="display_name"]`, displayName),
		setInputValue(`input[name="legal_name"]`, "Contacts Proof Co Ltda."),
		chromedp.Click(`peart-client-list .peart-contact-add`, chromedp.ByQuery),
		chromedp.Click(`peart-client-list .peart-contact-add`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-contact-row`, chromedp.ByQuery),
		setContactFieldValue(0, "Name", "Marina Souza"),
		setContactFieldValue(0, "Role", "Information security"),
		setContactAuthorizer(0, true),
		setContactFieldValue(1, "Name", "João Lima"),
		chromedp.Click(`peart-client-list .peart-drawer-foot button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
	)
	if err := chromedp.Run(ctx, actions...); err != nil {
		t.Fatalf("chromedp.Run (create client with contacts): %v", err)
	}

	clientID := findClientIDByDisplayName(ctx, t, displayName)
	var contacts []contactWire
	fetchJSON(ctx, t, "/api/v1/clients/"+clientID+"/contacts", &contacts)

	if len(contacts) != 2 {
		t.Fatalf("contacts = %+v, want 2", contacts)
	}
	var marina, joao *contactWire
	for i := range contacts {
		switch contacts[i].Name {
		case "Marina Souza":
			marina = &contacts[i]
		case "João Lima":
			joao = &contacts[i]
		}
	}
	if marina == nil || joao == nil {
		t.Fatalf("contacts = %+v, want both Marina Souza and João Lima", contacts)
	}
	if !marina.IsAuthorizer {
		t.Error("Marina Souza's is_authorizer = false, want true (the drawer's own checkbox was checked)")
	}
	if joao.IsAuthorizer {
		t.Error("João Lima's is_authorizer = true, want false (the drawer's own checkbox was never checked)")
	}
	watcher.Assert(t)
}

// TestClientCreateDrawerWithoutContactsOverBrowser is CLIENTS-REDESIGN's own required proof for the
// other half of the create flow: a client created with no contact ever added in the drawer ends up
// with an empty contact list -- the PUT this element skips when _contacts is empty never corrupts
// anything, since a skipped PUT and a PUT-of-an-empty-array are observationally identical here.
func TestClientCreateDrawerWithoutContactsOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const displayName = "No Contacts Co"
	actions := append(loginThroughForm(baseURL, admin), openCreateClientDrawer(baseURL)...)
	actions = append(actions,
		setInputValue(`input[name="display_name"]`, displayName),
		setInputValue(`input[name="legal_name"]`, "No Contacts Co Ltda."),
		chromedp.Click(`peart-client-list .peart-drawer-foot button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
	)
	if err := chromedp.Run(ctx, actions...); err != nil {
		t.Fatalf("chromedp.Run (create client without contacts): %v", err)
	}

	clientID := findClientIDByDisplayName(ctx, t, displayName)
	var contacts []contactWire
	fetchJSON(ctx, t, "/api/v1/clients/"+clientID+"/contacts", &contacts)
	if len(contacts) != 0 {
		t.Errorf("contacts = %+v, want none", contacts)
	}
	watcher.Assert(t)
}

// TestClientEditDrawerLoadsAndReplacesContactsOverBrowser is CLIENTS-REDESIGN's own required proof
// for the edit flow: opening the edit drawer loads the client's existing contacts (GET), removing one
// in the drawer and saving writes the whole reduced list back (PUT) -- the removed contact is gone,
// the kept one survives. The two contacts it edits are seeded through the create drawer itself
// (the same sequence TestClientCreateDrawerAddsContactsOverBrowser already proves works), rather
// than a direct store write, so the whole round trip -- create with contacts, reopen, edit, save --
// is what this test actually exercises.
func TestClientEditDrawerLoadsAndReplacesContactsOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const displayName = "Edit Contacts Co"
	seedActions := append(loginThroughForm(baseURL, admin), openCreateClientDrawer(baseURL)...)
	seedActions = append(seedActions,
		setInputValue(`input[name="display_name"]`, displayName),
		setInputValue(`input[name="legal_name"]`, "Edit Contacts Co Ltda."),
		chromedp.Click(`peart-client-list .peart-contact-add`, chromedp.ByQuery),
		chromedp.Click(`peart-client-list .peart-contact-add`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-contact-row`, chromedp.ByQuery),
		setContactFieldValue(0, "Name", "Marina Souza"),
		setContactFieldValue(1, "Name", "João Lima"),
		chromedp.Click(`peart-client-list .peart-drawer-foot button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
	)
	if err := chromedp.Run(ctx, seedActions...); err != nil {
		t.Fatalf("chromedp.Run (seed client with contacts): %v", err)
	}

	// Matched by its own row's text, not a positional selector, the same idiom
	// clientDeleteButtonExpr (toast_adoption_test.go) already establishes: the row's first button is
	// "Edit" (client-list.js's own _renderRow order: Editar, Logo, Excluir).
	editButtonExpr := fmt.Sprintf(`Array.from(document.querySelectorAll("peart-client-list table tbody tr"))
		.find((tr) => tr.textContent.includes(%q))
		.querySelectorAll("button")[0]`, displayName)

	var rowCountAfterLoad int
	var firstContactName string
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/clients.html"),
		chromedp.WaitVisible(`peart-client-list table tbody tr`, chromedp.ByQuery),
		chromedp.Evaluate(editButtonExpr+`.click()`, nil),
		chromedp.WaitVisible(`.peart-contact-row`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-contact-row").length`, &rowCountAfterLoad),
		// Not a ":first-of-type" CSS selector: .peart-contact-row is not the only <div> among its own
		// siblings (the client fields above it are <div class="peart-field"> too), so ":first-of-type"
		// would count position among every sibling <div>, not just the ones with this class, and match
		// nothing -- indexing the same querySelectorAll() every other contact-row helper in this file
		// already uses is what actually reaches the first row.
		chromedp.Evaluate(
			`document.querySelectorAll(".peart-contact-row")[0].querySelector('input[aria-label="Name"]').value`,
			&firstContactName,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (open edit drawer): %v", err)
	}
	if rowCountAfterLoad != 2 {
		t.Fatalf("contact rows after opening edit drawer = %d, want 2 (loaded from GET)", rowCountAfterLoad)
	}
	// ListClientContacts orders oldest first, so index 0 is the contact this test's own seed step
	// added at row 0, "Marina Souza."
	if firstContactName != "Marina Souza" {
		t.Fatalf("first contact row name = %q, want %q (drawer must load existing contacts, not start blank)",
			firstContactName, "Marina Souza")
	}

	if err := chromedp.Run(ctx,
		clickContactRemove(1),
		chromedp.Click(`peart-client-list .peart-drawer-foot button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (remove contact and save): %v", err)
	}

	clientID := findClientIDByDisplayName(ctx, t, displayName)
	var contacts []contactWire
	fetchJSON(ctx, t, "/api/v1/clients/"+clientID+"/contacts", &contacts)
	if len(contacts) != 1 || contacts[0].Name != "Marina Souza" {
		t.Fatalf("contacts after removing João Lima and saving = %+v, want only Marina Souza", contacts)
	}
	watcher.Assert(t)
}
