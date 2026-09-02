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

// tableContainsTextExpr is a chromedp.Poll predicate: true once peart-library-list's own <tbody>
// text contains want. Optional chaining (?.) tolerates the tbody not existing yet at all, the same
// way a plain WaitVisible would keep retrying instead of erroring on a temporarily missing node.
func tableContainsTextExpr(want string) string {
	return fmt.Sprintf(`document.querySelector("peart-library-list tbody")?.textContent.includes(%q)`, want)
}

// TestCreateEditLibraryItemAndUseInFindingOverBrowser is task 11.4's own end-to-end proof:
// GET/POST /library/items and PATCH /library/items/{id} have existed, tested, since task 9.13, but
// nothing anywhere called any of them. Also closes the loop task 11.1's own commit left open on
// purpose ("task 11.4's own library screen is what populates the list this renders, empty for
// now"): the item created here is what PeartFindingCreate's own library picker should offer once
// it loads.
func TestCreateEditLibraryItemAndUseInFindingOverBrowser(t *testing.T) {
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
		chromedp.WaitVisible(`a[href="/library.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	const originalTitle = "Reflected XSS in search box"
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Click(`a[href="/library.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		setInputValue(`input[name="title"]`, originalTitle),
		setInputValue(`input[name="tags"]`, "web, xss"),
		chromedp.Click(`peart-library-list form button[type="submit"]`, chromedp.ByQuery),
		// The <table> container itself can appear, then get its rows replaced again once _load's
		// own re-fetch (triggered by the same submit) resolves -- waiting on the table alone would
		// risk clicking "Edit" against a row about to be swapped out from under it. Polling for the
		// created title's own text is what actually waits for that reload to have settled.
		chromedp.Poll(tableContainsTextExpr(originalTitle), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (create library item): %v", err)
	}

	const editedTitle = "Stored XSS in profile bio"
	if err := chromedp.Run(ctx,
		chromedp.Click(`peart-library-list tbody button`, chromedp.ByQuery),
		// The create form's own title input is already on screen; the edit row's title input needs
		// its own selector -- it is the second input named "title" on the page.
		chromedp.WaitVisible(`peart-library-list tbody input[name="title"]`, chromedp.ByQuery),
		setInputValue(`peart-library-list tbody input[name="title"]`, editedTitle),
		chromedp.Click(`peart-library-list tbody button[type="submit"]`, chromedp.ByQuery),
		// _submitEdit collapses the edit row (_editingId = "") as soon as the PATCH itself succeeds,
		// then separately awaits _load()'s own re-fetch before the table's fresh data actually
		// renders -- two distinct reactive updates. Waiting only for the edit row to disappear (as
		// an earlier version of this test did) proves the first, not the second: reading the table
		// right then can still show the pre-edit row, exactly the same class of race task 11.3's own
		// commit already found and fixed once for PeartEngagementPanel. Polling for the edited
		// title's own text is what actually waits for the reload to have settled.
		chromedp.Poll(tableContainsTextExpr(editedTitle), nil),
	); err != nil {
		t.Fatalf("chromedp.Run (edit library item): %v", err)
	}

	var tableHTML string
	if err := chromedp.Run(ctx, chromedp.OuterHTML("peart-library-list", &tableHTML, chromedp.ByQuery)); err != nil {
		t.Fatalf("chromedp.Run (read library list): %v", err)
	}
	if strings.Contains(tableHTML, originalTitle) {
		t.Errorf("library table still contains the original title %q after editing:\n%s", originalTitle, tableHTML)
	}

	// Task 11.1's own finding-create form: the library picker it left empty should now offer the
	// item just edited above. loginTestAccount exposes no engagement id to build the URL from
	// directly, so this follows the same links a real user would, the same as a real user.
	//
	// task BROWSER-SUITE-GREEN: "/" no longer lists a direct Findings link per row (task PAINEL
	// retired PeartEngagementPanel, which used to); the seeded engagement's own row on the new
	// portfolio dashboard offers "Details" (/engagement.html?id=...) and "Cockpit" only, and
	// engagement-detail.js's own summary view is where the Findings link now actually lives. This
	// test predates PAINEL and was never updated -- waiting on a findings link that never appears
	// on "/" any more waited out the full BrowserTestTimeout deterministically, not a load-dependent
	// flake. Reaching findings.html through Details first is what every other webtest file PAINEL's
	// own commit already touched does (framework_link_test.go's own "Details" navigation, among
	// others).
	//
	// The seeded engagement has no asset yet either, so PeartFindingCreate forces its own asset
	// creation step open first (task 11.1's own behavior) before the finding form -- and the
	// library picker inside it -- ever appears. Since task 13.3 removed the toggle that used to hide
	// this form, it is already visible once the page loads, with no click needed to reveal it.
	var findingCreateHTML string
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		chromedp.Click(`a[href^="/engagement.html?id="]`, chromedp.ByQuery),
		WaitForLocationContaining("/engagement.html?id="),
		chromedp.WaitVisible(`a[href^="/findings.html?engagement="]`, chromedp.ByQuery),
		chromedp.Click(`a[href^="/findings.html?engagement="]`, chromedp.ByQuery),
		OpenFindingCreate(),
		chromedp.WaitVisible(`input[name="name"]`, chromedp.ByQuery),
		setInputValue(`input[name="name"]`, "app.example.com"),
		chromedp.Click(`peart-finding-create form button[type="submit"]`, chromedp.ByQuery),
		// The asset form's own submit swaps in the finding form; the <select> itself exists as soon
		// as that happens, but its own options only populate once PeartFindingCreate's async
		// searchLibraryItems call resolves, so this waits on an actual non-placeholder <option>, not
		// merely the <select> around it. WaitReady, not WaitVisible: a browser never gives <option>
		// elements real box-model layout outside an open dropdown, so WaitVisible's own visibility
		// check can never succeed on one even once it genuinely exists in the DOM.
		chromedp.WaitReady(`select[name="library_item_id"] option:nth-child(2)`, chromedp.ByQuery),
		chromedp.OuterHTML("peart-finding-create", &findingCreateHTML, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (check finding create picker): %v", err)
	}
	if !strings.Contains(findingCreateHTML, editedTitle) {
		t.Errorf("finding-create's own library picker does not offer %q:\n%s", editedTitle, findingCreateHTML)
	}

	watcher.Assert(t)
}
