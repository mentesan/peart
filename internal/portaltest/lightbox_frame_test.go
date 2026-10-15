// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webtest"
)

// sizedPNG is a solid image of the given pixel dimensions. The frame test needs evidence whose
// proportions disagree loudly -- one wide and short, one tall and narrow, one small -- because a
// frame that follows its content only betrays itself when the content changes shape.
func sizedPNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 51, G: 102, B: 153, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic("portaltest: encode sized png: " + err.Error())
	}
	return buf.Bytes()
}

// imageSpec is one piece of evidence to seed: a caption and the shape of its picture.
type imageSpec struct {
	caption string
	w, h    int
}

// publishFindingWithSizedImages is publishFindingWithImages with control over each image's
// dimensions. Raw SQL for the same reason its sibling records: no exported store method creates an
// evidence or evidence_rendition row.
func publishFindingWithSizedImages(t *testing.T, app *App, engagementID, title string, specs []imageSpec) string {
	t.Helper()
	ctx := context.Background()

	assets, err := app.Store.ListAssets(ctx, engagementID)
	if err != nil || len(assets) == 0 {
		t.Fatalf("ListAssets(%s) = %v, %v; the seeded engagement must have one", engagementID, assets, err)
	}
	f, err := app.Store.CreateFinding(ctx, engagementID, store.FindingInput{
		AssetID: assets[0].ID, Title: title, Class: domain.FindingClassVulnerability,
		Severity:             domain.SeverityMedium,
		ExecutiveSummary:     "Resumo.",
		TechnicalDescription: "Descrição.",
		Recommendation:       "Recomendação.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding(%s): %v", title, err)
	}
	if _, err := app.Store.Publish(ctx, engagementID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish(%s): %v", title, err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for i, spec := range specs {
		data := sizedPNG(spec.w, spec.h)
		evidenceID := fmt.Sprintf("%s-evidence-%d", f.ID, i)
		renditionID := fmt.Sprintf("%s-rendition-%d", f.ID, i)
		storagePath := renditionID + "-file"
		if err := os.WriteFile(filepath.Join(app.RenditionRoot, storagePath), data, 0o600); err != nil {
			t.Fatalf("write rendition file %d: %v", i, err)
		}
		if _, err := app.DB.ExecContext(ctx, `
			INSERT INTO evidence (
				id, engagement_id, finding_id, retest_id, kind, mime, original_filename,
				storage_path, size_bytes, sha256, caption, position, created_at
			) VALUES (?, ?, ?, NULL, 'image', 'image/png', 'evidence.png', ?, ?, 'x', ?, ?, ?)`,
			evidenceID, engagementID, f.ID, evidenceID+"-original", len(data), spec.caption, i, now,
		); err != nil {
			t.Fatalf("insert evidence %d: %v", i, err)
		}
		if _, err := app.DB.ExecContext(ctx, `
			INSERT INTO evidence_rendition (
				id, evidence_id, storage_path, size_bytes, sha256, enc_scheme, shapes_hash, created_at
			) VALUES (?, ?, ?, ?, 'x', 'none', 'x', ?)`,
			renditionID, evidenceID, storagePath, len(data), now,
		); err != nil {
			t.Fatalf("insert evidence_rendition %d: %v", i, err)
		}
	}
	return f.ID
}

// dialogBox is the lightbox frame as the screen draws it.
type dialogBox struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// dialogBoxExpr measures the dialog itself, not the image inside it.
const dialogBoxExpr = `(() => {
	const r = document.querySelector(".peart-evidence-lightbox").getBoundingClientRect();
	return {width: Math.round(r.width * 100) / 100, height: Math.round(r.height * 100) / 100};
})()`

// TestPortalLightboxFrameDoesNotFollowTheImage is criterion 6. Walking a series used to resize the
// dialog on every step, because both the box and its viewport carried maximum heights and a maximum
// follows its content. Three images of deliberately clashing proportions, measured in one session on
// one open dialog, so the only thing differing between the readings is which image is showing.
func TestPortalLightboxFrameDoesNotFollowTheImage(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA
	specs := []imageSpec{
		{caption: "Larga e baixa", w: 1200, h: 200},
		{caption: "Alta e estreita", w: 200, h: 1200},
		{caption: "Pequena", w: 48, h: 48},
	}
	findingID := publishFindingWithSizedImages(t, app, tenant.EngagementID, "Evidências de formatos diferentes", specs)

	ctx, watcher := newBrowserContext(t)

	boxes := make([]dialogBox, len(specs))
	actions := []chromedp.Action{
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL() + "/finding.html?id=" + findingID),
		webtest.WaitFor("the finding's three evidence thumbnails", `(() => {
			const t = document.querySelectorAll(".peart-evidence-zoom-trigger");
			return {done: t.length === 3, seen: {thumbnails: t.length}};
		})()`),
		webtest.ClickWhenStill(".peart-evidence-list li:nth-child(1) .peart-evidence-zoom-trigger"),
		chromedp.WaitVisible(".peart-evidence-lightbox-image", chromedp.ByQuery),
	}
	for i := range specs {
		i := i
		if i > 0 {
			actions = append(actions,
				webtest.ClickWhenStill(".peart-evidence-next"),
				webtest.WaitFor(fmt.Sprintf("image %d to be showing", i), fmt.Sprintf(`(() => {
					const src = document.querySelector(".peart-evidence-lightbox-image")
						?.getAttribute("src") ?? "";
					return {done: src.includes("-rendition-%d"), seen: {src}};
				})()`, i)),
			)
		}
		// The image has to have arrived before the frame is measured: a box that follows its content
		// is the right size only while the content is still missing, so measuring early would report
		// a fixed frame on a broken one.
		actions = append(actions,
			imageArrivedExpr(".peart-evidence-lightbox-image", fmt.Sprintf("evidence image %d", i)),
			chromedp.Evaluate(dialogBoxExpr, &boxes[i]),
		)
	}
	if err := browserrun.Run(ctx, actions...); err != nil {
		t.Fatalf("chromedp.Run (walk three differently shaped images): %v", err)
	}

	for i, b := range boxes {
		if b.Width != boxes[0].Width || b.Height != boxes[0].Height {
			t.Errorf("the lightbox frame measures %.2fx%.2f on %q and %.2fx%.2f on %q. The frame must"+
				" be the same for every image in a collection: one that follows the picture resizes"+
				" under the reader on every step, and the controls they are clicking move with it",
				boxes[0].Width, boxes[0].Height, specs[0].caption, b.Width, b.Height, specs[i].caption)
		}
	}
	t.Logf("frame across three shapes: %.2fx%.2f, %.2fx%.2f, %.2fx%.2f",
		boxes[0].Width, boxes[0].Height, boxes[1].Width, boxes[1].Height, boxes[2].Width, boxes[2].Height)
	watcher.Assert(t)
}

