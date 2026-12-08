// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// The third link of a chain that had only two (task EVERY-CHECK-THE-BINARY-CARRIES-RUNS-SOMEWHERE).
//
// guard-list-guard says every `-guard` target of check-go is named in CLAUDE.md's guard section, and
// the reverse. ci-parity-guard says every group `check` depends on is invoked by some workflow.
// Nothing said that a checking subcommand of this binary is invoked by any target the gate reaches,
// so a new `*-check` could exist, sit in the command table, carry its own cases, and run nowhere.
// Everything green. It nearly happened: site-address-check was added to check-go by hand, and
// forgetting that one line would have left a guard parked with no signal at all. A guard that does
// not run is worse than one that does not exist, because the list says it exists.
//
// The question is reach from `check`, never "some target calls it". A target nothing invokes is the
// same hole one layer up, which is why this walks the graph instead of grepping for the name.
//
// The command table is read by parsing Go and not by scanning text, for the reason
// weasyprint-floor-guard writes down: a commented-out entry leaves the text in the file and takes
// the declaration out, and only one of the two readings notices.
//
// What it cannot see, said plainly because the limit is real: an invocation written inside a shell
// comment on a recipe line would read as an invocation. Only tab-indented lines are read, so a
// Makefile comment at column zero is already out of reach -- and this tree has one, `# go run
// ./cmd/peart portal-fieldcheck parses the real YAML`, which is exactly the false positive a text
// sweep would have scored. No recipe line in this tree carries both a `#` and a `./cmd/peart`
// mention, measured; the day one does, this reads the comment as a call.
const (
	commandTableDefault      = "cmd/peart/main.go"
	commandTableVar          = "commands"
	checkingKindName         = "kindChecking"
	subcommandReachRoot      = "check"
	subcommandReachExcptFile = ".subcommand-reach-exceptions"
)

// subcommandInvocation finds the subcommand name in a recipe line that runs one of this repository's
// own binaries.
//
// The name is what counts and never the shape of the call: the same subcommand appears with -list,
// -write, -json and -0 in different targets, and the answer does not change. Both binaries are
// matched because a checking subcommand could be moved to either.
var subcommandInvocation = regexp.MustCompile(`\./cmd/peart(?:-portal)?\s+([a-z][a-z0-9-]*)`)

// subcommandReachException is one declared line: the subcommand, the reason it runs nowhere the gate
// reaches, and the line it sits on so a refusal can name it.
type subcommandReachException struct {
	line   int
	name   string
	reason string
}

// cmdSubcommandReachCheck parses the subcommand-reach-check subcommand's flags and runs it.
func cmdSubcommandReachCheck(args []string) int {
	fs := flag.NewFlagSet("subcommand-reach-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	makefile := fs.String("makefile", "Makefile", "the Makefile whose graph is walked from `check`")
	table := fs.String("commands", commandTableDefault, "the Go file declaring the command table")
	exceptions := fs.String("exceptions", subcommandReachExcptFile, "file declaring the deliberate exceptions")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runSubcommandReachCheck(*makefile, *table, *exceptions, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "subcommand-reach-check: %v\n", err)
		return 1
	}
	return 0
}

