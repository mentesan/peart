// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/mentesan/peart/internal/compliance"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

// loadPageSize bounds each keyset page LoadInput fetches while walking every finding or coverage
// row an engagement has. It has nothing to do with any HTTP page size (httpapi's own MaxLimit):
// LoadInput is not paginating a response, it is exhausting a cursor internally, and always ends up
// reading every row regardless of what this constant is set to.
const loadPageSize = 200

// LoadInput assembles the Input Resolve needs for engagementID's published findings against
// profileID, and the rendition assets Render needs to embed alongside it. It is the "caller" every
// doc comment in model.go and render.go describes but never implements itself: Resolve does no I/O
// of its own, and Render's EvidencePaths is "built by the caller, from whatever renditions this
// render job staged into its own working directory." This function is that caller, run once per
// generation job by the queue.
//
// Only a finding with a published revision is included -- docs/ux-flows.md section 8 step 3, "eles
// entrarão pela última revisão publicada e não pela cópia de trabalho" -- regardless of whether its
// working copy has since drifted from that revision: PublicationPublishedWithPendingChanges still
// counts, only PublicationDraft (no revision at all) is excluded. VerificationStatus, Disposition
// and DispositionReason are read live off the working-copy row LoadInput already has from listing
// findings, never off the frozen snapshot: ADR 0006 keeps those three fields deliberately mutable
// after publication, the same choice GetPublishedSnapshot's own doc comment and
// internal/portal/read.go both already make for the same reason. RemediationDueOn joined that list
// in task 16.7: it is now set once, by report release, completely decoupled from publication, so a
// finding published before its first release must not freeze a permanent nil into every report ever
// rendered from that revision afterward.
//
// Only image evidence with a rendition already on disk is embedded, read from renditionRoot --
// internal/store.GenerateRenditions' own write target, wired in from Publish (task 7.4's other
// half). Evidence with no rendition yet -- an item added after the finding's most recent publish,
// since GenerateRenditions only ever runs from the publish handler -- is silently absent from the
// report rather than blocking generation on it, the same "drop what cannot be vouched for" rule
// GenerateHTML's own resolveImg already applies to a dangling evidence: reference it was never
// staged for.
//
// The third return value is every included finding's PublishedRevisionID, in no particular order:
// task 7.5's delivery manifest, docs/prd.md section 12.1's "revisões incluídas." It is not part of
// Input or ResolvedFinding -- Resolve has no use for a revision's own id, only its content -- so
// LoadInput hands it back separately, for FinalizeGeneratedReport to record once rendering succeeds.
// reportID is the row this document is being assembled for -- queue.go's own job.ReportID for an
// ordinary generation, empty for a caller with no report context at all (a test that never creates a
// generated_report row). It exists so a document assembled for a report that turns out to already be
// released (task COMPLIANCE-FROZEN-PROVENANCE) cites that release's own frozen NIST crosswalk
// provenance rather than whatever the live crosswalk says today -- see the NIST provenance block
// below. An ordinary, still-unreleased generation (every call queue.go's run() makes today) is
// unaffected: reportID then names a freshly created, unreleased row, and provenance stays live exactly
// as before this parameter existed.
func LoadInput(
	ctx context.Context, st *store.Store, engagementID, profileID, reportID, renditionRoot, installationRoot string,
) (Input, []Asset, []string, error) {
	profile, err := st.GetReportProfile(ctx, profileID)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load profile %s: %w", profileID, err)
	}
	sections, err := st.ListReportProfileSections(ctx, profileID)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load sections of profile %s: %w", profileID, err)
	}
	fieldDefaults, err := st.ListReportProfileFields(ctx, profileID)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load field defaults of profile %s: %w", profileID, err)
	}

	engagement, err := st.GetEngagement(ctx, engagementID)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load engagement %s: %w", engagementID, err)
	}
	client, err := st.GetClient(ctx, engagement.ClientID)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load client %s: %w", engagement.ClientID, err)
	}
	contacts, err := st.ListClientContacts(ctx, engagement.ClientID)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load contacts of client %s: %w", engagement.ClientID, err)
	}
	assets, err := st.ListAssets(ctx, engagementID)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load assets of engagement %s: %w", engagementID, err)
	}
	coverage, err := listAllCoverage(ctx, st, engagementID)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load coverage of engagement %s: %w", engagementID, err)
	}
	releasedVersions, err := st.ListReleasedReportVersions(ctx, engagementID)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load released versions of engagement %s: %w", engagementID, err)
	}
	coverImage, headerImage, headerPosition, installation, err :=
		loadCoverAndHeaderImages(ctx, st, engagement, installationRoot)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load cover/header images of engagement %s: %w", engagementID, err)
	}

	all, err := listAllFindings(ctx, st, engagementID)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load findings of engagement %s: %w", engagementID, err)
	}

	// enabledFrameworks is engagementID's own compliance-framework set (task SELECTION-2), fetched
	// once for the whole document, not per finding -- every finding below composes against the same
	// set when this document is still a draft (released is false below). Always includes
	// compliance.FrameworkNIST80053 first (GetEnabledComplianceFrameworks' own doc comment); today it
	// is the only entry any real engagement has, since nothing yet lets an operator opt into a
	// privacy framework through the interface (task SELECTION-3, not landed).
	enabledFrameworks, err := st.GetEnabledComplianceFrameworks(ctx, engagementID)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf(
			"report: load enabled compliance frameworks of engagement %s: %w", engagementID, err)
	}

	// nistCrosswalk is loaded once for the whole document, not per finding, purely to report its own
	// Version/NISTRevision/CWEVersion as this document's live provenance line -- overridden below when
	// reportID names an already-released report. Every finding's own composed controls below load and
	// derive against the same crosswalk again, inside st.ComposedControlsForFramework, since that call
	// is also the one place overrides get applied and there is no cheaper way to get both without
	// loading it twice -- compliance.LoadNISTCrosswalk parses a small embedded file with no per-call
	// variance, so the duplicate load costs nothing that matters.
	nistCrosswalk, err := compliance.LoadNISTCrosswalk()
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load NIST crosswalk: %w", err)
	}
	provenance := map[string]store.FrameworkProvenance{
		compliance.FrameworkNIST80053: {
			CrosswalkVersion: nistCrosswalk.Version,
			NISTRevision:     nistCrosswalk.NISTRevision,
			CWEVersion:       nistCrosswalk.CWEVersion,
		},
	}

	// privacyCrosswalk is loaded once for the whole document too, the same "load once, not per
	// finding" shape nistCrosswalk above already follows, but only when LGPD or GDPR is actually
	// enabled (task PRIVACY-CROSSWALK): an engagement that never opts into either never touches this
	// embedded file, and provenance gets no LGPD/GDPR entry at all -- buildComplianceProvenance's own
	// zero-value handling then correctly omits a provenance line for a framework this document never
	// composed anything for. Both LGPD and GDPR, when both are enabled, share the one load: they
	// derive from the same crosswalk file (compliance.PrivacyCrosswalk's own doc comment,
	// "law-agnostic"), only the law citation each one's own provenance line names differs, resolved
	// by framework at render time (buildPrivacyProvenance), never stored here.
	if hasPrivacyFramework(enabledFrameworks) {
		privacyCrosswalk, err := compliance.LoadPrivacyCrosswalk()
		if err != nil {
			return Input{}, nil, nil, fmt.Errorf("report: load privacy crosswalk: %w", err)
		}
		for _, fw := range enabledFrameworks {
			if fw != compliance.FrameworkLGPD && fw != compliance.FrameworkGDPR {
				continue
			}
			provenance[fw] = store.FrameworkProvenance{
				CrosswalkVersion: privacyCrosswalk.Version, CWEVersion: privacyCrosswalk.CWEVersion,
			}
		}
	}

	// released decides, below, both which provenance a finding's ComplianceBlocks cite and how those
	// blocks are built at all: a report already released cites its own frozen provenance and its own
	// frozen controls instead of the live crosswalk and a fresh live composition (task
	// COMPLIANCE-FROZEN-PROVENANCE for the provenance half, generalized to the controls themselves by
	// task SELECTION-2-FREEZE's own second commit) -- "o congelado fica congelado" now applies to what
	// a finding's compliance section actually says, not only to the crosswalk line under it. An
	// override edited after release, or a framework toggled on or off after release, changes what a
	// fresh draft would compose but never what an already-released report goes on to render, for as
	// long as it stays released. A report never yet released (released stays false) is entirely
	// unaffected: provenance stays the live crosswalk above, and the per-finding loop below composes
	// live, exactly as before this task.
	var released bool
	if reportID != "" {
		var frozenProvenance map[string]store.FrameworkProvenance
		frozenProvenance, released, err = st.ComplianceProvenanceForReport(ctx, engagementID, reportID)
		if err != nil {
			return Input{}, nil, nil, fmt.Errorf("report: load compliance provenance of report %s: %w", reportID, err)
		}
		if released {
			provenance = frozenProvenance
		}
	}

	// frozenControlsByFinding groups reportID's own frozen rows by finding then framework, fetched
	// once for the whole document -- the same "one read, not N" shape enabledFrameworks and
	// nistCrosswalk above already follow -- rather than once per finding. Left nil when the report is
	// not released; the per-finding loop below only ever consults it when released is true.
	var frozenControlsByFinding map[string]map[string][]compliance.ComposedControl
	if released {
		frozenControls, err := st.ListGeneratedReportComplianceControls(ctx, reportID)
		if err != nil {
			return Input{}, nil, nil, fmt.Errorf("report: load frozen compliance controls of report %s: %w", reportID, err)
		}
		frozenControlsByFinding = make(map[string]map[string][]compliance.ComposedControl)
		for _, c := range frozenControls {
			byFramework, ok := frozenControlsByFinding[c.FindingID]
			if !ok {
				byFramework = make(map[string][]compliance.ComposedControl)
				frozenControlsByFinding[c.FindingID] = byFramework
			}
			byFramework[c.Framework] = append(byFramework[c.Framework], compliance.ComposedControl{
				Framework: c.Framework, ControlID: c.Control, Relation: c.Relation,
				Confidence: c.Confidence, Condition: c.Condition, Curated: c.Curated,
			})
		}
	}

	// reportGeneratedAt is this row's own generated_at, fixed at CreateGeneratedReport, well before
	// this call -- task REPORT-SIGNED-IMPORT item 1's own Document.ReleaseIdentifier reads it, never
	// time.Now(), so that Resolve stays the pure function of Input its own doc comment requires.
	var reportGeneratedAt string
	if reportID != "" {
		generatedReport, err := st.GetGeneratedReport(ctx, engagementID, reportID)
		if err != nil {
			return Input{}, nil, nil, fmt.Errorf("report: load generated report %s: %w", reportID, err)
		}
		reportGeneratedAt = generatedReport.GeneratedAt
	}

	var findings []ResolvedFinding
	var reportAssets []Asset
	var revisionIDs []string
	if coverImage != nil {
		reportAssets = append(reportAssets, *coverImage)
	}
	if headerImage != nil {
		reportAssets = append(reportAssets, *headerImage)
	}
	for _, f := range all {
		if f.PublishedRevisionID == nil {
			continue
		}

		snapshot, err := st.GetPublishedSnapshot(ctx, engagementID, f.ID)
		if err != nil {
			return Input{}, nil, nil, fmt.Errorf("report: load published snapshot of finding %s: %w", f.ID, err)
		}
		overrides, err := st.ListReportProfileFieldOverrides(ctx, profileID, f.ID)
		if err != nil {
			return Input{}, nil, nil, fmt.Errorf("report: load field overrides of finding %s: %w", f.ID, err)
		}
		assetsForFinding, err := loadFindingAssets(ctx, st, engagementID, f.ID, renditionRoot)
		if err != nil {
			return Input{}, nil, nil, err
		}
		reportAssets = append(reportAssets, assetsForFinding...)

		images := make([]FindingImage, 0, len(assetsForFinding))
		for _, a := range assetsForFinding {
			images = append(images, FindingImage{ID: a.ID, Caption: a.Caption, Unavailable: a.Unavailable})
		}

		// A released report's own ComplianceBlocks come from what that release actually froze
		// (frozenControlsByFinding, grouped above), one block per framework that froze anything for
		// this finding -- never from enabledFrameworks, which answers "enabled now," not "enabled and
		// frozen then." A draft still composes live, one block per enabled framework regardless of
		// whether that framework's own compositor -- store.ComposedControlsForFramework's own dispatch
		// -- found anything to derive (task SELECTION-2), exactly as before this task:
		// buildComplianceText (model.go) is what decides per block whether any of this actually
		// renders, the same gate a single always-present NIST block relied on before that loop existed.
		var complianceBlocks []FindingComplianceBlock
		if released {
			byFramework := frozenControlsByFinding[f.ID]
			for _, fw := range sortedFrameworkKeys(byFramework) {
				complianceBlocks = append(complianceBlocks, FindingComplianceBlock{Framework: fw, Controls: byFramework[fw]})
			}
		} else {
			for _, fw := range enabledFrameworks {
				controls, err := st.ComposedControlsForFramework(ctx, engagementID, f.ID, fw)
				if err != nil {
					return Input{}, nil, nil, fmt.Errorf("report: compose %s controls of finding %s: %w", fw, f.ID, err)
				}
				complianceBlocks = append(complianceBlocks, FindingComplianceBlock{Framework: fw, Controls: controls})
			}
		}

		findings = append(findings, ResolvedFinding{
			Snapshot:           snapshot,
			VerificationStatus: f.VerificationStatus,
			Disposition:        f.Disposition,
			DispositionReason:  f.DispositionReason,
			RemediationDueOn:   f.RemediationDueOn,
			FieldOverrides:     overrides,
			Images:             images,
			ComplianceBlocks:   complianceBlocks,
		})
		revisionIDs = append(revisionIDs, *f.PublishedRevisionID)
	}

	// The retest summary must not claim a retest that never happened (ADR 0018): with a date it says
	// the states reflect one, without it that they reflect the initial test. Loaded for every report,
	// like everything else here, rather than on a branch that would only run for one kind.
	latestRetestAt, err := st.LatestRetestAt(ctx, engagementID)
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load latest retest of engagement %s: %w", engagementID, err)
	}

	in := Input{
		Profile: profile, Sections: sections, FieldDefaults: fieldDefaults,
		Client: client, Contacts: contacts, Engagement: engagement, Assets: assets,
		Findings: findings, Coverage: coverage, ReleasedVersions: releasedVersions,
		HeaderImagePosition: headerPosition, Installation: installation,
		ComplianceProvenance: provenance,
		ReportID:             reportID,
		ReportGeneratedAt:    reportGeneratedAt,
		LatestRetestAt:       latestRetestAt,
	}
	if coverImage != nil {
		in.CoverImageID = coverImage.ID
	}
	if headerImage != nil {
		in.HeaderImageID = headerImage.ID
	}
	return in, reportAssets, revisionIDs, nil
}

