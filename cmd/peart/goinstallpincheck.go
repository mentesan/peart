// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Every `go install` a workflow runs names a version, never a moving pointer
// (task A-MOVED-TO-CODE-CHECK-CHANGES-ONLY-WHEN-THE-CODE-DOES).
//
// The Makefile divides this gate's checks in two, and the words are its own: secret detection and SAST
// are moved-to-code checks, which "only change result when the code does", while the dependency CVE
// scanner is moved to the world and belongs in the nightly. An `@latest` install contradicts the first
// half of that classification at the point of installation: the result then changes when the tool
// changes, on a run nobody triggered, and a red that appears with no commit behind it is read as a
// flake before it is read as a finding.
//
// Three decisions, each with its own reason.
//
//  1. Parse YAML, never sweep text. The expression reaches .github/workflows in two forms that install
//     nothing: the ceiling budget's prose, which is a YAML comment a parse never sees, and a shell
//     comment inside a `run:` block, which scriptLines drops with every other comment. How many lines
//     of either form exist is not written here, and neither are their line numbers: the next comment
//     that mentions the expression moves both, and nothing relates a comment to a count sitting in
//     another file. This paragraph's first version was already wrong when it shipped, in the same
//     commit that added one of those lines. The live number is the census line this check prints on
//     every run, which the gate log keeps.
//  2. The ref is judged by what a version looks like, not by a list of the pointers Go accepts. A
//     blocklist of latest, upgrade, patch, master and main leaves every branch name through, and a
//     branch is as mutable as @latest with none of the visibility. So a ref passes when it reads as a
//     version, a 40-character commit, or a shell expansion of a variable the step sets for itself,
//     which is how the two pinned tools in this tree read their version files. The evasion that
//     remains is `version=latest` assigned above the install: it survives this guard and shows up in
//     review, the same boundary cli-escape-guard's own comment draws.
//  3. The exception is declared in a file and never commented in the YAML. govulncheck is the one
//     install here that is right to be unpinned, for the reason vuln-tool-check writes: a
//     vulnerability scanner older than its own database is the one tool in this gate whose newest
//     version is always the right one. A comment saying so cannot be checked, and a declaration can:
//     the file carries the reason, a line matching no install fails this check, and so the list only
//     shrinks.
const goInstallPinExceptions = ".go-install-pin-exceptions"

// goInstallTail matches one `go install` and keeps the rest of its shell command, so the arguments can
// be read with the shell's own splitting rather than guessed at by a pattern.
//
// It is deliberately not ci-parity-check's own goInstall, which captures the module path and requires
// the `@`: that check asks which command lands in GOBIN, and an argument with no version at all is
// invisible to a pattern built that way. This one has to see exactly that argument.
var goInstallTail = regexp.MustCompile(`\bgo\s+install\s+(.*)$`)

// goInstallExpression matches a GitHub expression, which Actions substitutes before any shell sees the
// line. It is collapsed to a single token before the arguments are split, because the shell reads one
// word there and splitting on its inner spaces would turn one argument into three refusals, two of them
// naming text that is not a module at all.
var goInstallExpression = regexp.MustCompile(`\$\{\{[^}]*\}\}`)

// goInstallPinnedVersion matches a module version: a semantic version, a prerelease, or the
// pseudo-version Go builds from a commit, all of which name one immutable revision of a module.
var goInstallPinnedVersion = regexp.MustCompile(`^v\d+(\.\d+)*(-[0-9A-Za-z.\-]+)?(\+[0-9A-Za-z.\-]+)?$`)

// goInstallCommit matches a full commit hash, the other spelling of one immutable revision. The length
// is the whole assertion, as it is in actionPinCommit: an abbreviation is ambiguous in a way a guard
// cannot resolve, and a short hex string is also a plausible branch name.
var goInstallCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// goInstallSeparators are the tokens that end a command's argument list. Reading past one would take a
// redirection or the next command in a chain for a package argument, and then refuse it for naming no
// version.
var goInstallSeparators = ">|<|&|;|)"

// goInstallSite is one package argument of one `go install`, with where it was written.
type goInstallSite struct {
	file     string
	line     int
	argument string
	module   string
	ref      string
}

// goInstallException is one declared line of the exceptions file. Its file is the workflow's own name,
// never a path: the path a site carries is whatever -workflows was spelled as, so a declaration written
// against one spelling would quietly stop matching under another, and the thing a reviewer reads is the
// file either way.
type goInstallException struct {
	file     string
	argument string
	reason   string
	line     int
}

