package webtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// selectedLeadExpr is the JS expression, shared by every step of TestEngagementLeadAssignmentOverBrowser
// that needs to know which option PeartEngagementPanel's own inline lead <select> currently has
// selected for the row whose title is engagementTitle -- a Lit .value property binding, never
// reflected as a "selected" HTML attribute, so this is the only reliable way to read it: the
// rendered markup lists every option's text regardless of which one is actually selected.
func selectedLeadExpr(engagementTitle string) string {
	return fmt.Sprintf(`(() => {
		const rows = document.querySelectorAll("peart-engagement-panel table tbody tr");
		for (const row of rows) {
			if (row.textContent.includes(%q)) {
				const sel = row.querySelector("select");
				return sel ? (sel.selectedOptions[0]?.textContent ?? "") : "";
			}
		}
		return "";
	})()`, engagementTitle)
}

// TestEngagementLeadAssignmentOverBrowser is task 11.2's own end-to-end proof for the "responsável"
// half: EngagementInput.lead_user_id can be set on creation and reassigned afterwards, both through
// the panel PeartEngagementPanel already renders, never a direct API call. A second user (invited
// through users.html, task 10.2, unmodified) is what gives the lead picker something real to choose
// between -- newLoginTestServer's own seeded admin is the only account otherwise.
func TestEngagementLeadAssignmentOverBrowser(t *testing.T) {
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
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	const secondPersonName = "Segunda Pessoa"
	if err := chromedp.Run(ctx,
		chromedp.Click(".app-nav-toggle", chromedp.ByQuery),
		chromedp.Click(`a[href="/users.html"]`, chromedp.ByQuery),
		// Task REDESIGN-USERS: the invite form lives in a side drawer now, so it has to be opened
		// before anything can be typed into it.
		chromedp.WaitVisible(`peart-user-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.Click(`peart-user-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-drawer[open] input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, "segunda@example.com"),
		setInputValue(`input[name="display_name"]`, secondPersonName),
		chromedp.Click(`peart-user-list button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-pending-link", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (invite second user): %v", err)
	}

	const engagementTitle = "Engajamento com responsável"
	var selectedLead string
	if err := chromedp.Run(ctx,
		chromedp.Click(".app-nav-toggle", chromedp.ByQuery),
		chromedp.Click(`a[href="/"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`select[name="lead_user_id"]`, chromedp.ByQuery),
		selectOptionByText(`select[name="client_id"]`, "Acme"),
		setInputValue(`input[name="title"]`, engagementTitle),
		selectOptionByText(`select[name="lead_user_id"]`, secondPersonName),
		chromedp.Click(`peart-engagement-panel form button[type="submit"]`, chromedp.ByQuery),
		// The seeded engagement's own row is already on screen before this click; waiting on the
		// second row is what actually waits for the create-then-reload round trip to finish.
		chromedp.WaitVisible("peart-engagement-panel table tbody tr:nth-child(2)", chromedp.ByQuery),
		chromedp.Evaluate(selectedLeadExpr(engagementTitle), &selectedLead),
	); err != nil {
		t.Fatalf("chromedp.Run (create engagement with lead): %v", err)
	}
	if selectedLead != secondPersonName {
		t.Fatalf("selected lead after creation = %q, want %q", selectedLead, secondPersonName)
	}

	// Reassign the newly created engagement's own lead, through the inline <select> on its table
	// row, back to the administrator -- proving the "change it afterwards" half of the acceptance
	// criterion, not only assignment at creation time. Polling the server directly through fetch(),
	// not selectedLeadExpr: that reads the very DOM property this step's own JS just set by hand
	// ahead of dispatching "change", so polling it right back would only ever observe the manual
	// mutation this test made, never whether _changeLead's PATCH request actually completed.
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const rows = document.querySelectorAll("peart-engagement-panel table tbody tr");
			for (const row of rows) {
				if (row.textContent.includes(%q)) {
					const sel = row.querySelector("select");
					const opt = Array.from(sel.options).find((o) => o.textContent.trim() === "Administradora");
					sel.value = opt.value;
					sel.dispatchEvent(new Event("change", { bubbles: true }));
					return;
				}
			}
			throw new Error("engagement row not found");
		})()`, engagementTitle), nil),
		chromedp.Poll(fmt.Sprintf(`(async () => {
			const session = await fetch("/api/v1/auth/session", { credentials: "same-origin" }).then((r) => r.json());
			const page = await fetch("/api/v1/engagements?limit=50", { credentials: "same-origin" }).then((r) => r.json());
			const eng = page.items.find((e) => e.title === %q);
			return !!eng && eng.lead_user_id === session.user_id;
		})()`, engagementTitle), nil, chromedp.WithPollingTimeout(5*time.Second)),
	); err != nil {
		t.Fatalf("chromedp.Run (reassign lead): %v", err)
	}

	// Reload from scratch: proves the reassignment actually persisted server-side, not only in the
	// page's own in-memory state.
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible("peart-engagement-panel table", chromedp.ByQuery),
		chromedp.Evaluate(selectedLeadExpr(engagementTitle), &selectedLead),
	); err != nil {
		t.Fatalf("chromedp.Run (reload): %v", err)
	}
	if selectedLead != "Administradora" {
		t.Errorf("selected lead after reload = %q, want %q", selectedLead, "Administradora")
	}

	watcher.Assert(t)
}
