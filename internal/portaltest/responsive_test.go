// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/webtest"
)

// phoneViewportWidth is task U-09's own reference target, "360 a 400px de largura, verificado a
// 390px" -- the middle of that range, and the width every measurement this task's own commit message
// cites was taken at.
const phoneViewportWidth = 390

// TestNoPageHasHorizontalOverflowAtPhoneWidth is task U-09's own required proof: at phone width, no
// portal page may scroll horizontally as a whole -- document.documentElement.scrollWidth must not
// exceed clientWidth, with a 1px tolerance for sub-pixel rounding a real browser can introduce even
// when nothing actually overflows. A table's own scroll container (.peart-table-scroll,
// engagement-detail.js) rolling within itself is explicitly not what this checks: that container's
// own content can be wider than the viewport without ever affecting document.documentElement's own
// scrollWidth, which is exactly the property that makes it the correct fix instead of letting the
// table widen the page.
func TestNoPageHasHorizontalOverflowAtPhoneWidth(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(phoneViewportWidth, 844),
		LoginViaUI(app.BaseURL(), app.Demo.TenantA.Email, app.Demo.TenantA.Password),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	pages := []struct {
		name, url string
	}{
		{"login", app.BaseURL() + "/login.html"},
		{"engagement list", app.BaseURL() + "/"},
		{"engagement detail", app.BaseURL() + "/engagement.html?id=" + app.Demo.TenantA.EngagementID},
		{"finding detail", app.BaseURL() + "/finding.html?id=" + app.Demo.TenantA.PublishedFindingID},
	}

	for _, p := range pages {
		t.Run(p.name, func(t *testing.T) {
			var scrollWidth, clientWidth int
			if err := browserrun.Run(ctx,
				chromedp.Navigate(p.url),
				chromedp.WaitVisible("body", chromedp.ByQuery),
				chromedp.Evaluate(`document.documentElement.scrollWidth`, &scrollWidth),
				chromedp.Evaluate(`document.documentElement.clientWidth`, &clientWidth),
			); err != nil {
				t.Fatalf("chromedp.Run (%s): %v", p.name, err)
			}
			if scrollWidth > clientWidth+1 {
				t.Errorf("%s (%s): scrollWidth=%d exceeds clientWidth=%d at %dpx -- page scrolls horizontally",
					p.name, p.url, scrollWidth, clientWidth, phoneViewportWidth)
			}
		})
	}

	watcher.Assert(t)
}
