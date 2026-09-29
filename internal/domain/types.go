// SPDX-License-Identifier: AGPL-3.0-only

package domain

import (
	"errors"
	"fmt"
)

// Severity is the impact rating of a finding. It is independent of FindingClass, which answers
// "what kind of thing is this" while Severity answers "how much does it matter"; see docs/prd.md
// section 4.1. Values match the CHECK on finding.severity in migrations/0001_init.sql.
type Severity string

// The five severities, in the order migrations/0001_init.sql declares them.
const (
	SeverityCritical Severity = "critical"
	SeverityHigh     Severity = "high"
	SeverityMedium   Severity = "medium"
	SeverityLow      Severity = "low"
	SeverityInfo     Severity = "info"
)

// ErrInvalidSeverity means a value is not one of the five severities the schema allows.
var ErrInvalidSeverity = errors.New("domain: invalid severity")

// ParseSeverity converts s to a Severity, refusing anything outside the CHECK constraint on
// finding.severity.
func ParseSeverity(s string) (Severity, error) {
	v := Severity(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidSeverity, s)
	}
	return v, nil
}

// Valid reports whether s is one of the five defined severities.
func (s Severity) Valid() bool {
	switch s {
	case SeverityCritical, SeverityHigh, SeverityMedium, SeverityLow, SeverityInfo:
		return true
	}
	return false
}

// Rank returns s's position in gravity order, lowest number first: Critical is 0, Informative is
// 4. It is the only place that encodes "critical is worse than high"; the master matrix and any
// other severity-ordered listing must sort through this, not through the alphabetical order of
// the underlying string, which would put "critical" ahead of "info" by accident and "high" ahead
// of "critical" on purpose. An invalid Severity ranks past the last valid one, never first, so a
// value that slipped past Valid somewhere else does not silently jump to the top of the matrix.
func (s Severity) Rank() int {
	switch s {
	case SeverityCritical:
		return 0
	case SeverityHigh:
		return 1
	case SeverityMedium:
		return 2
	case SeverityLow:
		return 3
	case SeverityInfo:
		return 4
	default:
		return 5
	}
}

// Less reports whether s is strictly more severe than other. It is the comparison sort.Slice or
// slices.SortFunc needs to order findings by gravity.
func (s Severity) Less(other Severity) bool {
	return s.Rank() < other.Rank()
}

// DefaultRemediationDueDays returns the number of days a finding of severity s is given to remediate
// once delivered, counted from report release, when the pentester has not chosen a different window.
// These are ordinary consultancy SLA windows, not a regulatory requirement; store.CreateFinding uses
// this only when the caller supplies no explicit value, and the pentester can always override it,
// per finding, before or after creation.
func (s Severity) DefaultRemediationDueDays() int {
	switch s {
	case SeverityCritical:
		return 7
	case SeverityHigh:
		return 15
	case SeverityMedium:
		return 30
	case SeverityLow:
		return 60
	case SeverityInfo:
		return 90
	default:
		return 30
	}
}

// FindingClass answers "what kind of thing is this", independent of Severity. Vetor and score
// CVSS are only meaningful for FindingClassVulnerability; see docs/prd.md section 4.1. Values
// match the CHECK on finding.class in migrations/0001_init.sql.
type FindingClass string

const (
	FindingClassVulnerability FindingClass = "vulnerability"
	FindingClassObservation   FindingClass = "observation"
	FindingClassDefect        FindingClass = "defect"
)

// ErrInvalidFindingClass means a value is not one of the three finding classes the schema allows.
var ErrInvalidFindingClass = errors.New("domain: invalid finding class")

// ParseFindingClass converts s to a FindingClass, refusing anything outside the CHECK constraint
// on finding.class.
func ParseFindingClass(s string) (FindingClass, error) {
	v := FindingClass(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidFindingClass, s)
	}
	return v, nil
}

// Valid reports whether c is one of the three defined finding classes.
func (c FindingClass) Valid() bool {
	switch c {
	case FindingClassVulnerability, FindingClassObservation, FindingClassDefect:
		return true
	}
	return false
}

// VerificationStatus is derived from a finding's most recent retest and is never writable
// directly by any interface, API or CLI; the retest service is the only writer. See
// docs/data-model.md section 4.2 for the full derivation rule, including why Reopened depends on
// retest history and not only the latest result. Values match the CHECK on
// finding.verification_status in migrations/0001_init.sql.
type VerificationStatus string

