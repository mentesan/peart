// SPDX-License-Identifier: AGPL-3.0-only

package signingtool

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	// workflowDir holds every workflow, because the rule about declaring the tool's version is about
	// any use of that action and not about the two uses that exist today.
	workflowDir = "../../.github/workflows"
	// installerAction is the action whose commit pin freezes the action and not the tool it installs.
	installerAction = "sigstore/cosign-installer"
	// versionInput is the input that decides which cosign binary a job actually gets.
	versionInput = "cosign-release"
	// expectedVersionVar is where the step that checks the install declares the version it expects.
	// In env: rather than in the shell body, so that a YAML parse reads it: a number written into a
	// `run:` script could only be found by sweeping text, and this package already declines that for
	// the reason installerSteps gives.
	expectedVersionVar = "COSIGN_EXPECTED_VERSION"
	// versionCapture is the form a checking step must use to ask the binary what it is. The narrow
	// form, and not the bare command, because the step's own refusal message names `cosign version`
	// in prose: a case reading the bare phrase passed a planted step that assigned the expected
	// version to the variable it then compared, which is the one shape this assertion exists to
	// catch. Measured, not supposed -- that mutation was green until this const narrowed.
	//
	// It is still a reading of the script's shape and not of its behaviour. What the body does with
	// the answer was measured by running it against a real cosign, which no case here can do: a
	// machine without cosign would turn that measurement into a skip, and a skip is how a check
	// stops checking without anyone noticing.
	versionCapture = "$(cosign version"
	// minimumFile is where the promise to whoever verifies is declared, so that the comparison below
	// reads two numbers from two sources and neither from a literal in a case.
	minimumFile = "../../.cosign-verify-minimum"
)

// verificationPages are the pages that promise a minimum cosign to the reader, one per language. The
// promise is made to someone outside this repository, which is why the number they carry is asserted
// against the declared one rather than read as whatever it happens to say.
var verificationPages = []string{
	"../../handbook/installation/verifying.md",
	"../../handbook/installation/verifying.pt.md",
}

// cosignVersionInProse matches a cosign version named in a sentence. It is used to find versions the
// pages mention, never to decide which of them is the promise: the pages legitimately name more than
// one (the minimum, and the older release that reads the bundle only with an extra flag), and
// deciding between them from prose is the fragile rule this package avoids by declaring the number.
var cosignVersionInProse = regexp.MustCompile(`cosign (\d+)\.(\d+)\.(\d+)`)

// TestEveryCosignInstallDeclaresTheVersion is criteria 1 and 2. Both halves are asserted because
// either alone passes on the defect: a workflow with one declaration satisfies "they agree", and two
// declarations that disagree satisfy "every use declares one".
func TestEveryCosignInstallDeclaresTheVersion(t *testing.T) {
	uses := installerSteps(t)
	declared := map[string][]string{}
	for _, step := range uses {
		version, ok := step.with[versionInput].(string)
		if !ok || strings.TrimSpace(version) == "" {
			t.Errorf("%s installs %s without %s, so that job takes whatever the action's own default"+
				" is at the pinned commit", step, installerAction, versionInput)
			continue
		}
		declared[version] = append(declared[version], step.String())
	}
	if len(declared) > 1 {
		t.Errorf("the %d uses of %s declare %d different versions, and the release signs with"+
			" whichever job runs: %v", len(uses), installerAction, len(declared), declared)
	}
}

// TestTheSigningVersionIsAtLeastThePromisedMinimum is criterion 3. The two numbers are read from
// their own sources, which is the point: the signing version from the workflow that installs it, and
// the minimum from the file the handbook pages cite. A case carrying either number would pass by
// agreeing with itself.
func TestTheSigningVersionIsAtLeastThePromisedMinimum(t *testing.T) {
	signing := signingVersion(t)
	minimum := promisedMinimum(t)

	if compare(signing, minimum) < 0 {
		t.Errorf("the release signs with cosign %s and the handbook promises that cosign %s verifies:"+
			" a signature the documented minimum cannot read is a promise this tree breaks on the"+
			" next tag", render(signing), render(minimum))
	}
}

