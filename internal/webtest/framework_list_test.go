// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/framework"
	"github.com/mentesan/peart/internal/store"
)

// frameworkTableContainsTextExpr is a chromedp.Poll predicate: true once peart-framework-list's own
// card list <tbody> text contains want. Scoped to table.peart-table--card specifically, not the
// detail drawer's own inner test-cases table, the same reasoning frameworkRowButtonExpr already
// documents (framework_derive_test.go).
func frameworkTableContainsTextExpr(want string) string {
	return fmt.Sprintf(
		`document.querySelector("peart-framework-list table.peart-table--card tbody")?.textContent.includes(%q)`, want,
	)
}

// TestFrameworkListShowsCardsAndBadgesOverBrowser is task FRAMEWORKS-RESTYLE-1's own required proof
// for the list half: the list renders as a card table (.peart-table--card, house pattern), and each
// row's own provenance badges (derived/adopted) reflect fields the list DTO already carries --
// derived_from_id and is_adopted -- with no dedicated request of their own.
func TestFrameworkListShowsCardsAndBadgesOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	source, err := app.Store.CreateFramework(ctx, &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: "badge-source", Version: "1.0", Locale: "en",
		Name: "Badge Source Framework",
		Categories: []framework.Category{
			{Code: "CAT1", Name: "Category One", Tests: []framework.TestCase{{Code: "T1", Title: "First test"}}},
		},
	}, false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	derived, err := app.Store.DeriveFramework(ctx, source.ID, "badge-derived", "1.0", "en")
	if err != nil {
		t.Fatalf("DeriveFramework: %v", err)
	}
	// DeriveFramework itself always keeps the source's own name (store.loadFrameworkAsCatalogue
	// copies it verbatim); the real POST /frameworks/{id}/derive route follows up with
	// UpdateFramework to apply the operator's own name, deriveFrameworkHandler's own documented
	// reason (internal/httpapi/framework.go) -- mirrored here so the two rows are distinguishable.
	derived, err = app.Store.UpdateFramework(ctx, derived.ID, store.FrameworkUpdateInput{
		Name: "Badge Derived Framework", Description: derived.Description,
	})
	if err != nil {
		t.Fatalf("UpdateFramework (rename derived copy): %v", err)
	}
	if _, err := app.DB.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`,
		app.Demo.EngagementID, source.ID,
	); err != nil {
		t.Fatalf("adopt source framework: %v", err)
	}

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	var tableHTML string
	if err := browserrun.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		chromedp.WaitVisible(`peart-framework-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(frameworkTableContainsTextExpr(derived.Name), nil),
		chromedp.OuterHTML(`peart-framework-list table.peart-table--card`, &tableHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !strings.Contains(tableHTML, "peart-table--card") {
		t.Errorf("framework list is not a card table (.peart-table--card):\n%s", tableHTML)
	}

	rowHTMLExpr := func(rowText string) string {
		return fmt.Sprintf(`Array.from(document.querySelectorAll("peart-framework-list table.peart-table--card tbody tr"))
			.find((tr) => tr.textContent.includes(%q))?.outerHTML`, rowText)
	}
	var sourceRowHTML, derivedRowHTML string
	if err := browserrun.Run(cctx,
		chromedp.Evaluate(rowHTMLExpr(source.Name), &sourceRowHTML),
		chromedp.Evaluate(rowHTMLExpr(derived.Name), &derivedRowHTML),
	); err != nil {
		t.Fatalf("chromedp.Run (read rows): %v", err)
	}
	if !strings.Contains(sourceRowHTML, "Adopted") {
		t.Errorf("adopted source framework's own row has no Adopted badge:\n%s", sourceRowHTML)
	}
	if strings.Contains(derivedRowHTML, "Adopted") {
		t.Errorf("derived framework's own row (not adopted by any engagement) has an Adopted badge:\n%s", derivedRowHTML)
	}
	if !strings.Contains(derivedRowHTML, "Derived") {
		t.Errorf("derived framework's own row has no Derived badge:\n%s", derivedRowHTML)
	}
}

