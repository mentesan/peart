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
