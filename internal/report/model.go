// SPDX-License-Identifier: AGPL-3.0-only

// Package report implements the canonical document model resolved from a report profile and the
// writers that render it to PDF, Markdown, XLSX and the manual assembly kit.
package report

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/mentesan/peart/internal/compliance"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// SectionKey names one structural part of the document. The mandatory ones (docs/prd.md section
// 11, "Obrigatórias") are never looked up in report_profile_section at all -- there is nothing to
// toggle about a section the document cannot exist without; the optional ones ("Opcionais") match
// report_profile_section.section_key exactly.
type SectionKey string

const (
	SectionCover             SectionKey = "cover"
	SectionEngagementInfo    SectionKey = "engagement_info"
	SectionScopeMethodology  SectionKey = "scope_methodology"
	SectionFindingsMatrix    SectionKey = "findings_matrix"
	SectionFindingsDetail    SectionKey = "findings_detail"
	SectionConclusion        SectionKey = "conclusion"
	SectionAttackChains      SectionKey = "attack_chains"
	SectionStrategicRecs     SectionKey = "strategic_recommendations"
	SectionRemediationMatrix SectionKey = "remediation_matrix"
	SectionCoverageAnnex     SectionKey = "coverage_annex"
	SectionTechnicalAnnexes  SectionKey = "technical_attachments"
	SectionGlossary          SectionKey = "glossary"
	SectionResidualRisks     SectionKey = "residual_risks"
)

// leadingMandatorySections is docs/prd.md section 11's "Obrigatórias" list, minus conclusion,
// which activeSections always appends last: the PRD's own ordering ("...matriz mestra de achados;
// bloco de achados detalhados; conclusão e próximos passos") puts it after everything else,
// including whatever optional, appendix-like sections a profile enables.
var leadingMandatorySections = []SectionKey{
	SectionCover, SectionEngagementInfo, SectionScopeMethodology,
	SectionFindingsMatrix, SectionFindingsDetail,
}

// optionalSectionKeys is docs/prd.md section 11's "Opcionais" list: every section_key a report
// profile may legitimately enable. A key report_profile_section names that is not in this set is
// silently ignored by activeSections, not an error -- validating what a profile may set is that
// route's own job, a later task's, not this package's.
var optionalSectionKeys = map[SectionKey]bool{
	SectionAttackChains: true, SectionStrategicRecs: true, SectionRemediationMatrix: true,
	SectionCoverageAnnex: true, SectionTechnicalAnnexes: true, SectionGlossary: true, SectionResidualRisks: true,
}

// activeSections returns the ordered list of sections this document actually presents: every
// mandatory one, in their fixed relative order, then every section report_profile_section rows
// mark enabled, ordered by (Position, SectionKey) -- the same tiebreak
// Store.ListReportProfileSections' own ORDER BY uses -- so activeSections' result does not depend
// on the order its caller happened to load sections in, then conclusion last.
func activeSections(sections []store.ReportProfileSection) []SectionKey {
	enabled := make([]store.ReportProfileSection, 0, len(sections))
	for _, s := range sections {
		if s.Enabled && optionalSectionKeys[SectionKey(s.SectionKey)] {
			enabled = append(enabled, s)
		}
	}
	sort.Slice(enabled, func(i, j int) bool {
		if enabled[i].Position != enabled[j].Position {
			return enabled[i].Position < enabled[j].Position
		}
		return enabled[i].SectionKey < enabled[j].SectionKey
	})

	keys := append([]SectionKey{}, leadingMandatorySections...)
	for _, s := range enabled {
		keys = append(keys, SectionKey(s.SectionKey))
	}
	return append(keys, SectionConclusion)
}

// Authorizer is one client contact flagged as an authoriser -- docs/prd.md section 4.3, "contatos
// autorizadores são dados estruturados... aparecem na capa de todo relatório."
type Authorizer struct {
	Name, Role string
}

// AssetRef is an asset's identity, everywhere the document names one without needing its full
// record: the cover's asset list, and an AssetGroup's own heading.
type AssetRef struct {
	ID, Name, Kind string
}

// Cover is the document's cover and engagement identification, docs/prd.md section 11's first
// mandatory item: client, authorisers, engagement code and title, test window, source IPs, and
// the asset list. Frameworks adopted are part of this section by the PRD's own words ("lista de
// Ativos e de Frameworks adotados quando houver mais de um") but have no field here: no store
// code reads the framework table yet anywhere in this codebase, so there is nothing real to
// resolve into this model, and inventing an always-empty field for a feature that does not exist
// yet would be less honest than simply not having it. See the final report for task 7.1.
type Cover struct {
	ClientName                      string
	Authorizers                     []Authorizer
	EngagementCode, EngagementTitle string
	StartsOn, EndsOn                *string
	TestWindowStart, TestWindowEnd  *string
	Timezone                        string
	SourceIPs                       []string
	Assets                          []AssetRef
}

// MatrixRow is one line of the master findings matrix: docs/prd.md section 4.2's Obrigatório
// identity fields (never gated by field visibility) plus SeverityAdjusted, Opcional and therefore
// gated, and VerificationStatus, derived and always shown -- ADR 0013, never something a profile
// toggles.
type MatrixRow struct {
	DisplayID, Title   string
	Class, Severity    string
	SeverityAdjusted   *string
	VerificationStatus string
}

// FindingDetail is one finding's full content in the detailed findings block. Every field docs/prd
// section 4.2 marks Opcional -- with one exception, Risk -- is gated by the resolved report profile
// through domain.FieldVisibility; a field this finding's profile does not make visible is the zero
// value here, not merely hidden by a template a writer might forget to apply. Obrigatório fields
// (ExecutiveSummary, TechnicalDescription, Recommendation, and everything in MatrixRow) are never
// gated: docs/prd.md section 4.2 marks them mandatory, and FindingSnapshot.Validate already
// refuses to let a publication exist without them. Risk (task FIELD-RISK) splits the difference:
// optional like a gated field (FindingSnapshot.Validate never requires it), but copied
// unconditionally like the required ones (buildFindingDetail below never gates it by profile) --
// the template renders its own heading only when Risk is non-empty, so an unfilled legacy finding
// never grows an orphaned "Risks" section.
type FindingDetail struct {
	MatrixRow
	AssetID string

	ExecutiveSummary, TechnicalDescription, Recommendation string
	Risk                                                   string

	SeverityAdjustReason string
	CVSSVector           *string
	CVSSScore            *float64
	ReferencesNote       string
	DefenseNote          string
	DeepeningImpact      string
	ChainNote            string
	RemediationDueOn     *string
	Mappings             []domain.FindingMapping
	Disposition          string
	DispositionReason    string
	Images               []FindingImage

	// ComplianceBlocks is one already-composed text/provenance pair per compliance framework that
	// actually rendered something for this finding (task SELECTION-2, generalizing what was
	// NISTControlsText/NISTProvenance): buildComplianceText/buildComplianceProvenance's own combined
	// output, in the same deterministic order GetEnabledComplianceFrameworks returns (NIST first). A
	// writer ranges over this rather than gating one flat pair on non-empty text; an enabled framework
	// whose composed text came back empty (nothing derived, or no compositor at all yet) contributes
	// no entry, the same "zero value renders nothing" rule this type's other optional fields follow.
	ComplianceBlocks []RenderedComplianceBlock
}

