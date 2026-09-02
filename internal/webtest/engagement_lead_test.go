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
		DesktopViewport(),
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
	var urlAfterCreate string
	if err := chromedp.Run(ctx,
		chromedp.Click(`a[href="/"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		chromedp.Click(`.peart-portfolio-actions button`, chromedp.ByQuery),
		chromedp.WaitVisible(`#portfolio-create-client`, chromedp.ByQuery),
		selectOptionByText(`#portfolio-create-client`, "Acme"),
		setInputValue(`#portfolio-create-title`, engagementTitle),
		chromedp.Click(`.peart-portfolio-create-dialog button[type="submit"]`, chromedp.ByQuery),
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
		return fmt.Sprintf(
			`!document.querySelector('peart-engagement-detail select[name="lead_user_id"]') `+
				`&& document.querySelector("peart-engagement-detail")?.textContent.includes(%q)`,
			name,
		)
	}
	if err := chromedp.Run(ctx,
		OpenEngagementEdit(),
		chromedp.Click(`peart-engagement-detail button.peart-button--primary`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-engagement-detail select[name="lead_user_id"]`, chromedp.ByQuery),
		selectOptionByText(`peart-engagement-detail select[name="lead_user_id"]`, secondPersonName),
		chromedp.Click(`peart-engagement-detail form button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(leadSummaryShows(secondPersonName), nil, chromedp.WithPollingTimeout(5*time.Second)),
	); err != nil {
		t.Fatalf("chromedp.Run (assign lead): %v", err)
	}

	// Reassign back to the administrator -- proving the "change it afterwards" half of the
	// acceptance criterion, not only assignment at creation time.
	if err := chromedp.Run(ctx,
		chromedp.Click(`peart-engagement-detail button.peart-button--primary`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-engagement-detail select[name="lead_user_id"]`, chromedp.ByQuery),
		selectOptionByText(`peart-engagement-detail select[name="lead_user_id"]`, "Administradora"),
		chromedp.Click(`peart-engagement-detail form button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(leadSummaryShows("Administradora"), nil, chromedp.WithPollingTimeout(5*time.Second)),
	); err != nil {
		t.Fatalf("chromedp.Run (reassign lead): %v", err)
	}

	// Reload from scratch: proves the reassignment actually persisted server-side, not only in the
	// page's own in-memory state. This polls rather than reading Text right after OpenEngagementEdit:
	// _userDisplayName's own "—" fallback (engagement-detail.js) covers both "genuinely unassigned"
	// and "this._users hasn't finished its own, separate fetch yet", so a fresh mount can legitimately
	// paint "—" for a beat before _loadSession's user list resolves and it re-renders with the real
	// name -- OpenEngagementDrawer's own wait only waits for the summary's h2/h3, not for that.
	if err := chromedp.Run(ctx,
		chromedp.Navigate(urlAfterCreate),
		OpenEngagementEdit(),
		chromedp.Poll(leadSummaryShows("Administradora"), nil, chromedp.WithPollingTimeout(5*time.Second)),
	); err != nil {
		t.Fatalf("chromedp.Run (reload): %v", err)
	}
	var summaryTextAfterReload string
	if err := chromedp.Run(ctx,
		chromedp.Text(`peart-engagement-detail`, &summaryTextAfterReload, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read summary after reload): %v", err)
	}
	if strings.Contains(summaryTextAfterReload, secondPersonName) {
		t.Errorf("engagement-detail summary text after reload = %q, must not still name %q",
			summaryTextAfterReload, secondPersonName)
	}

	watcher.Assert(t)
}
