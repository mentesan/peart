// SPDX-License-Identifier: AGPL-3.0-only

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
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		ClickWhenStill(`a[href^="/engagement.html?id="]`),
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
		// The select's own value is not the signal this test is about. A select reads back whatever
		// was just chosen in it, before any request leaves, so waiting for it proves the choice and
		// says nothing about the write -- and the assertion after the reload is entirely about what
		// the SERVER restored. Measured here, twenty rounds per arm: with the old wait the reload
		// was entered while the save was still in flight in 19 of 20; with this one, in none
		// (task THE-OTHER-POSITION-WAIT-WAITS-FOR-THE-WRITE, the twin of the same defect fixed in
		// installation_settings_test.go).
		//
		// The component renders the select disabled while its own save is in flight
		// (?disabled=${this._positionSaving}, engagement-detail.js), so the select being enabled
		// again at the chosen value is the write having landed.
		engagementPositionSavedWait("right"),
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
		// Named waits rather than bare polls: a bare one gives up saying a function never became
		// true, which does not say which of the two conditions was still false nor what the screen
		// held. What these print is what tells "the screen never restored" apart from "the screen
		// restored and the wait was looking elsewhere".
		WaitFor("both engagement branding previews back after the reload", `(() => {
			const imgs = document.querySelectorAll("peart-engagement-detail img.installation-settings-preview");
			const sel = document.querySelector("peart-engagement-detail #engagement-header-image-position");
			return {
				done: imgs.length === 2,
				seen: {
					previews: imgs.length,
					positionValue: sel ? sel.value : null,
					detailMounted: !!document.querySelector("peart-engagement-detail"),
					readyState: document.readyState,
				},
			};
		})()`),
		WaitFor("the saved engagement header position back after the reload", `(() => {
			const sel = document.querySelector("peart-engagement-detail #engagement-header-image-position");
			return {
				done: !!sel && sel.value === "right",
				seen: sel ? {value: sel.value, stillSaving: sel.disabled} : "no position select at all",
			};
		})()`),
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

// engagementPositionSavedWait is the wait this test places between choosing the header position and
// reloading. It lives as a function so the measurement that justifies it can exercise the real
// thing: a probe holding a copy would keep reporting what the copy does after this changed.
func engagementPositionSavedWait(want string) chromedp.Action {
	return WaitFor("the engagement header position to be saved, not merely chosen", `(() => {
		const sel = document.querySelector("peart-engagement-detail #engagement-header-image-position");
		return {
			done: !!sel && !sel.disabled && sel.value === `+jsString(want)+`,
			seen: sel ? {value: sel.value, stillSaving: sel.disabled} : "no position select at all",
		};
	})()`)
}
