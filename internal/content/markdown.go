// SPDX-License-Identifier: AGPL-3.0-only

package content

import (
	"bytes"
	"fmt"
	"net/url"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	goldmarkhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// MinHeadingLevel is the highest heading a content field may produce. Levels one and two belong to
// the report structure, and letting a finding claim them breaks the document hierarchy.
const MinHeadingLevel = 3

// EvidenceScheme is the only image reference a content field may use. An image resolves to an
// evidence record of the same finding and never to a URL, which is what keeps an external
// reference out of the HTML handed to the renderer. See docs/security.md section 6.2, layer one.
const EvidenceScheme = "evidence"

// allowedLinkSchemes is an allowlist, deliberately not a denylist. Anything outside it is not a
// link: it is rendered as literal text, so the payload survives and nothing is clickable.
var allowedLinkSchemes = map[string]bool{
	"http":   true,
	"https":  true,
	"mailto": true,
}

// Renderer converts restricted Markdown into HTML.
//
// Two properties define it, and both are asserted by the corpus test rather than assumed:
//
//   - Raw HTML is neither interpreted nor removed. It is turned into literal text, so a payload
//     round-trips as visible content. Several Markdown libraries default to dropping raw HTML when
//     unsafe mode is off, which would silently delete the evidence, and that is the exact trap this
//     type exists to avoid.
//   - Link and image destinations outside the allowlist are re-emitted as text, keeping the hostile
//     string visible without producing an anchor or a fetch.
type Renderer struct {
	md goldmark.Markdown
}

// NewRenderer returns a Renderer configured for the restricted subset of docs/security.md
// section 4.3.
func NewRenderer() *Renderer {
	md := goldmark.New(
		goldmark.WithExtensions(extension.Table),
		goldmark.WithParserOptions(
			parser.WithASTTransformers(util.Prioritized(restrict{}, 100)),
		),
		// Unsafe mode stays off, which is what makes the renderer escape the text nodes the
		// transformer produced out of the raw HTML. Turning it on would defeat the whole package.
		//
		// WithHardWraps: reported directly, a plain <textarea> invites one item per line, no blank
		// line between them -- CommonMark's own default treats a single line break inside a paragraph
		// as a soft break (a space), so that content rendered as one run-on paragraph instead of the
		// separate lines the pentester actually typed. This is a purely cosmetic rendering choice
		// (single \n becomes <br> instead of a space); it changes nothing about which nodes restrict's
		// own Transform sees or how raw HTML is escaped, so it does not touch this package's security
		// contract.
		goldmark.WithRendererOptions(goldmarkhtml.WithHardWraps()),
	)
	return &Renderer{md: md}
}

// ToHTML renders a content field. The caller is responsible for having validated the input with
// Validate first; ToHTML does not refuse anything, because refusing at render time would mean
// losing content that is already stored.
func (r *Renderer) ToHTML(source string) (string, error) {
	var buf bytes.Buffer
	if err := r.md.Convert([]byte(source), &buf); err != nil {
		return "", fmt.Errorf("content: render markdown: %w", err)
	}
	return buf.String(), nil
}

// restrict is the AST transformer that enforces the subset. It runs after parsing and before
// rendering, and it only uses exported goldmark API so that a library upgrade fails to compile
// rather than silently changing behaviour.
type restrict struct{}

// Transform applies the subset rules. Nodes are collected first and replaced afterwards, because
// mutating the tree during a walk is a good way to skip siblings.
func (restrict) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	source := reader.Source()

	type replacement struct {
		node ast.Node
		with ast.Node
	}
	var pending []replacement

	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {

		case *ast.HTMLBlock:
			// A block of raw HTML becomes a paragraph holding its own source as text.
			para := ast.NewParagraph()
			para.AppendChild(para, ast.NewString(htmlBlockSource(node, source)))
			pending = append(pending, replacement{node: node, with: para})
			return ast.WalkSkipChildren, nil

		case *ast.RawHTML:
			pending = append(pending, replacement{
				node: node,
				with: ast.NewString(segmentsValue(node.Segments, source)),
			})
			return ast.WalkSkipChildren, nil

		case *ast.Heading:
			if node.Level < MinHeadingLevel {
				node.Level = MinHeadingLevel
			}

		case *ast.AutoLink:
			if !AllowedLinkURL(string(node.URL(source))) {
				pending = append(pending, replacement{
					node: node,
					with: ast.NewString(node.URL(source)),
				})
				return ast.WalkSkipChildren, nil
			}

		case *ast.Link:
			if !AllowedLinkURL(string(node.Destination)) {
				pending = append(pending, replacement{
					node: node,
					with: ast.NewString(linkAsText(node, source, false)),
				})
				return ast.WalkSkipChildren, nil
			}

		case *ast.Image:
			if !allowedImageURL(string(node.Destination)) {
				pending = append(pending, replacement{
					node: node,
					with: ast.NewString(linkAsText(node, source, true)),
				})
				return ast.WalkSkipChildren, nil
			}
		}
		return ast.WalkContinue, nil
	})

	for _, p := range pending {
		if parent := p.node.Parent(); parent != nil {
			parent.ReplaceChild(parent, p.node, p.with)
		}
	}
}

