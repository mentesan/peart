// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// composeWith builds a compose file whose portal service has exactly the given volume entries,
// written in the file's own indentation so the fixtures read like the thing they stand for.
func composeWith(t *testing.T, entries ...string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("services:\n  peart-portal:\n    image: example\n    volumes:\n")
	for _, e := range entries {
		b.WriteString("      " + e + "\n")
	}
	// The other end of the boundary, in every fixture, because the check now requires it and a case
	// that failed for its absence would be measuring the fixture instead of its own subject. No
	// expectation below changed: this is the file being valid, not the assertion being relaxed. The
	// service's own absence has its own case, in the fail-closed test.
	b.WriteString("  peart:\n    image: example\n    volumes:\n")
	b.WriteString("      - evidence:/var/lib/peart/evidence\n")
	b.WriteString(validRenderService)
	return writeTemp(t, "compose.yaml", b.String())
}

// theLegitimateFour is what the real file mounts today, including the data volume mounted read-write
// at the directory ABOVE the evidence one. It passing is half of what this check has to get right:
// a guard that fails the file as it stands is a guard nobody keeps.
// realRenderUnit is the committed systemd unit, used by every case that is not about the unit end:
// those cases are about the compose file, and a fixture unit per case would make each of them measure
// two things at once. The unit end has cases of its own.
var realRenderUnit = filepath.Join("..", "..", renderUnitPath)

// validRenderService is the other service the check now requires, in the shape the committed file
// uses: the job volume mounted read-only. Every fixture that is not about the job boundary carries it
// for the same reason composeWith carries the peart service -- a case failing for its absence would be
// measuring the fixture. The job boundary has cases of its own, below.
const validRenderService = "  peart-render:\n    image: example\n    volumes:\n      - work:/work:ro\n"

var theLegitimateFour = []string{
	"- ./config.yaml:/etc/peart/config.yaml:ro",
	"- data:/var/lib/peart",
	"- renditions:/var/lib/peart/renditions:ro",
	"- reports:/var/lib/peart/reports:ro",
}

