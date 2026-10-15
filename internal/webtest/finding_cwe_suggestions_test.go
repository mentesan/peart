// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strconv"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// mappingFormExpr reads the curation row's own suggestion wiring: whether the code input points at a
// datalist, whether that datalist exists, and what it offers. Read off the rendered DOM because
// "the browser offers these" is exactly what the list attribute plus a matching datalist means --
// a datalist nothing points at offers nothing.
const mappingFormExpr = `(() => {
	const form = document.querySelector(".peart-finding-mapping-form");
	if (!form) return null;
	const code = form.querySelectorAll("input")[0];
	const listId = code.getAttribute("list");
	const datalist = listId ? document.getElementById(listId) : null;
	return {
		listAttr: listId ?? "",
		datalistPresent: !!datalist,
		wired: !!datalist && datalist.id === listId,
		options: datalist ? Array.from(datalist.querySelectorAll("option")).map((o) => o.value) : [],
		titles: datalist ? Array.from(datalist.querySelectorAll("option")).map((o) => o.textContent.trim()) : [],
		codeValue: code.value,
		labelValue: form.querySelectorAll("input")[1].value,
	};
})()`

// mappingForm is what mappingFormExpr returns.
type mappingForm struct {
	ListAttr        string   `json:"listAttr"`
	DatalistPresent bool     `json:"datalistPresent"`
	Wired           bool     `json:"wired"`
	Options         []string `json:"options"`
	Titles          []string `json:"titles"`
	CodeValue       string   `json:"codeValue"`
	LabelValue      string   `json:"labelValue"`
}

// setMappingFieldExpr drives one field of the curation row the way typing or picking does: set the
// value, then dispatch the event the component listens for.
func setMappingFieldExpr(index int, value string) string {
	return `(() => {
		const form = document.querySelector(".peart-finding-mapping-form");
		const input = form.querySelectorAll("input")[` + strconv.Itoa(index) + `];
		input.value = ` + jsString(value) + `;
		input.dispatchEvent(new Event("input", { bubbles: true }));
		return true;
	})()`
}

// setTaxonomyExpr picks a taxonomy in the curation row's own select.
func setTaxonomyExpr(taxonomy string) string {
	return `(() => {
		const select = document.querySelector(".peart-finding-mapping-form select");
		select.value = ` + jsString(taxonomy) + `;
		select.dispatchEvent(new Event("change", { bubbles: true }));
		return true;
	})()`
}

// openMappingCuration opens a finding's editor, where the curation row lives.
func openMappingCuration(baseURL, findingID string, admin DemoUser) chromedp.Tasks {
	return chromedp.Tasks{
		LoginAs(baseURL, admin),
		chromedp.Navigate(baseURL + "/finding.html?id=" + findingID),
		chromedp.WaitVisible(".peart-finding-edit", chromedp.ByQuery),
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-finding-mapping-form", chromedp.ByQuery),
	}
}

// TestCweSuggestionsAreOfferedUnderTheCweTaxonomy is what this task adds: the cause-and-defence CWE
// layer the technique catalogue deliberately does not carry is one pick away when curating, and only
// where it belongs. Under any other taxonomy the suggestions are CWE codes answering in the wrong
// vocabulary, so nothing is offered at all.
func TestCweSuggestionsAreOfferedUnderTheCweTaxonomy(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var underCwe, underOwasp, underCapec *mappingForm
	if err := browserrun.Run(ctx,
		openMappingCuration(app.BaseURL(), app.Demo.FindingID["high"], app.Demo.Admin),
		// cwe is the taxonomy the row opens on.
		chromedp.Evaluate(mappingFormExpr, &underCwe),
		chromedp.Evaluate(setTaxonomyExpr("owasp"), nil),
		chromedp.Evaluate(mappingFormExpr, &underOwasp),
		chromedp.Evaluate(setTaxonomyExpr("capec"), nil),
		chromedp.Evaluate(mappingFormExpr, &underCapec),
	); err != nil {
		t.Fatalf("chromedp.Run (read the curation row under three taxonomies): %v", err)
	}
	if underCwe == nil {
		t.Fatal("no curation row on the editor at all")
	}

	if underCwe.ListAttr == "" {
		t.Error("the code input carries no list attribute under the cwe taxonomy: a datalist nothing " +
			"points at offers nothing")
	}
	if !underCwe.Wired {
		t.Errorf("the code input points at %q and no datalist with that id exists", underCwe.ListAttr)
	}
	if len(underCwe.Options) == 0 {
		t.Error("the datalist offers no options at all")
	}
	// The defence layer the technique catalogue does not carry: these five appear in no technique.
	for _, want := range []string{"CWE-116", "CWE-707", "CWE-1173", "CWE-602", "CWE-807"} {
		found := false
		for _, option := range underCwe.Options {
			if option == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%s is not offered; it is one of the codes no technique carries, which is the whole "+
				"reason for this list", want)
		}
	}
	// Every option carries its title, since that is what gets filled in on a pick.
	for i, title := range underCwe.Titles {
		if title == "" {
			t.Errorf("option %d (%s) is offered with no title", i, underCwe.Options[i])
		}
	}

	for _, tc := range []struct {
		taxonomy string
		form     *mappingForm
	}{{"owasp", underOwasp}, {"capec", underCapec}} {
		if tc.form == nil {
			t.Fatalf("no curation row under the %s taxonomy", tc.taxonomy)
		}
		if tc.form.ListAttr != "" {
			t.Errorf("the code input still points at %q under the %s taxonomy: CWE codes are an answer in "+
				"the wrong vocabulary there", tc.form.ListAttr, tc.taxonomy)
		}
		if tc.form.DatalistPresent {
			t.Errorf("the CWE datalist is still in the DOM under the %s taxonomy", tc.taxonomy)
		}
	}
	watcher.Assert(t)
}