// cmdGoInstallPinCheck parses the go-install-pin-check subcommand's flags and runs it.
func cmdGoInstallPinCheck(args []string) int {
	fs := flag.NewFlagSet("go-install-pin-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	workflows := fs.String("workflows", workflowsDir, "directory holding the CI workflow files")
	exceptions := fs.String("exceptions", goInstallPinExceptions, "file declaring the deliberate exceptions")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runGoInstallPinCheck(*workflows, *exceptions, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "go-install-pin-check: %v\n", err)
		return 1
	}
	return 0
}

// runGoInstallPinCheck fails when a workflow installs a tool without naming a version and nothing
// declares that install, when a declaration matches no install in the tree, and when no workflow file
// was read at all.
//
// Reading nothing is a refusal for the reason action-pin-check gives: a sweep over no input that prints
// a green has given a status to a measurement that did not happen, and the release path would then read
// as pinned because nobody looked.
func runGoInstallPinCheck(workflows, exceptions string, out io.Writer) error {
	docs, err := readWorkflowDocs(workflows)
	if err != nil {
		return err
	}
	if len(docs) == 0 {
		return fmt.Errorf("read no workflow file under %s, so nothing was checked: a sweep over no "+
			"input cannot report that every tool a workflow installs is pinned. Point -workflows at "+
			"the directory that holds them", workflows)
	}

	var sites []goInstallSite
	for _, d := range docs {
		raw, err := os.ReadFile(d.file) //nolint:gosec // the path comes from readWorkflowDocs' own walk
		if err != nil {
			return fmt.Errorf("read %s: %w", d.file, err)
		}
		sites = append(sites, collectGoInstalls(d.file, strings.Split(string(raw), "\n"), d.doc)...)
	}

	declared, err := readGoInstallExceptions(exceptions)
	if err != nil {
		return err
	}

	var unpinned []string
	used := make([]bool, len(declared))
	pinned := 0
	for _, s := range sites {
		if goInstallRefIsPinned(s.ref) {
			pinned++
			continue
		}
		if i, ok := matchGoInstallException(declared, s); ok {
			used[i] = true
			continue
		}
		unpinned = append(unpinned, fmt.Sprintf("%s:%d: go install %s", s.file, s.line, s.argument))
	}

	var stale []string
	for i, e := range declared {
		if !used[i] {
			stale = append(stale, fmt.Sprintf("%s:%d declares %s in %s, which no unpinned install "+
				"carries any more: %s", exceptions, e.line, e.argument, e.file, e.reason))
		}
	}

	_, _ = fmt.Fprintf(out, "go-install-pin-check: %d go install argument(s) in %d workflow file(s) "+
		"under %s, %d naming a version, %d declared in %s.\n", len(sites), len(docs), workflows,
		pinned, len(declared), exceptions)

	if len(unpinned) == 0 && len(stale) == 0 {
		return nil
	}
	var b strings.Builder
	if len(unpinned) > 0 {
		b.WriteString("a workflow installs a tool without naming a version, so what it installs " +
			"changes when the tool changes and not when this repository does:\n")
		for _, site := range unpinned {
			b.WriteString("  " + site + "\n")
		}
		b.WriteString("  pin it to a version, or declare it in " + exceptions +
			" with the reason it has to move.\n")
	}
	if len(stale) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("a declared exception matches no unpinned install, and a declaration that " +
			"forgives nothing is how this list would stop shrinking:\n")
		for _, site := range stale {
			b.WriteString("  " + site + "\n")
		}
	}
	return errors.New(strings.TrimRight(b.String(), "\n"))
}

// collectGoInstalls walks one parsed workflow for every `run:` script and returns each package argument
// of each `go install` in it, with the line of the file it was written on.
//
// The line comes from the raw file rather than from the YAML node, because a block scalar's node names
// where the scalar begins and not where a line inside it lives. Each script is searched forward from
// its own node, so two steps installing the same argument are reported at their own lines.
func collectGoInstalls(file string, raw []string, node *yaml.Node) []goInstallSite {
	var out []goInstallSite
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			if key.Value != "run" || value.Kind != yaml.ScalarNode {
				continue
			}
			cursor := value.Line
			for _, argument := range goInstallArguments(value.Value) {
				line, next := goInstallLineOf(raw, cursor, argument)
				cursor = next
				module, ref, _ := strings.Cut(argument, "@")
				out = append(out, goInstallSite{
					file: file, line: line, argument: argument, module: module, ref: ref,
				})
			}
		}
	}
	for _, child := range node.Content {
		out = append(out, collectGoInstalls(file, raw, child)...)
	}
	return out
}

