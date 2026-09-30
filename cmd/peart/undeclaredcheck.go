// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/js"
)

// cmdUndeclaredCheck parses the undeclared-check subcommand's flags and runs runUndeclaredCheck.
//
// `make undeclared-guard` calls it. It exists because of one defect: the portal's severity
// comparator referenced PeartPortalEngagementDetail while the class three hundred lines above was
// called PeartEngagementDetail. Every click on Severity threw a ReferenceError, the re-render died,
// and the table stayed in the server's order. It passed js-syntax, sixteen guards and the whole
// gate, because there is nothing syntactically wrong with a valid name that exists nowhere.
//
// All 74 modules open with // @ts-check and nothing in this repository read it. A diagnostic only
// the editor shows is not a gate, because the person running the gate is not reading the editor.
func cmdUndeclaredCheck(args []string) int {
	fs := flag.NewFlagSet("undeclared-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	roots := fs.String("roots", "web/js,web/portal/js", "comma-separated directories to scan")
	envPath := fs.String("environment", "web/js-environment.txt", "path to the reviewed list of browser globals")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runUndeclaredCheck(strings.Split(*roots, ","), *envPath, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "undeclared-check: %v\n", err)
		return 1
	}
	return 0
}

// finding is one identifier a module references and nothing declares.
type finding struct {
	file string
	line int
	name string
}

// runUndeclaredCheck fails when any module references an identifier that nothing declares: not
// locally, not through one of that file's own imports, and not in the reviewed environment list.
//
// What it does NOT check, which the target's own description repeats, because a guard that is
// trusted for more than it does is worse than no guard:
//
//   - It is not a type checker. A property that does not exist on an object (this._findigns), a call
//     with the wrong number of arguments, an argument of the wrong type: none of those are visible
//     here.
//   - An imported name that the source module does not export passes. This reads the binding the
//     import statement creates and never opens the other file, so `import { htlm } from "lit"` goes
//     through, while using `htlm` without importing it fails.
func runUndeclaredCheck(roots []string, envPath string, out io.Writer) error {
	environment, err := readEnvironment(envPath)
	if err != nil {
		return err
	}

	var findings []finding
	files := 0
	for _, root := range roots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				// The same cut licence-header-guard makes: vendored front-end code is not ours to
				// hold to our rules, and it is checked byte for byte by vendor-guard instead.
				if d.Name() == "vendor" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".js") {
				return nil
			}
			files++
			found, err := undeclaredIn(path, environment)
			if err != nil {
				return err
			}
			findings = append(findings, found...)
			return nil
		})
		if err != nil {
			return fmt.Errorf("scan %s: %w", root, err)
		}
	}
	if files == 0 {
		return fmt.Errorf("no .js file found under %s: with nothing parsed this check would pass over"+
			" any tree at all, so an empty sweep is a broken check and not a clean repository",
			strings.Join(roots, ", "))
	}

	if len(findings) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "identifier(s) referenced and declared nowhere:\n")
		for _, f := range findings {
			fmt.Fprintf(&b, "  %s:%d: %s\n", f.file, f.line, f.name)
		}
		b.WriteString("each one is either a name that should have been imported or declared -- the" +
			" defect this exists for -- or a browser global nobody has listed yet, which belongs in " +
			envPath + " after somebody reads it")
		return errors.New(b.String())
	}
	_, _ = fmt.Fprintf(out, "undeclared-check: %d module(s), every referenced identifier declared, imported"+
		" or listed in %s\n", files, envPath)
	return nil
}

// undeclaredIn returns what one module references and nothing declares.
func undeclaredIn(path string, environment map[string]bool) ([]finding, error) {
	src, err := os.ReadFile(path) //nolint:gosec // path comes from walking the repository's own web/ tree
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	ast, err := js.Parse(parse.NewInputBytes(src), js.Options{})
	if err != nil {
		// A file that does not parse is js-syntax's business, not this check's. Reporting it here too
		// would make one defect fail two gates with two different messages.
		return nil, nil
	}

	imported := importedNames(ast)
	var out []finding
	for _, v := range ast.Undeclared {
		name := string(v.Name())
		if imported[name] || environment[name] {
			continue
		}
		out = append(out, finding{file: path, line: firstReferenceLine(src, name), name: name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].line < out[j].line })
	return out, nil
}

// importedNames collects the local names this module's own import statements bind.
//
// This is the one thing computed outside what the parser hands back, and it is deliberately the only
// one: the parser's Scope does not treat an import binding as a declaration, so every imported name
// arrives in Undeclared. Reading them off ImportStmt is not rebuilding a scope model -- there is no
// cross-file resolution and no scope chain here, just the names one statement introduces.
//
// All four forms, proved against the parser rather than assumed:
//
//	import def from "m"            -> Default = "def"
//	import * as ns from "m"        -> Alias{Name: "*",    Binding: "ns"}
//	import { plain } from "m"      -> Alias{Name: "",     Binding: "plain"}
//	import { orig as alias } "m"   -> Alias{Name: "orig", Binding: "alias"}
//
// Binding is the local name in every case, which is what matters here; Name is what the other module
// called it, which this never needs.
func importedNames(ast *js.AST) map[string]bool {
	names := map[string]bool{}
	for _, stmt := range ast.List {
		imp, ok := stmt.(*js.ImportStmt)
		if !ok {
			continue
		}
		if len(imp.Default) > 0 {
			names[string(imp.Default)] = true
		}
		for _, alias := range imp.List {
			if len(alias.Binding) > 0 {
				names[string(alias.Binding)] = true
			}
		}
	}
	return names
}

// firstReferenceLine finds where to start looking, by the first line on which name appears as a
// whole word.
//
// Textual, because the parser's Var carries no position: it has the name, the use count and the
// declaration type, and nothing about where. The failure message says "first referenced at" rather
// than claiming this is the only use, and for the defect this guard exists to catch -- a name used
// in one place and declared in none -- the first occurrence is the place.
func firstReferenceLine(src []byte, name string) int {
	word := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
	scanner := bufio.NewScanner(strings.NewReader(string(src)))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		if word.MatchString(scanner.Text()) {
			return line
		}
	}
	return 0
}

// readEnvironment reads the reviewed list of globals the browser provides: one name per line, blank
// lines and # comments ignored.
//
// Missing, unreadable and empty each fail with their own message. A control file that was not read
// cannot produce a green run -- the lesson portal-guard learned when an allowlist of zero bytes made
// its awk file every route as allowed and report success having checked nothing.
func readEnvironment(path string) (map[string]bool, error) {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("%s is missing: it is the reviewed list of globals the browser provides,"+
			" and without it every one of them reads as an undefined identifier. Restore it rather than"+
			" removing this check", path)
	case err != nil:
		return nil, fmt.Errorf("%s cannot be read: %w", path, err)
	case info.Size() == 0:
		return nil, fmt.Errorf("%s is empty: not \"the browser provides nothing\", which would fail"+
			" every module at once, but a file with nothing in it for this check to read. If you"+
			" emptied it by accident, restore it", path)
	}

	raw, err := os.ReadFile(path) //nolint:gosec // path is this subcommand's own -environment flag
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	names := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		names[line] = true
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s declares no globals: it has content but every line is a comment or"+
			" blank, so nothing was read and every browser global would be reported as undefined", path)
	}
	return names, nil
}
