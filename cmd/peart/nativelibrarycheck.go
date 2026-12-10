// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
)

// Where the renderer's native library list is declared. Four declarants in three languages, and the
// agreement between them was prose until this check existed: the comment in the workflow step says
// so in its own words, "it is prose and not a mechanism, so the two move together only if whoever
// edits one reads this line". It failed twice running. libharfbuzz0b was absent from the workflow
// while the image had it, and the job passed anyway because pango pulls harfbuzz in, so the gap was
// covered by an accident of the environment; then libharfbuzz-subset0 was absent from both, and the
// cost was a red CI run whose cause took a round of investigation to name.
const (
	nativeLibraryDockerfile = "render/Dockerfile"
	nativeLibraryWorkflows  = ".github/workflows"
	nativeLibraryExtras     = ".native-library-extras"
)

// nativeLibraryPages are the handbook declarants, named one by one rather than globbed.
//
// Naming them bounds what this check compares. Every apt invocation on a prerequisites page is a
// prerequisite install, which is what makes "the union of what this page installs" the right reading
// there; over handbook/**.md it would not be, because a page about something else can install
// something else entirely. A third page that teaches this install is a line here, and the refusal
// below names what it read, so a page added to this list without the install reads as unreadable
// rather than as agreement.
var nativeLibraryPages = []string{
	"handbook/installation/prerequisites.md",
	"handbook/installation/prerequisites.pt.md",
}

// aptInstallForms are the two spellings of the installer this tree uses. apt-get is the one every
// declarant writes today; apt is accepted because a declarant that drifted to it would otherwise
// stop being read, and a declarant this check silently stops reading is the failure mode the whole
// file exists to refuse.
var aptInstallForms = map[string]bool{"apt-get": true, "apt": true}

// shellSeparators end an install invocation's arguments. The Dockerfile's RUN is the case that makes
// this necessary: it writes `apt-get install ... && rm -rf /var/lib/apt/lists/*` on one logical line,
// and reading to end of line would take rm and a glob for package names.
var shellSeparators = map[string]bool{"&&": true, "||": true, ";": true, "|": true, "&": true}