// goInstallArguments reads one shell script and returns every package argument given to a `go install`
// in it, in the order they appear.
//
// scriptLines does the reading, which is the same helper job-ceiling-check uses and for the same two
// reasons: a `run: |` block carries its own shell comments into the string the YAML parser returns, and
// an invocation split over a continuation is one line in the shell's eyes and has to be one here.
//
// A package whose path begins with a dot or a slash is this repository's own code and not a module
// version query, so it is not an argument this check judges; `go install ./cmd/peart` names no version
// because there is no version to name.
func goInstallArguments(script string) []string {
	var out []string
	for _, line := range scriptLines(script) {
		for _, match := range goInstallTail.FindAllStringSubmatch(line, -1) {
			tail := goInstallExpression.ReplaceAllStringFunc(match[1], func(e string) string {
				return strings.Join(strings.Fields(e), "")
			})
			for _, token := range strings.Fields(tail) {
				if strings.ContainsAny(token[:1], goInstallSeparators) {
					break
				}
				if strings.HasPrefix(token, "-") {
					continue
				}
				argument := strings.Trim(token, `"'`)
				if argument == "" || strings.HasPrefix(argument, ".") || strings.HasPrefix(argument, "/") {
					continue
				}
				out = append(out, argument)
			}
		}
	}
	return out
}

// goInstallLineOf finds the line of raw, at or after from, that carries argument, and returns it with
// the line to continue searching from. A line it cannot find is reported as the script's own, which is
// the closest honest answer and never a zero: a refusal has to name a place a reader can open.
func goInstallLineOf(raw []string, from int, argument string) (int, int) {
	for i := from - 1; i >= 0 && i < len(raw); i++ {
		if strings.Contains(raw[i], argument) {
			return i + 1, i + 2
		}
	}
	return from, from
}

// goInstallRefIsPinned reports whether a ref names one immutable revision.
//
// A shell expansion counts, and that is the clause the two pinned tools of this tree depend on: both
// read their version out of a one-line file in the repository and interpolate it, so the literal in the
// YAML is `@v$version` and the number lives where the Makefile reads it too. A GitHub expression does
// not count: `${{ ... }}` reaching a shell is a thing this tree's own ci.yml refuses to write, and a
// version arriving from an event payload is not a property of the commit.
func goInstallRefIsPinned(ref string) bool {
	switch {
	case ref == "":
		return false
	case strings.Contains(ref, "${{"):
		return false
	case strings.Contains(ref, "$"):
		return true
	default:
		return goInstallPinnedVersion.MatchString(ref) || goInstallCommit.MatchString(ref)
	}
}

// readGoInstallExceptions reads the declared exceptions. A missing file is zero exceptions, which only
// makes this check stricter; a line that is not three fields, or whose reason is empty, is refused,
// because a declaration nobody gave a reason for is a suppression with extra steps.
func readGoInstallExceptions(path string) ([]goInstallException, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the path is this repository's own declaration file
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var out []goInstallException
	for i, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) != 3 {
			return nil, fmt.Errorf("%s:%d is not three tab-separated fields of workflow file, "+
				"module@version and reason: %q", path, i+1, line)
		}
		e := goInstallException{
			file:     strings.TrimSpace(fields[0]),
			argument: strings.TrimSpace(fields[1]),
			reason:   strings.TrimSpace(fields[2]),
			line:     i + 1,
		}
		if e.file == "" || e.argument == "" || e.reason == "" {
			return nil, fmt.Errorf("%s:%d declares an exception with an empty field, and the reason "+
				"is the field that makes a declaration reviewable: %q", path, i+1, line)
		}
		out = append(out, e)
	}
	return out, nil
}

// matchGoInstallException reports whether an unpinned install is declared, and which line declares it.
//
// The declaration names the workflow as well as the argument, so the same unpinned install appearing in
// a second workflow is a second decision somebody writes down, rather than one already forgiven
// everywhere.
func matchGoInstallException(declared []goInstallException, site goInstallSite) (int, bool) {
	for i, e := range declared {
		if e.file == filepath.Base(site.file) && e.argument == site.argument {
			return i, true
		}
	}
	return 0, false
}
