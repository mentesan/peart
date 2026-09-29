// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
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
//  1. creates the finding through newFindingFromInput, the exact construction CreateFinding itself
//     uses, so in prevails over nothing -- every field it sets is what gets written -- with
//     origin_technique_id and origin_step_id added on top, the two fields FindingInput has no room
//     for since an ordinary caller must never be able to fabricate them;
//  2. links it to techniqueID under methodologyStepID as its primary link (finding_technique,
//     position 0). Task FINAL-1 replaced the frozen technique_snapshot this step used to write with
//     that link: the technique's own text is read live where it is shown, and what the finding
//     records is which technique it answers to, not what that technique said on the day. The origin
//     columns stay beside the link as provenance -- born here, currently covering these;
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

		// An unknown technique is a 404 for the caller, not a foreign-key failure surfacing as a 500.
		// This check used to be implicit: the step that resolved the technique's content for the
		// snapshot failed with ErrNotFound first. Task FINAL-1 removed that step, so the check is
		// explicit now rather than gone.
		var exists int
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM technique WHERE id = ?`, techniqueID).Scan(&exists)
		if err != nil {
			return fmt.Errorf("look up technique %s: %w", techniqueID, err)
		}
		if exists == 0 {
			return fmt.Errorf("technique %s: %w", techniqueID, ErrNotFound)
		}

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

		if err := insertFinding(ctx, tx, f); err != nil {
			return err
		}
		// Only the id leaves this function, so the stored list has no one to be handed to.
		if _, err := replaceFindingMappings(ctx, tx, s, f.ID, f.Mappings); err != nil {
			return err
		}

		// The finding's first link, which is what says what it covers from here on. The origin
		// columns above stay as the record of where it was born (task FINAL-1): one is history and
		// never changes, the other is the living list the pentester edits.
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO finding_technique (id, finding_id, technique_id, methodology_step_id, position, created_at)
			VALUES (?, ?, ?, ?, 0, ?)`,
			s.ids.NewULID(time.Now().UTC()), f.ID, techniqueID, methodologyStepID, f.CreatedAt,
		); err != nil {
			return fmt.Errorf("link technique %s to the new finding: %w", techniqueID, err)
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