// debianPackageName is Debian policy's own shape for a package name: lowercase alphanumerics, plus,
// minus and dot, starting with an alphanumeric.
var debianPackageName = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*$`)

// nativeLibraryDeclarant is one file that names the list, with the form it was read by so that a
// refusal says how the reading was done and not only what it concluded.
type nativeLibraryDeclarant struct {
	file        string
	form        string
	packages    []string
	invocations int
}

// nativeLibraryExtra is one package a declarant names deliberately that the agreed set does not hold.
type nativeLibraryExtra struct {
	line   int
	pkg    string
	reason string
}

func cmdNativeLibraryCheck(args []string) int {
	fs := flag.NewFlagSet("native-library-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dockerfile := fs.String("dockerfile", nativeLibraryDockerfile, "the image that production installs")
	workflows := fs.String("workflows", nativeLibraryWorkflows, "directory of workflow files to sweep")
	extras := fs.String("extras", nativeLibraryExtras, "file of declared packages outside the set")
	pages := fs.String("pages", strings.Join(nativeLibraryPages, ","), "comma-separated handbook pages")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runNativeLibraryCheck(*dockerfile, *workflows, *extras,
		strings.Split(*pages, ","), os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "native-library-check: %v\n", err)
		return 1
	}
	return 0
}

// runNativeLibraryCheck fails when the declarants of the renderer's native library list do not name
// the same set of packages.
//
// It names both sets and decides neither, the way site-address-check does, because which of two
// lists is the stale one is a judgement about intent that no sweep holds the evidence for.
//
// Fail-closed in seven directions, and every one of them is a way to report an agreement that was
// never measured: a declarant that cannot be read; a named declarant carrying no install invocation;
// an invocation carrying no package; a token in an invocation that is neither flag nor package name;
// a workflow domain with no file, or with no file that installs anything; fewer than two declarants
// left to compare; and a declared extra no declarant names. The empty set agreeing with the empty
// set is the one result this check must never print as green.
func runNativeLibraryCheck(dockerfile, workflows, extras string, pages []string, out io.Writer) error {
	declarants, err := nativeLibraryDeclarants(dockerfile, workflows, pages)
	if err != nil {
		return err
	}
	if len(declarants) < 2 {
		return fmt.Errorf("only %d declarant(s) of the native library list were read, and comparing"+
			" fewer than two is not a comparison: a guard over a single declarant is satisfied by the"+
			" very thing it judges. Either a declarant moved, or a reader here stopped matching",
			len(declarants))
	}
	declared, err := readNativeLibraryExtras(extras)
	if err != nil {
		return err
	}
	if err := judgeNativeLibraryExtras(declared, declarants, extras); err != nil {
		return err
	}
	return judgeNativeLibrarySets(declarants, declared, extras, out)
}

// nativeLibraryDeclarants reads every declarant, in the three forms they are written in.
func nativeLibraryDeclarants(dockerfile, workflows string, pages []string) ([]nativeLibraryDeclarant, error) {
	var declarants []nativeLibraryDeclarant
	d, err := dockerfileDeclarant(dockerfile)
	if err != nil {
		return nil, err
	}
	declarants = append(declarants, d)
	fromWorkflows, err := workflowDeclarants(workflows)
	if err != nil {
		return nil, err
	}
	declarants = append(declarants, fromWorkflows...)
	for _, page := range pages {
		p, err := markdownDeclarant(strings.TrimSpace(page))
		if err != nil {
			return nil, err
		}
		declarants = append(declarants, p)
	}
	return declarants, nil
}

// dockerfileDeclarant reads the image production installs, reusing the same line joiner and the same
// escape-directive refusal image-platform-check reads this file with.
func dockerfileDeclarant(path string) (nativeLibraryDeclarant, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path is this subcommand's own -dockerfile flag
	if err != nil {
		return nativeLibraryDeclarant{}, fmt.Errorf("read %s: %w", path, err)
	}
	if directive := escapeDirective(raw); directive != "" {
		return nativeLibraryDeclarant{}, fmt.Errorf("%s carries a parser directive setting the escape"+
			" character to %q, so joining its continuation lines by backslash would read lines this"+
			" file does not have. That invalidates the reading and not the file", path, directive)
	}
	return declarantFrom(path, "Dockerfile RUN", dockerfileLines(raw))
}

// workflowDeclarants reads every workflow that installs anything, sweeping the directory rather than
// naming a file: the workflow that forgets the library is not one of the six that exist today.
func workflowDeclarants(dir string) ([]nativeLibraryDeclarant, error) {
	docs, err := readWorkflowDocs(dir)
	if err != nil {
		return nil, err
	}
	if len(docs) == 0 {
		return nil, fmt.Errorf("no workflow file was read under %s, so the workflow half of this"+
			" comparison measured nothing at all", dir)
	}
	var declarants []nativeLibraryDeclarant
	for _, doc := range docs {
		var parsed struct {
			Jobs map[string]struct {
				Steps []struct {
					Run string `yaml:"run"`
				} `yaml:"steps"`
			} `yaml:"jobs"`
		}
		if err := doc.doc.Decode(&parsed); err != nil {
			return nil, fmt.Errorf("%s has a shape whose steps cannot be read, and a workflow whose"+
				" steps this check cannot read is not one it may pass: %w", doc.file, err)
		}
		var lines []string
		for _, job := range parsed.Jobs {
			for _, step := range job.Steps {
				if step.Run != "" {
					lines = append(lines, scriptLines(step.Run)...)
				}
			}
		}
		packages, invocations, err := aptPackages(doc.file, lines)
		if err != nil {
			return nil, err
		}
		if invocations == 0 {
			continue
		}
		if len(packages) == 0 {
			return nil, fmt.Errorf("%s runs %d install invocation(s) that name no package at all, so"+
				" what it installs cannot be compared with what the others do", doc.file, invocations)
		}
		declarants = append(declarants, nativeLibraryDeclarant{
			file: doc.file, form: "workflow run step", packages: packages, invocations: invocations,
		})
	}
	if len(declarants) == 0 {
		return nil, fmt.Errorf("no workflow under %s installs a package, where one used to: the step"+
			" that gives the proofs the libraries production has is the declarant this half reads, and"+
			" a sweep that finds it nowhere agrees with everybody by having read nobody", dir)
	}
	return declarants, nil
}

// markdownDeclarant reads one handbook page, from its fenced code blocks and never its prose: a
// sentence naming a package teaches nothing a reader runs, and reading prose would make the set
// depend on how the page talks about the install rather than on the command it gives.
func markdownDeclarant(path string) (nativeLibraryDeclarant, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path is a declarant this subcommand was given
	if err != nil {
		return nativeLibraryDeclarant{}, fmt.Errorf("read %s: %w", path, err)
	}
	return declarantFrom(path, "markdown code block", scriptLines(fencedCode(string(raw))))
}

// declarantFrom turns one declarant's logical lines into its package set, refusing a named declarant
// that installs nothing: a file this check was told names the list, and in which it finds no install,
// is a file whose reader stopped matching, never a file that agrees with everyone by saying nothing.
func declarantFrom(path, form string, lines []string) (nativeLibraryDeclarant, error) {
	packages, invocations, err := aptPackages(path, lines)
	if err != nil {
		return nativeLibraryDeclarant{}, err
	}
	if invocations == 0 {
		return nativeLibraryDeclarant{}, fmt.Errorf("%s declares no install invocation this check can"+
			" read, in %d logical line(s) of its %s form. It is named here as a declarant of the"+
			" native library list, so finding none means the command moved or is no longer written"+
			" as an apt-get install, not that this file has nothing to say", path, len(lines), form)
	}
	if len(packages) == 0 {
		return nativeLibraryDeclarant{}, fmt.Errorf("%s runs %d install invocation(s) that name no"+
			" package at all, so what it installs cannot be compared with what the others do",
			path, invocations)
	}
	return nativeLibraryDeclarant{file: path, form: form, packages: packages, invocations: invocations}, nil
}

// fencedCode returns the contents of every fenced code block, which is where a page writes a command
// somebody runs.
func fencedCode(page string) string {
	var kept []string
	inside := false
	for _, line := range strings.Split(page, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inside = !inside
			continue
		}
		if inside {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// aptPackages reads the package arguments of every install invocation in the logical lines given.
//
// A token that is neither a flag nor a package name is a refusal and not a token to skip. The form
// of these commands is the input this check reads, so a form it does not recognise has to arrive as
// a red naming the token, rather than as a set quietly short of one package.
func aptPackages(file string, lines []string) ([]string, int, error) {
	seen := map[string]bool{}
	invocations := 0
	for _, line := range lines {
		tokens := strings.Fields(line)
		for i := 0; i+1 < len(tokens); i++ {
			if !aptInstallForms[strings.TrimPrefix(tokens[i], "/usr/bin/")] || tokens[i+1] != "install" {
				continue
			}
			invocations++
			for _, tok := range tokens[i+2:] {
				if shellSeparators[tok] {
					break
				}
				if strings.HasPrefix(tok, "-") {
					continue
				}
				if !debianPackageName.MatchString(tok) {
					return nil, 0, fmt.Errorf("%s writes %q among the arguments of an install"+
						" invocation, and that is neither a flag nor a Debian package name. This"+
						" check reads the form of these commands, so a form it does not recognise"+
						" is a refusal rather than an argument it skips: %q", file, tok, line)
				}
				seen[tok] = true
			}
		}
	}
	return sortedKeys(seen), invocations, nil
}

// judgeNativeLibraryExtras refuses a declaration no declarant names, which is what keeps the list
// shrinking: a spent declaration that outlives its reason forgives a package nobody installs.
func judgeNativeLibraryExtras(declared []nativeLibraryExtra, declarants []nativeLibraryDeclarant,
	file string) error {
	named := map[string]bool{}
	for _, d := range declarants {
		for _, p := range d.packages {
			named[p] = true
		}
	}
	for _, e := range declared {
		if !named[e.pkg] {
			return fmt.Errorf("%s:%d declares %q outside the native library set, and no declarant"+
				" installs it. A declaration that corresponds to nothing forgives nothing, so this"+
				" file only shrinks: delete the line", file, e.line, e.pkg)
		}
	}
	return nil
}

// judgeNativeLibrarySets compares what every declarant installs, once the declared extras are set
// aside, and prints the census when they agree.
func judgeNativeLibrarySets(declarants []nativeLibraryDeclarant, declared []nativeLibraryExtra,
	file string, out io.Writer) error {
	outside := map[string]bool{}
	for _, e := range declared {
		outside[e.pkg] = true
	}
	union := map[string]bool{}
	agreed := make([][]string, len(declarants))
	for i, d := range declarants {
		for _, p := range d.packages {
			if outside[p] {
				continue
			}
			union[p] = true
			agreed[i] = append(agreed[i], p)
		}
	}
	all := sortedKeys(union)
	var disagree []string
	for i, d := range declarants {
		if missing := missingFrom(all, agreed[i]); len(missing) > 0 {
			disagree = append(disagree, fmt.Sprintf("    %s (%s) does not name: %s",
				d.file, d.form, strings.Join(missing, " ")))
		}
	}
	if len(disagree) > 0 {
		var lists []string
		for i, d := range declarants {
			lists = append(lists, fmt.Sprintf("    %s (%s)\n      %s",
				d.file, d.form, strings.Join(agreed[i], " ")))
		}
		return fmt.Errorf("the %d declarant(s) of the renderer's native library list do not name the"+
			" same set, and this check cannot know which of them is wrong:\n%s\n  measured against the"+
			" union of all of them, %s:\n%s\n  One list was edited and the others were not. Decide"+
			" which, and change the rest; a package deliberately outside the set is declared in %s"+
			" with the reason, never left to differ",
			len(declarants), strings.Join(lists, "\n"), strings.Join(all, " "),
			strings.Join(disagree, "\n"), file)
	}
	_, _ = fmt.Fprintf(out, "native-library-check: %d declarant(s) agree on %d native library"+
		" package(s): %s\n", len(declarants), len(all), strings.Join(all, " "))
	for i, d := range declarants {
		extra := len(d.packages) - len(agreed[i])
		line := fmt.Sprintf("  %s (%s): %d package(s) in %d invocation(s)",
			d.file, d.form, len(d.packages), d.invocations)
		if extra > 0 {
			line += fmt.Sprintf(", %d declared outside the set", extra)
		}
		_, _ = fmt.Fprintln(out, line)
	}
	if len(declared) > 0 {
		var names []string
		for _, e := range declared {
			names = append(names, e.pkg)
		}
		_, _ = fmt.Fprintf(out, "  outside the set by declaration in %s: %s\n",
			file, strings.Join(names, " "))
	}
	return nil
}

// readNativeLibraryExtras reads the declared packages. A missing file is zero declarations, which
// only makes this check stricter.
//
// Two tab-separated fields, the package and the reason, and the reason is required: a declaration
// without one is a suppression with a nicer name. The form is the one .go-install-pin-exceptions
// established, and so is the consequence -- a line that corresponds to nothing fails the guard.
func readNativeLibraryExtras(file string) ([]nativeLibraryExtra, error) {
	raw, err := os.ReadFile(file) //nolint:gosec // path is this subcommand's own -extras flag
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	var declared []nativeLibraryExtra
	for i, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 2 || strings.TrimSpace(fields[0]) == "" || strings.TrimSpace(fields[1]) == "" {
			return nil, fmt.Errorf("%s:%d is not two tab-separated fields with both filled: the"+
				" package and the reason it sits outside the native library set. A declaration"+
				" without a reason is a suppression, and this file is not for those", file, i+1)
		}
		declared = append(declared, nativeLibraryExtra{
			line: i + 1, pkg: strings.TrimSpace(fields[0]), reason: strings.TrimSpace(fields[1]),
		})
	}
	return declared, nil
}

// missingFrom returns the members of all that one declarant's list does not hold.
func missingFrom(all, one []string) []string {
	held := map[string]bool{}
	for _, p := range one {
		held[p] = true
	}
	var missing []string
	for _, p := range all {
		if !held[p] {
			missing = append(missing, p)
		}
	}
	return missing
}

// sortedKeys returns a set's members in a stable order, so a refusal reads the same twice.
func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
