// SPDX-License-Identifier: AGPL-3.0-only

package domain

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// enumParseCase is one row of the table every Parse/Valid pair is tested against.
type enumParseCase struct {
	input   string
	wantErr bool
}

func TestParseSeverity(t *testing.T) {
	cases := []enumParseCase{
		{"critical", false}, {"high", false}, {"medium", false}, {"low", false}, {"info", false},
		{"", true}, {"Critical", true}, {"catastrophic", true}, {" critical", true},
	}
	for _, c := range cases {
		v, err := ParseSeverity(c.input)
		if c.wantErr {
			if err == nil {
				t.Errorf("ParseSeverity(%q) = %q, nil, want error", c.input, v)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseSeverity(%q) = _, %v, want no error", c.input, err)
			continue
		}
		if !v.Valid() {
			t.Errorf("ParseSeverity(%q) = %q, which reports Valid() == false", c.input, v)
		}
	}
}

func TestSeverityRankOrdersByGravityNotAlphabet(t *testing.T) {
	// Alphabetical order would read critical, high, info, low, medium: wrong on every axis except
	// the first. Gravity order is critical, high, medium, low, info.
	want := []Severity{SeverityCritical, SeverityHigh, SeverityMedium, SeverityLow, SeverityInfo}

	got := []Severity{SeverityInfo, SeverityLow, SeverityCritical, SeverityMedium, SeverityHigh}
	sort.Slice(got, func(i, j int) bool { return got[i].Less(got[j]) })

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sorted order = %v, want %v", got, want)
		}
	}
}

func TestSeverityRankInvalidValueSortsLast(t *testing.T) {
	invalid := Severity("catastrophic")
	if invalid.Rank() <= SeverityInfo.Rank() {
		t.Errorf("invalid severity ranks %d, want past SeverityInfo's %d",
			invalid.Rank(), SeverityInfo.Rank())
	}
}

func TestParseFindingClass(t *testing.T) {
	cases := []enumParseCase{
		{"vulnerability", false}, {"observation", false}, {"defect", false},
		{"", true}, {"bug", true},
	}
	for _, c := range cases {
		v, err := ParseFindingClass(c.input)
		if c.wantErr != (err != nil) {
			t.Errorf("ParseFindingClass(%q) = %q, %v", c.input, v, err)
		}
	}
}

func TestParseVerificationStatus(t *testing.T) {
	cases := []enumParseCase{
		{"open", false}, {"partially_fixed", false}, {"fixed", false}, {"reopened", false},
		{"", true}, {"closed", true},
	}
	for _, c := range cases {
		v, err := ParseVerificationStatus(c.input)
		if c.wantErr != (err != nil) {
			t.Errorf("ParseVerificationStatus(%q) = %q, %v", c.input, v, err)
		}
	}
}

func TestParseDisposition(t *testing.T) {
	cases := []enumParseCase{
		{"none", false}, {"risk_accepted", false}, {"false_positive", false}, {"out_of_scope", false},
		{"", true}, {"accepted", true},
	}
	for _, c := range cases {
		v, err := ParseDisposition(c.input)
		if c.wantErr != (err != nil) {
			t.Errorf("ParseDisposition(%q) = %q, %v", c.input, v, err)
		}
	}
}

func TestParsePublicationState(t *testing.T) {
	cases := []enumParseCase{
		{"draft", false}, {"published", false}, {"published_with_pending_changes", false},
		{"", true}, {"edicao_pendente", true},
	}
	for _, c := range cases {
		v, err := ParsePublicationState(c.input)
		if c.wantErr != (err != nil) {
			t.Errorf("ParsePublicationState(%q) = %q, %v", c.input, v, err)
		}
	}
}

func TestParseCoverageStatus(t *testing.T) {
	cases := []enumParseCase{
		{"tested_no_finding", false}, {"tested_with_finding", false},
		{"not_tested", false}, {"not_applicable", false},
		{"", true}, {"skipped", true},
	}
	for _, c := range cases {
		v, err := ParseCoverageStatus(c.input)
		if c.wantErr != (err != nil) {
			t.Errorf("ParseCoverageStatus(%q) = %q, %v", c.input, v, err)
		}
	}
}

func TestParseAssetKind(t *testing.T) {
	cases := []enumParseCase{
		{"web_app", false}, {"api", false}, {"mobile_app", false}, {"network", false},
		{"cloud", false}, {"desktop_app", false}, {"iot", false}, {"other", false},
		{"", true}, {"firmware", true},
	}
	for _, c := range cases {
		v, err := ParseAssetKind(c.input)
		if c.wantErr != (err != nil) {
			t.Errorf("ParseAssetKind(%q) = %q, %v", c.input, v, err)
		}
	}
}

