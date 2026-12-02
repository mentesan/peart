// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// What this guard reads, and the one thing a green line from it does not say.
//
// The procedure for verifying a release is written in twelve places: six handbook pages for the
// signed blob and four for the container image, plus one comment in release.yml for each. It is the
// instruction a reader outside this repository copies into a script, and the failure mode is
// invisible from here: somebody repairs one copy, the others stay behind, and the reader has no way
// to tell which one is current. The population was measured by the task THE-SIGNATURE-SHIPS-AS-A-
// BUNDLE and each group had exactly one form, so this guard is born green and what it asserts is
// that it stays that way (task THE-DOCUMENTED-PROCEDURE-AGREES-WITH-ITSELF).
//
// It measures EQUALITY and never correctness. Twelve identical copies of a wrong command pass here,
// and the refusal says so out loud, because a reader who takes green for "the documented command is
// right" has been told something this guard never looked at. What it buys is that a repair reaches
// every copy or none.
//
// Three things about the reading, each of which cost a measurement.
//
// A command is joined across its backslash continuations before being compared, because the same
// command is folded differently in a markdown block and in a YAML comment: four lines on a page and
// three in release.yml. The first extractor written for this population used a fixed window of five
// lines and reported the workflow comment as divergent when it was not; the divergence was the
// instrument. The self-test plants both shapes for that reason.
//
// The comment marker is stripped before comparison, one leading '#' and the space after it, so that
// a command inside a YAML comment reads as the command and not as a comment about one.
//
// "cosign verify" is a prefix of "cosign verify-blob", so the groups are tried longest head first
// and a site belongs to exactly one of them. A head matches only when what follows it is a space,
// a backslash or the end of the line, which is what keeps the image group from swallowing the blob
// one.
//
// The domain is the page tree and the workflows, by directory, and one copy of the blob command sits
// outside it on purpose. ADR 0026 quotes the same command in its Decisao section, which makes eight
// copies in the tree and seven in reach of this guard. An ADR is a dated record of a decision as it
// was taken and this project does not edit old ones, so pulling docs/adr into the domain would mean
// rewriting history to quiet a guard. The count this prints names the directories it read, for that
// reason: the green is about the copies a repair has to reach, not about every string in the tree.
//
// That eighth copy also says where the measured population came from. The census that sized this
// population ran during the task that wrote the ADR, before the file existed, so the seven it
// reported was right when it was taken and short by one an hour later. A population is a measurement
// with a date on it.
//
// A deliberate variant, such as a page that one day teaches --trusted-root to a reader who cannot
// reach the Sigstore TUF mirror, is declared in a versioned file with its reason beside it, the way
// the emdash guard freezes inherited debt by signature. It is never an exception inside this code,
// because an exception decided case by case in the code is how a guard stops protecting anything.
// The declaration only shrinks: a line that matches no site in the tree is refused, which is the
// symmetry .line-length-allow lacks and whose absence there cost ninety signatures that match no
// line.

const (
	// documentedProcedureHandbook is the page tree, by directory and never by a list of files,
	// because the page that drifts is the next one somebody writes.
	documentedProcedureHandbook = "handbook"
	// documentedProcedureWorkflows holds the workflow comments that carry the same commands.
	documentedProcedureWorkflows = ".github/workflows"
	// documentedProcedureVariants is where a deliberate divergence is declared, with its reason.
	documentedProcedureVariants = ".documented-procedure-variants"
)

// procedureGroup is one documented command whose copies have to agree with each other.
type procedureGroup struct {
	name string
	head string
}

// documentedProcedureGroups are the two commands this guard reads, longest head first.
var documentedProcedureGroups = []procedureGroup{
	{name: "verify-blob", head: "cosign verify-blob"},
	{name: "verify", head: "cosign verify"},
}

// procedureSite is one copy of a documented command, with where it was found so a refusal names it.
type procedureSite struct {
	file    string
	line    int
	command string
}

// procedureVariant is one declared divergence: the site allowed to differ and why.
type procedureVariant struct {
	file    string
	command string
	reason  string
	line    int
}

