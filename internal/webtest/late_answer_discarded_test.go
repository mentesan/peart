// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// These three are the same experiment on three screens: hold one read open at the network layer,
// move the thing that read was about, let the read through, and assert that the late answer did not
// land. Holding rather than hoping, because the window is a few milliseconds wide on an idle
// machine, and a test that waits for it measures the machine (task
// THE-ANSWER-IS-DROPPED-WHEN-NOBODY-ASKED-ANY-MORE, step 2a).
//
// All three sites were picked for the same reason: the late write is not merely shown, it is acted
// on, and the action writes. Each test therefore goes past the screen and asserts what reached the
// server.

// exactRead is one URL held whole, with no trailing wildcard, so that only the one read this test
// is about is paused and every other request the screen makes goes straight through. That asymmetry
// is the point: the held read is the one that must arrive last.
func exactRead(url string) []*fetch.RequestPattern {
	return []*fetch.RequestPattern{{URLPattern: url}}
}

// putRecorder keeps the method, URL and body of every non-GET request the page sends, which is what
// says where a save went and what it carried. requestHold records GETs only, deliberately, so this
// is its counterpart and lives here rather than widening a helper five other files depend on.
type putRecorder struct {
	mu   sync.Mutex
	sent []network.Request
}

func recordWrites(ctx context.Context) *putRecorder {
	r := &putRecorder{}
	chromedp.ListenTarget(ctx, func(ev any) {
		e, ok := ev.(*network.EventRequestWillBeSent)
		if !ok || e.Request.Method == "GET" {
			return
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		r.sent = append(r.sent, *e.Request)
	})
	return r
}

// requestBody joins a recorded request's post-data entries, which the protocol hands over
// base64-encoded and split, and is empty when the browser did not record one.
func requestBody(req network.Request) string {
	var b strings.Builder
	for _, entry := range req.PostDataEntries {
		raw, err := base64.StdEncoding.DecodeString(entry.Bytes)
		if err != nil {
			continue
		}
		b.Write(raw)
	}
	return b.String()
}

// jsonStringValue is s as it appears inside a JSON body, quotes and escaping included, so that a
// substring search over the raw body cannot match a different field that merely contains the text.
func jsonStringValue(s string) string {
	encoded, err := json.Marshal(s)
	if err != nil {
		return `"` + s + `"`
	}
	return string(encoded)
}

// matching returns the recorded requests whose method and URL substring both match.
func (r *putRecorder) matching(method, urlPart string) []network.Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []network.Request
	for _, req := range r.sent {
		if req.Method == method && strings.Contains(req.URL, urlPart) {
			out = append(out, req)
		}
	}
	return out
}