// RenderedComplianceBlock is one compliance framework's own already-composed, locale-resolved plain
// text -- never markdown -- ready for a writer to render verbatim: ControlsText names the framework's
// own derived/curated controls for this finding (buildComplianceText), Provenance is that framework's
// own citable crosswalk source line (buildComplianceProvenance), meaningless and never present here
// when ControlsText is itself empty (buildFindingDetail only appends a block when there is text).
type RenderedComplianceBlock struct {
	Framework                string
	ControlsText, Provenance string
}

// AssetGroup is one asset's own slice of the findings matrix and the detailed findings block. When
// Document.GroupByAsset is false there is exactly one AssetGroup, its Asset field zero-valued and
// never meant to be rendered as a heading -- see Document's own doc comment.
type AssetGroup struct {
	Asset   AssetRef
	Matrix  []MatrixRow
	Details []FindingDetail
}

// CoverageRow is one test case's own line of the coverage annex, at item detail
// (domain.CoverageDetailItem). Populated only when the coverage_annex section is active and the
// profile's CoverageDetail is item.
type CoverageRow struct {
	CategoryID, TestCaseCode, Status, Reason string
}

// CoverageCategorySummary is one category's rolled-up line of the coverage annex, at category
// detail (domain.CoverageDetailCategory): how many test cases in the category landed in each
// status, without naming any one of them. Populated only when the coverage_annex section is active
// and the profile's CoverageDetail is category.
type CoverageCategorySummary struct {
	CategoryID   string
	StatusCounts map[string]int
}

// Document is the canonical, serializable model every output format (task 7.2 onward: PDF,
// Markdown, XLSX, the manual assembly kit) renders from. It already has the report profile's own
// filtering applied -- active sections, per-field visibility, asset grouping, coverage detail
// level -- so a writer never touches a report_profile row, calls domain.FieldVisibility, or reads
// an internal_only column itself. That last part is structural, not a discipline every writer has
// to remember on its own: FindingDetail has no field that could hold exploitation_steps,
// reproduction_checklist, objection_draft, presentation_notes or origin_test_case_id in the first
// place, the same guarantee domain.FindingSnapshot already gives the content layer (revision.go)
// and internal/portal's own response types give the portal (Fase 6).
type Document struct {
	ProfileName          string
	Locale               string
	WatermarkText        string
	ConfidentialityLabel string

	Sections []SectionKey

	Cover Cover

	// ReleaseIdentifier is task REPORT-SIGNED-IMPORT item 1's own stable pointer back to this
	// document's own generated_report row, printed in the cover section: engagement code, the
	// generated_report row's own id and its generated_at, built by buildReleaseIdentifier. It is
	// content, so it survives an external signature untouched (an image or a scan of only some
	// pages still carries it if the cover page is included), unlike the artefact's own hash, which
	// is computed from these very bytes and so can never be printed inside them. Empty when
	// Input.ReportID was empty.
	ReleaseIdentifier string

	// CoverImageID/HeaderImageID name this document's own resolved cover/header image, exactly the
	// way FindingImage.ID does: a writer looks them up against the same EvidencePaths render.go's
	// Render already stages every other image reference against (resolveFindingImages), never a
	// second staging mechanism. Empty means no image applies -- neither the engagement nor the
	// installation has one uploaded. Resolution itself (engagement's own override, else the
	// installation's own default, else neither) happens once, in loader.go's LoadInput, the only
	// layer that can actually read the files these ids name; Resolve only copies the result through,
	// the same "no I/O of its own" contract every other field on this type already has.
	CoverImageID, HeaderImageID string
	// HeaderImagePosition is "left" or "right", meaningless when HeaderImageID is empty.
	HeaderImagePosition string

	ScopeText, MethodologyText string

	// LatestRetestAt is when the engagement's most recent retest was performed, nil when it has had
	// none. Only the retest summary prints it, and what it prints changes with it: the states either
	// reflect a retest, with its date, or the initial test (ADR 0018).
	LatestRetestAt *string

	// Optional report narrative content (migrations/0011_engagement_report_narrative.sql), copied
	// verbatim from the engagement. Each is the zero value when unset, so a writer gates its own
	// section on plain truthiness and a report never shows one of these empty -- the same rule
	// ScopeText/MethodologyText already follow.
	ReportOpeningTitle, ReportOpeningText string
	ConfidentialityText                   string
	ScopeLimitationsText                  string
	TestTypeNotes                         string
	ObjectiveText                         string
	LegalNotesText                        string
	ContactInfoText                       string

	// ScopeWindowSentence is the auto-composed "Between day X and day Y, ..." sentence Resolve
	// builds from Cover.TestWindowStart/TestWindowEnd, in Locale's own wording -- empty whenever
	// either date is missing or does not parse. A writer prepends it before ScopeText; nothing
	// invents one on its own past this point.
	ScopeWindowSentence string

	// FindingsSummaryIntro is the auto-composed "N findings were identified, distributed across
	// severities:" lead sentence Resolve builds from AssetGroups' own matrix rows once they exist,
	// in Locale's own wording -- empty whenever there are no findings at all. FindingsSummaryCounts
	// is the breakdown that follows it, one entry per severity actually present, critical to info --
	// reported directly: a comma-separated list read poorly next to the same breakdown VersionHistory
	// and the matrix table itself already present as rows, so a writer renders this one as a list too.
	FindingsSummaryIntro string
	FindingsSummaryRows  []FindingsSummaryRow

	// VersionHistory is the report's own automatic version-control table (docs/prd.md's "controle de
	// versões do documento"), one row per past release of any format or profile, oldest first. Empty
	// for a document's first-ever generation, before any release has happened -- there is nothing to
	// tabulate yet, and a writer must never render an empty version-history table for that reason.
	VersionHistory []VersionEntry

	// PrivacyNoticeActive is true once at least one finding rendered an LGPD or GDPR compliance block
	// (task PRIVACY-CROSSWALK), computed in Resolve after AssetGroups is built -- an engagement that
	// enabled a privacy framework but whose findings' CWEs map to no privacy nexus at all leaves this
	// false, the same "buildComplianceText decides per block whether anything actually renders" gate
	// the per-finding blocks themselves already follow. False, and PrivacyCaveatText/
	// PrivacyLimitationsText both empty, for every {NIST}-only engagement -- every engagement before
	// this task, and every one that never opts into a privacy framework afterward: this is not
	// inertia by construction, unlike every prior compliance ticket in this line, privacy becomes
	// visible in the report for the first time once an engagement does opt in.
	PrivacyNoticeActive bool
	// PrivacyCaveatText and PrivacyLimitationsText are compliance.PrivacyReadingCaveat and
	// compliance.PrivacyCrosswalkLimitations verbatim, copied through unchanged whenever
	// PrivacyNoticeActive is true, empty otherwise -- DPO-approved fixed wording (task PRIVACY-
	// CROSSWALK), never translated per Locale and never touched by an override, the same reason
	// buildPrivacyArticlesText/buildPrivacyProvenance have no curated-disclosure branch. A writer
	// prints both, in this order, exactly once per document, gated on PrivacyNoticeActive alone --
	// never once per finding, never once per compliance block.
	PrivacyCaveatText, PrivacyLimitationsText string

	// GroupByAsset is false whenever there is at most one asset: docs/prd.md section 11, "com
	// Ativo único, o agrupamento é suprimido para não criar hierarquia visual desnecessária." A
	// writer must not render an asset heading for any group in AssetGroups when this is false,
	// even though the single AssetGroup's own Matrix and Details are exactly the same findings
	// either way.
	GroupByAsset bool
	AssetGroups  []AssetGroup

	// Conclusion is the engagement's own optional "conclusão e próximos passos" text
	// (migrations/0015_engagement_conclusion.sql), copied verbatim, same rule as ScopeText and every
	// other narrative field. Empty is a legitimate value: SectionConclusion is still always present
	// in Sections, because docs/prd.md section 11 marks the section itself mandatory regardless of
	// whether its content exists, but a writer must still gate the section's body on plain
	// truthiness rather than render an empty one.
	Conclusion string

	AttackChainMode domain.ChainMode // meaningless unless SectionAttackChains is in Sections
	CoverageDetail  domain.CoverageDetail

	// Exactly one of these is ever populated, matching CoverageDetail: CoverageRows for item,
	// CoverageCategorySummaries for category. Both are nil unless SectionCoverageAnnex is in
	// Sections.
	CoverageRows              []CoverageRow
	CoverageCategorySummaries []CoverageCategorySummary
}