func TestParseTestType(t *testing.T) {
	cases := []enumParseCase{
		{"black_box", false}, {"gray_box", false}, {"white_box", false},
		{"", true}, {"grey_box", true},
	}
	for _, c := range cases {
		v, err := ParseTestType(c.input)
		if c.wantErr != (err != nil) {
			t.Errorf("ParseTestType(%q) = %q, %v", c.input, v, err)
		}
	}
}

func TestParseRetestResult(t *testing.T) {
	cases := []enumParseCase{
		{"effective", false}, {"partially_effective", false}, {"ineffective", false},
		{"", true}, {"fixed", true},
	}
	for _, c := range cases {
		v, err := ParseRetestResult(c.input)
		if c.wantErr != (err != nil) {
			t.Errorf("ParseRetestResult(%q) = %q, %v", c.input, v, err)
		}
	}
}

func TestParseEngagementStatus(t *testing.T) {
	cases := []enumParseCase{
		{"planning", false}, {"in_progress", false}, {"reporting", false}, {"closed", false},
		{"", true}, {"draft", true},
	}
	for _, c := range cases {
		v, err := ParseEngagementStatus(c.input)
		if c.wantErr != (err != nil) {
			t.Errorf("ParseEngagementStatus(%q) = %q, %v", c.input, v, err)
		}
	}
}

func TestParseUserRole(t *testing.T) {
	cases := []enumParseCase{
		{"admin", false}, {"pentester", false},
		{"", true}, {"client", true},
	}
	for _, c := range cases {
		v, err := ParseUserRole(c.input)
		if c.wantErr != (err != nil) {
			t.Errorf("ParseUserRole(%q) = %q, %v", c.input, v, err)
		}
	}
}

// TestReportFormatFileExtension is FileExtension's own required proof: reported directly, a
// downloaded kit came out named "report.kit", nothing recognizes that extension, because the
// download handler used to write the format value straight into the filename. Markdown and Kit are
// both plain text on disk (GenerateMarkdown, GenerateKit) and both need ".md" for that reason; PDF
// and XLSX already match their own format value, so they stay that way.
func TestReportFormatFileExtension(t *testing.T) {
	cases := []struct {
		format ReportFormat
		want   string
	}{
		{ReportFormatPDF, "pdf"},
		{ReportFormatXLSX, "xlsx"},
		{ReportFormatMarkdown, "md"},
		{ReportFormatKit, "md"},
	}
	for _, c := range cases {
		if got := c.format.FileExtension(); got != c.want {
			t.Errorf("%q.FileExtension() = %q, want %q", c.format, got, c.want)
		}
	}
}

// TestReportFormatReleasable is Releasable's own required proof: the manual assembly kit is a
// drafting aid for the pentester's own working copy, never one of docs/prd.md section 12's three
// delivered formats, so it is the only one this must refuse.
func TestReportFormatReleasable(t *testing.T) {
	cases := []struct {
		format ReportFormat
		want   bool
	}{
		{ReportFormatPDF, true},
		{ReportFormatMarkdown, true},
		{ReportFormatXLSX, true},
		{ReportFormatKit, false},
	}
	for _, c := range cases {
		if got := c.format.Releasable(); got != c.want {
			t.Errorf("%q.Releasable() = %v, want %v", c.format, got, c.want)
		}
	}
}

// ---------------------------------------------------------------------------------------------
// The test above this line checks that the Go code behaves the way the Go code says it should.
// It cannot catch the failure mode this task exists to prevent: someone edits the CHECK in the
// migration and forgets this file, or the reverse. TestEnumValuesMatchSchema reads the actual
// migration SQL and compares it against the constants above, so that divergence fails a test
// instead of waiting to be found in production. It is I/O, and it belongs in the test binary, not
// in the package the task requires to do none: see the paragraph above imports in this file's
// package, which is unchanged.

const migrationPath = "../../migrations/0001_init.sql"