// TestTheEditorDropsTheFindingItNoLongerShows is the one with the worst consequence of the three:
// peart-finding-editor's _save sends this.findingId with a body built from the form, and the form is
// seeded from _finding. A getFinding for the finding just left, resolving after the switch, used to
// write itself into _finding, so the editor showed finding A's content under finding B's id and the
// next save wrote A's text into B. Nothing on screen said so and no reload undid it.
//
// The guard is a counter of its own, _loadSeq, and deliberately not _loadedFindingId: that field is
// the lock accounting, read by willUpdate and both release paths to know whose lock this element may
// still hold. TestFindingEditorReleasesTheLockWhenLeavingAFinding is what judges that, and it stays
// judging it.
func TestTheEditorDropsTheFindingItNoLongerShows(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	leftID := app.Demo.FindingID[domain.SeverityCritical]
	stayID := app.Demo.FindingID[domain.SeverityHigh]
	left, err := app.Store.GetFinding(ctx0, app.Demo.EngagementID, leftID)
	if err != nil {
		t.Fatalf("GetFinding(left): %v", err)
	}
	stay, err := app.Store.GetFinding(ctx0, app.Demo.EngagementID, stayID)
	if err != nil {
		t.Fatalf("GetFinding(stay): %v", err)
	}

	ctx, cancel := newBrowserContext(ctx0)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)
	writes := recordWrites(ctx)

	editorShows := func(id string) string {
		return `(() => {
			const editor = document.querySelector("peart-finding-editor");
			return {
				done: !!editor && editor.findingId === "` + id + `" && editor.finding?.id === "` + id + `",
				seen: {
					findingId: editor ? editor.findingId : null,
					loadedId: editor ? editor.finding?.id ?? null : null,
					status: editor ? editor._status : null,
				},
			};
		})()`
	}

	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings screen",
			chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"the overview is there", chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery)},
		// Only the finding about to be left is held. Everything else, the second finding's own read
		// included, goes straight out, so the held one is guaranteed to be the last to arrive.
		Step{"hold the read of the finding that will be left",
			hold.holdPatterns(exactRead("*://*:*/api/v1/findings/" + leftID))},
		Step{"select it", SelectFindingFromOverview(left.Title)},
		Step{"its read is in flight", hold.waitPausedN(1)},
		Step{"switch to the other finding", ClickFoundSeeing(
			"the master-detail row for "+stay.Title,
			`Array.from(document.querySelectorAll(".peart-findings-row")).find(
				(row) => row.textContent.includes(`+jsString(stay.Title)+`))`,
			RowTextsExpr(".peart-findings-row"))},
		Step{"the editor is showing it", WaitFor("the editor on the finding switched to", editorShows(stayID))},
		Step{"let the read of the finding left through", hold.release()},
		Step{"that late answer has arrived", hold.waitReleasedFinished()},
		Step{"the editor is still showing the finding switched to",
			WaitFor("the editor still on the finding switched to, after the late answer landed",
				editorShows(stayID))},
		// Past the screen and into the write, which is what makes this site worse than the others:
		// the form is seeded here, from whatever _finding holds.
		Step{"enter edit mode", ClickWhenStill(".peart-finding-edit")},
		Step{"save", ClickWhenStill(".peart-finding-save")},
		Step{"the save finished", WaitFor("the editor to stop saving", `(() => {
			const editor = document.querySelector("peart-finding-editor");
			return {done: !!editor && editor._saving === false, seen: {saving: editor?._saving ?? null}};
		})()`)},
	)
	watcher.Assert(t)

	saves := writes.matching("PATCH", "/api/v1/findings/")
	if len(saves) != 1 {
		t.Fatalf("the page sent %d PATCH(es) to /findings/, want exactly 1: %+v", len(saves), saves)
	}
	if !strings.HasSuffix(saves[0].URL, "/findings/"+stayID) {
		t.Errorf("the save went to %s, want the finding on screen, /findings/%s", saves[0].URL, stayID)
	}
	body := requestBody(saves[0])
	if body == "" {
		t.Fatal("the PUT carried no recorded body, so this test cannot say what was written")
	}
	if !strings.Contains(body, jsonStringValue(stay.Title)) {
		t.Errorf("the save body does not carry the title of the finding on screen (%q):\n%s", stay.Title, body)
	}
	if strings.Contains(body, jsonStringValue(left.Title)) {
		t.Errorf("the save body carries the title of the finding that was left (%q), which is the whole"+
			" defect: the editor was showing one finding's content under another one's id:\n%s", left.Title, body)
	}

	after, err := app.Store.GetFinding(ctx0, app.Demo.EngagementID, stayID)
	if err != nil {
		t.Fatalf("GetFinding after save: %v", err)
	}
	if after.Title != stay.Title {
		t.Errorf("the finding on screen now reads %q, want %q unchanged: the save wrote the other"+
			" finding's content into it", after.Title, stay.Title)
	}
}

