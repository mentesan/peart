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

// longPortalEmail is long enough to overflow the drawer and, more to the point, has no break
// opportunity in it: an email address is one word to the browser, so it leaves its box rather than
// wrapping unless something says otherwise. Reported with a screenshot of the real thing.
const longPortalEmail = "responsavelpelasegurancadainformacaocorporativadocliente@exemplo.com.br"

// portalRowBoxes is what the browser measured, not what the stylesheet says. Asserting that a class
// is applied would prove the edit and not the fix: the defect is two elements occupying one place,
// and only rectangles answer that.
type portalRowBoxes struct {
	Found     bool    `json:"found"`
	Seen      string  `json:"seen"`
	DrawerW   float64 `json:"drawerW"`
	IdLeft    float64 `json:"idLeft"`
	IdRight   float64 `json:"idRight"`
	IdTop     float64 `json:"idTop"`
	IdBot     float64 `json:"idBot"`
	ActLeft   float64 `json:"actLeft"`
	ActRight  float64 `json:"actRight"`
	ActTop    float64 `json:"actTop"`
	ActBot    float64 `json:"actBot"`
	BoxWidth  float64 `json:"boxWidth"`
	IdentW    float64 `json:"identW"`
	IdScroll  float64 `json:"identScroll"`
	IdClient  float64 `json:"identClient"`
	StateText string  `json:"stateText"`
	StateLine float64 `json:"stateLine"`
}

// measurePortalAccountRow reads the row's geometry out of the open drawer. Every number comes from
// getBoundingClientRect, so it reflects layout as painted at whatever width the drawer really has.
const measurePortalAccountRowJS = `(() => {
	const drawer = document.querySelector(".peart-drawer[open]");
	const row = drawer && drawer.querySelector(".peart-portal-account-row");
	// Located by structure, never by the classes this task introduced. Naming the new class would
	// make the measurement unable to see the old layout at all, so the mutation would fail with
	// "not found" instead of with a geometry -- red for the wrong reason, which proves nothing.
	const text = row && row.firstElementChild;
	const ident = text && text.querySelector("span");
	const actions = row && row.querySelector(".peart-user-row-actions");
	const state = text && text.querySelector(".peart-field-help");
	if (!drawer || !row || !ident || !actions || !state) {
		return {found: false, seen: JSON.stringify({
			drawer: !!drawer, row: !!row, ident: !!ident, actions: !!actions, state: !!state,
			rowHTML: row ? row.outerHTML.slice(0, 300) : null,
		})};
	}
	const d = drawer.getBoundingClientRect();
	const t = text.getBoundingClientRect();
	const a = actions.getBoundingClientRect();
	const i = ident.getBoundingClientRect();
	const s = state.getBoundingClientRect();
	const lineHeight = parseFloat(getComputedStyle(state).lineHeight) || 16;
	return {
		found: true, seen: "",
		drawerW: d.width,
		idLeft: i.left, idRight: i.right, idTop: i.top, idBot: i.bottom,
		actLeft: a.left, actRight: a.right, actTop: a.top, actBot: a.bottom,
		boxWidth: t.width,
		identW: i.width, identScroll: ident.scrollWidth, identClient: ident.clientWidth,
		stateText: state.textContent.replace(/\s+/g, " ").trim(),
		stateLine: Math.round(s.height / lineHeight),
	};
})()`

