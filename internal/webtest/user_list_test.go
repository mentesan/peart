package webtest

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// TestInviteUserAndRedeemOverBrowser is task 10.2's own end-to-end proof: PeartUserList really
// reaches POST /users, the link it renders is redeemable (not a placeholder or a mismatched
// enrolment_token/enrolment_url field name -- exactly the bug this task's own commit found and
// fixed in the API response itself), and enroll.html (task 9.22) actually activates the invited
// account from it, ending on the panel with a session established for the NEW account, not the
// administrator who sent the invite.
func TestInviteUserAndRedeemOverBrowser(t *testing.T) {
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

		// PeartNav only shows "Usuários" for an admin session, so waiting for it also proves the
		// role check itself worked, not only that login succeeded.
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	const invitedEmail = "convidado@example.com"
	const invitedName = "Pessoa Convidada"
	var inviteLink string
	var drawerOpenBefore, drawerOpenAfterClick bool
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Click(`a[href="/users.html"]`, chromedp.ByQuery),
		// Task REDESIGN-USERS: the invite form lives in a side drawer now, so it has to be opened
		// before anything can be typed into it -- and that it starts closed is half of why the
		// drawer exists, the roster being what this screen is for.
		chromedp.WaitVisible(`peart-user-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector("peart-user-list dialog.peart-drawer[open]")`, &drawerOpenBefore),
		chromedp.Click(`peart-user-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-drawer[open] input[name="email"]`, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector("peart-user-list dialog.peart-drawer[open]")`, &drawerOpenAfterClick),
		setInputValue(`input[name="email"]`, invitedEmail),
		setInputValue(`input[name="display_name"]`, invitedName),
		selectOptionByText(`select[name="role"]`, "Pentester"),
		chromedp.Click(`peart-user-list button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-pending-link input", chromedp.ByQuery),
		chromedp.Value(".peart-pending-link input", &inviteLink, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (invite user): %v", err)
	}
	if drawerOpenBefore {
		t.Error("the invite drawer is open before anyone asked for it; the roster is what this screen opens on")
	}
	if !drawerOpenAfterClick {
		t.Error(`"Add user" did not open the invite drawer`)
	}
	// task PUBLIC-URL: the shown link is exactly baseURL (this fixture's own internal.public_url,
	// newLoginTestServer's doc comment) plus /enroll.html?token=... -- the cross-surface case
	// (TestCreateUserClientKindDerivesEnrolmentURLFromPortalPublicURL, internal/httpapi) is the
	// stronger proof that this really comes from the server, not a client-side guess: there,
	// internal and portal public_url are set to two different fake origins, so a response that read
	// the wrong one would be caught by host, not merely by shape.
	if !strings.HasPrefix(inviteLink, baseURL+"/enroll.html?token=") {
		t.Fatalf("invite link = %q, want it to start with %s/enroll.html?token= (built from internal.public_url)",
			inviteLink, baseURL)
	}

	// A successful invite closes the drawer: the token banner it produces is on the page behind it,
	// and a drawer left open would hide the one thing the administrator now has to copy.
	var drawerOpenAfterInvite bool
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`!!document.querySelector("peart-user-list dialog.peart-drawer[open]")`, &drawerOpenAfterInvite),
	); err != nil {
		t.Fatalf("chromedp.Run (read drawer state): %v", err)
	}
	if drawerOpenAfterInvite {
		t.Error("the invite drawer is still open after a successful invite, over the token it just produced")
	}

	var userListHTML string
	if err := chromedp.Run(ctx,
		chromedp.OuterHTML("peart-user-list", &userListHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read user list): %v", err)
	}
	if !strings.Contains(userListHTML, invitedEmail) {
		t.Fatalf("user list does not contain the newly invited account %q:\n%s", invitedEmail, userListHTML)
	}

	const password = "correct horse battery staple"
	var provisioningURI string
	if err := chromedp.Run(ctx,
		chromedp.Navigate(inviteLink),
		chromedp.WaitVisible("#enroll-qr-canvas", chromedp.ByQuery),
		chromedp.Text(".peart-setup-secret", &provisioningURI, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (navigate to invite link): %v", err)
	}
	if provisioningURI == "" {
		t.Fatal("no provisioning URI text found on the enrollment form")
	}

	secret := secretFromProvisioningURIText(t, provisioningURI)
	totpCode := auth.GenerateTOTP(secret, time.Now())

	if err := chromedp.Run(ctx,
		setInputValue(`input[name="password"]`, password),
		setInputValue(`input[name="code"]`, totpCode),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),

		chromedp.WaitVisible(".peart-setup-recovery-codes", chromedp.ByQuery),
		chromedp.Click(`.peart-setup-card input[type="checkbox"]`, chromedp.ByQuery),
		chromedp.Click(".peart-setup-card button.peart-button--primary", chromedp.ByQuery),

		// See enroll_test.go's own comment: .app-header is on every page, including enroll.html
		// itself, so only .app-header-identity actually proves the redirect to the panel happened.
		chromedp.WaitVisible(".app-header-identity", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (redeem invite): %v", err)
	}

	var identityText string
	if err := chromedp.Run(ctx,
		chromedp.Text(".app-header-identity", &identityText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read identity): %v", err)
	}
	if !strings.Contains(identityText, invitedName) {
		t.Errorf("header identity = %q, want it to contain the invited account's own display name %q",
			identityText, invitedName)
	}

	var sessionStatus int
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(
			`fetch("/api/v1/auth/session", { credentials: "same-origin" }).then((r) => r.status)`,
			&sessionStatus,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) },
		),
	); err != nil {
		t.Fatalf("chromedp.Run (session check): %v", err)
	}
	if sessionStatus != http.StatusOK {
		t.Errorf("GET /auth/session status = %d, want 200", sessionStatus)
	}

	watcher.Assert(t)
}

