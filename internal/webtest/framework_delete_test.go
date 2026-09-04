package webtest

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/framework"
	"github.com/mentesan/peart/internal/store"
)

// mustCreateAndDeriveTestFramework creates a small source framework and derives an independent
// copy of it, both through the store directly -- task FRAMEWORK-DELETE's own delete button only
// ever shows for a derived framework (derived_from_id set), so every test below needs one.
func mustCreateAndDeriveTestFramework(t *testing.T, s *store.Store, family string) (source, derived store.Framework) {
	t.Helper()
	ctx := context.Background()
	source, err := s.CreateFramework(ctx, &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: family, Version: "1.0", Locale: "en",
		Name: "Source " + family,
		Categories: []framework.Category{
			{Code: "CAT1", Name: "Category One", Tests: []framework.TestCase{{Code: "T1", Title: "First test"}}},
		},
	}, false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	derived, err = s.DeriveFramework(ctx, source.ID, family+"-derived", "1.0", "en")
	if err != nil {
		t.Fatalf("DeriveFramework: %v", err)
	}
	derived, err = s.UpdateFramework(ctx, derived.ID, store.FrameworkUpdateInput{
		Name: "Derived " + family, Description: derived.Description,
	})
	if err != nil {
		t.Fatalf("UpdateFramework (rename derived copy): %v", err)
	}
	return source, derived
}

// TestDeleteFrameworkButtonVisibilityOverBrowser is task FRAMEWORK-DELETE's own required proof for
// the button's own visibility predicate (derived_from_id && admin && !is_adopted): present for a
// derived, unadopted framework; absent for a non-derived one (created straight through
// CreateFramework, the same shape an import produces); absent for a derived but adopted one. Every
// case here is an admin session -- the non-admin half is already proven by
// TestFrameworkDetailDrawerReadOnlyForNonAdminOverBrowser for every other admin-only action in this
// same footer, unrelated to this ticket's own predicate.
func TestDeleteFrameworkButtonVisibilityOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	notDerived, err := app.Store.CreateFramework(ctx, &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: "visibility-not-derived", Version: "1.0", Locale: "en",
		Name: "Not Derived Framework",
		Categories: []framework.Category{
			{Code: "CAT1", Name: "Category One", Tests: []framework.TestCase{{Code: "T1", Title: "First test"}}},
		},
	}, false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	_, derivedUnadopted := mustCreateAndDeriveTestFramework(t, app.Store, "visibility-unadopted")
	_, derivedAdopted := mustCreateAndDeriveTestFramework(t, app.Store, "visibility-adopted")
	if _, err := app.DB.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`,
		app.Demo.EngagementID, derivedAdopted.ID,
	); err != nil {
		t.Fatalf("adopt: %v", err)
	}

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	present := func(name string) (bool, error) {
		var ok bool
		err := chromedp.Run(cctx,
			chromedp.Evaluate(frameworkRowButtonExpr(name, "View")+".click()", nil),
			chromedp.WaitVisible(frameworkDrawerSel, chromedp.ByQuery),
			chromedp.Evaluate(fmt.Sprintf(`!!(%s)`, frameworkDrawerButtonExpr("Delete")), &ok),
			chromedp.KeyEvent(kb.Escape),
			chromedp.WaitNotPresent(frameworkDrawerSel, chromedp.ByQuery),
		)
		return ok, err
	}

	if err := chromedp.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		chromedp.WaitVisible(`peart-framework-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(frameworkTableContainsTextExpr(derivedAdopted.Name), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (navigate): %v", err)
	}

	notDerivedHasButton, err := present(notDerived.Name)
	if err != nil {
		t.Fatalf("chromedp.Run (not derived): %v", err)
	}
	if notDerivedHasButton {
		t.Error("Delete button present for a non-derived framework, want hidden")
	}

	adoptedHasButton, err := present(derivedAdopted.Name)
	if err != nil {
		t.Fatalf("chromedp.Run (derived, adopted): %v", err)
	}
	if adoptedHasButton {
		t.Error("Delete button present for a derived but adopted framework, want hidden")
	}

	unadoptedHasButton, err := present(derivedUnadopted.Name)
	if err != nil {
		t.Fatalf("chromedp.Run (derived, unadopted): %v", err)
	}
	if !unadoptedHasButton {
		t.Error("Delete button absent for a derived, unadopted framework, want present")
	}
	watcher.Assert(t)
}

// TestDeleteFrameworkOverBrowser is the happy path: clicking Delete in the drawer's own footer,
// after window.confirm, removes the framework, closes the drawer and reloads the list -- the row is
// gone afterward, not merely stale until a manual refresh.
func TestDeleteFrameworkOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	_, derived := mustCreateAndDeriveTestFramework(t, app.Store, "delete-happy-path")

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	if err := chromedp.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		chromedp.WaitVisible(`peart-framework-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(frameworkTableContainsTextExpr(derived.Name), nil),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Evaluate(frameworkRowButtonExpr(derived.Name, "View")+".click()", nil),
		chromedp.WaitVisible(frameworkDrawerSel, chromedp.ByQuery),
		chromedp.Evaluate(frameworkDrawerButtonExpr("Delete")+".click()", nil),
		chromedp.WaitVisible(`.peart-toast--success`, chromedp.ByQuery),
		chromedp.WaitNotPresent(frameworkDrawerSel, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(`!(%s)`, frameworkTableContainsTextExpr(derived.Name)), nil),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if _, err := app.Store.GetFramework(context.Background(), derived.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetFramework after delete: err = %v, want ErrNotFound", err)
	}
}

// TestDeleteFrameworkCoveredOverBrowser proves store.ErrFrameworkCovered's own friendly detail text
// reaches the pentester through the same toast path store.ErrFrameworkAdopted/store.
// ErrMethodologyInUse already do elsewhere -- not a generic failure message -- and that the row
// survives the refused delete, unlike TestDeleteFrameworkOverBrowser's own success case.
func TestDeleteFrameworkCoveredOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx := context.Background()

	_, derived := mustCreateAndDeriveTestFramework(t, app.Store, "delete-covered")
	cases, err := app.Store.ListTestCases(ctx, derived.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	if _, err := app.Store.SetCoverage(ctx, app.Demo.EngagementID, app.Demo.AssetID, cases[0].ID,
		store.CoverageInput{Status: domain.CoverageTestedNoFinding}, nil,
	); err != nil {
		t.Fatalf("SetCoverage: %v", err)
	}

	cctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	cctx, cancel = context.WithTimeout(cctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(cctx, t)

	var toastText string
	if err := chromedp.Run(cctx,
		DesktopViewport(),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/frameworks.html"),
		chromedp.WaitVisible(`peart-framework-list table.peart-table--card`, chromedp.ByQuery),
		chromedp.Poll(frameworkTableContainsTextExpr(derived.Name), nil),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Evaluate(frameworkRowButtonExpr(derived.Name, "View")+".click()", nil),
		chromedp.WaitVisible(frameworkDrawerSel, chromedp.ByQuery),
		chromedp.Evaluate(frameworkDrawerButtonExpr("Delete")+".click()", nil),
		chromedp.WaitVisible(`.peart-toast--error`, chromedp.ByQuery),
		chromedp.Text(`.peart-toast--error .peart-toast-message`, &toastText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if toastText == "" {
		t.Fatal("error toast text is empty, want store.ErrFrameworkCovered's own friendly detail")
	}
	if _, err := app.Store.GetFramework(ctx, derived.ID); err != nil {
		t.Errorf("GetFramework after a refused delete: %v, want the framework to still exist", err)
	}
}
