// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

// The two forms this refuses, and why each is a form and not a proximity.
//
// An engagement adopts at most one methodology. migrations/0017_execution_plane.sql keys
// engagement_methodology on the engagement's own id, one row per engagement, and the handbook said
// "one or more" on eight lines across four pages in both languages. A framework is a different
// thing that happens to live in the same catalogue: a taxonomy of test cases, several of which an
// engagement really can adopt (engagement_framework, migrations/0001_init.sql). "Methodology
// framework" fuses the two, so a reader who believes the handbook expects a screen the product
// does not have.
//
// Form one is the fused term: two words in sequence, in either language. Form two is the plural
// adoption claim: an adoption verb, a quantifier of plurality, and methodology as the noun that
// quantifier governs. Neither asks whether the two words appear near each other, and that is the
// point -- the page this guard exists to protect is the one that sets the difference out, and
// setting it out means naming both concepts in one sentence. "A methodology is not a framework"
// has them adjacent and has to pass.
//
// What form two cannot read is negation. "An engagement does not adopt more than one methodology"
// is a true sentence this guard refuses, because the shape is all it sees. The repair is to state
// the limit positively, which reads better anyway: "an engagement adopts at most one methodology".
// The failure message says so rather than leaving whoever hits it to guess.
//
// Deliberately out of reach: the bare plural noun with no quantifier ("engagements adopt
// methodologies from the catalogue"), which is ordinary distributive prose and would cost a false
// positive for a claim nobody has made here.
//
// The page set is the handbook plus README.md, named one by one, and not every Markdown file in
// the tree. README.md is here because it repeated the same sentence the handbook was cleared of,
// in both layers at once, on the first page anybody reads (task THE-FIRST-PAGE-COUNTS-IT-TOO):
// leaving the reach at the handbook meant the next rewrite of the product pitch could replant it
// with nothing to refuse. CLAUDE.md is deliberately not here and must not be added: it describes
// this guard, so it names the fused term on purpose and inside a denial, and a denial is the one
// shape this guard cannot read. AGENTS.md is a symbolic link to CLAUDE.md, not a second case.
// docs/ is a decision for whoever wants it, with its own measurement: those pages use the right
// term today but argue framework against methodology at length, which is where a denial appears
// by itself.
const handbookMethodologyPages = "handbook/*.md README.md"

// fusedTerm matches the term that fuses the two concepts, in either language, including the
// hyphenated compound. Whitespace here is already normalised to spaces inside a block, so a term
// broken by a line wrap is matched the same as one written on a single line: two of the ten
// occurrences in the tree this guard was written against were wrapped, and a line-based search
// missed both.
var fusedTerm = regexp.MustCompile(`(?i)\bmethodolog(?:y|ies)[ \t-]+frameworks?\b` +
	`|\bframeworks?[ \t-]+de[ \t-]+metodologias?\b`)

// pluralAdoption matches an adoption verb, then a quantifier of plurality, then methodology as the
// noun that quantifier governs. Two words of slack on either side, which is what lets "adopts one
// or more methodology frameworks" match while keeping the quantifier attached to its own noun:
// "with a methodology and one or more assets" is a true sentence about assets and does not match.
var pluralAdoption = regexp.MustCompile(`(?i)\b(?:adopt|bind|bound|adot|vincul)[a-z]*[ \t]+` +
	`(?:[^ \t\x00]+[ \t]+){0,2}` +
	`(?:one or more|more than one|two or more|several|multiple` +
	`|uma ou mais|um ou mais|mais de uma|mais de um|duas ou mais|dois ou mais` +
	`|v[áa]ri[oa]s|m[úu]ltipl[oa]s)[ \t]+` +
	`(?:[^ \t\x00]+[ \t]+){0,2}(?:methodolog|metodologia)`)

// cmdHandbookMethodologyCheck parses the handbook-methodology-check subcommand's flags and runs it.
func cmdHandbookMethodologyCheck(args []string) int {
	fs := flag.NewFlagSet("handbook-methodology-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	pages := fs.String("pages", handbookMethodologyPages,
		"space-separated git ls-files patterns for the pages to judge")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runHandbookMethodologyCheck(*pages); err != nil {
		fmt.Fprintf(os.Stderr, "handbook-methodology-check: %v\n", err)
		return 1
	}
	return 0
}

// methodologyFinding is one occurrence of one of the two refused forms.
type methodologyFinding struct {
	page  string
	line  int
	text  string
	shape string
}

// runHandbookMethodologyCheck fails when a handbook page fuses methodology with framework, or says
// an engagement adopts more than one methodology.
func runHandbookMethodologyCheck(pages string) error {
	files, err := markdownPageSet(pages)
	if err != nil {
		return err
	}

	var findings []methodologyFinding
	for _, page := range files {
		found, err := judgeMethodologyPage(page)
		if err != nil {
			return err
		}
		findings = append(findings, found...)
	}

	if len(findings) > 0 {
		var b strings.Builder
		b.WriteString("a handbook page says an engagement adopts more than one methodology, or calls" +
			" a methodology a framework:\n")
		for _, f := range findings {
			fmt.Fprintf(&b, "  %s:%d: %q (%s)\n", f.page, f.line, f.text, f.shape)
		}
		b.WriteString("\nan engagement adopts at most one methodology: engagement_methodology is keyed" +
			" on the engagement's own id, one row per engagement, and binding another replaces it." +
			" Frameworks are the other thing, several of which an engagement really does adopt, and a" +
			" methodology is not one of them: it is the ordered plan the cockpit runs, and what joins" +
			" the two is the technique, which carries the mappings." +
			" handbook/concepts/methodologies.md sets the difference out, and a sentence naming both" +
			" concepts to distinguish them passes here, because this judges the term and not whether" +
			" the two words are near each other." +
			"\n\nIf the sentence was a denial (\"does not adopt more than one methodology\"), this guard" +
			" cannot see negation. State the limit positively: \"adopts at most one methodology\"")
		return errors.New(b.String())
	}
	return nil
}

