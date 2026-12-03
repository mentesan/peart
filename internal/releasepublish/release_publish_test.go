// SPDX-License-Identifier: AGPL-3.0-only

package releasepublish

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
	script = "../../scripts/release-publish.sh"
	// scriptFromRoot is the path the workflow names, relative to the checkout it runs in, and so the
	// string to look for inside a run body.
	scriptFromRoot = "scripts/release-publish.sh"
	// workflowFile is the workflow whose publish step must no longer know how to publish.
	workflowFile = "../../.github/workflows/release.yml"
	// repoRoot is where a run body names its scripts from, which is the root of the checkout.
	repoRoot = "../.."
	// tag is the release every case is about. Which tag it is decides nothing except in the one test
	// about the pre-release mark, which passes its own.
	tag = "v1.0.0"
	// ghStubFailStatus is what the stub exits with when a case tells it to fail a mutating call. It
	// is neither 0 nor either number this script defines for itself -- 2 for a call it cannot act on,
	// 1 for a refusal -- so an assertion on it proves the status that left the script is gh's own and
	// not one the script invented or inherited from somewhere else.
	ghStubFailStatus = 7
)

// asset is one line of what `gh release view --json assets` answers: the name GitHub holds and the
// digest it reports for it, in the `sha256:` form that API uses.
type asset struct{ name, digest string }

// viewMode is what the stub gh does when the script asks what the release already publishes.
type viewMode string

const (
	// releaseFound answers with the world's own published list.
	releaseFound viewMode = "found"
	// releaseAbsent answers the way gh answers for a tag carrying no release, measured against a
	// real repository on 2026-12-03: the single line `release not found` on stderr, exit 1.
	releaseAbsent viewMode = "absent"
	// readFailed answers the way gh answers when it cannot reach GitHub at all, measured the same
	// day with GH_HOST pointed at a name that does not resolve: two other lines on stderr, and exit
	// 1 again. Absence and a failed read are different facts carried by the same status, which is
	// why the script reads the message instead of the status.
	readFailed viewMode = "broken"
)

// world is one state of the two lists the script compares: the artefacts this run built, and what
// the release already publishes. Both sides are written out by a case rather than derived from each
// other, so that a case claiming "identical" claims it on purpose.
type world struct {
	built     map[string]string
	published []asset
	view      viewMode
	flags     []string
	// dir, when set, is passed as --dir instead of the directory the built map was written to. It
	// exists for the cases about a directory that cannot be read at all.
	dir string
	// failVerb, when set, is the gh subcommand the stub fails: `create` or `upload`. A world that
	// leaves it empty gets a gh that succeeds at everything it is asked to change, which is what
	// every case about the decision itself wants.
	failVerb string
}

// theRunsArtefacts is what the binaries job builds, by its real name, with contents standing in for
// the bytes. The names are the shipped ones because the bundle rule is written against the
// `.bundle` suffix and against the artefact each bundle signs, so renaming them here would exercise
// a different rule from the one that runs.
func theRunsArtefacts() map[string]string {
	return map[string]string{
		"peart-linux-amd64":        "the amd64 binary of this run",
		"peart-portal-linux-amd64": "the amd64 portal binary of this run",
		"sbom.json":                "the sbom of this run",
		"checksums.txt":            "the checksum manifest of this run",
		"checksums.txt.bundle":     "the keyless signature of this run's manifest",
		"sbom.json.bundle":         "the keyless signature of this run's sbom",
	}
}

