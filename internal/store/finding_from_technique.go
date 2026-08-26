package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// BuildFindingDefaultsFromTechnique resolves techniqueRef's own content in locale and returns a
// FindingInput with the fields a "new finding" form can pre-fill from it, everything else left at
// its zero value for the caller (asset, severity, and the rest have no natural technique-derived
// default). It only reads; nothing is written. The mapping, technique field -> FindingInput field:
//
//   - Title                <- Title (the frozen spine's own display name)
//   - TechnicalDescription <- Objective (a starting point, not a final description)
//   - Recommendation       <- Remediation
//   - ReferencesNote       <- References, formatted as one Markdown link per line
//     ("- [Title](URL)", with Publisher appended in parentheses when present) -- ReferencesNote is
//     rendered through the same restricted-Markdown pipeline every other content field is
//     (docs/security.md section 4.1), so a real link renders as one in the finished report.
func (s *Store) BuildFindingDefaultsFromTechnique(ctx context.Context, techniqueRef, locale string) (FindingInput, error) {
	detail, err := s.GetTechnique(ctx, techniqueRef, locale)
	if err != nil {
		return FindingInput{}, fmt.Errorf("store: build finding defaults from technique %s: %w", techniqueRef, err)
	}
	return FindingInput{
		Title:                detail.Title,
		TechnicalDescription: detail.Objective,
		Recommendation:       detail.Remediation,
		ReferencesNote:       formatTechniqueReferences(detail.References),
	}, nil
}

func formatTechniqueReferences(refs []TechniqueReference) string {
	if len(refs) == 0 {
		return ""
	}
	lines := make([]string, len(refs))
	for i, r := range refs {
		line := fmt.Sprintf("- [%s](%s)", r.Title, r.URL)
		if r.Publisher != "" {
			line += fmt.Sprintf(" (%s)", r.Publisher)
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// CreateFindingFromTechnique creates a new finding in engagementID, scoped to assetID, raised from
// techniqueID within methodologyStepID, in one transaction:
//
//  1. resolves techniqueID's own content in the engagement's own report locale
//     (engagement.report_locale -- the locale the eventual report actually renders in, independent
//     of whatever locale a pentester's own interface happens to be showing at the moment) and
//     freezes it as technique_snapshot: a JSON, immutable point-in-time copy (store.TechniqueDetail,
//     marshalled), the same "freeze what produced this, because it may change later" reasoning
//     finding_revision.snapshot already applies for a published finding (ADR 0006);
//  2. creates the finding through newFindingFromInput, the exact construction CreateFinding itself
//     uses, so in prevails over nothing -- every field it sets is what gets written -- with
//     origin_technique_id, origin_step_id and technique_snapshot added on top, the three fields
//     FindingInput has no room for since an ordinary caller must never be able to fabricate them;
//  3. marks (engagementID, assetID, methodologyStepID, techniqueID) tested_with_finding in
//     execution_coverage, attributed to createdBy. An empty reason is valid for this status --
//     requireReasonForStatus only ever requires one for not_tested and not_applicable -- so this
//     calls the tx-scoped upsertExecutionCoverage directly rather than the public
//     SetExecutionCoverage, which would open a second, nested transaction of its own.
//
// Returns the new finding's own id.
func (s *Store) CreateFindingFromTechnique(
	ctx context.Context, engagementID, assetID, methodologyStepID, techniqueID string,
	in FindingInput, createdBy *string,
) (findingID string, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireAssetInEngagement(ctx, tx, engagementID, assetID); err != nil {
			return err
		}

		locale, err := engagementReportLocale(ctx, tx, engagementID)
		if err != nil {
			return err
		}
		detail, err := getTechniqueDetail(ctx, tx, s, techniqueID, locale)
		if err != nil {
			return fmt.Errorf("resolve technique %s: %w", techniqueID, err)
		}
		snapshot, err := json.Marshal(detail)
		if err != nil {
			return fmt.Errorf("encode technique snapshot of %s: %w", techniqueID, err)
		}
		snapshotText := string(snapshot)

		seq, code, err := nextFindingSeq(ctx, tx, engagementID)
		if err != nil {
			return err
		}
		if in.AssetID == "" {
			in.AssetID = assetID
		}

		f := newFindingFromInput(s, engagementID, in, createdBy, seq, code, time.Now().UTC())
		f.OriginTechniqueID = &techniqueID
		f.OriginStepID = &methodologyStepID
		f.TechniqueSnapshot = &snapshotText

		if err := insertFinding(ctx, tx, f); err != nil {
			return err
		}
		if err := replaceFindingMappings(ctx, tx, s, f.ID, f.Mappings); err != nil {
			return err
		}

		if _, err := upsertExecutionCoverage(ctx, tx, s, engagementID, assetID, methodologyStepID, techniqueID,
			ExecutionCoverageInput{Status: domain.CoverageTestedWithFinding}, createdBy,
		); err != nil {
			return fmt.Errorf("mark execution coverage tested_with_finding: %w", err)
		}

		findingID = f.ID
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("store: create finding from technique %s in engagement %s: %w", techniqueID, engagementID, err)
	}
	return findingID, nil
}

// engagementReportLocale reads engagementID's own report_locale, the locale
// CreateFindingFromTechnique resolves a technique's content in for its snapshot.
func engagementReportLocale(ctx context.Context, q querier, engagementID string) (string, error) {
	var locale string
	err := q.QueryRowContext(ctx,
		`SELECT report_locale FROM engagement WHERE id = ?`, engagementID,
	).Scan(&locale)
	if err != nil {
		return "", fmt.Errorf("read report_locale of engagement %s: %w", engagementID, wrapNotFound(err))
	}
	return locale, nil
}
