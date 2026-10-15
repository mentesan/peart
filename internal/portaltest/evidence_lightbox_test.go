// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/webtest"
)

// TestEvidenceLightboxZoomsAndClosesOverBrowser is task U-11's own required proof, end to end under
// a real browser and a Watcher (proof there is no CSP violation -- the zoom applies through the
// predefined --zoom-N classes evidence-lightbox.js's own render() already fixes, never a computed
// inline style): activating a thumbnail opens the lightbox on the same image (src, alt); stepping
// zoom in moves the image's own class from --zoom-100 to --zoom-150 and the visible label to 150%;
// stepping to the top of ZOOM_LEVELS disables the zoom-in button; Escape closes the dialog and
// returns focus to the trigger that opened it, the same native <dialog> behaviour
// evidence-annotator.js's own zoom already relies on in the internal surface.
func TestEvidenceLightboxZoomsAndClosesOverBrowser(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), app.Demo.TenantA.Email, app.Demo.TenantA.Password),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.TenantA.PublishedFindingID),
		chromedp.WaitVisible(".peart-evidence-zoom-trigger", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login, navigate): %v", err)
	}

	var triggerSrc, triggerAlt string
	if err := browserrun.Run(ctx,
		chromedp.AttributeValue(".peart-evidence-zoom-trigger img", "src", &triggerSrc, nil, chromedp.ByQuery),
		chromedp.AttributeValue(".peart-evidence-zoom-trigger img", "alt", &triggerAlt, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read thumbnail attributes): %v", err)
	}
	if triggerSrc == "" {
		t.Fatal("thumbnail <img> has no src; seed data must be missing image evidence")
	}

	// --- Open: the dialog opens on the same image, same src, same alt. ---
	var dialogOpen bool
	var imageSrc, imageAlt string
	if err := browserrun.Run(ctx,
		webtest.ClickWhenStill(".peart-evidence-zoom-trigger"),
		chromedp.WaitVisible(".peart-evidence-lightbox-image", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-evidence-lightbox").open`, &dialogOpen),
		chromedp.AttributeValue(".peart-evidence-lightbox-image", "src", &imageSrc, nil, chromedp.ByQuery),
		chromedp.AttributeValue(".peart-evidence-lightbox-image", "alt", &imageAlt, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open lightbox): %v", err)
	}
	if !dialogOpen {
		t.Error("lightbox <dialog>.open is false after activating the trigger, want true")
	}
	if !strings.HasSuffix(imageSrc, triggerSrc) && imageSrc != triggerSrc {
		t.Errorf("lightbox image src = %q, want the same rendition URL as the thumbnail (%q)", imageSrc, triggerSrc)
	}
	if imageAlt != triggerAlt {
		t.Errorf("lightbox image alt = %q, want the same alt as the thumbnail (%q)", imageAlt, triggerAlt)
	}

	// --- Zoom in once: 100% -> 150%. ---
	var zoomClass, zoomLabel string
	if err := browserrun.Run(ctx,
		webtest.ClickWhenStill(".peart-evidence-zoom-in"),
		chromedp.AttributeValue(".peart-evidence-lightbox-image", "class", &zoomClass, nil, chromedp.ByQuery),
		chromedp.Text(".peart-evidence-zoom-level", &zoomLabel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (zoom in once): %v", err)
	}
	if !strings.Contains(zoomClass, "peart-evidence-lightbox-image--zoom-150") {
		t.Errorf("lightbox image class = %q after one zoom-in step, want it to contain --zoom-150", zoomClass)
	}
	if strings.TrimSpace(zoomLabel) != "150%" {
		t.Errorf("zoom level label = %q after one zoom-in step, want \"150%%\"", strings.TrimSpace(zoomLabel))
	}

	// --- Zoom in to the top: 150% -> 200%, then the zoom-in button disables. ---
	var zoomInDisabled bool
	if err := browserrun.Run(ctx,
		webtest.ClickWhenStill(".peart-evidence-zoom-in"),
		chromedp.AttributeValue(".peart-evidence-lightbox-image", "class", &zoomClass, nil, chromedp.ByQuery),
		chromedp.Text(".peart-evidence-zoom-level", &zoomLabel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (zoom in to top): %v", err)
	}
	if !strings.Contains(zoomClass, "peart-evidence-lightbox-image--zoom-200") {
		t.Errorf("lightbox image class = %q after two zoom-in steps, want it to contain --zoom-200", zoomClass)
	}
	if strings.TrimSpace(zoomLabel) != "200%" {
		t.Errorf("zoom level label = %q after two zoom-in steps, want \"200%%\"", strings.TrimSpace(zoomLabel))
	}
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`document.querySelector(".peart-evidence-zoom-in").disabled`, &zoomInDisabled),
	); err != nil {
		t.Fatalf("chromedp.Run (read zoom-in disabled state): %v", err)
	}
	if !zoomInDisabled {
		t.Error("zoom-in button is not disabled at the top zoom level (200%), want disabled")
	}

	// --- Escape closes the dialog and returns focus to the trigger. ---
	if err := browserrun.Run(ctx,
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotVisible(".peart-evidence-lightbox-image", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (escape): %v", err)
	}
	var focusedClass string
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`document.activeElement && document.activeElement.className`, &focusedClass),
	); err != nil {
		t.Fatalf("chromedp.Run (read focused element): %v", err)
	}
	if !strings.Contains(focusedClass, "peart-evidence-zoom-trigger") {
		t.Errorf("focused element's class after Escape = %q, want it to contain peart-evidence-zoom-trigger", focusedClass)
	}

	watcher.Assert(t)
}

// TestEvidenceLightboxFitsPhoneViewport is U-09's own "target 390px, no horizontal overflow" rule
// (docs/implementation-plan.md's U-09 requirement, already enforced elsewhere in this package)
// applied to the lightbox: at phone width the dialog's own mobile override
// (web/portal/components.css, width: 100vw) must render inside the viewport, not past its right
// edge. Content-box sizing (this codebase declares no global box-sizing: border-box reset) adds
// the dialog's own padding and border on top of that 100vw, which is exactly what pushed the
// Close button off-screen before .peart-evidence-lightbox picked up its own box-sizing: border-box.
func TestEvidenceLightboxFitsPhoneViewport(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(390, 844),
		LoginViaUI(app.BaseURL(), app.Demo.TenantA.Email, app.Demo.TenantA.Password),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.TenantA.PublishedFindingID),
		chromedp.WaitVisible(".peart-evidence-zoom-trigger", chromedp.ByQuery),
		webtest.ClickWhenStill(".peart-evidence-zoom-trigger"),
		chromedp.WaitVisible(".peart-evidence-lightbox-image", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open lightbox at phone width): %v", err)
	}

	var rightEdge float64
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`document.querySelector(".peart-evidence-lightbox").getBoundingClientRect().right`, &rightEdge),
	); err != nil {
		t.Fatalf("chromedp.Run (measure dialog bounding rect): %v", err)
	}
	if rightEdge > 390 {
		t.Errorf("lightbox dialog right edge = %.1fpx at a 390px viewport, want <= 390 (no horizontal overflow)", rightEdge)
	}

	watcher.Assert(t)
}