// TestPortalAccountRowDoesNotOverlapItselfOverBrowser is task
// THE-ACCOUNT-ROW-READS-AT-THE-DRAWER-WIDTH's own proof, and it is geometric because the defect is:
// the buttons covered the email and the state came out one word per line, reported with a
// screenshot. Both symptoms are one cause -- the listed account borrowed the invite row's
// two-column grid, so each read got half of an already narrow drawer.
//
// It measures inside the drawer at its real width rather than at the window's. A test that opened
// the page wide would pass with the defect intact, because at a wide enough width two columns fit;
// the drawer is 25rem whatever the window does, and 25rem is where this breaks.
func TestPortalAccountRowDoesNotOverlapItselfOverBrowser(t *testing.T) {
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

	var got portalRowBoxes
	if err := browserrun.Run(ctx,
		ClickWhenStill(`a[href="/clients.html"]`),
		chromedp.WaitVisible(`peart-client-list table tbody tr`, chromedp.ByQuery),
		ClickRowButton("peart-client-list table tbody tr", "Acme", "Edit"),
		WaitFor("the portal access section's invite fields in the client drawer", `(() => {
			const drawer = document.querySelector(".peart-drawer[open]");
			return {
				done: !!drawer && !!drawer.querySelector('input[placeholder="Name"]'),
				seen: drawer
					? Array.from(drawer.querySelectorAll("input")).map((i) => i.type + ":" + i.placeholder)
					: null,
			};
		})()`),
		setInputValue(`.peart-drawer[open] input[type="email"]`, longPortalEmail),
		SetPortalInviteName("Responsavel pela Seguranca"),
		ClickFoundSeeing("the Invite button in the client's portal access section",
			ButtonTextExpr(`.peart-drawer[open] button`, "Invite"),
			RowTextsExpr(`.peart-drawer[open] button`)),
		WaitFor("the invited account's own row in the portal access section", `(() => {
			const drawer = document.querySelector(".peart-drawer[open]");
			const row = drawer && drawer.querySelector(".peart-portal-account-row");
			return {
				done: !!row,
				seen: drawer ? drawer.textContent.replace(/\s+/g, " ").trim().slice(0, 300) : null,
			};
		})()`),
		chromedp.Evaluate(measurePortalAccountRowJS, &got),
	); err != nil {
		t.Fatalf("chromedp.Run (invite an account with a long address and measure its row): %v", err)
	}
	if !got.Found {
		t.Fatalf("the row's parts are not all there, so nothing was measured: %s", got.Seen)
	}

	// The drawer, not the window. If this ever reports something near the viewport width, the test
	// stopped measuring what it claims to and would pass with the defect back.
	if got.DrawerW > 700 {
		t.Fatalf("the drawer measured %.0fpx wide, which is not the width it is used at; this test"+
			" would pass with the two-column layout intact", got.DrawerW)
	}

	// Criterion 1: the identity and the buttons must not share a place. The identity's own rectangle
	// is what is compared, not its container's: a container that clips nothing still measures its
	// laid-out width, so an address overflowing it paints over the buttons while the box next to
	// them stays politely narrow. It was the text under the buttons that was reported.
	overlapX := got.IdRight > got.ActLeft && got.ActRight > got.IdLeft
	overlapY := got.IdBot > got.ActTop && got.ActBot > got.IdTop
	if overlapX && overlapY {
		t.Errorf("the account's identity and its buttons occupy the same place in a %.0fpx drawer:"+
			" identity x=[%.0f,%.0f] y=[%.0f,%.0f], buttons x=[%.0f,%.0f] y=[%.0f,%.0f]."+
			" This is what the report showed: the buttons sitting on top of the email address",
			got.DrawerW, got.IdLeft, got.IdRight, got.IdTop, got.IdBot,
			got.ActLeft, got.ActRight, got.ActTop, got.ActBot)
	}

	// Criterion 2: the address must stay inside its box. Content width against box width, never the
	// element's own rectangle: the identity is a flex item in a column, so it is blockified and its
	// border box is the container's width whatever the text inside does. Measuring the rectangle
	// here would compare a number with itself and pass with the address hanging out the side.
	if got.IdScroll > got.IdClient+1 {
		t.Errorf("the identity's content is %.0fpx wide in a %.0fpx box, so the address is hanging out"+
			" of it: an email long enough has no break opportunity Chrome will take on its own, and"+
			" the overflowing text is what lands on top of whatever sits beside it",
			got.IdScroll, got.IdClient)
	}
	watcher.Assert(t)
}

