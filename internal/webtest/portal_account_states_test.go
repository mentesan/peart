// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/store"
)

// portalAccountRowsExpr reads every portal account row in the open client drawer as the three things
// this screen has to get right: who the row is about, what it says the account's state is, and what
// it offers to do about it. The buttons are read as their labels rather than counted, because an
// absent button and a renamed one are different defects and a count cannot tell them apart.
const portalAccountRowsExpr = `(() => {
	const rows = Array.from(document.querySelectorAll(".peart-drawer[open] .peart-portal-account-row"));
	const text = (node) => (node ? node.textContent.replace(/\s+/g, " ").trim() : "");
	return rows.map((row) => ({
		identity: text(row.querySelector(".peart-portal-account-identity")),
		status: text(row.querySelector(".peart-portal-account-text .peart-field-help")),
		buttons: Array.from(row.querySelectorAll("button")).map((b) => b.textContent.trim()),
	}));
})()`

type portalAccountRowView struct {
	Identity string   `json:"identity"`
	Status   string   `json:"status"`
	Buttons  []string `json:"buttons"`
}

// seedPortalAccount creates one client portal account on app's demo client and returns its id,
// together with the enrolment token's hash, which is what CompletePortalEnrollment matches on.
func seedPortalAccount(t *testing.T, app *App, email, displayName, token string) (string, string) {
	t.Helper()
	tokenHash := auth.HashEnrollmentToken(token)
	id, err := app.Store.CreatePortalAccount(
		context.Background(), store.CLIActor(), email, displayName, app.Demo.ClientID,
		"placeholder-hash", tokenHash, time.Now().UTC().Add(72*time.Hour),
	)
	if err != nil {
		t.Fatalf("webtest: create portal account %s: %v", email, err)
	}
	return id, tokenHash
}