const (
	VerificationOpen           VerificationStatus = "open"
	VerificationPartiallyFixed VerificationStatus = "partially_fixed"
	VerificationFixed          VerificationStatus = "fixed"
	VerificationReopened       VerificationStatus = "reopened"
)

// ErrInvalidVerificationStatus means a value is not one of the four verification states the
// schema allows.
var ErrInvalidVerificationStatus = errors.New("domain: invalid verification status")

// ParseVerificationStatus converts s to a VerificationStatus, refusing anything outside the CHECK
// constraint on finding.verification_status.
func ParseVerificationStatus(s string) (VerificationStatus, error) {
	v := VerificationStatus(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidVerificationStatus, s)
	}
	return v, nil
}

// Valid reports whether v is one of the four defined verification states.
func (v VerificationStatus) Valid() bool {
	switch v {
	case VerificationOpen, VerificationPartiallyFixed, VerificationFixed, VerificationReopened:
		return true
	}
	return false
}

// Disposition is declared by a pentester or admin, independent of VerificationStatus: the two
// axes coexist in any combination, and a finding that is RiskAccepted and later Fixed by accident
// is useful information, not a contradiction. See docs/data-model.md section 4.3. Values match
// the CHECK on finding.disposition in migrations/0001_init.sql.
type Disposition string

const (
	DispositionNone          Disposition = "none"
	DispositionRiskAccepted  Disposition = "risk_accepted"
	DispositionFalsePositive Disposition = "false_positive"
	DispositionOutOfScope    Disposition = "out_of_scope"
)

// ErrInvalidDisposition means a value is not one of the four dispositions the schema allows.
var ErrInvalidDisposition = errors.New("domain: invalid disposition")

// ParseDisposition converts s to a Disposition, refusing anything outside the CHECK constraint on
// finding.disposition.
func ParseDisposition(s string) (Disposition, error) {
	v := Disposition(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidDisposition, s)
	}
	return v, nil
}

// Valid reports whether d is one of the four defined dispositions.
func (d Disposition) Valid() bool {
	switch d {
	case DispositionNone, DispositionRiskAccepted, DispositionFalsePositive, DispositionOutOfScope:
		return true
	}
	return false
}

// PublicationState is derived from finding.published_revision_id and finding.has_pending_changes;
// see docs/data-model.md section 4.1 for the two-column table this collapses. Unlike every other
// type in this file, no CHECK constraint backs it: the state is never itself stored as a string,
// so there is nothing in migrations/0001_init.sql to diverge from. Task 1.7 implements the
// derivation from the two raw columns; this type only names the three results. The values are
// fixed to match the PublicationState schema in api/openapi.yaml, the closest thing this type has
// to a source of truth, since the API is what actually serialises it.
type PublicationState string

const (
	PublicationDraft                       PublicationState = "draft"
	PublicationPublished                   PublicationState = "published"
	PublicationPublishedWithPendingChanges PublicationState = "published_with_pending_changes"
)

// ErrInvalidPublicationState means a value is not one of the three publication states
// api/openapi.yaml declares.
var ErrInvalidPublicationState = errors.New("domain: invalid publication state")

// ParsePublicationState converts s to a PublicationState. Used by the API layer when a caller
// filters by publication state, never when reading a database row: see the type comment.
func ParsePublicationState(s string) (PublicationState, error) {
	v := PublicationState(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidPublicationState, s)
	}
	return v, nil
}

// Valid reports whether p is one of the three defined publication states.
func (p PublicationState) Valid() bool {
	switch p {
	case PublicationDraft, PublicationPublished, PublicationPublishedWithPendingChanges:
		return true
	}
	return false
}

// CoverageStatus records what happened when a Test Case was checked against an Asset. See
// docs/prd.md section 7. Values match the CHECK on coverage.status in migrations/0001_init.sql.
type CoverageStatus string

const (
	CoverageTestedNoFinding   CoverageStatus = "tested_no_finding"
	CoverageTestedWithFinding CoverageStatus = "tested_with_finding"
	CoverageNotTested         CoverageStatus = "not_tested"
	CoverageNotApplicable     CoverageStatus = "not_applicable"
)

