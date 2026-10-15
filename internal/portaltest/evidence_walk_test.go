// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webtest"
)

// publishFindingWithImages adds a published finding carrying one image evidence per caption, in the
// order given: the portal reads evidence ORDER BY e.position (internal/portal/read.go), so position
// is what decides which image is first on screen and therefore what "1 of 3" means.
//
// The captions differ from each other on purpose. Walking is only provable if the images are
// distinguishable, and the caption is the one thing that travels with the image from a different
// place than the src does -- the src comes from the rendition id, the caption from the evidence
// row. A test that only read the src would pass while the caption stayed behind, which is the
// likeliest defect here.
//
// Raw SQL for the evidence and rendition rows, and real bytes on disk under RenditionRoot, for the
// reason seed.go's own insertRawRenditionFile records: no exported store method creates either row
// today. That helper is not reused because it hardcodes one caption and position 0.
func publishFindingWithImages(t *testing.T, app *App, engagementID, title string, captions []string) string {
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
	data := fixturePNG()
	for i, caption := range captions {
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
			evidenceID, engagementID, f.ID, evidenceID+"-original", len(data), caption, i, now,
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

// findingEvidenceTrigger selects a thumbnail of the finding's own evidence, never of a retest's.
//
// finding-detail.js renders the same _renderEvidence block twice over: once for the finding and once
// per retest, each call handed its own array. So a page carries several independent series, and the
// lightbox walks the one whose thumbnail was activated -- which is right, because a retest's proof
// is a different set of screenshots taken on a different date. A selector that ignored the
// distinction would count them as one series and make "1 of 2" a claim about two unrelated things.
const findingEvidenceTrigger = "peart-finding-detail > .peart-evidence-list .peart-evidence-zoom-trigger"

// findingThumbnailCountExpr counts only that first block, for the same reason.
const findingThumbnailCountExpr = `document.querySelectorAll(
	"peart-finding-detail > .peart-evidence-list .peart-evidence-zoom-trigger").length`

// shownEvidence is what the lightbox is showing, read off the screen rather than off the component.
// A step that moves _index and leaves the DOM alone is precisely the defect worth catching, and
// reading the component's own state would call that a success.
type shownEvidence struct {
	Src      string `json:"src"`
	Alt      string `json:"alt"`
	Counter  string `json:"counter"`
	PrevOff  bool   `json:"prevOff"`
	NextOff  bool   `json:"nextOff"`
	Zoom     string `json:"zoom"`
	HasWalk  bool   `json:"hasWalk"`
	WalkSeen int    `json:"walkSeen"`
	// FocusStuck is true when the focus sits on a disabled control. Such an element receives no
	// events at all, so the reading is "the keyboard is dead from here", stated directly instead of
	// inferred from a key press that may or may not have lost the race to the re-render.
	FocusStuck bool `json:"focusStuck"`
}

// readShownExpr reads all of it in one evaluation, so every field describes the same instant.
const readShownExpr = `(() => {
	const img = document.querySelector(".peart-evidence-lightbox-image");
	const walk = document.querySelector(".peart-evidence-walk");
	return {
		src: img ? img.getAttribute("src") : "",
		alt: img ? img.getAttribute("alt") : "",
		counter: document.querySelector(".peart-evidence-position")?.textContent.trim() ?? "",
		prevOff: document.querySelector(".peart-evidence-previous")?.disabled ?? false,
		nextOff: document.querySelector(".peart-evidence-next")?.disabled ?? false,
		zoom: document.querySelector(".peart-evidence-zoom-level")?.textContent.trim() ?? "",
		hasWalk: walk !== null,
		walkSeen: document.querySelectorAll(".peart-evidence-walk").length,
		focusStuck: document.activeElement instanceof HTMLButtonElement && document.activeElement.disabled,
	};
})()`

// counterShape matches the position counter without depending on the interface language: the
// catalogue says "{n} de {total}" in pt-BR and "{n} of {total}" in en, and asserting either literal
// string would make this test fail on a locale change that broke nothing. The two numbers are the
// contract; the word between them is the translator's.
var counterShape = regexp.MustCompile(`^(\d+)\D+(\d+)$`)

// assertCounter fails unless the counter reads position n of total.
func assertCounter(t *testing.T, got string, n, total int, where string) {
	t.Helper()
	m := counterShape.FindStringSubmatch(got)
	want := fmt.Sprintf("%d of %d (in some language)", n, total)
	if m == nil {
		t.Errorf("%s: the position counter reads %q, want %s. Without it the reader has no way to"+
			" know there is more evidence than the one image in front of them", where, got, want)
		return
	}
	if m[1] != fmt.Sprint(n) || m[2] != fmt.Sprint(total) {
		t.Errorf("%s: the position counter reads %q, want %s", where, got, want)
	}
}

// assertShowing fails unless both the image and the caption that describes it are the expected
// one's. Both, always, in the same check: src and alt reach the lightbox from different places (the
// rendition id and the evidence row's caption), so asserting only the src after a step passes even
// when the caption stayed behind on the previous image. That is the likeliest defect of a hurried
// implementation, and it is the one that quietly mislabels evidence in front of a client.
func assertShowing(t *testing.T, got shownEvidence, wantSrcPart, wantAlt, where string) {
	t.Helper()
	if !strings.Contains(got.Src, wantSrcPart) {
		t.Errorf("%s: the image on screen is %q, want the one whose URL contains %q",
			where, got.Src, wantSrcPart)
	}
	if got.Alt != wantAlt {
		t.Errorf("%s: the image is described as %q, want %q. The caption comes from a different place"+
			" than the src, so it can be left behind by a step that moved the image correctly, and a"+
			" reader would be told the wrong thing about the right screenshot", where, got.Alt, wantAlt)
	}
}

// TestPortalLightboxWalksTheEvidence is criteria 1 through 5 of task
// THE-LIGHTBOX-WALKS-THE-EVIDENCE-OF-THE-FINDING. A finding routinely carries several screenshots,
// and the lightbox opened on exactly one: reading the second meant closing, finding the next
// thumbnail, opening it again, and losing the zoom every time -- friction on the one screen whose
// whole purpose is looking at proof.
func TestPortalLightboxWalksTheEvidence(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA
	captions := []string{"Primeira captura", "Segunda captura", "Terceira captura"}
	findingID := publishFindingWithImages(t, app, tenant.EngagementID, "Achado com três capturas", captions)

	browserCtx, watcher := newBrowserContext(t)

	// Opened on the middle thumbnail, not the first: an implementation that ignores the index and
	// always opens at 0 would pass every later assertion of a test that started at the beginning,
	// and it would show the reader a different screenshot from the one they activated.
	var shown shownEvidence
	if err := browserrun.Run(browserCtx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		webtest.WaitFor("the finding's three evidence thumbnails", `(() => {
			const t = document.querySelectorAll(".peart-evidence-zoom-trigger");
			return {done: t.length === 3, seen: {thumbnails: t.length}};
		})()`),
		webtest.ClickWhenStill(".peart-evidence-list li:nth-child(2) .peart-evidence-zoom-trigger"),
		chromedp.WaitVisible(".peart-evidence-lightbox-image", chromedp.ByQuery),
		chromedp.Evaluate(readShownExpr, &shown),
	); err != nil {
		t.Fatalf("chromedp.Run (open the lightbox on the second thumbnail): %v", err)
	}

	// --- Criterion 1: it opens where it was told to, and the controls are there. ---
	assertShowing(t, shown, "-rendition-1", captions[1], "opened on the second thumbnail")
	assertCounter(t, shown.Counter, 2, 3, "opened on the second thumbnail")
	if !shown.HasWalk {
		t.Fatal("no navigation control in a lightbox opened on a finding with three images: the reader" +
			" has to close the dialog and find the next thumbnail, which is the whole defect")
	}
	if shown.PrevOff || shown.NextOff {
		t.Errorf("in the middle of three images, previous disabled = %v and next disabled = %v; want"+
			" both usable", shown.PrevOff, shown.NextOff)
	}

	// --- Criterion 2: stepping forward moves the image and the caption together. ---
	if err := browserrun.Run(browserCtx,
		webtest.ClickWhenStill(".peart-evidence-next"),
		webtest.WaitFor("the third image to be showing", `(() => {
			const src = document.querySelector(".peart-evidence-lightbox-image")?.getAttribute("src") ?? "";
			return {done: src.includes("-rendition-2"), seen: {src}};
		})()`),
		chromedp.Evaluate(readShownExpr, &shown),
	); err != nil {
		t.Fatalf("chromedp.Run (step to the next image): %v", err)
	}
	assertShowing(t, shown, "-rendition-2", captions[2], "after stepping forward")
	assertCounter(t, shown.Counter, 3, 3, "after stepping forward")

	// --- Criterion 3: it stops at the end, and the control that would do nothing says so. ---
	if !shown.NextOff {
		t.Error("on the last of three images the next control is still enabled: either it wraps around" +
			" to the first, which makes a series unreadable as a series, or it is a control that does" +
			" nothing and gives no sign of it")
	}

	// Stepping back twice reaches the first image; the second of those two clicks is also the proof
	// that the backward direction moves, not just the forward one.
	if err := browserrun.Run(browserCtx,
		webtest.ClickWhenStill(".peart-evidence-previous"),
		webtest.ClickWhenStill(".peart-evidence-previous"),
		webtest.WaitFor("the first image to be showing", `(() => {
			const src = document.querySelector(".peart-evidence-lightbox-image")?.getAttribute("src") ?? "";
			return {done: src.includes("-rendition-0"), seen: {src}};
		})()`),
		chromedp.Evaluate(readShownExpr, &shown),
	); err != nil {
		t.Fatalf("chromedp.Run (step back to the first image): %v", err)
	}
	assertShowing(t, shown, "-rendition-0", captions[0], "after stepping back to the first")
	assertCounter(t, shown.Counter, 1, 3, "after stepping back to the first")
	if !shown.PrevOff {
		t.Error("on the first of three images the previous control is still enabled, want disabled at" +
			" the end of travel, the same convention the zoom buttons beside it already use")
	}
	// Reaching an end is the ordinary way to finish reading a series, and the control that took you
	// there disables under your finger. A disabled button keeps the focus in Chrome and receives no
	// events at all, so leaving it there ends the keyboard: no arrows, and no Escape out of a modal.
	// Stated as a fact about the focus rather than inferred from a key press, because a key press
	// races the re-render and reports this real defect only about two runs in five.
	if shown.FocusStuck {
		t.Error("after stepping to the first image the focus is on a disabled control: it receives no" +
			" events, so the arrows and Escape are dead and a keyboard reader is shut inside the dialog")
	}

	// --- Criterion 4: the arrow keys walk it too, without leaving the keyboard. ---
	if err := browserrun.Run(browserCtx,
		chromedp.KeyEvent(kb.ArrowRight),
		webtest.WaitFor("the arrow key to move to the second image", `(() => {
			const src = document.querySelector(".peart-evidence-lightbox-image")?.getAttribute("src") ?? "";
			return {done: src.includes("-rendition-1"), seen: {src}};
		})()`),
		chromedp.Evaluate(readShownExpr, &shown),
	); err != nil {
		t.Fatalf("chromedp.Run (ArrowRight): %v", err)
	}
	assertShowing(t, shown, "-rendition-1", captions[1], "after ArrowRight")
	assertCounter(t, shown.Counter, 2, 3, "after ArrowRight")

	if err := browserrun.Run(browserCtx,
		chromedp.KeyEvent(kb.ArrowLeft),
		webtest.WaitFor("the arrow key to move back to the first image", `(() => {
			const src = document.querySelector(".peart-evidence-lightbox-image")?.getAttribute("src") ?? "";
			return {done: src.includes("-rendition-0"), seen: {src}};
		})()`),
		chromedp.Evaluate(readShownExpr, &shown),
	); err != nil {
		t.Fatalf("chromedp.Run (ArrowLeft): %v", err)
	}
	assertShowing(t, shown, "-rendition-0", captions[0], "after ArrowLeft")

	// A key press has no disabled attribute to stop it: the arrows reach _step even at the ends,
	// where the buttons cannot be clicked at all. So the end of travel is asserted from the keyboard
	// too -- stepping past the first image would leave the viewer on an item that does not exist and
	// the reader looking at a blank frame.
	//
	// Probed by pressing past the end and then stepping forward once, rather than by pausing and
	// looking: a correct implementation does nothing at all here, and "nothing happened" cannot be
	// waited for, only slept through. If the press had moved to -1, this forward step would land back
	// on the first image instead of the second, and the wait below says which it saw.
	//
	// This is also where the keyboard has to survive the control disabling under it: the focus is on
	// the previous button, which the step just disabled, and a disabled button receives no events at
	// all. Both presses would go nowhere without evidence-lightbox.js's own _keepFocusReachable.
	if err := browserrun.Run(browserCtx,
		// The press waits for the button to be disabled first. Without the wait the trap below is a
		// race between the re-render and the key, and the test reported it in about three runs out of
		// five -- which is how a real defect gets filed as a flake and lived with.
		webtest.WaitFor("the previous control to be disabled before pressing past it", `(() => {
			const b = document.querySelector(".peart-evidence-previous");
			return {done: b !== null && b.disabled, seen: {disabled: b ? b.disabled : "no button"}};
		})()`),
		chromedp.KeyEvent(kb.ArrowLeft),
		chromedp.KeyEvent(kb.ArrowRight),
		webtest.WaitFor("one step forward from the first image, after a press past its start", `(() => {
			const src = document.querySelector(".peart-evidence-lightbox-image")?.getAttribute("src") ?? "";
			return {done: src.includes("-rendition-1"), seen: {src}};
		})()`),
		chromedp.Evaluate(readShownExpr, &shown),
	); err != nil {
		t.Fatalf("chromedp.Run (ArrowLeft on the first image, then ArrowRight): %v", err)
	}
	assertShowing(t, shown, "-rendition-1", captions[1], "after pressing past the start and stepping forward")
	assertCounter(t, shown.Counter, 2, 3, "after pressing past the start and stepping forward")

	// --- Criterion 5: the zoom does not carry over to the next image. ---
	if err := browserrun.Run(browserCtx,
		webtest.ClickWhenStill(".peart-evidence-zoom-in"),
		webtest.WaitFor("the zoom to reach 150%", `(() => {
			const cls = document.querySelector(".peart-evidence-lightbox-image")?.className ?? "";
			return {done: cls.includes("--zoom-150"), seen: {cls}};
		})()`),
		webtest.ClickWhenStill(".peart-evidence-next"),
		webtest.WaitFor("the third image to be showing after the zoom", `(() => {
			const src = document.querySelector(".peart-evidence-lightbox-image")?.getAttribute("src") ?? "";
			return {done: src.includes("-rendition-2"), seen: {src}};
		})()`),
		chromedp.Evaluate(readShownExpr, &shown),
	); err != nil {
		t.Fatalf("chromedp.Run (zoom in, then step): %v", err)
	}
	var imageClass string
	if err := browserrun.Run(browserCtx,
		chromedp.AttributeValue(".peart-evidence-lightbox-image", "class", &imageClass, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read the image class after stepping): %v", err)
	}
	if !strings.Contains(imageClass, "--zoom-100") {
		t.Errorf("after stepping from an image zoomed to 150%%, the next one's class is %q, want"+
			" --zoom-100: two screenshots rarely share dimensions, so a carried-over zoom opens the"+
			" next one cropped without anyone having asked for that", imageClass)
	}
	if shown.Zoom != "100%" {
		t.Errorf("the zoom label reads %q after stepping, want \"100%%\"; a label that disagrees with"+
			" the image is worse than either being wrong alone", shown.Zoom)
	}

	// Escape still closes and still returns focus to the trigger that opened the dialog: the walk
	// added a keydown handler to the same <dialog>, and swallowing Escape there would strand a
	// keyboard reader inside a modal.
	if err := browserrun.Run(browserCtx,
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotVisible(".peart-evidence-lightbox-image", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (escape closes the dialog): %v", err)
	}
	var focusedClass string
	if err := browserrun.Run(browserCtx,
		chromedp.Evaluate(`document.activeElement && document.activeElement.className`, &focusedClass),
	); err != nil {
		t.Fatalf("chromedp.Run (read the focused element): %v", err)
	}
	if !strings.Contains(focusedClass, "peart-evidence-zoom-trigger") {
		t.Errorf("after Escape the focus is on %q, want the trigger that opened the lightbox: adding a"+
			" keydown handler to the dialog must not cost a keyboard reader their way out", focusedClass)
	}

	watcher.Assert(t)
}

// TestPortalLightboxShowsNoWalkForASingleEvidence is criterion 6. A disabled pair of arrows over
// "1 of 1" is an interface describing itself instead of the evidence: it offers a journey that does
// not exist and spends toolbar width saying so. The seeded finding carries exactly one image, which
// is also the common case.
func TestPortalLightboxShowsNoWalkForASingleEvidence(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	var shown shownEvidence
	var thumbnails int
	browserCtx, watcher := newBrowserContext(t)
	if err := browserrun.Run(browserCtx,
		LoginViaUI(app.BaseURL(), tenant.Email, tenant.Password),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+tenant.PublishedFindingID),
		chromedp.WaitVisible(findingEvidenceTrigger, chromedp.ByQuery),
		chromedp.Evaluate(findingThumbnailCountExpr, &thumbnails),
		webtest.ClickWhenStill(findingEvidenceTrigger),
		chromedp.WaitVisible(".peart-evidence-lightbox-image", chromedp.ByQuery),
		chromedp.Evaluate(readShownExpr, &shown),
	); err != nil {
		t.Fatalf("chromedp.Run (open the lightbox on the only evidence): %v", err)
	}

	// The absence below is only worth anything if there was exactly one image to begin with: an
	// absence over an empty list is satisfied by nothing having loaded at all.
	if thumbnails != 1 {
		t.Fatalf("the finding's own evidence block shows %d thumbnails, want exactly 1; with any other"+
			" number the assertion below proves nothing about a single-evidence finding", thumbnails)
	}
	if shown.HasWalk {
		t.Errorf("a lightbox opened on a finding with one image still renders the navigation control"+
			" (%d of them): with nowhere to go, a disabled pair of arrows describes the interface"+
			" rather than the evidence", shown.WalkSeen)
	}
	if shown.Counter != "" {
		t.Errorf("a lightbox opened on a finding with one image reads %q; there is no position to"+
			" report when there is only one", shown.Counter)
	}

	watcher.Assert(t)
}
