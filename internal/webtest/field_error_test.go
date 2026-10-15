// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestFindingEditorFieldErrorLinksAriaInvalidAndDescribedbyToInput is task A11Y-FIELD-ERRORS's own
// required proof: a real server-side per-field validation error (remediation_due_days must not be
// negative, internal/httpapi/finding.go) must reach the input itself, not just render a visible
// <span> next to it -- aria-invalid="true" and aria-describedby pointing at that span's own id are
// what let a screen reader announce both "this field is invalid" and the specific reason, which a
// sighted-only visual proximity does not provide on its own (WCAG 3.3.1). Checked before the error
// too, on the freshly opened editor: neither attribute may be present at all (removed via lit's own
// `nothing`, not merely emptied), or a screen reader would announce every clean field as invalid.
func TestFindingEditorFieldErrorLinksAriaInvalidAndDescribedbyToInput(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["critical"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const inputSel = `input[name="remediation_due_days"]`
	errorID := "field-error-" + findingID + "-remediation_due_days"

	var invalidBefore, describedbyBefore string
	var hadInvalidBefore, hadDescribedbyBefore bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(inputSel, chromedp.ByQuery),
		chromedp.AttributeValue(inputSel, "aria-invalid", &invalidBefore, &hadInvalidBefore, chromedp.ByQuery),
		chromedp.AttributeValue(inputSel, "aria-describedby", &describedbyBefore, &hadDescribedbyBefore, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open editor): %v", err)
	}
	if hadInvalidBefore {
		t.Errorf("aria-invalid present before any error = %q, want the attribute absent entirely", invalidBefore)
	}
	if hadDescribedbyBefore {
		t.Errorf("aria-describedby present before any error = %q, want the attribute absent entirely", describedbyBefore)
	}

	var invalidAfter, describedbyAfter, spanID, spanText string
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`(() => {
			const input = document.querySelector('input[name="remediation_due_days"]');
			input.value = "-1";
			input.dispatchEvent(new Event("input", { bubbles: true }));
		})()`, nil),
		ClickWhenStill(".peart-finding-save"),
		chromedp.WaitVisible("#"+errorID, chromedp.ByQuery),
		chromedp.AttributeValue(inputSel, "aria-invalid", &invalidAfter, nil, chromedp.ByQuery),
		chromedp.AttributeValue(inputSel, "aria-describedby", &describedbyAfter, nil, chromedp.ByQuery),
		chromedp.AttributeValue("#"+errorID, "id", &spanID, nil, chromedp.ByQuery),
		chromedp.Text("#"+errorID, &spanText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (trigger validation error): %v", err)
	}
	if invalidAfter != "true" {
		t.Errorf("aria-invalid after a rejected save = %q, want %q", invalidAfter, "true")
	}
	if describedbyAfter != errorID {
		t.Errorf("aria-describedby after a rejected save = %q, want %q (the visible error span's own id)",
			describedbyAfter, errorID)
	}
	if spanID != errorID {
		t.Errorf("error span id = %q, want %q", spanID, errorID)
	}
	if spanText == "" {
		t.Error("error span text is empty, want the server's own validation message")
	}
	watcher.Assert(t)
}
