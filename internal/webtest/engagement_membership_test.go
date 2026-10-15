// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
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
