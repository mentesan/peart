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

// minimalCatalogueYAML is internal/framework's own minimalValidCatalogue (import_test.go): the
// smallest file the real importer accepts, reused here rather than duplicated so this test proves
// the interface against the same shape the backend's own tests already cover.
const minimalCatalogueYAML = `
schema: peart.framework/v1
family: test-family
version: "1.0"
locale: en
name: Test Catalogue
categories:
  - code: CAT1
    name: Category One
    tests:
      - code: T1
        title: First test
`

// frameworkCheckboxSelector finds the checkbox belonging to a framework label rendered exactly
// "name (version)" (PeartEngagementDetail's own _renderFrameworks shape, task PAINEL -- moved here
// from the now-retired PeartEngagementPanel, same label shape), rather than assuming import order:
// the label text is on the <label> itself, not on the <input>, so this walks up from the input to
// its own label and matches on that.
func frameworkCheckboxSelector(name, version string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll(".peart-framework-checklist input")).find(
		(el) => el.closest("label").textContent.includes(%q)
	)`, name+" ("+version+")")
}

// TestImportAndLinkFrameworkOverBrowser is task 11.3's own end-to-end proof for both halves:
// PeartFrameworkList (web/methodologies.html) really reaches POST /frameworks/import, and (task
// PAINEL relocates this second half from the retired PeartEngagementPanel to
// PeartEngagementDetail's own settings section) the engagement detail page's own checklist really
// reaches PUT /engagements/{id}/frameworks -- neither had any path through the interface before
// task 11.3, even though both routes existed, tested, since tasks 9.1-9.4/9.15.
func TestImportAndLinkFrameworkOverBrowser(t *testing.T) {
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
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	var frameworkListHTML string
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Click(`a[href="/methodologies.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="catalogue"]`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`input[name="catalogue"]`, []string{catalogueFile}, chromedp.ByQuery),
		chromedp.Click(`peart-framework-list button[type="submit"]`, chromedp.ByQuery),
		// task 12.2's own bundled-catalogues section renders a <table> unconditionally once any
		// admin session loads the page, before this upload ever happens -- WaitVisible on "table"
		// alone is vacuously true against that one, the same class of bug library_test.go's own
		// comment already documents for a create-then-reload race. Polling for the uploaded
		// catalogue's own name is what actually waits for this specific import to land.
		chromedp.Poll(`document.querySelector("peart-framework-list")?.textContent.includes("Test Catalogue")`, nil),
		chromedp.OuterHTML("peart-framework-list", &frameworkListHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (import catalogue): %v", err)
	}
	if !strings.Contains(frameworkListHTML, "Test Catalogue") {
		t.Fatalf("framework list does not contain the imported catalogue:\n%s", frameworkListHTML)
	}

	// Task PAINEL: the framework checklist moved from PeartEngagementPanel's own per-row toggle to
	// PeartEngagementDetail's settings section. Reached from the Painel's own "Details" link on the
	// seeded engagement's row, the same navigation a real admin would use.
	frameworkRowLinkSel := fmt.Sprintf(
		`Array.from(document.querySelectorAll(".peart-portfolio-engagements-card a")).find(
			(a) => a.closest(".peart-portfolio-eng").textContent.includes(%q) && a.textContent.includes("Details")
		)`, admin.EngagementTitle,
	)
	var checkedAfterSave bool
	if err := chromedp.Run(ctx,
		chromedp.Click(`a[href="/"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		chromedp.Evaluate(frameworkRowLinkSel+".click()", nil),
		WaitForLocationContaining("/engagement.html?id="),
		OpenEngagementSettings(),
		chromedp.WaitVisible(`peart-engagement-detail button.peart-button--secondary`, chromedp.ByQuery),
		chromedp.Click(`peart-engagement-detail button.peart-button--secondary`, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-framework-checklist input", chromedp.ByQuery),
		chromedp.Evaluate(frameworkCheckboxSelector("Test Catalogue", "1.0")+".click()", nil),
		chromedp.Click(`.peart-framework-checklist ~ button.peart-button--primary`, chromedp.ByQuery),
		// Saving closes the checklist; polling the server directly (through fetch(), same technique
		// engagement_lead_test.go already established) is what proves the PUT actually persisted,
		// not only that the button was clicked.
		chromedp.Poll(fmt.Sprintf(`(async () => {
			const page = await fetch("/api/v1/engagements?limit=50", { credentials: "same-origin" }).then((r) => r.json());
			const eng = page.items.find((e) => e.title === %q);
			if (!eng) return false;
			const frameworks = await fetch(
				"/api/v1/engagements/" + eng.id + "/frameworks", { credentials: "same-origin" },
			).then((r) => r.json());
			return frameworks.some((f) => f.name === "Test Catalogue");
		})()`, admin.EngagementTitle), &checkedAfterSave, chromedp.WithPollingTimeout(5*time.Second)),
	); err != nil {
		t.Fatalf("chromedp.Run (link framework): %v", err)
	}

	watcher.Assert(t)
}