// TestEachArtefactGetsTheDecisionItsStateDeserves is criterion 1: the four cases, one per state an
// artefact can be in when the job runs a second time. They are one table because they are one
// decision read four ways, and because a case that passed alone while another regressed would be
// the half-finished release this script exists to resolve.
func TestEachArtefactGetsTheDecisionItsStateDeserves(t *testing.T) {
	built := theRunsArtefacts()
	all := publishedExactly(built)
	changed := "what some earlier run built for this tag"

	for _, tc := range []struct {
		name       string
		world      world
		wantCode   int
		wantCreate []string
		wantUpload []string
		saysOut    []string
		saysErr    []string
		why        string
	}{
		{
			name:       "the release is absent",
			world:      world{built: built, view: releaseAbsent},
			wantCreate: names(built),
			saysOut:    []string{"create " + tag + " with 6 artefact(s)"},
			why: "the first run of a tag has nothing to complete, so every artefact goes up in the" +
				" one call that also sets the title, the notes and the pre-release mark",
		},
		{
			name: "one artefact is missing from the release",
			world: world{
				built:     built,
				published: without(all, "peart-linux-amd64"),
				view:      releaseFound,
			},
			wantUpload: []string{"peart-linux-amd64"},
			saysOut:    []string{"upload peart-linux-amd64"},
			why: "this is the whole point of the task: the run that died left five of the six up, and" +
				" the second run owes the release the sixth and nothing else",
		},
		{
			name:    "every artefact is present and identical",
			world:   world{built: built, published: all, view: releaseFound},
			saysOut: []string{"keep peart-linux-amd64", "already carries every artefact of this run"},
			why: "a re-run of a job that finished has nothing to do, and it has to say so: silence" +
				" here reads the same as a release nobody checked",
		},
		{
			name: "one artefact is present and different",
			world: world{
				built:     built,
				published: replacing(all, "peart-linux-amd64", changed),
				view:      releaseFound,
			},
			wantCode: 1,
			saysErr: []string{
				"refuse peart-linux-amd64",
				digestOf(changed),
				digestOf(built["peart-linux-amd64"]),
			},
			why: "replacing it would swap bytes under a digest somebody may already hold, so the job" +
				" stops and names both digests instead of deciding which one is right",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := run(t, tc.world)
			if got.code != tc.wantCode {
				t.Fatalf("exit = %d, want %d: %s\nstdout: %s\nstderr: %s",
					got.code, tc.wantCode, tc.why, got.stdout, got.stderr)
			}
			assertCall(t, got, "release create", tc.wantCreate, tc.why)
			assertCall(t, got, "release upload", tc.wantUpload, tc.why)
			for _, want := range tc.saysOut {
				if !strings.Contains(got.stdout, want) {
					t.Errorf("stdout never says %q: %s\nstdout: %s", want, tc.why, got.stdout)
				}
			}
			for _, want := range tc.saysErr {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr never says %q: %s\nstderr: %s", want, tc.why, got.stderr)
				}
			}
		})
	}
}

// TestThePublishedBundleStandsWhileWhatItSignsIsUnchanged is criterion 2, and it is the one case the
// digest comparison cannot be allowed to decide. A keyless signature is never identical between
// runs, so a published bundle always differs from this run's; comparing them would refuse every
// second run for the one reason that proves nothing about either artefact.
func TestThePublishedBundleStandsWhileWhatItSignsIsUnchanged(t *testing.T) {
	built := theRunsArtefacts()
	all := publishedExactly(built)
	// What the first run's signature of the same manifest looks like: a bundle over the same bytes,
	// with another certificate and another Rekor entry, and so another digest.
	otherSignature := "the keyless signature the first run made of this same manifest"

	for _, tc := range []struct {
		name       string
		published  []asset
		wantCode   int
		wantUpload []string
		saysOut    []string
		saysErr    []string
		why        string
	}{
		{
			name:      "the signed artefact is unchanged and the bundle differs",
			published: replacing(all, "checksums.txt.bundle", otherSignature),
			saysOut: []string{
				"keep checksums.txt.bundle, because checksums.txt is published unchanged",
			},
			why: "the published bundle still verifies the published manifest, so it stands, and the" +
				" digest comparison that would refuse it is the one thing it must not be subject to",
		},
		{
			name:       "the bundle is absent",
			published:  without(all, "checksums.txt.bundle"),
			wantUpload: []string{"checksums.txt.bundle"},
			saysOut:    []string{"upload checksums.txt.bundle"},
			why: "a manifest published without its signature is the half-finished state, and the only" +
				" signature available to finish it is this run's",
		},
		{
			name:       "what the bundle signs is absent",
			published:  without(replacing(all, "checksums.txt.bundle", otherSignature), "checksums.txt"),
			wantUpload: []string{"checksums.txt", "checksums.txt.bundle"},
			saysOut:    []string{"upload checksums.txt", "upload checksums.txt.bundle"},
			why: "the published bundle signs bytes this release does not carry, so it cannot be the" +
				" one that stands; the pair that goes up is this run's, both halves together",
		},
		{
			name:      "what the bundle signs is present and different",
			published: replacing(replacing(all, "checksums.txt", "another manifest"), "checksums.txt.bundle", otherSignature),
			wantCode:  1,
			saysErr:   []string{"refuse checksums.txt"},
			why: "the exception is about the signature and never about the artefact: a manifest that" +
				" changed is refused, and its bundle is not what rescues it",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := run(t, world{built: built, published: tc.published, view: releaseFound})
			if got.code != tc.wantCode {
				t.Fatalf("exit = %d, want %d: %s\nstdout: %s\nstderr: %s",
					got.code, tc.wantCode, tc.why, got.stdout, got.stderr)
			}
			assertCall(t, got, "release upload", tc.wantUpload, tc.why)
			for _, want := range tc.saysOut {
				if !strings.Contains(got.stdout, want) {
					t.Errorf("stdout never says %q: %s\nstdout: %s", want, tc.why, got.stdout)
				}
			}
			for _, want := range tc.saysErr {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr never says %q: %s\nstderr: %s", want, tc.why, got.stderr)
				}
			}
		})
	}
}