// ResolvedFinding is one already-published finding's full data, pre-loaded by the caller:
// Snapshot from Store.GetPublishedSnapshot, the live fields ADR 0006 deliberately keeps out of a
// frozen snapshot (VerificationStatus, Disposition, DispositionReason, and, since task 16.7,
// RemediationDueOn -- see domain.FindingSnapshot's own doc comment for why it joined that list), and
// this finding's own report_profile_field_override rows (Store.ListReportProfileFieldOverrides).
// Resolve does no I/O of its own -- like domain.FieldVisibility itself, it is a pure function of
// exactly what its caller already loaded.
type ResolvedFinding struct {
	Snapshot           domain.FindingSnapshot
	VerificationStatus domain.VerificationStatus
	Disposition        domain.Disposition
	DispositionReason  string
	RemediationDueOn   *string
	FieldOverrides     map[string]bool
	// Images is every image evidence item this finding has a rendition for -- loader.go's own
	// loadFindingAssets, mapped down from []Asset to drop the raw file bytes a template never
	// needs. Reported directly: attaching evidence never made it appear in a report by itself, only
	// a manually typed evidence:<id> reference inside a content field did; FindingDetail.Images
	// (buildFindingDetail below) is what GenerateHTML now renders automatically instead, one finding
	// at a time, no manual reference required.
	Images []FindingImage

	// ComplianceBlocks is this finding's own final, curation-aware controls, one entry per compliance
	// framework the engagement has enabled that actually composes something (task SELECTION-2,
	// generalizing what was COMPLIANCE-NIST-SLICE's single NISTControls field): LoadInput iterates
	// store.GetEnabledComplianceFrameworks and calls store.ComposedControlsForFramework once per
	// framework per finding -- compliance.FrameworkNIST80053 is the only one with a compositor today,
	// so this holds exactly what NISTControls used to, under the same framework name, and an enabled
	// framework with no compositor yet (an opt-in privacy framework ahead of PRIVACY-CROSSWALK)
	// contributes no block at all rather than an empty one. Computed fresh by LoadInput every time a
	// report is generated, never stored on the finding itself and never part of Snapshot -- "nada é
	// gravado no achado; é computado." The derived half of each block stays live (a catalogue or
	// relinked-technique change is reflected the next time a report is generated for a still-draft
	// finding); the curated half stays exactly what the specialist last set, until a release freezes
	// the composed result into generated_report_compliance_control (NIST only, still, task
	// SELECTION-2-FREEZE's own scope).
	ComplianceBlocks []FindingComplianceBlock
}

// FindingComplianceBlock is one enabled compliance framework's own composed controls for a single
// finding, the unit ResolvedFinding.ComplianceBlocks collects one of per framework that actually
// composed something.
type FindingComplianceBlock struct {
	Framework string
	Controls  []compliance.ComposedControl
}

// FindingsSummaryRow is one line of the findings summary table that opens the matrix section: how many
// findings share one effective severity and one verification status. Labels are already resolved, by
// the same Labels methods the matrix's own rows use, so a renderer never translates anything a second
// time (contract 7 of task RETEST-SUMMARY-CROSSES-SEVERITY-AND-VERIFICATION).
//
// Only combinations that actually occur become rows: a table padded with zeros for every severity a
// report has no finding in reads as a form, and formatStatusCounts (markdown.go) already refuses the
// same padding in the coverage annex for the same reason.
type FindingsSummaryRow struct {
	Severity     string
	Count        int
	Verification string
}

// VersionEntry is one row of Document.VersionHistory: Date and Author are read straight off the
// release (store.ReleasedReportVersion's own ReleasedAt and already-resolved AuthorDisplayName),
// Notes is the pentester's own free text (store.ReleasedReportVersion.ReleaseNotes, possibly empty),
// and Version is computed here as this release's position in the list ("v1", "v2", ...) -- the only
// field of the four that is not simply copied from a store row.
type VersionEntry struct {
	Date, Version, Author, Notes string
}

// FindingImage is one piece of image evidence attached to a finding, referenced by id for an
// evidence:<id> image (the same scheme a manually typed Markdown reference already uses) -- the
// actual bytes live wherever the caller staged them (Render's own EvidencePaths), never here.
type FindingImage struct {
	ID, Caption string
	// Unavailable is Asset.Unavailable carried down: this finding has the evidence, and the report
	// cannot show it. The writers render a marker naming the id instead of an image, which is what
	// keeps an incomplete restore visible in the deliverable rather than silently missing.
	Unavailable bool
}

