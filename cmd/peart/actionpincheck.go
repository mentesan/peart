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

	"gopkg.in/yaml.v3"
)

// Every third-party action a workflow runs is named by commit, with the tag it carried at pinning
// time written beside it (task THE-RELEASE-PATH-PINS-EVERY-ACTION).
//
// A tag of an action is a pointer the action's own owner repoints whenever they like, and this tree's
// release path is the one place that writes outside it: release.yml holds contents: write to create
// the release, packages: write to push the image and id-token: write to sign without a key. Referenced
// by tag, what runs with those three permissions can change without a commit here.
//
// The domain is the directory and never a list of files, and the reason is which workflow forgets the
// pin: not the four that exist, the one added next. With eight distinct actions, sweeping everything
// costs the same as sweeping a list and the rule states itself in a sentence.
//
// Three decisions, each with its own reason.
//
//  1. Parse YAML, never grep. Two of this tree's workflows mention `uses:` inside a YAML comment that
//     explains why a reusable-workflow job cannot declare its own ceiling (ci.yml, deploy-artifacts.yml),
//     and a sweep by text has to carve those out by hand. A parse never sees them, because a comment is
//     not a mapping key. The same holds for a `uses:` written inside a `run:` block scalar, which a
//     parse reads as part of a string.
//  2. Read the tag from the YAML line comment, which is the one thing a parse of the plain document
//     would throw away. yaml.v3 keeps it on the value node (LineComment), so `uses: owner/repo@<sha>
//     # v1.2.3` is readable as a pin and its human name together, and the pin is never a bare forty
//     characters nobody can place.
//  3. Refuse when no file was read. A guard that sweeps an empty directory and prints green gives a
//     status to a measurement that never happened, which is worse than no guard: the release path
//     would read as pinned because nothing was looked at.
//
// What it deliberately does not do is judge the value of a SHA. It checks form, and that is what lets
// a dependabot pull request that moves every pin and every tag comment pass without anyone editing a
// list of SHAs kept somewhere else. A list like that turns the update into manual work, and manual
// work is how a pin goes stale.
const (
	// actionPinLocalPrefix marks a reusable workflow in this repository. It is already fixed by the
	// commit the caller runs at, so it needs no pin of its own and is counted as exempt rather than
	// skipped silently.
	actionPinLocalPrefix = "./"
	// actionPinSHALength is the length of a git object name in hexadecimal. Spelled out because the
	// assertion is the length and not merely "something after the @": a ref of `v7abc` is hexadecimal
	// too, and a guard that only looked for hex digits would accept it.
	actionPinSHALength = 40
)

// actionPinThirdParty matches owner/repo@ref and owner/repo/path@ref, the two forms an action
// reference outside this repository takes. The ref is whatever follows the last @.
var actionPinThirdParty = regexp.MustCompile(`^([^@/]+/[^@]+)@(.+)$`)

// actionPinCommit matches a full, lowercase git object name and nothing shorter. Built from the
// constant rather than spelling the length twice, so the reason written there is the reason this
// regexp enforces.
var actionPinCommit = regexp.MustCompile(fmt.Sprintf(`^[0-9a-f]{%d}$`, actionPinSHALength))

// actionPinTag matches the tag a line comment carries beside a pin. Anchored on a leading v because
// that is what every action in this tree releases under, and a comment that says something else is
// not the human name of the pin.
var actionPinTag = regexp.MustCompile(`^#?\s*(v[0-9][^\s]*)`)

// actionUse is one `uses:` value, with where it was written so a refusal can name it.
type actionUse struct {
	file    string
	line    int
	value   string
	comment string
}

// cmdActionPinCheck parses the action-pin-check subcommand's flags and runs it.
func cmdActionPinCheck(args []string) int {
	fs := flag.NewFlagSet("action-pin-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	workflows := fs.String("workflows", workflowsDir, "directory holding the CI workflow files")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runActionPinCheck(*workflows, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "action-pin-check: %v\n", err)
		return 1
	}
	return 0
}