// sortedFrameworkKeys returns byFramework's own keys in a fixed, deterministic order --
// compliance.FrameworkNIST80053 first when present, then every other key alphabetically -- the same
// NIST-first order GetEnabledComplianceFrameworks already gives the live path, applied here to a
// map's own inherently unordered keys so a released finding's frozen ComplianceBlocks render in the
// identical order every time, not whatever Go's own map iteration happens to produce.
func sortedFrameworkKeys(byFramework map[string][]compliance.ComposedControl) []string {
	keys := make([]string, 0, len(byFramework))
	for k := range byFramework {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i] == compliance.FrameworkNIST80053 {
			return true
		}
		if keys[j] == compliance.FrameworkNIST80053 {
			return false
		}
		return keys[i] < keys[j]
	})
	return keys
}

// hasPrivacyFramework reports whether frameworks names LGPD or GDPR -- the guard LoadInput uses to
// decide whether the privacy crosswalk is worth loading at all for this document's live provenance.
// Mirrors internal/store/compliance.go's own hasEnabledPrivacyFramework, kept separate on purpose:
// this package's own predicate over its own local enabledFrameworks slice, not a shared reference
// across the store/report boundary.
func hasPrivacyFramework(frameworks []string) bool {
	for _, f := range frameworks {
		if f == compliance.FrameworkLGPD || f == compliance.FrameworkGDPR {
			return true
		}
	}
	return false
}