// Input is everything Resolve needs, already loaded by the caller. Every field is exactly what
// some internal/store method already returns; Resolve reads none of them from a database itself.
type Input struct {
	Profile       store.ReportProfile
	Sections      []store.ReportProfileSection
	FieldDefaults map[string]bool

	// RequestLocale is whatever the caller of POST /engagements/{id}/reports chose explicitly, set
	// by run() (queue.go) from job.Locale after LoadInput returns -- LoadInput itself has no
	// knowledge of any one request, only of the profile and engagement, so it cannot fill this in.
	// Empty when nobody chose one, in which case resolveLocale falls through to Profile.Locale, then
	// Engagement.ReportLocale, same as before this field existed.
	RequestLocale string

	Client     store.Client
	Contacts   []store.ClientContact
	Engagement store.Engagement
	Assets     []store.Asset
	Findings   []ResolvedFinding
	Coverage   []store.Coverage

	// ComplianceProvenance is one FrameworkProvenance per compliance framework a finding's own
	// ComplianceBlocks may cite, keyed the same way store.ComplianceProvenanceForReport returns it
	// (task SELECTION-2-FREEZE, generalizing what was three flat NIST-only strings): computed once by
	// LoadInput and copied here rather than re-read per finding, since every finding cites the same
	// document-wide answer for a given framework. NIST-800-53's own entry is ordinarily
	// compliance.NISTCrosswalk's own live Version, NISTRevision and CWEVersion; absent entirely when
	// LoadInput could not load the crosswalk at all (compliance.LoadNISTCrosswalk failing is a real
	// error LoadInput returns, so this only happens in a test that builds Input by hand without
	// setting it).
	//
	// For a report that has already been released (task COMPLIANCE-FROZEN-PROVENANCE, generalized by
	// SELECTION-2-FREEZE), LoadInput replaces this whole map with that release's own frozen
	// store.ComplianceProvenanceForReport result instead of the live crosswalk -- that function's own
	// doc comment covers why a framework absent from the map is a legitimate "nothing to cite"
	// outcome, never a signal to fall back to live.
	ComplianceProvenance map[string]store.FrameworkProvenance

	// ReleasedVersions is the engagement's own release history (store.ListReleasedReportVersions),
	// oldest first -- the source Resolve turns into Document.VersionHistory, computing each entry's
	// Version number from its position in this slice.
	ReleasedVersions []store.ReleasedReportVersion

	// ReportID and ReportGeneratedAt are the generated_report row this document is being assembled
	// for (task REPORT-SIGNED-IMPORT item 1), copied into Document.ReleaseIdentifier so the content
	// itself -- not the artefact's own hash, which would be circular -- carries a stable pointer back
	// to this exact PEART record. Deliberately not the eventual release date: ReleaseGeneratedReport
	// is a separate action that can happen long after generation, or change if the report is
	// withdrawn and released again, while GeneratedAt is fixed the instant this row was created and
	// never touched again. Empty when reportID was empty (LoadInput's own doc comment on when that
	// happens), the same "nothing to compute" case ReleaseIdentifier itself stays empty for.
	ReportID, ReportGeneratedAt string

	// LatestRetestAt is the engagement's most recent retest date, nil when it has had none, loaded by
	// LoadInput and carried through to the Document for the retest summary's own sentence.
	LatestRetestAt *string

	// CoverImageID/HeaderImageID/HeaderImagePosition are already the final, resolved values
	// (engagement's own override applied ahead of the installation's own default, or empty/"left"
	// when neither exists) -- LoadInput's own job, since only it can read the files these ids name.
	// Resolve copies them to Document verbatim, the same "no I/O, no further resolution" contract
	// every other field on this type already has.
	CoverImageID, HeaderImageID string
	HeaderImagePosition         string

	// Installation is the installation-wide singleton row (store.InstallationSettings). LoadInput's
	// own loadCoverAndHeaderImages already fetches it, to resolve CoverImageID/HeaderImageID/
	// HeaderImagePosition above, and hands it through here rather than fetching it a second time;
	// Resolve reads its nine Default* narrative fields through firstNonEmpty, the two-state model
	// task 2a establishes (engagement empty -> installation default; engagement non-empty -> always
	// wins). The zero value is nine empty strings, exactly what an installation with no default ever
	// set looks like, so Resolve's own output is unchanged for every installation that predates
	// migrations/0016_installation_report_narrative_defaults.sql.
	Installation store.InstallationSettings
}

// firstNonEmpty returns primary if it is non-empty, else fallback. It is the entire two-state model
// task 2a's own ticket describes for the nine narrative fields: an engagement value, once set, always
// wins over the installation's own default, and an empty engagement value inherits it -- nothing more
// than that, no third state, no merge of the two.
func firstNonEmpty(primary, fallback string) string {
	if primary != "" {
		return primary
	}
	return fallback
}

