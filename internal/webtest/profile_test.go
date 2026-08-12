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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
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
		chromedp.Click(`.app-header-identity a[href="/profile.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="current_password"]`, chromedp.ByQuery),
		setInputValue(`input[name="current_password"]`, admin.Password),
		setInputValue(`input[name="new_password"]`, newPassword),
		setInputValue(`input[name="confirm_password"]`, newPassword),
		chromedp.Click(`peart-profile button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(".profile-password-success", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (change password): %v", err)
	}

	// Log out, then prove the new password really works against a real login, not only that this
	// page displayed a success message.
	code2 := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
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
		chromedp.WaitVisible(`.app-header-identity a[href="/profile.html"]`, chromedp.ByQuery),
		chromedp.Click(`.app-header-identity a[href="/profile.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`#profile-locale`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and open profile): %v", err)
	}

	var changePasswordHeading string
	if err := chromedp.Run(ctx,
		selectOptionByText(`#profile-locale`, "Português (Brasil)"),
		// The picker's own change handler reloads the page; waiting for the select to exist again,
		// now pre-selected to the new locale, is also waiting for that reload -- and everything it
		// re-fetches, including the catalogue -- to have completed.
		chromedp.WaitVisible(`#profile-locale`, chromedp.ByQuery),
		chromedp.Text(`h3`, &changePasswordHeading, chromedp.ByQuery, chromedp.NodeVisible),
	); err != nil {
		t.Fatalf("chromedp.Run (change locale): %v", err)
	}
	if changePasswordHeading != "Idioma da interface" {
		t.Errorf("first <h3> after switching locale = %q, want the pt-BR catalogue's own profile.languageHeading", changePasswordHeading)
	}

	watcher.Assert(t)
}
