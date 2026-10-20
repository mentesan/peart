// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// govulncheckStream builds the shape govulncheck -format json really emits: a stream of bare JSON
// objects, config first, then one finding per depth reached. The depths matter and are the whole
// subject of this check, so they are written out rather than hidden behind a helper that takes a
// boolean: symbolTrace is what "your code is affected" means, packageTrace is an import, and
// moduleTrace is a requirement in go.mod.
func govulncheckStream(parts ...string) string {
	return `{"config":{"scanner_name":"govulncheck","scanner_version":"v1.8.0"}}` + "\n" +
		strings.Join(parts, "\n")
}

func symbolTrace(osv string) string {
	return `{"finding":{"osv":"` + osv + `","trace":[{"module":"github.com/x/y","package":"y",` +
		`"function":"WriteToBuffer"},{"module":"example.com/app","package":"app","function":"Run"}]}}`
}

func packageTrace(osv string) string {
	return `{"finding":{"osv":"` + osv + `","trace":[{"module":"github.com/x/y","package":"y"}]}}`
}

func moduleTrace(osv string) string {
	return `{"finding":{"osv":"` + osv + `","trace":[{"module":"github.com/x/y"}]}}`
}

func mustDate(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.ParseInLocation(vulnExceptionDate, s, time.UTC)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return d
}

