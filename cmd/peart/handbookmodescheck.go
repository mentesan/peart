// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
)

// The rule, and the reason it is a command and not a number.
//
// The guard this replaces judged any isolated four-digit octal token against whichever path appeared
// anywhere in the same section, longest first. Proximity is not grammar, and it showed: ADR numbers and
// a CVE year were read as directory modes, a path cited thirty lines later judged modes written before
// it, and every legitimate file mode -- the master key's 0600, peart.db's 0660, the binaries' 0755 --
// became a finding, because configuration.md declares directory modes only.
//
// Measured over the handbook: the old rule reported 25 findings on 8 English pages, 1 of them real. A
// line-based rule (path and mode on one line, no command required) reported 8 over 18 pages, 2 real.
// The rule below reports 2 over the same 18 pages, and both are real -- one defect in each language.
//
// What it deliberately stops judging: a mode asserted in prose with no command. That was measured too,
// and judging it added three false positives and no true finding. Whoever widens this rule again should
// read that sentence first, because the noise is what made the old guard unpointable at the rest of the
// handbook.
const (
	sourcePageEN       = "handbook/installation/configuration.md"
	sourcePagePT       = "handbook/installation/configuration.pt.md"
	handbookGlob       = "handbook/*.md"
	introducerDistance = 4
)

// sourceLine matches the install commands that are the source of truth. Unchanged from the guard this
// replaces: the last field is the path, the field after -m is the mode.
var sourceLine = regexp.MustCompile(`^sudo install -d .*-m ([0-7]+) (/[^ ]+)$`)

// modeCommand matches an introducer followed immediately by a four-digit octal mode. The introducer is
// what makes this a command rather than a number: chmod, an -m flag, or the word mode.
var modeCommand = regexp.MustCompile(`(?:^|[^0-9A-Za-z_-])(chmod|-m|mode)[ \t]+([0-7]{4})(?:[^0-9A-Za-z]|$)`)

