// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserrun"
)

// frameworkListReads counts the list reads peart-framework-list makes, started and finished, which
// is one of the two halves the failure below needs in order to say anything. /frameworks/bundled is
// excluded deliberately: it fills a different table and answering it says nothing about the list.
//
// Counted from the Go side rather than asked of the page, because the page cannot report a request
// that never came back at all. What these two numbers cannot do is say that a read is in flight now,
// and the failure below used to claim exactly that (task THE-FLIGHT-COUNT-SAYS-WHAT-IT-CAN-KNOW).
// They are fed by CDP events arriving in this process: nothing orders a loadingFinished for a
// response the browser already delivered against the reply to the Evaluate that reads the page, and
// chromedp hands events to listeners on its own goroutine, so the write below can trail a read taken
// after it. EventLoadingFinished is also not emitted for every request. So started > finished bounds
// how many reads had not been seen to finish by the moment they were read, and states nothing about
// the page's own condition.
type frameworkListReads struct {
	mu       sync.Mutex
	started  map[network.RequestID]bool
	finished map[network.RequestID]bool
}

func watchFrameworkListReads(ctx context.Context) *frameworkListReads {
	r := &frameworkListReads{started: map[network.RequestID]bool{}, finished: map[network.RequestID]bool{}}
	isListRead := func(url string) bool {
		return strings.Contains(url, "/api/v1/frameworks") && !strings.Contains(url, "/frameworks/bundled")
	}
	chromedp.ListenTarget(ctx, func(ev any) {
		r.mu.Lock()
		defer r.mu.Unlock()
		switch e := ev.(type) {
		case *network.EventRequestWillBeSent:
			if e.Request.Method == "GET" && isListRead(e.Request.URL) {
				r.started[e.RequestID] = true
			}
		case *network.EventLoadingFinished:
			if r.started[e.RequestID] {
				r.finished[e.RequestID] = true
			}
		case *network.EventLoadingFailed:
			if r.started[e.RequestID] {
				r.finished[e.RequestID] = true
			}
		}
	})
	return r
}

func (r *frameworkListReads) counts() (started, finished int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.started), len(r.finished)
}

// frameworkListStateExpr reads, in one round trip taken beside the assertion's own, what the page
// held at that moment.
//
// inElement and inRows are the pair that decides, and they are the reason this exists: the name
// present somewhere in the element but absent from the rows means the answer arrived and something
// replaced it, while absent from both means it never arrived. Those are different defects and the
// old failure message ("does not contain the imported catalogue", plus the HTML) separated neither,
// which is why three attempts at a diagnosis went nowhere (task
// THE-IMPORT-FAILURE-SAYS-WHAT-THE-PAGE-HELD).
//
// What to do when this test is the red: save the gate log and read this dump out of it before
// re-running anything. The occurrence is the datum those three attempts never produced, and a fresh
// run destroys it -- the failure is intermittent, so the next run is overwhelmingly likely to be
// green and to leave nothing behind to diagnose.
const frameworkListStateExpr = `(() => {
	const host = document.querySelector("peart-framework-list");
	const rows = Array.from(document.querySelectorAll(` + "`" + frameworkRowsSel + "`" + `));
	return {
		status: host ? host._status : "(no element)",
		items: host ? host._items.length : -1,
		rows: rows.length,
		inElement: !!host && host.textContent.includes("Test Catalogue"),
		inRows: rows.some((row) => row.textContent.includes("Test Catalogue")),
	};
})()`