// TestPortalAccountRowTellsTheThreeStatesApartOverBrowser is the screen no longer telling the
// administrator that they revoked an access they never granted.
//
// Three accounts under one client, and before this task all three were drawn from one boolean: an
// account invited and never redeemed read "Revoked", with a "Restore" button offering to undo
// something nobody did. The three rows are built here so that the only thing separating them is the
// pair of columns the row state is decided from.
//
// The invited one comes from the interface's own invite, and not from the store, for two reasons:
// it is the flow an administrator actually takes, and it is what puts the section through a reload
// whose end WaitForPortalAccountsReload can wait for. Opening the drawer loads the list too, but
// that load moves nothing this wait can see.
func TestPortalAccountRowTellsTheThreeStatesApartOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	const (
		invitedEmail   = "convidada@acme.example"
		activeEmail    = "ativa@acme.example"
		withdrawnEmail = "revogada@acme.example"
	)

	// Enrolled and signing in: CompletePortalEnrollment is the one write that turns an invite into
	// an account with access, and it clears deactivated_at as it goes.
	activeID, activeTokenHash := seedPortalAccount(t, app, activeEmail, "Conta Ativa", "tok-active")
	if err := app.Store.CompletePortalEnrollment(ctx, activeID, activeTokenHash, "enrolled-hash"); err != nil {
		t.Fatalf("webtest: enrol the active account: %v", err)
	}

	// Enrolled and then revoked, which is the only route to a withdrawn account: an invite that was
	// never redeemed has nothing to withdraw, and since this task the screen no longer offers to.
	withdrawnID, withdrawnTokenHash := seedPortalAccount(t, app, withdrawnEmail, "Conta Revogada", "tok-withdrawn")
	if err := app.Store.CompletePortalEnrollment(ctx, withdrawnID, withdrawnTokenHash, "enrolled-hash-2"); err != nil {
		t.Fatalf("webtest: enrol the account about to be revoked: %v", err)
	}
	if err := app.Store.SetPortalAccountActive(
		ctx, app.Demo.ClientID, withdrawnID, app.Demo.Admin.UserID, false,
	); err != nil {
		t.Fatalf("webtest: revoke the portal account: %v", err)
	}

	bctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	bctx, cancel = context.WithTimeout(bctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(bctx, t)

	const rowsSel = `.peart-drawer[open] .peart-portal-account-row`
	var rows []portalAccountRowView
	var withdrawnConfirm, invitedConfirm string
	RunSteps(bctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the clients screen", chromedp.Navigate(app.BaseURL() + "/clients.html")},
		Step{"the client list is there", chromedp.WaitVisible(`peart-client-list table tbody tr`, chromedp.ByQuery)},
		Step{"open the client drawer", ClickRowButton("peart-client-list table tbody tr", "Acme", "Edit")},
		Step{"the portal access section is there", WaitFor(
			"the portal access section's own invite fields in the client drawer", `(() => {
			const drawer = document.querySelector(".peart-drawer[open]");
			return {
				done: !!drawer && !!drawer.querySelector('input[placeholder="Name"]'),
				seen: drawer
					? Array.from(drawer.querySelectorAll("input")).map((i) => i.type + ":" + i.placeholder)
					: null,
			};
		})()`)},
		Step{"type the invited account's address", setInputValue(
			`.peart-drawer[open] input[type="email"]`, invitedEmail)},
		Step{"type its name", SetPortalInviteName("Conta Convidada")},
		Step{"invite it", ClickFoundSeeing("the Invite button in the client's portal access section",
			ButtonTextExpr(`.peart-drawer[open] button`, "Invite"),
			RowTextsExpr(`.peart-drawer[open] button`))},
		Step{"the invite landed", chromedp.WaitVisible(".peart-pending-link input", chromedp.ByQuery)},
		Step{"the section finished reloading", WaitForPortalAccountsReload()},
		Step{"read the three rows", chromedp.Evaluate(portalAccountRowsExpr, &rows)},
	)

	byEmail := map[string]portalAccountRowView{}
	for _, row := range rows {
		for _, email := range []string{invitedEmail, activeEmail, withdrawnEmail} {
			if strings.Contains(row.Identity, email) {
				byEmail[email] = row
			}
		}
	}
	if len(byEmail) != 3 {
		t.Fatalf("the drawer shows %d of the three accounts: %+v", len(byEmail), rows)
	}

	for _, tc := range []struct {
		email   string
		status  string
		absent  string
		buttons []string
		why     string
	}{
		{
			email: invitedEmail, status: "Awaiting enrolment", absent: "Revoked",
			buttons: []string{"Resend invitation", "Remove"},
			why: "nobody withdrew this account's access, so calling it revoked is a false label and" +
				" offering to restore it is an offer to undo something that never happened",
		},
		{
			email: activeEmail, status: "Active", absent: "Awaiting",
			buttons: []string{"Revoke", "Reset password", "Remove"},
			why:     "an account that signs in today is the one row where revoking is the thing to offer",
		},
		{
			email: withdrawnEmail, status: "Revoked", absent: "Awaiting",
			buttons: []string{"Restore", "Reactivate", "Remove"},
			why:     "an administrator withdrew this access, and restoring it is exactly what undoes that",
		},
	} {
		t.Run(tc.email, func(t *testing.T) {
			row := byEmail[tc.email]
			if !strings.Contains(row.Status, tc.status) {
				t.Errorf("status = %q, want it to say %q: %s", row.Status, tc.status, tc.why)
			}
			if strings.Contains(row.Status, tc.absent) {
				t.Errorf("status = %q, and it must not say %q: %s", row.Status, tc.absent, tc.why)
			}
			if strings.Join(row.Buttons, "|") != strings.Join(tc.buttons, "|") {
				t.Errorf("buttons = %v, want %v: %s", row.Buttons, tc.buttons, tc.why)
			}
		})
	}

	RunSteps(bctx, t,
		// window.confirm blocks chromedp's own event loop until answered, so it is replaced by one
		// that records what it was asked and declines: the question is the subject here, and
		// declining leaves all three rows in the states just asserted.
		Step{"capture confirmations instead of answering them", chromedp.Evaluate(
			`window.confirm = (msg) => { window.__confirmMessage = msg; return false; }`, nil)},
		Step{"ask to re-send the link to the withdrawn account",
			ClickRowButton(rowsSel, withdrawnEmail, "Reactivate")},
		Step{"read what it asked", chromedp.Evaluate(`window.__confirmMessage`, &withdrawnConfirm)},
		Step{"ask to re-send the link to the invited account",
			ClickRowButton(rowsSel, invitedEmail, "Resend invitation")},
		Step{"read what it asked", chromedp.Evaluate(`window.__confirmMessage`, &invitedConfirm)},
	)

	// The consequence the label alone cannot carry: on a withdrawn account, re-sending the link is
	// not only sending a link. Redeeming it runs CompletePortalEnrollment, which writes is_active = 1
	// and clears deactivated_at, so the access comes back in the hands of whoever holds the link.
	if !strings.Contains(withdrawnConfirm, "gives it back") {
		t.Errorf("the confirmation for a withdrawn account = %q, and it never says that redeeming the"+
			" link returns the access it is asking to send", withdrawnConfirm)
	}
	if strings.Contains(invitedConfirm, "gives it back") {
		t.Errorf("the confirmation for an invited account = %q, and it warns about returning an access"+
			" that was never taken away", invitedConfirm)
	}

	watcher.Assert(t)
}
