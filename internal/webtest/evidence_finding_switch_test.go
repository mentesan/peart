package webtest

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/domain"
)

// railThumbEvidenceIDsExpr reads the evidence ids the rail's own thumbnails are showing, off the
// content URL each <img> points at. The ids, never the count: two findings can easily hold the same
// number of captures, and a test that only counted would pass while showing the wrong finding's
// screenshots -- which is the entire defect.
const railThumbEvidenceIDsExpr = `Array.from(document.querySelectorAll(".peart-finding-evidence-thumbs img"))
	.map((img) => (img.getAttribute("src") || "").split("/evidence/")[1]?.split("/")[0] ?? "")`

// annotatorItemIDsExpr is the same question asked of the element itself, for the tests that drive
// finding-id directly rather than through a host's own gesture.
const annotatorItemIDsExpr = `document.querySelector("peart-evidence-annotator")._items.map((i) => i.id)`

// countEvidenceListRequests counts, per finding, the GETs of that finding's evidence list. One per
// finding selected is the whole budget: the element loads on mount and on an id change, and those
// two paths overlapping would double every load on every screen.
func countEvidenceListRequests(ctx context.Context) func(findingID string) int {
	var mu sync.Mutex
	counts := map[string]int{}
	chromedp.ListenTarget(ctx, func(ev any) {
		sent, ok := ev.(*network.EventRequestWillBeSent)
		if !ok || sent.Request.Method != "GET" || !strings.HasSuffix(sent.Request.URL, "/evidence") {
			return
		}
		parts := strings.Split(strings.TrimSuffix(sent.Request.URL, "/evidence"), "/")
		mu.Lock()
		counts[parts[len(parts)-1]]++
		mu.Unlock()
	})
	return func(findingID string) int {
		mu.Lock()
		defer mu.Unlock()
		return counts[findingID]
	}
}

// clickFindingRow clicks the findings screen's row for findingID, in either of the two shapes that
// screen has: the overview table it opens in, and the master-detail list it becomes once something
// is selected. Matched on the display id, the only finding identity either row actually renders.
func clickFindingRow(t *testing.T, app *App, findingID string) chromedp.Action {
	t.Helper()
	finding, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding %s: %v", findingID, err)
	}
	return chromedp.Evaluate(`(() => {
	  const label = (r) => (r.querySelector(".peart-findings-row-id") ?? r.firstElementChild)?.textContent.trim();
	  const row = Array.from(document.querySelectorAll(".peart-findings-overview-row, .peart-findings-row"))
	    .find((r) => label(r) === "`+finding.DisplayID+`");
	  if (!row) throw new Error("no row for `+finding.DisplayID+`");
	  row.click();
	})()`, nil)
}

