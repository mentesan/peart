// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestInviteUserAndRedeemOverBrowser is task 10.2's own end-to-end proof: PeartUserList really
// reaches POST /users, the link it renders is redeemable (not a placeholder or a mismatched
// enrolment_token/enrolment_url field name -- exactly the bug this task's own commit found and
// fixed in the API response itself), and enroll.html (task 9.22) actually activates the invited
// account from it, ending on the panel with a session established for the NEW account, not the
// administrator who sent the invite.
func TestInviteUserAndRedeemOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := NewUnseeded(t)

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
	if err := browserrun.Run(ctx,
		DesktopViewport(),
		ClickWhenStill(`a[href="/users.html"]`),
		// Task REDESIGN-USERS: the invite form lives in a side drawer now, so it has to be opened
		// before anything can be typed into it -- and that it starts closed is half of why the
		// drawer exists, the roster being what this screen is for.
		chromedp.WaitVisible(`peart-user-list .peart-list-toolbar button`, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector("peart-user-list dialog.peart-drawer[open]")`, &drawerOpenBefore),
		ClickWhenStill(`peart-user-list .peart-list-toolbar button`),
		chromedp.WaitVisible(`.peart-drawer[open] input[name="email"]`, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector("peart-user-list dialog.peart-drawer[open]")`, &drawerOpenAfterClick),
		setInputValue(`input[name="email"]`, invitedEmail),
		setInputValue(`input[name="display_name"]`, invitedName),
		selectOptionByText(`select[name="role"]`, "Pentester"),
		ClickWhenStill(`peart-user-list button[type="submit"]`),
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
	// NewUnseeded's doc comment) plus /enroll.html?token=... -- the cross-surface case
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
	//
	// Waiting on the banner above and asserting on the drawer here is deliberate and is not the trap
	// docs/browser-test-conventions.md describes, because the two are ordered. _submitInvite closes
	// the drawer with a synchronous <dialog>.close() and only then lets Lit render the banner on the
	// next microtask, so the banner is the later of the two signals and waiting for it has already
	// waited for the close. Adding a wait for the drawer to be gone would make this assertion
	// tautological, which is why it is not here.
	var drawerOpenAfterInvite bool
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`!!document.querySelector("peart-user-list dialog.peart-drawer[open]")`, &drawerOpenAfterInvite),
	); err != nil {
		t.Fatalf("chromedp.Run (read drawer state): %v", err)
	}
	if drawerOpenAfterInvite {
		t.Error("the invite drawer is still open after a successful invite, over the token it just produced")
	}

	var userListHTML string
	if err := browserrun.Run(ctx,
		chromedp.OuterHTML("peart-user-list", &userListHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read user list): %v", err)
	}
	if !strings.Contains(userListHTML, invitedEmail) {
		t.Fatalf("user list does not contain the newly invited account %q:\n%s", invitedEmail, userListHTML)
	}

	const password = "correct horse battery staple"
	var provisioningURI string
	if err := browserrun.Run(ctx,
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

	if err := browserrun.Run(ctx,
		setInputValue(`input[name="password"]`, password),
		setInputValue(`input[name="code"]`, totpCode),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),

		chromedp.WaitVisible(".peart-setup-recovery-codes", chromedp.ByQuery),
		ClickWhenStill(`.peart-setup-card input[type="checkbox"]`),
		ClickWhenStill(".peart-setup-card button.peart-button--primary"),

		// See enroll_test.go's own comment: .app-header is on every page, including enroll.html
		// itself, so only .app-header-identity actually proves the redirect to the panel happened.
		chromedp.WaitVisible(".app-header-identity", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (redeem invite): %v", err)
	}

	var identityText string
	if err := browserrun.Run(ctx,
		chromedp.Text(".app-header-identity", &identityText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read identity): %v", err)
	}
	if !strings.Contains(identityText, invitedName) {
		t.Errorf("header identity = %q, want it to contain the invited account's own display name %q",
			identityText, invitedName)
	}

	var sessionStatus int
	if err := browserrun.Run(ctx,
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
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
		ClickWhenStill(`a[href="/users.html"]`),
	); err != nil {
		t.Fatalf("chromedp.Run (login and navigate): %v", err)
	}

	const invitedEmail = "descartavel@example.com"
	if err := browserrun.Run(ctx,
		// Task REDESIGN-USERS: the invite form lives in a side drawer now, so it has to be opened
		// before anything can be typed into it.
		chromedp.WaitVisible(`peart-user-list .peart-list-toolbar button`, chromedp.ByQuery),
		ClickWhenStill(`peart-user-list .peart-list-toolbar button`),
		chromedp.WaitVisible(`.peart-drawer[open] input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, invitedEmail),
		setInputValue(`input[name="display_name"]`, "Descartável"),
		selectOptionByText(`select[name="role"]`, "Pentester"),
		ClickWhenStill(`peart-user-list button[type="submit"]`),
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector("peart-user-list table tbody")?.textContent.includes(%q)`, invitedEmail,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (invite pentester): %v", err)
	}

	// Matched by its own text, not a positional selector: see
	// TestDeactivateLastActiveAdminShowsServerRefusalOverBrowser's own comment on why a positional
	// one is fragile the moment a sibling button's order changes.

	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		ClickRowButton("peart-user-list table tbody tr", invitedEmail, "Delete"),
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
// NewUnseeded seeds exactly one administrator, so clicking Deactivate on its own row must be
// refused -- reaches the screen as an error message instead of silently doing nothing or crashing,
// and that the row stays Active afterward rather than the table lying about what happened.
func TestDeactivateLastActiveAdminShowsServerRefusalOverBrowser(t *testing.T) {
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
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
		ClickWhenStill(`a[href="/users.html"]`),
		chromedp.WaitVisible("peart-user-list table", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and navigate): %v", err)
	}

	// admin.Email is the only row: find its own Deactivate button by its own text, not a positional
	// selector -- task 14.4 added a Delete button after it in the same row, which silently broke a
	// first version of this test that used button:last-of-type, exactly the fragility a positional
	// selector risks the moment a sibling button's own order changes.

	// The confirmation arrived with task THE-ROSTER-SCREEN-ASKS-THE-SAME-QUESTION-THREE-TIMES:
	// without this stub the click opens a native dialog nobody answers and the PATCH never leaves.
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		ClickRowButton("peart-user-list table tbody tr", admin.Email, "Deactivate"),
		chromedp.WaitVisible(".peart-setup-error", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (click deactivate): %v", err)
	}

	var errorText, rowText string
	if err := browserrun.Run(ctx,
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
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
		ClickWhenStill(`a[href="/users.html"]`),
		chromedp.WaitVisible("peart-user-list table", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and navigate): %v", err)
	}

	// Task TOAST-2: _delete has no <form> to submit, so its own failure moved from the inline
	// .peart-setup-error this test used to wait on to the shared toast singleton instead.
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		ClickRowButton("peart-user-list table tbody tr", admin.Email, "Delete"),
		chromedp.WaitVisible(".peart-toast--error", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (click delete): %v", err)
	}

	var errorText string
	if err := browserrun.Run(ctx,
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
// destructive --danger button within it, not merely present somewhere in the row. NewUnseeded
// seeds exactly one active administrator, so its own row has all four buttons -- Deactivate included
// -- to check.
func TestUserRowActionsGroupedWithSeparatorBeforeDeleteOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := NewUnseeded(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	var state userRowActionsState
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
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
		ClickWhenStill(`a[href="/users.html"]`),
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

// rosterRowState is what the roster screen says about one account, read in one evaluation so the
// three answers are about the same render. The three fields are the three questions the screen was
// asking of one column: whether this account can open a session now (the status dot), whether an
// administrator withdrew its access (the deactivate button and the attribution note).
type rosterRowState struct {
	Status           string `json:"status"`
	DeactivateButton bool   `json:"deactivateButton"`
	NoteRowFound     bool   `json:"noteRowFound"`
	Note             bool   `json:"note"`
}

// rosterRowStateExpr finds the row by the account's own email and reports it. Optional-chained at
// every step and never chained straight off the predicate search, so a row that has not rendered
// yields null and EvalFound keeps waiting instead of the next link throwing.
func rosterRowStateExpr(email string) string {
	return fmt.Sprintf(`(() => {
		const row = Array.from(document.querySelectorAll("peart-user-list table tbody tr"))
			.find((r) => r.textContent.includes(%q));
		if (!row) { return null; }
		const next = row.nextElementSibling;
		const noteRow = next && next.classList.contains("peart-user-attribution-row") ? next : null;
		return {
			status: row.querySelector(".peart-status-dot")?.textContent.trim() ?? "",
			deactivateButton: Array.from(row.querySelectorAll("button"))
				.some((b) => b.textContent.trim() === "Deactivate"),
			noteRowFound: noteRow !== null,
			note: noteRow !== null && noteRow.querySelector("em") !== null,
		};
	})()`, email)
}

// TestTheRosterScreenAsksTheRightQuestionInEachRow is criteria 1, 2 and 3 of task
// THE-ROSTER-SCREEN-ASKS-THE-SAME-QUESTION-THREE-TIMES, and the two accounts are on the same screen
// on purpose: it is the comparison between the rows that proves a predicate, since a screen that
// answered the same way everywhere would satisfy either row read on its own.
//
// is_active = 0 has three producers (ADR 0025), so an invited account and a withdrawn one are
// indistinguishable through it. On that column the deactivate button was missing from exactly the
// two rows where withdrawal is most urgent -- the invitation in the wrong inbox, the device that
// may have been taken -- and the attribution note called every new hire deactivated.
func TestTheRosterScreenAsksTheRightQuestionInEachRow(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seed := context.Background()

	const goneEmail, invitedEmail = "gone@webtest.peart.invalid", "invited@webtest.peart.invalid"
	gone, err := createDemoUser(seed, app.Store, goneEmail, "Pentester desativada", domain.UserRolePentester)
	if err != nil {
		t.Fatalf("create the account to deactivate: %v", err)
	}
	if _, err := createDemoUser(seed, app.Store, invitedEmail, "Pentester convidada",
		domain.UserRolePentester); err != nil {
		t.Fatalf("create the invited account: %v", err)
	}
	// Nothing enrols the invited account: the harness creates every demo account un-enrolled
	// (session.go), which is precisely the invited state this case is about. Only the withdrawal
	// goes through the real command, because what the screen reads is what that command leaves.
	if err := app.Store.DeactivateAccount(seed, store.CLIActor(), gone.UserID); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var goneRow, invitedRow rosterRowState
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/users.html"),
		chromedp.WaitVisible(`peart-user-list table tbody tr`, chromedp.ByQuery),
		EvalFound("the withdrawn account's row", rosterRowStateExpr(goneEmail), &goneRow),
		EvalFound("the invited account's row", rosterRowStateExpr(invitedEmail), &invitedRow),
	); err != nil {
		t.Fatalf("browserrun.Run: %v", err)
	}
	watcher.Assert(t)

	if !goneRow.NoteRowFound || !invitedRow.NoteRowFound {
		t.Fatalf("the attribution row is missing (withdrawn: %v, invited: %v): the note assertions"+
			" below would read false for a row that is simply not there",
			goneRow.NoteRowFound, invitedRow.NoteRowFound)
	}

	// Criterion 1: the account whose access an administrator withdrew.
	if !goneRow.Note {
		t.Error("the withdrawn account carries no attribution note, want it: that account is the" +
			" one the note is about")
	}
	if goneRow.DeactivateButton {
		t.Error("the withdrawn account still offers Deactivate, want it gone: there is nothing left" +
			" to withdraw")
	}

	// Criterion 2, the one that judges the defect, on both sides at once.
	if invitedRow.Note {
		t.Error("the invited account is labelled as deactivated, want no note: nobody withdrew" +
			" anything, the person has simply not enrolled yet")
	}
	if !invitedRow.DeactivateButton {
		t.Error("the invited account offers no Deactivate button, want it: an invitation in the" +
			" wrong inbox is exactly when withdrawing is urgent, and the store never required" +
			" is_active to withdraw -- only this screen did")
	}

	// Criterion 3: the status dot keeps asking its own question, which is the one is_active really
	// answers. Both accounts are inactive, and a change made by swapping the predicate everywhere
	// at once would show the invited one as active here.
	if goneRow.Status != "Inactive" || invitedRow.Status != "Inactive" {
		t.Errorf("status dots = %q (withdrawn) and %q (invited), want Inactive for both: neither"+
			" account can open a session, which is the only thing this dot claims",
			goneRow.Status, invitedRow.Status)
	}
}

// TestTheRosterScreenConfirmsBeforeWithdrawingAccess is criterion 4. The confirmation arrives with
// the predicate change and not after it: the button now appears on rows carrying a pending
// invitation, and since task THE-INVITE-DIES-WITH-THE-WITHDRAWAL a withdrawal cancels that
// invitation, so a stray click costs a re-invitation.
//
// "Refusing does not call the API" is asserted against the row in the database, never against the
// absence of an error on screen, and the ordering is what makes that honest: the refused click
// happens first, the accepted one second, and the assertion runs only once the accepted one has
// visibly landed. A PATCH escaping the refused click would have been issued before the accepted
// one and would have been recorded by then.
func TestTheRosterScreenConfirmsBeforeWithdrawingAccess(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	seed := context.Background()

	const refusedEmail, acceptedEmail = "refused@webtest.peart.invalid", "accepted@webtest.peart.invalid"
	refused, err := createDemoUser(seed, app.Store, refusedEmail, "Pentester poupada", domain.UserRolePentester)
	if err != nil {
		t.Fatalf("create the account whose confirmation is refused: %v", err)
	}
	accepted, err := createDemoUser(seed, app.Store, acceptedEmail, "Pentester retirada", domain.UserRolePentester)
	if err != nil {
		t.Fatalf("create the account whose confirmation is accepted: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/users.html"),
		chromedp.WaitVisible(`peart-user-list table tbody tr`, chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => false`, nil),
		ClickRowButton("peart-user-list table tbody tr", refusedEmail, "Deactivate"),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		ClickRowButton("peart-user-list table tbody tr", acceptedEmail, "Deactivate"),
		WaitFor("the accepted row to lose its Deactivate button and gain the note",
			fmt.Sprintf(`(() => {
				const s = %s;
				return {done: s !== null && !s.deactivateButton && s.note, seen: s};
			})()`, rosterRowStateExpr(acceptedEmail))),
	); err != nil {
		t.Fatalf("browserrun.Run: %v", err)
	}
	watcher.Assert(t)

	if at := webtestDeactivatedAt(t, app, accepted.UserID); !at.Valid {
		t.Error("the confirmed withdrawal did not reach the server: deactivated_at is still NULL")
	}
	if at := webtestDeactivatedAt(t, app, refused.UserID); at.Valid {
		t.Errorf("deactivated_at = %q for the account whose confirmation was refused, want NULL:"+
			" the click went to the API anyway, so the confirmation is decoration", at.String)
	}
}

func webtestDeactivatedAt(t *testing.T, app *App, userID string) sql.NullString {
	t.Helper()
	var got sql.NullString
	err := app.DB.QueryRowContext(context.Background(),
		`SELECT deactivated_at FROM user_account WHERE id = ?`, userID).Scan(&got)
	if err != nil {
		t.Fatalf("read deactivated_at of %s: %v", userID, err)
	}
	return got
}