// TestARefusalUploadsNothingAtAll is the property that makes the refusal worth having. The script
// decides every artefact before it acts on any, so a release holding one changed artefact is left
// exactly as it was found, even though another artefact of the same run was missing and would
// otherwise have gone up. Deciding and acting in one pass would upload what it read before the
// refusal and then stop, which is the half-finished state this script exists to resolve.
func TestARefusalUploadsNothingAtAll(t *testing.T) {
	built := theRunsArtefacts()
	published := without(replacing(publishedExactly(built), "sbom.json", "an earlier sbom"), "peart-linux-amd64")

	got := run(t, world{built: built, published: published, view: releaseFound})
	if got.code != 1 {
		t.Fatalf("exit = %d, want 1\nstdout: %s\nstderr: %s", got.code, got.stdout, got.stderr)
	}
	for _, verb := range []string{"release create", "release upload"} {
		if calls := got.callsOf(verb); len(calls) != 0 {
			t.Errorf("%s was called %d time(s) on a run that refused: %v", verb, len(calls), calls)
		}
	}
	if !strings.Contains(got.stderr, "nothing was uploaded") {
		t.Errorf("stderr never says that nothing was uploaded: %s", got.stderr)
	}
}

// TestAReadItCouldNotMakeIsNotAnAbsentRelease is why the script reads gh's message and not its
// status. Both facts exit 1, and treating a failed read as absence would call `gh release create`
// against a release nobody managed to look at.
func TestAReadItCouldNotMakeIsNotAnAbsentRelease(t *testing.T) {
	got := run(t, world{built: theRunsArtefacts(), view: readFailed})
	if got.code != 1 {
		t.Fatalf("exit = %d, want 1\nstdout: %s\nstderr: %s", got.code, got.stdout, got.stderr)
	}
	for _, verb := range []string{"release create", "release upload"} {
		if calls := got.callsOf(verb); len(calls) != 0 {
			t.Errorf("%s was called %d time(s) after a read that failed: %v", verb, len(calls), calls)
		}
	}
	if !strings.Contains(got.stderr, "cannot read what "+tag+" already publishes") {
		t.Errorf("stderr never says the read is what failed: %s", got.stderr)
	}
}

// TestADirectoryWithNoArtefactIsRefused is criterion 4's other half. The expected list is the
// directory, so a directory holding nothing is a list of nothing, and publishing it would create
// the release with no artefact in it -- the one outcome no later run can repair, because the title,
// the notes and the pre-release mark are create-time arguments and the release would already exist.
func TestADirectoryWithNoArtefactIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		world world
		says  string
	}{
		{
			name:  "the directory is empty",
			world: world{built: map[string]string{}, view: releaseAbsent},
			says:  "holds no artefact",
		},
		{
			name:  "the directory is not there",
			world: world{built: map[string]string{}, view: releaseAbsent, dir: "dist-this-run-never-made"},
			says:  "is not a directory",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := run(t, tc.world)
			if got.code != 2 {
				t.Fatalf("exit = %d, want 2, the status of a call this script cannot act on\nstderr: %s",
					got.code, got.stderr)
			}
			if !strings.Contains(got.stderr, tc.says) {
				t.Errorf("stderr never says %q: %s", tc.says, got.stderr)
			}
			if len(got.calls) != 0 {
				t.Errorf("gh was called %d time(s) for a directory this script could not read: %v",
					len(got.calls), got.calls)
			}
		})
	}
}

