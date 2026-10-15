// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
)

// inputFromFinding rebuilds a store.FindingInput from f's own current values, so a test can change
// exactly one field through UpdateFinding without having to restate every other one -- the same
// "PATCH merges onto the current record" shape internal/httpapi/finding.go's own findingPatch.applyTo
// implements for the real route, done here directly against the store for a test that wants to set
// up state without going through the browser first.
func inputFromFinding(f store.Finding) store.FindingInput {
	return store.FindingInput{
		AssetID: f.AssetID, Title: f.Title, Class: f.Class, Severity: f.Severity,
		SeverityAdjusted:      f.SeverityAdjusted,
		SeverityAdjustReason:  f.SeverityAdjustReason,
		SeverityAdjustedBy:    f.SeverityAdjustedBy,
		SeverityAdjustedAt:    f.SeverityAdjustedAt,
		CVSSVector:            f.CVSSVector,
		CVSSScore:             f.CVSSScore,
		Disposition:           f.Disposition,
		DispositionReason:     f.DispositionReason,
		DispositionBy:         f.DispositionBy,
		DispositionAt:         f.DispositionAt,
		RemediationDueDays:    f.RemediationDueDays,
		ExecutiveSummary:      f.ExecutiveSummary,
		TechnicalDescription:  f.TechnicalDescription,
		Recommendation:        f.Recommendation,
		DefenseNote:           f.DefenseNote,
		DeepeningImpact:       f.DeepeningImpact,
		ChainNote:             f.ChainNote,
		ExploitationSteps:     f.ExploitationSteps,
		ReproductionChecklist: f.ReproductionChecklist,
		ObjectionDraft:        f.ObjectionDraft,
		PresentationNotes:     f.PresentationNotes,
		OriginTestCaseID:      f.OriginTestCaseID,
		Mappings:              f.Mappings,
	}
}

// TestFindingPublishDialogShowsIrreversibleWarningAndClosesOnCancel is Fase 23's own required proof
// for the dialog rework: before confirming, the pentester must see the warning that a published
// finding can no longer be deleted (nothing in the interface said so before this), and backing out
// via Dismiss must neither publish anything nor leave the dialog open.
func TestFindingPublishDialogShowsIrreversibleWarningAndClosesOnCancel(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var warningText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-publish-trigger", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-publish-trigger"),
		chromedp.WaitVisible(".peart-finding-publish-warning", chromedp.ByQuery),
		chromedp.Text(".peart-finding-publish-warning", &warningText, chromedp.ByQuery),
		// The Dismiss button inside the pre-publish view (not .peart-finding-publish-result's own,
		// which only exists after a real publish): backs out without ever clicking
		// .peart-finding-publish-button.
		ClickWhenStill(".peart-finding-publish-dialog-actions .peart-button--secondary"),
		chromedp.WaitNotPresent(".peart-finding-publish-dialog[open]", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(warningText, "can no longer be deleted") {
		t.Errorf("publish dialog warning = %q, want it to name the delete restriction", warningText)
	}

	after, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if after.PublishedRevisionID != nil {
		t.Error("finding has a published_revision_id after only opening and cancelling the publish dialog")
	}
}

// TestFindingPublishUnchangedSecondTimeReportsNoNewRevision covers docs/ux-flows.md section 5's
// "publicar sem alteração de conteúdo não cria revisão e informa isso ao usuário": publishing twice
// with nothing changed between the two must not pretend a second revision exists.
//
// The route to that screen changed with task THE-PUBLISH-CONTROL-KNOWS-THE-STATE, and the test
// changed with it rather than the behaviour: the control now refuses to open on a finding the
// client already has unchanged, so clicking publish twice in a row no longer reaches the dialog at
// all. What still reaches it, and is the case this actually happens in now, is an evidence write
// between the two: it marks the finding as carrying changes (task THE-EVIDENCE-COUNTS-AS-A-CHANGE)
// because the renditions the client gets are regenerated on publish, while the snapshot hash
// Publish compares does not move, so the second publish legitimately reports no new revision.
func TestFindingPublishUnchangedSecondTimeReportsNoNewRevision(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["info"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var firstResultText, secondResultText string
	// Named steps (task GATE-RUN-SHOWS-ITS-TIMES): this sequence publishes twice, and every red it has
	// produced was the whole run expiring, which said nothing about which of the two got stuck.
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the finding", chromedp.Navigate(app.BaseURL() + "/finding.html?id=" + findingID)},
		Step{"the publish trigger is there",
			chromedp.WaitVisible(".peart-finding-publish-trigger", chromedp.ByQuery)},
		Step{"open the publish dialog", ClickWhenStill(".peart-finding-publish-trigger")},
		Step{"the dialog offers publishing",
			chromedp.WaitVisible(".peart-finding-publish-button", chromedp.ByQuery)},
		Step{"publish", ClickWhenStill(".peart-finding-publish-button")},
		Step{"the first result arrives", chromedp.WaitVisible(".peart-finding-publish-result", chromedp.ByQuery)},
		Step{"read the first result",
			chromedp.Text(".peart-finding-publish-result", &firstResultText, chromedp.ByQuery)},
		Step{"dismiss the dialog", ClickWhenStill(".peart-finding-publish-result .peart-button")},
		Step{"the dialog closes",
			chromedp.WaitNotPresent(".peart-finding-publish-dialog[open]", chromedp.ByQuery)},
		Step{"evidence changes, so there is something to publish and the snapshot still has not moved",
			chromedp.ActionFunc(func(context.Context) error {
				app.SeedEvidence(t, findingID, "second-pass.png", 12, 9)
				return nil
			})},
		Step{"reload so the control sees the state that write created",
			chromedp.Reload()},
		Step{"the publish trigger offers again",
			WaitFor("the publish control to offer publishing again", `((() => {
				const button = document.querySelector(".peart-finding-publish-trigger");
				const seen = { present: !!button, inert: button?.disabled };
				return { done: !!button && button.disabled === false, seen };
			})())`)},
		Step{"open the publish dialog again",
			ClickWhenStill(".peart-finding-publish-trigger")},
		Step{"the dialog offers publishing again",
			chromedp.WaitVisible(".peart-finding-publish-button", chromedp.ByQuery)},
		Step{"publish the unchanged finding", ClickWhenStill(".peart-finding-publish-button")},
		Step{"the second result arrives", chromedp.WaitVisible(".peart-finding-publish-result", chromedp.ByQuery)},
		Step{"read the second result",
			chromedp.Text(".peart-finding-publish-result", &secondResultText, chromedp.ByQuery)},
	)

	if !strings.Contains(firstResultText, "Revision 1 published") {
		t.Errorf("first publish result = %q, want it to report revision 1", firstResultText)
	}
	if !strings.Contains(secondResultText, "No content change") {
		t.Errorf("second (no-op) publish result = %q, want the unchanged message", secondResultText)
	}

	f, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if f.PublishedRevisionID == nil {
		t.Fatal("finding has no published_revision_id after publishing")
	}
	revs, err := app.Store.ListFindingRevisions(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("ListFindingRevisions: %v", err)
	}
	if len(revs) != 1 {
		t.Errorf("revision count after an unchanged second publish = %d, want 1", len(revs))
	}
	watcher.Assert(t)
}

