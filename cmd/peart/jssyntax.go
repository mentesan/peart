// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/js"
)

// defaultJSSyntaxDirs are the two directories that hold every application ES module this server
// embeds and serves: web/js (the internal surface) and web/portal/js (the portal). Their sibling
// web/vendor and web/portal/vendor directories hold third-party code and are never walked, because
// they are not roots js-syntax is ever pointed at, not because of any filter applied to what a walk
// finds.
var defaultJSSyntaxDirs = []string{"web/js", "web/portal/js"}

// cmdJSSyntax parses the js-syntax subcommand's arguments and runs runJSSyntaxCheck against every
// directory named, or defaultJSSyntaxDirs when none are given.
func cmdJSSyntax(args []string) int {
	fset := flag.NewFlagSet("js-syntax", flag.ContinueOnError)
	fset.SetOutput(os.Stderr)
	if err := fset.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	dirs := fset.Args()
	if len(dirs) == 0 {
		dirs = defaultJSSyntaxDirs
	}

	if err := runJSSyntaxCheck(dirs, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "js-syntax: %v\n", err)
		return 1
	}
	return 0
}

// runJSSyntaxCheck walks every directory in dirs for "*.js" files, in a stable sorted order, and
// parses each as an ES module. EDITOR-ADJUST (e78d7a0) shipped a module with a backtick-commented
// line inside a template literal: the stray backtick closed the string early and invalidated the
// whole module, blanking every screen that imported it, a defect the browser suite eventually caught
// but only after a full run. tdewolff/parse/v2/js parses import and export statements as well as
// plain script syntax, so a malformed one -- an unterminated string, an unbalanced brace, a
// malformed import -- fails here in about a second, naming the file and the exact line and column,
// before a single browser launches. This is parse validity only, never style: a module that parses
// can still be wrong in every other way.
//
// The first file that fails to parse stops the run and is reported; there is nothing more useful to
// say about the files after it, and the whole point of this check is being fast, not exhaustive.
func runJSSyntaxCheck(dirs []string, out, errOut io.Writer) error {
	var files []string
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || filepath.Ext(path) != ".js" {
				return nil
			}
			files = append(files, path)
			return nil
		})
		if err != nil {
			return fmt.Errorf("walk %s: %w", dir, err)
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return fmt.Errorf("no .js files found under %v", dirs)
	}

	for _, path := range files {
		// path is always one of the fixed directories above, walked by filepath.WalkDir just
		// before this loop, never user or request input.
		data, err := os.ReadFile(path) //nolint:gosec // G304: path from WalkDir over a fixed root, see above
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		if _, err := js.Parse(parse.NewInput(bytes.NewReader(data)), js.Options{}); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}

	writef(out, "js-syntax: %d module(s) parsed clean across %v\n", len(files), dirs)
	return nil
}