// coverImageAssetID and headerImageAssetID are this document's own reserved evidence:<id> keys for
// its resolved cover/header image, in the same id space loadFindingAssets' own evidence ULIDs live
// in -- never colliding with one, since a real evidence id is always a 26-character Crockford-base32
// ULID and neither of these has that shape.
const (
	coverImageAssetID  = "report-cover-image"
	headerImageAssetID = "report-header-image"
)

// loadCoverAndHeaderImages resolves and stages this document's own effective cover and header
// image: engagement's own override (store.Engagement.CoverImagePath/HeaderImagePath) when present,
// else the installation's own default (store.InstallationSettings), else neither. headerPosition
// resolves the same way, independently of whether a header image actually exists -- the same
// "position and image tracked separately" shape store.Engagement itself already keeps. Either
// returned *Asset is nil when no image applies at either level; a caller appends only the non-nil
// ones to its own []Asset slice, the same "no dangling reference" discipline loadFindingAssets
// already follows for evidence with no rendition yet.
//
// installation is also returned, unmodified: this is the one place LoadInput fetches
// store.InstallationSettings at all, and task 2a's own nine narrative defaults need the same row
// this function already loaded for the image fields, not a second SELECT for the same singleton.
func loadCoverAndHeaderImages(
	ctx context.Context, st *store.Store, engagement store.Engagement, installationRoot string,
) (cover, header *Asset, headerPosition string, installation store.InstallationSettings, err error) {
	installation, err = st.GetInstallationSettings(ctx)
	if err != nil {
		return nil, nil, "", store.InstallationSettings{}, fmt.Errorf("load installation settings: %w", err)
	}

	switch {
	case engagement.CoverImagePath != nil:
		data, mime, readErr := st.ReadEngagementCoverImage(ctx, engagement.ID, installationRoot)
		if readErr != nil {
			return nil, nil, "", store.InstallationSettings{}, fmt.Errorf("read engagement cover image: %w", readErr)
		}
		cover = &Asset{ID: coverImageAssetID, MIME: mime, Data: data}
	case installation.CoverImagePath != nil:
		data, mime, readErr := st.ReadCoverImage(ctx, installationRoot)
		if readErr != nil {
			return nil, nil, "", store.InstallationSettings{}, fmt.Errorf("read installation cover image: %w", readErr)
		}
		cover = &Asset{ID: coverImageAssetID, MIME: mime, Data: data}
	}

	switch {
	case engagement.HeaderImagePath != nil:
		data, mime, readErr := st.ReadEngagementHeaderImage(ctx, engagement.ID, installationRoot)
		if readErr != nil {
			return nil, nil, "", store.InstallationSettings{}, fmt.Errorf("read engagement header image: %w", readErr)
		}
		header = &Asset{ID: headerImageAssetID, MIME: mime, Data: data}
	case installation.HeaderImagePath != nil:
		data, mime, readErr := st.ReadHeaderImage(ctx, installationRoot)
		if readErr != nil {
			return nil, nil, "", store.InstallationSettings{}, fmt.Errorf("read installation header image: %w", readErr)
		}
		header = &Asset{ID: headerImageAssetID, MIME: mime, Data: data}
	}

	headerPosition = "left"
	switch {
	case engagement.HeaderImagePosition != nil:
		headerPosition = *engagement.HeaderImagePosition
	case installation.HeaderImagePosition != "":
		headerPosition = installation.HeaderImagePosition
	}

	return cover, header, headerPosition, installation, nil
}

