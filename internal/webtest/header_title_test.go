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
			var headerText, mainHTML string
			if err := chromedp.Run(ctx,
				LoginAs(app.BaseURL(), app.Demo.Admin),
				chromedp.Navigate(app.BaseURL()+tt.path),
				chromedp.WaitVisible(".app-header", chromedp.ByQuery),
				chromedp.Text(".app-header", &headerText, chromedp.ByQuery),
				chromedp.OuterHTML("main.app-content", &mainHTML, chromedp.ByQuery),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			if !strings.Contains(headerText, "PEART") || !strings.Contains(headerText, tt.title) {
				t.Errorf("header text = %q, want it to contain both %q and %q", headerText, "PEART", tt.title)
			}
			if strings.Contains(mainHTML, "<h2>"+tt.title+"</h2>") {
				t.Errorf("<main> still has its own <h2>%s</h2>, the header condensation must remove the duplicate:\n%s", tt.title, mainHTML)
			}
		})
	}

	watcher.Assert(t)
}
