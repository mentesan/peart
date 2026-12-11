// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// The fourth link of a chain that had three (task THE-SCHEDULED-GATE-DECLARES-ITS-CLOCK).
//
// guard-list-guard measures targets against the document, ci-parity-guard measures groups against
// the workflows, and subcommand-reach-guard measures checking subcommands against what the gate
// reaches. None of them asks when a group runs. That gap was measured and not supposed: with
// .github/workflows/vuln-nightly.yml deleted outright, ci-parity-guard stays green, because ci.yml
// still invokes `make check-vuln` on push. Deleting the file does not shrink the gate; it shrinks
// the clock, and nothing noticed.
//
// The question only exists for a group whose answer does not come from this tree. check-vuln reads
// an advisory database that moves on its own, so a trigger tied to push measures the wrong clock:
// five advisories published on 2026-12-08 were learned here on 12-11 through an unrelated push, and
// a week without a commit would have made the lag a week. check-go answers about the tree and a push
// is exactly its occasion.
//
// Which groups those are is a decision and not a property of the tree, and it becomes measurable the
// moment somebody declares it, which is the shape every other declarant here already has. So the
// requirement arrives from .scheduled-groups and never from a list in Go, and the direction of that
// file is the opposite of the exception files beside it: a line adds a requirement rather than
// forgiving one. That is why the two refusals have to be unmistakable for one another. A group whose
// scheduled workflow is gone is a clock that was removed, and the gate still runs it; a line naming
// a target `check` does not depend on is the declaration being stale, and no clock went anywhere.
//
// A group invoked on a schedule with no line here is not refused. Declaring is optional by design:
// the decision that one group needs a clock is not an obligation on every other, and a guard that
// demanded a line from each would turn one group's reasoning into a rule about all of them.
//
// What it cannot say, said here because a green that reads as more than it is costs more than no
// green at all: this asserts that the trigger exists, never that a run happened. GitHub disables
// scheduled workflows in a public repository after 60 days without activity, and a scheduled run is
// blind to its own silence -- Actions unavailable is indistinguishable from a green morning. Nothing
// here closes that, and closing it needs a sensor outside this tree.
//
// Read by parsing and never by sweeping text, for the reason readWorkflowDocs carries: this tree
// writes YAML keys inside comments, and the make invocation it looks for lives in a run: block
// scalar whose own shell comments scriptLines drops.
const (
	scheduledGroupsFile = ".scheduled-groups"
	// scheduleTrigger is the trigger a declared group's answer has to arrive from.
	scheduleTrigger = "schedule"
	// cronKey is what makes a schedule a clock rather than a heading: `schedule:` with no cron entry
	// under it never fires, and reporting agreement from one would be the empty green this whole file
	// argues against.
	cronKey = "cron"
)

// scheduledGroupDeclaration is one declared line: the group, why its answer needs a clock, and the
// line it sits on so a refusal can name it.
type scheduledGroupDeclaration struct {
	line   int
	target string
	reason string
}

// scheduledWorkflow is one workflow file as this check needs it: which triggers it declares, the
// first cron expression it carries if any, and which make targets its run steps invoke.
//
// The triggers are kept even for a file with no clock at all, because they are what makes a refusal
// diagnostic: a file that invokes the group and declares workflow_dispatch alone is the nightly that
// kept its job and lost its schedule, and naming that is the difference between a red somebody can
// act on and a red somebody has to investigate.
type scheduledWorkflow struct {
	file     string
	triggers []string
	cron     string
	invokes  map[string]bool
}

// cmdScheduledGroupCheck parses the scheduled-group-check subcommand's flags and runs it.
func cmdScheduledGroupCheck(args []string) int {
	fs := flag.NewFlagSet("scheduled-group-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	makefile := fs.String("makefile", makefileDefault, "the Makefile whose `check` target names the groups")
	workflows := fs.String("workflows", workflowsDir, "directory holding the CI workflow files")
	declarations := fs.String("declared", scheduledGroupsFile, "file declaring which groups need a clock")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runScheduledGroupCheck(*makefile, *workflows, *declarations, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "scheduled-group-check: %v\n", err)
		return 1
	}
	return 0
}