// loadFindingAssets returns one report.Asset per image evidence item findingID has a rendition for.
// evidence.Render never changes an image's MIME type (input "image/jpeg" stays "image/jpeg" on the
// way out; see its own outMIME := mime), so item.MIME -- the original evidence's MIME -- is also the
// rendition's, with no separate column anywhere recording it a second time.
func loadFindingAssets(ctx context.Context, st *store.Store, engagementID, findingID, renditionRoot string) ([]Asset, error) {
	items, err := st.ListEvidence(ctx, engagementID, findingID)
	if err != nil {
		return nil, fmt.Errorf("report: load evidence of finding %s: %w", findingID, err)
	}

	var out []Asset
	for _, item := range items {
		if item.Kind != evidence.KindImage {
			continue
		}
		rendition, err := st.GetEvidenceRendition(ctx, engagementID, item.ID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				// No rendition row is the ordinary state of evidence attached since the last
				// publish, not a loss: evidence_rendition holds one row per evidence
				// (migrations/0001_init.sql's idx_rendition_evidence) and only GenerateRenditions
				// writes it, at publish time. Marking this case would tell a client that a
				// screenshot the pentester attached yesterday had gone missing. Deliberately not
				// the marker; see the report of ticket THE-UNAVAILABLE-EVIDENCE-SAYS-SO.
				continue
			}
			return nil, fmt.Errorf("report: load rendition of evidence %s: %w", item.ID, err)
		}
		// G304 false positive: rendition.StoragePath is server-assigned (internal/store/
		// rendition.go's own generateRendition, engagementID+"/"+ULID), never a client-supplied
		// filename -- same pattern internal/portal/download.go's own GetRenditionContent documents.
		data, err := os.ReadFile(filepath.Join(renditionRoot, filepath.FromSlash(rendition.StoragePath))) //nolint:gosec
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				out = append(out, unavailableAsset(item))
				continue
			}
			return nil, fmt.Errorf("report: read rendition of evidence %s: %w", item.ID, err)
		}
		out = append(out, Asset{ID: item.ID, MIME: item.MIME, Data: data, Caption: item.Caption})
	}
	return out, nil
}