// TestTheImportPickerDropsTheSourceItLeft covers import-findings, where the late write is not shown
// so much as armed: _selectSource seeds _selectedIds from whatever list arrives, and that set is
// exactly what the import button sends. A list for a source the pentester has since changed away
// from used to arrive already ticked, offering the wrong engagement's findings for import.
func TestTheImportPickerDropsTheSourceItLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	target := mustEngagementTitled(t, app, "Destino da importacao")
	left := mustEngagementWithFinding(t, app, "Origem abandonada", "Achado da origem abandonada")
	stay := mustEngagementWithFinding(t, app, "Origem escolhida", "Achado da origem escolhida")

	ctx, cancel := newBrowserContext(ctx0)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	picked := `(() => {
		const el = document.querySelector("peart-import-findings");
		return {
			source: el ? el._sourceEngagementId : null,
			selected: el ? [...el._selectedIds] : null,
			listed: el ? el._findings.map((f) => f.title) : null,
		};
	})()`

	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the target engagement's dashboard",
			chromedp.Navigate(app.BaseURL() + "/engagement.html?id=" + target.ID)},
		Step{"open its settings drawer", ClickWhenStill(`[data-drawer="settings"]`)},
		Step{"the import picker is there",
			chromedp.WaitVisible(`dialog[data-section="settings"][open] #import-findings-source`, chromedp.ByQuery)},
		Step{"hold the findings read of the source about to be abandoned",
			hold.holdPatterns(exactRead("*://*:*/api/v1/engagements/" + left.ID + "/findings*"))},
		Step{"choose that source", selectImportSource(left.ID)},
		Step{"its read is in flight", hold.waitPausedN(1)},
		Step{"change to the other source", selectImportSource(stay.ID)},
		Step{"the other source's findings are listed", WaitFor("the chosen source's own findings", `(() => {
			const r = `+picked+`;
			return {
				done: r.source === "`+stay.ID+`" && r.listed?.length === 1 &&
					r.listed[0] === "Achado da origem escolhida",
				seen: r,
			};
		})()`)},
		Step{"let the abandoned source's read through", hold.release()},
		Step{"that late answer has arrived", hold.waitReleasedFinished()},
		Step{"the picker still belongs to the chosen source",
			WaitFor("the picker still on the chosen source after the late answer landed", `(() => {
			const r = `+picked+`;
			return {
				done: r.source === "`+stay.ID+`" && r.listed?.length === 1 &&
					r.listed[0] === "Achado da origem escolhida" && r.selected?.length === 1,
				seen: r,
			};
		})()`)},
	)
	watcher.Assert(t)

	var state struct {
		Source   string   `json:"source"`
		Selected []string `json:"selected"`
		Listed   []string `json:"listed"`
	}
	if err := browserrun.Run(ctx, chromedp.Evaluate(picked, &state)); err != nil {
		t.Fatalf("read the picker's own state: %v", err)
	}
	leftIDs := mustFindingIDs(t, app, left.ID)
	for _, id := range state.Selected {
		if leftIDs[id] {
			t.Errorf("the import selection carries finding %s, which belongs to the source that was left"+
				" (%s): the import button sends exactly this set", id, left.ID)
		}
	}
}

// selectImportSource picks one option in the import picker and fires the change the component
// listens for, which setting .value alone does not.
func selectImportSource(engagementID string) chromedp.Action {
	return chromedp.Evaluate(`(() => {
		const sel = document.querySelector("#import-findings-source");
		if (!sel) return false;
		sel.value = `+jsString(engagementID)+`;
		sel.dispatchEvent(new Event("change", {bubbles: true}));
		return sel.value === `+jsString(engagementID)+`;
	})()`, nil)
}

func mustEngagementTitled(t *testing.T, app *App, title string) store.Engagement {
	t.Helper()
	e, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: title,
	})
	if err != nil {
		t.Fatalf("CreateEngagement(%s): %v", title, err)
	}
	return e
}

func mustEngagementWithFinding(t *testing.T, app *App, title, findingTitle string) store.Engagement {
	t.Helper()
	ctx := context.Background()
	e := mustEngagementTitled(t, app, title)
	asset, err := app.Store.CreateAsset(ctx, e.ID, store.AssetInput{
		Name: "asset." + e.ID, Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset(%s): %v", title, err)
	}
	if _, err := app.Store.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: asset.ID, Title: findingTitle, Severity: domain.SeverityMedium,
	}, &app.Demo.Admin.UserID); err != nil {
		t.Fatalf("CreateFinding(%s): %v", findingTitle, err)
	}
	return e
}

func mustFindingIDs(t *testing.T, app *App, engagementID string) map[string]bool {
	t.Helper()
	findings, err := app.Store.ListFindings(context.Background(), engagementID, store.FindingFilter{}, "", "", 100)
	if err != nil {
		t.Fatalf("ListFindings(%s): %v", engagementID, err)
	}
	ids := map[string]bool{}
	for _, f := range findings {
		ids[f.ID] = true
	}
	return ids
}

