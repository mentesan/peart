// SPDX-License-Identifier: AGPL-3.0-only

package releasekind

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	// script is the file under test, from this package's own directory.
	script = "../../scripts/release-kind.sh"
	// scriptFromRoot is the path a job names, relative to the checkout it runs in, and therefore the
	// string to look for inside a run body.
	scriptFromRoot = "scripts/release-kind.sh"
	// workflowFile is the file whose two jobs have to ask the script instead of each deciding for
	// itself, which is what one of them did and the other did not.
	workflowFile = "../../.github/workflows/release.yml"
	// publishScriptFromRoot is what the publish step hands the answer to. How to publish left this
	// file in task A-SECOND-RELEASE-RUN-COMPLETES-WHAT-THE-FIRST-LEFT, and the answer has to reach
	// it, or it reaches the release in nothing.
	publishScriptFromRoot = "scripts/release-publish.sh"
	// repoRoot is the directory a run body is executed from here, because a body names the script by
	// the path above, relative to the root of the checkout.
	repoRoot = "../.."
	// stubRepository stands in for github.repository. Which repository it is is not what any
	// assertion below is about, so it is fixed here rather than passed in.
	stubRepository = "owner/name"
)

// TestReleaseKindAnswersByTheHyphen is criterion 1. The table carries both directions because a
// script that answered `prerelease` to everything would satisfy the half that matters most and be
// useless: it would withhold :latest from every release there will ever be.
func TestReleaseKindAnswersByTheHyphen(t *testing.T) {
	for _, tc := range []struct{ tag, want, why string }{
		{
			tag: "v1.0.0", want: "release",
			why: "the shape of every finished release this project will tag",
		},
		{
			tag: "v10.20.30", want: "release",
			why: "two digits in a field is still no hyphen, and a test on the digits would differ",
		},
		{
			tag: "v1.0.0-rc1", want: "prerelease",
			why: "the form the image job's comment already names as the case to withhold :latest from",
		},
		{
			tag: "v0.9.0-rc1", want: "prerelease",
			why: "the tag of the 2026-12-02 rehearsal, which GitHub marked Latest because the" +
				" binaries job asked nothing",
		},
		{
			tag: "v1.2.3-beta.1", want: "prerelease",
			why: "a dotted pre-release identifier, which semantic versioning allows after the hyphen",
		},
		{
			tag: "v1.2.3-rc1+build.5", want: "prerelease",
			why: "build metadata after the pre-release identifier changes neither the answer nor the test",
		},
		{
			tag: "v1.2.3-0", want: "prerelease",
			why: "a numeric identifier right after the patch, where a test looking for letters would" +
				" answer release",
		},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			stdout, stderr, code := runScript(t, tc.tag)
			if code != 0 {
				t.Fatalf("%s %s exited %d: %s", script, tc.tag, code, stderr)
			}
			if stdout != tc.want {
				t.Errorf("%s answered %q for %s, want %q: %s", script, stdout, tc.tag, tc.want, tc.why)
			}
		})
	}
}

// TestReleaseKindRefusesWhatItCannotAnswer is the other half of criterion 1, and it is about the
// interface rather than the rule: both callers compare stdout with the single word `release`, so a
// refusal that printed a word would be an answer, and one that exited 1 would be the status-carried
// answer the script deliberately does not give. Exit 2 is this tree's own convention for a wrong
// invocation, from scripts/browser-suite.sh: a mistyped call is not a tag that failed a test.
func TestReleaseKindRefusesWhatItCannotAnswer(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "no tag at all", args: nil},
		{name: "two tags", args: []string{"v1.0.0", "v1.0.1"}},
		{name: "an empty tag name", args: []string{""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runScript(t, tc.args...)
			if code != 2 {
				t.Errorf("exit = %d, want 2 (stdout %q, stderr %q)", code, stdout, stderr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, and a caller comparing it with `release` would read that as an"+
					" answer", stdout)
			}
			if !strings.Contains(stderr, "usage:") {
				t.Errorf("stderr = %q, and it never says how the script is called", stderr)
			}
		})
	}
}

