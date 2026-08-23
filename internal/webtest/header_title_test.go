package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	tests := []struct {
		path  string
		title string
	}{
		{"/clients.html", "Clients"},
		{"/users.html", "Users"},
		{"/methodologies.html", "Methodologies"},
		{"/library.html", "Library"},
		{"/profile.html", "Your profile"},
		{"/findings.html?engagement=" + app.Demo.EngagementID, "Findings"},
		{"/coverage.html?engagement=" + app.Demo.EngagementID + "&asset=" + app.Demo.AssetID, "Coverage"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			var headerText, wordmarkAlt, mainHTML string
			if err := chromedp.Run(ctx,
				LoginAs(app.BaseURL(), app.Demo.Admin),
				chromedp.Navigate(app.BaseURL()+tt.path),
				chromedp.WaitVisible(".app-header", chromedp.ByQuery),
				// <peart-header-title> (task 17.1) renders its own text asynchronously, once its own
				// connectedCallback resolves the interface catalogue -- unlike the plain <span> it
				// replaced, .app-header itself is visible immediately (it is static HTML), but its own
				// title text is not, so this waits on the title element specifically actually having
				// non-empty, non-whitespace content before reading the header's full text.
				chromedp.Poll(`document.querySelector(".app-header-title")?.textContent.trim().length > 0`, nil),
				chromedp.Text(".app-header", &headerText, chromedp.ByQuery),
				// Task UI-02 replaced the header's own literal "PEART" text node with the white wordmark
				// <img>; its accessible name lives in alt, which chromedp.Text's rendered-text read above
				// never surfaces (an <img>'s alt is not part of .innerText once the image has loaded), so
				// "PEART" is checked directly against the image's own attribute instead.
				chromedp.AttributeValue(".app-header h1 img", "alt", &wordmarkAlt, nil, chromedp.ByQuery),
				chromedp.OuterHTML("main.app-content", &mainHTML, chromedp.ByQuery),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			if wordmarkAlt != "PEART" {
				t.Errorf("header wordmark alt = %q, want %q", wordmarkAlt, "PEART")
			}
			if !strings.Contains(headerText, tt.title) {
				t.Errorf("header text = %q, want it to contain %q", headerText, tt.title)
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

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var titleAfterLocaleChange string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/profile.html"),
		chromedp.WaitVisible(`#profile-locale`, chromedp.ByQuery),
		selectOptionByText(`#profile-locale`, "Português (Brasil)"),
		// The picker's own change handler reloads the page; waiting for the select to exist again is
		// also waiting for that reload, and everything it re-fetches, to have completed.
		chromedp.WaitVisible(`#profile-locale`, chromedp.ByQuery),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".app-header-title", chromedp.ByQuery),
		chromedp.Text(".app-header-title", &titleAfterLocaleChange, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if titleAfterLocaleChange != "Achados" {
		t.Errorf("header title after switching to pt-BR = %q, want %q (the pt-BR catalogue's own pageTitle.findings)",
			titleAfterLocaleChange, "Achados")
	}
	watcher.Assert(t)
}