// TestTheWorkflowDoesNotPublishForItself is criterion 3, measured rather than read. The publish step
// used to carry `gh release create` itself, which is why a second run of the job could not survive;
// what keeps it from drifting back is that neither publishing verb may appear in any run body.
//
// Whole-line shell comments are stripped first, for the reason internal/releasekind gives about the
// same file: this tree's workflows write commands inside the comments that explain them, and the
// comment above this very step now names the call it used to make.
func TestTheWorkflowDoesNotPublishForItself(t *testing.T) {
	bodies := readRunBodies(t)
	for _, verb := range []string{"gh release create", "gh release upload"} {
		for _, b := range bodies {
			if strings.Contains(code(b.body), verb) {
				t.Errorf("%s runs %q itself, and how to publish belongs to %s alone", b, verb, scriptFromRoot)
			}
		}
	}
	asking := 0
	for _, b := range bodies {
		if strings.Contains(code(b.body), scriptFromRoot) {
			asking++
		}
	}
	if asking != 1 {
		t.Errorf("%d run bodies in %s call %s, want exactly 1, the publish step",
			asking, workflowFile, scriptFromRoot)
	}
}

// TestThePublishStepCarriesThePreReleaseAnswerThrough runs the workflow's own publish body against a
// stub gh, for both kinds of tag, and is where the assertion internal/releasekind used to make now
// lives: that package looked for `gh release create` in the body, and criterion 3 is precisely that
// the call is no longer there. Measured through the script rather than beside it, which is stronger
// than the reading it replaces -- it is the whole path from the tag to the flag.
func TestThePublishStepCarriesThePreReleaseAnswerThrough(t *testing.T) {
	publish := bodiesContaining(t, scriptFromRoot)
	if len(publish) != 1 {
		t.Fatalf("%d run bodies call %s, want 1: %v", len(publish), scriptFromRoot, publish)
	}

	for _, tc := range []struct {
		tag  string
		want bool
	}{
		{tag: "v1.0.0", want: false},
		{tag: "v0.9.0-rc1", want: true},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			got := runStep(t, publish[0], tc.tag)
			create := got.callsOf("release create")
			if len(create) != 1 {
				t.Fatalf("the release was created %d time(s), so nothing here measured the flag: %v",
					len(create), got.calls)
			}
			if !slices.Contains(create[0].args, tc.tag) {
				t.Fatalf("gh was never asked to create %s: %q", tc.tag, create[0].args)
			}
			if has := slices.Contains(create[0].args, "--prerelease"); has != tc.want {
				t.Errorf("--prerelease passed = %t for %s, want %t: gh was called with %q",
					has, tc.tag, tc.want, create[0].args)
			}
		})
	}
}