// TestOnlyTheScriptDecidesWhatAPreReleaseIs is criterion 3. The ticket leaves it to a reading, and a
// reading is what let one job carry the test while the other carried nothing, so it is measured:
// both bodies ask the script, and neither re-derives the answer.
//
// The second half is not a total rule and does not claim to be. It recognises the one form the
// hyphen test was written in, `*-*`, because a body could ask the same question as `=~ -` or by
// cutting the string, and no sweep decides that. What keeps both jobs honest is the pair of
// execution tests below, which measure what a body does for a given tag rather than what it says.
func TestOnlyTheScriptDecidesWhatAPreReleaseIs(t *testing.T) {
	asking := 0
	for _, b := range readRunBodies(t) {
		body := code(b.body)
		if strings.Contains(body, scriptFromRoot) {
			asking++
		}
		if strings.Contains(body, "*-*") {
			t.Errorf("%s tests the tag for a hyphen itself, and that test belongs to %s: two copies"+
				" of it is the defect this task removed", b, scriptFromRoot)
		}
	}
	if asking != 2 {
		t.Errorf("%d run bodies in %s ask %s, want 2: the binaries job, to decide --prerelease, and"+
			" the image job, to decide :latest", asking, workflowFile, scriptFromRoot)
	}
}

// TestTheBinariesJobMarksAPreReleaseAsOne is criterion 2 of the task that wrote this package, and
// it is the defect itself: the publish step passed no --prerelease at all, so v0.9.0-rc1 went out as
// the repository's Latest release.
//
// It used to run that step's own body against a stub gh and read the flag out of the `gh release
// create` call the body made. That call is no longer in the body. Task
// A-SECOND-RELEASE-RUN-COMPLETES-WHAT-THE-FIRST-LEFT moved how to publish into
// scripts/release-publish.sh, because a second run of this job could not survive `gh release
// create` -- it exits with "release already exists" -- and the execution assertion moved with it,
// to internal/releasepublish.TestThePublishStepCarriesThePreReleaseAnswerThrough. That one runs
// this same body through the script and so measures the whole path from the tag to the flag,
// instead of the single call that used to sit at the end of it.
//
// What stays here is the half that is about this file: the flag is decided in exactly one run body,
// and that body hands it to the script that can act on it. A body that decided the flag and dropped
// it would satisfy neither assertion.
func TestTheBinariesJobMarksAPreReleaseAsOne(t *testing.T) {
	flagged := bodiesContaining(t, "--prerelease")
	if len(flagged) != 1 {
		t.Fatalf("--prerelease appears in %d run bodies, want exactly 1, the one that publishes: %v",
			len(flagged), flagged)
	}
	if !strings.Contains(code(flagged[0].body), publishScriptFromRoot) {
		t.Errorf("%s decides --prerelease and hands it to nothing: %s is what publishes, so a flag"+
			" that does not reach it reaches the release in nothing", flagged[0], publishScriptFromRoot)
	}
}

// TestTheImageJobWithholdsLatestFromAPreRelease is criterion 4: the job that was already right stays
// right, for both kinds of tag. It is the half compose.yaml depends on, and the condition it rests
// on moved out of the step in this task, so leaving it to a reading would be leaving the one thing
// this change could break to nobody.
func TestTheImageJobWithholdsLatestFromAPreRelease(t *testing.T) {
	decide := bodiesContaining(t, "GITHUB_OUTPUT")
	if len(decide) != 1 {
		t.Fatalf("%d run bodies write a step output, want 1, the one deciding the image tags: %v",
			len(decide), decide)
	}
	if !strings.Contains(code(decide[0].body), scriptFromRoot) {
		t.Fatalf("%s decides the image tags without asking %s", decide[0], scriptFromRoot)
	}

	for _, tc := range []struct {
		tag  string
		want bool
	}{
		{tag: "v1.0.0", want: true},
		{tag: "v0.9.0-rc1", want: false},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			_, output := runStep(t, decide[0], tc.tag)
			if !strings.Contains(output, "tags=") {
				t.Fatalf("the step wrote no tags= output at all: %q", output)
			}
			if !strings.Contains(output, ":"+tc.tag) {
				t.Errorf("the image is not tagged with %s at all: %q", tc.tag, output)
			}
			if got := strings.Contains(output, ":latest"); got != tc.want {
				t.Errorf(":latest present = %t for %s, want %t: the step wrote %q",
					got, tc.tag, tc.want, output)
			}
		})
	}
}

// runScript runs the script with the arguments given and reports its two streams and its exit code
// separately, because every case here is about one of the three and a bare error would collapse them.
func runScript(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	//nolint:gosec // script is the const path above and the arguments are this table's own literals
	cmd := exec.Command(script, args...)
	var out, errs bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errs
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("run %s: %v", script, err)
		}
		code = exit.ExitCode()
	}
	return strings.TrimRight(out.String(), "\n"), errs.String(), code
}

