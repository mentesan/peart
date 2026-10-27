// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// mappingChipsExpr reads the Mappings card as the pentester sees it: every chip's code, whether it
// is marked curated, and whether it offers a remove button. Read off the rendered card rather than
// the component's state, since "the card distinguishes the two" is the thing being asserted.
const mappingChipsExpr = `Array.from(document.querySelectorAll(".peart-finding-mapping-chip")).map((chip) => ({
	code: chip.querySelector("b").textContent.trim(),
	curated: chip.classList.contains("peart-finding-mapping-chip--curated"),
	origin: chip.querySelector(".peart-finding-mapping-origin")?.textContent.trim() ?? "",
	removable: chip.querySelector(".peart-finding-mapping-remove") !== null,
}))`

// mappingChip is one row of mappingChipsExpr.
type mappingChip struct {
	Code      string `json:"code"`
	Curated   bool   `json:"curated"`
	Origin    string `json:"origin"`
	Removable bool   `json:"removable"`
}

// addMappingExpr fills the curation row and submits it, the way a pentester would, and waits until
// the card has caught up with the response rather than returning into a race.
func addMappingExpr(taxonomy, code, label string) string {
	return `(async () => {
		const form = document.querySelector(".peart-finding-mapping-form");
		const select = form.querySelector("select");
		select.value = ` + jsString(taxonomy) + `;
		select.dispatchEvent(new Event("change", { bubbles: true }));
		const [codeInput, labelInput] = form.querySelectorAll("input");
		codeInput.value = ` + jsString(code) + `;
		codeInput.dispatchEvent(new Event("input", { bubbles: true }));
		labelInput.value = ` + jsString(label) + `;
		labelInput.dispatchEvent(new Event("input", { bubbles: true }));
		form.querySelector("button[type=submit]").click();

		return true;
	})()`
}

// curatedChipAppeared waits for a chip that is marked curated, not merely for one carrying this
// code: when the code being added is one a linked technique already maps, an inherited chip with
// that code is already on screen and would satisfy the weaker wait before the request had even
// landed.
func curatedChipAppeared(code string) chromedp.Action {
	return WaitFor("a curated chip carrying "+code, `(() => {
		const curated = Array.from(document.querySelectorAll(".peart-finding-mapping-chip--curated b"))
			.map((b) => b.textContent.trim());
		const all = Array.from(document.querySelectorAll(".peart-finding-mapping-chip b"))
			.map((b) => b.textContent.trim());
		return {done: curated.includes(`+jsString(code)+`), seen: {curated: curated, all: all}};
	})()`)
}

// addMapping fills the curation row, submits it and waits for the curated chip it should produce,
// writing "added" into out so the assertion that names the code stays as it was.
func addMapping(taxonomy, code, label string, out *string) chromedp.Action {
	return chromedp.Tasks{
		chromedp.Evaluate(addMappingExpr(taxonomy, code, label), nil, awaitPromise),
		curatedChipAppeared(code),
		chromedp.Evaluate(`"added"`, out),
	}
}

// jsString quotes s as a JavaScript string literal. strconv.Quote produces Go syntax, which is a
// superset here for the plain identifiers these tests use, but JSON quoting is the honest answer for
// anything embedded in a script.
func jsString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// mappingCurationFixture is a finding created from a technique whose mappings this test wrote, so the
// inherited half of the card is a known set rather than whatever the bundled catalogue carries today.
type mappingCurationFixture struct {
	engagementID string
	findingID    string
}