// Resolve turns in into the canonical Document every output writer renders from. It is a pure
// function: the same Input, resolved twice, produces two Documents equal by reflect.DeepEqual --
// docs/prd.md section 12's own acceptance criterion, "gerar duas vezes o mesmo perfil sobre as
// mesmas revisões produz conteúdo idêntico" -- because nothing here reads a clock, a random source
// or anything but in's own fields.
func Resolve(in Input) Document {
	locale := resolveLocale(in.RequestLocale, in.Profile.Locale, in.Engagement.ReportLocale)
	labels := ResolveLabels(locale)

	doc := Document{
		ProfileName:          in.Profile.Name,
		Locale:               locale,
		WatermarkText:        in.Profile.WatermarkText,
		ConfidentialityLabel: in.Profile.ConfidentialityLabel,
		Sections:             activeSections(in.Sections),
		Cover:                buildCover(in.Client, in.Contacts, in.Engagement, in.Assets),
		ReleaseIdentifier:    buildReleaseIdentifier(in.Engagement.Code, in.ReportID, in.ReportGeneratedAt),
		ScopeText:            in.Engagement.ScopeText,
		LatestRetestAt:       in.LatestRetestAt,
		MethodologyText:      in.Engagement.MethodologyText,
		ReportOpeningTitle:   firstNonEmpty(in.Engagement.ReportOpeningTitle, in.Installation.DefaultReportOpeningTitle),
		ReportOpeningText:    firstNonEmpty(in.Engagement.ReportOpeningText, in.Installation.DefaultReportOpeningText),
		ConfidentialityText: firstNonEmpty(
			in.Engagement.ConfidentialityText, in.Installation.DefaultConfidentialityText,
		),
		ScopeLimitationsText: firstNonEmpty(
			in.Engagement.ScopeLimitationsText, in.Installation.DefaultScopeLimitationsText,
		),
		TestTypeNotes:       firstNonEmpty(in.Engagement.TestTypeNotes, in.Installation.DefaultTestTypeNotes),
		ObjectiveText:       firstNonEmpty(in.Engagement.ObjectiveText, in.Installation.DefaultObjectiveText),
		LegalNotesText:      firstNonEmpty(in.Engagement.LegalNotesText, in.Installation.DefaultLegalNotesText),
		ContactInfoText:     firstNonEmpty(in.Engagement.ContactInfoText, in.Installation.DefaultContactInfoText),
		Conclusion:          firstNonEmpty(in.Engagement.ConclusionText, in.Installation.DefaultConclusionText),
		CoverImageID:        in.CoverImageID,
		HeaderImageID:       in.HeaderImageID,
		HeaderImagePosition: in.HeaderImagePosition,
		GroupByAsset:        len(in.Assets) > 1,
		AttackChainMode:     in.Profile.ChainMode,
		CoverageDetail:      in.Profile.CoverageDetail,
	}

	doc.AssetGroups = buildAssetGroups(in.Assets, in.Findings, in.FieldDefaults, labels, in.ComplianceProvenance)
	doc.ScopeWindowSentence = buildScopeWindowSentence(doc.Cover.TestWindowStart, doc.Cover.TestWindowEnd, labels)
	doc.FindingsSummaryIntro, doc.FindingsSummaryRows = buildFindingsSummary(doc.AssetGroups, labels)
	doc.VersionHistory = buildVersionHistory(in.ReleasedVersions)
	if hasPrivacyComplianceBlock(doc.AssetGroups) {
		doc.PrivacyNoticeActive = true
		doc.PrivacyCaveatText = compliance.PrivacyReadingCaveat
		doc.PrivacyLimitationsText = compliance.PrivacyCrosswalkLimitations
	}

	if sectionActive(doc.Sections, SectionCoverageAnnex) {
		switch in.Profile.CoverageDetail {
		case domain.CoverageDetailItem:
			doc.CoverageRows = buildCoverageRows(in.Coverage)
		case domain.CoverageDetailCategory:
			doc.CoverageCategorySummaries = buildCoverageCategorySummaries(in.Coverage)
		}
	}

	return doc
}

// hasPrivacyComplianceBlock reports whether any finding in groups rendered at least one LGPD or GDPR
// compliance block -- Resolve's own gate for whether the once-per-document privacy notice
// (compliance.PrivacyReadingCaveat plus compliance.PrivacyCrosswalkLimitations, task PRIVACY-CROSSWALK)
// prints at all. Scans the already-built AssetGroups rather than in.Findings directly: a framework
// enabled but composing nothing for every finding (no CWE maps to a privacy nexus) must not trigger
// the notice either, and AssetGroups' own Details[].ComplianceBlocks already reflects buildComplianceText's
// own "empty text, no block" filtering (buildFindingDetail), so this never has to repeat that check.
func hasPrivacyComplianceBlock(groups []AssetGroup) bool {
	for _, g := range groups {
		for _, d := range g.Details {
			for _, b := range d.ComplianceBlocks {
				if b.Framework == compliance.FrameworkLGPD || b.Framework == compliance.FrameworkGDPR {
					return true
				}
			}
		}
	}
	return false
}

func sectionActive(sections []SectionKey, key SectionKey) bool {
	for _, s := range sections {
		if s == key {
			return true
		}
	}
	return false
}

// resolveLocale is docs/prd.md section 10's "idioma do relatório, herdado do Engajamento e
// sobrescrevível": the profile's own Locale wins when set, the engagement's ReportLocale
// otherwise.
// resolveLocale picks a report's own language, in order: requestLocale (what the pentester chose
// explicitly when generating this specific report, if anything), then profileLocale (the Report
// Profile's own fixed language, if it has one), then engagementLocale (the engagement's own
// default). Each falls through only when the one before it is empty/nil.
func resolveLocale(requestLocale string, profileLocale *string, engagementLocale string) string {
	if requestLocale != "" {
		return requestLocale
	}
	if profileLocale != nil && *profileLocale != "" {
		return *profileLocale
	}
	return engagementLocale
}

// buildReleaseIdentifier composes item 1's own release identifier from data fixed at generation
// time -- see Input.ReportID's own doc comment for why the eventual release date is deliberately
// not one of the three parts, unlike the ticket's own literal "código do engajamento, marco/revisão,
// data de liberação" wording. Empty when reportID is empty, the one case LoadInput's own doc comment
// names (no persisted row for LoadInput to have read reportGeneratedAt from in the first place).
func buildReleaseIdentifier(engagementCode, reportID, reportGeneratedAt string) string {
	if reportID == "" {
		return ""
	}
	return fmt.Sprintf("%s / %s / %s", engagementCode, reportID, reportGeneratedAt)
}

func buildCover(
	client store.Client, contacts []store.ClientContact, engagement store.Engagement, assets []store.Asset,
) Cover {
	var authorizers []Authorizer
	for _, c := range contacts {
		if !c.IsAuthorizer {
			continue
		}
		authorizers = append(authorizers, Authorizer{Name: c.Name, Role: c.Role})
	}

	return Cover{
		ClientName:      client.DisplayName,
		Authorizers:     authorizers,
		EngagementCode:  engagement.Code,
		EngagementTitle: engagement.Title,
		StartsOn:        engagement.StartsOn,
		EndsOn:          engagement.EndsOn,
		TestWindowStart: engagement.TestWindowStart,
		TestWindowEnd:   engagement.TestWindowEnd,
		Timezone:        engagement.Timezone,
		SourceIPs:       engagement.SourceIPs,
		Assets:          assetRefs(assets),
	}
}

// buildVersionHistory turns released, oldest-first store rows into Document.VersionHistory,
// numbering each entry by its own position: the first release is v1, matching the plan's own
// "Version é a posição na lista (v1, v2...)."
func buildVersionHistory(released []store.ReleasedReportVersion) []VersionEntry {
	if len(released) == 0 {
		return nil
	}
	entries := make([]VersionEntry, 0, len(released))
	for i, r := range released {
		entries = append(entries, VersionEntry{
			Date: r.ReleasedAt, Version: fmt.Sprintf("v%d", i+1),
			Author: r.AuthorDisplayName, Notes: r.ReleaseNotes,
		})
	}
	return entries
}

func assetRefs(assets []store.Asset) []AssetRef {
	refs := make([]AssetRef, 0, len(assets))
	for _, a := range assets {
		refs = append(refs, AssetRef{ID: a.ID, Name: a.Name, Kind: string(a.Kind)})
	}
	return refs
}

