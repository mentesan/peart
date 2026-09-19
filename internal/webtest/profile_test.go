package webtest

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// TestChangeOwnPasswordOverBrowser is task 11.2's own end-to-end proof for the "trocar a própria
// senha" half: POST /auth/password (task 9.17) already required the current password and revoked
// every other session, but nothing anywhere called it from the interface. Reached by clicking the
// caller's own name in PeartHeaderIdentity, which now links to web/profile.html instead of being
// bare text. The strongest possible proof the change really took effect server-side, not only in
// this page's own success message, is logging out and back in with the new password.
func TestChangeOwnPasswordOverBrowser(t *testing.T) {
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
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		// PeartHeaderIdentity only renders its own name link once a real session has loaded.
		chromedp.WaitVisible(`.app-header-identity a[href="/profile.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	const newPassword = "a different correct horse battery staple"
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Click(`.app-header-identity a[href="/profile.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="current_password"]`, chromedp.ByQuery),
		setInputValue(`input[name="current_password"]`, admin.Password),
		setInputValue(`input[name="new_password"]`, newPassword),
		setInputValue(`input[name="confirm_password"]`, newPassword),
		chromedp.Click(`peart-profile button[type="submit"]`, chromedp.ByQuery),
		// Task TOAST-2 migrated the inline success paragraph to the shared toast singleton.
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (change password): %v", err)
	}

	// Log out, then prove the new password really works against a real login, not only that this
	// page displayed a success message.
	code2 := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Click(`.app-header-identity button`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, newPassword),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code2),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`a[href="/clients.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (log in with new password): %v", err)
	}

	watcher.Assert(t)
}

// TestChangeOwnLocaleOverBrowser is this session's own end-to-end proof for the interface-language
// gap: user_account.locale defaulted to 'en' and no route anywhere -- invite, admin edit,
// self-service -- had ever set it to anything else, so the pt-BR catalogue, complete and tested,
// was unreachable by any real account until PATCH /auth/locale (this task) and this picker existed
// to call it. The strongest possible proof the change really took effect, not only that the select
// shows a new option selected, is that the page -- reloaded by the picker itself -- now renders its
// own static English strings in Portuguese, pulled from a fresh GET /locales/pt-BR.json.
func TestChangeOwnLocaleOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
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
		chromedp.WaitVisible(`.app-header-identity a[href="/profile.html"]`, chromedp.ByQuery),
		chromedp.Click(`.app-header-identity a[href="/profile.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`#profile-locale`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and open profile): %v", err)
	}

	var languageHeading string
	if err := chromedp.Run(ctx,
		selectOptionByText(`#profile-locale`, "Português (Brasil)"),
		// Same wait, same reason as header_title_test.go's own: #profile-locale exists in the document
		// being replaced, already holding the value this test just picked, so its presence says nothing
		// about the reload. documentElement.lang is the one thing only the reloaded document says
		// (web/js/i18n.js sets it from the session locale), and
		// TestHTMLLangFollowsSessionLocaleNotTheStaticShell is the proof that it follows the session and
		// not the static shell. Here the lost race read the heading in English rather than aborting a
		// navigation, because nothing navigates afterwards (task HEADER-TITLE-WAITS-FOR-THE-RELOAD).
		WaitForDocumentLang("pt-BR"),
		// XPath rather than a plain `h3` selector: task 16.2 added an avatar section with its own
		// <h3> ahead of this one in document order, so "the first h3" no longer names this heading.
		chromedp.Text(`//div[label[@for="profile-locale"]]/preceding-sibling::h3[1]`, &languageHeading, chromedp.NodeVisible),
	); err != nil {
		t.Fatalf("chromedp.Run (change locale): %v", err)
	}
	if languageHeading != "Idioma da interface" {
		t.Errorf("language heading after switching locale = %q, want the pt-BR catalogue's own profile.languageHeading", languageHeading)
	}

	watcher.Assert(t)
}

// TestUploadAndRemoveOwnAvatarFromProfileOverBrowser is task 16.2's own end-to-end proof: PUT/DELETE
// /auth/avatar (this task's new self-service routes) existed and were tested at the HTTP layer, but
// a pentester had no way to reach them at all -- AdminOnly() on /users/{userId}/avatar refuses even
// their own id. This proves the profile page's own upload/remove controls reach the new routes, the
// same shape TestUploadAndRemoveOwnAvatarOverBrowser (user_avatar_test.go) already proves for an
// admin managing someone else's avatar from the roster.
func TestUploadAndRemoveOwnAvatarFromProfileOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)
	avatarFile := sampleAvatarPNGFile(t)

	ctx, cancel := newBrowserContext(context.Background())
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
		chromedp.WaitVisible(`.app-header-identity a[href="/profile.html"]`, chromedp.ByQuery),
		chromedp.Click(`.app-header-identity a[href="/profile.html"]`, chromedp.ByQuery),
		chromedp.WaitReady(`#profile-avatar-upload`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`#profile-avatar-upload`, []string{avatarFile}, chromedp.ByQuery),
		chromedp.WaitVisible(`.profile-avatar img.peart-avatar-thumb`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and upload avatar): %v", err)
	}

	// The upload trigger is a <button> too now (task A11Y-FILE-TRIGGERS), sharing .profile-avatar
	// with the remove button -- :last-of-type is what still picks remove specifically, the second
	// of the two.
	if err := chromedp.Run(ctx,
		chromedp.Click(`.profile-avatar button:last-of-type`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`.profile-avatar img.peart-avatar-thumb`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (remove avatar): %v", err)
	}

	watcher.Assert(t)
}
