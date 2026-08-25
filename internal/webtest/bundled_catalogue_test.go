package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// TestImportBundledCatalogueOverBrowser is task 12.2's own end-to-end proof: catalogs/ ships three
// real, already-tested catalogue files, embedded into the binary (catalogs.FS), but nothing in the
// interface ever reached GET/POST /frameworks/bundled before this task -- the file upload form
// (task 11.3) is a different, still-working path that needs a file on the caller's own machine
// first.
func TestImportBundledCatalogueOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`a[href="/methodologies.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	// No framework has been imported into this fresh server yet, so the installation's own roster
	// starts in the "empty" list-state, not a <table>: the only <table> on the page at this point is
	// the bundled-catalogues-to-import section.
	const bundledName = "PEART Web Baseline"
	var pageText string
	if err := chromedp.Run(ctx,
		chromedp.Click(".app-nav-toggle", chromedp.ByQuery),
		chromedp.Click(`a[href="/methodologies.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-framework-list table`, chromedp.ByQuery),
		chromedp.Text(`peart-framework-list`, &pageText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (navigate to methodologies): %v", err)
	}
	if !strings.Contains(pageText, bundledName) {
		t.Fatalf("bundled catalogues section does not list %q:\n%s", bundledName, pageText)
	}

	if err := chromedp.Run(ctx,
		chromedp.Evaluate(bundledImportButtonExpr(bundledName)+".click()", nil),
		// A second <table> appearing is the installation's own roster switching from the "empty"
		// list-state to real rows -- proof the import actually landed, not only that the button was
		// clicked.
		chromedp.Poll(`document.querySelectorAll("peart-framework-list table").length >= 2`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (import bundled catalogue): %v", err)
	}

	var rosterText string
	if err := chromedp.Run(ctx,
		chromedp.Text(`peart-framework-list`, &rosterText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (read roster): %v", err)
	}
	if !strings.Contains(rosterText, "1.0") {
		t.Errorf("page does not show the imported catalogue's own version:\n%s", rosterText)
	}

	watcher.Assert(t)
}

// TestExpandFrameworkShowsTestCasesOverBrowser is task 14.5's own end-to-end proof:
// GET /frameworks/{id}/test-cases existed, tested, since the same task that built the framework
// catalogue itself, with no screen ever calling it. Imports the same bundled catalogue
// TestImportBundledCatalogueOverBrowser does, then expands its own roster row and confirms a real
// test case from peart-web-baseline-1.0-en.yaml (PWB-RECON-01) actually renders.
func TestExpandFrameworkShowsTestCasesOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	const bundledName = "PEART Web Baseline"
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`a[href="/methodologies.html"]`, chromedp.ByQuery),
		chromedp.Click(".app-nav-toggle", chromedp.ByQuery),
		chromedp.Click(`a[href="/methodologies.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-framework-list table`, chromedp.ByQuery),
		chromedp.Evaluate(bundledImportButtonExpr(bundledName)+".click()", nil),
		chromedp.Poll(`document.querySelectorAll("peart-framework-list table").length >= 2`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (login, navigate, import): %v", err)
	}

	const wantCode = "PWB-RECON-01"
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(frameworkExpandButtonExpr(bundledName)+".click()", nil),
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector("peart-framework-list")?.textContent.includes(%q)`, wantCode,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (expand test cases): %v", err)
	}

	var pageText string
	if err := chromedp.Run(ctx, chromedp.Text(`peart-framework-list`, &pageText, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (read page): %v", err)
	}
	if !strings.Contains(pageText, "Enumerate exposed hosts") {
		t.Errorf("expanded row does not show the test case's own title:\n%s", pageText)
	}

	watcher.Assert(t)
}

// frameworkExpandButtonExpr finds the roster row's own Expand button by walking up from a stable
// text match, the same approach bundledImportButtonExpr already uses for the bundled section: the
// roster's own <table> is the second one on the page, distinct from the bundled-catalogues table
// bundledImportButtonExpr searches, so this scopes to "table:last-of-type" to avoid matching the
// bundled section's own row for the same catalogue name.
func frameworkExpandButtonExpr(name string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll("peart-framework-list table:last-of-type tbody tr")).find(
		(row) => row.textContent.includes(%q)
	)?.querySelector("button")`, name)
}

// bundledImportButtonExpr finds the "Import" button belonging to the bundled-catalogue row whose
// text contains name -- the same "walk up from a stable text match" approach
// framework_link_test.go's own frameworkCheckboxSelector already uses, robust against catalogue
// ordering.
func bundledImportButtonExpr(name string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll("peart-framework-list tbody tr")).find(
		(row) => row.textContent.includes(%q)
	)?.querySelector("button")`, name)
}