// runStep executes one of the workflow's own run bodies the way the runner does and reports what the
// stub gh was called with and what the step wrote to GITHUB_OUTPUT.
//
// bash -e is what Actions runs a `run:` body with on Linux when the step declares no shell of its
// own, which readRunBodies refuses to let pass unnoticed. The ${{ }} check is the other half of the
// same honesty: bash would run `${{` as a command, and the failure would then be about syntax rather
// than about the claim the caller is making.
func runStep(t *testing.T, step runBody, tag string) (ghArgs []string, output string) {
	t.Helper()
	if strings.Contains(step.body, "${{") {
		t.Fatalf("%s carries a ${{ }} expression, which only Actions resolves, so this body cannot be"+
			" run here and nothing was measured", step)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatalf("make the stub directory: %v", err)
	}
	argv := filepath.Join(dir, "gh-argv")
	outputFile := filepath.Join(dir, "github-output")
	bodyFile := filepath.Join(dir, "step.sh")
	// The stub records one argument per line, so an argument carrying a space stays one argument.
	stub := "#!/usr/bin/env bash\nprintf '%s\\n' \"$@\" >> \"$GH_ARGV\"\n"
	for path, file := range map[string]struct {
		content string
		mode    os.FileMode
	}{
		filepath.Join(bin, "gh"): {content: stub, mode: 0o700},
		bodyFile:                 {content: step.body, mode: 0o600},
	} {
		if err := os.WriteFile(path, []byte(file.content), file.mode); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	//nolint:gosec // bodyFile is under t.TempDir() and holds release.yml's own text, which is the point
	cmd := exec.Command("bash", "-e", bodyFile)
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GH_ARGV="+argv,
		"GITHUB_OUTPUT="+outputFile,
		"GH_TOKEN=read-by-nothing-here",
		"TAG="+tag,
		"REPO="+stubRepository,
	)
	if combined, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run %s: %v\n%s", step, err, combined)
	}

	return readLines(t, argv), readOptional(t, outputFile)
}

// runBody is one step's shell body, carrying where it came from so that a refusal names the site.
type runBody struct {
	job, step, body string
}

// String reports the site in the form a failure message needs, which is the only thing this type is
// printed for.
func (b runBody) String() string { return b.job + "/" + b.step }

// readRunBodies returns every `run:` body in the release workflow, sorted so that a failure message
// does not depend on map order.
//
// By YAML parse and not by sweeping text, for the reason the workflow guards give: a key written
// inside a block scalar is part of a string, and this tree's workflows write YAML keys inside their
// comments. A step that declares its own shell is refused rather than skipped, because these bodies
// are executed as bash here and one in another language would be run as something it is not.
func readRunBodies(t *testing.T) []runBody {
	t.Helper()
	raw, err := os.ReadFile(workflowFile)
	if err != nil {
		t.Fatalf("read %s: %v", workflowFile, err)
	}
	var parsed struct {
		Jobs map[string]struct {
			Steps []struct {
				Name  string `yaml:"name"`
				Shell string `yaml:"shell"`
				Run   string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("parse %s: %v", workflowFile, err)
	}
	var bodies []runBody
	for job, spec := range parsed.Jobs {
		for i, step := range spec.Steps {
			if step.Run == "" {
				continue
			}
			name := step.Name
			if name == "" {
				name = fmt.Sprintf("step %d", i+1)
			}
			if step.Shell != "" {
				t.Fatalf("%s/%s declares shell: %q, and this package runs these bodies as bash:"+
					" either that step is new or this reader is wrong, and neither is something to"+
					" pass over", job, name, step.Shell)
			}
			bodies = append(bodies, runBody{job: job, step: name, body: step.Run})
		}
	}
	if len(bodies) == 0 {
		t.Fatalf("read %s and found no run body at all, so nothing was measured", workflowFile)
	}
	slices.SortFunc(bodies, func(a, b runBody) int { return strings.Compare(a.String(), b.String()) })
	return bodies
}

// bodiesContaining returns the run bodies whose code contains marker, which is how each test below
// names the step it is about without naming its display name: a step's name is prose and changes,
// and what the test is about is the command the step runs.
func bodiesContaining(t *testing.T, marker string) []runBody {
	t.Helper()
	var found []runBody
	for _, b := range readRunBodies(t) {
		if strings.Contains(code(b.body), marker) {
			found = append(found, b)
		}
	}
	return found
}

// code is a run body with its whole-line shell comments removed, so that a question about what a
// step does is never answered by what a step says about itself. A trailing comment after a command
// stays, which is a limit of this function and not a rule about the file; no body in it has one.
func code(body string) string {
	var kept []string
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// readLines reports the lines of a file the stub may never have created, because a step that called
// gh zero times is a legitimate reading and not an error.
func readLines(t *testing.T, path string) []string {
	t.Helper()
	content := readOptional(t, path)
	if content == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(content, "\n"), "\n")
}

// readOptional reports a file's content, with a file that was never written reading as empty.
func readOptional(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ""
		}
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}