// satisfiedClock is one declaration whose group a scheduled workflow does invoke, kept so the census
// line can name where the answer comes from.
type satisfiedClock struct {
	declaration scheduledGroupDeclaration
	file        string
	cron        string
}

// runScheduledGroupCheck fails when a declared group has no scheduled workflow invoking it, and when
// a declaration names a target the gate does not depend on.
//
// Fail-closed in the directions where a sweep would report an agreement it never measured: a
// Makefile it cannot read, a `check` target that is not there, a workflow directory that is missing
// or holds nothing, a workflow whose jobs cannot be decoded, and a declaration line that is not two
// filled fields. Zero declarations is not one of those, deliberately: the requirement lives in a
// line somebody can delete, and deleting it is the explicit decision that the group no longer needs
// a clock, with the reason disappearing from the diff beside it. The census says so in that case,
// because a green that asserted nothing has to read as one.
func runScheduledGroupCheck(makefile, workflows, declarations string, out io.Writer) error {
	graph, err := loadMakefile(makefile)
	if err != nil {
		return err
	}
	prereqs, ok := graph.prereqs[gateTarget]
	if !ok {
		return fmt.Errorf("%s declares no %q target: this check reads the gate's own prerequisite"+
			" list to know what a group is, and without that line it has nothing to read",
			makefile, gateTarget)
	}
	declared, err := readScheduledGroups(declarations)
	if err != nil {
		return err
	}
	files, err := readScheduledWorkflows(workflows)
	if err != nil {
		return err
	}
	scheduled := 0
	for _, f := range files {
		if f.cron != "" {
			scheduled++
		}
	}

	var missing, stale []string
	var satisfied []satisfiedClock
	for _, d := range declared {
		if !containsString(prereqs, d.target) {
			stale = append(stale, scheduledGroupStale(d, declarations, prereqs))
			continue
		}
		if clock := clockFor(d.target, files); clock != nil {
			satisfied = append(satisfied, satisfiedClock{declaration: d, file: clock.file, cron: clock.cron})
			continue
		}
		missing = append(missing, scheduledGroupMissing(d, declarations, files))
	}
	if len(missing) > 0 || len(stale) > 0 {
		return scheduledGroupRefusal(missing, stale, declarations)
	}

	if len(declared) == 0 {
		_, _ = fmt.Fprintf(out, "scheduled-group-check: %s declares no group, so nothing here demands"+
			" a clock today; %d workflow file(s) read, %d of them carrying a cron schedule\n",
			declarations, len(files), scheduled)
		return nil
	}
	// The living numbers, which is where a later claim about this guard's reach is refuted.
	_, _ = fmt.Fprintf(out, "scheduled-group-check: %d group(s) declared in %s, each invoked by a"+
		" workflow that carries a cron schedule; %d workflow file(s) read, %d of them carrying one\n",
		len(satisfied), declarations, len(files), scheduled)
	for _, s := range satisfied {
		_, _ = fmt.Fprintf(out, "  %s answers from %s on cron %s: %s\n",
			s.declaration.target, s.file, s.cron, s.declaration.reason)
	}
	return nil
}

// clockFor returns the first workflow that both invokes the target and carries a cron schedule.
//
// The first and not all of them: the question is whether the answer arrives daily, which is yes or
// no, and one file is enough to name in a census line.
func clockFor(target string, files []scheduledWorkflow) *scheduledWorkflow {
	for i := range files {
		if files[i].invokes[target] && files[i].cron != "" {
			return &files[i]
		}
	}
	return nil
}