// TestPickingACweSuggestionFillsTheTitleWithoutOverwriting is the two-click promise, and its limit:
// the title arrives for whoever did not want to type it, and never replaces wording someone chose.
func TestPickingACweSuggestionFillsTheTitleWithoutOverwriting(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const ownWording = "Validação de entrada ausente no parâmetro de busca"
	var filled, kept, freeText, partial *mappingForm
	if err := browserrun.Run(ctx,
		openMappingCuration(app.BaseURL(), app.Demo.FindingID["medium"], app.Demo.Admin),

		// Empty label: picking a suggestion brings its title.
		chromedp.Evaluate(setMappingFieldExpr(0, "CWE-116"), nil),
		chromedp.Evaluate(mappingFormExpr, &filled),

		// A half-typed code that is nobody's code yet must not pull a title in behind it.
		chromedp.Evaluate(setMappingFieldExpr(1, ""), nil),
		chromedp.Evaluate(setMappingFieldExpr(0, "CWE-11"), nil),
		chromedp.Evaluate(mappingFormExpr, &partial),

		// Label already written by hand: a later pick leaves it alone.
		chromedp.Evaluate(setMappingFieldExpr(1, ownWording), nil),
		chromedp.Evaluate(setMappingFieldExpr(0, "CWE-707"), nil),
		chromedp.Evaluate(mappingFormExpr, &kept),

		// A CWE outside the list still works, code and title both free.
		chromedp.Evaluate(setMappingFieldExpr(1, ""), nil),
		chromedp.Evaluate(setMappingFieldExpr(0, "CWE-352"), nil),
		chromedp.Evaluate(setMappingFieldExpr(1, "Cross-Site Request Forgery"), nil),
		chromedp.Evaluate(mappingFormExpr, &freeText),
	); err != nil {
		t.Fatalf("chromedp.Run (drive the curation row): %v", err)
	}

	if filled.LabelValue != "Improper Encoding or Escaping of Output" {
		t.Errorf("picking CWE-116 left the title as %q, want MITRE's own name filled in", filled.LabelValue)
	}
	if partial.LabelValue != "" {
		t.Errorf("a half-typed CWE-11 filled the title with %q: only an exact code match may bring a title",
			partial.LabelValue)
	}
	if kept.LabelValue != ownWording {
		t.Errorf("picking CWE-707 overwrote the typed title with %q, want %q kept: the suggestion helps "+
			"whoever did not want to type, and must not undo the work of whoever did",
			kept.LabelValue, ownWording)
	}
	if freeText.CodeValue != "CWE-352" || freeText.LabelValue != "Cross-Site Request Forgery" {
		t.Errorf("a CWE outside the list came out as %q/%q: the code field stays free text",
			freeText.CodeValue, freeText.LabelValue)
	}
	watcher.Assert(t)
}

// TestCweSuggestionTitlesMatchTheShippedList pins the titles to the module that ships them, so an
// edit to one and not the other is caught here. The titles themselves were read from
// cwe.mitre.org/data/definitions/<id>.html when the list was written; this is the check that they
// still reach the screen intact, not a second copy of the source of truth.
func TestCweSuggestionTitlesMatchTheShippedList(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var shipped []struct {
		Code  string `json:"code"`
		Title string `json:"title"`
	}
	var rendered *mappingForm
	if err := browserrun.Run(ctx,
		openMappingCuration(app.BaseURL(), app.Demo.FindingID["low"], app.Demo.Admin),
		chromedp.Evaluate(`(async () => (await import("/js/cwe-suggestions.js")).CWE_SUGGESTIONS)()`,
			&shipped, awaitPromise),
		chromedp.Evaluate(mappingFormExpr, &rendered),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if len(shipped) == 0 {
		t.Fatal("the shipped suggestion list is empty")
	}
	if len(rendered.Options) != len(shipped) {
		t.Fatalf("the datalist renders %d options for %d shipped suggestions", len(rendered.Options), len(shipped))
	}
	for i, suggestion := range shipped {
		if rendered.Options[i] != suggestion.Code {
			t.Errorf("option %d is %q, want the shipped %q", i, rendered.Options[i], suggestion.Code)
		}
		if rendered.Titles[i] != suggestion.Title {
			t.Errorf("option %d (%s) shows %q, want the shipped %q", i, suggestion.Code, rendered.Titles[i],
				suggestion.Title)
		}
		if suggestion.Title == "" {
			t.Errorf("%s ships with no title", suggestion.Code)
		}
	}
	watcher.Assert(t)
}
