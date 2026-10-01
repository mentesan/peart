// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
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
	return writeTemp(t, "compose.yaml", b.String())
}

// theLegitimateFour is what the real file mounts today, including the data volume mounted read-write
// at the directory ABOVE the evidence one. It passing is half of what this check has to get right:
// a guard that fails the file as it stands is a guard nobody keeps.
var theLegitimateFour = []string{
	"- ./config.yaml:/etc/peart/config.yaml:ro",
	"- data:/var/lib/peart",
	"- renditions:/var/lib/peart/renditions:ro",
	"- reports:/var/lib/peart/reports:ro",
}

// TestComposeIsolationCheck covers each way across the boundary, the legitimate mounts that must not
// be mistaken for one, and the ways the check itself could report success having read nothing.
func TestComposeIsolationCheck(t *testing.T) {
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
			err := runComposeIsolationCheck(composeWith(t, tc.entries...), io.Discard)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("runComposeIsolationCheck = %v, want no error", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("runComposeIsolationCheck = nil, want an error mentioning %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("runComposeIsolationCheck = %q, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// TestComposeIsolationCheckFailsClosed covers the four states that stop the check from reading the
// file, each with its own message: the repairs differ, and a check that cannot read its subject must
// never report success.
func TestComposeIsolationCheckFailsClosed(t *testing.T) {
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
			err := runComposeIsolationCheck(tc.write(t), io.Discard)
			if err == nil {
				t.Fatalf("runComposeIsolationCheck = nil, want an error mentioning %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("runComposeIsolationCheck = %q, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// TestComposeIsolationCheckAgainstTheRealFile is the guard run where it will actually run. A fixture
// proves the comparison; this proves the default path is the file that exists and that the file this
// repository publishes satisfies its own boundary.
func TestComposeIsolationCheckAgainstTheRealFile(t *testing.T) {
	if err := runComposeIsolationCheck(filepath.Join("..", "..", "compose.yaml"), io.Discard); err != nil {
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
	b.WriteString(trailing)
	return writeTemp(t, "compose.yaml", b.String())
}

// TestTheEvidenceIsPinnedByTheInternalService is the hole the predecessor left open: the portal's own
// mounts are unchanged and correct, and the boundary is gone anyway because the one line that keeps
// the evidence out of the data volume was deleted from the other service.
func TestTheEvidenceIsPinnedByTheInternalService(t *testing.T) {
	err := runComposeIsolationCheck(portalPlus(t, "", "", false), io.Discard)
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
	if err := runComposeIsolationCheck(path, io.Discard); err == nil {
		t.Error("the evidence volume mounted somewhere other than the evidence directory counted as" +
			" pinning it, which leaves the directory inside the data volume the portal reads")
	}
}

// TestPinningSurvivesADirtyPath is the other side of that: the same path written differently is the
// same path, cleaned before comparing, exactly as the boundary check does it.
func TestPinningSurvivesADirtyPath(t *testing.T) {
	path := writeTemp(t, "compose.yaml",
		"services:\n  peart-portal:\n    image: example\n    volumes:\n      - data:/var/lib/peart\n"+
			"  peart:\n    image: example\n    volumes:\n      - evidence:/var/lib/peart/./reports/../evidence\n")
	if err := runComposeIsolationCheck(path, io.Discard); err != nil {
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
			err := runComposeIsolationCheck(portalPlus(t, tc.serviceExtra, tc.trailing, true), io.Discard)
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
	err := runComposeIsolationCheck(path, io.Discard)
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
	err := runComposeIsolationCheck(path, io.Discard)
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
	err := runComposeIsolationCheck(path, io.Discard)
	if err == nil {
		t.Fatal("a portal mounting the evidence volume passed")
	}
	if !strings.Contains(err.Error(), "its source is the evidence volume") {
		t.Errorf("the portal's own mount was not what the failure reported:\n%v", err)
	}
}
