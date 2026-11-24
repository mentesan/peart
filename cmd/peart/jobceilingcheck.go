// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Two properties about one number, checked together because neither means anything alone (task
// THE-GATE-READS-THE-CEILINGS). Both lived in comment prose across three tasks, and prose fails
// nobody: a job born without a ceiling was nobody's red, and a sum of deadlines above the ceiling was
// red only in the run, as a cancelled job naming no test.
//
// P1, every job declares timeout-minutes. Without one a job gets GitHub's default of 360 minutes, so
// a hang is reported six hours later by a cancellation that names nothing.
//
// P2, the deadlines one pass through a job's steps can burn fit inside that ceiling. This is the
// property that decides whether a hang is diagnosable at all: the first deadline to fire is the one
// that writes a report, and `go test` panicking on its own -timeout names the test in flight and every
// goroutine's stack, while the job being cancelled at the ceiling names a job. browser-portal had two
// invocations at 30m inside a 40-minute ceiling, which is 60 minutes of deadline in a 40-minute
// window, and one hang there produced the nameless kind.
//
// Deliberately weaker than the inequality the job comments carry, and the missing term is why: those
// add the rest of the job, measured from a run's own step timings, and that number is in no file here.
// Dropping it leaves `sum of deadlines <= ceiling`, which still fails the arrangement this family of
// tasks just repaired, and a guard that reads only what it can read beats a guard parameterised by a
// measurement nobody can reproduce from the tree.
//
// Three traps, each measured rather than reasoned, and each the reason for a line of code below.
//
//  1. Parse YAML, never grep. `grep -c timeout-minutes` counts a mention in a comment: ci.yml's go job
//     body writes `timeout-minutes: 25` inside the comment that explains why the ceiling moved, eleven
//     lines above the `timeout-minutes: 40` that is real.
//  2. Drop comment lines before reading a `run:` script. The YAML parse removes a YAML comment, which
//     is what ci.yml:465's `-timeout 30m` is, but a `run: |` block scalar carries its own shell
//     comments INTO the string, which is what ci.yml:418's `-timeout 60m` is. Summing everything that
//     matches turns a job with one invocation into two.
//  3. One pass, never the worst case. browser-portal repeats its test step up to three times, and the
//     property its own comment fixes is the one-pass sum: attempt 1 has to be able to panic and report
//     before anything cancels it. A worst-case guard would demand 84 minutes of ceiling for a job
//     whose measured wall is six.
//
// Which direction to repair a red P2, because a guard that sums deadlines invites the wrong move:
// shorten the deadline, do not raise the ceiling. In a browser suite the per-binary -timeout is never
// the instrument that names the test -- each browser test runs in its own context, capped by
// internal/webtest's BrowserTestTimeout or internal/httpapi's browserTestTimeout -- so shortening it
// costs no diagnosis. The ceiling moves by decision, with measurement behind it, and never to make
// this arithmetic close.
const (
	// goTestDefaultDeadline is what an invocation without -timeout gets. A fact of the toolchain and not
	// a choice here, which is why it is counted rather than treated as unbounded: the Makefile's own
	// `test` comment records the same number as what its -timeout replaced.
	goTestDefaultDeadline = 600 * time.Second
	// localUsesPrefix marks a reusable workflow that lives in this repository. Its jobs are walked by
	// this same sweep, so the caller is covered by the called file rather than exempted.
	localUsesPrefix = "./"
)

// goTestInvocation matches the start of a `go test` invocation, in a workflow's shell or in a Makefile
// recipe, where the command is spelled through the GO variable.
var goTestInvocation = regexp.MustCompile(`(?:\bgo|\$\(GO\)|\$\{GO\})\s+test\b`)

// goTestDeadline matches the -timeout flag of such an invocation, in both spellings Go accepts.
var goTestDeadline = regexp.MustCompile(`-timeout[=\s]\s*(\S+)`)

// makeInvocation matches `make <target>` the way the parity check's own sweep matches it, so the two
// halves of this file's question read the same workflows the same way.
var makeInvocation = regexp.MustCompile(`\bmake\s+([a-zA-Z0-9][a-zA-Z0-9_-]*)`)