// TestAGhFailureIsNeverReportedAsSuccess is the addendum's criteria 1 and 2. The create path used to
// end in an unconditional `exit 0` after `gh release create`, with no `set -e` anywhere above it, so
// a creation that failed -- a transient, a token without the scope, anything -- left this script
// exiting zero with no release published, the step green and the job moving on to the image. The
// upload path did not have the defect, and only because its gh call happened to be the last command
// of the file; that asymmetry is what said the first was an accident rather than a decision.
//
// It is worth more than the defect this script was written for. The tree before it failed loudly on
// a re-run ("release already exists"), and a silent green on the creation path is the one the 1.0.0
// cut walks first.
//
// The assertion is the exact status and not merely a non-zero one, because the contract is that gh's
// own status is what leaves: a 1 here would be indistinguishable from a refusal and a 2 from a wrong
// invocation, and either would send whoever reads the red to the wrong question.
func TestAGhFailureIsNeverReportedAsSuccess(t *testing.T) {
	built := theRunsArtefacts()
	all := publishedExactly(built)

	for _, tc := range []struct {
		name    string
		world   world
		verb    string
		saysErr string
		why     string
	}{
		{
			name:    "the creation fails",
			world:   world{built: built, view: releaseAbsent, failVerb: "create"},
			verb:    "release create",
			saysErr: "creating " + tag + " failed with status 7",
			why: "the path the first publication of a tag takes, and the one that used to exit zero" +
				" whatever gh answered",
		},
		{
			name: "the upload fails",
			world: world{
				built:     built,
				published: without(all, "peart-linux-amd64"),
				view:      releaseFound,
				failVerb:  "upload",
			},
			verb:    "release upload",
			saysErr: "uploading to " + tag + " failed with status 7",
			why: "the path a second run takes to complete what the first left, which propagated by" +
				" accident of line order and now propagates because one helper says so",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := run(t, tc.world)
			if got.code != ghStubFailStatus {
				t.Fatalf("exit = %d, want %d, which is gh's own status: %s\nstdout: %s\nstderr: %s",
					got.code, ghStubFailStatus, tc.why, got.stdout, got.stderr)
			}
			if calls := got.callsOf(tc.verb); len(calls) != 1 {
				t.Fatalf("%s ran %d time(s), so no failure of it was measured here: %v",
					tc.verb, len(calls), got.calls)
			}
			if !strings.Contains(got.stderr, tc.saysErr) {
				t.Errorf("stderr never says %q, so the red does not name what failed or with what"+
					" status: %s", tc.saysErr, got.stderr)
			}
			// The one claim that would be false. A `keep` line is not: it reports what the release
			// was already carrying when this run read it, which the failed call does not unsay.
			if claim := "already carries every artefact of this run"; strings.Contains(got.stdout, claim) {
				t.Errorf("stdout claims %q after a gh call that failed: %s", claim, got.stdout)
			}
		})
	}
}

// result is one invocation of the script, with its two streams, its status and every call the stub
// gh recorded kept apart, because each case below is about one of the four.
type result struct {
	stdout, stderr string
	code           int
	calls          []ghCall
	dist           string
}

// callsOf returns the calls whose subcommand is verb, as `release upload`, which is how a case asks
// whether anything was uploaded without caring what else gh was asked.
func (r result) callsOf(verb string) []ghCall {
	var found []ghCall
	for _, c := range r.calls {
		if c.verb() == verb {
			found = append(found, c)
		}
	}
	return found
}

// ghCall is one invocation of gh the script made, as its arguments.
type ghCall struct{ args []string }

// verb reports the gh subcommand this call is, so that a test names the call it means instead of
// indexing into argv.
func (c ghCall) verb() string {
	if len(c.args) < 2 {
		return strings.Join(c.args, " ")
	}
	return c.args[0] + " " + c.args[1]
}

// artefacts reports the basenames of the artefact paths this call carries, sorted. Every case
// compares against this rather than against argv, because the decision is about which artefacts
// moved and never about the order gh was handed them in.
func (c ghCall) artefacts(dist string) []string {
	var found []string
	for _, arg := range c.args {
		if strings.HasPrefix(arg, dist+string(os.PathSeparator)) {
			found = append(found, filepath.Base(arg))
		}
	}
	slices.Sort(found)
	return found
}

// assertCall checks that one gh subcommand was called exactly when it should have been, and with
// exactly the artefacts it should have carried. A nil want means the call must not have happened at
// all, which is the assertion that separates "completed the release" from "published it again".
func assertCall(t *testing.T, got result, verb string, want []string, why string) {
	t.Helper()
	calls := got.callsOf(verb)
	if want == nil {
		if len(calls) != 0 {
			t.Errorf("%s was called %d time(s) and should not have been: %s\ncalls: %v",
				verb, len(calls), why, calls)
		}
		return
	}
	if len(calls) != 1 {
		t.Fatalf("%s was called %d time(s), want 1: %s\ncalls: %v", verb, len(calls), why, got.calls)
	}
	slices.Sort(want)
	if carried := calls[0].artefacts(got.dist); !slices.Equal(carried, want) {
		t.Errorf("%s carried %v, want %v: %s", verb, carried, want, why)
	}
}