// TestPortalLightboxZoomStillReachesTheWholeImage is criterion 7. A fixed frame is only an
// improvement if the image inside it is still fully reachable: at the top zoom level the viewport
// has to scroll, and a frame that pinned the box while clipping the picture would trade one defect
// for a worse one.
func TestPortalLightboxZoomStillReachesTheWholeImage(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA
	findingID := publishFindingWithSizedImages(t, app, tenant.EngagementID, "Evidência para ampliar",
		[]imageSpec{{caption: "Larga e alta", w: 1400, h: 1000}})

	ctx, watcher := newBrowserContext(t)

	var scrollW, scrollH, clientW, clientH float64
	var imageClass string
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-evidence-zoom-trigger", chromedp.ByQuery),
		webtest.ClickWhenStill(".peart-evidence-zoom-trigger"),
		chromedp.WaitVisible(".peart-evidence-lightbox-image", chromedp.ByQuery),
		imageArrivedExpr(".peart-evidence-lightbox-image", "the lightbox image"),

		// 100 -> 150 -> 200, the two steps the existing zoom test already walks.
		webtest.ClickWhenStill(".peart-evidence-zoom-in"),
		webtest.ClickWhenStill(".peart-evidence-zoom-in"),
		webtest.WaitFor("the zoom to reach 200%", `(() => {
			const cls = document.querySelector(".peart-evidence-lightbox-image")?.className ?? "";
			return {done: cls.includes("--zoom-200"), seen: {cls}};
		})()`),
		chromedp.AttributeValue(".peart-evidence-lightbox-image", "class", &imageClass, nil, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-evidence-lightbox-viewport").scrollWidth`, &scrollW),
		chromedp.Evaluate(`document.querySelector(".peart-evidence-lightbox-viewport").scrollHeight`, &scrollH),
		chromedp.Evaluate(`document.querySelector(".peart-evidence-lightbox-viewport").clientWidth`, &clientW),
		chromedp.Evaluate(`document.querySelector(".peart-evidence-lightbox-viewport").clientHeight`, &clientH),
	); err != nil {
		t.Fatalf("chromedp.Run (zoom to the top): %v", err)
	}

	if scrollH <= clientH && scrollW <= clientW {
		t.Errorf("at 200%% the viewport scrolls %.0fx%.0f inside a visible %.0fx%.0f: nothing is"+
			" reachable by scrolling, so the part of the image outside the frame cannot be seen at"+
			" all, and a fixed frame that clips the evidence is worse than one that resizes",
			scrollW, scrollH, clientW, clientH)
	}
	t.Logf("at 200%%: scrollable %.0fx%.0f inside visible %.0fx%.0f (class %q)",
		scrollW, scrollH, clientW, clientH, imageClass)
	watcher.Assert(t)
}

// TestPortalLightboxFillsThePhoneViewport is criterion 8's own half. The phone block gives the
// dialog the whole screen, and the fixed height added for criterion 6 sits in the block above it:
// a height that leaked past the media query would leave a 90vh card on a phone instead of a
// full-screen one, which is the sort of regression that only shows up on the device.
func TestPortalLightboxFillsThePhoneViewport(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA
	findingID := publishFindingWithSizedImages(t, app, tenant.EngagementID, "Evidência no telefone",
		[]imageSpec{{caption: "Larga e baixa", w: 1200, h: 200}})

	ctx, watcher := newBrowserContext(t)

	const phoneW, phoneH = 390, 844
	var box dialogBox
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(phoneW, phoneH),
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-evidence-zoom-trigger", chromedp.ByQuery),
		webtest.ClickWhenStill(".peart-evidence-zoom-trigger"),
		chromedp.WaitVisible(".peart-evidence-lightbox-image", chromedp.ByQuery),
		imageArrivedExpr(".peart-evidence-lightbox-image", "the lightbox image"),
		chromedp.Evaluate(dialogBoxExpr, &box),
	); err != nil {
		t.Fatalf("chromedp.Run (open the lightbox at phone width): %v", err)
	}

	if box.Width != phoneW || box.Height != phoneH {
		t.Errorf("at a %dx%d viewport the lightbox measures %.2fx%.2f, want the whole screen. The"+
			" phone block hands this dialog the entire viewport, and a height from the desktop block"+
			" reaching past it would leave a floating card on the one surface a client is likeliest"+
			" to open on a phone", phoneW, phoneH, box.Width, box.Height)
	}
	t.Logf("frame at %dx%d: %.2fx%.2f", phoneW, phoneH, box.Width, box.Height)
	watcher.Assert(t)
}
