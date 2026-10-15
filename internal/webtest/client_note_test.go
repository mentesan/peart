// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
	"gopkg.in/yaml.v3"
)

// corpusPath is the one file the whole system answers to for what hostile input is: internal/content
// and the three report writers already read it, and this suite joins them rather than growing a
// private list of its own. Reading it from a browser test turned out to be entirely practical -- the
// contract's own escape hatch was not needed -- so every preserve payload goes in, not a subset.
const corpusPath = "../../testdata/payloads/payloads.yaml"

// corpusPayload is the shape of one entry. Declared here rather than imported because the loaders in
// internal/content and internal/report live in _test.go files and export nothing; this tree's
// established answer to that is a third small reader, not a package existing to hold a struct.
type corpusPayload struct {
	ID          string   `yaml:"id"`
	Note        string   `yaml:"note"`
	Input       string   `yaml:"input"`
	InputHex    string   `yaml:"input_hex"`
	MustContain string   `yaml:"must_contain"`
	Disposition string   `yaml:"disposition"`
	Contexts    []string `yaml:"contexts"`
	Generate    *struct {
		Repeat string `yaml:"repeat"`
		Count  int    `yaml:"count"`
	} `yaml:"generate"`
}

// value returns the payload bytes, whatever form the corpus used to write them.
func (p corpusPayload) value(t *testing.T) string {
	t.Helper()
	switch {
	case p.InputHex != "":
		raw, err := hex.DecodeString(p.InputHex)
		if err != nil {
			t.Fatalf("payload %s: decode input_hex: %v", p.ID, err)
		}
		return string(raw)
	case p.Generate != nil:
		return strings.Repeat(p.Generate.Repeat, p.Generate.Count)
	default:
		return p.Input
	}
}

// expected is the substring that has to survive as visible text.
func (p corpusPayload) expected() string {
	if p.MustContain != "" {
		return p.MustContain
	}
	return p.Input
}

