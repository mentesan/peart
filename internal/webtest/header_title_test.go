// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestHeaderShowsPeartAndScreenTitleOverBrowser is task 14.6's own required proof: the screen's own
// title now lives in the header's one row, alongside "PEART", instead of a second <h2> inside
// <main> that used to cost a full line of vertical space before any real content appeared. Checks
// two pages with different title sources -- clients.html's own static <span>, and users.html's,
// which also proves removing PeartUserList's in-component <h2> (task 10.2) did not leave the
// heading missing entirely, only moved.
func TestHeaderShowsPeartAndScreenTitleOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	tests := []struct {
		path  string
		title string
	}{
		{"/clients.html", "Clients"},
		{"/users.html", "Users"},
		{"/frameworks.html", "Frameworks"},
		{"/library.html", "Library"},
		{"/profile.html", "Your profile"},
		{"/findings.html?engagement=" + app.Demo.EngagementID, "Findings"},
		{"/coverage.html?engagement=" + app.Demo.EngagementID + "&asset=" + app.Demo.AssetID, "Coverage"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			var headerText, wordmarkAlt, mainHTML string
			if err := browserrun.Run(ctx,
				LoginAs(app.BaseURL(), app.Demo.Admin),
				chromedp.Navigate(app.BaseURL()+tt.path),
				chromedp.WaitVisible(".app-topbar", chromedp.ByQuery),
				// <peart-header-title> (task 17.1) renders its own text asynchronously, once its own
				// connectedCallback resolves the interface catalogue -- the bar itself is static HTML and
				// visible immediately, its title is not, so this waits on the title element specifically
				// having non-empty content before reading the bar's full text.
				chromedp.Poll(`document.querySelector(".app-topbar-title")?.textContent.trim().length > 0`, nil),
				chromedp.Text(".app-topbar", &headerText, chromedp.ByQuery),
				// The wordmark moved to the sidebar with the navigation (task REDESIGN-NAV) and is text
				// again rather than the white image the charcoal bar carried, so it is read as text.
				chromedp.Text(".app-sidebar-wordmark", &wordmarkAlt, chromedp.ByQuery),
				chromedp.OuterHTML("main.app-content", &mainHTML, chromedp.ByQuery),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			if strings.TrimSpace(wordmarkAlt) != "PEART" {
				t.Errorf("sidebar wordmark = %q, want %q", wordmarkAlt, "PEART")
			}
			if !strings.Contains(headerText, tt.title) {
				t.Errorf("top bar text = %q, want it to contain %q", headerText, tt.title)
			}
			if strings.Contains(mainHTML, "<h2>"+tt.title+"</h2>") {
				t.Errorf("<main> still has its own <h2>%s</h2>, the header condensation must remove the duplicate:\n%s", tt.title, mainHTML)
			}
		})
	}

	watcher.Assert(t)
}

// TestHeaderTitleTranslatesWithLocale is task 17.1's own required proof: the header's own
// per-page title used to be a literal English string baked into each page shell's static HTML
// (`<span class="app-header-title">Findings</span>`), the one piece of header text that never went
// through this.t() the way the nav menu and header identity already did, so switching the interface
// language to pt-BR translated everything else in the header except this. <peart-header-title>
// replaces the static span with a real component that calls this.t(key), the same mechanism.
func TestHeaderTitleTranslatesWithLocale(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var titleAfterLocaleChange string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/profile.html"),
		chromedp.WaitVisible(`#profile-locale`, chromedp.ByQuery),
		selectOptionByText(`#profile-locale`, "Português (Brasil)"),
		// Waiting for #profile-locale to exist again proved nothing: that select is in the document
		// being replaced too, and the value this test just picked is already pt-BR there, so the wait
		// was satisfied by the page still on screen. Measured, with a marker on the old document: in
		// four of six runs the old wait returned mid-reload -- marker already gone, documentElement.lang
		// still "en", the select itself momentarily absent right after WaitVisible had found it -- and
		// a navigation issued into that window is cancelled by the reload, which is
		// net::ERR_ABORTED (task HEADER-TITLE-WAITS-FOR-THE-RELOAD).
		//
		// documentElement.lang is what only the reloaded document can say: web/js/i18n.js sets it from
		// the session locale, so it reads "en" until the reload lands. WaitForDocumentLang's own comment
		// says why the question is asked from Go rather than with chromedp.Poll.
		WaitForDocumentLang("pt-BR"),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".app-topbar-title", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".app-topbar-title")?.textContent.trim().length > 0`, nil),
		chromedp.Text(".app-topbar-title", &titleAfterLocaleChange, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if titleAfterLocaleChange != "Achados" {
		t.Errorf("header title after switching to pt-BR = %q, want %q (the pt-BR catalogue's own pageTitle.findings)",
			titleAfterLocaleChange, "Achados")
	}
	watcher.Assert(t)
}
