// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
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
)

// The two halves of one list. The Makefile's check target is the concatenation of group targets, so a
// gate target has nowhere to hide outside a group; this check is the other half, and it fails when a
// group the gate depends on is invoked by no workflow at all.
//
// Group targets are recognised by their prefix, which is a construction rule and not an exception
// list: a group is named check-<something>, and anything in check that is not is not a group. The
// browser suite is the one prerequisite that is deliberately not a group -- the CI runs it through its
// own wrapper with retries and an explicit list of internal/httpapi tests, which no Makefile target
// expresses.
const (
	gateTarget      = "check"
	groupPrefix     = "check-"
	workflowsDir    = ".github/workflows"
	makefileDefault = "Makefile"
)

// cmdCIParityCheck parses the ci-parity-check subcommand's flags and runs it.
func cmdCIParityCheck(args []string) int {
	fs := flag.NewFlagSet("ci-parity-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	makefile := fs.String("makefile", makefileDefault, "path to the Makefile that defines the gate")
	workflows := fs.String("workflows", workflowsDir, "directory holding the CI workflow files")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runCIParityCheck(*makefile, *workflows, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "ci-parity-check: %v\n", err)
		return 1
	}
	return 0
}

// runCIParityCheck fails when a group target the gate depends on is invoked by no workflow.
//
// Fail-closed in every direction that would otherwise be silence: a Makefile that cannot be read, a
// gate target that is not there, a gate with no group at all, and a workflows directory that is
// missing, unreadable or empty. The last one deserves saying out loud: the absence of the directory is
// a failure and not a configuration. A shallow clone or an export that drops .github arrives here
// with nothing to compare, and "nothing to compare" has to read as red, because the one thing this
// check exists to prevent is a list shrinking without anybody noticing.
func runCIParityCheck(makefile, workflows string, out io.Writer) error {
	graph, err := loadMakefile(makefile)
	if err != nil {
		return err
	}
	groups, err := gateGroups(graph, makefile)
	if err != nil {
		return err
	}
	invoked, files, err := invokedTargets(workflows)
	if err != nil {
		return err
	}

	var missing []string
	for _, group := range groups {
		if !invoked[group] {
			missing = append(missing, group)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s depends on %s, and no file under %s runs %s. The gate and the CI are one"+
			" list: a group in the gate that no job invokes is a set of checks that pass locally and"+
			" never run anywhere else. Either a job runs it, or it does not belong in %s",
			gateTarget, strings.Join(missing, ", "), workflows,
			"make "+strings.Join(missing, " / make "), gateTarget)
	}

	jobs, err := workflowJobs(workflows)
	if err != nil {
		return err
	}
	pairs, err := checkJobsCanRunTheirGroups(graph, groups, jobs)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintf(out, "ci-parity-check: %s depends on %d group(s) -- %s -- and every one of them"+
		" is invoked by one of the %d workflow file(s) under %s; of the %d job(s) there, the %d that"+
		" invoke a group provide every tool their group's preflights probe for\n",
		gateTarget, len(groups), strings.Join(groups, ", "), files, workflows,
		len(jobs), pairs)
	return nil
}

// loadMakefile reads and parses the Makefile both halves of this check read.
func loadMakefile(makefile string) (*makefileGraph, error) {
	raw, err := os.ReadFile(makefile) //nolint:gosec // path is this subcommand's own -makefile flag
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("%s is missing: it is where the gate's own list lives, so there is"+
			" nothing to compare the workflows against", makefile)
	case err != nil:
		return nil, fmt.Errorf("read %s: %w", makefile, err)
	}
	return parseMakefile(string(raw)), nil
}

// gateGroups returns the group targets the gate depends on, in the order the Makefile lists them.
func gateGroups(graph *makefileGraph, makefile string) ([]string, error) {
	prereqs, ok := graph.prereqs[gateTarget]
	if !ok {
		return nil, fmt.Errorf("%s defines no %q target: this check reads the gate's own prerequisite"+
			" list, and without that line it has nothing to read", makefile, gateTarget)
	}
	var groups []string
	for _, p := range prereqs {
		if strings.HasPrefix(p, groupPrefix) {
			groups = append(groups, p)
		}
	}
	if len(groups) == 0 {
		return nil, fmt.Errorf("%s's %q target depends on no %s* group: the gate is written as a flat"+
			" list again, and a flat list is what lets a target sit in the gate while no job runs it."+
			" Not having a group to check is not the same as every group being covered",
			makefile, gateTarget, groupPrefix)
	}
	return groups, nil
}