// ceilingJob is one job as this check needs it: where it is, what it declares, and the scripts whose
// deadlines count against what it declares.
type ceilingJob struct {
	file     string
	name     string
	uses     string
	ceiling  *int
	scripts  []string
	deadline time.Duration
}

// ceilingWorkflow holds the jobs mapping as a node, because the order jobs are printed in is the order
// the file writes them and a Go map has no order to offer.
type ceilingWorkflow struct {
	Jobs yaml.Node `yaml:"jobs"`
}

// ceilingJobNode is the part of one job's mapping this check reads.
type ceilingJobNode struct {
	Uses    string `yaml:"uses"`
	Timeout *int   `yaml:"timeout-minutes"`
	Steps   []struct {
		Run string `yaml:"run"`
	} `yaml:"steps"`
}

// cmdJobCeilingCheck parses the job-ceiling-check subcommand's flags and runs it.
func cmdJobCeilingCheck(args []string) int {
	fs := flag.NewFlagSet("job-ceiling-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	makefile := fs.String("makefile", makefileDefault, "path to the Makefile whose recipes carry deadlines")
	workflows := fs.String("workflows", workflowsDir, "directory holding the CI workflow files")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runJobCeilingCheck(*makefile, *workflows, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "job-ceiling-check: %v\n", err)
		return 1
	}
	return 0
}

// runJobCeilingCheck fails when a job declares no ceiling or when one pass through its steps can burn
// more deadline than the ceiling allows.
//
// The per-job table prints in both colours, deliberately and as contract. P2 is a loose property, and
// a green with no numbers in it would read as comfort: the go job passes today with a margin of
// exactly zero, 20m from test-short and two uncapped invocations at 10m each against a 40m ceiling.
func runJobCeilingCheck(makefile, workflows string, out io.Writer) error {
	graph, err := loadMakefile(makefile)
	if err != nil {
		return err
	}
	jobs, files, err := ceilingJobs(workflows)
	if err != nil {
		return err
	}
	read := map[string]bool{}
	for _, name := range files {
		read[name] = true
	}

	var missing, remote, unread []string
	for i := range jobs {
		job := &jobs[i]
		if job.uses != "" {
			if job.ceiling != nil {
				return fmt.Errorf("job %q in %s both calls %s and declares timeout-minutes: that is not"+
					" a combination GitHub accepts, and a workflow it refuses to parse is a CI that runs"+
					" nothing. The ceiling for a called workflow lives in the called workflow's own job",
					job.name, job.file, job.uses)
			}
			switch {
			case !strings.HasPrefix(job.uses, localUsesPrefix):
				remote = append(remote, fmt.Sprintf("job %q in %s calls %s", job.name, job.file, job.uses))
			case !read[path.Base(job.uses)]:
				unread = append(unread, fmt.Sprintf("job %q in %s calls %s", job.name, job.file, job.uses))
			}
			continue
		}
		// Measured before the verdict, and for every job rather than only the ones that declare a
		// ceiling: a job missing its ceiling is printed with the sum it would have to accommodate,
		// which is the number whoever adds the key needs.
		if job.deadline, err = job.deadlines(graph); err != nil {
			return err
		}
		if job.ceiling == nil {
			missing = append(missing, fmt.Sprintf("job %q in %s, whose steps can burn %s",
				job.name, job.file, formatDeadline(job.deadline)))
		}
	}

	printCeilings(out, jobs, len(files), workflows)

	if len(unread) > 0 {
		return fmt.Errorf("%d job(s) call a workflow in this repository that this sweep did not read:\n"+
			"  %s\nA local call is exempt from declaring a ceiling because the called file's own job"+
			" declares one and this sweep reads it. That is the premise, so it is verified rather than"+
			" assumed: a path that names no file read here leaves the caller with no ceiling anywhere,"+
			" which is the hole the exemption would otherwise open", len(unread),
			strings.Join(unread, "\n  "))
	}
	if len(remote) > 0 {
		return fmt.Errorf("%d job(s) call a reusable workflow this repository does not contain:\n  %s"+
			"\ntimeout-minutes is not a key a calling job may declare, so the only ceiling such a job can"+
			" have is the one in the called workflow's own job -- and this check cannot read a file it"+
			" does not have. A ceiling it cannot measure is not a ceiling it may assume",
			len(remote), strings.Join(remote, "\n  "))
	}
	if len(missing) > 0 {
		return fmt.Errorf("%d job(s) declare no timeout-minutes:\n  %s\nA job without one runs under"+
			" GitHub's default of 360 minutes, so a hang is reported six hours later by a cancellation"+
			" that names no test and no step. Every job declares its own ceiling, and the exception is"+
			" the one the key imposes: a job whose body is a `uses:` call may not declare it, and the"+
			" ceiling lives in the called workflow's job instead", len(missing), strings.Join(missing, "\n  "))
	}

	var over []string
	for _, job := range jobs {
		if job.ceiling == nil {
			continue
		}
		ceiling := time.Duration(*job.ceiling) * time.Minute
		if job.deadline > ceiling {
			over = append(over, fmt.Sprintf("job %q in %s: %s of deadline against a %s ceiling, over by"+
				" %s", job.name, job.file, formatDeadline(job.deadline), formatDeadline(ceiling),
				formatDeadline(job.deadline-ceiling)))
		}
	}
	if len(over) > 0 {
		return fmt.Errorf("%d job(s) whose one pass can burn more deadline than the ceiling allows:\n"+
			"  %s\nThe first deadline to fire is the one that writes a report, and above the ceiling it"+
			" is never the job's own: the step is cancelled, so the panic that names the test in flight"+
			" and the summary that lists it never happen. Shorten the deadline, which in a browser suite"+
			" costs no diagnosis because each test is capped by its own context; move the ceiling by"+
			" decision and measurement, never to make this arithmetic close", len(over),
			strings.Join(over, "\n  "))
	}
	return nil
}