// cmdHandbookModesCheck parses the handbook-modes-check subcommand's flags and runs it.
func cmdHandbookModesCheck(args []string) int {
	fs := flag.NewFlagSet("handbook-modes-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	sourceEN := fs.String("source", sourcePageEN, "the page whose install -d lines are the source of truth")
	sourcePT := fs.String("source-pt", sourcePagePT, "the same page in Portuguese, checked for symmetry")
	pages := fs.String("pages", handbookGlob, "git ls-files pattern for the pages to judge")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runHandbookModesCheck(*sourceEN, *sourcePT, *pages); err != nil {
		fmt.Fprintf(os.Stderr, "handbook-modes-check: %v\n", err)
		return 1
	}
	return 0
}

// modeFinding is one command asserting a mode the installation does not create.
type modeFinding struct {
	page     string
	line     int
	path     string
	stated   string
	installs string
}

// runHandbookModesCheck fails when a handbook page tells an operator to set a directory to a mode
// configuration.md does not install.
//
// The source is configuration.md, and the repair is always the page, never the source: a source
// adjusted until the guard passes measures nothing.
func runHandbookModesCheck(sourceEN, sourcePT, pages string) error {
	installed, err := installedModes(sourceEN)
	if err != nil {
		return err
	}
	fromPT, err := installedModes(sourcePT)
	if err != nil {
		return err
	}
	if diff := asymmetry(installed, fromPT); diff != "" {
		return fmt.Errorf("%s and %s do not install the same thing:\n%s\nthe two pages are one source in"+
			" two languages, and a reader following either has to end up with the same installation. Fix"+
			" whichever page drifted; this guard will not choose for you", sourceEN, sourcePT, diff)
	}

	files, err := handbookPages(pages)
	if err != nil {
		return err
	}

	var findings []modeFinding
	for _, page := range files {
		if page == sourceEN || page == sourcePT {
			// The source is not judged against itself.
			continue
		}
		found, err := judgePage(page, installed)
		if err != nil {
			return err
		}
		findings = append(findings, found...)
	}

	if len(findings) > 0 {
		var b strings.Builder
		b.WriteString("a handbook page runs a command that sets a governed directory to a mode the" +
			" installation does not create:\n")
		for _, f := range findings {
			fmt.Fprintf(&b, "  %s:%d: %s is set to %s here, and %s installs it %s\n",
				f.page, f.line, f.path, f.stated, sourceEN, f.installs)
		}
		b.WriteString("\na page that restates a mode wrongly sends an operator to repair a correct" +
			" install, and the obvious repair is to widen the mode, undoing whatever hardening narrowed" +
			" it. " + sourceEN + "'s own install -d lines are the source: fix the page, never the source")
		return errors.New(b.String())
	}

	// Silent when green, like the guard this replaces. The gate's other newer checks print a count,
	// and this one does not on purpose: its own acceptance asks for empty output, and the proof that it
	// ran is guards-selftest, which plants a defect and requires the red.
	return nil
}

// installedModes reads the install commands of one source page into path -> mode.
func installedModes(page string) (map[string]string, error) {
	raw, err := os.ReadFile(page) //nolint:gosec // path is this subcommand's own flag
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("%s is missing: it is the source this guard judges every page against,"+
			" and without it there is nothing to judge. Restore it rather than removing this check", page)
	case err != nil:
		return nil, fmt.Errorf("read %s: %w", page, err)
	}

	modes := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if m := sourceLine.FindStringSubmatch(strings.TrimRight(line, " \t\r")); m != nil {
			modes[m[2]] = m[1]
		}
	}
	if len(modes) == 0 {
		return nil, fmt.Errorf("%s yielded no 'sudo install -d ... -m MODE PATH' line, so this guard has"+
			" no source to judge the handbook against and would have passed every page whatever it said."+
			" Nothing to judge is not the same as nothing wrong: either that page's permissions block"+
			" moved, in which case point the guard at where it went, or it lost its install -d form, in"+
			" which case the reader lost the commands too", page)
	}
	return modes, nil
}