// TestFindingPublishAfterEditShowsChangedFieldsList is the plan's own acceptance line: "campos
// alterados exibidos após publicar." A first publish establishes a baseline (server-side, so the
// UI is not what is under test here); changing the title afterward and publishing again must list
// title's own label among the changed fields.
func TestFindingPublishAfterEditShowsChangedFieldsList(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]
	ctx := context.Background()

	if _, err := app.Store.Publish(ctx, app.Demo.EngagementID, findingID, "", nil); err != nil {
		t.Fatalf("initial Publish: %v", err)
	}
	current, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	changed := inputFromFinding(current)
	changed.Title = "Título alterado diretamente no banco"
	if _, err := app.Store.UpdateFinding(ctx, app.Demo.EngagementID, findingID, changed); err != nil {
		t.Fatalf("UpdateFinding: %v", err)
	}

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	var resultText string
	if err := browserrun.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-publish-trigger", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-publish-trigger"),
		chromedp.WaitVisible(".peart-finding-publish-button", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-publish-button"),
		chromedp.WaitVisible(".peart-finding-publish-result", chromedp.ByQuery),
		chromedp.Text(".peart-finding-publish-result", &resultText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(resultText, "Revision 2 published") {
		t.Errorf("publish result = %q, want it to report revision 2", resultText)
	}
	if !strings.Contains(resultText, "Title") {
		t.Errorf("publish result = %q, want the changed-fields list to include Title", resultText)
	}
	watcher.Assert(t)
}

// TestFindingPublishMissingRequiredFieldShowsError covers docs/ux-flows.md section 5's own error
// case: publishing with a required field empty is refused, names what is missing, and creates no
// revision -- the previous one, if any, stays exactly as it was.
func TestFindingPublishMissingRequiredFieldShowsError(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]
	ctx := context.Background()

	current, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	incomplete := inputFromFinding(current)
	incomplete.Recommendation = ""
	if _, err := app.Store.UpdateFinding(ctx, app.Demo.EngagementID, findingID, incomplete); err != nil {
		t.Fatalf("UpdateFinding: %v", err)
	}

	browserCtx, cancel := newBrowserContext(context.Background())
	defer cancel()
	browserCtx, cancel = context.WithTimeout(browserCtx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(browserCtx, t)

	var errorText string
	var highlightedFields []string
	if err := browserrun.Run(browserCtx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(".peart-finding-publish-trigger", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-publish-trigger"),
		chromedp.WaitVisible(".peart-finding-publish-button", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-publish-button"),
		chromedp.WaitVisible(".peart-finding-publish-error", chromedp.ByQuery),
		chromedp.Text(".peart-finding-publish-error", &errorText, chromedp.ByQuery),
		// peart-publish-incomplete (finding-publish.js's own doc comment): the sibling
		// <peart-finding-editor>, already on this page, must react by switching itself into edit
		// mode and highlighting the field this same error just named -- reported directly as
		// leaving no direct path from "here is what's wrong" to actually fixing it.
		chromedp.WaitVisible("peart-finding-editor .peart-field--highlight", chromedp.ByQuery),
		chromedp.Evaluate(`Array.from(document.querySelectorAll("peart-finding-editor .peart-field--highlight"))
			.map((el) => el.querySelector("textarea, input")?.name)`, &highlightedFields),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(errorText, "recommendation") {
		t.Errorf("publish error = %q, want it to name the missing recommendation field", errorText)
	}
	if len(highlightedFields) != 1 || highlightedFields[0] != "recommendation" {
		t.Errorf("highlighted fields = %v, want exactly [\"recommendation\"]", highlightedFields)
	}

	after, err := app.Store.GetFinding(ctx, app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if after.PublishedRevisionID != nil {
		t.Error("finding has a published_revision_id after a publish that should have been refused")
	}
	watcher.Assert(t)
}