// printCeilings writes the per-job table, which is this check's instrument and not its decoration.
func printCeilings(out io.Writer, jobs []ceilingJob, files int, workflows string) {
	_, _ = fmt.Fprintf(out, "job-ceiling-check: %d job(s) in %d workflow file(s) under %s. The sum is"+
		" ONE pass through a job's steps, never a retry loop's worst case: the property that makes a"+
		" hang reportable is that attempt 1 can panic and be read before anything cancels it.\n",
		len(jobs), files, workflows)
	for _, job := range jobs {
		switch {
		case job.uses != "":
			_, _ = fmt.Fprintf(out, "  %-22s %-18s calls %s, whose own job carries the ceiling\n",
				job.file, job.name, job.uses)
		case job.ceiling == nil:
			_, _ = fmt.Fprintf(out, "  %-22s %-18s sum=%-7s NO CEILING DECLARED\n",
				job.file, job.name, formatDeadline(job.deadline))
		default:
			ceiling := time.Duration(*job.ceiling) * time.Minute
			_, _ = fmt.Fprintf(out, "  %-22s %-18s sum=%-7s ceiling=%-7s margin=%s\n",
				job.file, job.name, formatDeadline(job.deadline), formatDeadline(ceiling),
				formatDeadline(ceiling-job.deadline))
		}
	}
}

// formatDeadline prints a duration the way a workflow writes one: whole minutes as "40m", anything
// else as Go's own string, so a value with seconds in it is never rounded into looking exact.
func formatDeadline(d time.Duration) string {
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", int64(d/time.Minute))
	}
	return d.String()
}