// frameworkListState is what frameworkListStateExpr returns.
type frameworkListState struct {
	Status    string `json:"status"`
	Items     int    `json:"items"`
	Rows      int    `json:"rows"`
	InElement bool   `json:"inElement"`
	InRows    bool   `json:"inRows"`
}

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
		(el) => el.closest("label")?.textContent.includes(%q)
	)`, name+" ("+version+")")
}

// TestImportAndLinkFrameworkOverBrowser is task 11.3's own end-to-end proof for both halves:
// PeartFrameworkList (web/frameworks.html) really reaches POST /frameworks/import, and (task
// PAINEL relocates this second half from the retired PeartEngagementPanel to
// PeartEngagementDetail's own settings section) the engagement detail page's own checklist really
// reaches PUT /engagements/{id}/frameworks -- neither had any path through the interface before
// task 11.3, even though both routes existed, tested, since tasks 9.1-9.4/9.15.
func TestImportAndLinkFrameworkOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := NewUnseeded(t)

	catalogueFile := filepath.Join(UploadFixtureDir(t), "catalogue.yaml")
	if err := os.WriteFile(catalogueFile, []byte(minimalCatalogueYAML), 0o600); err != nil {
		t.Fatalf("write catalogue file: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := browserrun.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		ClickWhenStill(`.peart-setup-card button[type="submit"]`),
		chromedp.WaitVisible(`a[href="/frameworks.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	listReads := watchFrameworkListReads(ctx)

	var frameworkListHTML string
	var listState frameworkListState
	if err := browserrun.Run(ctx,
		DesktopViewport(),
		ClickWhenStill(`a[href="/frameworks.html"]`),
		chromedp.WaitVisible(`input[name="catalogue"]`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`input[name="catalogue"]`, []string{catalogueFile}, chromedp.ByQuery),
		ClickWhenStill(`peart-framework-list button[type="submit"]`),
		// task 12.2's own bundled-catalogues section renders a <table> unconditionally once any
		// admin session loads the page, before this upload ever happens -- WaitVisible on "table"
		// alone is vacuously true against that one, the same class of bug library_test.go's own
		// comment already documents for a create-then-reload race. Polling for the uploaded
		// catalogue's own name is what actually waits for this specific import to land.
		chromedp.Poll(`document.querySelector("peart-framework-list")?.textContent.includes("Test Catalogue")`, nil),
		chromedp.OuterHTML("peart-framework-list", &frameworkListHTML, chromedp.ByQuery),
		// Read beside the assertion's own read and never only on failure: taken later it would
		// describe a different moment from the one that failed, which is the mistake that makes a
		// dump reassuring and useless.
		chromedp.Evaluate(frameworkListStateExpr, &listState),
	); err != nil {
		t.Fatalf("chromedp.Run (import catalogue): %v", err)
	}
	if !strings.Contains(frameworkListHTML, "Test Catalogue") {
		started, finished := listReads.counts()
		t.Fatalf("framework list does not contain the imported catalogue.\n"+
			"At that same moment the page held: _status=%q, _items.length=%d, %d row(s) rendered;"+
			" the name was %t in the element and %t in the rows.\n"+
			"GET /frameworks (the list read, bundled excluded): %d started, %d finished.\n"+
			"Reading those two together: in the element but not in the rows means the answer arrived"+
			" and something replaced it; absent from both means it never arrived.\n"+
			"The counters are a bound and not a state: started > finished reads either as a read still"+
			" in flight or as one the browser already answered and this process had not yet been told"+
			" about, and nothing here tells the two apart. What settles it is _items.length above, which"+
			" is only ever assigned after a list read completes.\n%s",
			listState.Status, listState.Items, listState.Rows, listState.InElement, listState.InRows,
			started, finished, frameworkListHTML)
	}

	// Task PAINEL: the framework checklist moved from PeartEngagementPanel's own per-row toggle to
	// PeartEngagementDetail's settings section. Reached from the Painel's own "Details" link on the
	// seeded engagement's row, the same navigation a real admin would use.
	if err := browserrun.Run(ctx,
		ClickWhenStill(`a[href="/"]`),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
		ClickEngagementDetailsLink(admin.EngagementTitle),
		WaitForLocationContaining("/engagement.html?id="),
		OpenEngagementSettings(),
		chromedp.WaitVisible(`peart-engagement-detail button.peart-button--secondary`, chromedp.ByQuery),
		ClickWhenStill(`peart-engagement-detail button.peart-button--secondary`),
		chromedp.WaitVisible(".peart-framework-checklist input", chromedp.ByQuery),
		ClickFoundSeeing("the framework checkbox labelled Test Catalogue (1.0)",
			frameworkCheckboxSelector("Test Catalogue", "1.0"),
			RowTextsExpr(".peart-framework-checklist label")),
		ClickWhenStill(`.peart-framework-checklist ~ button.peart-button--primary`),
		// Saving closes the checklist; polling the server directly (through fetch(), same technique
		// engagement_lead_test.go already established) is what proves the PUT actually persisted,
		// not only that the button was clicked.
		WaitFor("the engagement to be linked to the Test Catalogue framework", fmt.Sprintf(`(async () => {
			const page = await fetch("/api/v1/engagements?limit=50", { credentials: "same-origin" }).then((r) => r.json());
			const eng = page.items.find((e) => e.title === %q);
			if (!eng) return {done: false, seen: {engagementFound: false}};
			const frameworks = await fetch(
				"/api/v1/engagements/" + eng.id + "/frameworks", { credentials: "same-origin" },
			).then((r) => r.json());
			return {done: frameworks.some((f) => f.name === "Test Catalogue"),
				seen: frameworks.map((f) => f.name)};
		})()`, admin.EngagementTitle)),
	); err != nil {
		t.Fatalf("chromedp.Run (link framework): %v", err)
	}

	watcher.Assert(t)
}
