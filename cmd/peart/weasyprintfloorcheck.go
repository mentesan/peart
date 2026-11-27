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
	"regexp"
	"strconv"
	"strings"
)

// The WeasyPrint floor check asserts that the single version floor ADR 0005 sets is written the same
// way in the four files that have to agree about it, and that no fifth place judges it with a literal
// of its own:
//
//  1. internal/report/render.go declares sidecarMinVersion exactly once, read by parsing Go and not
//     by scanning text, so a declaration commented out is an absence rather than a hit;
//  2. render/app.py assigns MIN_VERSION exactly once, at module level, to a tuple of two integers;
//  3. render/requirements.in and render/requirements.txt pin weasyprint exactly once each. The .in is
//     the source pip-compile reads, the .txt the resolved output it writes with hashes, so the .in
//     decides what the next recompile produces and the .txt decides what the image installs today;
//  4. no file under .github/workflows/ names WeasyPrint next to a number.
//
// Neither the count of declarations nor the list of their paths is written down in this file's own
// output any more, both being derived from what was read: a hand-written three is exactly the way
// this check came to assert less than it claimed, having been built against a ticket that counted
// three files when the tree held four.
//
// The first four values have to be equal. They cannot share a source, since one is Go, one is Python
// and two are pip requirements one generated from the other, and render.go's comment used to promise
// instead that whoever changed the number would change it in all of them together: a wish, with
// nothing to notice when it was not kept.
//
// Reading both pip files rather than only the installed one is what makes the first failure name the
// file to edit. Editing the .txt by hand to follow a new floor is not silent either way, since the
// next recompile puts the old pin back and the guard then fails against the two code declarations,
// but that diagnosis arrives a round late and points at the generated file. It also couples this
// check to the pip-compile flow on purpose: if the .txt is ever hand written, or the .in stops
// existing, this fails on an unreadable file, which is the behaviour wanted over counting zero.
//
// What the floor buys is the fix for CVE-2025-68616, a url_fetcher SSRF bypass via HTTP redirect, and
// the defence that actually refuses a downgraded build is app.py's own check_version at sidecar
// startup, which exits instead of serving. That defence is worth exactly as much as the agreement
// between the floor it compares against and the floor the Go side believes in, which is the
// agreement measured here.
//
// Assertion 4 is the only one by text scan, and it holds in the direction that matters because it
// forbids the mention instead of requiring one: a workflow that names no WeasyPrint version has
// nothing to judge the floor with. It is still a scan, so its limit is said in the failure: it
// refuses the mention, it does not prove that no workflow decides the floor by some spelling that
// names neither the product nor a number.
//
// The ADR is not read. The floor is declared in prose there, prose spells a number many ways, and
// measuring it would need either a text scan, which would also hit the CVE identifier and the ADR's
// own index, or a parser for prose. That boundary is a decision and not an omission; both code
// comments keep naming the ADR.
//
// Unrecognised shape fails and never contributes zero: a file that cannot be read or parsed, a const
// or an assignment that is absent or declared twice, an indented MIN_VERSION, a value of another
// shape, and zero or several pins are refusals that name the reading which failed, because absence of
// reading and absence of divergence are opposite facts.
const (
	floorRenderGoDefault       = "internal/report/render.go"
	floorAppPyDefault          = "render/app.py"
	floorRequirementsDefault   = "render/requirements.txt"
	floorRequirementsInDefault = "render/requirements.in"
	floorWorkflowsDefault      = ".github/workflows"
	// floorGoConstName is the Go declaration assertion 1 looks for. Finding it by name is what makes
	// a rename a refusal instead of a silent pass over nothing.
	floorGoConstName = "sidecarMinVersion"
	// floorPyName is the Python side of the same number.
	floorPyName = "MIN_VERSION"
	// floorPackage is the distribution assertions 3 and 4 are about.
	floorPackage = "weasyprint"
)