// invokedTargets collects every target any workflow MENTIONS as `make <name>` outside a comment, and
// counts the files read.
//
// Mentions, not invocations, and the word is chosen. Comment lines and trailing comments are dropped,
// because several workflows here name `make check` in prose and counting those would make this agree
// with itself about a job that does not exist. What survives is any remaining text, so a step called
// `- name: Run make check-spec in the spec job` would satisfy this guard without running anything. No
// workflow's name: cites make today.
//
// Not closed with a parser, deliberately. The legitimate make lives inside the scalar block of a
// `run: |`, two or more lines below the key, so telling a name: from a run: means understanding YAML
// block scalars -- disproportionate to the risk, because the worst case here is a false green on one
// group, not a boundary down: every check inside that group still runs locally and the gate still
// fails on it.
//
// Reachability is the other thing this does not judge. A workflow no trigger ever fires counts as an
// invocation if it names the group. Closing that means reading `on:` and deciding what reaches
// production, which is a different question from the one this guard asks.
//
// Half of that question has an owner since task THE-SCHEDULED-GATE-DECLARES-ITS-CLOCK:
// scheduled-group-check reads the `on:` block and refuses a group declared in .scheduled-groups that
// no workflow invokes under a cron schedule. It does not judge what reaches production either, and
// the sentence above stays true of this sweep; what it adds is that a group whose answer changes
// when the world does is read on a clock rather than on a push.
func invokedTargets(workflows string) (map[string]bool, int, error) {
	info, err := os.Stat(workflows)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, 0, fmt.Errorf("%s does not exist: the absence of the workflow directory is a"+
			" failure here and not a configuration -- with no workflow to read, this check cannot tell"+
			" a CI that runs everything from one that runs nothing. A shallow clone or an export that"+
			" drops it fails for that reason and not because of a bug", workflows)
	case err != nil:
		return nil, 0, fmt.Errorf("stat %s: %w", workflows, err)
	case !info.IsDir():
		return nil, 0, fmt.Errorf("%s is not a directory", workflows)
	}

	invocation := regexp.MustCompile(`\bmake\s+([a-zA-Z0-9][a-zA-Z0-9_-]*)`)
	invoked := map[string]bool{}
	files := 0
	err = filepath.WalkDir(workflows, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if ext := strings.ToLower(filepath.Ext(path)); ext != ".yml" && ext != ".yaml" {
			return nil
		}
		raw, err := os.ReadFile(path) //nolint:gosec // path comes from walking the directory given
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		files++
		for _, line := range strings.Split(string(raw), "\n") {
			// A comment is not an invocation. Every workflow here explains its steps in comments, and
			// several of them name `make check` in prose; counting those would make the check agree
			// with itself about a job that does not exist.
			if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "#") {
				continue
			}
			if i := strings.Index(line, " #"); i >= 0 {
				line = line[:i]
			}
			for _, m := range invocation.FindAllStringSubmatch(line, -1) {
				invoked[m[1]] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("walk %s: %w", workflows, err)
	}
	if files == 0 {
		return nil, 0, fmt.Errorf("%s holds no workflow file: with nothing parsed this check would"+
			" pass over any repository at all, so an empty sweep is a broken check and not a CI that"+
			" happens to be empty", workflows)
	}
	return invoked, files, nil
}

// The second half of the same question (task THE-PARITY-GUARD-MEASURES-WHAT-A-JOB-CAN-RUN). Naming is
// what the check above measures; executability is what it missed. ca9701c (2026-09-08) gave lint and
// vuln one shared preflight that demanded golangci-lint AND govulncheck, so the job running
// `make check-go` was refused for the missing govulncheck and the job running `make check-vuln` for the
// missing golangci-lint. Every group was still named by a workflow, so this file stayed green for a
// month while no push passed CI and the vulnerability job never reached govulncheck once.
//
// What a group demands is read from the Makefile and never written here: the tools that appear in
// `command -v <tool>` inside the preflight targets reachable from the group through the dependency
// chain. A list in Go would be a second place to forget, which is the shape of the defect this whole
// file exists to prevent.
//
// What a job provides is read from the job's own block. The three forms this repository uses are
// below, each with its reason, and anything a required tool needs beyond them reads as not provided --
// fail closed, so a new way of installing a tool arrives as a red naming the tool, not as silence.
//
// Green here does not predict a green CI. This compares what a job provides against what a group's
// preflights demand; it runs nothing, and a group's work can still fail for its own reasons.
const (
	// exemptTool is the one tool a job never has to provide, and the exemption is named rather than a
	// list because a list is where the second one hides. actions/setup-go installs the Go distribution
	// in every job that uses it, and a job that runs any make target at all has it.
	exemptTool = "go"
	// jobsKey starts the mapping whose two-space keys are the job names.
	jobsKey = "jobs:"
)