// ErrInvalidCoverageStatus means a value is not one of the four coverage statuses the schema
// allows.
var ErrInvalidCoverageStatus = errors.New("domain: invalid coverage status")

// ParseCoverageStatus converts s to a CoverageStatus, refusing anything outside the CHECK
// constraint on coverage.status.
func ParseCoverageStatus(s string) (CoverageStatus, error) {
	v := CoverageStatus(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidCoverageStatus, s)
	}
	return v, nil
}

// Valid reports whether c is one of the four defined coverage statuses.
func (c CoverageStatus) Valid() bool {
	switch c {
	case CoverageTestedNoFinding, CoverageTestedWithFinding, CoverageNotTested, CoverageNotApplicable:
		return true
	}
	return false
}

// AssetKind is a closed list of target types. It does not restrict which Frameworks may be
// adopted on an Asset; it exists for suggestion and grouping only. See docs/prd.md section 3.
// Values match the CHECK on asset.kind in migrations/0001_init.sql.
type AssetKind string

const (
	AssetKindWebApp     AssetKind = "web_app"
	AssetKindAPI        AssetKind = "api"
	AssetKindMobileApp  AssetKind = "mobile_app"
	AssetKindNetwork    AssetKind = "network"
	AssetKindCloud      AssetKind = "cloud"
	AssetKindDesktopApp AssetKind = "desktop_app"
	AssetKindIoT        AssetKind = "iot"
	AssetKindOther      AssetKind = "other"
)

// ErrInvalidAssetKind means a value is not one of the eight asset kinds the schema allows.
var ErrInvalidAssetKind = errors.New("domain: invalid asset kind")

// ParseAssetKind converts s to an AssetKind, refusing anything outside the CHECK constraint on
// asset.kind.
func ParseAssetKind(s string) (AssetKind, error) {
	v := AssetKind(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidAssetKind, s)
	}
	return v, nil
}

// Valid reports whether k is one of the eight defined asset kinds.
func (k AssetKind) Valid() bool {
	switch k {
	case AssetKindWebApp, AssetKindAPI, AssetKindMobileApp, AssetKindNetwork,
		AssetKindCloud, AssetKindDesktopApp, AssetKindIoT, AssetKindOther:
		return true
	}
	return false
}

// TestType is the visibility the tester had into the Asset under test. Values match the CHECK on
// asset.test_type in migrations/0001_init.sql.
type TestType string

const (
	TestTypeBlackBox TestType = "black_box"
	TestTypeGrayBox  TestType = "gray_box"
	TestTypeWhiteBox TestType = "white_box"
)

// ErrInvalidTestType means a value is not one of the three test types the schema allows.
var ErrInvalidTestType = errors.New("domain: invalid test type")

// ParseTestType converts s to a TestType, refusing anything outside the CHECK constraint on
// asset.test_type.
func ParseTestType(s string) (TestType, error) {
	v := TestType(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidTestType, s)
	}
	return v, nil
}

// Valid reports whether t is one of the three defined test types.
func (t TestType) Valid() bool {
	switch t {
	case TestTypeBlackBox, TestTypeGrayBox, TestTypeWhiteBox:
		return true
	}
	return false
}

// RetestResult is the outcome of a single verification attempt against a Finding. It feeds
// VerificationStatus but is not the same axis: a Finding's VerificationStatus is derived from the
// history of RetestResult values, not equal to the latest one. See docs/data-model.md section 4.2.
// Values match the CHECK on retest.result in migrations/0001_init.sql.
type RetestResult string

const (
	RetestEffective          RetestResult = "effective"
	RetestPartiallyEffective RetestResult = "partially_effective"
	RetestIneffective        RetestResult = "ineffective"
)

// ErrInvalidRetestResult means a value is not one of the three retest results the schema allows.
var ErrInvalidRetestResult = errors.New("domain: invalid retest result")

// ParseRetestResult converts s to a RetestResult, refusing anything outside the CHECK constraint
// on retest.result.
func ParseRetestResult(s string) (RetestResult, error) {
	v := RetestResult(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidRetestResult, s)
	}
	return v, nil
}

// Valid reports whether r is one of the three defined retest results.
func (r RetestResult) Valid() bool {
	switch r {
	case RetestEffective, RetestPartiallyEffective, RetestIneffective:
		return true
	}
	return false
}