var (
	// floorPyAssign matches the module-level assignment assertion 2 accepts: the name at column
	// zero, a tuple of exactly two integers, and nothing after it but an optional comment.
	floorPyAssign = regexp.MustCompile(`^` + floorPyName + `\s*=\s*\(\s*(\d+)\s*,\s*(\d+)\s*\)\s*(?:#.*)?$`)
	// floorPyAnyAssign matches any line that assigns the name, at any indentation and whatever the
	// value, so a shape this check cannot read becomes a refusal instead of a count of zero. A
	// commented-out line does not match, which is what makes the absence of the real assignment
	// visible rather than forgiven.
	floorPyAnyAssign = regexp.MustCompile(`^([ \t]*)` + floorPyName + `\s*=[^=]`)
	// floorPinLine matches the pin assertion 3 reads, anchored at the start of a line so that
	// pip-compile's own "# via weasyprint" annotations and the comment naming the ADR are not pins.
	floorPinLine = regexp.MustCompile(`(?im)^` + floorPackage + `==(\d+)\.(\d+)`)
	// floorMention and floorDigit are assertion 4's first clause, the product named on the same line
	// as a number.
	floorMention = regexp.MustCompile(`(?i)` + floorPackage)
	floorDigit   = regexp.MustCompile(`[0-9]`)
	// floorTuple is assertion 4's second clause: the two-integer tuple the removed CI step compared
	// against, which named no version on its own line. It counts only inside a file that mentions
	// WeasyPrint somewhere, because a tuple of two integers is otherwise an ordinary thing to write.
	floorTuple = regexp.MustCompile(`\(\s*\d+\s*,\s*\d+\s*\)`)
)

// floorValue is one declaration of the floor: where it was read, how it was written there, and the
// two numbers it means.
type floorValue struct {
	path  string
	raw   string
	major int
	minor int
}

// String renders a floor the way a failure message needs it, the numbers and the spelling together,
// because "68.0" and "(68, 0)" are the same floor written in two languages.
func (f floorValue) String() string {
	return fmt.Sprintf("%d.%d (written %s in %s)", f.major, f.minor, f.raw, f.path)
}

func cmdWeasyprintFloorCheck(args []string) int {
	fs := flag.NewFlagSet("weasyprint-floor-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	renderGo := fs.String("render-go", floorRenderGoDefault, "Go file declaring "+floorGoConstName)
	appPy := fs.String("app-py", floorAppPyDefault, "sidecar module assigning "+floorPyName)
	requirementsIn := fs.String("requirements-in", floorRequirementsInDefault,
		"pip-compile source pinning "+floorPackage)
	requirements := fs.String("requirements", floorRequirementsDefault,
		"resolved pip requirements pinning "+floorPackage)
	workflows := fs.String("workflows", floorWorkflowsDefault, "directory of CI workflows that may not name the floor")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runWeasyprintFloorCheck(*renderGo, *appPy, *requirementsIn, *requirements, *workflows,
		os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "weasyprint-floor-check: %v\n", err)
		return 1
	}
	return 0
}

// runWeasyprintFloorCheck fails when the four declarations of the floor stop agreeing, when a
// workflow starts naming a floor of its own, and equally when any of them cannot be read well enough
// to say.
func runWeasyprintFloorCheck(renderGo, appPy, requirementsIn, requirements, workflows string, out io.Writer) error {
	fromGo, err := floorFromGo(renderGo)
	if err != nil {
		return err
	}
	fromPy, err := floorFromPython(appPy)
	if err != nil {
		return err
	}
	declared := []floorValue{fromGo, fromPy}
	for _, file := range floorPipDeclarations(requirementsIn, requirements) {
		fromPin, pinErr := floorFromRequirements(file)
		if pinErr != nil {
			return pinErr
		}
		declared = append(declared, fromPin)
	}
	if err := requireOneFloor(declared); err != nil {
		return err
	}
	mentions, scanned, err := workflowFloorMentions(workflows)
	if err != nil {
		return err
	}
	if len(mentions) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "a file under %s names a WeasyPrint version floor of its own:", workflows)
		for _, mention := range mentions {
			fmt.Fprintf(&b, "\n  %s", mention)
		}
		b.WriteString("\n  A copy of the floor outside the files this check reads is a copy nothing compares with " +
			"them: the step this replaced judged " + requirements + " against a tuple written in the YAML, so the " +
			"two could drift and only the YAML's own opinion would be enforced. The floor belongs in the four " +
			"files this check reads, and the gate is what compares them.")
		return errors.New(b.String())
	}
	// Discarded deliberately, as the sibling checks do: a failed write to the gate's own stdout has
	// no repair available here, and the verdict this check exists to deliver is the exit status.
	paths := make([]string, len(declared))
	for i, value := range declared {
		paths[i] = value.path
	}
	_, _ = fmt.Fprintf(out, "weasyprint-floor-check: the floor is %d.%d in all %d declarations (%s), and none of "+
		"the %d workflow file(s) names one. The refusal that stops a downgraded sidecar is app.py's own "+
		"check_version at startup; this says the number it compares against is the number the Go side believes "+
		"in.\n", fromGo.major, fromGo.minor, len(declared), strings.Join(paths, ", "), scanned)
	return nil
}