// TestTheVerificationPagesCiteTheDeclaredMinimum is the documentation half of criterion 3, and it is
// what makes the declared number a promise rather than a note.
//
// Two assertions, and the second is the one with a reason worth writing. A page must cite the
// declared minimum, which catches the file moving without the prose. And no page may name a cosign
// version ABOVE it, because that would be a second, stricter promise to the same reader with nothing
// behind it. A version below is left alone on purpose: naming what does not suffice, and why, is what
// those pages are for, and it is the 2.4.0 aside that makes extracting the promise from prose the
// fragile rule this package declines to write.
func TestTheVerificationPagesCiteTheDeclaredMinimum(t *testing.T) {
	minimum := promisedMinimum(t)
	cited := fmt.Sprintf("cosign %s", render(minimum))

	for _, page := range verificationPages {
		raw, err := os.ReadFile(page)
		if err != nil {
			t.Fatalf("read %s: %v", page, err)
		}
		text := string(raw)
		if !strings.Contains(text, cited) {
			t.Errorf("%s never says %q, so the number %s declares reaches no reader", page, cited,
				minimumFile)
		}
		for _, found := range cosignVersionInProse.FindAllStringSubmatch(text, -1) {
			named := parse(t, strings.Join(found[1:], "."), page)
			if compare(named, minimum) > 0 {
				t.Errorf("%s names cosign %s, which is above the declared minimum %s: two promises to"+
					" the same reader, and only one of them is backed by %s", page, render(named),
					render(minimum), minimumFile)
			}
		}
	}
}

// TestEveryCosignInstallIsCheckedAfterwards is criterion 1, and it exists because the rest of this
// package cannot reach the property it is about. Declaring cosign-release is a request to a third
// party's action, and the action honouring it is not a fact about this repository: it is code
// running on a runner. The only place that can be measured is the job itself, so the job has to ask,
// and this is what keeps it asking at every install rather than at the two that exist today.
func TestEveryCosignInstallIsCheckedAfterwards(t *testing.T) {
	for _, step := range installerSteps(t) {
		check := step.next
		if check == nil {
			t.Errorf("%s installs %s and is the last step of that job, so nothing there proves which"+
				" cosign it got", step, installerAction)
			continue
		}
		if _, ok := check.Env[expectedVersionVar]; !ok {
			t.Errorf("%s installs %s and the step after it (%q) declares no %s, so that job signs with"+
				" whatever the action handed it", step, installerAction, check.Name, expectedVersionVar)
			continue
		}
		if !strings.Contains(check.Run, versionCapture) {
			t.Errorf("%s is followed by %q, which declares %s and never captures %q, so the version it"+
				" expects is compared against something other than the binary", step, check.Name,
				expectedVersionVar, versionCapture)
		}
	}
}

// TestTheCheckExpectsTheDeclaredVersion is criterion 2: the checking step does not carry a third
// loose number. The two halves this package already asserts are useless if the check expects
// something else, because then the job refuses a binary this tree asked for, or accepts one it did
// not.
//
// Each site whose two values cannot both be read is skipped rather than failed, and named by the
// case above or by TestEveryCosignInstallDeclaresTheVersion: two cases reporting one defect makes
// the red longer without making it clearer.
func TestTheCheckExpectsTheDeclaredVersion(t *testing.T) {
	for _, step := range installerSteps(t) {
		declared, ok := step.with[versionInput].(string)
		if !ok {
			continue
		}
		if step.next == nil {
			continue
		}
		expected, ok := step.next.Env[expectedVersionVar].(string)
		if !ok {
			continue
		}
		where := fmt.Sprintf("the step after %s", step)
		if compare(parse(t, expected, where), parse(t, declared, step.String())) != 0 {
			t.Errorf("%s expects cosign %q and the install declares %q, so the check it runs decides"+
				" nothing about the version this tree asked for", where, expected, declared)
		}
	}
}

// installerStep is one step that installs the signing tool, carrying where it came from so that a
// refusal names the site.
type installerStep struct {
	file, job string
	index     int
	with      map[string]any
	// next is the step that follows this one in the same job, nil when the install is the job's
	// last. The check has to be there and not merely somewhere later in the job: "after the install
	// and before anything that signs" would make this package decide which steps sign, from a step's
	// name or from its shell, and the step immediately after the install is the same guarantee
	// without that judgement.
	next *workflowStep
}