// scheduledGroupMissing is the first refusal: the group is declared, the gate still runs it, and no
// workflow that invokes it has a clock.
//
// Every file that invokes the group is listed with the triggers it declares, because that list is
// what tells the two ways of losing a clock apart without opening a file: a nightly whose schedule
// key went away still appears here under its remaining triggers, and a nightly that was deleted
// outright does not appear at all.
func scheduledGroupMissing(d scheduledGroupDeclaration, declarations string,
	files []scheduledWorkflow) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  the scheduled run is gone, not the gate: %s is declared in %s:%d and no"+
		" workflow that invokes it carries a cron schedule\n", d.target, declarations, d.line)
	var invokers []scheduledWorkflow
	for _, f := range files {
		if f.invokes[d.target] {
			invokers = append(invokers, f)
		}
	}
	if len(invokers) == 0 {
		fmt.Fprintf(&b, "    invoked by no workflow file at all\n")
	} else {
		fmt.Fprintf(&b, "    invoked by %d file(s), none of them scheduled:\n", len(invokers))
		for _, f := range invokers {
			triggers := "no trigger at all"
			if len(f.triggers) > 0 {
				triggers = strings.Join(f.triggers, ", ")
			}
			fmt.Fprintf(&b, "      %s declares %s\n", f.file, triggers)
		}
	}
	fmt.Fprintf(&b, "    declared because: %s\n", d.reason)
	b.WriteString("    `make check` still runs this group and so does every job that invokes it, so" +
		" the gate is\n    intact. What stopped is the answer that arrives without anybody pushing," +
		" which is the only\n    occasion on which this group's answer changes. Either a workflow" +
		" runs it on a schedule again,\n    or the line goes, which is the decision that it no longer" +
		" needs a clock")
	return b.String()
}

// scheduledGroupStale is the second refusal: the declaration names something the gate does not
// depend on, so it is the line that is wrong and not a clock that was removed.
func scheduledGroupStale(d scheduledGroupDeclaration, declarations string, prereqs []string) string {
	return fmt.Sprintf("  %s:%d declares %q, and the gate does not depend on it: this is the"+
		" declaration being stale or misspelled, and not a scheduled run that somebody removed."+
		" Nothing lost a clock here.\n    the gate depends on: %s",
		declarations, d.line, d.target, strings.Join(prereqs, ", "))
}

// scheduledGroupRefusal writes both refusals as one message, because a run can earn both and fixing
// one at a time would hide the other.
func scheduledGroupRefusal(missing, stale []string, declarations string) error {
	var b strings.Builder
	if len(missing) > 0 {
		fmt.Fprintf(&b, "%d declared group(s) have no scheduled workflow:\n%s\n",
			len(missing), strings.Join(missing, "\n"))
	}
	if len(stale) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%d declaration(s) in %s name nothing the gate depends on:\n%s\n",
			len(stale), declarations, strings.Join(stale, "\n"))
	}
	return errors.New(strings.TrimRight(b.String(), "\n"))
}

// readScheduledGroups reads the declarations. A missing file is zero of them, which is the state the
// risk of this whole mechanism is written around: the requirement is deletable on purpose.
//
// Two tab-separated fields, the group and the reason, and the reason is required. The form is the one
// .go-install-pin-exceptions established; the direction is not. There a line forgives a finding, so
// the list only shrinks and an orphan is a spent exception. Here a line demands a scheduled run, so
// an orphan is a declaration that stopped naming a group, which is a different fault with a
// different repair, and the refusals say which one they found.
func readScheduledGroups(file string) ([]scheduledGroupDeclaration, error) {
	raw, err := os.ReadFile(file) //nolint:gosec // path is this subcommand's own -declared flag
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	var declared []scheduledGroupDeclaration
	for i, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 2 || strings.TrimSpace(fields[0]) == "" || strings.TrimSpace(fields[1]) == "" {
			return nil, fmt.Errorf("%s:%d is not two tab-separated fields with both filled: the group"+
				" target and the reason its answer needs a clock. A declaration without a reason is a"+
				" requirement nobody can judge later", file, i+1)
		}
		declared = append(declared, scheduledGroupDeclaration{
			line:   i + 1,
			target: strings.TrimSpace(fields[0]),
			reason: strings.TrimSpace(fields[1]),
		})
	}
	return declared, nil
}