// requireOneFloor reports assertions 1 to 3's agreement, printing every declaration when they differ:
// which one is wrong is a decision for whoever reads the failure, and printing only the mismatch
// would hide that the Dockerfile's interpreter series moved for the same reason.
func requireOneFloor(declared []floorValue) error {
	first := declared[0]
	agree := true
	for _, value := range declared[1:] {
		if value.major != first.major || value.minor != first.minor {
			agree = false
		}
	}
	if agree {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "the WeasyPrint floor is declared %d times and the declarations disagree:", len(declared))
	for _, value := range declared {
		fmt.Fprintf(&b, "\n  %s", value)
	}
	b.WriteString("\n  The floor exists for CVE-2025-68616, a url_fetcher SSRF bypass via HTTP redirect. The sidecar " +
		"refuses to start below its own floor, so a Go side that believes in a lower one would accept a build the " +
		"sidecar would have refused, and a Go side that believes in a higher one would refuse a sidecar that is " +
		"actually fine. Move them together, and ADR 0005 is where the number is decided.")
	return errors.New(b.String())
}

// floorFromGo reports assertion 1. It parses the file rather than scanning it, which is the whole
// difference between reading a declaration and finding a string: a const commented out leaves the
// text in place and the declaration gone, and only one of the two readings notices.
func floorFromGo(path string) (floorValue, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return floorValue{}, fmt.Errorf("cannot parse %s, so nothing about the Go side of the floor was "+
			"measured: %w", path, err)
	}
	var found []floorValue
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range value.Names {
				if name.Name != floorGoConstName {
					continue
				}
				read, err := goConstFloor(path, value, i)
				if err != nil {
					return floorValue{}, err
				}
				found = append(found, read)
			}
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return floorValue{}, fmt.Errorf("%s declares no const %s, so assertion 1 had nothing to read. This is "+
			"read by parsing Go, so a declaration that was commented out, renamed or moved to another file is an "+
			"absence here and not a string found somewhere in the bytes", path, floorGoConstName)
	default:
		return floorValue{}, fmt.Errorf("%s declares const %s %d times and this check cannot tell which one the "+
			"sidecar is compared against; the floor is one number", path, floorGoConstName, len(found))
	}
}

// goConstFloor reads one declaration of the Go const, refusing a shape it cannot turn into two
// numbers instead of guessing at one.
func goConstFloor(path string, spec *ast.ValueSpec, i int) (floorValue, error) {
	if i >= len(spec.Values) {
		return floorValue{}, fmt.Errorf("%s declares const %s with no value of its own, so there is no floor to "+
			"read there", path, floorGoConstName)
	}
	lit, ok := spec.Values[i].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return floorValue{}, fmt.Errorf("%s declares const %s as something other than a string literal, and this "+
			"check reads the floor off the literal; a computed value is a shape change to be decided, not "+
			"discovered", path, floorGoConstName)
	}
	raw, err := strconv.Unquote(lit.Value)
	if err != nil {
		return floorValue{}, fmt.Errorf("%s declares const %s as a string literal this check cannot unquote "+
			"(%s): %w", path, floorGoConstName, lit.Value, err)
	}
	major, minor, err := splitFloor(raw)
	if err != nil {
		return floorValue{}, fmt.Errorf("%s declares const %s as %q, which is not a major.minor floor: %w",
			path, floorGoConstName, raw, err)
	}
	return floorValue{path: path, raw: strconv.Quote(raw), major: major, minor: minor}, nil
}

