// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestMembersSeeTheEngagementAndANonMemberDoesNot is criterion 4 of task
// THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT, and it is in a browser because the defect that started that
// task was not visible anywhere else: the rule was right, the store honoured it, and no screen
// wrote engagement_member at all, so every pentester saw an empty portfolio and the only way to
// find out was to log in as one.
//
// Two members rather than one, because the model admits several pentesters per engagement and a
// test with a single member cannot tell "the member sees it" from "whoever the seed happened to
// assign sees it". The third account is the control: same role, same installation, no membership.
func TestMembersSeeTheEngagementAndANonMemberDoesNot(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seed := context.Background()

	second, err := createDemoUser(seed, app.Store,
		"second@webtest.peart.invalid", "Segunda pentester", domain.UserRolePentester)
	if err != nil {
		t.Fatalf("create the second member: %v", err)
	}
	outsider, err := createDemoUser(seed, app.Store,
		"outsider@webtest.peart.invalid", "Pentester de fora", domain.UserRolePentester)
	if err != nil {
		t.Fatalf("create the non-member: %v", err)
	}

	// The lead travels in the same call, which is the only way to write it now. Making the second
	// member the lead also means the engagement's own lead is someone the seed did not assign, so a
	// lead who could not see what they lead would show up here as the member test failing.
	if _, err := app.Store.SetEngagementMembers(seed, app.Demo.EngagementID,
		[]string{app.Demo.Pentester.UserID, second.UserID}, &second.UserID); err != nil {
		t.Fatalf("SetEngagementMembers: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	detailLink := fmt.Sprintf(
		`document.querySelectorAll('a[href*="/engagement.html?id=%s"]').length`, app.Demo.EngagementID)

	for _, member := range []struct {
		name string
		user DemoUser
	}{
		{"the member the seed assigned", app.Demo.Pentester},
		{"the member assigned by this test, who also leads it", second},
	} {
		t.Run(member.name+" sees it", func(t *testing.T) {
			var links int
			if err := browserrun.Run(ctx,
				LoginAs(app.BaseURL(), member.user),
				chromedp.Navigate(app.BaseURL()+"/"),
				WaitFor("the engagement to be listed for a member",
					fmt.Sprintf(`(() => { const n = %s; return {done: n > 0, seen: {links: n}}; })()`, detailLink)),
				chromedp.Evaluate(detailLink, &links),
			); err != nil {
				t.Fatalf("portfolio as a member: %v", err)
			}
			if links == 0 {
				t.Fatalf("a member's portfolio links to the engagement %d times, want at least once",
					links)
			}

			if err := browserrun.Run(ctx,
				chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
				WaitFor("the engagement dashboard to load for a member",
					`(() => {
						const el = document.querySelector("peart-engagement-dashboard");
						const error = el?.querySelector('peart-list-state[state="error"]');
						const crumbs = el?.querySelector(".peart-crumbs, .peart-hero-cta");
						return {done: !!crumbs && !error, seen: {hasError: !!error, hasHero: !!crumbs}};
					})()`),
			); err != nil {
				t.Fatalf("detail as a member: %v", err)
			}
		})
	}

	t.Run("the non-member does not", func(t *testing.T) {
		var links int
		if err := browserrun.Run(ctx,
			LoginAs(app.BaseURL(), outsider),
			chromedp.Navigate(app.BaseURL()+"/"),
			// Waiting for the portfolio to finish rather than for an absence: a count read before
			// the fetch resolves is zero for every engagement, which would pass this test on an
			// installation where membership granted nothing at all.
			WaitFor("the portfolio to finish loading for the non-member",
				`(() => {
					const el = document.querySelector("peart-portfolio-dashboard");
					const loading = el?.querySelector('peart-list-state[state="loading"]');
					const settled = !!el && !loading && el.querySelectorAll("a, p, table").length > 0;
					return {done: settled, seen: {mounted: !!el, loading: !!loading}};
				})()`),
			chromedp.Evaluate(detailLink, &links),
		); err != nil {
			t.Fatalf("portfolio as the non-member: %v", err)
		}
		if links != 0 {
			t.Errorf("a non-member's portfolio links to the engagement %d time(s), want none:"+
				" membership is what scopes visibility", links)
		}

		if err := browserrun.Run(ctx,
			chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
			WaitFor("the engagement dashboard to refuse the non-member",
				`(() => {
					const el = document.querySelector("peart-engagement-dashboard");
					const error = el?.querySelector('peart-list-state[state="error"]');
					return {done: !!error, seen: {mounted: !!el, html: (el?.textContent ?? "").slice(0, 120)}};
				})()`),
		); err != nil {
			t.Fatalf("detail as the non-member: %v", err)
		}
	})

	watcher.Assert(t)
}

// TestAdminAssignsMembersAndLeadInOneRequest exercises the screen contract 6 of task
// THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT adds, which is the half no HTTP test can stand in for: before
// it, GET/PUT .../members existed and nothing in the interface ever called the PUT, so the product
// had no way to put anybody on an engagement at all.
//
// It also pins the one piece of wiring that is easy to get wrong and invisible in a unit test: the
// lead radio of somebody who is not checked is disabled, so the form cannot even offer the pairing
// the server refuses.
func TestAdminAssignsMembersAndLeadInOneRequest(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seed := context.Background()

	newcomer, err := createDemoUser(seed, app.Store,
		"newcomer@webtest.peart.invalid", "Pentester recém-chegada", domain.UserRolePentester)
	if err != nil {
		t.Fatalf("create the pentester to assign: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	row := fmt.Sprintf(`dialog[data-section="members"][open] tr[data-user-id="%s"]`, newcomer.UserID)
	checkbox := row + ` input[type="checkbox"]`
	leadRadio := row + ` input[type="radio"]`

	var radioDisabledBeforeChecking bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementMembers(),
		chromedp.WaitVisible(checkbox, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).disabled`, leadRadio),
			&radioDisabledBeforeChecking),
	); err != nil {
		t.Fatalf("open the members drawer: %v", err)
	}
	if !radioDisabledBeforeChecking {
		t.Error("the lead radio of an unchecked person is enabled: the form offers a pairing the" +
			" server refuses, which turns a rule into an error message")
	}

	// Closing the drawer after the save is what a person does, and it is also the only wait here
	// that cannot pass early: the checkbox and the radio are already in their final state the
	// instant they are clicked, so waiting on them would prove the clicks landed and nothing about
	// the request. The team card behind the drawer is rendered from what the server returned.
	if err := browserrun.Run(ctx,
		ClickWhenStill(checkbox),
		ClickWhenStill(leadRadio),
		ClickWhenStill(`dialog[data-section="members"][open] button[data-action="save-members"]`),
		// The toast first, and before the drawer closes: it is the only thing that tells the person
		// the save happened, since the table comes back showing exactly what they ticked. Through
		// WaitFor rather than WaitVisible so a red names the missing toast and hands back what was
		// on screen instead of spending the whole test budget on a bare deadline.
		WaitFor("the saved toast to appear", `(() => {
			const toasts = [...document.querySelectorAll(".peart-toast")]
				.map((el) => ({cls: el.className, text: el.textContent.trim()}));
			return {done: toasts.some((t) => t.cls.includes("peart-toast--success")), seen: {toasts}};
		})()`),
		ClickWhenStill(`dialog[data-section="members"][open] .peart-drawer-close`),
		WaitFor("the team card to show the newly assigned member",
			`(() => {
				const rows = [...document.querySelectorAll(".peart-card-row-title")].map((r) => r.textContent.trim());
				return {done: rows.includes("Pentester recém-chegada"), seen: {rows}};
			})()`),
	); err != nil {
		t.Fatalf("assign the member and the lead: %v", err)
	}

	// The browser is not the witness here: the two columns are, read back from the store the same
	// way criterion 1 reads them, because a screen that looked right over a request that wrote
	// nothing is exactly the failure this whole task is about.
	members, err := app.Store.ListEngagementMembers(seed, app.Demo.EngagementID)
	if err != nil {
		t.Fatalf("ListEngagementMembers: %v", err)
	}
	assigned := false
	for _, m := range members {
		if m.UserID == newcomer.UserID {
			assigned = true
		}
	}
	if !assigned {
		t.Errorf("engagement_member = %+v, want it to include %s after the save", members, newcomer.UserID)
	}
	engagement, err := app.Store.GetEngagement(seed, app.Demo.EngagementID)
	if err != nil {
		t.Fatalf("GetEngagement: %v", err)
	}
	if engagement.LeadUserID == nil || *engagement.LeadUserID != newcomer.UserID {
		t.Errorf("lead_user_id = %v, want %s: the lead is written by the same request as the list",
			engagement.LeadUserID, newcomer.UserID)
	}

	watcher.Assert(t)
}

// teamCardMarks counts the deactivation marks on the team card: across every row, and on the row
// of one named member. Both numbers, because "the mark is on the right row" and "the mark is only
// there" are different claims and a test that read one would pass on a screen that marks
// everybody. The row is addressed by data-user-id rather than by position or by closest(),
// because this task is about a specific person and positions move with assignment order.
func teamCardMarks(userID string) (allRows, oneRow string) {
	const mark = " .peart-status-dot--inactive"
	allRows = `document.querySelectorAll(".peart-card-row[data-user-id]` + mark + `").length`
	oneRow = fmt.Sprintf(`document.querySelectorAll(".peart-card-row[data-user-id=\"%s\"]%s").length`,
		userID, mark)
	return allRows, oneRow
}

// selectorRowState reads one row of the member selector as {marks, disabled}, in a single
// evaluation so both come from the same row of the same render.
func selectorRowState(userID string) string {
	return fmt.Sprintf(`(() => {
		const row = document.querySelector('dialog[data-section="members"][open] tr[data-user-id="%s"]');
		const box = document.querySelector('dialog[data-section="members"][open]'+
			' tr[data-user-id="%s"] input[type="checkbox"]');
		return {present: !!row, marks: row ? row.querySelectorAll(".peart-status-dot--inactive").length : -1,
			disabled: box ? box.disabled : null};
	})()`, userID, userID)
}

// selectorRow is what the Go side of selectorRowState decodes into.
type selectorRow struct {
	Present  bool  `json:"present"`
	Marks    int   `json:"marks"`
	Disabled *bool `json:"disabled"`
}

// TestTheEngagementScreenMarksTheDeactivatedMemberAndNotTheInvitedOne is criteria 3 and 4 of task
// THE-ROSTER-SAYS-WHO-CANNOT-WORK-ANY-MORE (adendo), in one screen because they are one
// distinction read twice.
//
// The first version of this task labelled on is_active, and the invited member below is why that
// was wrong: CreateInternalAccount leaves an account inactive until it enrolls, so a new hire
// would have been marked "deactivated" and, with the selector gated on the same bit, could not
// have been put on an engagement at all. Only the member whose access an administrator withdrew
// carries deactivated_at, and only that member is marked and refused.
func TestTheEngagementScreenMarksTheDeactivatedMemberAndNotTheInvitedOne(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seed := context.Background()

	gone, err := createDemoUser(seed, app.Store,
		"gone@webtest.peart.invalid", "Pentester desativada", domain.UserRolePentester)
	if err != nil {
		t.Fatalf("create the account to deactivate: %v", err)
	}
	invited, err := createDemoUser(seed, app.Store,
		"invited@webtest.peart.invalid", "Pentester convidada", domain.UserRolePentester)
	if err != nil {
		t.Fatalf("create the invited account: %v", err)
	}

	if _, err := app.Store.SetEngagementMembers(seed, app.Demo.EngagementID,
		[]string{gone.UserID, invited.UserID}, nil); err != nil {
		t.Fatalf("SetEngagementMembers: %v", err)
	}
	// Through DeactivateAccount, not an UPDATE: what this test is about is what that command
	// leaves behind, and a hand-written UPDATE would prove nothing about the command. Nothing
	// activates anybody here either -- with the predicate on deactivated_at, the harness accounts
	// being born un-enrolled is the invited case rather than something to work around.
	if err := app.Store.DeactivateAccount(seed, store.CLIActor(), gone.UserID); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	allMarks, goneMarks := teamCardMarks(gone.UserID)
	_, invitedMarks := teamCardMarks(invited.UserID)

	var total, onGone, onInvited int
	var cardText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		// Waiting for both rows, not for the mark: waiting for the mark would let a card that
		// never renders the other member pass, and a count read before the members request lands
		// is zero for everybody.
		WaitFor("the team card to list both members", `(() => {
			const rows = [...document.querySelectorAll(".peart-card-row[data-user-id]")].map((r) => ({
				id: r.getAttribute("data-user-id"),
				text: r.textContent.replace(/\s+/g, " ").trim(),
			}));
			return {done: rows.length === 2, seen: {rows}};
		})()`),
		chromedp.Evaluate(allMarks, &total),
		chromedp.Evaluate(goneMarks, &onGone),
		chromedp.Evaluate(invitedMarks, &onInvited),
		chromedp.Evaluate(`[...document.querySelectorAll(".peart-card-row[data-user-id]")]`+
			`.map((r) => r.textContent.replace(/\s+/g, " ").trim()).join(" | ")`, &cardText),
	); err != nil {
		t.Fatalf("read the team card: %v", err)
	}

	if onGone != 1 {
		t.Errorf("the deactivated member's row carries %d mark(s), want 1.\nteam card = %q",
			onGone, cardText)
	}
	if onInvited != 0 {
		t.Errorf("the member who was invited and has not enrolled carries %d mark(s), want none:"+
			" nobody withdrew her access, she has not logged in yet.\nteam card = %q",
			onInvited, cardText)
	}
	if total != 1 {
		t.Errorf("%d row(s) carry the mark across the card, want exactly 1.\nteam card = %q",
			total, cardText)
	}
	if !strings.Contains(cardText, "Deactivated") {
		t.Errorf("the mark carries no words: a dot nobody can read is not a label.\nteam card = %q",
			cardText)
	}

	// Criterion 4, the same distinction where an admin acts on it. The selector reads the account
	// roster rather than the member rows, so it is a second code path and regresses on its own.
	// Present and disabled are asserted separately on purpose: hiding a row and disabling its
	// checkbox are indistinguishable to an assertion that only counts options.
	var goneRow, invitedRow selectorRow
	if err := browserrun.Run(ctx,
		OpenEngagementMembers(),
		WaitFor("the member selector to list both accounts", fmt.Sprintf(`(() => {
			const rows = [...document.querySelectorAll('dialog[data-section="members"][open]'+
				" tr[data-user-id]")].map((r) => r.getAttribute("data-user-id"));
			return {done: rows.includes(%q) && rows.includes(%q), seen: {rows}};
		})()`, gone.UserID, invited.UserID)),
		chromedp.Evaluate(selectorRowState(gone.UserID), &goneRow),
		chromedp.Evaluate(selectorRowState(invited.UserID), &invitedRow),
	); err != nil {
		t.Fatalf("read the member selector: %v", err)
	}

	if !goneRow.Present {
		t.Error("the deactivated account is missing from the selector: it is withheld, not refused," +
			" and a name that vanishes asks where the person went instead of saying")
	}
	if goneRow.Marks != 1 {
		t.Errorf("the deactivated account's selector row carries %d mark(s), want 1", goneRow.Marks)
	}
	if goneRow.Disabled == nil || !*goneRow.Disabled {
		t.Errorf("the deactivated account's checkbox is disabled = %v, want true: the form should"+
			" not offer work to somebody whose access was withdrawn", goneRow.Disabled)
	}
	if !invitedRow.Present {
		t.Error("the invited account is missing from the selector")
	}
	if invitedRow.Marks != 0 {
		t.Errorf("the invited account's selector row carries %d mark(s), want none", invitedRow.Marks)
	}
	if invitedRow.Disabled == nil || *invitedRow.Disabled {
		t.Errorf("the invited account's checkbox is disabled = %v, want false: assigning a new hire"+
			" before their first login is the ordinary way a team is set up", invitedRow.Disabled)
	}

	watcher.Assert(t)
}

// TestTheTeamCardMarksADeactivatedLeadThroughTheMemberList is criterion 5 of the original ticket,
// unchanged by the addendum except in its predicate. The lead needs no field and no read of its
// own: store.SetEngagementMembers refuses a lead who is not one of the members
// (ErrLeadNotMember), so the lead is always in this list and is marked by the same pass that marks
// everyone else. This test is what keeps that reasoning honest -- if the lead ever stops being a
// member, or the card ever renders the lead from somewhere else, it goes red.
func TestTheTeamCardMarksADeactivatedLeadThroughTheMemberList(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seed := context.Background()

	lead, err := createDemoUser(seed, app.Store,
		"lead@webtest.peart.invalid", "Responsável desativada", domain.UserRolePentester)
	if err != nil {
		t.Fatalf("create the account that will lead: %v", err)
	}

	if _, err := app.Store.SetEngagementMembers(seed, app.Demo.EngagementID,
		[]string{app.Demo.Pentester.UserID, lead.UserID}, &lead.UserID); err != nil {
		t.Fatalf("SetEngagementMembers: %v", err)
	}
	if err := app.Store.DeactivateAccount(seed, store.CLIActor(), lead.UserID); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}

	engagement, err := app.Store.GetEngagement(seed, app.Demo.EngagementID)
	if err != nil {
		t.Fatalf("GetEngagement: %v", err)
	}
	if engagement.LeadUserID == nil || *engagement.LeadUserID != lead.UserID {
		t.Fatalf("lead_user_id = %v, want %s still: deactivating an account does not clear the lead",
			engagement.LeadUserID, lead.UserID)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	_, leadMarks := teamCardMarks(lead.UserID)
	// The other member is read too, and the reason is a measured one: with only the lead asserted,
	// this test stayed green against a response that had lost the field altogether, because an
	// absent value marked every row including the lead's.
	_, otherMarks := teamCardMarks(app.Demo.Pentester.UserID)

	var onLead, onOther int
	var cardText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		WaitFor("the team card to list both members", `(() => {
			const rows = [...document.querySelectorAll(".peart-card-row[data-user-id]")].map((r) => ({
				id: r.getAttribute("data-user-id"),
				text: r.textContent.replace(/\s+/g, " ").trim(),
			}));
			return {done: rows.length === 2, seen: {rows}};
		})()`),
		chromedp.Evaluate(leadMarks, &onLead),
		chromedp.Evaluate(otherMarks, &onOther),
		chromedp.Evaluate(`[...document.querySelectorAll(".peart-card-row[data-user-id]")]`+
			`.map((r) => r.textContent.replace(/\s+/g, " ").trim()).join(" | ")`, &cardText),
	); err != nil {
		t.Fatalf("read the team card: %v", err)
	}

	if onOther != 0 {
		t.Errorf("the member who is not the lead carries %d mark(s), want none.\nteam card = %q",
			onOther, cardText)
	}
	if onLead != 1 {
		t.Errorf("the deactivated lead's row carries %d mark(s), want 1: an engagement led by"+
			" somebody who cannot open it is the state this exists to show.\nteam card = %q",
			onLead, cardText)
	}

	watcher.Assert(t)
}