// markdownPageSet resolves every pattern in the set, in order, without duplicates.
//
// One git ls-files call per pattern and never one call for all of them, because a pattern matching
// nothing has to be a failure naming that pattern. A set that quietly lost README.md would leave
// the front page unjudged and still report a clean tree, which is exactly the reach defect the set
// was widened to fix, and it would report it in the same silence.
//
// Shared with support-promise-check, which resolves a page set the same way and needs the same
// refusal: a second copy of a fail-closed resolver is how two copies come to fail closed on
// different things. The name says markdown and not methodology for that reason.
func markdownPageSet(set string) ([]string, error) {
	patterns := strings.Fields(set)
	if len(patterns) == 0 {
		return nil, errors.New("the page set is empty, so this guard would judge nothing and pass" +
			" over any tree whatsoever. Name the pages to judge")
	}
	seen := map[string]bool{}
	var all []string
	for _, pattern := range patterns {
		files, err := handbookPages(pattern)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if !seen[f] {
				seen[f] = true
				all = append(all, f)
			}
		}
	}
	sort.Strings(all)
	return all, nil
}

// judgeMethodologyPage reports every occurrence of either form on one page.
func judgeMethodologyPage(page string) ([]methodologyFinding, error) {
	raw, err := os.ReadFile(page) //nolint:gosec // path comes from git ls-files
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", page, err)
	}
	flat := flattenMarkdown(raw)

	var findings []methodologyFinding
	for _, m := range fusedTerm.FindAllIndex(flat, -1) {
		findings = append(findings, methodologyFinding{
			page: page, line: lineAt(raw, m[0]), text: squeeze(flat[m[0]:m[1]]),
			shape: "methodology and framework fused into one term",
		})
	}
	for _, m := range pluralAdoption.FindAllIndex(flat, -1) {
		findings = append(findings, methodologyFinding{
			page: page, line: lineAt(raw, m[0]), text: squeeze(flat[m[0]:m[1]]),
			shape: "more than one methodology adopted",
		})
	}
	return findings, nil
}

// flattenMarkdown rewrites a page so a phrase broken by a line wrap or by emphasis reads as one
// phrase, byte for byte in place so an offset in the result is an offset in the source.
//
// Each newline inside one block becomes a space, and each newline at a block boundary becomes NUL,
// which no pattern here crosses. Without that boundary a heading and the paragraph under it join:
// "## Methodology" followed by a paragraph opening with "Frameworks" would read as the fused term
// and fail a page that is correct. Emphasis markers become spaces for the same reason wraps do --
// "**frameworks** de metodologia" is the term, and it is how two of the occurrences in the tree
// this guard was written against were written.
func flattenMarkdown(raw []byte) []byte {
	lines := strings.Split(string(raw), "\n")
	flat := make([]byte, 0, len(raw))
	for i, line := range lines {
		for j := 0; j < len(line); j++ {
			switch line[j] {
			case '*', '_', '\r':
				flat = append(flat, ' ')
			default:
				flat = append(flat, line[j])
			}
		}
		if i == len(lines)-1 {
			break
		}
		if blockBoundary(line, lines[i+1]) {
			flat = append(flat, 0)
		} else {
			flat = append(flat, ' ')
		}
	}
	return flat
}

// blockBoundary reports whether the newline between two lines separates two blocks.
//
// A bullet is a hyphen, plus or asterisk followed by a space, never "**" opening emphasis: a
// paragraph whose wrap puts "**frameworks**" at the start of a line is still that paragraph, and
// treating it as a new block is how the guard would miss the term written exactly that way.
func blockBoundary(line, next string) bool {
	l, n := strings.TrimSpace(line), strings.TrimSpace(next)
	return l == "" || n == "" || startsBlock(l) || startsBlock(n)
}

// startsBlock reports whether a trimmed line opens a markdown block of its own.
func startsBlock(line string) bool {
	switch {
	case strings.HasPrefix(line, "#"), strings.HasPrefix(line, ">"), strings.HasPrefix(line, "|"),
		strings.HasPrefix(line, "```"), strings.HasPrefix(line, "~~~"):
		return true
	case strings.HasPrefix(line, "- "), strings.HasPrefix(line, "+ "), strings.HasPrefix(line, "* "):
		return true
	}
	rest := strings.TrimLeft(line, "0123456789")
	return len(rest) < len(line) && strings.HasPrefix(rest, ". ")
}

// lineAt returns the 1-based line of raw holding the byte at off.
func lineAt(raw []byte, off int) int {
	return 1 + strings.Count(string(raw[:off]), "\n")
}

// squeeze collapses the runs of spaces that flattening leaves, so the quoted match reads as prose.
func squeeze(b []byte) string {
	return strings.Join(strings.Fields(string(b)), " ")
}
