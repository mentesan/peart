// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pipAuditReport builds the shape `pip-audit -f json` really emits: one object with a dependencies
// list, one entry per pinned distribution, each carrying the advisories against that version. The
// entries are written out instead of hidden behind a helper that takes a boolean, because the
// schema is the subject of the fail-closed half of this check.
func pipAuditJSON(deps ...string) string {
	return `{"dependencies":[` + strings.Join(deps, ",") + `],"fixes":[]}`
}

// pipAuditClean is a distribution with no advisory against it, which is most of the file.
func pipAuditClean(name, version string) string {
	return `{"name":"` + name + `","version":"` + version + `","vulns":[]}`
}

// pipAuditVulnerable is a distribution with one advisory, named and with its fixed versions, which
// is what the undeclared refusal reads to tell the next decision from the last one.
func pipAuditVulnerable(name, version, id string, fixes ...string) string {
	quoted := make([]string, 0, len(fixes))
	for _, f := range fixes {
		quoted = append(quoted, `"`+f+`"`)
	}
	return `{"name":"` + name + `","version":"` + version + `","vulns":[{"id":"` + id +
		`","fix_versions":[` + strings.Join(quoted, ",") + `],"aliases":["CVE-2026-1"]}]}`
}

func mustPipAuditDate(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.ParseInLocation(pipAuditExceptionDate, s, time.UTC)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return d
}