// EngagementStatus tracks the lifecycle of an Engagement. Values match the CHECK on
// engagement.status in migrations/0001_init.sql.
type EngagementStatus string

const (
	EngagementPlanning   EngagementStatus = "planning"
	EngagementInProgress EngagementStatus = "in_progress"
	EngagementReporting  EngagementStatus = "reporting"
	EngagementClosed     EngagementStatus = "closed"
)

// ErrInvalidEngagementStatus means a value is not one of the four engagement statuses the schema
// allows.
var ErrInvalidEngagementStatus = errors.New("domain: invalid engagement status")

// ParseEngagementStatus converts s to an EngagementStatus, refusing anything outside the CHECK
// constraint on engagement.status.
func ParseEngagementStatus(s string) (EngagementStatus, error) {
	v := EngagementStatus(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidEngagementStatus, s)
	}
	return v, nil
}

// Valid reports whether e is one of the four defined engagement statuses.
func (e EngagementStatus) Valid() bool {
	switch e {
	case EngagementPlanning, EngagementInProgress, EngagementReporting, EngagementClosed:
		return true
	}
	return false
}

// UserRole is an internal account's privilege level. It has no meaning for a client (portal)
// account, which carries no role at all; see the CHECK on user_account that ties kind and role
// together in migrations/0001_init.sql. Values match the CHECK on user_account.role.
type UserRole string

const (
	UserRoleAdmin     UserRole = "admin"
	UserRolePentester UserRole = "pentester"
)

// ErrInvalidUserRole means a value is not one of the two internal account roles the schema allows.
var ErrInvalidUserRole = errors.New("domain: invalid user role")

// ParseUserRole converts s to a UserRole, refusing anything outside the CHECK constraint on
// user_account.role.
func ParseUserRole(s string) (UserRole, error) {
	v := UserRole(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidUserRole, s)
	}
	return v, nil
}

// Valid reports whether r is one of the two defined user roles.
func (r UserRole) Valid() bool {
	switch r {
	case UserRoleAdmin, UserRolePentester:
		return true
	}
	return false
}

// ReportFormat is a generated report's output format. Values match the CHECK on
// generated_report.format in migrations/0001_init.sql.
type ReportFormat string

const (
	ReportFormatPDF      ReportFormat = "pdf"
	ReportFormatMarkdown ReportFormat = "markdown"
	ReportFormatXLSX     ReportFormat = "xlsx"
	ReportFormatKit      ReportFormat = "kit"
)

// ErrInvalidReportFormat means a value is not one of the four report formats the schema allows.
var ErrInvalidReportFormat = errors.New("domain: invalid report format")

// ParseReportFormat converts s to a ReportFormat, refusing anything outside the CHECK constraint on
// generated_report.format.
func ParseReportFormat(s string) (ReportFormat, error) {
	v := ReportFormat(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidReportFormat, s)
	}
	return v, nil
}

// Valid reports whether f is one of the four defined report formats.
func (f ReportFormat) Valid() bool {
	switch f {
	case ReportFormatPDF, ReportFormatMarkdown, ReportFormatXLSX, ReportFormatKit:
		return true
	}
	return false
}

// ReportDocumentKind is what a generated report *is*, as opposed to how it is encoded. Values match
// the CHECK on generated_report.document_kind in migrations/0031_generated_report_document_kind.sql.
//
// Separate from ReportFormat because the two answer different questions (ADR 0018): pdf, markdown
// and xlsx are encodings, and the kind says whether the document is the engagement's full report or
// the retest summary that carries only its outcome. ReportFormatKit is the one place the old
// conflation survives, deliberately: the kit never reaches a client, and moving it here would cost
// the table rebuild that ADR exists to avoid.
type ReportDocumentKind string

const (
	// ReportDocumentKindFull is the engagement's report proper, and the default for every row that
	// existed before the kind did.
	ReportDocumentKindFull ReportDocumentKind = "full"
	// ReportDocumentKindRetestSummary is the document a client can show to a third party to say the
	// test happened and how it ended, carrying no finding content at all.
	ReportDocumentKindRetestSummary ReportDocumentKind = "retest_summary"
)

// ErrInvalidReportDocumentKind means a value is not one of the two document kinds the schema allows.
var ErrInvalidReportDocumentKind = errors.New("domain: invalid report document kind")

