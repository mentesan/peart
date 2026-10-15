// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// assertUploadTriggerIsFocusableButton is task A11Y-FILE-TRIGGERS's own shared proof, run against
// each of the three representative sites below: sel must resolve to a real <button> carrying the
// expected upload text, not a <label for> -- a <label> is invisible to the Tab order and to
// assistive tech, the exact regression this checks for. Giving it focus and reading
// document.activeElement back, rather than only trusting the tag name, is what proves it is really
// reachable, not merely rendered as the right element.
func assertUploadTriggerIsFocusableButton(t *testing.T, ctx context.Context, sel, wantText string) {
	t.Helper()
	var tagName, text, focusedTagName string
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).tagName`, sel), &tagName),
		chromedp.Text(sel, &text, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const el = document.querySelector(%q);
			el.focus();
			return document.activeElement.tagName;
		})()`, sel), &focusedTagName),
	); err != nil {
		t.Fatalf("chromedp.Run (%s): %v", sel, err)
	}
	if tagName != "BUTTON" {
		t.Errorf("%s tagName = %q, want %q (a <label for> is unreachable by keyboard/screen reader)", sel, tagName, "BUTTON")
	}
	if trimmed := strings.TrimSpace(text); trimmed != wantText {
		t.Errorf("%s text = %q, want %q", sel, trimmed, wantText)
	}
	if focusedTagName != "BUTTON" {
		t.Errorf("document.activeElement.tagName after focusing %s = %q, want %q", sel, focusedTagName, "BUTTON")
	}
}

// TestUploadTriggerButtonsAreFocusableNotLabelsOverBrowser checks the three sites the ticket names as
// representative: the profile's own avatar, one of the engagement's report images, and the per-row
// avatar in the user list (the one with a dynamic input id, CSS.escape'd in the click handler).
func TestUploadTriggerButtonsAreFocusableNotLabelsOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/profile.html"),
		chromedp.WaitVisible(`.profile-avatar`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (profile): %v", err)
	}
	assertUploadTriggerIsFocusableButton(t, ctx, ".profile-avatar button:first-of-type", "Upload avatar")

	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementSettings(),
		chromedp.WaitReady(`peart-engagement-detail #engagement-cover-image-upload`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (engagement): %v", err)
	}
	assertUploadTriggerIsFocusableButton(t, ctx,
		"peart-engagement-detail .installation-settings-image button:first-of-type", "Upload")

	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/users.html"),
		chromedp.WaitVisible(`peart-user-list table`, chromedp.ByQuery),
		chromedp.WaitReady(`peart-user-list input[type="file"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (users): %v", err)
	}
	assertUploadTriggerIsFocusableButton(t, ctx, "peart-user-list tbody button:first-of-type", "Upload avatar")

	watcher.Assert(t)
}