// AllowedLinkURL reports whether a destination may become an anchor. The scheme is compared after
// trimming and lowering, because case and surrounding whitespace are the cheapest obfuscation
// available and a naive prefix test misses both.
func AllowedLinkURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	// A destination without a scheme is a relative reference, which has no meaning in a report and
	// is therefore not a link either.
	return allowedLinkSchemes[strings.ToLower(parsed.Scheme)]
}

// allowedImageURL reports whether a destination may become an image. Only internal evidence
// references qualify. This is layer one of the rendering defence: if no external reference can be
// emitted, the fetcher on the other side has nothing to be tricked into requesting.
func allowedImageURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	if !strings.EqualFold(parsed.Scheme, EvidenceScheme) {
		return false
	}
	return parsed.Opaque != "" || parsed.Path != ""
}

// linkAsText rebuilds a rejected link or image as its Markdown source.
//
// It reconstructs from the node rather than slicing the original bytes, so exotic spacing inside
// the brackets is normalised. What matters, and what the corpus test asserts, is that the hostile
// destination survives as visible text.
func linkAsText(node ast.Node, source []byte, isImage bool) []byte {
	var dest, title []byte
	switch n := node.(type) {
	case *ast.Link:
		dest, title = n.Destination, n.Title
	case *ast.Image:
		dest, title = n.Destination, n.Title
	}

	var buf bytes.Buffer
	if isImage {
		buf.WriteByte('!')
	}
	buf.WriteByte('[')
	buf.Write(childText(node, source))
	buf.WriteString("](")
	buf.Write(dest)
	if len(title) > 0 {
		buf.WriteString(` "`)
		buf.Write(title)
		buf.WriteByte('"')
	}
	buf.WriteByte(')')
	return buf.Bytes()
}

// childText collects the literal text of a node's children.
func childText(n ast.Node, source []byte) []byte {
	var buf bytes.Buffer
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch t := c.(type) {
		case *ast.Text:
			buf.Write(t.Segment.Value(source))
		case *ast.String:
			buf.Write(t.Value)
		default:
			buf.Write(childText(c, source))
		}
	}
	return buf.Bytes()
}

// htmlBlockSource returns the original bytes of an HTML block, closing line included.
func htmlBlockSource(n *ast.HTMLBlock, source []byte) []byte {
	var buf bytes.Buffer
	lines := n.Lines()
	for i := 0; i < lines.Len(); i++ {
		segment := lines.At(i)
		buf.Write(segment.Value(source))
	}
	if n.HasClosure() {
		buf.Write(n.ClosureLine.Value(source))
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// segmentsValue returns the original bytes covered by a set of segments.
func segmentsValue(segments *text.Segments, source []byte) []byte {
	var buf bytes.Buffer
	for i := 0; i < segments.Len(); i++ {
		segment := segments.At(i)
		buf.Write(segment.Value(source))
	}
	return buf.Bytes()
}

// Compile time contract with goldmark: an upgrade that changes this interface must fail the build
// rather than silently change how hostile content is handled.
var _ parser.ASTTransformer = restrict{}
