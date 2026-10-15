// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestSkipLinkIsFirstFocusableAndFocusesMainContentOverBrowser is task A11Y-SKIPLINK's own required
// proof (WCAG 2.4.1): a keyboard user's very first Tab from a freshly loaded page must land on the
// skip link, not somewhere inside the repeated header and nav, and activating it must move focus
// into the content region itself, not merely scroll the viewport to it -- a plain in-page anchor
// with no tabindex on its target would do the latter without ever refocusing.
func TestSkipLinkIsFirstFocusableAndFocusesMainContentOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var activeClassAfterTab, activeIDAfterActivate string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		// The skip link is rendered off-screen (web/shell.css), not display:none, so
		// WaitVisible succeeds on it directly -- it is a real proxy for "the component itself
		// has rendered", not a stand-in for some other element.
		chromedp.WaitVisible("a.peart-skip-link", chromedp.ByQuery),
		chromedp.KeyEvent(kb.Tab),
		// No wait, on purpose: focus moves during the browser's own key dispatch. Measured across a
		// frame as {"immediately":"peart-skip-link","afterRender":"peart-skip-link"}.
		chromedp.Evaluate(`document.activeElement && document.activeElement.className`, &activeClassAfterTab),
	); err != nil {
		t.Fatalf("chromedp.Run (tab): %v", err)
	}
	if activeClassAfterTab != "peart-skip-link" {
		t.Fatalf("document.activeElement.className after the first Tab = %q, want %q (the skip link "+
			"must be the very first focusable element on the page)", activeClassAfterTab, "peart-skip-link")
	}

	if err := browserrun.Run(ctx,
		chromedp.KeyEvent(kb.Enter),
		// Same, for the link's own activation: measured as
		// {"immediately":"main-content","afterRender":"main-content"}.
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &activeIDAfterActivate),
	); err != nil {
		t.Fatalf("chromedp.Run (activate): %v", err)
	}
	if activeIDAfterActivate != "main-content" {
		t.Errorf("document.activeElement.id after activating the skip link = %q, want %q (main's own "+
			"tabindex=-1 is what lets focus land there instead of only scrolling)", activeIDAfterActivate, "main-content")
	}
	watcher.Assert(t)
}