// ghStub stands in for gh. It records every call, one argument per line after a marker, so that an
// argument carrying a space stays one argument, and answers `release view` from the world's own
// list. Nothing here reaches GitHub, which is the point: the decision this package measures is made
// from two lists and a digest comparison, and none of that needs a network.
const ghStub = `#!/usr/bin/env bash
{
	echo '--- call'
	printf '%s\n' "$@"
} >>"$GH_ARGV"
for arg in "$@"; do
	if [ "$arg" = view ]; then
		case "$STUB_VIEW" in
		found)
			cat "$STUB_VIEW_FILE"
			exit 0
			;;
		absent)
			echo 'release not found' >&2
			exit 1
			;;
		broken)
			echo 'error connecting to api.github.com' >&2
			echo 'check your internet connection or https://githubstatus.com' >&2
			exit 1
			;;
		esac
	fi
done
if [ -n "${STUB_FAIL_VERB:-}" ] && [ "${2:-}" = "${STUB_FAIL_VERB}" ]; then
	echo "gh: the stub was told to fail '${STUB_FAIL_VERB}'" >&2
	exit 7
fi
exit 0
`

// run writes the world to a temporary directory and runs the script against it with gh stubbed out.
func run(t *testing.T, w world) result {
	t.Helper()
	dir := t.TempDir()
	dist := filepath.Join(dir, "dist")
	mkdir(t, dist)
	for name, content := range w.built {
		writeFile(t, filepath.Join(dist, name), content, 0o600)
	}

	passed := dist
	if w.dir != "" {
		passed = filepath.Join(dir, w.dir)
	}
	args := append([]string{"--tag", tag, "--dir", passed}, w.flags...)
	//nolint:gosec // script is the const path above, and every argument is this package's own
	cmd := exec.Command(script, args...)
	got := execute(t, cmd, dir, w)
	got.dist = passed
	return got
}

// runStep executes one of the workflow's own run bodies the way the runner does, from a directory
// carrying a dist/ of this run's artefacts and a scripts/ that is the real one. The body names its
// scripts relative to the checkout root, so it is run from a directory where those names resolve
// rather than from the tree itself, which would mean writing a dist/ into the repository to measure
// a workflow.
func runStep(t *testing.T, step runBody, releaseTag string) result {
	t.Helper()
	if strings.Contains(step.body, "${{") {
		t.Fatalf("%s carries a ${{ }} expression, which only Actions resolves, so this body cannot be"+
			" run here and nothing was measured", step)
	}
	dir := t.TempDir()
	dist := filepath.Join(dir, "dist")
	mkdir(t, dist)
	built := theRunsArtefacts()
	for name, content := range built {
		writeFile(t, filepath.Join(dist, name), content, 0o600)
	}
	scripts, err := filepath.Abs(filepath.Join(repoRoot, "scripts"))
	if err != nil {
		t.Fatalf("resolve the scripts directory: %v", err)
	}
	if err := os.Symlink(scripts, filepath.Join(dir, "scripts")); err != nil {
		t.Fatalf("link the scripts directory: %v", err)
	}
	bodyFile := filepath.Join(dir, "step.sh")
	writeFile(t, bodyFile, step.body, 0o600)

	// bash -e is what Actions runs a `run:` body with on Linux when the step declares no shell of
	// its own, which readRunBodies refuses to let pass unnoticed.
	//nolint:gosec // bodyFile is under t.TempDir() and holds release.yml's own text, which is the point
	cmd := exec.Command("bash", "-e", bodyFile)
	cmd.Dir = dir
	got := execute(t, cmd, dir, world{view: releaseAbsent}, "TAG="+releaseTag)
	if got.code != 0 {
		t.Fatalf("run %s for %s: exit %d\nstdout: %s\nstderr: %s",
			step, releaseTag, got.code, got.stdout, got.stderr)
	}
	got.dist = dist
	return got
}

