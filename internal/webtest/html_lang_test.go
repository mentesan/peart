// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestHTMLLangFollowsSessionLocaleNotTheStaticShell is task A11Y-LANG's own required proof:
// web/index.html's own <html lang="en"> is static, but web/js/i18n.js's own load() now sets
// document.documentElement.lang to whatever locale the session actually reports (WCAG 3.1.1/3.1.2 --
// a screen reader must not pronounce Portuguese content under an English language profile).
// Flipping the demo admin's own stored account locale to "pt-BR" -- the opposite of the shell's own
// static "en" -- through app.Store.SetAccountLocale directly (the same account/session GET
// /auth/session's own detectLocale reads, no self-service profile UI needed for this) and finding
// the live attribute really is "pt-BR" afterward is what proves this is dynamic, not merely a
// coincidental match with a static default that happened to agree.
func TestHTMLLangFollowsSessionLocaleNotTheStaticShell(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	if err := app.Store.SetAccountLocale(context.Background(), app.Demo.Admin.UserID, "pt-BR"); err != nil {
		t.Fatalf("SetAccountLocale: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var htmlLang string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.app-header-identity`, chromedp.ByQuery),
		chromedp.Evaluate(`document.documentElement.lang`, &htmlLang),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if htmlLang != "pt-BR" {
		t.Errorf("document.documentElement.lang = %q, want %q (the session locale)", htmlLang, "pt-BR")
	}
	watcher.Assert(t)
}
