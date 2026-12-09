// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

// The support window is policy, and policy restated in a second place comes to say two things.
//
// SECURITY.md says which versions receive a security fix. handbook/releases/index.md and
// handbook/releases/index.pt.md said it too, in a pre-1.0 wording that outlived the condition it
// named, and nothing noticed. Task THE-SUPPORT-PROMISE-HAS-ONE-DECLARANT left the promise in
// SECURITY.md alone and this refuses its return.
//
// The ticket first decided there would be no guard, on the argument that a single declarant has no
// agreement to keep. The argument covered agreement and not detection, and detection is what
// failed. The census that counted the declarants searched four invented phrases: "security fixes",
// "supported version", "before 1.0" and "suporte". The Portuguese page says "Versões suportadas",
// "antes do 1.0" and "recebe correção de segurança", so it matched none of the four and survived a
// whole task that existed to remove it. tools/handbook_check.py could not see it either: it
// compares the section counts of a page pair and never their words, so both pages reported in
// agreement while they came to say different things about a security policy.
//
// So this judges wordings, never meanings. The forms below are the known redactions of THIS
// promise, not any promise of support anybody may write with other words, and a narrow guard that
// says what it covers is worth more than an absent one: this one would have caught that case. What
// it cannot read is negation, the same limit handbook-methodology-guard writes down, because the
// shape is all it sees.
//
// Two assertions, and the second is what makes "one declarant" mean one. Absence under the swept
// patterns is the first. Presence in the declarant, exactly once, is the second, and without it
// this guard is satisfied by a tree where the promise was deleted outright: that is the other way
// to end up with no stated support window, and a guard over one declarant that never reads the
// declarant is satisfied by the thing it judges.
//
// docs/ is swept whole, docs/adr/ included, and that is the one corner where a finding would have
// no ordinary repair, because an ADR is a historical record this project does not edit. No ADR
// writes any of these forms today, measured on the tree this was written against. If one ever
// does, the decision is a named exclusion written then, the way documented-procedure-guard names
// ADR 0026, and never a rewrite of history to quiet a guard.
//
// A page that needs one of these phrases for an unrelated reason, telling a reader to install
// security fixes promptly for instance, is a divergence to report with the concrete case, not an
// exception declared here in advance.

// supportPromisePages are the git ls-files patterns swept for a restatement of the promise.
const supportPromisePages = "handbook/*.md docs/*.md"

// supportPromiseDeclarant is the one file allowed to state the promise, and required to state it.
const supportPromiseDeclarant = "SECURITY.md"

// promiseForm is one known wording of the support window promise.
type promiseForm struct {
	name string
	re   *regexp.Regexp
	// inDeclarant marks a wording the declarant is required to state exactly once. SECURITY.md has
	// one language, so only the English form carries it; the other two exist for the handbook,
	// which has two.
	inDeclarant bool
}

// supportPromiseForms are the known wordings of the promise, in both languages the handbook has.
//
// Whitespace between words is a run and never a single space, because flattenMarkdown turns a line
// wrap into a space and an emphasis marker into a space too: "recebe **correção** de segurança"
// arrives with doubled spaces, and that is how four of the ten occurrences the methodology census
// found were written.
var supportPromiseForms = []promiseForm{
	{
		name:        "receives security fixes",
		re:          regexp.MustCompile(`(?i)\breceives[ \t]+security[ \t]+fixes\b`),
		inDeclarant: true,
	},
	{
		name: "recebe correção de segurança",
		re:   regexp.MustCompile(`(?i)\brecebe[ \t]+correção[ \t]+de[ \t]+segurança\b`),
	},
	{
		name: "correções de segurança",
		re:   regexp.MustCompile(`(?i)\bcorreções[ \t]+de[ \t]+segurança\b`),
	},
}

// cmdSupportPromiseCheck parses the support-promise-check subcommand's flags and runs it.
func cmdSupportPromiseCheck(args []string) int {
	fs := flag.NewFlagSet("support-promise-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	pages := fs.String("pages", supportPromisePages,
		"space-separated git ls-files patterns for the pages swept for the promise")
	declarant := fs.String("declarant", supportPromiseDeclarant,
		"the one file allowed to state the promise, and required to state it once")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runSupportPromiseCheck(os.Stdout, *pages, *declarant); err != nil {
		fmt.Fprintf(os.Stderr, "support-promise-check: %v\n", err)
		return 1
	}
	return 0
}

// promiseFinding is one occurrence of one known wording on a page that is not the declarant.
type promiseFinding struct {
	page string
	line int
	text string
	form string
}