// TestFrameworkDetailDrawerOverBrowser proves the read-only drawer half: opening a row's own "View"
// resolves that framework's own test cases fresh on open -- not before, and not from a previous
// row's own cache -- shows its metadata, and the browser's native <dialog> behaviour (accessible
// name, Escape-to-close) is asserted rather than merely trusted, the same reasoning
// TestMethodologyDetailDrawerOverBrowser (methodology_list_test.go) and
// TestLibraryDrawerAccessibleNameAndEscapeOverBrowser (library_test.go) already established.
func TestFrameworkDetailDrawerOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	fw, err := app.Store.CreateFramework(ctx, &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: "drawer-detail", Version: "2.0", Locale: "en",
		Name: "Drawer Detail Framework", Description: "A framework with a description to show.",
		Categories: []framework.Category{
			{Code: "CAT1", Name: "Category One", Tests: []framework.TestCase{{Code: "T1", Title: "First test"}}},
		},
	}, false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	var accessibleName, drawerHTML string
	if err := browserrun.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		chromedp.WaitVisible(`peart-framework-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(frameworkTableContainsTextExpr(fw.Name), nil),
		// The drawer's own dialog is always present in the DOM, closed, before any row is opened --
		// proving it is not [open] yet is what makes the later WaitVisible on [open] a real
		// assertion of _openDetail's own effect, not a selector that was already satisfied.
		chromedp.WaitNotPresent(frameworkDrawerSel, chromedp.ByQuery),
		clickFrameworkRowButton(fw.Name, "View"),
		chromedp.WaitVisible(frameworkDrawerSel, chromedp.ByQuery),
		// Test cases resolve fresh on open, asynchronously -- polling for T1 to appear is what
		// proves _openDetail actually awaited _loadTestCases rather than showing a stale/empty body.
		chromedp.Poll(fmt.Sprintf(`document.querySelector(%q)?.textContent.includes("T1")`, frameworkDrawerSel), nil),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const dialog = document.querySelector(%q);
			const labelId = dialog.getAttribute("aria-labelledby");
			return labelId ? (document.getElementById(labelId)?.textContent ?? "").trim() : "";
		})()`, frameworkDrawerSel), &accessibleName),
		chromedp.OuterHTML(frameworkDrawerSel, &drawerHTML, chromedp.ByQuery),
		chromedp.KeyEvent(kb.Escape),
		chromedp.WaitNotPresent(frameworkDrawerSel, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if accessibleName != fw.Name {
		t.Errorf("drawer accessible name = %q, want the framework's own name %q", accessibleName, fw.Name)
	}
	if !strings.Contains(drawerHTML, fw.Description) {
		t.Errorf("detail drawer does not show the framework's own description %q:\n%s", fw.Description, drawerHTML)
	}
	if !strings.Contains(drawerHTML, "T1") {
		t.Errorf("detail drawer does not show the framework's own test case code %q:\n%s", "T1", drawerHTML)
	}
}

// TestFrameworkDetailDrawerReadOnlyForNonAdminOverBrowser proves the negative half for a
// non-admin (pentester) session: the list still shows and the drawer still opens read-only, but
// none of the admin-only actions (Edit, Derive a copy, New category, New test case) are offered --
// the same "hidden, not merely refused" guarantee TestFrameworkContentEditingHiddenWhenAdopted
// already proves for an adopted framework, here proven for role instead of adoption state.
func TestFrameworkDetailDrawerReadOnlyForNonAdminOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	fw, err := app.Store.CreateFramework(ctx, &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: "non-admin-view", Version: "1.0", Locale: "en",
		Name: "Non Admin View Framework",
		Categories: []framework.Category{
			{Code: "CAT1", Name: "Category One", Tests: []framework.TestCase{{Code: "T1", Title: "First test"}}},
		},
	}, false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	if app.Demo.Pentester.Role != domain.UserRolePentester {
		t.Fatalf("Demo.Pentester's own role = %q, want %q -- this test needs a real non-admin session",
			app.Demo.Pentester.Role, domain.UserRolePentester)
	}

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	var drawerHTML string
	if err := browserrun.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Pentester),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		chromedp.WaitVisible(`peart-framework-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(frameworkTableContainsTextExpr(fw.Name), nil),
		clickFrameworkRowButton(fw.Name, "View"),
		chromedp.WaitVisible(frameworkDrawerSel, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(`document.querySelector(%q)?.textContent.includes("T1")`, frameworkDrawerSel), nil),
		chromedp.OuterHTML(frameworkDrawerSel, &drawerHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if strings.Contains(drawerHTML, ">Edit<") {
		t.Errorf("non-admin drawer offers an Edit button:\n%s", drawerHTML)
	}
	if strings.Contains(drawerHTML, "Derive a copy") {
		t.Errorf("non-admin drawer offers a Derive a copy button:\n%s", drawerHTML)
	}
	if strings.Contains(drawerHTML, "New category") || strings.Contains(drawerHTML, "New test case") {
		t.Errorf("non-admin drawer offers content-editing forms:\n%s", drawerHTML)
	}
}