// TestDeploymentIsolationCheck covers each way across the boundary, the legitimate mounts that must not
// be mistaken for one, and the ways the check itself could report success having read nothing.
func TestDeploymentIsolationCheck(t *testing.T) {
	cases := []struct {
		name    string
		entries []string
		wantErr string
	}{
		{name: "the file as it stands", entries: theLegitimateFour},
		{
			name:    "the evidence volume",
			entries: append(append([]string{}, theLegitimateFour...), "- evidence:/var/lib/peart/evidence"),
			wantErr: "its source is the evidence volume",
		},
		{
			name:    "the evidence volume mounted somewhere else entirely",
			entries: append(append([]string{}, theLegitimateFour...), "- evidence:/mnt/anything"),
			wantErr: "its source is the evidence volume",
		},
		{
			name:    "the master key",
			entries: append(append([]string{}, theLegitimateFour...), "- ./secrets/master.key:/etc/peart/master.key"),
			wantErr: "its source is the master key file",
		},
		{
			name:    "the master key under another name on the host",
			entries: append(append([]string{}, theLegitimateFour...), "- /opt/keys/master.key:/etc/peart/other"),
			wantErr: "its source is the master key file",
		},
		{
			name:    "something else mounted at the key's own path",
			entries: append(append([]string{}, theLegitimateFour...), "- ./spare:/etc/peart/master.key"),
			wantErr: "its target is the path the master key is read from",
		},
		{
			name:    "a subdirectory of the evidence directory",
			entries: append(append([]string{}, theLegitimateFour...), "- data:/var/lib/peart/evidence/sub"),
			wantErr: "its target is the evidence directory",
		},
		{
			// Cleaned before comparing, so a path that walks out and back in is the same path.
			name:    "a path that arrives by walking back up",
			entries: append(append([]string{}, theLegitimateFour...), "- data:/var/lib/peart/reports/../evidence//x"),
			wantErr: "its target is the evidence directory",
		},
		{
			// The spelling a textual check would miss, which is why this reads YAML.
			name: "the long syntax",
			entries: append(append([]string{}, theLegitimateFour...),
				"- type: volume", "  source: evidence", "  target: /mnt/anything"),
			wantErr: "its source is the evidence volume",
		},
		{
			// Named deliberately: the directory above the evidence one is correct, because a mount
			// exposes its source, and this source is the database volume.
			name:    "the directory above the evidence one is not a finding",
			entries: []string{"- data:/var/lib/peart"},
		},
		{
			name:    "an anonymous volume, which has a target and no source",
			entries: []string{"- /var/lib/peart/cache"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runDeploymentIsolationCheck(composeWith(t, tc.entries...), realRenderUnit, io.Discard)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("runDeploymentIsolationCheck = %v, want no error", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("runDeploymentIsolationCheck = nil, want an error mentioning %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("runDeploymentIsolationCheck = %q, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// TestDeploymentIsolationCheckFailsClosed covers the four states that stop the check from reading the
// file, each with its own message: the repairs differ, and a check that cannot read its subject must
// never report success.
func TestDeploymentIsolationCheckFailsClosed(t *testing.T) {
	cases := []struct {
		name    string
		write   func(t *testing.T) string
		wantErr string
	}{
		{
			name:    "the file is gone",
			write:   func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent.yaml") },
			wantErr: "is missing",
		},
		{
			name:    "the YAML does not parse",
			write:   func(t *testing.T) string { return writeTemp(t, "compose.yaml", "services:\n  x: [ unbalanced\n") },
			wantErr: "is not valid YAML",
		},
		{
			name: "the portal service is not there",
			write: func(t *testing.T) string {
				return writeTemp(t, "compose.yaml", "services:\n  peart:\n    volumes:\n      - data:/var/lib/peart\n")
			},
			wantErr: `declares no "peart-portal" service`,
		},
		{
			name: "the portal service lists no volumes",
			write: func(t *testing.T) string {
				return writeTemp(t, "compose.yaml", "services:\n  peart-portal:\n    image: example\n")
			},
			wantErr: "lists no volumes",
		},
		{
			name: "a volume entry nobody can read",
			write: func(t *testing.T) string {
				return writeTemp(t, "compose.yaml",
					"services:\n  peart-portal:\n    volumes:\n      - [a, b]\n")
			},
			wantErr: "cannot read",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runDeploymentIsolationCheck(tc.write(t), realRenderUnit, io.Discard)
			if err == nil {
				t.Fatalf("runDeploymentIsolationCheck = nil, want an error mentioning %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("runDeploymentIsolationCheck = %q, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// TestDeploymentIsolationCheckAgainstTheRealFile is the guard run where it will actually run. A fixture
// proves the comparison; this proves the default path is the file that exists and that the file this
// repository publishes satisfies its own boundary.
func TestDeploymentIsolationCheckAgainstTheRealFile(t *testing.T) {
	if err := runDeploymentIsolationCheck(
		filepath.Join("..", "..", "compose.yaml"), realRenderUnit, io.Discard); err != nil {
		t.Errorf("the committed compose file does not satisfy the portal's own isolation: %v", err)
	}
}

// portalPlus builds a compose file whose portal service carries the legitimate four volumes plus the
// given extra lines at service level, and whose peart service pins the evidence unless told not to.
func portalPlus(t *testing.T, serviceExtra, trailing string, pinEvidence bool) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("services:\n  peart-portal:\n    image: example\n    volumes:\n")
	for _, e := range theLegitimateFour {
		b.WriteString("      " + e + "\n")
	}
	b.WriteString(serviceExtra)
	b.WriteString("  peart:\n    image: example\n    volumes:\n      - data:/var/lib/peart\n")
	if pinEvidence {
		b.WriteString("      - evidence:/var/lib/peart/evidence\n")
	}
	b.WriteString(validRenderService)
	b.WriteString(trailing)
	return writeTemp(t, "compose.yaml", b.String())
}

// TestTheEvidenceIsPinnedByTheInternalService is the hole the predecessor left open: the portal's own
// mounts are unchanged and correct, and the boundary is gone anyway because the one line that keeps
// the evidence out of the data volume was deleted from the other service.
func TestTheEvidenceIsPinnedByTheInternalService(t *testing.T) {
	err := runDeploymentIsolationCheck(portalPlus(t, "", "", false), realRenderUnit, io.Discard)
	if err == nil {
		t.Fatal("the peart service does not pin the evidence volume and the check passed: the portal" +
			" mounts the data volume read-write at the directory above, so original evidence now lands" +
			" inside what the internet-facing process reads")
	}
	for _, want := range []string{`"peart" service`, `"evidence" volume`, evidenceDir} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the failure does not mention %q, so it does not say what to put back:\n%v", want, err)
		}
	}
}

// TestPinningElsewhereIsNotPinning keeps the comparison honest: the volume mounted at some other path
// does not keep it out of the data volume.
func TestPinningElsewhereIsNotPinning(t *testing.T) {
	path := writeTemp(t, "compose.yaml",
		"services:\n  peart-portal:\n    image: example\n    volumes:\n      - data:/var/lib/peart\n"+
			"  peart:\n    image: example\n    volumes:\n      - evidence:/mnt/elsewhere\n")
	if err := runDeploymentIsolationCheck(path, realRenderUnit, io.Discard); err == nil {
		t.Error("the evidence volume mounted somewhere other than the evidence directory counted as" +
			" pinning it, which leaves the directory inside the data volume the portal reads")
	}
}

// TestPinningSurvivesADirtyPath is the other side of that: the same path written differently is the
// same path, cleaned before comparing, exactly as the boundary check does it.
func TestPinningSurvivesADirtyPath(t *testing.T) {
	path := writeTemp(t, "compose.yaml",
		"services:\n  peart-portal:\n    image: example\n    volumes:\n      - data:/var/lib/peart\n"+
			"  peart:\n    image: example\n    volumes:\n      - evidence:/var/lib/peart/./reports/../evidence\n"+
			validRenderService)
	if err := runDeploymentIsolationCheck(path, realRenderUnit, io.Discard); err != nil {
		t.Errorf("the evidence volume is pinned at the evidence directory, spelled the long way round,"+
			" and the check refused it: %v", err)
	}
}

// TestUnmodelledWaysInAreRefused is the second hole: volumes is not the only door, and a key this
// check does not read is a reason to refuse rather than to skip. Each one fails naming itself, so the
// person reading the red knows which door opened.
func TestUnmodelledWaysInAreRefused(t *testing.T) {
	cases := []struct {
		name         string
		serviceExtra string
		trailing     string
		want         string
	}{
		{
			name:         "secrets",
			serviceExtra: "    secrets:\n      - master_key\n",
			trailing:     "secrets:\n  master_key:\n    file: ./secrets/master.key\n",
			want:         "declares secrets",
		},
		{
			name:         "configs",
			serviceExtra: "    configs:\n      - tuning\n",
			trailing:     "configs:\n  tuning:\n    file: ./config.yaml\n",
			want:         "declares configs",
		},
		{
			name:         "volumes_from",
			serviceExtra: "    volumes_from:\n      - peart\n",
			want:         "declares volumes_from",
		},
		{
			name:         "extends",
			serviceExtra: "    extends:\n      service: peart\n",
			want:         "declares extends",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runDeploymentIsolationCheck(portalPlus(t, tc.serviceExtra, tc.trailing, true), realRenderUnit, io.Discard)
			if err == nil {
				t.Fatalf("the portal service declares %s and the check passed: that key puts content in"+
					" the container by a route this check does not read", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the failure does not name the key (%q):\n%v", tc.want, err)
			}
		})
	}
}

// TestIncludeIsRefused covers the file-level door: a service this check believes it read whole may be
// assembled in a file it never opened.
func TestIncludeIsRefused(t *testing.T) {
	path := writeTemp(t, "compose.yaml",
		"include:\n  - ./compose.extra.yaml\nservices:\n  peart-portal:\n    image: example\n"+
			"    volumes:\n      - data:/var/lib/peart\n  peart:\n    image: example\n"+
			"    volumes:\n      - evidence:/var/lib/peart/evidence\n")
	err := runDeploymentIsolationCheck(path, realRenderUnit, io.Discard)
	if err == nil {
		t.Fatal("the file declares include and the check passed, having read only what is in front of it")
	}
	if !strings.Contains(err.Error(), "declares include") {
		t.Errorf("the failure does not name include:\n%v", err)
	}
}

// TestTheInternalServiceIsAlsoFailClosed is the counterpart of the portal's own absence: the other end
// of the boundary going missing cannot be silence.
func TestTheInternalServiceIsAlsoFailClosed(t *testing.T) {
	path := writeTemp(t, "compose.yaml",
		"services:\n  peart-portal:\n    image: example\n    volumes:\n      - data:/var/lib/peart\n")
	err := runDeploymentIsolationCheck(path, realRenderUnit, io.Discard)
	if err == nil {
		t.Fatal("the peart service is not in the file and the check passed")
	}
	if !strings.Contains(err.Error(), `declares no "peart" service`) {
		t.Errorf("the failure does not name the missing service:\n%v", err)
	}
}

// TestThePortalsOwnProblemsComeFirst pins the order of the two halves. A portal mounting the evidence
// AND a peart service that does not pin it is one file with two faults, and the one to report is the
// portal's own: it is the subject, and the other is the supporting condition.
func TestThePortalsOwnProblemsComeFirst(t *testing.T) {
	path := writeTemp(t, "compose.yaml",
		"services:\n  peart-portal:\n    image: example\n    volumes:\n"+
			"      - evidence:/var/lib/peart/evidence\n  peart:\n    image: example\n"+
			"    volumes:\n      - data:/var/lib/peart\n")
	err := runDeploymentIsolationCheck(path, realRenderUnit, io.Discard)
	if err == nil {
		t.Fatal("a portal mounting the evidence volume passed")
	}
	if !strings.Contains(err.Error(), "its source is the evidence volume") {
		t.Errorf("the portal's own mount was not what the failure reported:\n%v", err)
	}
}

// jobFixture builds a compose file whose portal and peart services are both correct, and whose
// peart-render service carries exactly the given lines, so each case below varies only the job mount.
func jobFixture(t *testing.T, renderService string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("services:\n  peart-portal:\n    image: example\n    volumes:\n")
	for _, e := range theLegitimateFour {
		b.WriteString("      " + e + "\n")
	}
	b.WriteString("  peart:\n    image: example\n    volumes:\n")
	b.WriteString("      - evidence:/var/lib/peart/evidence\n      - work:/work\n")
	b.WriteString(renderService)
	return writeTemp(t, "compose.yaml", b.String())
}

// TestTheJobMountIsReadOnlyInCompose is the boundary the two installations disagreed on: the unit
// declares ReadOnlyPaths for the job directory and the compose file mounted the same volume writable.
//
// The long-syntax cases are why this reads YAML and not text. A grep for "work:/work:ro" approves
// `type/source/target` with read_only absent without ever looking at it, and that spelling is the one
// a reader would reach for when the mount grows an option.
func TestTheJobMountIsReadOnlyInCompose(t *testing.T) {
	cases := []struct {
		name    string
		render  string
		wantErr string
	}{
		{
			name:   "short syntax, read-only",
			render: "  peart-render:\n    image: example\n    volumes:\n      - work:/work:ro\n",
		},
		{
			name:   "short syntax, read-only with another option",
			render: "  peart-render:\n    image: example\n    volumes:\n      - work:/work:ro,z\n",
		},
		{
			name:    "short syntax, writable",
			render:  "  peart-render:\n    image: example\n    volumes:\n      - work:/work\n",
			wantErr: "mounts the \"work\" volume writable",
		},
		{
			name:    "short syntax, explicitly read-write",
			render:  "  peart-render:\n    image: example\n    volumes:\n      - work:/work:rw\n",
			wantErr: "mounts the \"work\" volume writable",
		},
		{
			name: "long syntax, read_only true",
			render: "  peart-render:\n    image: example\n    volumes:\n" +
				"      - type: volume\n        source: work\n        target: /work\n        read_only: true\n",
		},
		{
			name: "long syntax, read_only false",
			render: "  peart-render:\n    image: example\n    volumes:\n" +
				"      - type: volume\n        source: work\n        target: /work\n        read_only: false\n",
			wantErr: "mounts the \"work\" volume writable",
		},
		{
			// The spelling a textual check is most likely to wave through: nothing to grep for.
			name: "long syntax, read_only absent",
			render: "  peart-render:\n    image: example\n    volumes:\n" +
				"      - type: volume\n        source: work\n        target: /work\n",
			wantErr: "mounts the \"work\" volume writable",
		},
		{
			name:    "the service mounts no job volume at all",
			render:  "  peart-render:\n    image: example\n    volumes:\n      - ./other:/elsewhere:ro\n",
			wantErr: "mounts no \"work\" volume",
		},
		{
			name:    "the service is not in the file",
			render:  "",
			wantErr: `declares no "peart-render" service`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runDeploymentIsolationCheck(jobFixture(t, tc.render), realRenderUnit, io.Discard)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("runDeploymentIsolationCheck = %v, want no error", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("runDeploymentIsolationCheck = nil, want an error mentioning %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("runDeploymentIsolationCheck = %q, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// TestTheUnitEndOfTheJobBoundary covers the other end. Judging only the compose file would leave the
// asymmetry pointing the other way: somebody removes the directive believing the container already
// covers it, and the bare-metal install goes back to a writable job directory in silence.
func TestTheUnitEndOfTheJobBoundary(t *testing.T) {
	good := jobFixture(t, "  peart-render:\n    image: example\n    volumes:\n      - work:/work:ro\n")

	cases := []struct {
		name    string
		unit    string
		wantErr string
	}{
		{
			name: "the directive is there",
			unit: "[Service]\nProtectSystem=strict\n" + jobReadOnlyDirective + "\nMemoryMax=1G\n",
		},
		{
			name:    "the directive is gone",
			unit:    "[Service]\nProtectSystem=strict\nMemoryMax=1G\n",
			wantErr: "declares no " + jobReadOnlyDirective,
		},
		{
			// A comment is not a declaration, which is the whole lesson of the comments this task
			// rewrote: three of them claimed the sidecar writes the job directory.
			name:    "only a comment mentions it",
			unit:    "[Service]\n# " + jobReadOnlyDirective + " used to be here\nMemoryMax=1G\n",
			wantErr: "declares no " + jobReadOnlyDirective,
		},
		{
			name:    "a different path is read-only",
			unit:    "[Service]\nReadOnlyPaths=/var/lib/peart/reports\n",
			wantErr: "declares no " + jobReadOnlyDirective,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			unit := writeTemp(t, "peart-render.service", tc.unit)
			err := runDeploymentIsolationCheck(good, unit, io.Discard)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("runDeploymentIsolationCheck = %v, want no error", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("runDeploymentIsolationCheck = nil, want an error mentioning %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("runDeploymentIsolationCheck = %q, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// TestTheUnitFileIsFailClosed keeps the missing unit from being read as agreement.
func TestTheUnitFileIsFailClosed(t *testing.T) {
	good := jobFixture(t, "  peart-render:\n    image: example\n    volumes:\n      - work:/work:ro\n")
	err := runDeploymentIsolationCheck(good, filepath.Join(t.TempDir(), "absent.service"), io.Discard)
	if err == nil {
		t.Fatal("the unit is not there and the check passed")
	}
	if !strings.Contains(err.Error(), "is missing") {
		t.Errorf("the failure does not say the unit is missing:\n%v", err)
	}
}

// TestTheCommittedUnitAndComposeAgree is the pair run where they will actually run: the real file and
// the real unit, which is the half no fixture can stand in for.
func TestTheCommittedUnitAndComposeAgree(t *testing.T) {
	err := runDeploymentIsolationCheck(
		filepath.Join("..", "..", "compose.yaml"), realRenderUnit, io.Discard)
	if err != nil {
		t.Errorf("the committed deployment artefacts disagree about the job directory: %v", err)
	}
}

// threeServiceFixture builds a compose file in which all three services the check reads are correct,
// then injects extra service-level lines into the one named. Flow style for the injected values, so a
// top-level secrets or configs block is not needed: this check asks whether the key is declared on the
// service, never what it points at.
func threeServiceFixture(t *testing.T, service, extra string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("services:\n")

	write := func(name, body string) {
		b.WriteString("  " + name + ":\n    image: example\n")
		if name == service {
			b.WriteString(extra)
		}
		b.WriteString(body)
	}
	portal := "    volumes:\n"
	for _, e := range theLegitimateFour {
		portal += "      " + e + "\n"
	}
	write("peart-portal", portal)
	write("peart", "    volumes:\n      - evidence:/var/lib/peart/evidence\n      - work:/work\n")
	write("peart-render", "    volumes:\n      - work:/work:ro\n")
	return writeTemp(t, "compose.yaml", b.String())
}

// unmodelledKeyLines is the four doors, each written as one service-level key.
var unmodelledKeyLines = map[string]string{
	"secrets":      "    secrets: [master_key]\n",
	"configs":      "    configs: [tuning]\n",
	"volumes_from": "    volumes_from: [peart]\n",
	"extends":      "    extends: {service: peart}\n",
}

// TestEveryServiceRefusesEveryUnmodelledKey is the rule applied where the check actually draws
// conclusions, which is three services and not one.
//
// The case that is not hypothetical is volumes_from on peart-render: with the read-only entry left in
// place, the volumes loop finds it and returns satisfied while the imported writable job mount goes
// unread. Measured green before this change, which is what made it worth closing.
//
// Each failure has to name the service as well as the key: twelve ways in, and a red that says only
// which key leaves the reader to find out where.
func TestEveryServiceRefusesEveryUnmodelledKey(t *testing.T) {
	for _, service := range []string{composePortalService, composeInternalService, composeRenderService} {
		for key, line := range unmodelledKeyLines {
			t.Run(service+"/"+key, func(t *testing.T) {
				err := runDeploymentIsolationCheck(
					threeServiceFixture(t, service, line), realRenderUnit, io.Discard)
				if err == nil {
					t.Fatalf("the %q service declares %s and the check passed", service, key)
				}
				if !strings.Contains(err.Error(), key) {
					t.Errorf("the failure does not name the key %q:\n%v", key, err)
				}
				if !strings.Contains(err.Error(), service) {
					t.Errorf("the failure does not name the service %q, so the red says which door"+
						" opened and not where:\n%v", service, err)
				}
			})
		}
	}
}

// TestTheThreeServiceFixtureIsOtherwiseClean is what keeps the twelve cases above honest: with nothing
// injected, the same builder passes. Without this, a fixture broken in some unrelated way would make
// all twelve pass for the wrong reason.
func TestTheThreeServiceFixtureIsOtherwiseClean(t *testing.T) {
	if err := runDeploymentIsolationCheck(
		threeServiceFixture(t, "", ""), realRenderUnit, io.Discard); err != nil {
		t.Fatalf("the fixture with no key injected does not pass, so the twelve cases above prove"+
			" nothing about the keys: %v", err)
	}
}

// TestAnOverrideFileIsRefused covers the door with no key to refuse: Compose merges these four into the
// project because they exist, with no flag and nothing in the compose file pointing at them.
func TestAnOverrideFileIsRefused(t *testing.T) {
	for _, name := range overrideNames {
		t.Run(name, func(t *testing.T) {
			composePath := threeServiceFixture(t, "", "")
			override := filepath.Join(filepath.Dir(composePath), name)
			if err := os.WriteFile(override, []byte("services:\n  peart-render:\n    volumes:\n"+
				"      - evidence:/var/lib/peart/evidence\n"), 0o600); err != nil {
				t.Fatalf("write the override: %v", err)
			}
			err := runDeploymentIsolationCheck(composePath, realRenderUnit, io.Discard)
			if err == nil {
				t.Fatalf("%s sits beside the compose file and the check passed, having read a project"+
					" that is not the one Compose would assemble", name)
			}
			if !strings.Contains(err.Error(), name) {
				t.Errorf("the failure does not name the file it found:\n%v", err)
			}
		})
	}
}

// TestTheDirectoryLookedAtIsTheComposeFilesOwn pins the direction that makes the filesystem check
// usable at all. The repository has no override file, and a temporary directory that does must not be
// judged by the repository's absence of one, nor the repository by a test's leftovers.
func TestTheDirectoryLookedAtIsTheComposeFilesOwn(t *testing.T) {
	// An override in a directory that is not the compose file's own is not this file's business.
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, overrideNames[0]), []byte("services: {}\n"),
		0o600); err != nil {
		t.Fatalf("write the override: %v", err)
	}
	if err := runDeploymentIsolationCheck(
		threeServiceFixture(t, "", ""), realRenderUnit, io.Discard); err != nil {
		t.Errorf("an override in an unrelated directory failed the check: %v", err)
	}

	// And the committed tree, which has none of the four, passes.
	if err := runDeploymentIsolationCheck(
		filepath.Join("..", "..", "compose.yaml"), realRenderUnit, io.Discard); err != nil {
		t.Errorf("the committed compose file was refused: %v", err)
	}
}
