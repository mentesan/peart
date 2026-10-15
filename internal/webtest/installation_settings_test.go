// SPDX-License-Identifier: AGPL-3.0-only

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
	"github.com/mentesan/peart/internal/browserrun"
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
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`a[href="/settings.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	if err := browserrun.Run(ctx,
		DesktopViewport(),
		ClickWhenStill(`a[href="/settings.html"]`),
		chromedp.WaitVisible(`peart-installation-settings`, chromedp.ByQuery),
		chromedp.WaitReady(`peart-installation-settings #cover-image-upload`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`peart-installation-settings #cover-image-upload`, []string{coverFile}, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-installation-settings img.installation-settings-preview`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (upload cover image): %v", err)
	}

	if err := browserrun.Run(ctx,
		chromedp.WaitReady(`peart-installation-settings #header-image-upload`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`peart-installation-settings #header-image-upload`, []string{headerFile}, chromedp.ByQuery),
		chromedp.Poll(
			`document.querySelectorAll("peart-installation-settings img.installation-settings-preview").length === 2`, nil,
		),
	); err != nil {
		t.Fatalf("chromedp.Run (upload header image): %v", err)
	}

	var position string
	if err := browserrun.Run(ctx,
		selectOptionByText(`peart-installation-settings #header-image-position`, "Right"),
		// The select's own value is not the signal this test is about. A select reads back whatever
		// was just chosen in it, before any request leaves, so waiting for it proves the choice and
		// says nothing about the write -- and the assertion after the reload is entirely about what
		// the SERVER restored. Measured: with the old wait the reload was entered while the save was
		// still in flight in 19 rounds out of 20; waiting for this one, in none
		// (task A-WAIT-AFTER-A-RELOAD-ASKS-THE-NEW-DOCUMENT).
		//
		// The component renders the select disabled while its own save is in flight
		// (?disabled=${this._positionSaving} in installation-settings.js), so the select becoming
		// enabled again at the chosen value is the write having landed.
		WaitFor("the header position to be saved, not merely chosen", `(() => {
			const sel = document.querySelector("peart-installation-settings #header-image-position");
			return {
				done: !!sel && !sel.disabled && sel.value === "right",
				seen: sel ? {value: sel.value, stillSaving: sel.disabled} : "no position select at all",
			};
		})()`),
		chromedp.Value(`peart-installation-settings #header-image-position`, &position, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (change header position): %v", err)
	}
	if position != "right" {
		t.Errorf("header image position = %q, want right", position)
	}

	// Named waits rather than bare polls, so a give-up says which of the two things went wrong.
	// This block was the repository's one intermittent browser failure, at about one run in sixty,
	// and all it ever printed was "waiting for function failed: timeout" -- which does not even say
	// which of the two conditions was still false, let alone whether the screen had restored and the
	// wait was looking elsewhere. What these print is exactly what settles that next time.
	if err := browserrun.Run(ctx,
		chromedp.Reload(),
		chromedp.WaitVisible(`peart-installation-settings`, chromedp.ByQuery),
		WaitFor("both branding previews back after the reload", `(() => {
			const imgs = document.querySelectorAll("peart-installation-settings img.installation-settings-preview");
			const sel = document.querySelector("peart-installation-settings #header-image-position");
			return {
				done: imgs.length === 2,
				seen: {
					previews: imgs.length,
					positionValue: sel ? sel.value : null,
					elementMounted: !!document.querySelector("peart-installation-settings"),
					readyState: document.readyState,
				},
			};
		})()`),
		WaitFor("the saved header position back after the reload", `(() => {
			const sel = document.querySelector("peart-installation-settings #header-image-position");
			return {
				done: !!sel && sel.value === "right",
				seen: sel ? {value: sel.value, stillSaving: sel.disabled} : "no position select at all",
			};
		})()`),
	); err != nil {
		t.Fatalf("chromedp.Run (reload confirms persistence): %v", err)
	}

	watcher.Assert(t)
}

// TestInstallationSettingsUsesCardFramingOverBrowser is task SETTINGS-RESTYLE-1's own required
// proof for the restyle half of the ticket: the screen's own content sits inside .peart-card
// sections rather than loose directly under .app-content -- and the narrative-defaults section, no
// longer a collapsible <details>, has neither a <summary> nor a <details> tag left anywhere to
// collapse it. SETTINGS-RESTYLE-2 dropped the page's own 56rem cap (it squeezed the narrative
// form's two columns against a large empty ground), so this now asserts the opposite: no computed
// max-width, the page fills .app-content like every other admin screen.
func TestInstallationSettingsUsesCardFramingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var cardCount, detailsCount, summaryCount int
	var pageMaxWidth string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/settings.html"),
		chromedp.WaitVisible(`peart-installation-settings .peart-card`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll("peart-installation-settings .peart-card").length`, &cardCount),
		chromedp.Evaluate(`document.querySelectorAll("peart-installation-settings details").length`, &detailsCount),
		chromedp.Evaluate(`document.querySelectorAll("peart-installation-settings summary").length`, &summaryCount),
		chromedp.Evaluate(`getComputedStyle(
			document.querySelector("peart-installation-settings .installation-settings-page")
		).maxWidth`, &pageMaxWidth),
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
	if pageMaxWidth != "none" {
		t.Errorf("installation-settings-page max-width = %q, want none (full-width like every other admin screen)",
			pageMaxWidth)
	}
}