// runSubcommandReachCheck fails when a checking subcommand runs nowhere the gate reaches and nobody
// declared why.
//
// Fail-closed in the directions where a sweep would otherwise report an agreement it never measured:
// a command table it cannot parse, a table that declares no checking subcommand at all, a Makefile
// it cannot read, and a `check` target that does not exist. The second one matters as much as the
// first, because finding none means either the kind was renamed or the parse stopped working.
func runSubcommandReachCheck(makefile, table, exceptions string, out io.Writer) error {
	declared, err := readCheckingSubcommands(table)
	if err != nil {
		return err
	}
	graph, err := loadMakefile(makefile)
	if err != nil {
		return err
	}
	if _, ok := graph.prereqs[subcommandReachRoot]; !ok {
		return fmt.Errorf("%s declares no %q target, so there is no gate to measure reach from",
			makefile, subcommandReachRoot)
	}
	reached, err := reachedSubcommands(graph)
	if err != nil {
		return err
	}
	allowed, err := readSubcommandReachExceptions(exceptions)
	if err != nil {
		return err
	}
	byName := map[string]subcommandReachException{}
	var stale []string
	for _, e := range allowed {
		switch {
		case !containsString(declared, e.name):
			stale = append(stale, fmt.Sprintf("  %s:%d declares %q, which the command table does not"+
				" carry as a checking subcommand any more", exceptions, e.line, e.name))
		case reached[e.name] != "":
			stale = append(stale, fmt.Sprintf("  %s:%d declares %q, and %s invokes it now: the"+
				" declaration is spent and the list only shrinks", exceptions, e.line, e.name,
				reached[e.name]))
		default:
			byName[e.name] = e
		}
	}
	var orphans []string
	for _, name := range declared {
		if reached[name] != "" {
			continue
		}
		if _, ok := byName[name]; ok {
			continue
		}
		orphans = append(orphans, "  "+name)
	}
	if len(orphans) > 0 || len(stale) > 0 {
		return subcommandReachRefusal(orphans, stale, table, exceptions)
	}
	_, _ = fmt.Fprintf(out, "subcommand-reach-check: %d subcommand(s) declared %s in %s, %d invoked by a"+
		" target reachable from `%s`, %d declared in %s\n",
		len(declared), checkingKindName, table, len(declared)-len(byName), subcommandReachRoot,
		len(byName), exceptions)
	for _, name := range declared {
		if e, ok := byName[name]; ok {
			_, _ = fmt.Fprintf(out, "  %s runs nowhere the gate reaches, declared: %s\n", name, e.reason)
		}
	}
	return nil
}

// subcommandReachRefusal writes the two refusals as one message, because a run can earn both and
// fixing one at a time would hide the other.
func subcommandReachRefusal(orphans, stale []string, table, exceptions string) error {
	var b strings.Builder
	if len(orphans) > 0 {
		fmt.Fprintf(&b, "%d checking subcommand(s) of %s run nowhere `%s` reaches:\n%s\n",
			len(orphans), table, subcommandReachRoot, strings.Join(orphans, "\n"))
		b.WriteString("  A subcommand that runs nowhere is a check nobody gets the result of, and the\n")
		b.WriteString("  command table saying it exists is what makes that expensive. Two ways out, and\n")
		b.WriteString("  both are a decision somebody writes down: put the target that invokes it into\n")
		b.WriteString("  the right gate group, or declare it in " + exceptions + " with the reason it\n")
		b.WriteString("  cannot be in the gate.\n")
	}
	if len(stale) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%d declared exception(s) no longer correspond to anything:\n%s\n",
			len(stale), strings.Join(stale, "\n"))
		b.WriteString("  Remove the line. This file is a declaration and not a suppression, so it only\n")
		b.WriteString("  shrinks -- the symmetry .line-length-allow does not have.\n")
	}
	return errors.New(strings.TrimRight(b.String(), "\n"))
}

// readCheckingSubcommands returns the names the command table declares with the checking kind, in
// the order the table declares them.
//
// Parsed, never scanned. The table's entries are unkeyed composite literals whose first element is
// the name and whose third is the kind, which is the shape TestCommandTableIsWellFormed already
// holds; an entry of another shape is refused rather than skipped, because skipping one would make
// this check quietly measure a smaller table.
func readCheckingSubcommands(file string) ([]string, error) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", file, err)
	}
	var names []string
	found := false
	for _, decl := range parsed.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok || len(value.Names) != 1 || value.Names[0].Name != commandTableVar {
				continue
			}
			found = true
			if len(value.Values) != 1 {
				return nil, fmt.Errorf("%s declares %s with %d value(s); this check reads one slice"+
					" literal", file, commandTableVar, len(value.Values))
			}
			literal, ok := value.Values[0].(*ast.CompositeLit)
			if !ok {
				return nil, fmt.Errorf("%s declares %s as something other than a slice literal, which"+
					" this check cannot read", file, commandTableVar)
			}
			for _, elt := range literal.Elts {
				name, checking, err := commandEntry(fset, file, elt)
				if err != nil {
					return nil, err
				}
				if checking {
					names = append(names, name)
				}
			}
		}
	}
	if !found {
		return nil, fmt.Errorf("%s declares no %s variable: this check reads the command table from"+
			" there, and a table it cannot find is not a table with nothing in it", file, commandTableVar)
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s declares no subcommand of kind %s, which means the kind was renamed"+
			" or this parse stopped matching; either way nothing was measured", file, checkingKindName)
	}
	return names, nil
}

