// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestInvitePortalAccountFromTheClientScreenOverBrowser is the admin half of the portal invite,
// end to end, from where it now lives: the client's own edit drawer, not the users screen (task
// CLIENT-PORTAL-ACCESS-HAS-A-LIFECYCLE). An account that cannot exist without a client_id belongs
// on the client, and creating it on one screen while administering it on another was the confusion
// the move ends.
//
// It also keeps task PUBLIC-URL's own assertion, which is the load-bearing one: with
// portal.public_url unset -- this server leaves it so, the common shape before an operator has
// wired it up -- the interface shows the RAW token and never a link it assembled itself. This
// browser is talking to the internal surface and cannot know the portal's address; a guessed link
// looks usable, which is worse than none.
func TestInvitePortalAccountFromTheClientScreenOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := NewUnseeded(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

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

		chromedp.WaitVisible(`a[href="/clients.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	const invitedEmail = "cliente-convidado@example.com"
	const invitedName = "Contato do Cliente"
	var pendingToken string
	if err := browserrun.Run(ctx,
		ClickWhenStill(`a[href="/clients.html"]`),
		chromedp.WaitVisible(`peart-client-list table tbody tr`, chromedp.ByQuery),
		// The seeded client's own edit button. The portal section is edit-only, the same gate the
		// logo field uses: there is no client id to hang an account off before the first save.
		ClickRowButton("peart-client-list table tbody tr", "Acme", "Edit"),
		// Named, not a bare WaitVisible: when the section is not there this says so and prints the
		// fields the drawer does have, instead of spending the whole deadline to report that a
		// context expired (task A-MISSING-NODE-DOES-NOT-THROW's lesson).
		WaitFor("the portal access section's own invite fields in the client drawer", `(() => {
			const drawer = document.querySelector(".peart-drawer[open]");
			return {
				done: !!drawer && !!drawer.querySelector('input[placeholder="Name"]'),
				seen: drawer
					? Array.from(drawer.querySelectorAll("input")).map((i) => i.type + ":" + i.placeholder)
					: null,
			};
		})()`),
		setInputValue(`.peart-drawer[open] input[type="email"]`, invitedEmail),
		SetPortalInviteName(invitedName),
		ClickFoundSeeing("the Invite button in the client's portal access section",
			ButtonTextExpr(`.peart-drawer[open] button`, "Invite"),
			RowTextsExpr(`.peart-drawer[open] button`)),
		chromedp.WaitVisible(".peart-pending-link input", chromedp.ByQuery),
		chromedp.Value(".peart-pending-link input", &pendingToken, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (invite portal account): %v", err)
	}
	if pendingToken == "" {
		t.Fatal("pending token input is empty")
	}
	if strings.Contains(pendingToken, "/enroll.html") {
		t.Fatalf("pending value = %q, want a raw token, not a built URL: this admin UI cannot know the"+
			" portal's own address", pendingToken)
	}

	// The account it just created is listed under the same client, which is the whole point of the
	// task: before it, the screen that created the account was the one screen unable to show it.
	var rows string
	if err := browserrun.Run(ctx,
		// The banner waited for above is produced by the POST's own response; this listing is
		// produced by the GET that _invitePortalAccount fires after it
		// (web/js/components/client-list.js, _loadPortalAccounts). Two requests, and between them the
		// section still shows whatever it showed before -- here, the empty-section note -- so reading
		// the drawer without waiting for the second one is a race the gate loses under contention,
		// measured with the response delayed in task THE-PORTAL-ACCESS-READ-WAITS-FOR-ITS-RELOAD.
		WaitForPortalAccountsReload(),
		chromedp.OuterHTML(".peart-drawer[open]", &rows, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read the drawer): %v", err)
	}
	if !strings.Contains(rows, invitedEmail) {
		t.Errorf("the invited account does not appear in its own client's listing: %s", rows)
	}

	watcher.Assert(t)
}

// SetPortalInviteName types into the portal section's own name field. It is matched by its
// placeholder rather than by position: the drawer holds several text inputs (contacts among them)
// and an index would silently move the day a field is added above.
func SetPortalInviteName(value string) chromedp.Action {
	return setInputValue(`.peart-drawer[open] input[placeholder="Name"]`, value)
}

// WaitForPortalAccountsReload waits until the invite the client drawer's portal access section just
// made has finished reloading that section's list: its own Invite button is enabled again.
// _invitePortalAccount (web/js/components/client-list.js) sets _portalBusy before the POST and
// clears it in its finally, after awaiting _loadPortalAccounts, so the button coming back is the end
// of the reload and is produced by nothing else. The banner is registered before that await, which
// is why seeing the banner says nothing about the list.
//
// It waits for the effect and never for the value: "the reload finished", not "the account I am
// about to assert is listed". A wait written on the asserted value turns a product defect into a
// deadline expiry and sends the next reader to instrument the page by hand, which is what
// docs/browser-test-conventions.md's own "a espera é pelo efeito do gesto" section is about. So a
// reload that lands without the invited account satisfies this and the assertion fails showing the
// HTML, which is the outcome worth having.
//
// WaitForListReload is the roster's wait and does not serve here: this section has no
// peart-list-state and no table. _loadPortalAccounts does not clear _portalAccounts before asking,
// so during the reload the section shows the previous list -- for a client's first account, the
// empty-section note -- and never a loading sign. The button is the only signal that moves.
//
// seen carries what tells the ways of failing apart: the button's own disabled state, the
// empty-section note when that is the element the invite row follows, and the text of every account
// row present. A reload still in flight is seen as disabled with the old content beside it; one that
// landed without the account is seen as the accounts it did bring.
func WaitForPortalAccountsReload() chromedp.Action {
	return WaitFor("the client drawer's portal access list to finish reloading", `(() => {
		const row = document.querySelector(".peart-drawer[open] .peart-portal-invite-row");
		if (!row) return { done: false, seen: { inviteRow: null } };
		const button = row.querySelector("button");
		const disabled = button ? button.disabled : null;
		const previous = row.previousElementSibling;
		const note = previous && previous.matches("p.peart-field-help") ? previous.textContent.trim() : null;
		const accounts = Array.from(
			document.querySelectorAll(".peart-drawer[open] .peart-portal-account-row"),
		).map((a) => a.textContent.replace(/\s+/g, " ").trim());
		return { done: disabled === false, seen: { disabled, emptyNote: note, accounts } };
	})()`)
}