// unavailableAsset is the one shape both absences collapse to: a rendition row that is not in the
// database and a rendition file that is not on disk mean the same thing to a reader, that this
// evidence cannot be shown, and docs/security-verification.md section 8 promises them the same
// marker. It carries the id so the marker can name what to ask the operator for, and the caption
// because the caption is the sentence that explains what the figure would have shown; dropping it
// leaves the prose around the figure hanging.
//
// It deliberately carries no MIME and no bytes. Those two absences are what keep stageAssets from
// writing a file and from putting the id in EvidencePaths, so there is no path by which an
// unavailable evidence resolves to an image.
func unavailableAsset(item store.Evidence) Asset {
	return Asset{ID: item.ID, Caption: item.Caption, Unavailable: true}
}

func listAllFindings(ctx context.Context, st *store.Store, engagementID string) ([]store.Finding, error) {
	var all []store.Finding
	after := ""
	for {
		page, err := st.ListFindings(ctx, engagementID, store.FindingFilter{}, "", after, loadPageSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < loadPageSize {
			return all, nil
		}
		after = page[len(page)-1].ID
	}
}

func listAllCoverage(ctx context.Context, st *store.Store, engagementID string) ([]store.Coverage, error) {
	var all []store.Coverage
	after := ""
	for {
		page, err := st.ListCoverage(ctx, engagementID, store.CoverageFilter{}, after, loadPageSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < loadPageSize {
			return all, nil
		}
		after = page[len(page)-1].ID
	}
}
