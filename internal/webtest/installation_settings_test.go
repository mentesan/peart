package webtest

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// sampleBrandingPNGFile mirrors user_avatar_test.go's own sampleAvatarPNGFile: chromedp.SetUploadFiles
// needs a real file on disk, unlike internal/httpapi's own tests, which upload bytes directly through
// a hand built multipart request.
func sampleBrandingPNGFile(t *testing.T, name string, width, height int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 5), G: uint8(y * 5), B: 150, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode sample png: %v", err)
	}
	path := filepath.Join(UploadFixtureDir(t), name)
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write branding file: %v", err)
	}
	return path
}

// TestInstallationSettingsCoverHeaderAndPositionOverBrowser is Part C1's own end-to-end proof:
// PeartInstallationSettings (web.settings.html) really reaches PUT/DELETE
// /installation-settings/{cover,header}-image and PATCH /installation-settings, reachable from
// PeartNav's own new admin-only "Configurações" item.
func TestInstallationSettingsCoverHeaderAndPositionOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)
	coverFile := sampleBrandingPNGFile(t, "cover.png", 12, 6)
	headerFile := sampleBrandingPNGFile(t, "header.png", 8, 4)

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
		chromedp.WaitVisible(`a[href="/settings.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Click(`a[href="/settings.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-installation-settings`, chromedp.ByQuery),
		chromedp.WaitReady(`peart-installation-settings #cover-image-upload`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`peart-installation-settings #cover-image-upload`, []string{coverFile}, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-installation-settings img.installation-settings-preview`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (upload cover image): %v", err)
	}

	if err := chromedp.Run(ctx,
		chromedp.WaitReady(`peart-installation-settings #header-image-upload`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`peart-installation-settings #header-image-upload`, []string{headerFile}, chromedp.ByQuery),
		chromedp.Poll(
			`document.querySelectorAll("peart-installation-settings img.installation-settings-preview").length === 2`, nil,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (upload header image): %v", err)
	}

	var position string
	if err := chromedp.Run(ctx,
		selectOptionByText(`peart-installation-settings #header-image-position`, "Right"),
		chromedp.Poll(`document.querySelector("peart-installation-settings #header-image-position").value === "right"`, nil),
		chromedp.Value(`peart-installation-settings #header-image-position`, &position, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (change header position): %v", err)
	}
	if position != "right" {
		t.Errorf("header image position = %q, want right", position)
	}

	if err := chromedp.Run(ctx,
		chromedp.Reload(),
		chromedp.WaitVisible(`peart-installation-settings`, chromedp.ByQuery),
		chromedp.Poll(
			`document.querySelectorAll("peart-installation-settings img.installation-settings-preview").length === 2`, nil,
		),
		chromedp.Poll(`document.querySelector("peart-installation-settings #header-image-position").value === "right"`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (reload confirms persistence): %v", err)
	}

	watcher.Assert(t)
}

// TestInstallationSettingsUsesCardFramingOverBrowser is task SETTINGS-RESTYLE-1's own required
// proof for the restyle half of the ticket: the screen's own content sits inside .peart-card
// sections, in a width-capped column, rather than loose directly under .app-content -- and the
// narrative-defaults section, no longer a collapsible <details>, has neither a <summary> nor a
// <details> tag left anywhere to collapse it.
func TestInstallationSettingsUsesCardFramingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var cardCount, detailsCount, summaryCount int
	var pageHasMaxWidth bool
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/settings.html"),
		chromedp.WaitVisible(`peart-installation-settings .peart-card`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll("peart-installation-settings .peart-card").length`, &cardCount),
		chromedp.Evaluate(`document.querySelectorAll("peart-installation-settings details").length`, &detailsCount),
		chromedp.Evaluate(`document.querySelectorAll("peart-installation-settings summary").length`, &summaryCount),
		// Reads the computed max-width directly rather than comparing rendered widths against
		// .app-content: a naive rect comparison (page.width < content.width) is satisfied by
		// .app-content's own padding alone, whether or not this page caps its own width at all --
		// verified the hard way, by a mutation this assertion did not catch until fixed to read the
		// style itself.
		chromedp.Evaluate(`(() => {
			const page = document.querySelector("peart-installation-settings .installation-settings-page");
			const maxWidth = getComputedStyle(page).maxWidth;
			return maxWidth !== "none" && maxWidth !== "";
		})()`, &pageHasMaxWidth),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if cardCount != 2 {
		t.Errorf("len(.peart-card) = %d, want 2 (branding, narrative defaults)", cardCount)
	}
	if detailsCount != 0 {
		t.Errorf("<details> count = %d, want 0 (narrative defaults is a plain, always-open section now)", detailsCount)
	}
	if summaryCount != 0 {
		t.Errorf("<summary> count = %d, want 0", summaryCount)
	}
	if !pageHasMaxWidth {
		t.Error("installation-settings-page has no computed max-width, want a capped, readable width, not full-bleed")
	}
}