// floorFromPython reports assertion 2. An indented assignment fails rather than being skipped: it
// would mean the module-level floor moved inside a function or a conditional, where a reader of the
// first two lines of the file can no longer see what the sidecar compares against.
func floorFromPython(path string) (floorValue, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path is this subcommand's own -app-py flag
	if err != nil {
		return floorValue{}, fmt.Errorf("cannot read %s, so nothing about the sidecar's own floor was measured: %w",
			path, err)
	}
	var found []floorValue
	var indented, unreadable []string
	for _, line := range strings.Split(string(raw), "\n") {
		any := floorPyAnyAssign.FindStringSubmatch(line)
		if any == nil {
			continue
		}
		if any[1] != "" {
			indented = append(indented, strings.TrimSpace(line))
			continue
		}
		match := floorPyAssign.FindStringSubmatch(line)
		if match == nil {
			unreadable = append(unreadable, strings.TrimSpace(line))
			continue
		}
		major, _ := strconv.Atoi(match[1])
		minor, _ := strconv.Atoi(match[2])
		found = append(found, floorValue{
			path: path, raw: fmt.Sprintf("(%d, %d)", major, minor), major: major, minor: minor,
		})
	}
	if len(indented) > 0 {
		return floorValue{}, fmt.Errorf("%s assigns %s at an indentation, which this check refuses rather than "+
			"reads: %s. The floor the sidecar compares against is a module constant, and an assignment inside a "+
			"function or a conditional means the value can depend on something, which is a shape change to be "+
			"decided", path, floorPyName, strings.Join(indented, "; "))
	}
	if len(unreadable) > 0 {
		return floorValue{}, fmt.Errorf("%s assigns %s to something other than a tuple of two integers: %s. The "+
			"floor is read off that tuple, and a value computed, imported or read from the environment cannot be "+
			"compared with the Go side here", path, floorPyName, strings.Join(unreadable, "; "))
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return floorValue{}, fmt.Errorf("%s has no module-level assignment of %s, so assertion 2 had nothing to "+
			"read. A commented-out assignment does not count, deliberately: that is exactly the edit that leaves "+
			"the text in the file and the constant gone", path, floorPyName)
	default:
		return floorValue{}, fmt.Errorf("%s assigns %s %d times at module level and the last one wins at runtime, "+
			"which makes the floor depend on the order of the file; the floor is one number", path, floorPyName,
			len(found))
	}
}

// pipDeclaration is one of assertion 3's two pins together with what its file is for. The role is
// carried rather than inferred from the path because the same missing pin means two different things,
// and a refusal that said only "pins no weasyprint" would leave whoever reads it to work out which of
// the two files to open.
type pipDeclaration struct {
	path string
	// role names the file's part in the pip-compile flow, for the first clause of a refusal.
	role string
	// stake says what goes wrong when this particular file's pin is unreadable, which is what tells
	// the two refusals apart.
	stake string
}

// floorPipDeclarations pairs the two pip files with their roles, source before output, which is the
// direction the generation runs in and therefore the order a reader needs them in.
func floorPipDeclarations(requirementsIn, requirements string) []pipDeclaration {
	return []pipDeclaration{
		{
			path: requirementsIn,
			role: "the source pip-compile reads",
			stake: "this file decides what the next recompile produces, and its own first line says to edit " +
				"it and never the generated one, so a floor missing here is a floor the next regeneration drops",
		},
		{
			path: requirements,
			role: "the resolved output pip-compile writes, with hashes",
			stake: "this file is what the sidecar image installs, so a floor missing here is a floor nothing " +
				"installs, whatever the source says",
		},
	}
}