// TestTheAnnotatorDropsTheEvidenceOfTheFindingItLeft is the worst of the eleven the inventory left,
// because the list it paints is where the actions take their target from: updateEvidence(item.id),
// deleteEvidence(item.id) and setEvidenceAnnotation(this._selectedId, ...) all read the rendered
// list. Finding A's evidence landing under finding B meant a click annotated or deleted evidence
// belonging to a finding nobody was looking at.
func TestTheAnnotatorDropsTheEvidenceOfTheFindingItLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	leftID := app.Demo.FindingID[domain.SeverityCritical]
	stayID := app.Demo.FindingID[domain.SeverityHigh]
	leftEvidence := []string{
		app.SeedEvidence(t, leftID, "left-one.png", 8, 8).ID,
		app.SeedEvidence(t, leftID, "left-two.png", 8, 8).ID,
	}
	stayEvidence := app.SeedEvidence(t, stayID, "stay-only.png", 8, 8).ID

	left, err := app.Store.GetFinding(ctx0, app.Demo.EngagementID, leftID)
	if err != nil {
		t.Fatalf("GetFinding(left): %v", err)
	}
	stay, err := app.Store.GetFinding(ctx0, app.Demo.EngagementID, stayID)
	if err != nil {
		t.Fatalf("GetFinding(stay): %v", err)
	}

	ctx, cancel := newBrowserContext(ctx0)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)
	writes := recordWrites(ctx)

	annotatorOn := func(id string, items int) string {
		return `(() => {
			const el = document.querySelector("peart-evidence-annotator");
			return {
				done: !!el && el.findingId === "` + id + `" && el._items.length === ` + strconv.Itoa(items) + `,
				seen: {
					findingId: el ? el.findingId : null,
					items: el ? el._items.map((i) => i.id) : null,
					status: el ? el._status : null,
				},
			};
		})()`
	}

	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings screen",
			chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"the overview is there", chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery)},
		Step{"hold the evidence read of the finding that will be left",
			hold.holdPatterns(exactRead("*://*:*/api/v1/findings/" + leftID + "/evidence"))},
		Step{"select it", SelectFindingFromOverview(left.Title)},
		Step{"its evidence read is in flight", hold.waitPausedN(1)},
		Step{"switch to the other finding", ClickFoundSeeing(
			"the master-detail row for "+stay.Title,
			`Array.from(document.querySelectorAll(".peart-findings-row")).find(
				(row) => row.textContent.includes(`+jsString(stay.Title)+`))`,
			RowTextsExpr(".peart-findings-row"))},
		Step{"the annotator is showing the other finding's own evidence",
			WaitFor("the annotator on the finding switched to", annotatorOn(stayID, 1))},
		Step{"let the read of the finding left through", hold.release()},
		Step{"that late answer has arrived", hold.waitReleasedFinished()},
		Step{"the annotator still shows only the other finding's evidence",
			WaitFor("the annotator still on the finding switched to, after the late answer landed",
				annotatorOn(stayID, 1))},
		// Past the screen and into the action, which is what makes this site the worst of the eleven.
		Step{"enter edit mode", ClickWhenStill(".peart-finding-edit")},
		// The annotator is mounted collapsed by findings-list, so the per-item actions are not in
		// the DOM until its own disclosure is opened.
		Step{"open the evidence section", ClickWhenStill(evidenceHeadingToggle)},
		Step{"its items are listed", chromedp.WaitVisible(".peart-evidence-delete", chromedp.ByQuery)},
		Step{"accept the delete confirmation without a dialog",
			chromedp.Evaluate(`window.confirm = () => true; 1`, nil)},
		Step{"delete the evidence the screen offers", ClickWhenStill(".peart-evidence-delete")},
		Step{"the delete landed", WaitFor("the annotator to hold no evidence", `(() => {
			const el = document.querySelector("peart-evidence-annotator");
			return {done: !!el && el._items.length === 0, seen: {items: el ? el._items.map((i) => i.id) : null}};
		})()`)},
	)
	watcher.Assert(t)

	deletes := writes.matching("DELETE", "/api/v1/evidence/")
	if len(deletes) != 1 {
		t.Fatalf("the page sent %d DELETE(s) to /evidence/, want exactly 1: %+v", len(deletes), deletes)
	}
	target := deletes[0].URL
	for _, id := range leftEvidence {
		if strings.HasSuffix(target, "/evidence/"+id) {
			t.Errorf("the delete went to %s, which is evidence of the finding that was left: the"+
				" annotator was offering one finding's evidence under another one's id", target)
		}
	}
	if !strings.HasSuffix(target, "/evidence/"+stayEvidence) {
		t.Errorf("the delete went to %s, want the one piece of evidence belonging to the finding on"+
			" screen, /evidence/%s", target, stayEvidence)
	}
}