// ceilingJobs reads every job of every workflow, in file order and then in the order each file writes
// its jobs, and counts the files read.
//
// Fail closed in every direction that would otherwise be silence, for the same reason the parity check
// does: the one thing a census must not do is report a clean sweep having read nothing. A missing
// directory, an unreadable file, YAML it cannot parse, a file with no jobs mapping, and a jobs mapping
// with no job under it are each a refusal naming the file.
func ceilingJobs(workflows string) ([]ceilingJob, []string, error) {
	info, err := os.Stat(workflows)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, nil, fmt.Errorf("%s does not exist: with no workflow to read, this check cannot tell"+
			" a CI whose every job declares a ceiling from one that has no jobs at all", workflows)
	case err != nil:
		return nil, nil, fmt.Errorf("stat %s: %w", workflows, err)
	case !info.IsDir():
		return nil, nil, fmt.Errorf("%s is not a directory", workflows)
	}

	var jobs []ceilingJob
	var files []string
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
		files = append(files, filepath.Base(path))
		found, err := ceilingJobsOf(filepath.Base(path), raw)
		if err != nil {
			return err
		}
		jobs = append(jobs, found...)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if len(files) == 0 {
		return nil, nil, fmt.Errorf("%s holds no workflow file: with nothing parsed this check would pass"+
			" over any repository at all, so an empty sweep is a broken check and not a CI that happens"+
			" to be empty", workflows)
	}
	return jobs, files, nil
}

