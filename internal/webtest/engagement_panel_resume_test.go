// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// mustCreateEngagementWithFindings creates an engagement of the given status, with one finding per
// entry of severities (asset created only when severities is non-empty), through app.Store directly
// -- the same store-level fixture shortcut internal/store/engagement_test.go's own mustCreateFinding
// takes, since driving the create form through the browser for every fixture engagement these tests
// need would only slow the test down without exercising anything this file's own tests do not
// already cover elsewhere.
func mustCreateEngagementWithFindings(
	t *testing.T, app *App, title string, status domain.EngagementStatus, severities []domain.Severity,
) store.Engagement {
	t.Helper()
	ctx := context.Background()
	e, err := app.Store.CreateEngagement(ctx, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: title, Status: status,
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	if len(severities) == 0 {
		return e
	}
	asset, err := app.Store.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Asset", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	for _, sev := range severities {
		if _, err := app.Store.CreateFinding(ctx, e.ID, store.FindingInput{
			AssetID: asset.ID, Title: "Finding", Severity: sev,
		}, nil); err != nil {
			t.Fatalf("CreateFinding: %v", err)
		}
	}
	return e
}

// containsAll reports whether s contains every one of subs.
func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}

// TestPainelResumeStripFollowsLastVisitedEngagementOverBrowser is task PAINEL's own required proof
// for the resume strip: it reuses nav-state.js's own lastEngagementId() -- the identical mechanism
// the Cockpit nav item already uses (TestNavCockpitItemOpensLastVisitedEngagementOverBrowser) --
// rather than an automatic "most recently active engagement" pick (PeartEngagementPanel's own
// former UI-05b resume card, retired along with that element): visiting a per-engagement page first
// is what makes the strip appear at all, and it shows the engagement that page named, not whichever
// one happens to have the most recent finding activity.
func TestPainelResumeStripFollowsLastVisitedEngagementOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const resumedTitle = "Engajamento visitado"
	const untouchedTitle = "Engajamento com mais atividade, mas nunca visitado"

	resumed := mustCreateEngagementWithFindings(t, app, resumedTitle, domain.EngagementInProgress,
		[]domain.Severity{domain.SeverityLow})
	// untouched carries MORE recent finding activity than resumed, backdated far into the future --
	// proving the strip follows the visited id, never falling back to "whichever is most active"
	// the way the old, retired mechanism did.
	untouched := mustCreateEngagementWithFindings(t, app, untouchedTitle, domain.EngagementInProgress,
		[]domain.Severity{domain.SeverityCritical})
	setFindingsUpdatedAt(t, app, untouched.ID, "2099-01-01T00:00:00Z")

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var resumeStripVisibleBeforeVisit bool
	var resumeStripText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-portfolio-resume") !== null`, &resumeStripVisibleBeforeVisit),

		// findings.html?engagement=<id> is the same convention nav-state.js's own
		// rememberEngagementFromURL already reads for the Cockpit nav item.
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+resumed.ID),
		chromedp.WaitVisible(`peart-findings-list`, chromedp.ByQuery),
		// The visit is only a visit once the id has been written down, and WaitVisible above cannot
		// say that: <peart-findings-list> is in findings.html's own static markup (invariant 16), so it
		// matches within a few milliseconds, before any module has run. The write is
		// rememberEngagementFromURL() in nav-menu.js's own connectedCallback, which sits after
		// BaseElement's await of the string catalogue, a network round trip this test has no other
		// reason to wait for. Navigating away before it landed leaves nothing to resume, and the
		// failure then arrives sixty seconds later at the resume strip, naming a selector rather than
		// the step that was skipped -- the gate run of 28/11 is where that was measured. Asked through
		// nav-state.js's own accessor rather than localStorage.getItem with the key spelled again
		// here, so a renamed key moves the test with the product instead of silently passing.
		WaitFor("the visited engagement to have been written down", fmt.Sprintf(`(async () => {
			const { lastEngagementId } = await import("/js/nav-state.js");
			const remembered = lastEngagementId();
			return { done: remembered === %q, seen: { remembered } };
		})()`, resumed.ID)),

		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.peart-portfolio-resume`, chromedp.ByQuery),
		chromedp.Text(`.peart-portfolio-resume`, &resumeStripText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if resumeStripVisibleBeforeVisit {
		t.Error("resume strip visible before any engagement page was ever visited, want absent")
	}
	if !containsAll(resumeStripText, resumedTitle) {
		t.Errorf("resume strip text = %q, want it to contain %q (the visited engagement)", resumeStripText, resumedTitle)
	}
	if containsAll(resumeStripText, untouchedTitle) {
		t.Errorf(
			"resume strip text = %q, must not name %q: it was never visited, only more recently active",
			resumeStripText, untouchedTitle,
		)
	}
}

// TestPainelResumeCardShrinksBesideActionsColumnOverBrowser is task PAINEL-ADJUST-1's own required
// proof: the resume card no longer spans the row alone, with the scope filter and "+ Novo
// engajamento" in a page head above it (a heading that only ever repeated "Painel," the shell's own
// topbar label already names it once) -- both controls now sit in their own column beside the
// shrunk card, inside the same row.
func TestPainelResumeCardShrinksBesideActionsColumnOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	resumed := mustCreateEngagementWithFindings(t, app, "Engajamento visitado", domain.EngagementInProgress, nil)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var hasContentHeading, actionsInResumeRow bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		// findings.html?engagement=<id> is what makes the resume card actually appear (the same
		// convention TestPainelResumeStripFollowsLastVisitedEngagementOverBrowser, above, already
		// establishes), so this proof covers the row with both the card and the actions column
		// present together, not the degenerate case of the column alone.
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+resumed.ID),
		chromedp.WaitVisible(`peart-findings-list`, chromedp.ByQuery),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.peart-portfolio-resume`, chromedp.ByQuery),
		// No h2 anywhere in the dashboard's own light DOM: the duplicate "Painel" heading task
		// PAINEL-ADJUST-1 removes was this element's only one, and every other section here already
		// uses a different heading level for its own card title.
		chromedp.Evaluate(`document.querySelector("peart-portfolio-dashboard h2") === null`, &hasContentHeading),
		chromedp.Evaluate(
			`!!document.querySelector(".peart-portfolio-resume-row > .peart-portfolio-resume") && `+
				`!!document.querySelector(".peart-portfolio-resume-row > .peart-portfolio-actions")`,
			&actionsInResumeRow,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !hasContentHeading {
		t.Error("peart-portfolio-dashboard still renders an h2, want the duplicate \"Painel\" heading gone")
	}
	if !actionsInResumeRow {
		t.Error("the scope filter/\"+ Novo engajamento\" column is not a direct child of " +
			".peart-portfolio-resume-row alongside the resume card, want it beside the shrunk card, not a separate page head")
	}
}