// ParseReportDocumentKind converts s to a ReportDocumentKind, refusing anything outside the CHECK
// constraint on generated_report.document_kind.
func ParseReportDocumentKind(s string) (ReportDocumentKind, error) {
	v := ReportDocumentKind(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidReportDocumentKind, s)
	}
	return v, nil
}

// Valid reports whether k is one of the two defined document kinds.
func (k ReportDocumentKind) Valid() bool {
	switch k {
	case ReportDocumentKindFull, ReportDocumentKindRetestSummary:
		return true
	}
	return false
}

// AllowsFormat reports whether a document of this kind may be encoded as f. The summary is a PDF and
// only a PDF: that is the form that circulates outside the system and the one that can be signed,
// and the database refuses any other pairing through the same rule.
func (k ReportDocumentKind) AllowsFormat(f ReportFormat) bool {
	if k == ReportDocumentKindRetestSummary {
		return f == ReportFormatPDF
	}
	return true
}

// FileExtension is the extension a downloaded artefact of this format should carry, which is not
// always f's own string value: ReportFormatMarkdown and ReportFormatKit are both plain Markdown text
// on disk (GenerateMarkdown, GenerateKit, internal/report/markdown.go), so both need the extension
// an actual reader recognizes, ".md", rather than "markdown" or "kit" verbatim -- reported directly,
// a downloaded kit came out named "report.kit", which nothing on the pentester's own machine knows
// how to open.
func (f ReportFormat) FileExtension() string {
	switch f {
	case ReportFormatMarkdown, ReportFormatKit:
		return "md"
	default:
		return string(f)
	}
}

// Releasable reports whether f is one of docs/prd.md section 12's three delivered report formats --
// the manual assembly kit (ReportFormatKit) is documented there as "a drafting aid for the
// pentester's own working copy" (internal/report/labels.go's own doc comment on GenerateKit), never
// one of the artefacts a client receives, so it must never reach ReleaseGeneratedReport or the
// portal regardless of who asks.
func (f ReportFormat) Releasable() bool {
	return f != ReportFormatKit
}

// FileBaseName is what a downloaded artefact of this kind is called, before its own extension.
//
// The summary is a different document from the report, and the two used to reach a client's disk
// under the same name: whoever had both ended up with "report.pdf" and "report (1).pdf", with
// nothing but the order of downloading to say which was which (task
// RETEST-SUMMARY-FOLLOWS-WITHDRAWAL). Plain ASCII and no locale, because this becomes a filename on
// a machine nobody here controls.
func (k ReportDocumentKind) FileBaseName() string {
	if k == ReportDocumentKindRetestSummary {
		return "retest-summary"
	}
	return "report"
}

// ReleasableReportFormats lists every format a report may be delivered to a client in, so a caller
// that has to name them all -- a query looking for whatever was released, rather than one report --
// reads them from Releasable instead of repeating its rule and drifting from it.
func ReleasableReportFormats() []ReportFormat {
	all := []ReportFormat{ReportFormatPDF, ReportFormatMarkdown, ReportFormatXLSX, ReportFormatKit}
	releasable := make([]ReportFormat, 0, len(all))
	for _, f := range all {
		if f.Releasable() {
			releasable = append(releasable, f)
		}
	}
	return releasable
}

// ReportStatus is a generated report's own lifecycle, task 7.4's asynchronous generation: a row is
// born pending and moves to exactly one of ready or failed, never back. Values match the CHECK on
// generated_report.status in migrations/0004_report_generation_state.sql.
type ReportStatus string

const (
	ReportStatusPending ReportStatus = "pending"
	ReportStatusReady   ReportStatus = "ready"
	ReportStatusFailed  ReportStatus = "failed"
)

// ErrInvalidReportStatus means a value is not one of the three report statuses the schema allows.
var ErrInvalidReportStatus = errors.New("domain: invalid report status")

// ParseReportStatus converts s to a ReportStatus, refusing anything outside the CHECK constraint on
// generated_report.status.
func ParseReportStatus(s string) (ReportStatus, error) {
	v := ReportStatus(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidReportStatus, s)
	}
	return v, nil
}

// Valid reports whether s is one of the three defined report statuses.
func (s ReportStatus) Valid() bool {
	switch s {
	case ReportStatusPending, ReportStatusReady, ReportStatusFailed:
		return true
	}
	return false
}
