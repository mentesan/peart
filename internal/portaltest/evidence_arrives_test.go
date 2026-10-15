// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/webtest"
)

// imageArrivedExpr waits for one <img> to finish loading and reports whether it carries pixels.
//
// A browser tells the two apart without being asked which failure it was: an image that finished and
// failed has complete === true and naturalWidth === 0, and one that arrived has a width. That single
// reading fails for 404, for 500, for a Content-Security-Policy refusal and for a zero-byte file,
// which is the point -- the test does not have to know which, and it catches the ones nobody thought
// to write a case for.
//
// Waiting for complete rather than measuring straight away is not politeness: naturalWidth is 0 on an
// image still arriving, so a test that measured early would report the defect it exists to catch, on
// a healthy page, at whatever rate the machine happened to be slow. The wait prints what it saw so a
// give-up says which of the two states it was stuck in.
func imageArrivedExpr(selector, what string) chromedp.Action {
	return webtest.WaitFor(what+" to finish loading", fmt.Sprintf(`(() => {
		const img = document.querySelector(%q);
		if (!img) { return {done: false, seen: "no element matches %s"}; }
		return {
			done: img.complete,
			seen: {src: img.getAttribute("src"), complete: img.complete, naturalWidth: img.naturalWidth},
		};
	})()`, selector, selector))
}

// naturalWidthOf reads the width a loaded image reports. Zero means it finished and brought nothing.
func naturalWidthOf(selector string, out *int) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q)?.naturalWidth ?? -1`, selector), out)
}

// TestPortalEvidenceImageActuallyArrives is task THE-PORTAL-PROVES-THE-EVIDENCE-ARRIVES' own proof.
//
// The browser test for this screen read the thumbnail's src, opened the lightbox, read that src and
// compared the two. Two equal srcs is what it promised and what it delivered -- and two equally
// broken images satisfy it perfectly, which is what happened: the attribute was right in both places
// the whole time, while the screen showed three broken-image icons.
//
// So this asserts arrival, in both places, plus the status of the response that carries it. The
// width says it failed; the status says which family it failed in, so the next occurrence arrives
// diagnosed instead of becoming an investigation.
func TestPortalEvidenceImageActuallyArrives(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	var thumbWidth, lightboxWidth int
	var renditionStatus int
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), app.Demo.TenantA.Email, app.Demo.TenantA.Password),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.TenantA.PublishedFindingID),
		chromedp.WaitVisible(".peart-evidence-zoom-trigger img", chromedp.ByQuery),

		imageArrivedExpr(".peart-evidence-zoom-trigger img", "the evidence thumbnail"),
		naturalWidthOf(".peart-evidence-zoom-trigger img", &thumbWidth),

		// The status of the very request the thumbnail made, asked of the same URL the element
		// carries. The width alone says "it failed"; this says which family, which is the difference
		// between a diagnosis and an investigation.
		chromedp.Evaluate(`(async () => {
			const img = document.querySelector(".peart-evidence-zoom-trigger img");
			const res = await fetch(img.getAttribute("src"), {credentials: "same-origin"});
			return res.status;
		})()`, &renditionStatus, awaitPromise),
	); err != nil {
		t.Fatalf("chromedp.Run (load the finding and its thumbnail): %v", err)
	}

	if renditionStatus != 200 {
		t.Errorf("the rendition answered %d, want 200: the image on screen is whatever that response"+
			" was, and the status is what says which family the failure is in", renditionStatus)
	}
	if thumbWidth <= 0 {
		t.Errorf("the evidence thumbnail finished loading and carries no pixels (naturalWidth = %d):"+
			" the reader sees a broken image. The attribute being right is not the same as the image"+
			" arriving, which is exactly what this screen's older test could not tell apart", thumbWidth)
	}

	if err := browserrun.Run(ctx,
		webtest.ClickWhenStill(".peart-evidence-zoom-trigger"),
		chromedp.WaitVisible(".peart-evidence-lightbox-image", chromedp.ByQuery),
		imageArrivedExpr(".peart-evidence-lightbox-image", "the lightbox image"),
		naturalWidthOf(".peart-evidence-lightbox-image", &lightboxWidth),
	); err != nil {
		t.Fatalf("chromedp.Run (open the lightbox): %v", err)
	}

	if lightboxWidth <= 0 {
		t.Errorf("the lightbox image finished loading and carries no pixels (naturalWidth = %d)."+
			" It is a second load of the same URL, and proving it is the same image is not proving"+
			" it arrived", lightboxWidth)
	}
	watcher.Assert(t)
}