// runSupportPromiseCheck fails when a swept page restates the support window promise, and when the
// declarant does not state it exactly once.
func runSupportPromiseCheck(out io.Writer, pages, declarant string) error {
	if err := supportPromiseFormsUsable(supportPromiseForms); err != nil {
		return err
	}
	declarant = strings.TrimSpace(declarant)
	if declarant == "" {
		return errors.New("no declarant is named, so the promise would have nowhere it is required to" +
			" live and this would accept a tree that states it nowhere")
	}
	files, err := markdownPageSet(pages)
	if err != nil {
		return err
	}

	var findings []promiseFinding
	swept := 0
	for _, page := range files {
		// The declarant is skipped rather than trusted to fall outside the patterns, so widening
		// them one day cannot turn the one allowed statement into a finding against itself.
		if page == declarant {
			continue
		}
		swept++
		found, err := judgeSupportPromisePage(page)
		if err != nil {
			return err
		}
		findings = append(findings, found...)
	}
	if swept == 0 {
		return fmt.Errorf("every page the patterns matched is the declarant %s, so nothing was swept:"+
			" with no page read this would pass over any tree whatsoever", declarant)
	}
	if len(findings) > 0 {
		return promiseRestated(declarant, findings)
	}

	stated, err := countPromiseStatements(declarant)
	if err != nil {
		return err
	}
	if stated != 1 {
		return promiseNotDeclaredOnce(declarant, stated)
	}
	// The census line is the living number: the count of pages swept is what a later claim about
	// this guard's reach has to be refuted against, never a figure written into prose.
	_, _ = fmt.Fprintf(out, "support-promise-check: %d page(s) swept, none restating the support"+
		" window; %s states it once\n", swept, declarant)
	return nil
}

// supportPromiseFormsUsable fails when there is no wording to sweep for, or no wording the
// declarant is required to state, either of which leaves one of the two assertions unable to fail.
//
// The list arrives as an argument rather than being read from the package, so a test can prove
// both refusals without assigning to the declared forms and leaving another test to find them
// changed.
func supportPromiseFormsUsable(forms []promiseForm) error {
	if len(forms) == 0 {
		return errors.New("no wording is declared, so this would sweep for nothing and pass over any" +
			" tree whatsoever")
	}
	for _, f := range forms {
		if f.inDeclarant {
			return nil
		}
	}
	return errors.New("no wording is marked as the declarant's, so the second assertion would count" +
		" nothing and a declarant that stopped declaring would still pass")
}

// judgeSupportPromisePage reports every occurrence of every known wording on one page.
func judgeSupportPromisePage(page string) ([]promiseFinding, error) {
	raw, err := os.ReadFile(page) //nolint:gosec // path comes from git ls-files
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", page, err)
	}
	flat := flattenMarkdown(raw)

	var findings []promiseFinding
	for _, form := range supportPromiseForms {
		for _, m := range form.re.FindAllIndex(flat, -1) {
			findings = append(findings, promiseFinding{
				page: page, line: lineAt(raw, m[0]), text: squeeze(flat[m[0]:m[1]]), form: form.name,
			})
		}
	}
	return findings, nil
}

// countPromiseStatements counts the declarant's statements of the promise, in the wordings marked
// as its own.
func countPromiseStatements(declarant string) (int, error) {
	raw, err := os.ReadFile(declarant) //nolint:gosec // path is this subcommand's own flag
	if err != nil {
		return 0, fmt.Errorf("read the declarant %s: %w", declarant, err)
	}
	flat := flattenMarkdown(raw)
	n := 0
	for _, form := range supportPromiseForms {
		if form.inDeclarant {
			n += len(form.re.FindAllIndex(flat, -1))
		}
	}
	return n, nil
}

// promiseRestated is the refusal for a page that states the promise outside the declarant.
func promiseRestated(declarant string, findings []promiseFinding) error {
	var b strings.Builder
	fmt.Fprintf(&b, "a page outside %s states which versions receive a security fix:\n", declarant)
	for _, f := range findings {
		fmt.Fprintf(&b, "  %s:%d: %q (wording: %s)\n", f.page, f.line, f.text, f.form)
	}
	fmt.Fprintf(&b, "\nthe support window is policy, and the policy has one home, %s. A page that"+
		" restates it says something else the day the policy moves, which is how the pre-1.0 wording"+
		" outlived the condition it named on two handbook pages at once. Tell the reader what to do,"+
		" that is to keep the installation on the latest released version, and link the policy"+
		" instead of restating it.\n", declarant)
	b.WriteString("\nthis judges the known wordings of this promise and not any promise of support: a" +
		" page that needs one of these phrases for an unrelated reason is a divergence to report with" +
		" the case, not an exception declared in advance. And if the sentence was a denial, this" +
		" cannot see negation, for the same reason handbook-methodology-guard cannot: state the limit" +
		" positively or say it somewhere this does not sweep")
	return errors.New(b.String())
}

// promiseNotDeclaredOnce is the refusal for a declarant that states the promise any number of
// times other than one.
func promiseNotDeclaredOnce(declarant string, stated int) error {
	var wanted []string
	for _, form := range supportPromiseForms {
		if form.inDeclarant {
			wanted = append(wanted, fmt.Sprintf("%q", form.name))
		}
	}
	return fmt.Errorf("the declarant %s states the support window %d time(s), and it has to state it"+
		" exactly once: this guard refuses the promise on every other page, so a declarant that stops"+
		" declaring leaves the project with no stated support window and every check still green."+
		" Expected wording: %s", declarant, stated, strings.Join(wanted, ", "))
}