// cmdDocumentedProcedureCheck parses the documented-procedure-check subcommand's flags and runs it.
func cmdDocumentedProcedureCheck(args []string) int {
	fs := flag.NewFlagSet("documented-procedure-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	handbook := fs.String("handbook", documentedProcedureHandbook, "directory of handbook pages to read")
	workflows := fs.String("workflows", documentedProcedureWorkflows, "directory of workflow files to read")
	variants := fs.String("variants", documentedProcedureVariants, "file declaring deliberate variants")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runDocumentedProcedureCheck(*handbook, *workflows, *variants, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "documented-procedure-check: %v\n", err)
		return 1
	}
	return 0
}

// runDocumentedProcedureCheck fails when one group's copies do not all say the same thing, when a
// declared variant matches no site, and when it read no file or no site at all.
func runDocumentedProcedureCheck(handbook, workflows, variants string, out io.Writer) error {
	files, err := documentedProcedureFiles(handbook, workflows)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("read no page under %s and no workflow under %s, so nothing was compared: a"+
			" sweep over no input cannot report that the documented procedure agrees with itself."+
			" Point -handbook and -workflows at the directories that hold them", handbook, workflows)
	}

	declared, err := readProcedureVariants(variants)
	if err != nil {
		return err
	}

	sites := map[string][]procedureSite{}
	for _, file := range files {
		found, err := procedureSitesIn(file)
		if err != nil {
			return err
		}
		for group, carried := range found {
			sites[group] = append(sites[group], carried...)
		}
	}

	var refusals []string
	counted := map[string]int{}
	used := map[int]bool{}
	for _, group := range documentedProcedureGroups {
		forms := map[string][]procedureSite{}
		for _, site := range sites[group.name] {
			if i, ok := matchVariant(declared, site); ok {
				used[i] = true
				continue
			}
			forms[site.command] = append(forms[site.command], site)
		}
		counted[group.name] = len(sites[group.name])
		if len(sites[group.name]) == 0 {
			refusals = append(refusals, fmt.Sprintf("no site documents %q anywhere under %s or %s, so"+
				" there is nothing whose agreement could be reported", group.head, handbook, workflows))
			continue
		}
		if len(forms) > 1 {
			refusals = append(refusals, describeProcedureDisagreement(group, forms))
		}
	}
	for i, variant := range declared {
		if !used[i] {
			refusals = append(refusals, fmt.Sprintf("%s:%d declares a variant for %s that no site"+
				" carries any more, so the declaration outlived what it forgave: %s", variants,
				variant.line, variant.file, variant.command))
		}
	}

	_, _ = fmt.Fprintf(out, "documented-procedure-check: %d file(s) under %s and %s", len(files),
		handbook, workflows)
	for _, group := range documentedProcedureGroups {
		_, _ = fmt.Fprintf(out, ", %s: %d site(s)", group.name, counted[group.name])
	}
	if len(declared) > 0 {
		_, _ = fmt.Fprintf(out, ", %d declared variant(s)", len(declared))
	}
	_, _ = fmt.Fprintln(out, ".")

	if len(refusals) == 0 {
		return nil
	}
	var b strings.Builder
	for i, refusal := range refusals {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(refusal + "\n")
	}
	b.WriteString("\n  What this compares is whether the copies say the SAME thing, never whether" +
		" what they say is correct:\n")
	b.WriteString("  identical copies of a wrong command pass here. Repair every copy or declare the" +
		" difference in\n")
	b.WriteString("  " + variants + ", one line of path, command and reason.\n")
	return errors.New(b.String())
}

// describeProcedureDisagreement names every form of one group and every site that carries it, sorted
// so the message does not depend on map order.
func describeProcedureDisagreement(group procedureGroup, forms map[string][]procedureSite) string {
	commands := make([]string, 0, len(forms))
	for command := range forms {
		commands = append(commands, command)
	}
	sort.Strings(commands)
	var b strings.Builder
	fmt.Fprintf(&b, "the %d sites that document %q do not agree: %d different forms\n", countSites(forms),
		group.head, len(forms))
	for _, command := range commands {
		carried := forms[command]
		sort.Slice(carried, func(i, j int) bool {
			if carried[i].file != carried[j].file {
				return carried[i].file < carried[j].file
			}
			return carried[i].line < carried[j].line
		})
		where := make([]string, 0, len(carried))
		for _, site := range carried {
			where = append(where, fmt.Sprintf("%s:%d", site.file, site.line))
		}
		fmt.Fprintf(&b, "    %s\n      %s\n", strings.Join(where, ", "), command)
	}
	return strings.TrimRight(b.String(), "\n")
}

