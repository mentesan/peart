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
	groups, err := gateGroups(makefile)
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

	_, _ = fmt.Fprintf(out, "ci-parity-check: %s depends on %d group(s) -- %s -- and every one of them"+
		" is invoked by one of the %d workflow file(s) under %s\n",
		gateTarget, len(groups), strings.Join(groups, ", "), files, workflows)
	return nil
}

// gateGroups returns the group targets the gate depends on, in the order the Makefile lists them.
func gateGroups(makefile string) ([]string, error) {
	raw, err := os.ReadFile(makefile) //nolint:gosec // path is this subcommand's own -makefile flag
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("%s is missing: it is where the gate's own list lives, so there is"+
			" nothing to compare the workflows against", makefile)
	case err != nil:
		return nil, fmt.Errorf("read %s: %w", makefile, err)
	}

	prereqs, ok := prerequisitesOf(string(raw), gateTarget)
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

// prerequisitesOf returns the prerequisites of one target, following backslash continuations and
// stopping at the trailing ## help text.
//
// The continuations matter even though the gate's own line is short today: a prerequisite list long
// enough to wrap is exactly what the gate line used to be, and a parser that quietly read only the
// first physical line would report a shorter list than the Makefile has, which is the failure this
// check exists to prevent rather than commit.
func prerequisitesOf(makefile, target string) ([]string, bool) {
	prefix := target + ":"
	lines := strings.Split(makefile, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		rest := strings.TrimPrefix(line, prefix)
		for strings.HasSuffix(strings.TrimRight(rest, " \t"), "\\") && i+1 < len(lines) {
			trimmed := strings.TrimRight(rest, " \t")
			rest = strings.TrimSuffix(trimmed, "\\") + " " + lines[i+1]
			i++
		}
		if j := strings.Index(rest, "##"); j >= 0 {
			rest = rest[:j]
		}
		return strings.Fields(rest), true
	}
	return nil, false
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
