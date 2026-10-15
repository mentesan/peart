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

// TestRemovePortalAccountFromTheClientScreenOverBrowser is criterion 1 end to end: before this task
// there was no path anywhere, in the API or the interface, to remove a client's portal account, so a
// client that had ever been given portal access could not be deleted at all.
//
// Two accounts are invited and one is removed. The survivor is not decoration: the assertion after
// the reload is an ABSENCE, and an absence is satisfied by a roster that has not loaded yet. Waiting
// for the survivor to appear is what makes the absence mean something.
//
// The confirmation is accepted rather than dismissed, and the dialog's own text is read on the way
// past, because contract 4 is about what the operator is told before the click and a test that only
// clicked would be green with the two operations reading identically.
func TestRemovePortalAccountFromTheClientScreenOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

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

	const invitedEmail = "conta-a-remover@example.com"
	const survivorEmail = "conta-que-fica@example.com"
	if err := browserrun.Run(ctx,
		ClickWhenStill(`a[href="/clients.html"]`),
		chromedp.WaitVisible(`peart-client-list table tbody tr`, chromedp.ByQuery),
		ClickRowButton("peart-client-list table tbody tr", "Acme", "Edit"),
		WaitFor("the portal access section's own invite fields", `(() => {
			const drawer = document.querySelector(".peart-drawer[open]");
			return {
				done: !!drawer && !!drawer.querySelector('input[placeholder="Name"]'),
				seen: drawer ? drawer.textContent.replace(/\s+/g, " ").trim().slice(0, 200) : "no drawer",
			};
		})()`),
		setInputValue(`.peart-drawer[open] input[type="email"]`, invitedEmail),
		SetPortalInviteName("Conta A Remover"),
		ClickFoundSeeing("the Invite button",
			ButtonTextExpr(`.peart-drawer[open] button`, "Invite"),
			RowTextsExpr(`.peart-drawer[open] button`)),
		// The first row has to land before the form is filled again: the invite clears its own fields
		// and shows the pending link, and typing into it before that lands types into a form that is
		// about to be replaced.
		WaitFor("the first invited account listed", `(() => {
			const drawer = document.querySelector(".peart-drawer[open]");
			return {
				done: !!drawer && drawer.textContent.includes(`+jsString(invitedEmail)+`),
				seen: drawer ? drawer.textContent.replace(/\s+/g, " ").trim().slice(0, 300) : "no drawer",
			};
		})()`),
		setInputValue(`.peart-drawer[open] input[type="email"]`, survivorEmail),
		SetPortalInviteName("Conta Que Fica"),
		ClickFoundSeeing("the Invite button, for the survivor",
			ButtonTextExpr(`.peart-drawer[open] button`, "Invite"),
			RowTextsExpr(`.peart-drawer[open] button`)),
		WaitFor("both invited accounts listed in their client's own roster", `(() => {
			const drawer = document.querySelector(".peart-drawer[open]");
			const text = drawer ? drawer.textContent : "";
			return {
				done: text.includes(`+jsString(invitedEmail)+`) && text.includes(`+jsString(survivorEmail)+`),
				seen: Array.from(document.querySelectorAll(".peart-drawer[open] .peart-portal-account-row"))
					.map((r) => r.textContent.replace(/\s+/g, " ").trim()),
			};
		})()`),
	); err != nil {
		t.Fatalf("chromedp.Run (invite the two accounts): %v", err)
	}

	// The confirmation text, captured and accepted. Reading it is the point: revoking and removing
	// sit side by side and the operator has to be told which is which before the click.
	var confirmText string
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`(() => {
			window.__peartConfirmSeen = null;
			window.confirm = (msg) => { window.__peartConfirmSeen = msg; return true; };
		})()`, nil),
		// The Remove button of the row that names the account to remove, never the first one on the
		// screen: with two rows, position would pick whichever the roster happened to order first.
		ClickFoundSeeing("the Remove button on the row of the account to remove",
			RowButtonExpr(`.peart-drawer[open] .peart-portal-account-row`, invitedEmail, "Remove"),
			RowTextsExpr(`.peart-drawer[open] .peart-portal-account-row`)),
		WaitFor("the removed account gone and the other one still there", `(() => {
			const drawer = document.querySelector(".peart-drawer[open]");
			const text = drawer ? drawer.textContent : "";
			return {
				done: !text.includes(`+jsString(invitedEmail)+`) && text.includes(`+jsString(survivorEmail)+`),
				seen: Array.from(document.querySelectorAll(".peart-drawer[open] .peart-portal-account-row"))
					.map((r) => r.textContent.replace(/\s+/g, " ").trim()),
			};
		})()`),
		chromedp.Evaluate(`window.__peartConfirmSeen`, &confirmText),
	); err != nil {
		t.Fatalf("chromedp.Run (remove the account): %v", err)
	}

	if !strings.Contains(strings.ToLower(confirmText), "revok") {
		t.Errorf("the confirmation does not mention revoking, so it never says what removing is"+
			" different from: %q", confirmText)
	}

	// A fresh read from the server, after a reload, rather than the roster this page just re-rendered.
	// The row-level proof that user_account no longer holds it is TestDeletePortalAccountRemovesTheRow
	// in internal/store; what this adds is that the path through the interface reaches it.
	if err := browserrun.Run(ctx,
		chromedp.Reload(),
		chromedp.WaitVisible(`peart-client-list table tbody tr`, chromedp.ByQuery),
		ClickRowButton("peart-client-list table tbody tr", "Acme", "Edit"),
		WaitFor("the portal access section after a fresh load", `(() => {
			const drawer = document.querySelector(".peart-drawer[open]");
			return {
				done: !!drawer && !!drawer.querySelector('input[placeholder="Name"]'),
				seen: drawer ? drawer.textContent.replace(/\s+/g, " ").trim().slice(0, 300) : "no drawer",
			};
		})()`),
		// The survivor appearing is what says the roster came back from the server. Without it this
		// absence would be satisfied by a section that had not loaded anything at all.
		WaitFor("the survivor back from the server, and the removed one still gone", `(() => {
			const drawer = document.querySelector(".peart-drawer[open]");
			const text = drawer ? drawer.textContent : "";
			return {
				done: text.includes(`+jsString(survivorEmail)+`) && !text.includes(`+jsString(invitedEmail)+`),
				seen: text.replace(/\s+/g, " ").trim().slice(0, 300),
			};
		})()`),
	); err != nil {
		t.Fatalf("chromedp.Run (confirm the removal survives a fresh read): %v", err)
	}
	watcher.Assert(t)
}