// TestVulnPythonExceptionCheckVerdict is the gate's decision table: the ways it passes and the
// three refusals that depend on comparing findings with declarations. The fourth refusal, unreadable
// input, is its own test below, because it is about the schema rather than about the comparison.
func TestVulnPythonExceptionCheckVerdict(t *testing.T) {
	cases := []struct {
		name       string
		report     string
		exceptions string
		today      string
		wantErr    bool
		wantText   []string
	}{
		{
			name:       "an advisory excused and still in date passes",
			report:     pipAuditJSON(pipAuditVulnerable("weasyprint", "68.0", "PYSEC-2026-3412")),
			exceptions: "PYSEC-2026-3412\t2026-11-30\tno call passes presentational_hints\n",
			today:      "2026-10-20",
			wantText: []string{
				"PYSEC-2026-3412 until 2026-11-30", "41 day(s) left", "presentational_hints",
				"pip-audit read 1 pinned distribution(s)",
			},
		},
		{
			name:       "nothing found and nothing declared passes, naming the scanner and what it read",
			report:     pipAuditJSON(pipAuditClean("weasyprint", "68.0"), pipAuditClean("pillow", "13.0.0")),
			exceptions: "",
			today:      "2026-10-20",
			wantText:   []string{"pip-audit reports no advisory", "2 pinned distribution(s)"},
		},
		{
			name:       "an advisory nobody declared fails, naming where it sits and the fix",
			report:     pipAuditJSON(pipAuditVulnerable("brotli", "1.2.0", "PYSEC-2026-4322", "1.2.1")),
			exceptions: "",
			today:      "2026-10-20",
			wantErr:    true,
			wantText: []string{
				"not excused", "PYSEC-2026-4322", "against brotli 1.2.0", "fixed in 1.2.1",
				".pip-audit-exceptions",
			},
		},
		{
			name:       "an advisory with no published fix says so rather than printing an empty list",
			report:     pipAuditJSON(pipAuditVulnerable("weasyprint", "68.0", "PYSEC-2026-3412")),
			exceptions: "",
			today:      "2026-10-20",
			wantErr:    true,
			wantText:   []string{"PYSEC-2026-3412", "no fixed version is published"},
		},
		{
			name:       "an exception one day past its date fails naming the id and the date",
			report:     pipAuditJSON(pipAuditVulnerable("weasyprint", "68.0", "PYSEC-2026-3412")),
			exceptions: "PYSEC-2026-3412\t2026-11-30\tno call passes presentational_hints\n",
			today:      "2026-12-01",
			wantErr:    true,
			wantText:   []string{"exception expired", "PYSEC-2026-3412 expired on 2026-11-30"},
		},
		{
			name:       "an exception on its own expiry date still passes",
			report:     pipAuditJSON(pipAuditVulnerable("weasyprint", "68.0", "PYSEC-2026-3412")),
			exceptions: "PYSEC-2026-3412\t2026-11-30\tno call passes presentational_hints\n",
			today:      "2026-11-30",
			wantText:   []string{"0 day(s) left"},
		},
		{
			name:       "an exception for an advisory pip-audit no longer reports fails",
			report:     pipAuditJSON(pipAuditVulnerable("weasyprint", "68.0", "PYSEC-2026-3412")),
			exceptions: "PYSEC-2026-3412\t2026-11-30\tstill there\nPYSEC-2026-9999\t2026-11-30\tgone\n",
			today:      "2026-10-20",
			wantErr:    true,
			wantText:   []string{"no longer reports", "PYSEC-2026-9999"},
		},
		{
			name:       "a mistyped id is caught by the same refusal, without guessing the namespace",
			report:     pipAuditJSON(pipAuditVulnerable("weasyprint", "68.0", "PYSEC-2026-3412")),
			exceptions: "PYSEC-2026-3412\t2026-11-30\tstill there\nPYSEC-2026-341\t2026-11-30\ttypo\n",
			today:      "2026-10-20",
			wantErr:    true,
			wantText:   []string{"no longer reports", "PYSEC-2026-341 ", "mistyped"},
		},
		{
			name:       "an expired exception is reported once, by its date, not twice",
			report:     pipAuditJSON(pipAuditVulnerable("weasyprint", "68.0", "PYSEC-2026-3412")),
			exceptions: "PYSEC-2026-3412\t2026-01-01\tstale\n",
			today:      "2026-10-20",
			wantErr:    true,
			wantText:   []string{"exception expired"},
		},
		{
			name: "the same advisory reported against two distributions is one finding, named once",
			report: pipAuditJSON(
				pipAuditVulnerable("weasyprint", "68.0", "PYSEC-2026-3412"),
				pipAuditVulnerable("weasyprint-extra", "1.0", "PYSEC-2026-3412"),
			),
			exceptions: "",
			today:      "2026-10-20",
			wantErr:    true,
			wantText:   []string{"against weasyprint 68.0, weasyprint-extra 1.0"},
		},
		{
			name:       "comments and blank lines are not exceptions",
			report:     pipAuditJSON(pipAuditClean("weasyprint", "68.0")),
			exceptions: "# a header\n\n   # indented comment\n",
			today:      "2026-10-20",
			wantText:   []string{"reports no advisory"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			jsonPath := filepath.Join(dir, "pa.json")
			if err := os.WriteFile(jsonPath, []byte(tc.report), 0o600); err != nil {
				t.Fatalf("write report: %v", err)
			}
			excPath := filepath.Join(dir, "exceptions")
			if err := os.WriteFile(excPath, []byte(tc.exceptions), 0o600); err != nil {
				t.Fatalf("write exceptions: %v", err)
			}
			var out strings.Builder
			err := runVulnPythonExceptionCheck(jsonPath, excPath, mustPipAuditDate(t, tc.today), &out)
			if tc.wantErr && err == nil {
				t.Fatalf("want a refusal, got none; stdout = %q", out.String())
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("want a pass, got refusal: %v", err)
			}
			text := out.String()
			if err != nil {
				text = err.Error()
			}
			for _, want := range tc.wantText {
				if !strings.Contains(text, want) {
					t.Errorf("output does not mention %q:\n%s", want, text)
				}
			}
		})
	}
}