// TestTheTechniquesPanelDropsTheLinksOfTheFindingItLeft is the one whose late write does not stay
// inside its own component: _loadLinks writes _links and dispatches
// peart-finding-techniques-changed, which finding-create.js and finding-editor.js both listen to,
// and the editor derives its compliance controls from what arrives there.
//
// The guard suppresses the write and the announce together, never one without the other, so what
// this test watches is whether a superseded load announces at all after the switch. Both findings
// here have no links, which is deliberate: it makes the assertion about the announce itself and not
// about a payload, so no methodology has to be seeded for the two to differ.
func TestTheTechniquesPanelDropsTheLinksOfTheFindingItLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	leftID := app.Demo.FindingID[domain.SeverityCritical]
	stayID := app.Demo.FindingID[domain.SeverityHigh]
	left, err := app.Store.GetFinding(ctx0, app.Demo.EngagementID, leftID)
	if err != nil {
		t.Fatalf("GetFinding(left): %v", err)
	}
	stay, err := app.Store.GetFinding(ctx0, app.Demo.EngagementID, stayID)
	if err != nil {
		t.Fatalf("GetFinding(stay): %v", err)
	}

	ctx, cancel := newBrowserContext(ctx0)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	var announcesAfterRelease int
	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the findings screen",
			chromedp.Navigate(app.BaseURL() + "/findings.html?engagement=" + app.Demo.EngagementID)},
		Step{"the overview is there", chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery)},
		Step{"count every announce from now on", chromedp.Evaluate(`(() => {
			window.__peartAnnounces = [];
			document.addEventListener("peart-finding-techniques-changed", (e) => {
				const el = document.querySelector("peart-finding-techniques");
				window.__peartAnnounces.push({findingId: el ? el.findingId : null, links: e.detail.links.length});
			});
			return 1;
		})()`, nil)},
		Step{"hold the technique links read of the finding that will be left",
			hold.holdPatterns(exactRead("*://*:*/api/v1/findings/" + leftID + "/techniques"))},
		Step{"select it", SelectFindingFromOverview(left.Title)},
		Step{"its links read is in flight", hold.waitPausedN(1)},
		Step{"switch to the other finding", ClickFoundSeeing(
			"the master-detail row for "+stay.Title,
			`Array.from(document.querySelectorAll(".peart-findings-row")).find(
				(row) => row.textContent.includes(`+jsString(stay.Title)+`))`,
			RowTextsExpr(".peart-findings-row"))},
		Step{"the panel is on the other finding and has announced for it",
			WaitFor("an announce made while the panel is on the finding switched to", `(() => {
			const el = document.querySelector("peart-finding-techniques");
			const mine = (window.__peartAnnounces ?? []).filter((a) => a.findingId === "`+stayID+`");
			return {
				done: !!el && el.findingId === "`+stayID+`" && mine.length >= 1,
				seen: {findingId: el ? el.findingId : null, announces: window.__peartAnnounces ?? []},
			};
		})()`)},
		// The mark: everything after it can only come from the load that was superseded.
		Step{"mark the announces seen so far",
			chromedp.Evaluate(`(() => { window.__peartMark = window.__peartAnnounces.length; return 1; })()`, nil)},
		Step{"let the read of the finding left through", hold.release()},
		Step{"that late answer has arrived", hold.waitReleasedFinished()},
		Step{"give any announce it would make time to arrive", chromedp.Sleep(1500 * time.Millisecond)},
		Step{"count what arrived after the mark", chromedp.Evaluate(
			`window.__peartAnnounces.length - window.__peartMark`, &announcesAfterRelease)},
	)
	watcher.Assert(t)

	if announcesAfterRelease != 0 {
		var all string
		if err := browserrun.Run(ctx, chromedp.Evaluate(
			`JSON.stringify(window.__peartAnnounces)`, &all)); err != nil {
			t.Logf("read the announce log: %v", err)
		}
		t.Errorf("the superseded links read announced %d time(s) after being overtaken: the late list"+
			" does not stay inside this component, it reaches finding-editor's own compliance"+
			" derivation through this event. Announces: %s", announcesAfterRelease, all)
	}
}

