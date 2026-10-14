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
	"path/filepath"
	"strings"
)

// Every file this package writes states the mode by name (task THE-MODE-IS-NAMED-WHERE-IT-IS-WRITTEN).
//
// The defect this generalises: THE-SIGNED-ARTEFACT-IS-BORN-READABLE-TOO found the signed artefact
// created 0600 while the generated report beside it was created servedFileMode, on an installation
// where the portal runs as another user and therefore could not read what it was given to serve.
// Both were literals somebody typed, and nothing in the gate could tell a right literal from a
// wrong one -- a number carries no intent, so no check can compare it against one.
//
// So the rule is total and mechanical: in internal/store, the mode argument of os.MkdirAll,
// os.WriteFile and os.OpenFile is an identifier. Which identifier is not this check's business;
// there are four, two in servedmode.go for what the portal serves and two in privatemode.go for
// what it must never reach, and each says in its own comment what makes a file one or the other.
//
// A write that needs a fifth mode gets a fifth named constant with its reason, never a literal and
// never an exception here: an exception would put back exactly the thing this refuses, a number
// whose rightness nobody can check.
//
// Tests are not read. Their writes are fixtures, where the mode is scenery rather than a decision
// about what an installation ends up holding, and the three that exist would have to name a
// constant to say nothing at all.
const (
	storeModeDirDefault = "internal/store"
	servedModeFile      = "servedmode.go"
	privateModeFile     = "privatemode.go"
)

// storeModeWriters are the calls whose mode argument this check reads, by the index that argument
// sits at: MkdirAll(path, perm), WriteFile(name, data, perm), OpenFile(name, flag, perm).
var storeModeWriters = map[string]int{
	"MkdirAll":  1,
	"WriteFile": 2,
	"OpenFile":  2,
}

// cmdStoreModeCheck parses the store-mode-check subcommand's flags and runs it.
func cmdStoreModeCheck(args []string) int {
	fs := flag.NewFlagSet("store-mode-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dir := fs.String("dir", storeModeDirDefault, "directory whose file writes must name their mode")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runStoreModeCheck(*dir, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "store-mode-check: %v\n", err)
		return 1
	}
	return 0
}

// runStoreModeCheck fails when a file write in dir passes a literal mode instead of a named one.
//
// Fail-closed in the two directions that would otherwise be silence: a directory it cannot read,
// and a directory where it finds no write at all. The second one matters as much as the first --
// this check is about a set of calls, and finding none means either they moved or the way they are
// recognised stopped working, neither of which may read as "nothing to complain about".
func runStoreModeCheck(dir string, out io.Writer) error {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("%s does not exist: this check reads the writes that live there, and with"+
			" nothing to read it cannot tell a directory whose writes all name their mode from one"+
			" that is not there at all", dir)
	case err != nil:
		return fmt.Errorf("read %s: %w", dir, err)
	}

	fset := token.NewFileSet()
	var offences []string
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			index, ok := modeArgumentIndex(call)
			if !ok || len(call.Args) <= index {
				return true
			}
			checked++
			if _, named := call.Args[index].(*ast.Ident); named {
				return true
			}
			position := fset.Position(call.Args[index].Pos())
			offences = append(offences, fmt.Sprintf("%s:%d: %s passes %s as its mode",
				filepath.Join(dir, name), position.Line, callName(call), exprText(call.Args[index])))
			return true
		})
	}

	if checked == 0 {
		return fmt.Errorf("found no os.MkdirAll, os.WriteFile or os.OpenFile call in %s: this check"+
			" is about those calls, so finding none means they moved or stopped being recognised,"+
			" and either way it is no longer checking anything", dir)
	}
	if len(offences) > 0 {
		return fmt.Errorf("%d file write(s) in %s spell the mode instead of naming it:\n  %s\n"+
			"A number says nothing about why it is that number, which is how a signed artefact came"+
			" out 0600 beside a report that came out 0640 and nothing in the gate noticed. Use one of"+
			" the named modes (%s declares the two for what the portal serves, %s the two for what it"+
			" must never reach), or, if this write genuinely needs another, add a fifth constant with"+
			" its reason written beside it -- never a literal here",
			len(offences), dir, strings.Join(offences, "\n  "),
			filepath.Join(dir, servedModeFile), filepath.Join(dir, privateModeFile))
	}

	_, _ = fmt.Fprintf(out, "store-mode-check: %d file write(s) in %s, every one naming its mode\n",
		checked, dir)
	return nil
}

// modeArgumentIndex reports which argument of call is the mode, for the three os functions that
// take one. Matched on the package qualifier as written, which is how every call in internal/store
// spells it; a dot-import of os would hide from this, and this repository has none.
func modeArgumentIndex(call *ast.CallExpr) (int, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return 0, false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "os" {
		return 0, false
	}
	index, ok := storeModeWriters[sel.Sel.Name]
	return index, ok
}

// callName renders os.WriteFile and friends for the message.
func callName(call *ast.CallExpr) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "the call"
	}
	return "os." + sel.Sel.Name
}

// exprText renders the offending argument the way it was written, so the message quotes the literal
// rather than describing it.
func exprText(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.BasicLit:
		return e.Value
	case *ast.CallExpr:
		// fs.FileMode(0o600) and the like: named type, literal value, same defect.
		if len(e.Args) == 1 {
			return callName(e) + "(" + exprText(e.Args[0]) + ")"
		}
	}
	return "an expression that is not a named constant"
}