func newMappingCurationFixture(t *testing.T, app *App) mappingCurationFixture {
	t.Helper()
	ctx := context.Background()

	engagement, err := app.Store.CreateEngagement(ctx, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento com curadoria de mapeamento",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	asset, err := app.Store.CreateAsset(ctx, engagement.ID, store.AssetInput{
		Name: "mapping.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}

	// The bundled execution plane is not part of App's own seed, so a test that needs a technique
	// imports it, the way cockpit_test.go's own fixture does.
	if _, _, err := store.ImportBundledExecutionPlane(ctx, app.Store); err != nil {
		t.Fatalf("ImportBundledExecutionPlane: %v", err)
	}
	methodology, err := app.Store.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	var stepID, techniqueID string
	for _, st := range methodology.Steps {
		if len(st.Techniques) > 0 {
			stepID, techniqueID = st.ID, st.Techniques[0].TechniqueID
			break
		}
	}
	if techniqueID == "" {
		t.Fatal("no technique in the bundled methodology to link a finding to")
	}
	if err := app.Store.ReplaceTechniqueMappings(ctx, techniqueID, []store.TechniqueMapping{
		{Framework: "CWE", Code: "CWE-79", Title: "Cross-site Scripting"},
		{Framework: "WSTG", Code: "WSTG-INPV-02", Version: "4.2"},
	}); err != nil {
		t.Fatalf("ReplaceTechniqueMappings: %v", err)
	}

	findingID, err := app.Store.CreateFindingFromTechnique(ctx, engagement.ID, asset.ID, stepID, techniqueID,
		store.FindingInput{Title: "Achado com mapeamentos", Severity: domain.SeverityHigh}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}
	return mappingCurationFixture{engagementID: engagement.ID, findingID: findingID}
}

// openFindingEditor navigates to a finding and puts it in edit mode, where the rail's Mappings card
// with its curation row lives.
func openFindingEditor(baseURL, findingID string, admin DemoUser) chromedp.Tasks {
	return chromedp.Tasks{
		LoginAs(baseURL, admin),
		chromedp.Navigate(baseURL + "/finding.html?id=" + findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-finding-mapping-chip", chromedp.ByQuery),
	}
}

// TestMappingCardMarksProvenanceAndCuratesTheFindingsOwn is the whole of this task's editor half in
// one flow: the card tells inherited from curated, only the curated one can be removed, adding writes
// to the finding, and removing takes away exactly the one named.
func TestMappingCardMarksProvenanceAndCuratesTheFindingsOwn(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingCurationFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var chips []mappingChip
	if err := browserrun.Run(ctx,
		openFindingEditor(app.BaseURL(), fx.findingID, app.Demo.Admin),
		chromedp.Evaluate(mappingChipsExpr, &chips),
	); err != nil {
		t.Fatalf("chromedp.Run (open the editor): %v", err)
	}

	// Inherited only, to start: this finding has none of its own.
	if len(chips) != 2 {
		t.Fatalf("card shows %d chip(s) before any curation (%+v), want the technique's two", len(chips), chips)
	}
	for _, chip := range chips {
		if chip.Curated {
			t.Errorf("chip %q is marked curated before anything was curated", chip.Code)
		}
		if chip.Removable {
			t.Errorf("chip %q offers a remove button, but an inherited mapping cannot be removed here", chip.Code)
		}
		if chip.Origin == "" {
			t.Errorf("chip %q carries no provenance label at all", chip.Code)
		}
	}

	// Named before it is used: the creation screen hides this form (task CREATION-CURATION-FORM-HIDDEN)
	// and a condition put the wrong way round would hide it here too, which the curation below would
	// otherwise report as a TypeError from this file's own JavaScript.
	var formOnScreen bool
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`!!document.querySelector(".peart-finding-form .peart-finding-mapping-form")`,
			&formOnScreen),
	); err != nil {
		t.Fatalf("chromedp.Run (look for the curation form): %v", err)
	}
	if !formOnScreen {
		t.Fatal("the editor of a saved finding draws no curation form: curation is available here, and this " +
			"is where it lives")
	}

	var added string
	if err := browserrun.Run(ctx,
		addMapping("cwe", "CWE-20", "Improper Input Validation", &added),
		chromedp.Evaluate(mappingChipsExpr, &chips),
	); err != nil {
		t.Fatalf("chromedp.Run (add CWE-20): %v", err)
	}
	if added != "added" {
		t.Fatalf("adding CWE-20: %s", added)
	}

	byCode := map[string]mappingChip{}
	for _, chip := range chips {
		if _, dup := byCode[chip.Code]; dup {
			t.Errorf("chip %q appears more than once on the card", chip.Code)
		}
		byCode[chip.Code] = chip
	}
	curated, ok := byCode["CWE-20"]
	if !ok {
		t.Fatalf("CWE-20 is missing from the card after being added: %+v", chips)
	}
	if !curated.Curated || !curated.Removable {
		t.Errorf("CWE-20 = %+v, want it marked curated and removable", curated)
	}
	if inherited, ok := byCode["CWE-79"]; !ok || inherited.Curated || inherited.Removable {
		t.Errorf("the inherited CWE-79 changed when a curated mapping was added: %+v", byCode)
	}

	// The finding's own row is what was written, and only it.
	own, err := app.Store.GetFinding(context.Background(), fx.engagementID, fx.findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if len(own.Mappings) != 1 || own.Mappings[0].Code != "CWE-20" {
		t.Fatalf("the finding's own mappings are %+v, want exactly the curated CWE-20 -- an inherited mapping "+
			"reaching this table would stop the next catalogue correction from reaching this finding",
			own.Mappings)
	}
	if own.Mappings[0].Taxonomy != "cwe" || own.Mappings[0].Label != "Improper Input Validation" {
		t.Errorf("stored mapping = %+v, want the taxonomy and label the form sent", own.Mappings[0])
	}

	// A second one, then remove the first: removal must take away exactly what was named.
	if err := browserrun.Run(ctx,
		addMapping("cwe", "CWE-116", "Improper Encoding or Escaping of Output", &added),
	); err != nil {
		t.Fatalf("chromedp.Run (add CWE-116): %v", err)
	}
	if added != "added" {
		t.Fatalf("adding CWE-116: %s", added)
	}

	var removed string
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`(() => {
			const chip = Array.from(document.querySelectorAll(".peart-finding-mapping-chip"))
				.find((c) => c.querySelector("b").textContent.trim() === "CWE-20");
			chip.querySelector(".peart-finding-mapping-remove").click();
			return true;
		})()`, nil),
		WaitFor("the CWE-20 chip to go", `(() => {
			const codes = Array.from(document.querySelectorAll(".peart-finding-mapping-chip b"))
				.map((b) => b.textContent.trim());
			return {done: !codes.includes("CWE-20"), seen: {codes: codes}};
		})()`),
		chromedp.Evaluate(`"removed"`, &removed),
		chromedp.Evaluate(mappingChipsExpr, &chips),
	); err != nil {
		t.Fatalf("chromedp.Run (remove CWE-20): %v", err)
	}
	if removed != "removed" {
		t.Fatalf("removing CWE-20: %s", removed)
	}

	own, err = app.Store.GetFinding(context.Background(), fx.engagementID, fx.findingID)
	if err != nil {
		t.Fatalf("GetFinding after the removal: %v", err)
	}
	if len(own.Mappings) != 1 || own.Mappings[0].Code != "CWE-116" {
		t.Errorf("after removing CWE-20 the finding's own mappings are %+v, want only CWE-116 left -- removing "+
			"one must not clear the set", own.Mappings)
	}
	watcher.Assert(t)
}