// toolProviders maps a step this repository really writes to the tools that step puts on PATH.
//
// Deliberately enumerated and not guessed from names: a step is recognised by what it is, not by
// whether some substring of it looks like a tool. The Go distribution entry carries gofmt as well as
// go, because the action installs one distribution and gofmt is one of its commands -- fmt-check's own
// preflight asks for gofmt by name, and it is provided, not exempted.
var toolProviders = []struct {
	// marker is the text that identifies the step inside the job's block.
	marker string
	// tools are what that step puts on PATH.
	tools []string
	// why records the reason, so a later reader does not have to rediscover it.
	why string
}{
	{
		marker: "uses: actions/setup-go",
		tools:  []string{"go", "gofmt"},
		why:    "the action installs a Go distribution, whose bin directory holds both commands",
	},
	{
		marker: "uses: actions/setup-python",
		tools:  []string{"python3"},
		why:    "the action puts the interpreter on PATH under that name",
	},
}

// pipInstall matches `pip install <distribution>`, which is how the spec job gets
// openapi-spec-validator. The distribution name is taken as the command name, and that equality is
// true in this tree and false in general: PyPI names a distribution, not the console script it
// installs, and plenty of them differ. The honest handling is this one -- assume the names match and
// let the guard refuse, naming the tool it cannot find, the day one does not. The repair then is to
// declare that provision here with its reason, never to loosen the matching into guessing.
var pipInstall = regexp.MustCompile(`\bpip3?\s+install\s+(.+)$`)

// goInstall matches `go install <module path>@<version>`, which is how this repository installs every
// tool that is not an action: the binary lands in GOBIN under the last element of the path, with a
// major-version element (/v2, /v8) skipped because it names the module and never the command.
var goInstall = regexp.MustCompile(`\bgo\s+install\s+"?([^\s"@]+)@`)

// commandProbe matches a preflight's own `command -v <tool>`, which is the only declaration of a tool
// requirement this check reads. A tool a target merely runs stays invisible here, and that is the
// documented boundary: the answer to an unguarded tool is to give the target a preflight, not to teach
// this check to recognise tool names inside recipes. secrets runs gitleaks that way today, and the go
// job does install it.
var commandProbe = regexp.MustCompile(`command -v (\S+)`)

// probedTool strips the shell punctuation that can sit around the name commandProbe captures. The
// pattern takes every non-space character, so inside `$(command -v gitleaks)` it reads the tool as
// `gitleaks)`, a name no job provides and none ever will: the red that follows sends whoever reads it
// to investigate a job for not providing a tool that does not exist. That cost a gate run in task
// A-MOVED-TO-CODE-CHECK-CHANGES-ONLY-WHEN-THE-CODE-DOES, where the recipe being written was the first
// in this tree not to leave a space after the tool name.
//
// Every probe here left that space, which is convention and not mechanism, and a convention only
// discovered by breaking it protects nothing.
//
// A closing paren is dropped only when the token has more of them than it has opening ones, and that
// balance rule is the whole reason this is not a plain Trim: `command -v $(GO)` is how a requirement
// spelled through a variable reaches resolveTool, and a trim that took the final `)` off it would turn
// the one expansion this check does into a tool literally named `$(GO`. Quotes and the semicolon carry
// no such meaning and come off either end. No executable name contains any of these characters, so
// trimming too much cannot hide a legitimate name; trimming too little keeps the defect in a form
// nobody tested, which is why the cases cover three shapes and not one.
func probedTool(token string) string {
	for len(token) > 0 {
		last := token[len(token)-1]
		if last == '"' || last == '\'' || last == ';' {
			token = token[:len(token)-1]
			continue
		}
		if last == ')' && strings.Count(token, ")") > strings.Count(token, "(") {
			token = token[:len(token)-1]
			continue
		}
		break
	}
	return strings.TrimLeft(token, `"'`)
}