// workflowStep is one step of one job, carrying only the fields these assertions read.
type workflowStep struct {
	Name string         `yaml:"name"`
	Uses string         `yaml:"uses"`
	With map[string]any `yaml:"with"`
	Env  map[string]any `yaml:"env"`
	Run  string         `yaml:"run"`
}

// String reports the site in the form a failure message needs.
func (s installerStep) String() string {
	return fmt.Sprintf("%s job %q step %d", s.file, s.job, s.index)
}

// installerSteps returns every step under workflowDir that installs the signing tool.
//
// By YAML parse and not by sweeping text, for the reason the workflow guards give: two of this tree's
// workflows write `uses:` inside a comment, and a sweep would have to cut them out by hand.
func installerSteps(t *testing.T) []installerStep {
	t.Helper()
	entries, err := os.ReadDir(workflowDir)
	if err != nil {
		t.Fatalf("read %s: %v", workflowDir, err)
	}
	var found []installerStep
	read := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || (!strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml")) {
			continue
		}
		path := filepath.Join(workflowDir, name)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var parsed struct {
			Jobs map[string]struct {
				Steps []workflowStep `yaml:"steps"`
			} `yaml:"jobs"`
		}
		if err := yaml.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		read++
		for job, spec := range parsed.Jobs {
			for i, step := range spec.Steps {
				if !strings.HasPrefix(step.Uses, installerAction+"@") {
					continue
				}
				site := installerStep{file: path, job: job, index: i + 1, with: step.With}
				if i+1 < len(spec.Steps) {
					next := spec.Steps[i+1]
					site.next = &next
				}
				found = append(found, site)
			}
		}
	}
	if read == 0 {
		t.Fatalf("read no workflow file under %s, so a green line here would report a measurement that"+
			" did not happen", workflowDir)
	}
	if len(found) < 2 {
		t.Fatalf("found %d use(s) of %s under %s, want at least the two that sign a release;"+
			" nothing that reads them measured anything", len(found), installerAction, workflowDir)
	}
	return found
}

// signingVersion reports the cosign version the release installs, refusing when the uses disagree:
// this function's answer is a single number, and there is no honest single number to give when the
// sites differ. The disagreement itself is named by TestEveryCosignInstallDeclaresTheVersion.
func signingVersion(t *testing.T) [3]int {
	t.Helper()
	var version string
	for _, step := range installerSteps(t) {
		declared, ok := step.with[versionInput].(string)
		if !ok {
			t.Fatalf("%s declares no %s, so there is no signing version to compare", step, versionInput)
		}
		if version != "" && declared != version {
			t.Fatalf("the installer steps declare %q and %q, so the signing version is not one number",
				version, declared)
		}
		version = declared
	}
	return parse(t, version, "the workflow")
}

// promisedMinimum reports the minimum cosign the handbook promises, from the file that declares it.
func promisedMinimum(t *testing.T) [3]int {
	t.Helper()
	raw, err := os.ReadFile(minimumFile)
	if err != nil {
		t.Fatalf("read %s: %v", minimumFile, err)
	}
	return parse(t, strings.TrimSpace(string(raw)), minimumFile)
}

// parse reads a MAJOR.MINOR.PATCH version, with or without the leading v the workflow writes and the
// prose does not.
func parse(t *testing.T, version, where string) [3]int {
	t.Helper()
	fields := strings.Split(strings.TrimPrefix(strings.TrimSpace(version), "v"), ".")
	if len(fields) != 3 {
		t.Fatalf("%s carries %q, which is not a MAJOR.MINOR.PATCH version", where, version)
	}
	var out [3]int
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil {
			t.Fatalf("%s carries %q, whose field %d is not a number: %v", where, version, i+1, err)
		}
		out[i] = n
	}
	return out
}

// compare orders two versions field by field, which is all semantic versioning needs here: neither
// number in play carries a pre-release suffix, and one that did would fail parse above rather than
// compare wrongly.
func compare(a, b [3]int) int {
	for i := range a {
		switch {
		case a[i] < b[i]:
			return -1
		case a[i] > b[i]:
			return 1
		}
	}
	return 0
}

// render writes a version back the way the prose and the file write it, without the leading v.
func render(v [3]int) string {
	return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2])
}