// TestTheClientDrawerDropsThePortalAccountsOfTheClientItLeft is the display half of the three: the
// drawer shows client A's portal accounts under client B. The delete route does scope
// (store.DeletePortalAccount filters on client_id and turns a miss into ErrNotFound), measured for
// this task, so the worst case is a refusal the operator cannot explain rather than the wrong
// client losing an account.
func TestTheClientDrawerDropsThePortalAccountsOfTheClientItLeft(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	left, err := app.Store.CreateClient(ctx0, store.ClientInput{
		LegalName: "Cliente Deixado S.A.", DisplayName: "Cliente Deixado",
	})
	if err != nil {
		t.Fatalf("CreateClient(left): %v", err)
	}
	stay, err := app.Store.CreateClient(ctx0, store.ClientInput{
		LegalName: "Cliente Escolhido S.A.", DisplayName: "Cliente Escolhido",
	})
	if err != nil {
		t.Fatalf("CreateClient(stay): %v", err)
	}
	leftAccount, err := app.Store.CreatePortalAccount(ctx0, store.AdminActor(app.Demo.Admin.UserID),
		"deixado@example.com", "Conta Do Deixado", left.ID, "placeholder-hash", "token-hash",
		time.Now().UTC().Add(48*time.Hour))
	if err != nil {
		t.Fatalf("CreatePortalAccount(left): %v", err)
	}

	ctx, cancel := newBrowserContext(ctx0)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	openEdit := func(name string) chromedp.Action {
		return ClickFoundSeeing("the edit button of the client row for "+name,
			`Array.from(document.querySelectorAll("peart-client-list tbody tr")).find(
				(row) => row.textContent.includes(`+jsString(name)+`))
				?.querySelector(".peart-user-row-actions button")`,
			RowTextsExpr("peart-client-list tbody tr"))
	}
	drawerState := `(() => {
		const el = document.querySelector("peart-client-list");
		return {editing: el ? el._editingId : null, accounts: el ? el._portalAccounts.map((a) => a.id) : null};
	})()`

	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the clients screen", chromedp.Navigate(app.BaseURL() + "/clients.html")},
		Step{"the client table is there", chromedp.WaitVisible("peart-client-list tbody tr", chromedp.ByQuery)},
		Step{"hold the portal-accounts read of the client that will be left",
			hold.holdPatterns(exactRead("*://*:*/api/v1/clients/" + left.ID + "/portal-accounts"))},
		// Not "open then close": _openEditDrawer awaits this very read before calling showModal, so
		// holding it keeps that drawer shut. The supersession a user really produces is simpler --
		// the row buttons stay live while nothing is open, so pressing the second client's Edit
		// before the first one's read comes back is one ordinary double click apart.
		Step{"press Edit on the client that will be left", openEdit("Cliente Deixado")},
		Step{"its portal-accounts read is in flight", hold.waitPausedN(1)},
		Step{"press Edit on the other client", openEdit("Cliente Escolhido")},
		Step{"the drawer is on the other client",
			WaitFor("the drawer editing the client switched to", `(() => {
			const s = `+drawerState+`;
			return {done: s.editing === "`+stay.ID+`", seen: s};
		})()`)},
		Step{"let the read of the client left through", hold.release()},
		Step{"that late answer has arrived", hold.waitReleasedFinished()},
		Step{"the drawer still shows no account of the client left",
			WaitFor("the drawer holding none of the other client's accounts", `(() => {
			const s = `+drawerState+`;
			return {
				done: s.editing === "`+stay.ID+`" && !(s.accounts ?? []).includes("`+leftAccount+`"),
				seen: s,
			};
		})()`)},
	)
	watcher.Assert(t)
}
