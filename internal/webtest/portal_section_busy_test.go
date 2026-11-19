// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// portalDeleteCounter counts the account removals this browser actually put on the wire, through CDP
// network events. Not by wrapping window.fetch: createRequestCounter
// (finding_create_single_post_test.go) records that such a wrapper was tried on this codebase and
// intercepted none of the application's own requests. Network events observe what the browser sent,
// which is the question this test exists to ask.
type portalDeleteCounter struct {
	mu   sync.Mutex
	sent []string
}

func watchPortalDeletes(ctx context.Context) *portalDeleteCounter {
	c := &portalDeleteCounter{}
	chromedp.ListenTarget(ctx, func(ev any) {
		sent, ok := ev.(*network.EventRequestWillBeSent)
		if !ok || sent.Request.Method != "DELETE" || !strings.Contains(sent.Request.URL, "/portal-accounts/") {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.sent = append(c.sent, sent.Request.URL)
	})
	return c
}

func (c *portalDeleteCounter) seen() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.sent...)
}

// portalSectionStateExpr reads what the portal access section offers to do right now, plus whether
// anything on screen is reporting a failure. Both error surfaces are asked about: _portalError
// renders through formError as .peart-setup-error inside the drawer, and the remove and revoke paths
// report through notify, which is the toaster singleton outside it.
const portalSectionStateExpr = `(() => {
	const drawer = document.querySelector(".peart-drawer[open]");
	if (!drawer) return { drawer: false, invite: null, rows: [], error: false, errorToast: false };
	const invite = drawer.querySelector(".peart-portal-invite-row button");
	const rows = Array.from(drawer.querySelectorAll(".peart-portal-account-row button"));
	return {
		drawer: true,
		invite: invite ? invite.disabled : null,
		rows: rows.map((b) => ({ label: b.textContent.trim(), disabled: b.disabled })),
		error: !!drawer.querySelector(".peart-setup-error"),
		errorToast: !!document.querySelector(".peart-toast--error"),
	};
})()`

type portalSectionButton struct {
	Label    string `json:"label"`
	Disabled bool   `json:"disabled"`
}

type portalSectionState struct {
	Drawer     bool                  `json:"drawer"`
	Invite     *bool                 `json:"invite"`
	Rows       []portalSectionButton `json:"rows"`
	Error      bool                  `json:"error"`
	ErrorToast bool                  `json:"errorToast"`
}

func (s portalSectionState) enabled() []string {
	var out []string
	if s.Invite != nil && !*s.Invite {
		out = append(out, "Invite")
	}
	for _, b := range s.Rows {
		if !b.Disabled {
			out = append(out, b.Label)
		}
	}
	return out
}

// clickRemoveAgainExpr attempts the second click the way a person attempts it, and reports whether
// the button was disabled when it landed. Through element.click() and not through ClickWhenStill,
// which refuses a disabled control and would spend the whole wait before failing: here the refusal
// is the subject, so the click has to be attempted and allowed to come to nothing.
func clickRemoveAgainExpr(email string) string {
	return fmt.Sprintf(`(() => {
		const rows = Array.from(document.querySelectorAll(".peart-drawer[open] .peart-portal-account-row"));
		const row = rows.filter((r) => r.textContent.includes(%q))[0];
		if (!row) return { found: false, wasDisabled: null };
		const remove = Array.from(row.querySelectorAll("button"))
			.filter((b) => b.textContent.trim() === "Remove")[0];
		if (!remove) return { found: false, wasDisabled: null };
		const wasDisabled = remove.disabled;
		remove.click();
		return { found: true, wasDisabled };
	})()`, email)
}

type secondClick struct {
	Found       bool  `json:"found"`
	WasDisabled *bool `json:"wasDisabled"`
}