// TestEvidenceThumbnailsFollowTheSelectedFindingOverBrowser is the reported defect: "todos os achados
// do engajamento novo têm as mesmas imagens de evidência".
//
// The findings screen keeps one <peart-evidence-annotator> and changes its finding-id as the
// pentester moves between findings; that element loaded its list once, in connectedCallback, and
// never again. So the first finding opened decided the screenshots every later one displayed, until
// the page was reloaded. Measured on the tree before the fix: switching produced no second request
// at all, and the element reported the second finding's id beside the first finding's evidence.
//
// The danger is not that the wrong picture is shown. A thumbnail is a handle: clicking it opens that
// capture for annotation or deletion, so the screen offers one finding's evidence while an upload
// made in the same breath lands on another.
func TestEvidenceThumbnailsFollowTheSelectedFindingOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	findingA := app.Demo.FindingID[domain.SeverityCritical]
	findingB := app.Demo.FindingID[domain.SeverityHigh]
	firstOfA := app.SeedEvidence(t, findingA, "a1.png", 10, 10)
	secondOfA := app.SeedEvidence(t, findingA, "a2.png", 12, 12)
	onlyOfB := app.SeedEvidence(t, findingB, "b1.png", 14, 14)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	listRequests := countEvidenceListRequests(ctx)

	var shownForA, shownForB []string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		clickFindingRow(t, app, findingA),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.Poll(`document.querySelectorAll(".peart-finding-evidence-thumbs img").length === 2`, nil),
		chromedp.Evaluate(railThumbEvidenceIDsExpr, &shownForA),
		clickFindingRow(t, app, findingB),
		ClickWhenStill(".peart-finding-edit"),
		// Exclusive to the settled new state: the only finding whose evidence is exactly this one id.
		// Before the fix this never comes true -- the rail keeps the two captures of the finding that
		// was open first -- and the failure below names what was on screen instead of a bare deadline.
		chromedp.Poll(`(() => {
		  const ids = `+railThumbEvidenceIDsExpr+`;
		  return ids.length === 1 && ids[0] === "`+onlyOfB.ID+`";
		})()`, nil),
		chromedp.Evaluate(railThumbEvidenceIDsExpr, &shownForB),
	); err != nil {
		var last []string
		_ = chromedp.Run(ctx, chromedp.Evaluate(railThumbEvidenceIDsExpr, &last))
		t.Fatalf("chromedp.Run: %v (evidence on screen for the second finding: %v, want exactly [%s])",
			err, last, onlyOfB.ID)
	}
	watcher.Assert(t)

	if len(shownForA) != 2 || shownForA[0] != firstOfA.ID || shownForA[1] != secondOfA.ID {
		t.Errorf("evidence shown for the first finding = %v, want [%s %s]", shownForA, firstOfA.ID, secondOfA.ID)
	}
	if len(shownForB) != 1 || shownForB[0] != onlyOfB.ID {
		t.Errorf("evidence shown for the second finding = %v, want [%s]: the previous finding's captures "+
			"must not survive the switch", shownForB, onlyOfB.ID)
	}
	for _, finding := range []struct {
		name string
		id   string
	}{{"first", findingA}, {"second", findingB}} {
		if got := listRequests(finding.id); got != 1 {
			t.Errorf("evidence list requests for the %s finding = %d, want 1: mounting and following the id "+
				"are one load between them, not one each", finding.name, got)
		}
	}
}

