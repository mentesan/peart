package webtest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// frameworkRowButtonExpr finds a button by its own text, inside the row whose text contains name --
// the same "walk up from a stable text match" approach frameworkCheckboxSelector (framework_link_test.go)
// already uses, robust against catalogue and column ordering.
func frameworkRowButtonExpr(rowText, buttonText string) string {
	return fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("peart-framework-list table:last-of-type tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			.querySelectorAll("button")
	).find((b) => b.textContent.trim() === %q)`, rowText, buttonText)
}

// TestDeriveAndEditFrameworkOverBrowser is task 14.7's own end-to-end proof:
// PATCH /frameworks/{id} and POST /frameworks/{id}/derive both existed at the store layer, tested,
// with no route or screen ever reaching either before this task. Imports a catalogue, derives a
// copy of it, then edits the derived copy's own name -- the "cópia/edição" flow the operator asked
// for -- and confirms the original's own name is untouched throughout.
func TestDeriveAndEditFrameworkOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	catalogueFile := filepath.Join(UploadFixtureDir(t), "catalogue.yaml")
	if err := os.WriteFile(catalogueFile, []byte(minimalCatalogueYAML), 0o600); err != nil {
		t.Fatalf("write catalogue file: %v", err)
	}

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
		chromedp.Click(".app-nav-toggle", chromedp.ByQuery),
		chromedp.Click(`a[href="/methodologies.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="catalogue"]`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`input[name="catalogue"]`, []string{catalogueFile}, chromedp.ByQuery),
		chromedp.Click(`peart-framework-list button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(`document.querySelector("peart-framework-list")?.textContent.includes("Test Catalogue")`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (login and import): %v", err)
	}

	// The derive form's own version and locale start pre-filled from the source framework's own
	// row (PeartFrameworkList._startDerive), not typed here: leaving both untouched is itself part
	// of what this test proves, since ListFrameworks once omitted family/locale from its own
	// response entirely (TestListFrameworksIncludesFamilyLocaleAndDerivedFromID's own regression),
	// which silently left the derive form's required locale field empty and blocked submission with
	// no visible error at all.
	const derivedName = "Our Custom Test Catalogue"
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(frameworkRowButtonExpr("Test Catalogue", "Derive a copy")+".click()", nil),
		chromedp.WaitVisible(`input[id="framework-derive-family"]`, chromedp.ByQuery),
		setInputValue(`input[id="framework-derive-name"]`, derivedName),
		setInputValue(`input[id="framework-derive-family"]`, "test-family-custom"),
		chromedp.Click(`.peart-framework-derive-row form button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector("peart-framework-list")?.textContent.includes(%q)`, derivedName,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (derive copy): %v", err)
	}

	const renamedName = "Renamed Custom Catalogue"
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(frameworkRowButtonExpr(derivedName, "Edit")+".click()", nil),
		chromedp.WaitVisible(`input[id="framework-edit-name"]`, chromedp.ByQuery),
		setInputValue(`input[id="framework-edit-name"]`, renamedName),
		chromedp.Click(`.peart-framework-edit-row form button[type="submit"]`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(
			`document.querySelector("peart-framework-list")?.textContent.includes(%q)`, renamedName,
		), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (edit derived copy): %v", err)
	}

	var pageText string
	if err := chromedp.Run(ctx, chromedp.Text(`peart-framework-list`, &pageText, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (read page): %v", err)
	}
	if !strings.Contains(pageText, "Test Catalogue") {
		t.Errorf("the original catalogue's own name is gone after editing its derived copy:\n%s", pageText)
	}
	if strings.Contains(pageText, derivedName) {
		t.Errorf("the derived copy's own row still shows its pre-rename name %q:\n%s", derivedName, pageText)
	}

	watcher.Assert(t)
}
