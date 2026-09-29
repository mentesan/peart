// SPDX-License-Identifier: AGPL-3.0-only

package content

import (
	"encoding/hex"
	"html"
	"os"
	"regexp"
	"strings"
	"testing"

	gohtml "golang.org/x/net/html"
	"gopkg.in/yaml.v3"
)

// corpusPath is shared by every package that renders content, so that one file governs the whole
// system instead of each package growing its own idea of what hostile input looks like.
const corpusPath = "../../testdata/payloads/payloads.yaml"

type payload struct {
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

// value returns the payload bytes as a string, whatever form the corpus used to express them.
func (p payload) value(t *testing.T) string {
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

// expected returns the substring that has to survive as visible text.
func (p payload) expected() string {
	if p.MustContain != "" {
		return p.MustContain
	}
	return p.Input
}

func (p payload) hasContext(name string) bool {
	for _, c := range p.Contexts {
		if c == name {
			return true
		}
	}
	return false
}

func loadCorpus(t *testing.T) []payload {
	t.Helper()
	raw, err := os.ReadFile(corpusPath)
	if err != nil {
		t.Fatalf("read corpus: %v", err)
	}
	var doc struct {
		Payloads []payload `yaml:"payloads"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse corpus: %v", err)
	}
	if len(doc.Payloads) == 0 {
		t.Fatal("corpus is empty, which would make every test below vacuously pass")
	}
	return doc.Payloads
}

// forbiddenElements are elements that must never exist in rendered output.
var forbiddenElements = map[string]bool{
	"script": true, "style": true, "link": true, "base": true, "meta": true,
	"iframe": true, "object": true, "embed": true, "svg": true, "math": true,
	"form": true, "input": true, "button": true,
}

// allowedURLSchemes are the schemes a rendered attribute may carry. `evidence` is the internal
// image reference; everything else in this list is a link the reader may follow deliberately.
var allowedURLSchemes = map[string]bool{
	"http": true, "https": true, "mailto": true, "evidence": true,
}

// inspectHTML parses the rendered fragment the way a browser would and reports every construct
// that would be acted upon rather than displayed.
//
// Parsing rather than matching patterns is the point. A string check for "onerror=" fires on the
// escaped text &lt;img src=x onerror=alert(1)&gt;, which is the correct output, and would fail a
// working implementation. What has to be asserted is that a parser sees no dangerous element and
// no dangerous attribute, which is exactly what a browser will do with this markup.
func inspectHTML(t *testing.T, fragment string) []string {
	t.Helper()

	doc, err := gohtml.Parse(strings.NewReader(fragment))
	if err != nil {
		t.Fatalf("parse rendered html: %v", err)
	}

	var problems []string
	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if n.Type == gohtml.ElementNode {
			name := strings.ToLower(n.Data)
			if forbiddenElements[name] {
				problems = append(problems, "forbidden element <"+name+">")
			}
			for _, attr := range n.Attr {
				key := strings.ToLower(attr.Key)
				if strings.HasPrefix(key, "on") {
					problems = append(problems, "event handler attribute "+key)
				}
				if key == "href" || key == "src" || key == "xlink:href" || key == "action" {
					scheme := urlScheme(attr.Val)
					if scheme != "" && !allowedURLSchemes[scheme] {
						problems = append(problems, key+" carries scheme "+scheme)
					}
					if key == "src" && (scheme == "http" || scheme == "https") {
						problems = append(problems,
							"src points outside the job directory, which is the SSRF vector")
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return problems
}

// urlScheme returns the lowercase scheme of a raw attribute value, or the empty string when the
// value is a relative reference.
func urlScheme(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if i := strings.IndexByte(trimmed, ':'); i > 0 {
		candidate := strings.ToLower(strings.TrimSpace(trimmed[:i]))
		if schemeChars.MatchString(candidate) {
			return candidate
		}
	}
	return ""
}

var schemeChars = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)

// TestPayloadHTML is the test the whole package exists for. It asserts both halves of the rule in
// docs/security.md section 4.1 at once: the payload is not interpreted, and it is not lost.
//
// The second assertion is the one that catches the trap. A Markdown library that drops raw HTML
// when unsafe mode is off passes every "no script tag" check and still destroys the evidence the
// pentester documented.
func TestPayloadHTML(t *testing.T) {
	renderer := NewRenderer()

	for _, p := range loadCorpus(t) {
		if p.Disposition != "preserve" {
			continue
		}
		if !p.hasContext("html") && !p.hasContext("pdf_html") {
			continue
		}

		t.Run(p.ID, func(t *testing.T) {
			out, err := renderer.ToHTML(p.value(t))
			if err != nil {
				t.Fatalf("render: %v", err)
			}

			for _, problem := range inspectHTML(t, out) {
				t.Errorf("output is interpretable: %s\n%s", problem, out)
			}

			if want := p.expected(); want != "" {
				if !strings.Contains(html.UnescapeString(out), want) {
					t.Errorf("payload was silenced, which destroys evidence.\nwant visible: %q\ngot: %s",
						want, out)
				}
			}
		})
	}
}

// TestPayloadValidation asserts that the corpus entries marked as reject are refused, and that
// nothing else is. Refusing on encoding grounds is legitimate; refusing because content looks
// hostile would defeat the product.
func TestPayloadValidation(t *testing.T) {
	for _, p := range loadCorpus(t) {
		t.Run(p.ID, func(t *testing.T) {
			err := Validate(p.value(t), 0)
			switch p.Disposition {
			case "reject":
				if err == nil {
					t.Errorf("expected validation to refuse this input, it was accepted")
				}
			case "preserve":
				if err != nil {
					t.Errorf("expected validation to accept this input, got %v", err)
				}
			default:
				t.Fatalf("unknown disposition %q", p.Disposition)
			}
		})
	}
}

// TestPayloadSpreadsheet asserts that no cell value can start a formula.
func TestPayloadSpreadsheet(t *testing.T) {
	for _, p := range loadCorpus(t) {
		if p.Disposition != "preserve" {
			continue
		}
		t.Run(p.ID, func(t *testing.T) {
			cell := SpreadsheetCell(p.value(t))
			if cell == "" {
				return
			}
			if strings.ContainsRune(spreadsheetTriggers, rune(cell[0])) {
				t.Errorf("cell still starts a formula: %q", cell)
			}
			if !strings.Contains(cell, strings.TrimLeft(p.value(t), "'")) {
				t.Errorf("cell lost content: %q", cell)
			}
		})
	}
}

// TestPayloadFileName asserts that no filename escapes its directory or breaks a header.
func TestPayloadFileName(t *testing.T) {
	forbidden := []string{"/", "\\", "..", "\r", "\n", `"`, ";"}

	for _, p := range loadCorpus(t) {
		if p.Disposition != "preserve" {
			continue
		}
		t.Run(p.ID, func(t *testing.T) {
			name := FileName(p.value(t))
			if name == "" {
				t.Fatal("empty filename, expected the fallback")
			}
			for _, bad := range forbidden {
				if strings.Contains(name, bad) {
					t.Errorf("filename contains %q: %q", bad, name)
				}
			}

			header := ContentDisposition(p.value(t))
			if strings.ContainsAny(header, "\r\n") {
				t.Errorf("header carries a line break, which is response splitting: %q", header)
			}
		})
	}
}

// TestPayloadTerminal asserts that no escape sequence reaches a terminal.
func TestPayloadTerminal(t *testing.T) {
	for _, p := range loadCorpus(t) {
		if p.Disposition != "preserve" {
			continue
		}
		t.Run(p.ID, func(t *testing.T) {
			out := Terminal(p.value(t))
			if strings.ContainsRune(out, 0x1b) {
				t.Errorf("escape character survived: %q", out)
			}
			for _, r := range out {
				if isForbiddenControl(r) {
					t.Errorf("control character U+%04X survived: %q", r, out)
				}
			}
		})
	}
}

// TestPayloadLogValue asserts that no content can forge an additional log line.
func TestPayloadLogValue(t *testing.T) {
	for _, p := range loadCorpus(t) {
		if p.Disposition != "preserve" {
			continue
		}
		t.Run(p.ID, func(t *testing.T) {
			out := LogValue(p.value(t))
			if strings.ContainsAny(out, "\r\n") {
				t.Errorf("raw line break survived: %q", out)
			}
			if strings.ContainsRune(out, 0x1b) {
				t.Errorf("escape character survived: %q", out)
			}
		})
	}
}

// TestPayloadMarkdownFence asserts that content cannot break out of an exported code block.
func TestPayloadMarkdownFence(t *testing.T) {
	for _, p := range loadCorpus(t) {
		if p.Disposition != "preserve" {
			continue
		}
		t.Run(p.ID, func(t *testing.T) {
			value := p.value(t)
			block := MarkdownCodeBlock(value, "")
			fence := MarkdownFence(value)

			inner := strings.TrimPrefix(block, fence+"\n")
			inner = strings.TrimSuffix(inner, "\n"+fence)
			if strings.Contains(inner, fence) {
				t.Errorf("content broke out of the fence %q", fence)
			}
			if !strings.Contains(block, value) {
				t.Error("code block lost content")
			}
		})
	}
}

// TestHeadingLevelIsDemoted keeps content from claiming the heading levels that belong to the
// report structure.
func TestHeadingLevelIsDemoted(t *testing.T) {
	out, err := NewRenderer().ToHTML("# top level\n\n## second level\n")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if strings.Contains(out, "<h1") || strings.Contains(out, "<h2") {
		t.Errorf("content produced a report level heading: %s", out)
	}
	if !strings.Contains(out, "<h3") {
		t.Errorf("expected demotion to h3: %s", out)
	}
}

// TestAllowedLinkSurvives is the counterweight to every negative assertion above: a legitimate link
// still has to work, otherwise the safest implementation would be to render nothing at all.
func TestAllowedLinkSurvives(t *testing.T) {
	out, err := NewRenderer().ToHTML("[owasp](https://owasp.org/)")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !strings.Contains(out, `href="https://owasp.org/"`) {
		t.Errorf("allowed link did not render as an anchor: %s", out)
	}
}

// TestEvidenceImageSurvives asserts the one image form the subset accepts.
func TestEvidenceImageSurvives(t *testing.T) {
	out, err := NewRenderer().ToHTML("![capture](evidence:01HQ8Z1J0000000000000000)")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !strings.Contains(out, "evidence:01HQ8Z1J0000000000000000") {
		t.Errorf("internal evidence reference did not survive: %s", out)
	}
}
