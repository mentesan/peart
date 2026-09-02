package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// TestInvitePortalAccountShowsRawTokenOverBrowser is task 11.5's own end-to-end proof of the admin
// half of the flow, updated by task PUBLIC-URL: PeartUserList's kind: "client" branch really reaches
// POST /users with a client_id, and shows the raw enrolment token -- never a built /enroll.html
// link -- when portal.public_url is not configured, this test's own server (newLoginTestServer)
// deliberately leaving it unset, the far more common real deployment shape for a portal invite
// issued from the internal admin UI before an operator has wired that up. The portal side of
// redemption is internal/portaltest.TestEnrollRedeemsInviteAndSignsIn.
func TestInvitePortalAccountShowsRawTokenOverBrowser(t *testing.T) {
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

	const invitedEmail = "cliente-convidado@example.com"
	const invitedName = "Contato do Cliente"
	var pendingToken string
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Click(`a[href="/users.html"]`, chromedp.ByQuery),
		// Task REDESIGN-USERS: the invite form lives in a side drawer now, so it has to be opened
		// before anything can be typed into it.
		chromedp.WaitVisible(`peart-user-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.Click(`peart-user-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-drawer[open] select[name="kind"]`, chromedp.ByQuery),
		selectOptionByText(`select[name="kind"]`, "Portal (client)"),
		chromedp.WaitVisible(`select[name="client_id"]`, chromedp.ByQuery),
		// The client picker's own <option>s populate asynchronously (_loadClients), the same Lit
		// binding-order concern task 11.2's own commit already found for every other <select> in
		// this tree -- WaitReady, not WaitVisible, per the lesson library_test.go documents: a
		// browser never gives an <option> element real box-model layout to check visibility against.
		chromedp.WaitReady(`select[name="client_id"] option:nth-child(2)`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, invitedEmail),
		setInputValue(`input[name="display_name"]`, invitedName),
		selectOptionByText(`select[name="client_id"]`, "Acme"),
		chromedp.Click(`peart-user-list button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-pending-link input", chromedp.ByQuery),
		chromedp.Value(".peart-pending-link input", &pendingToken, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (invite portal account): %v", err)
	}
	if pendingToken == "" {
		t.Fatal("pending token input is empty")
	}
	if strings.Contains(pendingToken, "/enroll.html") {
		t.Fatalf("pending value = %q, want a raw token, not a built URL (this admin UI cannot know the portal's own address)", pendingToken)
	}

	var pendingLinkHTML string
	if err := chromedp.Run(ctx,
		chromedp.OuterHTML(".peart-pending-link", &pendingLinkHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read pending link banner): %v", err)
	}
	if !strings.Contains(pendingLinkHTML, "/enroll.html?token=") {
		t.Errorf("pending link banner does not explain how to build the portal's own enroll URL: %s", pendingLinkHTML)
	}

	watcher.Assert(t)
}
