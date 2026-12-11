// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// A required check that never reports blocks the merge forever, and a path filter on pull_request is
// how a check comes to never report.
//
// GitHub does not run a workflow whose pull_request trigger the changed paths filter out, and it does
// not report it either: the check stays pending, with nothing to make it report, for as long as the
// pull request is open. The whole of branch protection is "this check has to pass before merging", so
// a check that cannot report is a merge that cannot happen, on the one class of change the filter was
// written to spare.
//
// Both halves of this tree had it, in opposite forms, which is why the refusal reads the key and not
// the sense of it. ci.yml declared paths-ignore on pull_request, so a documentation-only pull request
// skipped the gate. docs.yml declared paths, an allowlist, so a code-only pull request skipped the
// handbook gate. One says which changes to ignore and the other which to run, and they break in the
// same direction once a check is required, because the question is only ever whether the workflow
// reports.
//
// The push trigger keeps its filter, and the asymmetry is the point rather than an oversight. On
// push there is nothing waiting on an answer: a skipped run spares seven runners on a licence commit
// and nobody is blocked by the silence. On a pull request somebody is, as soon as the check is
// required. So push is filtered for cost and pull_request is not filtered at all, and the comment
// above each trigger says which of the two it is.
//
// Scope is every file under the workflows directory and never a list of them, because the file that
// will carry the next filter is the next file, not one of the six that exist. A filter somebody
// genuinely needs on pull_request is a divergence to report with the concrete case, not an exception
// declared here in advance: there is no exception file, deliberately.
//
// pull_request_target is not judged. It is absent from this tree, and the question it raises is a
// larger one than path filters, because it runs with the base repository's secrets; adding it to a
// workflow is a decision that comes with its own reading, and this guard would be the wrong place to
// decide it quietly.
//
// Read by parsing and never by sweeping text, for the reason readWorkflowDocs already carries: this
// tree writes YAML keys inside comments and inside run: block scalars, and a text sweep would judge
// those.

// pullRequestWorkflowDir is the directory swept, every file in it and no list of names.
const pullRequestWorkflowDir = ".github/workflows"

// pullRequestTrigger is the trigger whose path filters this refuses.
const pullRequestTrigger = "pull_request"

// pullRequestFilterKeys are the two keys that decide whether a trigger fires on a given change.
// Both are refused, and the refusal names which one it found: an allowlist and a denylist are
// opposite instructions with the same consequence for a check that has to report.
var pullRequestFilterKeys = []string{"paths", "paths-ignore"}

// cmdPullRequestReachCheck parses the pull-request-reach-check subcommand's flags and runs it.
func cmdPullRequestReachCheck(args []string) int {
	fs := flag.NewFlagSet("pull-request-reach-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dir := fs.String("dir", pullRequestWorkflowDir, "the directory of workflow files to read")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runPullRequestReachCheck(os.Stdout, *dir); err != nil {
		fmt.Fprintf(os.Stderr, "pull-request-reach-check: %v\n", err)
		return 1
	}
	return 0
}

// pullRequestFinding is one path filter on one workflow's pull_request trigger.
type pullRequestFinding struct {
	file string
	line int
	key  string
}

// runPullRequestReachCheck fails when any workflow filters its pull_request trigger by path.
func runPullRequestReachCheck(out io.Writer, dir string) error {
	docs, err := readWorkflowDocs(dir)
	if err != nil {
		return err
	}
	if len(docs) == 0 {
		return fmt.Errorf("no workflow file was read under %s, so nothing was judged: a sweep over an"+
			" empty directory that printed agreement would give the state of every required check to a"+
			" measurement that never happened", dir)
	}

	var findings []pullRequestFinding
	declaring := 0
	for _, d := range docs {
		trigger, err := workflowTrigger(d, pullRequestTrigger)
		if err != nil {
			return err
		}
		if trigger == nil {
			continue
		}
		declaring++
		for _, key := range pullRequestFilterKeys {
			if node := workflowMapValue(trigger, key); node != nil {
				findings = append(findings, pullRequestFinding{file: d.file, line: node.Line, key: key})
			}
		}
	}
	if declaring == 0 {
		return fmt.Errorf("no workflow under %s declares a %s trigger, so no pull request reaches any"+
			" gate at all: that is this guard's own subject in its strongest form, and it is also a"+
			" sweep that measured nothing", dir, pullRequestTrigger)
	}
	if len(findings) > 0 {
		return pullRequestFiltered(findings)
	}
	// The living numbers: how many files were read and how many answer a pull request. A later claim
	// about this guard's reach is refuted against this line and never against prose.
	_, _ = fmt.Fprintf(out, "pull-request-reach-check: %d workflow file(s) read, %d declaring %s,"+
		" none filtering it by path\n", len(docs), declaring, pullRequestTrigger)
	return nil
}

// pullRequestFiltered is the refusal for a pull_request trigger filtered by path.
func pullRequestFiltered(findings []pullRequestFinding) error {
	var b strings.Builder
	fmt.Fprintf(&b, "a workflow filters its %s trigger by path:\n", pullRequestTrigger)
	for _, f := range findings {
		fmt.Fprintf(&b, "  %s:%d: %s declares %s\n", f.file, f.line, pullRequestTrigger, f.key)
	}
	b.WriteString("\nGitHub neither runs nor reports a workflow the filter excludes, so once any of" +
		" its checks is required under branch protection the check stays pending for as long as the" +
		" pull request is open, and the merge waits on an answer that cannot arrive. Both forms do" +
		" this: `paths` is an allowlist and `paths-ignore` a denylist, and what matters is only" +
		" whether the workflow reports.\n")
	b.WriteString("\nthe push trigger is the place for a filter, and it keeps the one it has: there" +
		" nobody is waiting on an answer, so skipping a run on a licence commit costs nothing. If a" +
		" filter is genuinely needed here, that is a divergence to report with the concrete case, not" +
		" an exception to declare: this guard has no exception file on purpose")
	return errors.New(b.String())
}