// commandEntry reads one entry of the table: its name, and whether its kind is the checking one.
func commandEntry(fset *token.FileSet, file string, elt ast.Expr) (string, bool, error) {
	entry, ok := elt.(*ast.CompositeLit)
	if !ok {
		return "", false, fmt.Errorf("%s:%d: an entry of %s is not a literal this check can read",
			file, fset.Position(elt.Pos()).Line, commandTableVar)
	}
	if len(entry.Elts) != 4 {
		return "", false, fmt.Errorf("%s:%d: an entry of %s has %d element(s); this check reads the"+
			" four of name, summary, kind and function", file, fset.Position(entry.Pos()).Line,
			commandTableVar, len(entry.Elts))
	}
	literal, ok := entry.Elts[0].(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return "", false, fmt.Errorf("%s:%d: the first element of an entry of %s is not a string",
			file, fset.Position(entry.Pos()).Line, commandTableVar)
	}
	name, err := strconv.Unquote(literal.Value)
	if err != nil {
		return "", false, fmt.Errorf("%s:%d: the name %s will not unquote: %w",
			file, fset.Position(entry.Pos()).Line, literal.Value, err)
	}
	kind, ok := entry.Elts[2].(*ast.Ident)
	if !ok {
		return "", false, fmt.Errorf("%s:%d: the kind of %q is not a plain identifier, so this check"+
			" cannot tell which kind it is", file, fset.Position(entry.Pos()).Line, name)
	}
	return name, kind.Name == checkingKindName, nil
}

// reachedSubcommands walks the Makefile from `check` and returns, for every subcommand invoked by a
// reachable recipe, the name of a target that invokes it.
//
// One target and not all of them: the answer to "does this run" is yes or no, and the first target
// found is enough to name in a census line. Which recipe spells which flag is not this check's
// business, as the regexp's own comment says.
func reachedSubcommands(graph *makefileGraph) (map[string]string, error) {
	reached := map[string]string{}
	state := map[string]int{}
	var walk func(string) error
	walk = func(name string) error {
		switch state[name] {
		case 1:
			return fmt.Errorf("the Makefile's dependency chain through %q is circular, so this check"+
				" cannot resolve what the gate reaches", name)
		case 2:
			return nil
		}
		state[name] = 1
		for _, line := range graph.recipe[name] {
			for _, m := range subcommandInvocation.FindAllStringSubmatch(line, -1) {
				if _, seen := reached[m[1]]; !seen {
					reached[m[1]] = name
				}
			}
		}
		for _, prereq := range graph.prereqs[name] {
			if err := walk(prereq); err != nil {
				return err
			}
		}
		state[name] = 2
		return nil
	}
	if err := walk(subcommandReachRoot); err != nil {
		return nil, err
	}
	return reached, nil
}

// readSubcommandReachExceptions reads the declared exceptions. A missing file is zero exceptions,
// which only makes this check stricter.
//
// Two tab-separated fields, the subcommand and the reason, and the reason is required: an exception
// without one is a suppression with a nicer name. The form is the one .go-install-pin-exceptions
// established, and so is the consequence -- a line that corresponds to nothing fails the guard, so
// the list only shrinks.
func readSubcommandReachExceptions(file string) ([]subcommandReachException, error) {
	raw, err := os.ReadFile(file) //nolint:gosec // path is this subcommand's own -exceptions flag
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	var declared []subcommandReachException
	for i, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 2 || strings.TrimSpace(fields[0]) == "" || strings.TrimSpace(fields[1]) == "" {
			return nil, fmt.Errorf("%s:%d is not two tab-separated fields with both filled: the"+
				" subcommand and the reason it runs nowhere the gate reaches. A declaration without a"+
				" reason is a suppression, and this file is not for those", file, i+1)
		}
		declared = append(declared, subcommandReachException{
			line:   i + 1,
			name:   strings.TrimSpace(fields[0]),
			reason: strings.TrimSpace(fields[1]),
		})
	}
	return declared, nil
}