// countSites totals the sites across every form of one group.
func countSites(forms map[string][]procedureSite) int {
	n := 0
	for _, sites := range forms {
		n += len(sites)
	}
	return n
}

// documentedProcedureFiles lists the markdown pages under handbook and the workflow files under
// workflows. A directory that does not exist contributes no file rather than an error of its own,
// because the refusal that belongs to having read nothing is the caller's and it names both paths.
func documentedProcedureFiles(handbook, workflows string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(handbook, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(path, ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", handbook, err)
	}
	entries, err := os.ReadDir(workflows)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", workflows, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || (!strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml")) {
			continue
		}
		files = append(files, filepath.Join(workflows, name))
	}
	sort.Strings(files)
	return files, nil
}

// procedureSitesIn returns every documented command in one file, keyed by group name.
func procedureSitesIn(file string) (map[string][]procedureSite, error) {
	raw, err := os.ReadFile(file) //nolint:gosec // the path comes from walking the directories given
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	lines := strings.Split(string(raw), "\n")
	found := map[string][]procedureSite{}
	for i := 0; i < len(lines); i++ {
		group, ok := procedureGroupOf(stripCommentMarker(lines[i]))
		if !ok {
			continue
		}
		command, last := joinProcedureCommand(lines, i)
		found[group.name] = append(found[group.name], procedureSite{file: file, line: i + 1, command: command})
		i = last
	}
	return found, nil
}

// joinProcedureCommand joins a command across its backslash continuations and returns it with the
// index of its last line. Whitespace collapses to single spaces, so the same command folded over
// three lines in a comment and four in a page compares equal.
func joinProcedureCommand(lines []string, start int) (string, int) {
	var parts []string
	i := start
	for ; i < len(lines); i++ {
		bare := stripCommentMarker(lines[i])
		parts = append(parts, strings.TrimSuffix(strings.TrimRight(bare, " \t"), "\\"))
		if !strings.HasSuffix(strings.TrimRight(bare, " \t"), "\\") {
			break
		}
	}
	if i >= len(lines) {
		i = len(lines) - 1
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " "), i
}

// stripCommentMarker removes a line's indentation and one leading comment marker, so that a command
// written inside a YAML comment reads as the command itself.
func stripCommentMarker(line string) string {
	bare := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(bare, "#") {
		bare = strings.TrimLeft(strings.TrimPrefix(bare, "#"), " \t")
	}
	return bare
}

// procedureGroupOf reports which group a line opens, if any. A head matches only when what follows
// it is a space, a backslash or the end of the line, which is what keeps "cosign verify" from
// claiming a "cosign verify-blob" site.
func procedureGroupOf(bare string) (procedureGroup, bool) {
	for _, group := range documentedProcedureGroups {
		if !strings.HasPrefix(bare, group.head) {
			continue
		}
		rest := bare[len(group.head):]
		if rest == "" || strings.HasPrefix(rest, " ") || strings.HasPrefix(rest, "\t") ||
			strings.HasPrefix(rest, "\\") {
			return group, true
		}
	}
	return procedureGroup{}, false
}

// readProcedureVariants reads the declared variants. A missing file is zero variants, which only
// makes the guard stricter; a line without all three fields, or with an empty reason, is refused,
// because a declaration whose reason nobody wrote is an exception with extra steps.
func readProcedureVariants(path string) ([]procedureVariant, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the path is this repository's own declaration file
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var variants []procedureVariant
	for i, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) != 3 {
			return nil, fmt.Errorf("%s:%d is not three tab-separated fields of path, command and"+
				" reason: %q", path, i+1, line)
		}
		variant := procedureVariant{
			file:    strings.TrimSpace(fields[0]),
			command: strings.Join(strings.Fields(fields[1]), " "),
			reason:  strings.TrimSpace(fields[2]),
			line:    i + 1,
		}
		if variant.file == "" || variant.command == "" || variant.reason == "" {
			return nil, fmt.Errorf("%s:%d declares a variant with an empty field, and the reason is the"+
				" field that makes a declaration reviewable: %q", path, i+1, line)
		}
		variants = append(variants, variant)
	}
	return variants, nil
}

// matchVariant reports whether a site is declared, and which declaration covers it.
func matchVariant(declared []procedureVariant, site procedureSite) (int, bool) {
	for i, variant := range declared {
		if variant.file == site.file && variant.command == site.command {
			return i, true
		}
	}
	return 0, false
}