// ceilingJobsOf reads one workflow's jobs with the YAML parser, which is the first of this check's
// three traps: the go job's own comment contains the string `timeout-minutes: 25`, so a textual census
// reads a number the file stopped using and never notices the one it uses now.
func ceilingJobsOf(file string, raw []byte) ([]ceilingJob, error) {
	var doc ceilingWorkflow
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%s is not valid YAML, so what its jobs declare cannot be read and must"+
			" not be assumed: %w", file, err)
	}
	if doc.Jobs.Kind == 0 {
		return nil, fmt.Errorf("%s has no jobs mapping of its own: this check reads a ceiling per job,"+
			" and a workflow whose jobs it cannot find is a workflow it cannot measure", file)
	}
	if doc.Jobs.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s writes its jobs as something other than a mapping, so this check"+
			" found no job under it", file)
	}
	if len(doc.Jobs.Content) == 0 {
		return nil, fmt.Errorf("%s declares a jobs mapping with no job in it: an empty mapping and a"+
			" file this check can no longer read look the same from here, so it refuses rather than"+
			" reporting that every job of none declares a ceiling", file)
	}
	var jobs []ceilingJob
	for i := 0; i+1 < len(doc.Jobs.Content); i += 2 {
		name := doc.Jobs.Content[i].Value
		var node ceilingJobNode
		if err := doc.Jobs.Content[i+1].Decode(&node); err != nil {
			return nil, fmt.Errorf("job %q in %s has a shape this check cannot read, and a job whose"+
				" declaration it cannot read is not a job it may pass: %w", name, file, err)
		}
		job := ceilingJob{file: file, name: name, uses: node.Uses, ceiling: node.Timeout}
		for _, step := range node.Steps {
			if step.Run != "" {
				job.scripts = append(job.scripts, step.Run)
			}
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

// deadlines sums what one pass through this job's steps can burn: every go test invocation written in a
// step's script, plus every one reachable through the Makefile targets those scripts invoke.
//
// One visited set across all of the job's targets, so a target two groups share is counted once. That
// under-counts a target make would genuinely run twice, which is the direction a loose property is
// allowed to err in, and it is written here rather than left to be discovered.
func (j ceilingJob) deadlines(graph *makefileGraph) (time.Duration, error) {
	var total time.Duration
	state := map[string]int{}
	for _, script := range j.scripts {
		for _, line := range scriptLines(script) {
			d, err := lineDeadline(line)
			if err != nil {
				return 0, fmt.Errorf("job %q in %s: %w", j.name, j.file, err)
			}
			total += d
			for _, m := range makeInvocation.FindAllStringSubmatch(line, -1) {
				d, err := graph.reachableDeadlines(m[1], state)
				if err != nil {
					return 0, fmt.Errorf("job %q in %s runs `make %s`: %w", j.name, j.file, m[1], err)
				}
				total += d
			}
		}
	}
	return total, nil
}

// reachableDeadlines sums the go test deadlines in target's own recipe and in every recipe reachable
// from it, marking what it has already counted in state.
//
// A circular dependency is an error rather than a stack overflow, the same decision the parity check
// made for the same reason: a chain that cannot be walked yields fewer deadlines than the Makefile
// has, and under-counting silently is the one outcome worse than failing loudly.
func (g *makefileGraph) reachableDeadlines(target string, state map[string]int) (time.Duration, error) {
	switch state[target] {
	case 1:
		return 0, fmt.Errorf("the Makefile's dependency chain through %q is circular, so this check"+
			" cannot resolve which deadlines that target reaches", target)
	case 2:
		return 0, nil
	}
	state[target] = 1
	var total time.Duration
	for _, line := range scriptLines(strings.Join(g.recipe[target], "\n")) {
		d, err := lineDeadline(line)
		if err != nil {
			return 0, fmt.Errorf("the recipe of %q: %w", target, err)
		}
		total += d
	}
	for _, prereq := range g.prereqs[target] {
		d, err := g.reachableDeadlines(prereq, state)
		if err != nil {
			return 0, err
		}
		total += d
	}
	state[target] = 2
	return total, nil
}

// scriptLines turns a shell script or a Makefile recipe into the logical lines this check reads:
// comments dropped, then continuations joined.
//
// Dropping comments first is the second trap and the order matters. A `run: |` block scalar carries its
// own shell comments into the string the YAML parser hands back, and ci.yml's browser-webtest explains
// its own -timeout inside one; summing what matches there turns one invocation into two. A trailing
// comment goes by the same rule the parity sweep uses. Continuations are joined afterwards, because a
// backslash at the end of a comment line continues nothing in either language, and joining first would
// let a comment swallow the invocation below it.
func scriptLines(script string) []string {
	var kept []string
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if i := strings.Index(line, " #"); i >= 0 {
			line = line[:i]
		}
		kept = append(kept, line)
	}
	var joined []string
	for i := 0; i < len(kept); i++ {
		line := strings.TrimRight(kept[i], " \t")
		for strings.HasSuffix(line, "\\") && i+1 < len(kept) {
			i++
			line = strings.TrimSuffix(line, "\\") + " " + strings.TrimRight(kept[i], " \t")
		}
		joined = append(joined, line)
	}
	return joined
}

// lineDeadline reads what one logical line can burn: the -timeout of a go test invocation, or the
// toolchain's own 600 seconds when the invocation passes none.
//
// A shape it does not recognise is an error and never a zero. Two invocations on one line, a deadline
// with no invocation beside it, two deadlines on one invocation, and a duration Go cannot parse are
// each a line this check would have to guess about, and a guess here reports less deadline than the job
// has -- which is the one failure a ceiling check cannot afford.
func lineDeadline(line string) (time.Duration, error) {
	invocations := goTestInvocation.FindAllString(line, -1)
	deadlines := goTestDeadline.FindAllStringSubmatch(line, -1)
	switch {
	case len(invocations) == 0 && len(deadlines) > 0:
		return 0, fmt.Errorf("the line %q passes -timeout with no go test invocation on it: this check"+
			" reads a deadline as belonging to the invocation beside it, so it cannot tell what this one"+
			" caps", strings.TrimSpace(line))
	case len(invocations) == 0:
		return 0, nil
	case len(invocations) > 1:
		return 0, fmt.Errorf("the line %q runs go test %d times: this check reads one invocation and"+
			" one deadline per line, and splitting them is how it stays able to say which deadline"+
			" belongs to which run", strings.TrimSpace(line), len(invocations))
	case len(deadlines) > 1:
		return 0, fmt.Errorf("the line %q passes -timeout %d times for one invocation, so which one"+
			" applies is go test's argument order and not something this check may pick",
			strings.TrimSpace(line), len(deadlines))
	case len(deadlines) == 0:
		return goTestDefaultDeadline, nil
	}
	d, err := time.ParseDuration(deadlines[0][1])
	if err != nil {
		return 0, fmt.Errorf("the line %q passes -timeout %s, which is not a duration go test accepts:"+
			" %w", strings.TrimSpace(line), deadlines[0][1], err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("the line %q passes -timeout %s: a deadline of zero or less disables it"+
			" outright, which no ceiling can bound", strings.TrimSpace(line), deadlines[0][1])
	}
	return d, nil
}