// makefileGraph is the Makefile read as a graph: what each target depends on, what each target's recipe
// says, and the simple variable assignments needed to resolve a probed tool spelled `$(GO)`.
type makefileGraph struct {
	prereqs map[string][]string
	recipe  map[string][]string
	vars    map[string]string
}

// parseMakefile reads the graph in one pass.
//
// Targets are recognised the way make itself distinguishes them from assignments: a colon that is not
// part of `:=`. Recipe lines are the tab-indented ones, which is also make's own rule, so a line that
// merely mentions a colon inside a recipe is never mistaken for a target.
func parseMakefile(raw string) *makefileGraph {
	g := &makefileGraph{
		prereqs: map[string][]string{},
		recipe:  map[string][]string{},
		vars:    map[string]string{},
	}
	assignment := regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\s*[:?+]?=\s*(.*)$`)
	lines := strings.Split(raw, "\n")
	current := ""
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "\t") {
			if current != "" {
				g.recipe[current] = append(g.recipe[current], line)
			}
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, " ") {
			continue
		}
		if m := assignment.FindStringSubmatch(line); m != nil {
			g.vars[m[1]] = strings.TrimSpace(m[2])
			continue
		}
		colon := strings.Index(line, ":")
		if colon < 0 {
			continue
		}
		left := strings.TrimSpace(line[:colon])
		rest := line[colon+1:]
		for strings.HasSuffix(strings.TrimRight(rest, " \t"), "\\") && i+1 < len(lines) {
			rest = strings.TrimSuffix(strings.TrimRight(rest, " \t"), "\\") + " " + lines[i+1]
			i++
		}
		if j := strings.Index(rest, "##"); j >= 0 {
			rest = rest[:j]
		}
		names := strings.Fields(left)
		if len(names) == 0 {
			continue
		}
		current = names[len(names)-1]
		for _, name := range names {
			g.prereqs[name] = append(g.prereqs[name], strings.Fields(rest)...)
		}
	}
	return g
}

// resolveTool expands a probed name that is a variable reference, so `command -v $(GO)` reads as the
// tool the Makefile means. An unresolvable reference is an error and never a tool named "$(X)":
// guessing there would turn an unreadable Makefile into a requirement nobody can satisfy.
func (g *makefileGraph) resolveTool(name string) (string, error) {
	for strings.HasPrefix(name, "$(") && strings.HasSuffix(name, ")") ||
		strings.HasPrefix(name, "${") && strings.HasSuffix(name, "}") {
		key := name[2 : len(name)-1]
		value, ok := g.vars[key]
		if !ok {
			return "", fmt.Errorf("a preflight probes `command -v %s` and the Makefile assigns no %s:"+
				" this check cannot tell which tool is being asked for, and a requirement it cannot"+
				" read is not a requirement it may skip", name, key)
		}
		if fields := strings.Fields(value); len(fields) > 0 {
			name = fields[0]
		} else {
			return "", fmt.Errorf("the Makefile assigns %s an empty value, so `command -v %s` names no"+
				" tool", key, name)
		}
	}
	return name, nil
}

// toolsRequiredBy returns every tool the preflights reachable from target probe for, sorted, with the
// exemption deliberately not applied: a group whose only probe is for the Go binary has declared a
// preflight, and a group that probes nothing has not. Filtering here would collapse the two, and the
// refusal for the second one would then fire on the first.
//
// Cycles are an error rather than a stack overflow: a dependency chain that cannot be walked is the
// third fail-closed case, and a check that crashed would at least be loud while one that silently
// stopped walking would report fewer requirements than the Makefile has.
func (g *makefileGraph) toolsRequiredBy(target string) ([]string, error) {
	found := map[string]bool{}
	state := map[string]int{}
	var walk func(string) error
	walk = func(name string) error {
		switch state[name] {
		case 1:
			return fmt.Errorf("the Makefile's dependency chain through %q is circular, so this check"+
				" cannot resolve what that target requires", name)
		case 2:
			return nil
		}
		state[name] = 1
		for _, line := range g.recipe[name] {
			for _, m := range commandProbe.FindAllStringSubmatch(line, -1) {
				tool, err := g.resolveTool(probedTool(m[1]))
				if err != nil {
					return err
				}
				found[tool] = true
			}
		}
		for _, prereq := range g.prereqs[name] {
			if err := walk(prereq); err != nil {
				return err
			}
		}
		state[name] = 2
		return nil
	}
	if err := walk(target); err != nil {
		return nil, err
	}
	tools := make([]string, 0, len(found))
	for tool := range found {
		tools = append(tools, tool)
	}
	sort.Strings(tools)
	return tools, nil
}

// workflowJob is one job's name and the lines of its own block, which is the unit that matters: a job
// is what installs a tool, and attributing a whole file's steps to a whole file's invocations is how
// the measurement this file used to make could be true of a repository whose CI could not run.
type workflowJob struct {
	file string
	name string
	body []string
}

// jobsOf splits one workflow into its jobs.
//
// Fail closed on a structure it does not recognise, which is the acoupling this task accepts
// deliberately: the check now depends on the shape of the workflow files, and the way that dependency
// stays honest is that an unreadable shape is red. A file with no jobs mapping, or a jobs mapping whose
// keys it cannot see, stops the check instead of contributing nothing.
func jobsOf(file string, raw string) ([]workflowJob, error) {
	lines := strings.Split(raw, "\n")
	start := -1
	for i, line := range lines {
		if !strings.HasPrefix(line, jobsKey) {
			continue
		}
		// A jobs mapping written inline (`jobs: {}`) is a mapping this check cannot walk. Saying so is
		// different from saying the key is absent, and the difference is the whole repair.
		if rest := strings.TrimSpace(strings.TrimPrefix(line, jobsKey)); rest != "" {
			return nil, fmt.Errorf("%s writes its %q inline (%s): this check reads the job names as the"+
				" two-space keys of a block mapping, so it found no job under it and cannot tell which"+
				" job provides which tool", file, jobsKey, rest)
		}
		start = i + 1
		break
	}
	if start < 0 {
		return nil, fmt.Errorf("%s has no %q mapping of its own: this check reads tools per job, and a"+
			" workflow whose jobs it cannot find is a workflow it cannot measure. Not having been able"+
			" to read the jobs is not the same as a job providing everything it needs", file, jobsKey)
	}
	jobKey := regexp.MustCompile(`^  ([A-Za-z0-9_.-]+):`)
	var jobs []workflowJob
	for i := start; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(line, " ") {
			break
		}
		if m := jobKey.FindStringSubmatch(line); m != nil {
			jobs = append(jobs, workflowJob{file: file, name: m[1]})
			continue
		}
		if len(jobs) > 0 {
			jobs[len(jobs)-1].body = append(jobs[len(jobs)-1].body, line)
		}
	}
	if len(jobs) == 0 {
		return nil, fmt.Errorf("%s declares %q and this check found no job under it: the keys are read"+
			" at two spaces of indentation, and finding none means the structure changed into something"+
			" this check no longer understands", file, jobsKey)
	}
	return jobs, nil
}

// workflowJobs collects every job of every workflow file, walked the same way the sweep above walks.
//
// Walked a second time rather than threaded through the first: the sweep's own fail-closed messages are
// the ones this file has always printed for a missing, unreadable or empty directory, and leaving them
// untouched is worth one extra pass over four small files.
func workflowJobs(workflows string) ([]workflowJob, error) {
	var jobs []workflowJob
	err := filepath.WalkDir(workflows, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if ext := strings.ToLower(filepath.Ext(path)); ext != ".yml" && ext != ".yaml" {
			return nil
		}
		raw, err := os.ReadFile(path) //nolint:gosec // path comes from walking the directory given
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		found, err := jobsOf(filepath.Base(path), string(raw))
		if err != nil {
			return err
		}
		jobs = append(jobs, found...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return jobs, nil
}

// invokes reports whether the job's own block runs `make target`, under the same comment rules the
// whole-directory sweep above uses.
func (j workflowJob) invokes(target string) bool {
	want := regexp.MustCompile(`\bmake\s+` + regexp.QuoteMeta(target) + `\b`)
	for _, line := range j.body {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "#") {
			continue
		}
		if i := strings.Index(line, " #"); i >= 0 {
			line = line[:i]
		}
		if want.MatchString(line) {
			return true
		}
	}
	return false
}

// provides returns the tools the job's own steps put on PATH.
func (j workflowJob) provides() map[string]bool {
	tools := map[string]bool{}
	for _, line := range j.body {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "#") {
			continue
		}
		for _, provider := range toolProviders {
			if strings.Contains(line, provider.marker) {
				for _, tool := range provider.tools {
					tools[tool] = true
				}
			}
		}
		for _, m := range goInstall.FindAllStringSubmatch(line, -1) {
			if name := commandOfModule(m[1]); name != "" {
				tools[name] = true
			}
		}
		for _, m := range pipInstall.FindAllStringSubmatch(line, -1) {
			for _, name := range distributionsOf(m[1]) {
				tools[name] = true
			}
		}
	}
	return tools
}

// commandOfModule names the binary `go install` writes for a module path: its last element, skipping a
// major-version element, which names the module and never the command.
func commandOfModule(path string) string {
	parts := strings.Split(path, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		part := parts[i]
		if part == "" {
			continue
		}
		if len(part) > 1 && part[0] == 'v' && strings.IndexFunc(part[1:], func(r rune) bool {
			return r < '0' || r > '9'
		}) < 0 {
			continue
		}
		return part
	}
	return ""
}

// distributionsOf names the distributions one `pip install` line asks for: its arguments, with flags
// dropped and any version constraint cut off, because `openapi-spec-validator==0.7.1` installs a
// command called openapi-spec-validator.
func distributionsOf(args string) []string {
	var names []string
	for _, arg := range strings.Fields(args) {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		name := strings.TrimFunc(arg, func(r rune) bool { return r == '"' || r == '\'' })
		if i := strings.IndexAny(name, "=<>!~["); i >= 0 {
			name = name[:i]
		}
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

// checkJobsCanRunTheirGroups is the per-job half: every job that invokes a group provides every tool
// that group's preflights demand.
//
// Every violation is collected before failing, rather than returning on the first. The arrangement
// this check exists to catch was symmetric -- the go job refused for govulncheck, the vuln job for
// golangci-lint -- and a red that named one of the two would send whoever reads it to install the
// wrong tool in the wrong job and come back for a second round.
func checkJobsCanRunTheirGroups(graph *makefileGraph, groups []string, jobs []workflowJob) (int, error) {
	required := map[string][]string{}
	var undeclared []string
	for _, group := range groups {
		tools, err := graph.toolsRequiredBy(group)
		if err != nil {
			return 0, err
		}
		if len(tools) == 0 {
			undeclared = append(undeclared, group)
		}
		required[group] = tools
	}
	if len(undeclared) > 0 {
		reach := "reaches"
		if len(undeclared) > 1 {
			reach = "reach"
		}
		return 0, fmt.Errorf("%s %s no preflight at all, so this check has nothing to compare for"+
			" them and cannot tell a job that can run them from one that cannot. Every group declares"+
			" the tool it uses (task EVERY-GROUP-DECLARES-THE-TOOL-IT-USES): a group that declares none"+
			" means a preflight was removed, which is why this is a refusal and no longer a note on a"+
			" green line -- a note on a green line is how the arrangement of ca9701c survived a month",
			strings.Join(undeclared, ", "), reach)
	}
	pairs := 0
	var violations []string
	for _, job := range jobs {
		provided := job.provides()
		for _, group := range groups {
			if !job.invokes(group) {
				continue
			}
			pairs++
			for _, tool := range required[group] {
				if tool == exemptTool || provided[tool] {
					continue
				}
				violations = append(violations, fmt.Sprintf("job %q in %s runs `make %s`, which needs"+
					" %s because a preflight of it probes `command -v %s`, and that job does not"+
					" provide %s", job.name, job.file, group, tool, tool, tool))
			}
		}
	}
	if len(violations) > 0 {
		return 0, fmt.Errorf("%d job/tool pair(s) where the job cannot run the group it invokes:\n  %s"+
			"\nThe group refuses in its own preflight, so that job fails on the missing tool instead of"+
			" on the thing it was asked to check, and every push stays red for a reason no local run"+
			" reproduces. A job provides a tool through actions/setup-go, actions/setup-python,"+
			" `go install <module>@<version>` or `pip install <distribution>`. Either the job installs"+
			" it, or the group does not belong in that job", len(violations), strings.Join(violations, "\n  "))
	}
	return pairs, nil
}