// runActionPinCheck fails when a third-party action is referenced by anything other than a full
// commit with its tag beside it, and when no workflow file was read at all.
//
// The per-action table prints in both colours, for the same reason job-ceiling-check prints its own:
// the thing a reader wants from a green run is which commit each action is pinned to, and a green
// with no commits in it is a claim rather than a report.
func runActionPinCheck(workflows string, out io.Writer) error {
	uses, files, err := readWorkflowUses(workflows)
	if err != nil {
		return err
	}
	if files == 0 {
		return fmt.Errorf("read no workflow file under %s, so nothing was checked: a sweep over no "+
			"input cannot report that every action is pinned. Point -workflows at the directory that "+
			"holds them", workflows)
	}

	var unpinned, untagged []string
	local := 0
	byAction := map[string]map[string]string{}
	for _, u := range uses {
		if strings.HasPrefix(u.value, actionPinLocalPrefix) {
			local++
			continue
		}
		match := actionPinThirdParty.FindStringSubmatch(u.value)
		if match == nil || !actionPinCommit.MatchString(match[2]) {
			unpinned = append(unpinned, fmt.Sprintf("%s:%d: uses: %s", u.file, u.line, u.value))
			continue
		}
		action, commit := match[1], match[2]
		tag := actionPinTag.FindStringSubmatch(strings.TrimSpace(u.comment))
		if tag == nil {
			untagged = append(untagged, fmt.Sprintf("%s:%d: uses: %s", u.file, u.line, u.value))
			continue
		}
		if byAction[action] == nil {
			byAction[action] = map[string]string{}
		}
		byAction[action][commit+" "+tag[1]] = tag[1]
	}

	actions := make([]string, 0, len(byAction))
	for action := range byAction {
		actions = append(actions, action)
	}
	sort.Strings(actions)
	_, _ = fmt.Fprintf(out, "action-pin-check: %d reference(s) in %d workflow file(s) under %s, "+
		"%d of them local to this repository and exempt.\n", len(uses), files, workflows, local)
	for _, action := range actions {
		pins := make([]string, 0, len(byAction[action]))
		for pin := range byAction[action] {
			pins = append(pins, pin)
		}
		sort.Strings(pins)
		_, _ = fmt.Fprintf(out, "  %-32s %s\n", action, strings.Join(pins, ", "))
	}

	if len(unpinned) == 0 && len(untagged) == 0 {
		return nil
	}
	var b strings.Builder
	if len(unpinned) > 0 {
		b.WriteString("a third-party action is referenced by something other than a full commit:\n")
		for _, site := range unpinned {
			b.WriteString("  " + site + "\n")
		}
		b.WriteString("  a tag is a pointer its own owner repoints; release.yml runs with contents, " +
			"packages and id-token write.\n")
	}
	if len(untagged) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("a pin carries no tag comment, so nobody can tell which version it is:\n")
		for _, site := range untagged {
			b.WriteString("  " + site + "\n")
		}
		b.WriteString("  write the tag that commit carried at pinning time, as `# v1.2.3` on the " +
			"same line.\n")
	}
	return errors.New(strings.TrimRight(b.String(), "\n"))
}

// readWorkflowUses collects every `uses:` value under dir, with the line comment written beside it,
// and says how many files it read. A missing directory is zero files and not an error of its own, so
// that the refusal the caller writes is the one about having measured nothing.
func readWorkflowUses(dir string) ([]actionUse, int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 0, nil
		}
		return nil, 0, fmt.Errorf("read %s: %w", dir, err)
	}
	var uses []actionUse
	files := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || (!strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml")) {
			continue
		}
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path) //nolint:gosec // path comes from walking the directory given
		if err != nil {
			return nil, 0, fmt.Errorf("read %s: %w", path, err)
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return nil, 0, fmt.Errorf("parse %s: %w", path, err)
		}
		files++
		uses = append(uses, collectUses(path, &doc)...)
	}
	return uses, files, nil
}

// collectUses walks every node of one parsed workflow and returns the value of each mapping key
// named uses. Walking the whole tree rather than jobs[].steps[] is what makes the sweep total: a
// `uses:` in a place this function does not know about is still found, and a `uses:` inside a comment
// or inside a run: script is not, because neither is a mapping key.
func collectUses(file string, node *yaml.Node) []actionUse {
	var out []actionUse
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			if key.Value == "uses" && value.Kind == yaml.ScalarNode {
				out = append(out, actionUse{
					file: file, line: value.Line, value: value.Value, comment: value.LineComment,
				})
			}
		}
	}
	for _, child := range node.Content {
		out = append(out, collectUses(file, child)...)
	}
	return out
}