// TestVulnExceptionCheckVerdict is the gate's whole decision table: the one way it passes and the
// three ways it fails, plus the depths that must not count as affected at all.
func TestVulnExceptionCheckVerdict(t *testing.T) {
	cases := []struct {
		name       string
		stream     string
		exceptions string
		today      string
		wantErr    bool
		wantText   []string
	}{
		{
			name:       "an affected finding excused and still in date passes",
			stream:     govulncheckStream(symbolTrace("GO-2026-6684")),
			exceptions: "GO-2026-6684\t2026-11-30\tunreachable: no password is ever set\n",
			today:      "2026-10-20",
			wantText:   []string{"GO-2026-6684 until 2026-11-30", "41 day(s) left", "no password is ever set"},
		},
		{
			name:       "nothing affected and nothing declared passes",
			stream:     govulncheckStream(packageTrace("GO-2026-6685"), moduleTrace("GO-2026-5932")),
			exceptions: "",
			today:      "2026-10-20",
			wantText:   []string{"no finding reaches this code"},
		},
		{
			name:       "an exception one day past its date fails naming the id and the date",
			stream:     govulncheckStream(symbolTrace("GO-2026-6684")),
			exceptions: "GO-2026-6684\t2026-11-30\tunreachable: no password is ever set\n",
			today:      "2026-12-01",
			wantErr:    true,
			wantText:   []string{"exception expired", "GO-2026-6684 expired on 2026-11-30"},
		},
		{
			name:       "an exception on its own expiry date still passes",
			stream:     govulncheckStream(symbolTrace("GO-2026-6684")),
			exceptions: "GO-2026-6684\t2026-11-30\tunreachable: no password is ever set\n",
			today:      "2026-11-30",
			wantText:   []string{"0 day(s) left"},
		},
		{
			name:       "an exception for a finding govulncheck no longer reports fails",
			stream:     govulncheckStream(symbolTrace("GO-2026-6684")),
			exceptions: "GO-2026-6684\t2026-11-30\tstill reached\nGO-2026-9999\t2026-11-30\tgone\n",
			today:      "2026-10-20",
			wantErr:    true,
			wantText:   []string{"no longer reports", "GO-2026-9999"},
		},
		{
			name:       "an affected finding nobody declared fails, as it always did",
			stream:     govulncheckStream(symbolTrace("GO-2026-6684"), symbolTrace("GO-2026-6688")),
			exceptions: "GO-2026-6684\t2026-11-30\tunreachable\n",
			today:      "2026-10-20",
			wantErr:    true,
			wantText:   []string{"not excused", "GO-2026-6688"},
		},
		{
			name:       "an expired exception is reported once, by its date, not twice",
			stream:     govulncheckStream(symbolTrace("GO-2026-6684")),
			exceptions: "GO-2026-6684\t2026-01-01\tstale\n",
			today:      "2026-10-20",
			wantErr:    true,
			wantText:   []string{"exception expired"},
		},
		{
			name:       "a package-level finding is not affected and needs no exception",
			stream:     govulncheckStream(packageTrace("GO-2026-6685")),
			exceptions: "",
			today:      "2026-10-20",
			wantText:   []string{"no finding reaches this code"},
		},
		{
			name:       "comments and blank lines are not exceptions",
			stream:     govulncheckStream(packageTrace("GO-2026-6685")),
			exceptions: "# a header\n\n   # indented comment\n",
			today:      "2026-10-20",
			wantText:   []string{"no finding reaches this code"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			jsonPath := filepath.Join(dir, "gv.json")
			if err := os.WriteFile(jsonPath, []byte(tc.stream), 0o600); err != nil {
				t.Fatalf("write stream: %v", err)
			}
			excPath := filepath.Join(dir, "exceptions")
			if err := os.WriteFile(excPath, []byte(tc.exceptions), 0o600); err != nil {
				t.Fatalf("write exceptions: %v", err)
			}
			var out strings.Builder
			err := runVulnExceptionCheck(jsonPath, excPath, mustDate(t, tc.today), &out)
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

// TestVulnExceptionCheckRefusesWhatItCannotRead covers the fail-closed directions. Each of these
// would otherwise decode into "no findings", which reads as green and is the one outcome a
// vulnerability gate must never produce by accident.
func TestVulnExceptionCheckRefusesWhatItCannotRead(t *testing.T) {
	cases := []struct {
		name       string
		stream     string
		exceptions string
		wantText   string
	}{
		{
			name:     "a stream with no config object is not a scan",
			stream:   symbolTrace("GO-2026-6684"),
			wantText: "no config object",
		},
		{
			name:     "an empty file is not a scan",
			stream:   "",
			wantText: "no config object",
		},
		{
			name:     "a truncated stream is an error, not an empty result",
			stream:   `{"config":{"scanner_name":"govulncheck"}}` + "\n" + `{"finding":{"osv":"GO-1`,
			wantText: "parse govulncheck output",
		},
		{
			name:       "a line without a reason is refused",
			stream:     govulncheckStream(packageTrace("GO-2026-6685")),
			exceptions: "GO-2026-6684\t2026-11-30\n",
			wantText:   "want '<GO-id> <YYYY-MM-DD> <reason>'",
		},
		{
			name:       "a line whose date is not a date is refused",
			stream:     govulncheckStream(packageTrace("GO-2026-6685")),
			exceptions: "GO-2026-6684\tnovember\tunreachable\n",
			wantText:   "is not a 2006-01-02 date",
		},
		{
			name:       "a line whose id is not a GO identifier is refused",
			stream:     govulncheckStream(packageTrace("GO-2026-6685")),
			exceptions: "CVE-2026-107214\t2026-11-30\tunreachable\n",
			wantText:   "is not a GO- identifier",
		},
		{
			name:       "the same id declared twice is refused",
			stream:     govulncheckStream(symbolTrace("GO-2026-6684")),
			exceptions: "GO-2026-6684\t2026-11-30\tone\nGO-2026-6684\t2026-12-31\ttwo\n",
			wantText:   "declared twice, first at line 1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			jsonPath := filepath.Join(dir, "gv.json")
			if err := os.WriteFile(jsonPath, []byte(tc.stream), 0o600); err != nil {
				t.Fatalf("write stream: %v", err)
			}
			excPath := filepath.Join(dir, "exceptions")
			if err := os.WriteFile(excPath, []byte(tc.exceptions), 0o600); err != nil {
				t.Fatalf("write exceptions: %v", err)
			}
			var out strings.Builder
			err := runVulnExceptionCheck(jsonPath, excPath, mustDate(t, "2026-10-20"), &out)
			if err == nil {
				t.Fatalf("want a refusal, got none; stdout = %q", out.String())
			}
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("refusal does not mention %q: %v", tc.wantText, err)
			}
		})
	}
}

// TestVulnExceptionCheckWithoutAnExceptionsFile pins the one absence that is allowed to be quiet:
// no file is no exceptions, which leaves every affected finding to fail through the undeclared
// branch. The file disappearing can only make the gate stricter, never looser.
func TestVulnExceptionCheckWithoutAnExceptionsFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nothing-here")

	clean := writeTemp(t, "clean.json", govulncheckStream(packageTrace("GO-2026-6685")))
	var out strings.Builder
	if err := runVulnExceptionCheck(clean, missing, mustDate(t, "2026-10-20"), &out); err != nil {
		t.Errorf("a clean scan with no exceptions file should pass: %v", err)
	}

	affected := writeTemp(t, "affected.json", govulncheckStream(symbolTrace("GO-2026-6684")))
	out.Reset()
	err := runVulnExceptionCheck(affected, missing, mustDate(t, "2026-10-20"), &out)
	if err == nil {
		t.Fatal("an affected finding with no exceptions file must fail")
	}
	if !strings.Contains(err.Error(), "GO-2026-6684") {
		t.Errorf("refusal does not name the finding: %v", err)
	}
}

// TestVulnExceptionCheckRequiresTheScan guards the flag itself: without -json there is nothing to
// judge, and defaulting to "no findings" would be a gate that passes when it was never wired up.
func TestVulnExceptionCheckRequiresTheScan(t *testing.T) {
	var out strings.Builder
	err := runVulnExceptionCheck("", ".govulncheck-exceptions", mustDate(t, "2026-10-20"), &out)
	if err == nil || !strings.Contains(err.Error(), "-json is required") {
		t.Fatalf("want the missing-scan refusal, got %v", err)
	}
}

// TestVulnTodayDefaultsToUTCMidnight pins that expiry is judged by date and not by instant: an
// exception expiring today must survive the whole of today, in any timezone the developer sits in.
func TestVulnTodayDefaultsToUTCMidnight(t *testing.T) {
	got, err := vulnToday("")
	if err != nil {
		t.Fatalf("vulnToday: %v", err)
	}
	if got.Location() != time.UTC {
		t.Errorf("location = %v, want UTC", got.Location())
	}
	if h, m, s := got.Clock(); h != 0 || m != 0 || s != 0 {
		t.Errorf("clock = %02d:%02d:%02d, want midnight", h, m, s)
	}
	if _, err := vulnToday("not-a-date"); err == nil {
		t.Error("vulnToday accepted a value that is not a date")
	}
}

// TestRepositoryExceptionsFileParses reads the real file, because a syntax error in it would
// otherwise only surface the next time somebody runs the gate, and the reason field is the part
// this task exists to protect: an empty or missing one is refused at parse time.
func TestRepositoryExceptionsFileParses(t *testing.T) {
	declared, err := vulnReadExceptions(filepath.Join("..", "..", vulnExceptionsDefault))
	if err != nil {
		t.Fatalf("the repository's own exceptions file does not parse: %v", err)
	}
	for _, e := range declared {
		if len(e.reason) < 40 {
			t.Errorf("%s has a %d-character reason, which is too short to be anchored in anything: %q",
				e.id, len(e.reason), e.reason)
		}
	}
}
