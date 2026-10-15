// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestEngagementLeadAssignmentOverBrowser is task 11.2's own end-to-end proof for the "responsável"
// half: EngagementInput.lead_user_id can be assigned and reassigned through the interface, never a
// direct API call. A second user (invited through users.html, task 10.2, unmodified) is what gives
// the lead picker something real to choose between -- newLoginTestServer's own seeded admin is the
// only account otherwise.
//
// Task PAINEL moved lead assignment from PeartEngagementPanel's own per-row inline <select> (that
// element is retired) to engagement.html's own main edit form, and task
// THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT moved it once more, to the members section, where the lead is
// chosen among the people who are on the engagement. The gesture this test drove -- picking a lead
// from every internal account, in the edit form -- is the one that produced engagements whose own
// lead was not a member and therefore could not see them, so it is gone and this follows it rather
// than being retired: assigning, reassigning and persistence across a reload are properties of the
// product, not of the form that happened to carry them.
//
// It stays distinct from TestAdminAssignsMembersAndLeadInOneRequest, which drives the same screen
// on the seeded demo installation: this one invites a second person through the real users.html
// flow, creates the engagement from the portfolio, and reassigns, so what it covers is the whole
// path a person walks the first time, not the one form.
func TestEngagementLeadAssignmentOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	const secondPersonName = "Segunda Pessoa"
	if err := browserrun.Run(ctx,
		DesktopViewport(),
		ClickWhenStill(`a[href="/users.html"]`),
		// Task REDESIGN-USERS: the invite form lives in a side drawer now, so it has to be opened
		// before anything can be typed into it.
		chromedp.WaitVisible(`peart-user-list .peart-list-toolbar button`, chromedp.ByQuery),
		ClickWhenStill(`peart-user-list .peart-list-toolbar button`),
		chromedp.WaitVisible(`.peart-drawer[open] input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, "segunda@example.com"),
		setInputValue(`input[name="display_name"]`, secondPersonName),
		ClickWhenStill(`peart-user-list button[type="submit"]`),
		chromedp.WaitVisible(".peart-pending-link", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (invite second user): %v", err)
	}

	const engagementTitle = "Engajamento com responsável"
	var urlAfterCreate string
	if err := browserrun.Run(ctx,
		ClickWhenStill(`a[href="/"]`),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		ClickWhenStill(`.peart-portfolio-actions button`),
		chromedp.WaitVisible(`#portfolio-create-client`, chromedp.ByQuery),
		selectOptionByText(`#portfolio-create-client`, "Acme"),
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

	// Who the radio names, read from the members drawer: the one place the lead is chosen now. The
	// checkbox has to be ticked first, and the radio of an unchecked person is disabled, which is
	// the form refusing to offer the pairing the server refuses.
	leadRadioChecked := `(document.querySelector('dialog[data-section="members"][open]` +
		` input[type="radio"]:checked')?.closest("tr")?.querySelector("td:nth-child(2)")` +
		`?.textContent.trim() ?? "")`
	assignLead := func(name string) chromedp.Tasks {
		return chromedp.Tasks{
			OpenEngagementMembers(),
			chromedp.WaitVisible(`dialog[data-section="members"][open] .peart-member-table`, chromedp.ByQuery),
			checkMemberRow(name),
			chooseLeadRow(name),
			ClickWhenStill(`dialog[data-section="members"][open] button[data-action="save-members"]`),
			ClickWhenStill(`dialog[data-section="members"][open] .peart-drawer-close`),
			WaitFor("the team card to name "+name, fmt.Sprintf(`(() => {
				const rows = [...document.querySelectorAll(".peart-card-row-title")].map((r) => r.textContent.trim());
				return {done: rows.includes(%q), seen: {rows}};
			})()`, name)),
		}
	}

	if err := browserrun.Run(ctx, assignLead(secondPersonName)); err != nil {
		t.Fatalf("chromedp.Run (assign lead): %v", err)
	}

	// Reassigning is the "change it afterwards" half of the acceptance criterion, and through this
	// screen it is also the gesture the invariant is about: the administrator becomes a member in
	// the same request that makes them the lead.
	if err := browserrun.Run(ctx, assignLead("Administradora")); err != nil {
		t.Fatalf("chromedp.Run (reassign lead): %v", err)
	}

	// Reload from scratch: proves the reassignment persisted server-side and not only in the page's
	// own memory.
	var leadAfterReload string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(urlAfterCreate),
		OpenEngagementMembers(),
		chromedp.WaitVisible(`dialog[data-section="members"][open] .peart-member-table`, chromedp.ByQuery),
		WaitFor("the reloaded members drawer to name Administradora as lead", `({
			done: `+leadRadioChecked+`.includes("Administradora"),
			seen: `+leadRadioChecked+`,
		})`),
		chromedp.Evaluate(leadRadioChecked, &leadAfterReload),
	); err != nil {
		t.Fatalf("chromedp.Run (reload): %v", err)
	}
	if !strings.Contains(leadAfterReload, "Administradora") {
		t.Errorf("lead after reload = %q, want Administradora (must not still be %q)",
			leadAfterReload, secondPersonName)
	}

	watcher.Assert(t)
}

// checkMemberRow ticks the membership checkbox of the row whose name cell reads name, and waits
// until that box reports itself checked. By name because that is what this test knows: it invited
// the person through users.html and never saw an id. Verified rather than fired and forgotten,
// because the table re-renders on every selection change and a click that landed on a row the next
// render replaced would be silently lost -- which is how this showed up once, as a save that wrote
// an empty list.
func checkMemberRow(name string) chromedp.Action {
	return memberRowAction("check "+name+" as a member", name, "checkbox")
}

// chooseLeadRow selects the lead radio of the row whose name cell reads name, after its checkbox is
// ticked: an unchecked row's radio is disabled and clicking it does nothing at all.
func chooseLeadRow(name string) chromedp.Action {
	return memberRowAction("name "+name+" as the lead", name, "radio")
}

// memberRowAction clicks one input of one row and waits for it to report checked, asking again
// while it does not: one expression, so the click and the confirmation always read the same row.
func memberRowAction(what, name, kind string) chromedp.Action {
	return WaitFor(what, fmt.Sprintf(`(() => {
		const row = [...document.querySelectorAll('dialog[data-section="members"][open] tbody tr')]
			.find((tr) => tr.children[1]?.textContent.trim() === %q);
		const input = row?.querySelector('input[type=%q]');
		if (!input || input.disabled) {
			return {done: false, seen: {found: !!row, disabled: input?.disabled ?? null}};
		}
		if (!input.checked) { input.click(); }
		return {done: input.checked, seen: {checked: input.checked}};
	})()`, name, kind))
}
