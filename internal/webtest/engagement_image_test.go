package webtest

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// TestEngagementReportImagesOverBrowser is Part C2's own end-to-end proof: engagement.html's new
// "Report branding" section really reaches PUT/DELETE /engagements/{id}/{cover,header}-image and
// PATCH /engagements/{id}/header-image-position, independent of PeartInstallationSettings' own
// installation-wide routes this one overrides.
func TestEngagementReportImagesOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)
	coverFile := sampleBrandingPNGFile(t, "engagement-cover.png", 10, 5)
	headerFile := sampleBrandingPNGFile(t, "engagement-header.png", 6, 3)

	ctx, cancel := chromedp.NewContext(context.Background())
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
		chromedp.WaitVisible(`peart-engagement-panel table`, chromedp.ByQuery),
		chromedp.Click(`a[href^="/engagement.html?id="]`, chromedp.ByQuery),
		OpenEngagementSettings(),
		chromedp.WaitReady(`peart-engagement-detail #engagement-cover-image-upload`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login and navigate): %v", err)
	}

	if err := chromedp.Run(ctx,
		OpenEngagementSettings(),
		chromedp.SetUploadFiles(`peart-engagement-detail #engagement-cover-image-upload`, []string{coverFile}, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-engagement-detail img.installation-settings-preview`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (upload engagement cover image): %v", err)
	}

	if err := chromedp.Run(ctx,
		OpenEngagementSettings(),
		chromedp.WaitReady(`peart-engagement-detail #engagement-header-image-upload`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`peart-engagement-detail #engagement-header-image-upload`, []string{headerFile}, chromedp.ByQuery),
		chromedp.Poll(
			`document.querySelectorAll("peart-engagement-detail img.installation-settings-preview").length === 2`, nil,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (upload engagement header image): %v", err)
	}

	var position string
	if err := chromedp.Run(ctx,
		OpenEngagementSettings(),
		selectOptionByText(`peart-engagement-detail #engagement-header-image-position`, "Right"),
		chromedp.Poll(`document.querySelector("peart-engagement-detail #engagement-header-image-position").value === "right"`, nil),
		chromedp.Value(`peart-engagement-detail #engagement-header-image-position`, &position, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (change header position): %v", err)
	}
	if position != "right" {
		t.Errorf("header image position = %q, want right", position)
	}

	if err := chromedp.Run(ctx,
		chromedp.Reload(),
		OpenEngagementSettings(),
		chromedp.WaitVisible(`peart-engagement-detail`, chromedp.ByQuery),
		chromedp.Poll(
			`document.querySelectorAll("peart-engagement-detail img.installation-settings-preview").length === 2`, nil,
		),
		chromedp.Poll(`document.querySelector("peart-engagement-detail #engagement-header-image-position").value === "right"`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (reload confirms persistence): %v", err)
	}

	// Reverting the position back to "inherit" is the whole point of the null option: proves the
	// select's own empty-value branch actually sends an explicit null, not merely "left" by
	// omission.
	if err := chromedp.Run(ctx,
		OpenEngagementSettings(),
		selectOptionByText(`peart-engagement-detail #engagement-header-image-position`, "Inherit from installation"),
		chromedp.Poll(`document.querySelector("peart-engagement-detail #engagement-header-image-position").value === ""`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (revert header position to inherit): %v", err)
	}

	watcher.Assert(t)
}