// execute runs one command with the stub gh on PATH and reports its three outputs. extraEnv is for
// runStep, whose body takes its tag from the environment the way the runner hands it over.
func execute(t *testing.T, cmd *exec.Cmd, dir string, w world, extraEnv ...string) result {
	t.Helper()
	bin := filepath.Join(dir, "bin")
	mkdir(t, bin)
	argv := filepath.Join(dir, "gh-argv")
	view := filepath.Join(dir, "published.tsv")
	var published strings.Builder
	for _, a := range w.published {
		fmt.Fprintf(&published, "%s\t%s\n", a.name, a.digest)
	}
	writeFile(t, view, published.String(), 0o600)
	writeFile(t, filepath.Join(bin, "gh"), ghStub, 0o700)

	mode := w.view
	if mode == "" {
		mode = releaseFound
	}
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GH_ARGV="+argv,
		"GH_TOKEN=read-by-nothing-here",
		"STUB_VIEW="+string(mode),
		"STUB_VIEW_FILE="+view,
		"STUB_FAIL_VERB="+w.failVerb,
	)
	cmd.Env = append(cmd.Env, extraEnv...)

	var out, errs bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errs
	got := result{}
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("run %s: %v", cmd.Path, err)
		}
		got.code = exit.ExitCode()
	}
	got.stdout = out.String()
	got.stderr = errs.String()
	got.calls = readCalls(t, argv)
	return got
}

// readCalls parses what the stub recorded into one entry per call. A file the stub never created
// reads as no calls, which is a legitimate state and not an error: a run that refused before
// reaching gh is exactly what several cases assert.
func readCalls(t *testing.T, path string) []ghCall {
	t.Helper()
	raw := readOptional(t, path)
	if raw == "" {
		return nil
	}
	var calls []ghCall
	for _, block := range strings.Split(raw, "--- call\n") {
		if strings.TrimSpace(block) == "" {
			continue
		}
		calls = append(calls, ghCall{args: strings.Split(strings.TrimRight(block, "\n"), "\n")})
	}
	return calls
}

// digestOf is the digest GitHub reports for bytes it was handed, in that API's own form, so that a
// case says "published identical" by naming the same content the built artefact carries.
func digestOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// publishedExactly is the state in which the release already carries every artefact of this run,
// byte for byte. Every other published state below is this one with one artefact changed.
func publishedExactly(built map[string]string) []asset {
	var assets []asset
	for _, name := range names(built) {
		assets = append(assets, asset{name: name, digest: digestOf(built[name])})
	}
	return assets
}

// without is the state in which one artefact never reached the release, which is what a run that
// died partway through leaves behind.
func without(assets []asset, name string) []asset {
	var kept []asset
	for _, a := range assets {
		if a.name != name {
			kept = append(kept, a)
		}
	}
	if len(kept) == len(assets) {
		panic("without: " + name + " was not published to begin with, so this case asserts nothing")
	}
	return kept
}

// replacing is the state in which what is published under a name is not what this run built: either
// a binary that did not come out the same, or a signature that never could.
func replacing(assets []asset, name, content string) []asset {
	swapped := make([]asset, 0, len(assets))
	found := false
	for _, a := range assets {
		if a.name == name {
			a.digest = digestOf(content)
			found = true
		}
		swapped = append(swapped, a)
	}
	if !found {
		panic("replacing: " + name + " is not published, so this case asserts nothing")
	}
	return swapped
}

// names reports a built map's keys in a fixed order, because a failure message that depended on map
// order would read differently from one run to the next.
func names(built map[string]string) []string {
	var found []string
	for name := range built {
		found = append(found, name)
	}
	slices.Sort(found)
	return found
}

// runBody is one step's shell body, carrying where it came from so that a refusal names the site.
type runBody struct {
	job, step, body string
}

// String reports that site in the form a failure message needs, which is all this type is printed
// for.
func (b runBody) String() string { return b.job + "/" + b.step }

// readRunBodies returns every `run:` body in the release workflow, sorted so that a failure message
// does not depend on map order. By YAML parse and not by sweeping text, for the reason the workflow
// guards give: a key written inside a block scalar is part of a string, and this tree's workflows
// write YAML keys inside their comments.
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

// bodiesContaining returns the run bodies whose code contains marker, which names a step by the
// command it runs rather than by its display name: a name is prose and changes.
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

// mkdir makes one directory the cases need, failing the test rather than the script.
func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatalf("make %s: %v", path, err)
	}
}

// writeFile writes one of the cases' own files, failing the test rather than the script.
func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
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