// TestEvidenceSwitchingFindingSavesTheDrawingFirst holds the boundary the annotator already holds
// when switching prints and when closing the canvas: a finding switch is another way to leave a
// drawing behind, and leaving it behind unsaved is how a redaction over a credential is lost.
//
// finding-id is set directly rather than through a host gesture because the contract under test is
// this element's own -- both hosts do exactly this, and going through one of them would prove it for
// that one only.
func TestEvidenceSwitchingFindingSavesTheDrawingFirst(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	findingA := app.Demo.FindingID[domain.SeverityCritical]
	findingB := app.Demo.FindingID[domain.SeverityHigh]
	onlyOfB := app.SeedEvidence(t, findingB, "b1.png", 14, 14)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	writes := watchAnnotationWrites(ctx)

	var shownAfterSwitch []string
	if err := chromedp.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingA, app.Demo.Admin, 300, 200),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector("peart-evidence-annotator").findingId = "`+findingB+`"`, nil),
		chromedp.Poll(`(() => {
		  const ids = `+annotatorItemIDsExpr+`;
		  return ids.length === 1 && ids[0] === "`+onlyOfB.ID+`";
		})()`, nil),
		chromedp.Evaluate(annotatorItemIDsExpr, &shownAfterSwitch),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if len(shownAfterSwitch) != 1 || shownAfterSwitch[0] != onlyOfB.ID {
		t.Fatalf("items after the switch = %v, want [%s]", shownAfterSwitch, onlyOfB.ID)
	}
	if writes.count() != 1 {
		t.Errorf("annotation writes = %d, want 1: switching findings has to write the drawing it leaves",
			writes.count())
	}

	// What the server actually holds, which is the only place the drawing being kept can be proved.
	items, err := app.Store.ListEvidence(context.Background(), app.Demo.EngagementID, findingA)
	if err != nil {
		t.Fatalf("ListEvidence: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("evidence on the finding that was left = %d items, want 1", len(items))
	}
	if len(items[0].Shapes) != 1 {
		t.Errorf("shapes stored on the capture that was left = %d, want 1: the drawing was discarded by "+
			"the switch instead of written", len(items[0].Shapes))
	}
}

// TestEvidenceSwitchingFindingKeepsTheDrawingWhenItCannotSave is the other half, and the one that
// matters more: if the drawing cannot be written, nothing is switched and nothing is cleared. The
// canvas stays on screen carrying its own error, because a silent discard here is a redaction the
// pentester believes they drew.
//
// The failure is a real one -- the annotation request is blocked at the network layer, so the
// element sees exactly what a server it cannot reach looks like.
func TestEvidenceSwitchingFindingKeepsTheDrawingWhenItCannotSave(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	findingA := app.Demo.FindingID[domain.SeverityCritical]
	findingB := app.Demo.FindingID[domain.SeverityHigh]
	onlyOfB := app.SeedEvidence(t, findingB, "b1.png", 14, 14)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	writes := watchAnnotationWrites(ctx)

	var refusedState struct {
		ItemIDs    []string `json:"itemIds"`
		SaveError  string   `json:"saveError"`
		CanvasOpen bool     `json:"canvasOpen"`
		ShapeCount int      `json:"shapeCount"`
	}
	stateExpr := `(() => {
	  const a = document.querySelector("peart-evidence-annotator");
	  return {
	    itemIds: a._items.map((i) => i.id),
	    saveError: a._saveError,
	    canvasOpen: !!document.querySelector(".peart-evidence-canvas"),
	    shapeCount: document.querySelectorAll(".peart-evidence-shape-list li").length,
	  };
	})()`

	var resumedIDs []string
	var refusedWrites int
	if err := chromedp.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingA, app.Demo.Admin, 300, 200),
		chromedp.Evaluate(drawShapeExpr, nil),
		chromedp.WaitVisible(".peart-evidence-shape-list li", chromedp.ByQuery),
		network.SetBlockedURLs().WithURLPatterns(
			[]*network.BlockPattern{{URLPattern: "*://*:*/api/v1/evidence/*/annotation", Block: true}}),
		chromedp.Evaluate(`document.querySelector("peart-evidence-annotator").findingId = "`+findingB+`"`, nil),
		chromedp.Poll(`document.querySelector("peart-evidence-annotator")._saveError !== ""`, nil),
		chromedp.Evaluate(stateExpr, &refusedState),
		// Renders keep coming while a refusal stands -- the host pushes `collapsed` down on every one
		// of its own, a sibling event lands, the window resizes -- and the switch is re-evaluated on
		// each. Forced here rather than waited for, so the question is asked instead of hoped for: a
		// refusal that retried per render would hammer the server with the same failing write.
		chromedp.Evaluate(`(async () => {
		  const a = document.querySelector("peart-evidence-annotator");
		  for (let i = 0; i < 4; i++) { a.requestUpdate(); await a.updateComplete; }
		})()`, nil, awaitPromise),
		chromedp.ActionFunc(func(context.Context) error { refusedWrites = writes.count(); return nil }),
		// And the refusal is a hold, not a dead end: once the write goes through, the switch it was
		// holding proceeds on its own. Without this the pentester is left on a finding the element no
		// longer claims to be showing, with no way out but a reload.
		network.SetBlockedURLs().WithURLPatterns(nil),
		chromedp.Click(".peart-evidence-save", chromedp.ByQuery),
		chromedp.Poll(`(() => {
		  const ids = `+annotatorItemIDsExpr+`;
		  return ids.length === 1 && ids[0] === "`+onlyOfB.ID+`";
		})()`, nil),
		chromedp.Evaluate(annotatorItemIDsExpr, &resumedIDs),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if len(refusedState.ItemIDs) != 1 || refusedState.ItemIDs[0] == onlyOfB.ID {
		t.Errorf("items while the save was refused = %v, want the capture of the finding still on screen, "+
			"never the other finding's %s", refusedState.ItemIDs, onlyOfB.ID)
	}
	if !refusedState.CanvasOpen {
		t.Error("the canvas was torn down after a refused save; the drawing on it had nowhere to survive")
	}
	if refusedState.ShapeCount != 1 {
		t.Errorf("shapes on the canvas after a refused save = %d, want the 1 that was drawn", refusedState.ShapeCount)
	}
	if refusedState.SaveError == "" {
		t.Error("no error was shown for a save that failed: a refusal the pentester cannot see is a silent loss")
	}
	if refusedWrites != 1 {
		t.Errorf("annotation writes while the save kept failing = %d, want 1: the refused switch has to hold, "+
			"not retry the same failing write on every render", refusedWrites)
	}
	if len(resumedIDs) != 1 || resumedIDs[0] != onlyOfB.ID {
		t.Errorf("items after the drawing finally saved = %v, want the switch to have gone through to [%s]",
			resumedIDs, onlyOfB.ID)
	}

	items, err := app.Store.ListEvidence(context.Background(), app.Demo.EngagementID, findingA)
	if err != nil {
		t.Fatalf("ListEvidence: %v", err)
	}
	if len(items) != 1 || len(items[0].Shapes) != 1 {
		t.Errorf("stored evidence of the finding that was left = %+v, want its one capture carrying the "+
			"one shape that was drawn", items)
	}
}

// TestEvidenceThumbnailsClearBeforeTheNewFindingLoads covers the window between switching findings
// and the new list arriving. The annotator owns the list; the editor's rail card only mirrors it,
// through peart-evidence-items-changed, filtered by finding id. So the annotator announces an empty
// list carrying the NEW id the moment it switches, before the request goes out: announcing after
// would leave the previous finding's screenshots on screen for the length of a round trip, and
// announcing the empty list under the OLD id would be filtered out by the card and leave them there
// for good.
//
// The request is blocked outright so the window is the whole test rather than a few milliseconds --
// what a slow or unreachable server does to it anyway.
func TestEvidenceThumbnailsClearBeforeTheNewFindingLoads(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	findingA := app.Demo.FindingID[domain.SeverityCritical]
	findingB := app.Demo.FindingID[domain.SeverityHigh]
	app.SeedEvidence(t, findingA, "a1.png", 10, 10)
	app.SeedEvidence(t, findingA, "a2.png", 12, 12)
	app.SeedEvidence(t, findingB, "b1.png", 14, 14)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var shownWhileLoading []string
	var annotatorID string
	var annotatorItems int
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		clickFindingRow(t, app, findingA),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.Poll(`document.querySelectorAll(".peart-finding-evidence-thumbs img").length === 2`, nil),
		network.SetBlockedURLs().WithURLPatterns(
			[]*network.BlockPattern{{URLPattern: "*://*:*/api/v1/findings/*/evidence", Block: true}}),
		clickFindingRow(t, app, findingB),
		ClickWhenStill(".peart-finding-edit"),
		// The card itself has to be on screen, for the second finding, with no thumbnails in it. Polling
		// for "no thumbnails" alone would be satisfied by the card not being rendered yet, which is true
		// for a moment on every switch and proves nothing.
		chromedp.Poll(`(() => {
		  const editor = document.querySelector("peart-finding-editor");
		  const card = document.querySelector(".peart-finding-evidence-card");
		  return !!card && editor?.findingId === "`+findingB+`" &&
		    document.querySelectorAll(".peart-finding-evidence-thumbs img").length === 0;
		})()`, nil),
		chromedp.Evaluate(railThumbEvidenceIDsExpr, &shownWhileLoading),
		chromedp.Evaluate(`document.querySelector("peart-evidence-annotator").findingId`, &annotatorID),
		chromedp.Evaluate(`document.querySelector("peart-evidence-annotator")._items.length`, &annotatorItems),
	); err != nil {
		var last []string
		_ = chromedp.Run(ctx, chromedp.Evaluate(railThumbEvidenceIDsExpr, &last))
		t.Fatalf("chromedp.Run: %v (evidence still on screen for a finding whose list never arrived: %v)", err, last)
	}
	watcher.Assert(t)

	if len(shownWhileLoading) != 0 {
		t.Errorf("evidence on screen while the new finding's list was still in flight = %v, want none: "+
			"those are the previous finding's captures", shownWhileLoading)
	}
	// The window really is the one under test: the annotator has moved to the second finding and has
	// nothing for it yet, which is exactly when the card must already be empty.
	if annotatorID != findingB {
		t.Errorf("annotator finding id = %q, want the finding just selected (%s)", annotatorID, findingB)
	}
	if annotatorItems != 0 {
		t.Errorf("annotator items = %d while its own request was blocked, want 0", annotatorItems)
	}
}