// checkValues finds the CREATE TABLE block for table, then within it the CHECK (column IN (...))
// clause, and returns the string literals inside it. It scans paren depth by hand instead of
// relying on a single regular expression, because the schema wraps several of these constraints
// across lines and some tables reuse a column name ("status" belongs to both coverage and
// engagement) that a naive whole-file match would conflate.
func checkValues(t *testing.T, sql, table, column string) []string {
	t.Helper()

	tableStart := strings.Index(sql, "CREATE TABLE "+table+" (")
	if tableStart < 0 {
		t.Fatalf("CREATE TABLE %s not found in %s", table, migrationPath)
	}
	tableEnd := strings.Index(sql[tableStart:], "\n) STRICT;")
	if tableEnd < 0 {
		t.Fatalf("end of CREATE TABLE %s not found", table)
	}
	block := sql[tableStart : tableStart+tableEnd]

	checkRe := regexp.MustCompile(`CHECK\s*\(\s*` + regexp.QuoteMeta(column) + `\s+IN\s*\(`)
	loc := checkRe.FindStringIndex(block)
	if loc == nil {
		t.Fatalf("CHECK (%s IN (...)) not found in CREATE TABLE %s", column, table)
	}

	// loc[1] is just past the opening "(" of the IN list; walk forward tracking depth to find
	// the matching close, since the list can itself contain nothing but literals and commas but
	// the enclosing CHECK(...) adds one more level we must not stop at.
	depth := 1
	i := loc[1]
	for ; i < len(block) && depth > 0; i++ {
		switch block[i] {
		case '(':
			depth++
		case ')':
			depth--
		}
	}
	list := block[loc[1] : i-1]

	litRe := regexp.MustCompile(`'([^']*)'`)
	var values []string
	for _, m := range litRe.FindAllStringSubmatch(list, -1) {
		values = append(values, m[1])
	}
	if len(values) == 0 {
		t.Fatalf("no string literals found in CHECK (%s IN (...)) for %s", column, table)
	}
	sort.Strings(values)
	return values
}

func assertSchemaMatches(t *testing.T, sql, table, column string, goValues []string) {
	t.Helper()
	want := append([]string(nil), goValues...)
	sort.Strings(want)
	got := checkValues(t, sql, table, column)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("%s.%s CHECK allows %v, internal/domain declares %v", table, column, got, want)
	}
}

func TestEnumValuesMatchSchema(t *testing.T) {
	raw, err := os.ReadFile(migrationPath)
	if err != nil {
		t.Fatalf("read %s: %v", migrationPath, err)
	}
	sql := string(raw)

	assertSchemaMatches(t, sql, "finding", "severity",
		[]string{string(SeverityCritical), string(SeverityHigh), string(SeverityMedium),
			string(SeverityLow), string(SeverityInfo)})

	assertSchemaMatches(t, sql, "finding", "class",
		[]string{string(FindingClassVulnerability), string(FindingClassObservation),
			string(FindingClassDefect)})

	assertSchemaMatches(t, sql, "finding", "verification_status",
		[]string{string(VerificationOpen), string(VerificationPartiallyFixed),
			string(VerificationFixed), string(VerificationReopened)})

	assertSchemaMatches(t, sql, "finding", "disposition",
		[]string{string(DispositionNone), string(DispositionRiskAccepted),
			string(DispositionFalsePositive), string(DispositionOutOfScope)})

	assertSchemaMatches(t, sql, "coverage", "status",
		[]string{string(CoverageTestedNoFinding), string(CoverageTestedWithFinding),
			string(CoverageNotTested), string(CoverageNotApplicable)})

	assertSchemaMatches(t, sql, "asset", "kind",
		[]string{string(AssetKindWebApp), string(AssetKindAPI), string(AssetKindMobileApp),
			string(AssetKindNetwork), string(AssetKindCloud), string(AssetKindDesktopApp),
			string(AssetKindIoT), string(AssetKindOther)})

	assertSchemaMatches(t, sql, "asset", "test_type",
		[]string{string(TestTypeBlackBox), string(TestTypeGrayBox), string(TestTypeWhiteBox)})

	assertSchemaMatches(t, sql, "retest", "result",
		[]string{string(RetestEffective), string(RetestPartiallyEffective),
			string(RetestIneffective)})

	assertSchemaMatches(t, sql, "engagement", "status",
		[]string{string(EngagementPlanning), string(EngagementInProgress),
			string(EngagementReporting), string(EngagementClosed)})

	assertSchemaMatches(t, sql, "user_account", "role",
		[]string{string(UserRoleAdmin), string(UserRolePentester)})

	// PublicationState has no CHECK to compare against; see its type comment. Nothing to assert
	// here beyond what TestParsePublicationState already covers.
}