// readScheduledWorkflows reads every workflow under dir into the three facts this check compares.
func readScheduledWorkflows(dir string) ([]scheduledWorkflow, error) {
	docs, err := readWorkflowDocs(dir)
	if err != nil {
		return nil, err
	}
	if len(docs) == 0 {
		return nil, fmt.Errorf("no workflow file was read under %s, so nothing was judged: with no"+
			" workflow to read this cannot tell a tree whose groups answer daily from one whose"+
			" groups answer only when somebody pushes", dir)
	}
	var files []scheduledWorkflow
	for _, d := range docs {
		triggers, err := workflowTriggerNames(d)
		if err != nil {
			return nil, err
		}
		cron, err := workflowCron(d)
		if err != nil {
			return nil, err
		}
		invokes, err := targetsInvokedBy(d)
		if err != nil {
			return nil, err
		}
		files = append(files, scheduledWorkflow{
			file: d.file, triggers: triggers, cron: cron, invokes: invokes,
		})
	}
	return files, nil
}

// workflowTriggerNames returns the names of every trigger a workflow declares, in the order the file
// writes them, for the refusal that has to say what a file kept when it lost its schedule.
func workflowTriggerNames(d workflowDoc) ([]string, error) {
	on, err := workflowOn(d)
	if err != nil {
		return nil, err
	}
	switch on.Kind {
	case yaml.MappingNode:
		var names []string
		for i := 0; i+1 < len(on.Content); i += 2 {
			names = append(names, on.Content[i].Value)
		}
		return names, nil
	case yaml.SequenceNode:
		var names []string
		for _, item := range on.Content {
			names = append(names, item.Value)
		}
		return names, nil
	case yaml.ScalarNode:
		return []string{on.Value}, nil
	default:
		return nil, fmt.Errorf("%s declares `on:` in a form this cannot read (%v), so the triggers it"+
			" carries cannot be listed", d.file, on.Kind)
	}
}

// workflowCron returns the first cron expression a workflow's schedule trigger carries, and an empty
// string when it carries none.
//
// A `schedule:` key with nothing under it, or with entries that name no cron, is a trigger that
// never fires, and this returns empty for it rather than treating the key as a clock. The refusal
// above then lists the file among the invokers that declare the trigger, which is the honest reading:
// the file says schedule and no run follows.
func workflowCron(d workflowDoc) (string, error) {
	node, err := workflowTrigger(d, scheduleTrigger)
	if err != nil {
		return "", err
	}
	if node == nil || node.Kind != yaml.SequenceNode {
		return "", nil
	}
	for _, item := range node.Content {
		if v := workflowMapValue(item, cronKey); v != nil && strings.TrimSpace(v.Value) != "" {
			return strings.TrimSpace(v.Value), nil
		}
	}
	return "", nil
}

// targetsInvokedBy returns every make target a workflow's run steps invoke.
//
// The steps are decoded and the comments inside them dropped, which is stricter than the parity
// sweep's reading of the same files: that one counts a mention anywhere outside a comment line, and
// says so in its own words, because a false green there costs one group running locally. Here a
// mention in a step's name: would answer a question about when a group runs with a string nobody
// executes.
//
// What it cannot see is a group invoked through a local reusable workflow, whose steps live in the
// called file: the caller's schedule and the callee's make invocation are in two files, and nothing
// here joins them. No workflow in this tree runs make that way, and the day one does this refuses
// for lack of a clock it cannot see, which is a red naming the group rather than a silent green.
func targetsInvokedBy(d workflowDoc) (map[string]bool, error) {
	var parsed struct {
		Jobs map[string]struct {
			Steps []struct {
				Run string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := d.doc.Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%s has a shape whose steps cannot be read, and a workflow whose steps"+
			" this check cannot read is not one it may pass: %w", d.file, err)
	}
	invoked := map[string]bool{}
	for _, job := range parsed.Jobs {
		for _, step := range job.Steps {
			if step.Run == "" {
				continue
			}
			for _, line := range scriptLines(step.Run) {
				for _, m := range makeInvocation.FindAllStringSubmatch(line, -1) {
					invoked[m[1]] = true
				}
			}
		}
	}
	return invoked, nil
}
