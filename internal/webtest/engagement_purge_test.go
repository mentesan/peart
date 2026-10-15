// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
)

// TestEngagementDetailDangerZoneOverBrowser is task PURGE-UI's own end-to-end proof: a pentester
// never sees the danger zone at all; an admin sees it but the delete button stays disabled until
// the typed text matches the engagement's own code exactly; and confirming it reaches the real
// POST /engagements/{id}/purge (already covered at the HTTP layer by internal/httpapi/purge_test.go)
// navigates to the dashboard, where the purged engagement is gone from both the active table and
// the collapsed closed-engagements one.
func TestEngagementDetailDangerZoneOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	const title = "Engajamento para expurgo"
	target, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: title,
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	// A member, not just any pentester: docs/security.md section 3.4's own "quem não é membro não vê
	// o engajamento" would otherwise make this prove membership gating, not the admin-only purge
	// button's own gating, which is what this test is actually about.
	members := []string{app.Demo.Pentester.UserID}
	if _, err := app.Store.SetEngagementMembers(context.Background(), target.ID, members, nil); err != nil {
		t.Fatalf("SetEngagementMembers: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const dangerZoneSel = `.peart-danger-zone`
	const codeFieldSel = `#purge-confirm-code`
	const deleteButtonSel = `#purge-engagement-button`

	// A pentester never sees the danger zone: PurgeEngagementHandler is AdminOnly(), and
	// PeartEngagementDetail only renders it when _isAdmin (loaded async from GET /session). There is
	// no positive element to wait for on a page that is correctly not rendering it at all, so this
	// gives _loadSession a moment to resolve before reading the count.
	var dangerZoneCountForPentester int
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Pentester),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+target.ID),
		// The danger zone lives in the settings drawer now (task ENGAGEMENT-DASH-1), so this has to
		// open it before counting: a pentester who never opens it would trivially see zero of them,
		// which would make this pass for a reason that has nothing to do with the role check.
		OpenEngagementSettings(),
		chromedp.Sleep(300*time.Millisecond),
		chromedp.Evaluate(fmt.Sprintf(`document.querySelectorAll(%q).length`, dangerZoneSel), &dangerZoneCountForPentester),
	); err != nil {
		t.Fatalf("chromedp.Run (pentester view): %v", err)
	}
	if dangerZoneCountForPentester != 0 {
		t.Errorf("pentester sees %d danger zone element(s), want 0", dangerZoneCountForPentester)
	}

	// Admin view: the zone renders (after the same async _loadSession resolves), the button starts
	// disabled, typing the wrong code leaves it disabled, and only the real code enables it.
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+target.ID),
		OpenEngagementSettings(),
		chromedp.Poll(fmt.Sprintf(`document.querySelector(%q) !== null`, dangerZoneSel), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (admin sees danger zone): %v", err)
	}

	var disabledBeforeTyping bool
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).disabled`, deleteButtonSel), &disabledBeforeTyping),
	); err != nil {
		t.Fatalf("chromedp.Run (read initial disabled state): %v", err)
	}
	if !disabledBeforeTyping {
		t.Error("delete button is enabled before anything is typed, want disabled")
	}

	var disabledAfterWrongCode bool
	if err := browserrun.Run(ctx,
		setInputValue(codeFieldSel, "WRONG-CODE"),
		chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).disabled`, deleteButtonSel), &disabledAfterWrongCode),
	); err != nil {
		t.Fatalf("chromedp.Run (type wrong code): %v", err)
	}
	if !disabledAfterWrongCode {
		t.Error("delete button is enabled after a wrong code, want disabled")
	}

	var disabledAfterRealCode string
	if err := browserrun.Run(ctx,
		setInputValue(codeFieldSel, target.Code),
		chromedp.Evaluate(fmt.Sprintf(`String(document.querySelector(%q).disabled)`, deleteButtonSel), &disabledAfterRealCode),
	); err != nil {
		t.Fatalf("chromedp.Run (type real code): %v", err)
	}
	if disabledAfterRealCode != "false" {
		t.Fatalf("delete button disabled = %s after the real code, want enabled", disabledAfterRealCode)
	}

	var urlAfterPurge string
	if err := browserrun.Run(ctx,
		ClickWhenStill(deleteButtonSel),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		chromedp.Location(&urlAfterPurge),
	); err != nil {
		t.Fatalf("chromedp.Run (confirm purge): %v", err)
	}
	if urlAfterPurge != app.BaseURL()+"/" {
		t.Errorf("url after purge = %q, want the dashboard root", urlAfterPurge)
	}

	// The Painel's own engagements list excludes closed engagements outright (task PAINEL: "ativos"
	// means status != closed, no separate collapsed section for anything else) -- a purged
	// engagement, which no longer exists at all, is covered by the same single check.
	var engagementsCardText string
	if err := browserrun.Run(ctx,
		chromedp.Text(`.peart-portfolio-engagements-card`, &engagementsCardText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read engagements card): %v", err)
	}
	if containsAll(engagementsCardText, title) {
		t.Errorf("engagements card = %q, must not contain the purged engagement %q", engagementsCardText, title)
	}

	if _, err := app.Store.GetEngagement(context.Background(), target.ID); err == nil {
		t.Error("GetEngagement still finds the purged engagement, want it gone")
	}

	watcher.Assert(t)
}