// TestPortalSectionRefusesASecondWriteWhileOneIsInFlightOverBrowser is the double click on Remove,
// and what it costs when nothing says an operation is running.
//
// Nothing changes on screen while the write is in flight, because the list is only replaced when the
// reload returns, so a second click is a correct reading of the screen rather than carelessness. The
// second DELETE is answered ErrNotFound and the component shows that as a failure, telling the
// operator that an operation which succeeded had failed.
//
// The assertion is the request count and not the disabled attribute. The attribute is how this is
// implemented today; what the task exists to prevent is the second request, and a test written on
// the attribute would keep passing if some later edit disabled the button without stopping the
// click. The attribute is read too, because it is what makes the failure legible when the count is
// wrong.
func TestPortalSectionRefusesASecondWriteWhileOneIsInFlightOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	const removedEmail = "removivel@acme.example"
	id, tokenHash := seedPortalAccount(t, app, removedEmail, "Conta Removivel", "tok-removable")
	if err := app.Store.CompletePortalEnrollment(ctx, id, tokenHash, "enrolled-hash"); err != nil {
		t.Fatalf("webtest: enrol the account to be removed: %v", err)
	}

	bctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	bctx, cancel = context.WithTimeout(bctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(bctx, t)
	deletes := watchPortalDeletes(bctx)
	hold := newRequestHold(bctx)

	const rowsSel = `.peart-drawer[open] .peart-portal-account-row`
	var whileInFlight, whileReloading, afterReload portalSectionState
	var second secondClick
	RunSteps(bctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the clients screen", chromedp.Navigate(app.BaseURL() + "/clients.html")},
		Step{"the client list is there", chromedp.WaitVisible(`peart-client-list table tbody tr`, chromedp.ByQuery)},
		Step{"open the client drawer", ClickRowButton("peart-client-list table tbody tr", "Acme", "Edit")},
		Step{"the account is listed", chromedp.WaitVisible(rowsSel, chromedp.ByQuery)},

		// window.confirm blocks chromedp's own event loop until answered, the same override the
		// other destructive-action tests in this package use.
		Step{"answer the confirmation", chromedp.Evaluate(`window.confirm = () => true`, nil)},
		// Both halves of the operation are held, and separately, because the section has to stay
		// busy across the seam between them. The per-account route carries a second path segment and
		// is the DELETE; the listing the reload asks for is /portal-accounts with nothing after it.
		// Holding only the first would leave "it came back too early" unmeasurable, since the reload
		// would land before anything could look.
		Step{"hold the removal and the reload", hold.holdPatterns([]*fetch.RequestPattern{
			{URLPattern: "*/portal-accounts/*", RequestStage: fetch.RequestStageRequest},
			{URLPattern: "*/portal-accounts", RequestStage: fetch.RequestStageRequest},
		})},
		Step{"click Remove", ClickRowButton(rowsSel, removedEmail, "Remove")},
		Step{"the removal is in flight", hold.waitPausedN(1)},
		Step{"read the section while the write is held", chromedp.Evaluate(portalSectionStateExpr, &whileInFlight)},
		Step{"click Remove again", chromedp.Evaluate(clickRemoveAgainExpr(removedEmail), &second)},

		// The seam: the write has been answered, the list has not. The screen still shows the row
		// that no longer exists, so this is precisely the window in which acting again acts on a
		// listing that is already wrong.
		Step{"let the removal through, keep intercepting", hold.releaseFirst()},
		Step{"the reload is in flight", hold.waitPausedN(1)},
		Step{"read the section while the reload is held", chromedp.Evaluate(portalSectionStateExpr, &whileReloading)},

		Step{"let the reload through", hold.release()},
		Step{"the section finished reloading", WaitForPortalAccountsReload()},
		Step{"read the section once it has", chromedp.Evaluate(portalSectionStateExpr, &afterReload)},
	)

	if sent := deletes.seen(); len(sent) != 1 {
		t.Errorf("the browser sent %d DELETE(s) for one account, want exactly 1: %v.\n"+
			"A second one is the defect this task exists for: it is answered ErrNotFound and reported"+
			" to the operator as a failed removal, for a removal that worked", len(sent), sent)
	}

	if !second.Found {
		t.Error("the second click found no Remove button to press, so it proved nothing about the" +
			" section refusing it: the row should still be on screen while the removal is held")
	}
	switch {
	case second.WasDisabled == nil:
		t.Error("the second click never read the Remove button's own disabled state, so it says nothing")
	case !*second.WasDisabled:
		t.Error("the Remove button was still live while its own removal was in flight")
	}

	if enabled := whileInFlight.enabled(); len(enabled) != 0 {
		t.Errorf("while the write was held, these buttons were still live: %v. The whole section is"+
			" marked busy, not just the control that was pressed, because the reload replaces the"+
			" whole list", enabled)
	}
	if enabled := whileReloading.enabled(); len(enabled) != 0 {
		t.Errorf("between the write being answered and the list coming back, these buttons were live"+
			" again: %v. The screen still shows the row that no longer exists, so the section is not"+
			" done until the reload is", enabled)
	}

	// Back to work once the reload lands: a section that stayed disabled would trade a false error
	// for a dead screen. The removed account is gone, so only the invite button is left to re-enable.
	switch {
	case afterReload.Invite == nil:
		t.Error("the invite button is gone from the section after the reload, not merely disabled")
	case *afterReload.Invite:
		t.Error("the invite button never came back after the reload finished: a section that stays" +
			" disabled trades a false error for a dead screen")
	}
	if len(afterReload.Rows) != 0 {
		t.Errorf("the removed account is still listed after the reload: %+v", afterReload.Rows)
	}

	if whileInFlight.Error || whileInFlight.ErrorToast || afterReload.Error || afterReload.ErrorToast {
		t.Errorf("something reported a failure on the path where nothing failed: held=%+v after=%+v",
			whileInFlight, afterReload)
	}

	watcher.Assert(t)
}