// asymmetry describes every pair present in one source and not the other, or "" when they agree.
func asymmetry(en, pt map[string]string) string {
	var lines []string
	for path, mode := range en {
		if other, ok := pt[path]; !ok {
			lines = append(lines, fmt.Sprintf("  %s %s is installed only by the English page", path, mode))
		} else if other != mode {
			lines = append(lines, fmt.Sprintf("  %s is %s in English and %s in Portuguese", path, mode, other))
		}
	}
	for path, mode := range pt {
		if _, ok := en[path]; !ok {
			lines = append(lines, fmt.Sprintf("  %s %s is installed only by the Portuguese page", path, mode))
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// handbookPages lists the pages to judge, through git so a page new to the tree is covered by existing.
func handbookPages(pattern string) ([]string, error) {
	out, err := exec.Command("git", "ls-files", pattern).Output() //nolint:gosec // pattern is this subcommand's own flag
	if err != nil {
		return nil, fmt.Errorf("git ls-files %s: %w", pattern, err)
	}
	var files []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			files = append(files, line)
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("git ls-files %s matched no page: with nothing read this guard would pass"+
			" over any handbook at all, so an empty sweep is a broken check and not a clean handbook",
			pattern)
	}
	sort.Strings(files)
	return files, nil
}

// judgePage reports every mode command on one page whose path is a governed directory and whose mode
// disagrees with the installation.
//
// It reads the page flattened, through the same flattenMarkdown the methodology guard uses, because
// a command written in prose wraps where the column runs out and the mode then sits on one line with
// its path on the next. That is not hypothetical: handbook/installation/upgrading.md:150 says to
// narrow the work directory with `sudo chmod 2750 /var/lib/peart/work`, and the wrap falls between
// the mode and the path, so a line-based read found the mode, looked forward to the end of the line,
// found no path, and judged nothing. The Portuguese page has the same sentence wrapped the same way.
// Both agree with the installation, so flattening added two judgements and no finding, which is the
// best outcome available: the guard was silent about them either way, and silence from a guard that
// cannot see is not the same as silence from one that looked (task
// THE-GUARD-READS-PROSE-THE-WAY-PROSE-IS-WRITTEN).
//
// The block boundary is what keeps the flattening from inventing a pair that the page does not
// contain: flattenMarkdown writes NUL where a newline separates two blocks, and the forward window
// is cut at the first one, so a mode that ends a paragraph can never pair with a path that opens the
// next. Cutting it explicitly rather than letting the NUL ride along inside a token is the
// difference between a case that passes and a case that passes for the reason it claims: as a
// token, "/var/lib/peart/work\x00" is not the governed path either, which silently stopped the two
// single-line cases in the table from finding theirs.
//
// installedModes, the other half, still reads line by line, and the reason is that two mechanisms
// already cover it: the empty-source refusal there, and the asymmetry check between the English and
// Portuguese pages, which a wrapped install -d line in one language would trip. Only the same line
// wrapped in both pages at once would pass unseen, and the ten install commands in each are written
// on one line today.
func judgePage(page string, installed map[string]string) ([]modeFinding, error) {
	raw, err := os.ReadFile(page) //nolint:gosec // path comes from git ls-files
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", page, err)
	}
	flat := flattenMarkdown(raw)
	var findings []modeFinding
	for _, m := range modeCommand.FindAllSubmatchIndex(flat, -1) {
		stated := string(flat[m[4]:m[5]])
		path, ok := governedPathAfter(withinBlock(flat[m[5]:]), installed)
		if !ok {
			continue
		}
		if installs := installed[path]; installs != stated {
			findings = append(findings, modeFinding{
				page: page, line: lineAt(raw, m[0]), path: path, stated: stated, installs: installs,
			})
		}
	}
	return findings, nil
}

// withinBlock returns the text up to the next block boundary, which is where the forward window for
// a path has to stop: flattenMarkdown marks a boundary with NUL, a byte no path contains.
func withinBlock(rest []byte) string {
	if i := bytes.IndexByte(rest, 0); i >= 0 {
		return string(rest[:i])
	}
	return string(rest)
}

// governedPathAfter looks for a governed directory among the next few tokens after the mode.
//
// Whole-token comparison, and that is the point of the rule: /var/lib/peart/db/peart.db is not
// /var/lib/peart/db, so the mode of a file inside a governed directory is never judged against the
// directory's own. Trailing punctuation is trimmed, because a path at the end of a sentence in prose
// carries a comma or a full stop that is not part of it.
//
// Forward only, and that is a limit with a price already paid. A command whose path comes BEFORE the
// mode is out of reach -- `sudo find /var/lib/peart/renditions /var/lib/peart/reports -type d -exec
// chmod 2750 {} +`, which is in handbook/installation/upgrading.md, is not judged by this guard. The
// mode there is correct today, so nothing is wrong; what is missing is the judgement.
//
// Do not close that by also looking backwards, however obvious it seems. It was measured: the very
// next line of that same page is the file half of the pair, `-type f -exec chmod 0640`, and a backward
// scan reaches /var/lib/peart/renditions (installed 2750) and reports a file mode as a wrong directory
// mode. That is the file-against-directory confusion the forward window removes without needing a
// single exception, and an exception list is what stopped the guard this replaced from being pointable
// at the handbook at all. The price of the limit is paid in what the message claims, not in noise.
func governedPathAfter(rest string, installed map[string]string) (string, bool) {
	for i, token := range strings.Fields(rest) {
		if i >= introducerDistance {
			return "", false
		}
		token = strings.Trim(token, ".,;:)`\"'")
		if _, ok := installed[token]; ok {
			return token, true
		}
	}
	return "", false
}