// TestMappingCardRefusesAnEmptyCodeBeforeCalling keeps the round trip out of a mistake the form can
// see for itself, and shows the same field error the rest of the editor uses.
func TestMappingCardRefusesAnEmptyCodeBeforeCalling(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingCurationFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Counted through CDP network events rather than by wrapping window.fetch: that was tried on this
	// codebase and intercepted none of the application's own requests, for a reason never pinned down
	// -- the wrapper installs, and counts zero. Network events observe what the browser actually sent,
	// which is the question anyway. And the count is the assertion this test exists for -- the server
	// refuses an empty code as well, so "an error appeared" and "nothing was written" are both
	// satisfied whether the form checked for itself or learned it from a 422, and only the absence of
	// the request tells those apart.
	var errorText string
	var chipCount int
	mappingRequests := countMappingRequests(ctx)
	if err := browserrun.Run(ctx,
		openFindingEditor(app.BaseURL(), fx.findingID, app.Demo.Admin),
		chromedp.Evaluate(`(() => {
			const form = document.querySelector(".peart-finding-mapping-form");
			form.querySelector("button[type=submit]").click();
			return true;
		})()`, nil),
		WaitFor("the empty submit to put a field error beside the curation row", `(() => {
			const form = document.querySelector(".peart-finding-mapping-form");
			const err = form?.parentElement.querySelector(".peart-field-error");
			return {done: !!err, seen: {error: err ? err.textContent.trim() : null, form: !!form}};
		})()`),
		chromedp.Evaluate(`(document.querySelector(".peart-finding-mapping-form")
			?.parentElement.querySelector(".peart-field-error")?.textContent.trim() ?? "")`, &errorText),
		chromedp.Evaluate(`document.querySelectorAll(".peart-finding-mapping-chip").length`, &chipCount),
	); err != nil {
		t.Fatalf("chromedp.Run (submit an empty code): %v", err)
	}
	if got := mappingRequests(); got != 0 {
		t.Errorf("an empty code produced %d request(s) to the mappings route, want none: the form can see this "+
			"mistake itself, and a round trip to be told what it already knows is the worse answer", got)
	}
	if errorText == "" {
		t.Error("submitting an empty code produced no field error at all")
	}
	if chipCount != 2 {
		t.Errorf("card shows %d chips after an empty submit, want the technique's two unchanged", chipCount)
	}

	own, err := app.Store.GetFinding(context.Background(), fx.engagementID, fx.findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if len(own.Mappings) != 0 {
		t.Errorf("an empty code reached the server and wrote %+v", own.Mappings)
	}
	watcher.Assert(t)
}

// TestMappingCardOffersOnlyTheFourAcceptedTaxonomies pins the picker to what the API accepts: a
// fifth option would only ever produce a request the server refuses.
func TestMappingCardOffersOnlyTheFourAcceptedTaxonomies(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingCurationFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var values []string
	if err := browserrun.Run(ctx,
		openFindingEditor(app.BaseURL(), fx.findingID, app.Demo.Admin),
		chromedp.Evaluate(`Array.from(
			document.querySelectorAll(".peart-finding-mapping-form select option")
		).map((o) => o.value)`, &values),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	want := "capec,cwe,other,owasp"
	got := append([]string(nil), values...)
	sortStrings(got)
	if strings.Join(got, ",") != want {
		t.Errorf("taxonomy options = %v, want exactly %s", values, want)
	}
	watcher.Assert(t)
}

// countMappingRequests starts watching this browser context for requests to a finding's mappings
// route and returns a reader of how many have been seen. Registered before the navigation that
// matters, since chromedp.ListenTarget only sees events emitted after the listener exists.
func countMappingRequests(ctx context.Context) func() int {
	var mu sync.Mutex
	count := 0
	chromedp.ListenTarget(ctx, func(ev any) {
		sent, ok := ev.(*network.EventRequestWillBeSent)
		// PUT only. The card reads its own contents from GET /findings/{id}/mappings now, and those
		// reads are not what this counts: the question is whether the form sent a write it could have
		// known would be refused. Counting every request to the path would have made "the card
		// rendered" indistinguishable from "an empty code was submitted".
		if !ok || sent.Request.Method != http.MethodPut || !strings.HasSuffix(sent.Request.URL, "/mappings") {
			return
		}
		mu.Lock()
		count++
		mu.Unlock()
	})
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return count
	}
}

// sortStrings is sort.Strings, kept local so this file's imports stay to what it actually drives.
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// TestMappingCurationIsHiddenWhileCreating covers the surface that has no finding id yet. The curation
// row used to render there disabled, with a note saying when it becomes available; what that produced
// was a form-shaped thing that refuses the gesture it invites, reported by the pentester who clicked
// the fields and went looking for a stale build (task CREATION-CURATION-FORM-HIDDEN).
//
// The note stays, in its place, so the feature is not one nobody discovers. And the card is asserted
// to still show what the linked technique contributes: hiding the row must not be achieved by leaving
// the card empty, which would trade one defect for a worse one.
func TestMappingCurationIsHiddenWhileCreating(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const create = "peart-finding-create"
	const card = create + " .peart-finding-mapping-chips"
	var controls int
	var note string
	var chips []string
	if err := browserrun.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		OpenFindingCreate(),
		// A technique linked here is what gives the card something inherited to show, which is what
		// makes "the row is gone" different from "the card is empty".
		ClickWhenStill(create+" .peart-finding-technique-add-toggle"),
		chromedp.Poll(`(() => {
			const select = document.querySelector("`+create+` select[name='link_technique']");
			return !!select && select.options.length > 1;
		})()`, nil),
		chromedp.Evaluate(`(() => {
			const select = document.querySelector("`+create+` select[name='link_technique']");
			select.value = select.options[1].value;
			select.dispatchEvent(new Event("change", { bubbles: true }));
		})()`, nil),
		ClickWhenStill(create+" .peart-finding-technique-add button"),
		chromedp.WaitVisible(card+" .peart-finding-mapping-chip", chromedp.ByQuery),

		chromedp.Evaluate(`document.querySelectorAll(
			"`+create+` .peart-finding-mapping-form, " +
			"`+create+` .peart-finding-mapping-form select, " +
			"`+create+` .peart-finding-mapping-form input, " +
			"`+create+` .peart-finding-mapping-form button"
		).length`, &controls),
		chromedp.Evaluate(`(() => {
			const chips = document.querySelector("`+card+`");
			const body = chips?.closest(".peart-card-body");
			const notes = Array.from(body?.querySelectorAll(".peart-card-empty") ?? []);
			return notes.length === 0 ? "" : notes[notes.length - 1].textContent.trim();
		})()`, &note),
		chromedp.Evaluate(`Array.from(document.querySelectorAll("`+card+` .peart-finding-mapping-chip b"))
			.map((b) => b.textContent.trim())`, &chips),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if controls != 0 {
		t.Errorf("the creation card still draws %d curation control(s), want none: a disabled form still "+
			"reads as a form", controls)
	}
	if note == "" {
		t.Error("the card says nothing about curation being available after saving: hidden without the note " +
			"is a feature nobody finds")
	}
	if len(chips) == 0 {
		t.Error("the card shows no inherited chip: hiding the curation row may not be done by emptying the " +
			"card")
	}
}

// TestMappingCardShowsOneChipWhenCuratedMatchesInherited is the dedup rule of the published union
// (internal/store's own unionFindingMappings) applied to the screen, and the reason the card
// normalizes inherited mappings before comparing them at all. Curating the same code a technique
// already maps must leave one chip, marked curated and carrying the pentester's own wording -- not
// two chips saying the same thing, and not a screen that disagrees with the report.
func TestMappingCardShowsOneChipWhenCuratedMatchesInherited(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingCurationFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// CWE-79 is one of the fixture technique's own mappings, so this collides on purpose.
	var added string
	var chips []mappingChip
	if err := browserrun.Run(ctx,
		openFindingEditor(app.BaseURL(), fx.findingID, app.Demo.Admin),
		addMapping("cwe", "CWE-79", "XSS refletido no campo de busca", &added),
		chromedp.Evaluate(mappingChipsExpr, &chips),
	); err != nil {
		t.Fatalf("chromedp.Run (curate a code the technique already maps): %v", err)
	}
	if added != "added" {
		t.Fatalf("adding CWE-79: %s", added)
	}

	var matching []mappingChip
	for _, chip := range chips {
		if chip.Code == "CWE-79" {
			matching = append(matching, chip)
		}
	}
	if len(matching) != 1 {
		t.Fatalf("CWE-79 appears %d times on the card (%+v), want once: the curated entry and the inherited "+
			"one normalize to the same taxonomy and code", len(matching), chips)
	}
	if !matching[0].Curated || !matching[0].Removable {
		t.Errorf("the surviving CWE-79 chip = %+v, want the curated one to have won the tie", matching[0])
	}

	// And the inherited WSTG mapping is untouched beside it, so this proves dedup and not a card that
	// simply dropped everything inherited the moment anything was curated.
	var wstg *mappingChip
	for i := range chips {
		if chips[i].Code == "WSTG-INPV-02" {
			wstg = &chips[i]
		}
	}
	if wstg == nil {
		t.Fatalf("the inherited WSTG-INPV-02 disappeared once a colliding code was curated: %+v", chips)
	}
	if wstg.Curated {
		t.Errorf("WSTG-INPV-02 = %+v, want it still marked inherited", *wstg)
	}
	watcher.Assert(t)
}
