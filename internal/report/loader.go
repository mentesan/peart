package report

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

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
func LoadInput(
	ctx context.Context, st *store.Store, engagementID, profileID, renditionRoot, installationRoot string,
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

	// Loaded once for the whole document, not per finding: every finding's own NIST controls come
	// from the same crosswalk, and compliance.LoadNISTCrosswalk parses a small embedded file with no
	// per-call variance -- task COMPLIANCE-NIST-SLICE.
	nistCrosswalk, err := compliance.LoadNISTCrosswalk()
	if err != nil {
		return Input{}, nil, nil, fmt.Errorf("report: load NIST crosswalk: %w", err)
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
			images = append(images, FindingImage{ID: a.ID, Caption: a.Caption})
		}

		cwes, err := findingCWEs(ctx, st, f.ID)
		if err != nil {
			return Input{}, nil, nil, fmt.Errorf("report: load techniques of finding %s: %w", f.ID, err)
		}

		findings = append(findings, ResolvedFinding{
			Snapshot:           snapshot,
			VerificationStatus: f.VerificationStatus,
			Disposition:        f.Disposition,
			DispositionReason:  f.DispositionReason,
			RemediationDueOn:   f.RemediationDueOn,
			FieldOverrides:     overrides,
			Images:             images,
			NISTControls:       compliance.DeriveNISTControls(nistCrosswalk, cwes),
		})
		revisionIDs = append(revisionIDs, *f.PublishedRevisionID)
	}

	in := Input{
		Profile: profile, Sections: sections, FieldDefaults: fieldDefaults,
		Client: client, Contacts: contacts, Engagement: engagement, Assets: assets,
		Findings: findings, Coverage: coverage, ReleasedVersions: releasedVersions,
		HeaderImagePosition: headerPosition, Installation: installation,
		NISTCrosswalkVersion: nistCrosswalk.Version, NISTRevision: nistCrosswalk.NISTRevision,
	}
	if coverImage != nil {
		in.CoverImageID = coverImage.ID
	}
	if headerImage != nil {
		in.HeaderImageID = headerImage.ID
	}
	return in, reportAssets, revisionIDs, nil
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
				continue
			}
			return nil, fmt.Errorf("report: load rendition of evidence %s: %w", item.ID, err)
		}
		// G304 false positive: rendition.StoragePath is server-assigned (internal/store/
		// rendition.go's own generateRendition, engagementID+"/"+ULID), never a client-supplied
		// filename -- same pattern internal/portal/download.go's own GetRenditionContent documents.
		data, err := os.ReadFile(filepath.Join(renditionRoot, filepath.FromSlash(rendition.StoragePath))) //nolint:gosec
		if err != nil {
			return nil, fmt.Errorf("report: read rendition of evidence %s: %w", item.ID, err)
		}
		out = append(out, Asset{ID: item.ID, MIME: item.MIME, Data: data, Caption: item.Caption})
	}
	return out, nil
}

// findingCWEsLocale is the locale findingCWEs asks store.GetTechnique for. Any accepted locale would
// do: a technique's own Mappings are frozen-spine, identical across every locale that translates it
// (internal/techniques.Technique's own doc comment), so the CWEs this collects never depend on which
// one is requested here -- "en" only because it is guaranteed to exist (i18n.DefaultLocale's own
// value, not imported directly: docs/... labels.go's own doc comment on why internal/report never
// imports internal/i18n).
const findingCWEsLocale = "en"

// findingCWEs returns the distinct CWE ids named by every technique findingID is linked to
// (store.ListFindingTechniques, then store.GetTechnique per link for its own Mappings), the live
// input compliance.DeriveNISTControls resolves into a finding's own NIST controls -- task
// COMPLIANCE-NIST-SLICE section 2's "o achado herda os CWEs das técnicas vinculadas... e portanto
// herda os controles NIST derivados, vivo." Nothing here is stored; a fresh generation always re-reads
// the finding's own current links, so relinking a technique or editing the crosswalk changes the next
// report without touching the finding itself.
func findingCWEs(ctx context.Context, st *store.Store, findingID string) ([]string, error) {
	links, err := st.ListFindingTechniques(ctx, findingID)
	if err != nil {
		return nil, fmt.Errorf("list linked techniques: %w", err)
	}

	seen := make(map[string]bool)
	var cwes []string
	for _, link := range links {
		detail, err := st.GetTechnique(ctx, link.TechniqueID, findingCWEsLocale)
		if err != nil {
			return nil, fmt.Errorf("load technique %s: %w", link.TechniqueID, err)
		}
		for _, m := range detail.Mappings {
			if m.Framework != "CWE" || seen[m.Code] {
				continue
			}
			seen[m.Code] = true
			cwes = append(cwes, m.Code)
		}
	}
	return cwes, nil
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
