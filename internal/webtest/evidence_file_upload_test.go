// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
)

// TestEvidenceFileUploadInFindingEditorOverBrowser is task A11Y-EVIDENCE-FILE's own end-to-end proof
// for the accessible path, finding-editor.js's own copy: chromedp.SetUploadFiles on the hidden
// #evidence-file-input fires its own @change handler directly, the same signal a keyboard/screen
// reader user's real file-picker choice would fire -- no click on the visible button, which would
// only ever open a native OS dialog chromedp cannot drive. sampleAvatarPNGFile (user_avatar_test.go)
// is reused as-is rather than adding a second near-identical fixture helper or a new corpus file.
func TestEvidenceFileUploadInFindingEditorOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	evidenceFile := sampleAvatarPNGFile(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	findingID := app.Demo.FindingID[domain.SeverityHigh]
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitReady("#evidence-file-input", chromedp.ByQuery),
		chromedp.SetUploadFiles("#evidence-file-input", []string{evidenceFile}, chromedp.ByQuery),
		// A file chosen through the picker reaches the same peart-evidence-annotator.uploadFile the
		// paste path calls, which opens the canvas on the freshly uploaded item directly -- the same
		// behavior TestEvidenceThumbnailShowsInlineOverBrowser (evidence_test.go) already confirms for
		// paste, closed here the same way: back to the item list without saving an annotation.
		chromedp.WaitVisible(".peart-evidence-canvas", chromedp.ByQuery),
		ClickWhenStill(".peart-evidence-canvas-actions button.peart-button--secondary"),
		chromedp.WaitNotPresent(".peart-evidence-canvas", chromedp.ByQuery),
		chromedp.WaitVisible(".peart-evidence-thumb", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)
}

// TestEvidenceFileUploadInFindingCreateOverBrowser mirrors the test above for finding-create.js's
// own copy of the accessible path, before any draft finding exists yet -- the branch of
// _uploadEvidenceFile that has to create the finding first (_ensureDraftFinding), matching
// TestFindingCreateEvidencePasteInActionsRowAndAnnotationBelowRecommendation's own paste-based proof
// of the same "no draft yet" branch, just through the file input instead of a synthesized paste
// event.
func TestEvidenceFileUploadInFindingCreateOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	evidenceFile := sampleAvatarPNGFile(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingCreate(),
		chromedp.WaitReady("peart-finding-create #evidence-file-input-create", chromedp.ByQuery),
		chromedp.SetUploadFiles("peart-finding-create #evidence-file-input-create", []string{evidenceFile}, chromedp.ByQuery),
		chromedp.WaitVisible("peart-finding-create .peart-evidence-thumb", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)
}