// buildAssetGroups splits findings into one AssetGroup per asset, in the order assets is given
// (Store.ListAssets' own position order), or a single, ungrouped AssetGroup when there are zero or
// one assets -- see Document.GroupByAsset's own doc comment for why that single group's Asset
// field must never be rendered as a heading even though it is still populated.
func buildAssetGroups(
	assets []store.Asset, findings []ResolvedFinding, profileDefaults map[string]bool,
	labels Labels, provenance map[string]store.FrameworkProvenance,
) []AssetGroup {
	if len(assets) <= 1 {
		single := AssetGroup{}
		if len(assets) == 1 {
			single.Asset = AssetRef{ID: assets[0].ID, Name: assets[0].Name, Kind: string(assets[0].Kind)}
		}
		for _, f := range findings {
			single.Matrix = append(single.Matrix, buildMatrixRow(f, profileDefaults))
			single.Details = append(single.Details, buildFindingDetail(f, profileDefaults, labels, provenance))
		}
		return []AssetGroup{single}
	}

	order := make([]string, 0, len(assets))
	groups := make(map[string]*AssetGroup, len(assets))
	for _, a := range assets {
		groups[a.ID] = &AssetGroup{Asset: AssetRef{ID: a.ID, Name: a.Name, Kind: string(a.Kind)}}
		order = append(order, a.ID)
	}
	for _, f := range findings {
		g, ok := groups[f.Snapshot.AssetID]
		if !ok {
			// A finding whose asset is not in Assets should not happen (an asset is never deleted
			// while findings still reference it, docs/data-model.md's own invariants), but silently
			// dropping it would hide a real data problem; skipping without a group to append it to
			// is the least-surprising thing this pure function can do about it.
			continue
		}
		g.Matrix = append(g.Matrix, buildMatrixRow(f, profileDefaults))
		g.Details = append(g.Details, buildFindingDetail(f, profileDefaults, labels, provenance))
	}

	result := make([]AssetGroup, 0, len(order))
	for _, id := range order {
		result = append(result, *groups[id])
	}
	return result
}

func findingVisibility(f ResolvedFinding, profileDefaults map[string]bool) func(string) bool {
	return func(fieldKey string) bool {
		return domain.FieldVisibility(fieldKey, profileDefaults, f.FieldOverrides)
	}
}

func buildMatrixRow(f ResolvedFinding, profileDefaults map[string]bool) MatrixRow {
	visible := findingVisibility(f, profileDefaults)
	row := MatrixRow{
		DisplayID:          f.Snapshot.DisplayID,
		Title:              f.Snapshot.Title,
		Class:              string(f.Snapshot.Class),
		Severity:           string(f.Snapshot.Severity),
		VerificationStatus: string(f.VerificationStatus),
	}
	if visible("severity_adjusted") && f.Snapshot.SeverityAdjusted != nil {
		v := string(*f.Snapshot.SeverityAdjusted)
		row.SeverityAdjusted = &v
	}
	return row
}

func buildFindingDetail(
	f ResolvedFinding, profileDefaults map[string]bool, labels Labels, provenance map[string]store.FrameworkProvenance,
) FindingDetail {
	visible := findingVisibility(f, profileDefaults)
	d := FindingDetail{
		MatrixRow:            buildMatrixRow(f, profileDefaults),
		AssetID:              f.Snapshot.AssetID,
		Images:               f.Images,
		ExecutiveSummary:     f.Snapshot.ExecutiveSummary,
		TechnicalDescription: f.Snapshot.TechnicalDescription,
		Recommendation:       f.Snapshot.Recommendation,
		Risk:                 f.Snapshot.Risk,
	}
	for _, block := range f.ComplianceBlocks {
		text := buildComplianceText(block.Framework, block.Controls, labels)
		if text == "" {
			continue
		}
		line := buildComplianceProvenance(block.Framework, provenance, labels)
		d.ComplianceBlocks = append(d.ComplianceBlocks, RenderedComplianceBlock{
			Framework: block.Framework, ControlsText: text, Provenance: line,
		})
	}
	if visible("severity_adjust_reason") {
		d.SeverityAdjustReason = f.Snapshot.SeverityAdjustReason
	}
	if visible("cvss_vector") {
		d.CVSSVector = f.Snapshot.CVSSVector
	}
	if visible("cvss_score") {
		d.CVSSScore = f.Snapshot.CVSSScore
	}
	if visible("references_note") {
		d.ReferencesNote = f.Snapshot.ReferencesNote
	}
	if visible("defense_note") {
		d.DefenseNote = f.Snapshot.DefenseNote
	}
	if visible("deepening_impact") {
		d.DeepeningImpact = f.Snapshot.DeepeningImpact
	}
	if visible("chain_note") {
		d.ChainNote = f.Snapshot.ChainNote
	}
	if visible("remediation_due_on") {
		d.RemediationDueOn = f.RemediationDueOn
	}
	if visible("mappings") {
		d.Mappings = f.Snapshot.Mappings
	}
	// f.Disposition defaults to domain.DispositionNone ("none"), a non-empty string, for every
	// finding nobody has ever set a real disposition on -- reported directly, "Disposição: Nenhuma"
	// printed on every finding a profile makes this field visible for, which is not a disposition
	// worth reporting at all. Left at the zero value here (same as any other field this finding's
	// profile does not make visible), so writers checking `if .Disposition` never render it.
	if visible("disposition") && f.Disposition != domain.DispositionNone {
		d.Disposition = string(f.Disposition)
	}
	if visible("disposition_reason") {
		d.DispositionReason = f.DispositionReason
	}
	return d
}

func buildCoverageRows(coverage []store.Coverage) []CoverageRow {
	rows := make([]CoverageRow, 0, len(coverage))
	for _, c := range coverage {
		rows = append(rows, CoverageRow{
			CategoryID: c.CategoryID, TestCaseCode: c.TestCaseCode,
			Status: string(c.Status), Reason: c.Reason,
		})
	}
	return rows
}

func buildCoverageCategorySummaries(coverage []store.Coverage) []CoverageCategorySummary {
	order := make([]string, 0)
	byCategory := make(map[string]*CoverageCategorySummary)
	for _, c := range coverage {
		s, ok := byCategory[c.CategoryID]
		if !ok {
			s = &CoverageCategorySummary{CategoryID: c.CategoryID, StatusCounts: map[string]int{}}
			byCategory[c.CategoryID] = s
			order = append(order, c.CategoryID)
		}
		s.StatusCounts[string(c.Status)]++
	}
	result := make([]CoverageCategorySummary, 0, len(order))
	for _, id := range order {
		result = append(result, *byCategory[id])
	}
	return result
}

// windowDateLayouts are the formats test_window_start/test_window_end actually arrive in: a full
// RFC3339 timestamp from the API, or the bare "YYYY-MM-DDTHH:mm" a <input type="datetime-local">
// submits (no seconds, no offset), or a plain date. Tried in order; the first that parses wins.
var windowDateLayouts = []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02"}