// preservePayloads returns every payload whose disposition is preserve -- the ones whose contract is
// "stored and rendered as visible text", which is exactly what a client's note is.
//
// The three reject payloads are left out on purpose and not silently: their contract is that
// validation refuses them, so they are never stored and there is nothing for a screen to render.
// Every preserve payload is included, all 33 of them, across every context the corpus names rather
// than only its html ones: the file's own header says the suite runs all of them anyway, and the
// whole set is barely a kilobyte.
func preservePayloads(t *testing.T) []corpusPayload {
	t.Helper()
	raw, err := os.ReadFile(corpusPath)
	if err != nil {
		t.Fatalf("read the payload corpus: %v", err)
	}
	var doc struct {
		Payloads []corpusPayload `yaml:"payloads"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse the payload corpus: %v", err)
	}
	var out []corpusPayload
	for _, p := range doc.Payloads {
		if p.Disposition == "preserve" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s yielded no preserve payload: with nothing to plant this test would pass over"+
			" any implementation at all", corpusPath)
	}
	return out
}

// declareFix writes one client declaration straight through the store: this suite is the internal
// surface, and the portal route that normally produces the row belongs to another one.
func declareFix(t *testing.T, app *App, findingID, note string) {
	t.Helper()
	if _, err := app.Store.DeclareClientFix(context.Background(), store.ClientFixDeclarationInput{
		FindingID: findingID, State: store.ClientFixFixed, Note: note,
		DeclaredBy: "", DeclaredByLabel: "Cliente de demonstração",
	}, time.Now()); err != nil {
		t.Fatalf("declare a client fix: %v", err)
	}
}

// noteProbe is what the assertions below read: the text of the node that carries the note, how many
// elements were born inside it, and whether anything on the page still hides the note in a title.
type noteProbe struct {
	Found      bool   `json:"found"`
	Text       string `json:"text"`
	Elements   int    `json:"elements"`
	Blocks     int    `json:"blocks"`
	TitleAttrs string `json:"titleAttrs"`
}

// readNote asks the page about the note node specifically, never about the component's whole
// textContent: the editor is full of other text, so a whole-component read stays green with the note
// back in a title attribute, which is the state this task exists to leave behind.
func readNote(ctx context.Context, t *testing.T) noteProbe {
	t.Helper()
	var probe noteProbe
	expr := `(() => {
		const node = document.querySelector("peart-finding-editor .peart-client-declaration-note-text");
		const titled = Array.from(document.querySelectorAll("peart-finding-editor [title]"))
			.map(el => el.getAttribute("title")).join("\u0000");
		return {
			found: !!node,
			text: node ? node.textContent : "",
			elements: node ? node.querySelectorAll("*").length : 0,
			blocks: document.querySelectorAll("peart-finding-editor .peart-client-declaration-note").length,
			titleAttrs: titled,
		};
	})()`
	if err := browserrun.Run(ctx, chromedp.Evaluate(expr, &probe)); err != nil {
		t.Fatalf("read the note node: %v", err)
	}
	return probe
}

// openDeclaredFinding boots an app, declares note on its high finding, and opens that finding's
// editor, returning the browser context.
func openDeclaredFinding(t *testing.T, note string) (context.Context, *App) {
	t.Helper()
	app := New(t)
	declareFix(t, app, app.Demo.FindingID[domain.SeverityHigh], note)

	ctx, cancel := newBrowserContext(context.Background())
	t.Cleanup(cancel)
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	t.Cleanup(cancel)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		OpenFindingEditor("— high"),
		WaitFor("the declaration chip to be on screen", `({
			done: !!document.querySelector("peart-finding-editor .peart-client-declaration-chip"),
			seen: {
				editors: document.querySelectorAll("peart-finding-editor").length,
				chips: document.querySelectorAll(".peart-client-declaration-chip").length,
			},
		})`),
	); err != nil {
		t.Fatalf("open the finding with a declaration on it: %v", err)
	}
	return ctx, app
}

// TestClientNoteIsReadWithoutHovering is criterion 1: the note is on the screen, in the DOM, and no
// longer hiding in an attribute that only a resting cursor reveals.
func TestClientNoteIsReadWithoutHovering(t *testing.T) {
	RequireChrome(t)
	const note = "we rotated the credential and redeployed on the 29th"
	ctx, _ := openDeclaredFinding(t, note)

	probe := readNote(ctx, t)
	if !probe.Found {
		t.Fatal("the finding shows a declaration chip and no note node: the client's words are" +
			" either gone or still somewhere only a cursor would find them")
	}
	if got := strings.TrimSpace(probe.Text); got != note {
		t.Errorf("the note node reads %q, want %q", got, note)
	}
	if strings.Contains(probe.TitleAttrs, note) {
		t.Errorf("the note is still in a title attribute somewhere in the editor: %q. Information"+
			" that appears only while a cursor rests on it is information the reader deciding whether"+
			" to retest will not have", probe.TitleAttrs)
	}
}

// TestAnEmptyClientNoteLeavesNoFrame is criterion 3 of the contract: declaring without writing
// anything is an ordinary case, and it must not leave a label with nothing after it.
func TestAnEmptyClientNoteLeavesNoFrame(t *testing.T) {
	RequireChrome(t)
	ctx, _ := openDeclaredFinding(t, "")

	probe := readNote(ctx, t)
	if probe.Blocks != 0 {
		t.Errorf("an empty note drew %d note block(s), want none: the chip already says the state,"+
			" and an empty frame under it says nothing", probe.Blocks)
	}
	if probe.Found {
		t.Errorf("an empty note still produced a text node, reading %q", probe.Text)
	}
}

// TestAHostileClientNoteIsOnlyEverText is criterion 3 of the acceptance list, with the corpus as its
// source. Every preserve payload goes into one note, which is stronger than one note per payload
// rather than weaker: if any of them were interpreted, it would swallow the ones after it and those
// assertions would fail too.
//
// Two things are asserted, and the second is what a "no script tag in the output" test would miss:
// each payload survives as visible text, and the node that carries them contains no element at all.
// Silencing a payload is as wrong as running it.
func TestAHostileClientNoteIsOnlyEverText(t *testing.T) {
	RequireChrome(t)
	payloads := preservePayloads(t)

	values := make([]string, 0, len(payloads))
	for _, p := range payloads {
		values = append(values, p.value(t))
	}
	note := strings.Join(values, "\n")
	t.Logf("planted %d preserve payloads from %s, %d bytes in one note",
		len(payloads), corpusPath, len(note))

	ctx, _ := openDeclaredFinding(t, note)
	probe := readNote(ctx, t)
	if !probe.Found {
		t.Fatal("the note node is not there, so nothing below would be proved")
	}

	for _, p := range payloads {
		if !strings.Contains(probe.Text, p.expected()) {
			t.Errorf("payload %s did not survive as visible text.\nwanted to find: %q\nin: %s",
				p.ID, p.expected(), mustJSON(t, probe.Text))
		}
	}
	if probe.Elements != 0 {
		t.Errorf("the note produced %d element(s) inside its own node: the client's text was"+
			" interpreted as markup, which is the one thing this binding must never do", probe.Elements)
	}
}

// mustJSON renders s with its escapes visible, because a failure here is about bytes and a raw dump
// of a payload into a terminal is the ansi-screen-rewrite vector this corpus itself carries.
func mustJSON(t *testing.T, s string) string {
	t.Helper()
	raw, err := json.Marshal(s)
	if err != nil {
		return fmt.Sprintf("%q", s)
	}
	return string(raw)
}
