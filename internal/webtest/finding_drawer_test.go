// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestFindingDeepLinkOpensDrawerOnTheRightFinding is task FINAL-3b's own required proof that
// converging the two editor frames did not cost the deep link its meaning: /finding.html?id=... is
// still the address of one specific finding, and it must open that finding -- not a list, not the
// last one edited -- with the editor ready.
//
// The page mounts the same peart-finding-drawer the list mounts, so this also proves the shared
// component works when it is the whole page rather than an overlay on a table.
func TestFindingDeepLinkOpensDrawerOnTheRightFinding(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

	want, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// The heading of the editor's own read-only view, not an input: a deep link opens the finding, it
	// does not claim the edit lock, so the form appears only after Edit -- exactly as finding.html
	// behaved before the drawer, which is the behaviour this task was not allowed to change.
	//
	// Read from .peart-finding-title-row, not the bare h2, since task EDITOR-ADJUST-4: the id used to
	// be printed into the same h2 as the title ("id — title"); it is now its own chip
	// (.peart-finding-id-chip) beside a title-only h2, the same split heading is used for
	// editing (task EDITOR-ADJUST-4's own required proof, that both ids-in-one-place and the two
	// modes sharing one heading language are correct). The row's own combined text still carries
	// both, which is all this test is actually about.
	var headingInDrawer string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(
			`dialog.peart-drawer--finding[open] peart-finding-editor .peart-finding-title-row`, chromedp.ByQuery,
		),
		chromedp.Text(
			`dialog.peart-drawer--finding[open] peart-finding-editor .peart-finding-title-row`,
			&headingInDrawer, chromedp.ByQuery,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(headingInDrawer, want.Title) || !strings.Contains(headingInDrawer, want.DisplayID) {
		t.Errorf("heading in the drawer = %q, want the deep-linked finding's own %q / %q",
			headingInDrawer, want.DisplayID, want.Title)
	}
}

// TestFindingDrawerChildDialogEscapeKeepsDrawerOpen is what the drawer's own doc comment claims and
// therefore has to be proven: the dialogs the editor opens from inside the drawer -- here the publish
// dialog -- are modal dialogs stacked on top of a modal dialog, and the browser's top layer must give
// Escape to the newest one only. A single Escape closing both would throw away whatever was being
// edited underneath, which is exactly the failure a drawer-inside-drawer arrangement invites.
func TestFindingDrawerChildDialogEscapeKeepsDrawerOpen(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var drawerStillOpen bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingID),
		chromedp.WaitVisible(`dialog.peart-drawer--finding[open] peart-finding-editor`, chromedp.ByQuery),
		ClickWhenStill(".peart-finding-publish-trigger"),
		chromedp.WaitVisible(".peart-finding-publish-dialog[open]", chromedp.ByQuery),
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotPresent(".peart-finding-publish-dialog[open]", chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector("dialog.peart-drawer--finding[open]")`, &drawerStillOpen),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !drawerStillOpen {
		t.Error("Escape closed the finding drawer along with the publish dialog it was meant to close")
	}

	// And a second Escape, with nothing stacked on top any more, does close the drawer itself.
	var drawerOpenAfterSecondEscape bool
	if err := browserrun.Run(ctx,
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotPresent(`dialog.peart-drawer--finding[open]`, chromedp.ByQuery),
		chromedp.Evaluate(`!!document.querySelector("dialog.peart-drawer--finding[open]")`, &drawerOpenAfterSecondEscape),
	); err != nil {
		t.Fatalf("chromedp.Run (second escape): %v", err)
	}
	if drawerOpenAfterSecondEscape {
		t.Error("Escape did not close the finding drawer once nothing was stacked on top of it")
	}
}