// TestPortalAccountStateReadsAsOneLineOverBrowser is the other half of the same screenshot, and it
// is a separate test because it fails for a different reason and should say so: the state came out
// as "segundo / fator - / Nunca / usada", one word per line, because it had half a narrow drawer to
// live in. Contract 4 says all three facts stay, so this asserts they are all present as well as
// readable -- a state that fits by losing a fact would satisfy a line count alone.
func TestPortalAccountStateReadsAsOneLineOverBrowser(t *testing.T) {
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

	var got portalRowBoxes
	if err := browserrun.Run(ctx,
		ClickWhenStill(`a[href="/clients.html"]`),
		chromedp.WaitVisible(`peart-client-list table tbody tr`, chromedp.ByQuery),
		ClickRowButton("peart-client-list table tbody tr", "Acme", "Edit"),
		WaitFor("the portal access section's invite fields in the client drawer", `(() => {
			const drawer = document.querySelector(".peart-drawer[open]");
			return {
				done: !!drawer && !!drawer.querySelector('input[placeholder="Name"]'),
				seen: drawer
					? Array.from(drawer.querySelectorAll("input")).map((i) => i.type + ":" + i.placeholder)
					: null,
			};
		})()`),
		setInputValue(`.peart-drawer[open] input[type="email"]`, "ana@acme.example"),
		SetPortalInviteName("Ana Alves"),
		ClickFoundSeeing("the Invite button in the client's portal access section",
			ButtonTextExpr(`.peart-drawer[open] button`, "Invite"),
			RowTextsExpr(`.peart-drawer[open] button`)),
		WaitFor("the invited account's own row in the portal access section", `(() => {
			const drawer = document.querySelector(".peart-drawer[open]");
			const row = drawer && drawer.querySelector(".peart-portal-account-row");
			return {
				done: !!row,
				seen: drawer ? drawer.textContent.replace(/\s+/g, " ").trim().slice(0, 300) : null,
			};
		})()`),
		chromedp.Evaluate(measurePortalAccountRowJS, &got),
	); err != nil {
		t.Fatalf("chromedp.Run (invite an account and measure its state line): %v", err)
	}
	if !got.Found {
		t.Fatalf("the row's parts are not all there, so nothing was measured: %s", got.Seen)
	}

	// Three facts on at most two lines. Not one line: the state carries a timestamp in the general
	// case and wrapping once is reading, not breakage. Four or more is the reported symptom.
	if got.StateLine > 2 {
		t.Errorf("the account state takes %.0f lines for %q, which is the one-word-per-line wrapping"+
			" that was reported; it has too little width to read at", got.StateLine, got.StateText)
	}

	// Contract 4: nothing disappeared to make it fit.
	//
	// The status is the one the screen gives the account this test builds, which is invited and
	// never redeemed: client-list.js's _portalRowState files that as "awaiting", and
	// _portalStatusLabel renders it from clientList.portalAwaitingEnrolment, "Awaiting enrolment"
	// in locales/en.json. It read "Revoked" until task THE-BROWSER-JOB-CAN-ACTUALLY-FINISH, because
	// this test was written when the row decided everything from one boolean and an invited account
	// therefore read as revoked; THE-PORTAL-ROW-TELLS-THE-THREE-APART split the two apart and left
	// the assertion here behind. What hid it is worth more than the line: a label change needs a
	// census of whoever asserts it, and the CI was skipping the browser suite at the time, so there
	// was nothing to notice.
	for _, want := range []string{"Awaiting enrolment", "second factor", "Never used"} {
		if !strings.Contains(strings.ToLower(got.StateText), strings.ToLower(want)) {
			t.Errorf("the state line %q no longer carries %q: this task is about reading the three"+
				" facts, not about keeping fewer of them", got.StateText, want)
		}
	}
	watcher.Assert(t)
}