// floorFromRequirements reports one half of assertion 3. Exactly one pin, because a requirements file
// with two pins of the same distribution installs whichever pip resolves last, and the floor this
// check compares would be the one that happened to be written first.
func floorFromRequirements(file pipDeclaration) (floorValue, error) {
	raw, err := os.ReadFile(file.path) //nolint:gosec // path is one of this subcommand's own flags
	if err != nil {
		return floorValue{}, fmt.Errorf("cannot read %s, %s, so nothing about the pinned version was measured: %w",
			file.path, file.role, err)
	}
	matches := floorPinLine.FindAllStringSubmatch(string(raw), -1)
	switch len(matches) {
	case 1:
		major, _ := strconv.Atoi(matches[0][1])
		minor, _ := strconv.Atoi(matches[0][2])
		return floorValue{
			path: file.path, raw: fmt.Sprintf("%s==%d.%d", floorPackage, major, minor), major: major, minor: minor,
		}, nil
	case 0:
		return floorValue{}, fmt.Errorf("%s pins no %s at the start of a line, so assertion 3 had nothing to read "+
			"there. That file is %s: %s", file.path, floorPackage, file.role, file.stake)
	default:
		return floorValue{}, fmt.Errorf("%s pins %s %d times and this check cannot tell which pin counts; that "+
			"file is %s, and the pin is one version", file.path, floorPackage, len(matches), file.role)
	}
}

// workflowFloorMentions reports assertion 4, and the count of files it scanned. Zero files scanned is
// a refusal: a guard that reads nothing cannot report that it found nothing.
func workflowFloorMentions(dir string) ([]string, int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, fmt.Errorf("cannot read %s, so nothing about a fourth copy of the floor was measured: %w",
			dir, err)
	}
	var mentions []string
	scanned := 0
	for _, entry := range entries {
		if entry.IsDir() || !isWorkflowFile(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(path) //nolint:gosec // path is built from a directory listing of the -workflows flag
		if err != nil {
			return nil, 0, fmt.Errorf("cannot read %s, so assertion 4 is unmeasured for it: %w", path, err)
		}
		scanned++
		mentions = append(mentions, floorMentionsIn(path, string(raw))...)
	}
	if scanned == 0 {
		return nil, 0, fmt.Errorf("%s holds no workflow file, so assertion 4 read nothing. Either the workflows "+
			"moved, in which case this check needs the new path, or the listing broke", dir)
	}
	return mentions, scanned, nil
}

// isWorkflowFile reports whether a directory entry is one GitHub Actions reads.
func isWorkflowFile(name string) bool {
	ext := filepath.Ext(name)
	return ext == ".yml" || ext == ".yaml"
}

// floorMentionsIn applies assertion 4's two clauses to one file: the product named next to a number
// on a line, and a two-integer tuple anywhere in a file that names the product at all.
func floorMentionsIn(path, content string) []string {
	namesPackage := floorMention.MatchString(content)
	var mentions []string
	for n, line := range strings.Split(content, "\n") {
		switch {
		case floorMention.MatchString(line) && floorDigit.MatchString(line):
			mentions = append(mentions, fmt.Sprintf("%s:%d names WeasyPrint next to a number: %s",
				path, n+1, strings.TrimSpace(line)))
		case namesPackage && floorTuple.MatchString(line):
			mentions = append(mentions, fmt.Sprintf("%s:%d carries a two-integer tuple in a file that names "+
				"WeasyPrint, which is the shape the removed step compared the pin against: %s",
				path, n+1, strings.TrimSpace(line)))
		}
	}
	return mentions
}

// splitFloor turns a dotted floor into its two leading numbers, refusing anything else. It is
// deliberately stricter than internal/report's own parseVersion, which tolerates a suffix because it
// reads what a sidecar reports: here the input is a number somebody wrote down as the floor, and a
// floor of "68.0rc1" is a thing to decide rather than to round.
func splitFloor(raw string) (int, int, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("want exactly two dot-separated parts, got %d", len(parts))
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, fmt.Errorf("major part %q is not a number", parts[0])
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, fmt.Errorf("minor part %q is not a number", parts[1])
	}
	return major, minor, nil
}
