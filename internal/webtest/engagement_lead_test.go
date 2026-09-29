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
)

// TestEngagementLeadAssignmentOverBrowser is task 11.2's own end-to-end proof for the "responsável"
// half: EngagementInput.lead_user_id can be assigned and reassigned through the interface, never a
// direct API call. A second user (invited through users.html, task 10.2, unmodified) is what gives
// the lead picker something real to choose between -- newLoginTestServer's own seeded admin is the
// only account otherwise.
//
// Task PAINEL moves lead assignment from PeartEngagementPanel's own per-row inline <select> (that
// element is retired, no longer mounted anywhere) to engagement.html's own main edit form
// (PeartEngagementDetail, section "edit"): a new engagement is created from the Painel with no lead
// yet (the create dialog only ever asks for client and title), landing straight on its own detail
// page, where the lead field now lives beside title, status and the rest.
func TestEngagementLeadAssignmentOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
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
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	const secondPersonName = "Segunda Pessoa"
	if err := chromedp.Run(ctx,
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
	if err := chromedp.Run(ctx,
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

	// leadSummaryShows builds a poll predicate for the SUMMARY view specifically, not merely for name
	// appearing anywhere under peart-engagement-detail: the edit form's own <select> renders every
	// candidate's name as an <option> label regardless of which one is actually selected, so a plain
	// textContent.includes(name) is satisfied by the form being open at all, whether or not the save
	// went through. Requiring the select to be gone is what proves _submitEdit actually closed the
	// form (its own success path sets _editing = false) with that name now in the rendered summary.
	leadSummaryShows := func(name string) string {
		return fmt.Sprintf(`({
			done: !document.querySelector('peart-engagement-detail select[name="lead_user_id"]')
				&& document.querySelector("peart-engagement-detail")?.textContent.includes(%q),
			seen: {
				stillOnTheForm: !!document.querySelector('peart-engagement-detail select[name="lead_user_id"]'),
				summary: document.querySelector("peart-engagement-detail")?.textContent?.trim()?.slice(0, 160)
					?? null,
			},
		})`, name)
	}
	// The edit drawer opens straight into the form now (task ENGAGEMENT-EDIT-DRAWER-RESET), so there
	// is no summary "Edit" button to click through first -- the select is already on screen.
	if err := chromedp.Run(ctx,
		OpenEngagementEdit(),
		chromedp.WaitVisible(`peart-engagement-detail select[name="lead_user_id"]`, chromedp.ByQuery),
		selectOptionByText(`peart-engagement-detail select[name="lead_user_id"]`, secondPersonName),
		ClickWhenStill(`peart-engagement-detail form button[type="submit"]`),
		WaitFor("the summary to name "+secondPersonName+" as lead", leadSummaryShows(secondPersonName)),
	); err != nil {
		t.Fatalf("chromedp.Run (assign lead): %v", err)
	}

	// Reassign back to the administrator -- proving the "change it afterwards" half of the
	// acceptance criterion, not only assignment at creation time. A successful submit above set
	// _editing = false (summary), so this reaches the form through the summary's own "Edit" button,
	// same as it always did within one continuous open session -- only a fresh open of the drawer
	// itself skips the summary now, not a save-then-edit-again inside the same one.
	if err := chromedp.Run(ctx,
		ClickWhenStill(`peart-engagement-detail button.peart-button--primary`),
		chromedp.WaitVisible(`peart-engagement-detail select[name="lead_user_id"]`, chromedp.ByQuery),
		selectOptionByText(`peart-engagement-detail select[name="lead_user_id"]`, "Administradora"),
		ClickWhenStill(`peart-engagement-detail form button[type="submit"]`),
		WaitFor("the summary to name Administradora as lead", leadSummaryShows("Administradora")),
	); err != nil {
		t.Fatalf("chromedp.Run (reassign lead): %v", err)
	}

	// Reload from scratch: proves the reassignment actually persisted server-side, not only in the
	// page's own in-memory state. A fresh navigation's own first drawer open lands on the form
	// directly (task ENGAGEMENT-EDIT-DRAWER-RESET), not the summary leadSummaryShows above checks,
	// so this reads the select's own selected option instead -- the more precise check anyway, since
	// (as the comment on leadSummaryShows above already notes) the select's own <option> labels list
	// every candidate regardless of which one is actually selected.
	leadSelectSelectedExpr := `(document.querySelector(` +
		`'peart-engagement-detail select[name="lead_user_id"] option:checked')?.textContent.trim() ?? "")`
	if err := chromedp.Run(ctx,
		chromedp.Navigate(urlAfterCreate),
		OpenEngagementEdit(),
		chromedp.WaitVisible(`peart-engagement-detail select[name="lead_user_id"]`, chromedp.ByQuery),
		WaitFor("the reloaded form to have Administradora selected", `({
			done: `+leadSelectSelectedExpr+` === "Administradora",
			seen: `+leadSelectSelectedExpr+`,
		})`),
	); err != nil {
		t.Fatalf("chromedp.Run (reload): %v", err)
	}
	var selectedLeadAfterReload string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(leadSelectSelectedExpr, &selectedLeadAfterReload),
	); err != nil {
		t.Fatalf("chromedp.Run (read selected lead after reload): %v", err)
	}
	if selectedLeadAfterReload != "Administradora" {
		t.Errorf("selected lead after reload = %q, want %q (must not still be %q)",
			selectedLeadAfterReload, "Administradora", secondPersonName)
	}

	watcher.Assert(t)
}