// TestVulnPythonExceptionCheckRefusesWhatItCannotRead is the fourth refusal, and the one the ticket
// that created this gate called the most important part of the contract. pip-audit is deliberately
// unpinned, so its output format can change under a gate that nobody touched. Every case here would
// otherwise decode into "no advisories", which reads as a clean tree.
func TestVulnPythonExceptionCheckRefusesWhatItCannotRead(t *testing.T) {
	cases := []struct {
		name       string
		report     string
		exceptions string
		wantText   string
	}{
		{
			name:     "an empty file is not a scan",
			report:   "",
			wantText: "wrote no output",
		},
		{
			name:     "a truncated document is an error, not an empty result",
			report:   `{"dependencies":[{"name":"weasyprint","vulns":[`,
			wantText: "parse pip-audit output",
		},
		{
			name:     "a document with no dependencies key is a format this check does not read",
			report:   `{"fixes":[]}`,
			wantText: "no dependencies key",
		},
		{
			name:     "an empty dependencies list means nothing was scanned, which is not a clean tree",
			report:   pipAuditJSON(),
			wantText: "examined no distribution",
		},
		{
			name:     "a dependency with no name cannot have its advisories attributed",
			report:   `{"dependencies":[{"version":"68.0","vulns":[]}]}`,
			wantText: "has no name",
		},
		{
			name:     "an advisory with no id can neither be excused nor named",
			report:   `{"dependencies":[{"name":"weasyprint","version":"68.0","vulns":[{"fix_versions":[]}]}]}`,
			wantText: "no id",
		},
		{
			name:     "a second document appended to the first is not the shape this check knows",
			report:   pipAuditJSON(pipAuditClean("weasyprint", "68.0")) + pipAuditJSON(),
			wantText: "more than one JSON document",
		},
		{
			name:       "a line without a reason is refused",
			report:     pipAuditJSON(pipAuditClean("weasyprint", "68.0")),
			exceptions: "PYSEC-2026-3412\t2026-11-30\n",
			wantText:   "want '<id> <YYYY-MM-DD> <reason>'",
		},
		{
			name:       "a line whose date is not a date is refused",
			report:     pipAuditJSON(pipAuditClean("weasyprint", "68.0")),
			exceptions: "PYSEC-2026-3412\tnovember\tunreachable\n",
			wantText:   "is not a 2006-01-02 date",
		},
		{
			name:       "the same id declared twice is refused",
			report:     pipAuditJSON(pipAuditClean("weasyprint", "68.0")),
			exceptions: "PYSEC-2026-3412\t2026-11-30\tone\nPYSEC-2026-3412\t2026-12-30\ttwo\n",
			wantText:   "is declared twice",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			jsonPath := filepath.Join(dir, "pa.json")
			if err := os.WriteFile(jsonPath, []byte(tc.report), 0o600); err != nil {
				t.Fatalf("write report: %v", err)
			}
			excPath := filepath.Join(dir, "exceptions")
			if err := os.WriteFile(excPath, []byte(tc.exceptions), 0o600); err != nil {
				t.Fatalf("write exceptions: %v", err)
			}
			var out strings.Builder
			err := runVulnPythonExceptionCheck(jsonPath, excPath, mustPipAuditDate(t, "2026-10-20"), &out)
			if err == nil {
				t.Fatalf("want a refusal, got none; stdout = %q", out.String())
			}
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("refusal does not mention %q: %v", tc.wantText, err)
			}
		})
	}
}

// TestVulnPythonExceptionCheckWithoutJSONFlagRefuses keeps the one argument error that would
// otherwise read as a scan of nothing.
func TestVulnPythonExceptionCheckWithoutJSONFlagRefuses(t *testing.T) {
	var out strings.Builder
	err := runVulnPythonExceptionCheck("", pipAuditExceptionsDefault, mustPipAuditDate(t, "2026-10-20"), &out)
	if err == nil {
		t.Fatal("want a refusal with no -json, got none")
	}
	if !strings.Contains(err.Error(), "-json is required") {
		t.Errorf("refusal does not name the flag: %v", err)
	}
}