func parseWindowDate(v string) (time.Time, bool) {
	for _, layout := range windowDateLayouts {
		if t, err := time.Parse(layout, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// buildScopeWindowSentence composes the "Between day X and day Y, ..." sentence the scope section
// opens with, in labels' own wording. Empty whenever start or end is missing or does not parse as
// one of windowDateLayouts: a sentence built from a date it could not really parse would be worse
// than no sentence at all, and the engagement's own raw dates still render elsewhere regardless.
func buildScopeWindowSentence(start, end *string, labels Labels) string {
	if start == nil || end == nil || *start == "" || *end == "" {
		return ""
	}
	s, ok := parseWindowDate(*start)
	if !ok {
		return ""
	}
	e, ok := parseWindowDate(*end)
	if !ok {
		return ""
	}
	return fmt.Sprintf(labels.ScopeWindowSentence, labels.FormatDate(s), labels.FormatDate(e))
}

// buildNISTProvenance composes the crosswalk's own citable source line, once per document, citing
// all three axes a composed control depends on (task COMPLIANCE-PROVENANCE-LICENSE): the NIST
// revision, the crosswalk's own version, and the CWE version the crosswalk's own mappings were
// built against -- cweVersion comes from the crosswalk's own cwe_version field (loader.go), never
// hard-coded here, so a future crosswalk edit that bumps it changes the report with no writer-side
// change needed. Empty when any of the three is empty, which only happens when a caller builds
// Input by hand without setting them (loader.go's own LoadInput always sets all three, or fails the
// whole load, since compliance.LoadNISTCrosswalk returning an error is a real error, not a silent
// blank) -- a partial citation would misstate what the mapping was actually built against, so this
// omits the whole line rather than citing two axes and silently dropping the third.
func buildNISTProvenance(nistRevision, crosswalkVersion, cweVersion string, labels Labels) string {
	if nistRevision == "" || crosswalkVersion == "" || cweVersion == "" {
		return ""
	}
	return fmt.Sprintf(labels.NISTProvenanceFormat, nistRevision, crosswalkVersion, cweVersion)
}

// buildNISTControlsText composes the discrete NIST 800-53 line a finding's detail renders just under
// its title (task COMPLIANCE-NIST-SLICE section 3): "relacionar, não certificar," and the wording
// itself is what carries each link's own confidence, never a "confidence: X" label bolted onto a flat
// list. controls is already sorted by DeriveNISTControls, so the two loops below produce the same
// order every time.
//
// A high-confidence link (mitigates or supports, though every high-confidence link in the shipped
// crosswalk happens to be mitigates) is stated as related, comma-joined into one sentence naming
// every one of them. A conditional link is never stated with that same firmness -- CLAUDE.md's own
// "relacionar, não certificar" applies doubly to a link the crosswalk itself was not sure enough about
// to call unconditional -- so each renders its own softer sentence, naming the one condition under
// which the crosswalk says the link holds; two conditional controls get two sentences, since their
// conditions are not generally the same text and collapsing them would blur which condition belongs
// to which control. Returns "" when controls is empty, the honest-blank case ComposeControls itself
// already produces for a finding whose CWEs the crosswalk has nothing for and that has no curated
// addition either.
//
// A trailing NISTControlsCurated sentence is appended whenever at least one control carries
// Curated (task COMPLIANCE-OVERRIDE-CHECKPOINT section 3's "deve ser visível que houve curadoria"):
// one note for the whole set, not per control, since the report's job is to disclose that a human
// reviewed the mapping, not to relitigate which control that touched.
func buildNISTControlsText(controls []compliance.ComposedControl, labels Labels) string {
	if len(controls) == 0 {
		return ""
	}

	var affirmed []string
	var conditionalSentences []string
	curated := false
	for _, c := range controls {
		if c.Curated {
			curated = true
		}
		if c.Confidence == "high" {
			affirmed = append(affirmed, c.ControlID)
			continue
		}
		conditional := fmt.Sprintf(labels.NISTControlsConditional, c.ControlID, c.Condition)
		conditionalSentences = append(conditionalSentences, conditional)
	}

	var sentences []string
	if len(affirmed) > 0 {
		sentences = append(sentences, fmt.Sprintf(labels.NISTControlsAffirmed, strings.Join(affirmed, ", ")))
	}
	sentences = append(sentences, conditionalSentences...)
	if curated {
		sentences = append(sentences, labels.NISTControlsCurated)
	}
	return strings.Join(sentences, " ")
}

// buildPrivacyArticlesText composes the discrete LGPD/GDPR article line a finding's detail renders
// just under its title (task PRIVACY-CROSSWALK), PrivacyArticles' own counterpart to
// buildNISTControlsText: "nexo potencial, não infração" -- controls carries an article per
// potentially-related nexus, never a certification that the article was actually violated or that
// personal data was even involved (compliance.PrivacyReadingCaveat, printed once elsewhere in the
// document, is what carries that disclaimer). framework picks the law phrase (labels.PrivacyLawLGPD
// or PrivacyLawGDPR) every sentence this call produces uses throughout, since one call always
// concerns exactly one law -- a finding with both LGPD and GDPR blocks gets two separate calls, one
// per RenderedComplianceBlock, never a mixed sentence naming both laws at once.
//
// A high-confidence link states the potential nexus directly, comma-joined into one sentence naming
// every one of them; a conditional link is never stated with that same firmness, the same "relacionar,
// não certificar" reasoning buildNISTControlsText already follows for NIST -- each renders its own
// softer sentence naming the one condition under which the crosswalk says the nexus holds. Returns ""
// when controls is empty, the honest-blank case ResolveArticles itself already produces for a finding
// whose CWEs map to no privacy nexus, or whose nexuses resolve to no article for this framework.
//
// Unlike buildNISTControlsText, there is no trailing curated-disclosure sentence: LGPD and GDPR have
// no override route yet (task PRIVACY-CROSSWALK's own explicit boundary, httpapi's own
// validComplianceFrameworks stays {NIST}), so every control this function ever sees has Curated
// false, and there is nothing to disclose.
func buildPrivacyArticlesText(framework string, controls []compliance.ComposedControl, labels Labels) string {
	if len(controls) == 0 {
		return ""
	}
	lawPhrase := labels.PrivacyLawLGPD
	if framework == compliance.FrameworkGDPR {
		lawPhrase = labels.PrivacyLawGDPR
	}

	var affirmed []string
	var conditionalSentences []string
	for _, c := range controls {
		if c.Confidence == "high" {
			affirmed = append(affirmed, c.ControlID)
			continue
		}
		conditional := fmt.Sprintf(labels.PrivacyArticlesConditional, lawPhrase, c.ControlID, c.Condition)
		conditionalSentences = append(conditionalSentences, conditional)
	}

	var sentences []string
	if len(affirmed) > 0 {
		sentences = append(sentences, fmt.Sprintf(labels.PrivacyArticlesAffirmed, lawPhrase, strings.Join(affirmed, ", ")))
	}
	sentences = append(sentences, conditionalSentences...)
	return strings.Join(sentences, " ")
}

// buildPrivacyProvenance composes LGPD/GDPR's own citable source line (task PRIVACY-CROSSWALK),
// buildNISTProvenance's own counterpart: crosswalkVersion and cweVersion are the privacy crosswalk's
// own two axes (live: compliance.LoadPrivacyCrosswalk; released: the frozen row's own
// crosswalk_version/cwe_version, store.FrameworkProvenance -- the same released/draft split
// SELECTION-2-FREEZE already gives NIST). The law reference itself (compliance.LawLGPD or LawGDPR) is
// not one of provenance's own stored axes -- frozenProvenanceAxesForFramework's own doc comment
// explains why: it is a fixed Go constant, never versioned per release, so it is resolved here, by
// framework, at render time, identically for a draft and for a report released any number of years
// ago. Empty when either axis is empty, the same "no partial citation" rule buildNISTProvenance
// already follows.
func buildPrivacyProvenance(framework, crosswalkVersion, cweVersion string, labels Labels) string {
	if crosswalkVersion == "" || cweVersion == "" {
		return ""
	}
	lawReference := compliance.LawLGPD
	if framework == compliance.FrameworkGDPR {
		lawReference = compliance.LawGDPR
	}
	return fmt.Sprintf(labels.PrivacyProvenanceFormat, lawReference, crosswalkVersion, cweVersion)
}

// buildComplianceText is buildFindingDetail's own dispatch point (task SELECTION-2), one per
// compliance framework, mirroring store.ComposedControlsForFramework's own dispatch exactly:
// compliance.FrameworkNIST80053 reaches buildNISTControlsText, unchanged, so NIST's own text stays
// byte-identical to before this dispatch existed; FrameworkLGPD/FrameworkGDPR reach
// buildPrivacyArticlesText (task PRIVACY-CROSSWALK); any other framework -- store.
// ComposedControlsForFramework already returns nil for it -- renders no text here either, never an
// error. Extending this to a new framework is one more case, matching the store's own dispatch one
// for one.
func buildComplianceText(framework string, controls []compliance.ComposedControl, labels Labels) string {
	switch framework {
	case compliance.FrameworkNIST80053:
		return buildNISTControlsText(controls, labels)
	case compliance.FrameworkLGPD, compliance.FrameworkGDPR:
		return buildPrivacyArticlesText(framework, controls, labels)
	default:
		return ""
	}
}

// buildComplianceProvenance is buildComplianceText's own provenance-line counterpart, dispatched the
// same way, reading framework's own entry out of provenance (Input.ComplianceProvenance, task
// SELECTION-2-FREEZE's own generalization of what used to be three flat NIST-only strings).
// provenance[framework] on a map with no entry for framework is Go's own zero value,
// FrameworkProvenance{}'s three empty strings, which buildNISTProvenance/buildPrivacyProvenance both
// already treat as "nothing to cite" rather than a partial one.
func buildComplianceProvenance(
	framework string, provenance map[string]store.FrameworkProvenance, labels Labels,
) string {
	switch framework {
	case compliance.FrameworkNIST80053:
		p := provenance[framework]
		return buildNISTProvenance(p.NISTRevision, p.CrosswalkVersion, p.CWEVersion, labels)
	case compliance.FrameworkLGPD, compliance.FrameworkGDPR:
		p := provenance[framework]
		return buildPrivacyProvenance(framework, p.CrosswalkVersion, p.CWEVersion, labels)
	default:
		return ""
	}
}

// severitySummaryOrder is the findings-summary sentence's own fixed severity order, matching every
// other severity-ordered listing in this package (markdown.go's coverageStatusOrder is the same
// idea for coverage): critical to info, never a map's own nondeterministic order.
var severitySummaryOrder = []domain.Severity{
	domain.SeverityCritical, domain.SeverityHigh, domain.SeverityMedium, domain.SeverityLow, domain.SeverityInfo,
}

// verificationSummaryOrder is the order the summary's verification states are read in, worst news
// first: a finding that was fixed and came back is what a reader of a page taken out of context has to
// meet before the fixed ones, not after them. Never alphabetical, and never the enum's own declaration
// order, both of which would bury reopened between fixed and open.
var verificationSummaryOrder = []domain.VerificationStatus{
	domain.VerificationReopened, domain.VerificationOpen,
	domain.VerificationPartiallyFixed, domain.VerificationFixed,
}

// buildFindingsSummary composes the "N findings were identified, distributed across severities:" lead
// sentence that opens the findings matrix, plus the table that follows it: one row per (effective
// severity, verification status) pair that actually occurs, counted over the very rows the matrix
// lists, so the summary can never describe a population the table below it does not show.
//
// Effective severity is SeverityAdjusted when the row has one and Severity otherwise -- the same
// precedence the matrix's own row colouring applies. The matrix keeps showing the transition ("High →
// Medium"); the summary counts the destination, which is the severity the finding is answered for.
//
// Both results are empty when there are no findings at all: announcing zero findings in a report that
// also shows Labels.NoFindings under the matrix itself would say the same thing twice, worse the
// second time. There is no total row either -- the sentence right above already says it, and a
// printed repetition is one more thing that can disagree with itself; what keeps the two in step is a
// test, not redundancy on the page.
func buildFindingsSummary(groups []AssetGroup, labels Labels) (string, []FindingsSummaryRow) {
	type cell struct {
		severity     domain.Severity
		verification domain.VerificationStatus
	}
	counts := make(map[cell]int, len(severitySummaryOrder)*len(verificationSummaryOrder))
	total := 0
	for _, g := range groups {
		for _, row := range g.Matrix {
			sev := domain.Severity(row.Severity)
			if row.SeverityAdjusted != nil {
				sev = domain.Severity(*row.SeverityAdjusted)
			}
			counts[cell{sev, domain.VerificationStatus(row.VerificationStatus)}]++
			total++
		}
	}
	if total == 0 {
		return "", nil
	}

	rows := make([]FindingsSummaryRow, 0, len(counts))
	for _, sev := range severitySummaryOrder {
		for _, status := range verificationSummaryOrder {
			n := counts[cell{sev, status}]
			if n == 0 {
				continue
			}
			rows = append(rows, FindingsSummaryRow{
				Severity:     labels.SeverityLabel(string(sev)),
				Count:        n,
				Verification: labels.VerificationLabel(string(status)),
			})
		}
	}
	intro := labels.FindingsSummarySentence
	if total == 1 {
		intro = labels.FindingsSummarySentenceOne
	}
	return fmt.Sprintf(intro, total), rows
}