// TestDeleteUserOverBrowser is task 14.4's own browser-level proof: DELETE /users/{id} existed,
// tested, only from this commit on, with a real button now wired to it. Invites a fresh pentester
// (the same first steps as TestInviteUserAndRedeemOverBrowser -- never enrolled, so it has no
// history at all, exactly the case DeleteAccount succeeds for) and deletes it, confirming the row
// is really gone from the table, not merely marked inactive.
func TestDeleteUserOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
		chromedp.Click(`a[href="/users.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and navigate): %v", err)
	}

	const invitedEmail = "descartavel@example.com"
	if err := chromedp.Run(ctx,
		// Task REDESIGN-USERS: the invite form lives in a side drawer now, so it has to be opened
		// before anything can be typed into it.
		chromedp.WaitVisible(`peart-user-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.Click(`peart-user-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-drawer[open] input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, invitedEmail),
		setInputValue(`input[name="display_name"]`, "Descartável"),
		selectOptionByText(`select[name="role"]`, "Pentester"),
		chromedp.Click(`peart-user-list button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector("peart-user-list table tbody")?.textContent.includes(%q)`, invitedEmail,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (invite pentester): %v", err)
	}

	// Matched by its own text, not a positional selector: see
	// TestDeactivateLastActiveAdminShowsServerRefusalOverBrowser's own comment on why a positional
	// one is fragile the moment a sibling button's order changes.
	deleteButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("peart-user-list table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, invitedEmail, "Delete")

	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Evaluate(deleteButtonExpr+`.click()`, nil),
		chromedp.Poll(fmt.Sprintf(
			`!document.querySelector("peart-user-list table tbody")?.textContent.includes(%q)`, invitedEmail,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (delete pentester): %v", err)
	}
	watcher.Assert(t)
}

// TestDeactivateLastActiveAdminShowsServerRefusalOverBrowser is task 14.3's own browser-level proof.
// The successful-deactivation path is already covered thoroughly at the store level
// (TestDeactivateAccountRefusesLastActiveAdmin) and the HTTP level
// (TestPatchUserRefusesDeactivatingLastActiveAdmin); what only a real browser can prove is that the
// button PeartUserList now renders is wired to the same PATCH, and that the server's refusal --
// newLoginTestServer seeds exactly one administrator, so clicking Deactivate on its own row must be
// refused -- reaches the screen as an error message instead of silently doing nothing or crashing,
// and that the row stays Active afterward rather than the table lying about what happened.
func TestDeactivateLastActiveAdminShowsServerRefusalOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
		chromedp.Click(`a[href="/users.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible("peart-user-list table", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and navigate): %v", err)
	}

	// admin.Email is the only row: find its own Deactivate button by its own text, not a positional
	// selector -- task 14.4 added a Delete button after it in the same row, which silently broke a
	// first version of this test that used button:last-of-type, exactly the fragility a positional
	// selector risks the moment a sibling button's own order changes.
	deactivateButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("peart-user-list table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, admin.Email, "Deactivate")

	if err := chromedp.Run(ctx,
		chromedp.Evaluate(deactivateButtonExpr+`.click()`, nil),
		chromedp.WaitVisible(".peart-setup-error", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (click deactivate): %v", err)
	}

	var errorText, rowText string
	if err := chromedp.Run(ctx,
		chromedp.Text(".peart-setup-error", &errorText, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector("peart-user-list table tbody tr").textContent`, &rowText),
	); err != nil {
		t.Fatalf("chromedp.Run (read result): %v", err)
	}
	if errorText == "" {
		t.Error("no error message shown after clicking Deactivate on the last active administrator")
	}
	if !strings.Contains(rowText, "Active") {
		t.Errorf("row text = %q, want it to still show Active: the refusal must be respected, not cosmetic", rowText)
	}
	watcher.Assert(t)
}

// TestDeleteLastActiveAdminShowsSpecificMessageOverBrowser is task 15.3's own real-world report:
// clicking Delete on the installation's sole administrator showed the generic "validation failed"
// -- internal/httpapi/engagement.go's storeErrorProblem passes that same literal string as detail
// for every ValidationFailed response, ErrLastActiveAdmin included, with the actual reason only in
// the response's own errors[] array. api.apiErrorMessage (web/js/api.js) now prefers that array;
// this proves the fix reaches the screen, not only the unit-level api.js test.
func TestDeleteLastActiveAdminShowsSpecificMessageOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
		chromedp.Click(`a[href="/users.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible("peart-user-list table", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and navigate): %v", err)
	}

	deleteButtonExpr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("peart-user-list table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, admin.Email, "Delete")

	// Task TOAST-2: _delete has no <form> to submit, so its own failure moved from the inline
	// .peart-setup-error this test used to wait on to the shared toast singleton instead.
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Evaluate(deleteButtonExpr+`.click()`, nil),
		chromedp.WaitVisible(".peart-toast--error", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (click delete): %v", err)
	}

	var errorText string
	if err := chromedp.Run(ctx,
		chromedp.Text(".peart-toast--error .peart-toast-message", &errorText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read error): %v", err)
	}
	if !strings.Contains(errorText, "cannot remove the last active administrator") {
		t.Errorf("error text = %q, want the specific reason, not the generic \"validation failed\"", errorText)
	}
	if strings.Contains(errorText, "validation failed") {
		t.Errorf("error text = %q, still shows the generic phrase alongside the specific one", errorText)
	}
	watcher.Assert(t)
}

// userRowActionsState is what the Evaluate below reads out of the account-actions cell in one round
// trip, so every assertion in TestUserRowActionsGroupedWithSeparatorBeforeDeleteOverBrowser reads the
// same DOM snapshot.
type userRowActionsState struct {
	WrapperFound bool `json:"wrapperFound"`
	ButtonCount  int  `json:"buttonCount"`
	SepIndex     int  `json:"sepIndex"`
	DeleteIndex  int  `json:"deleteIndex"`
}

// TestUserRowActionsGroupedWithSeparatorBeforeDeleteOverBrowser is task USERS-ACTIONS-DECLUTTER's
// own required proof: the account-action buttons (reset password, reset second factor, deactivate,
// delete) live inside .peart-user-row-actions, and .peart-user-row-actions-sep sits before the
// destructive --danger button within it, not merely present somewhere in the row. newLoginTestServer
// seeds exactly one active administrator, so its own row has all four buttons -- Deactivate included
// -- to check.
func TestUserRowActionsGroupedWithSeparatorBeforeDeleteOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	var state userRowActionsState
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
		chromedp.Click(`a[href="/users.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible("peart-user-list .peart-user-row-actions", chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const wrapper = document.querySelector("peart-user-list .peart-user-row-actions");
			if (!wrapper) return { wrapperFound: false, buttonCount: 0, sepIndex: -1, deleteIndex: -1 };
			const children = Array.from(wrapper.children);
			return {
				wrapperFound: true,
				buttonCount: children.filter((el) => el.tagName === "BUTTON").length,
				sepIndex: children.findIndex((el) => el.classList.contains("peart-user-row-actions-sep")),
				deleteIndex: children.findIndex((el) => el.classList.contains("peart-button--danger")),
			};
		})()`, &state),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !state.WrapperFound {
		t.Fatal(".peart-user-row-actions not found in the account-actions cell")
	}
	if state.ButtonCount != 4 {
		t.Errorf("buttons inside .peart-user-row-actions = %d, want 4 (reset password, reset totp, deactivate, delete)",
			state.ButtonCount)
	}
	if state.SepIndex < 0 {
		t.Fatal(".peart-user-row-actions-sep not found inside .peart-user-row-actions")
	}
	if state.DeleteIndex < 0 {
		t.Fatal("no .peart-button--danger found inside .peart-user-row-actions")
	}
	if state.SepIndex >= state.DeleteIndex {
		t.Errorf("separator index %d is not before the delete button's own index %d", state.SepIndex, state.DeleteIndex)
	}
	watcher.Assert(t)
}
