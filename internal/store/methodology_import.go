package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/mentesan/peart/internal/methodologies"
)

// ErrUnknownTechniqueRef means a bundled methodology file's own step named a technique external_id
// this installation has no technique for. ImportBundledMethodologies must run after
// ImportBundledTechniques, which is what actually populates them; this is what makes that ordering
// requirement fail loudly, naming the offending external_id, rather than silently writing a step
// with a link to nothing.
var ErrUnknownTechniqueRef = errors.New("store: methodology step references an unknown technique external_id")

// MethodologyImportResult is ImportBundledMethodologies' own return: how many of the catalogue's
// methodologies were created, replaced in place from the seed, or skipped because provenance says
// an installation's own copy takes precedence -- TechniqueImportResult's own shape, applied here.
type MethodologyImportResult struct {
	Created int
	Updated int
	Skipped int
}

// methodologyImportOutcome is importMethodologyFile's own private result, mirroring
// TechniqueWriteOutcome's three-way shape. Unexported: unlike UpsertTechnique, nothing outside this
// file's own loop needs to see it -- METHODOLOGY-AUTHORING's own CreateMethodology never returns an
// outcome either, since it only ever creates.
type methodologyImportOutcome string

const (
	methodologyCreated methodologyImportOutcome = "created"
	methodologyUpdated methodologyImportOutcome = "updated"
	methodologySkipped methodologyImportOutcome = "skipped"
)

// ImportBundledMethodologies loads every methodology file catalogs.MethodologiesFS carries
// (internal/methodologies.Load) and writes each one's own methodology, steps and technique links,
// governed by the same provenance rule ImportBundledTechniques already applies to technique,
// keyed by (slug, version) rather than external_id since a methodology has no external_id of its
// own:
//
//   - absent -> create (Origin "system", Edited false), with every step and technique link from
//     the seed;
//   - present, Origin "system", Edited false -> replace its steps and links from the seed (an
//     idempotent reimport), preserving the methodology row's own id, slug, version and title --
//     "substitui passos e vínculos," not the methodology's own identity or metadata;
//   - present, Origin "user" or Edited true -> skip entirely, preserving the installation's own
//     customisation untouched. A referenced technique is never even resolved for a skipped
//     methodology, so a seed file that changed a since-customised methodology's own technique
//     references cannot fail an import that would not have written anything anyway.
//
// Must run after ImportBundledTechniques: every step's own techniques are resolved by external_id
// against the technique table, and fail with ErrUnknownTechniqueRef, naming the offending id, if a
// referenced technique does not exist yet.
//
// Every methodology is its own transaction, not one transaction for the whole catalogue -- the same
// reasoning ImportBundledTechniques already gives for the same per-group granularity: one
// methodology failing to import should not lose every other one already written, and a caller
// retrying after a partial failure finds the already-written methodologies idempotent, not
// duplicated.
func ImportBundledMethodologies(ctx context.Context, s *Store) (MethodologyImportResult, error) {
	files, err := methodologies.Load()
	if err != nil {
		return MethodologyImportResult{}, fmt.Errorf("store: import bundled methodologies: %w", err)
	}

	var result MethodologyImportResult
	for _, f := range files {
		outcome, err := importMethodologyFile(ctx, s, f)
		if err != nil {
			return result, fmt.Errorf("store: import bundled methodologies: %s %s: %w",
				f.Methodology.Slug, f.Methodology.Version, err)
		}
		switch outcome {
		case methodologyCreated:
			result.Created++
		case methodologyUpdated:
			result.Updated++
		case methodologySkipped:
			result.Skipped++
		}
	}

	slog.InfoContext(ctx, "imported bundled methodologies",
		"created", result.Created, "updated", result.Updated, "skipped", result.Skipped)
	return result, nil
}

func importMethodologyFile(ctx context.Context, s *Store, f methodologies.File) (methodologyImportOutcome, error) {
	var outcome methodologyImportOutcome
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var id, origin string
		var edited bool
		err := tx.QueryRowContext(ctx,
			`SELECT id, origin, edited FROM methodology WHERE slug = ? AND version = ?`,
			f.Methodology.Slug, f.Methodology.Version,
		).Scan(&id, &origin, &edited)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			created, innerErr := insertMethodology(ctx, tx, s, MethodologyInput{
				Slug: f.Methodology.Slug, Title: f.Methodology.Title, Version: f.Methodology.Version,
			}, "system")
			if innerErr != nil {
				return innerErr
			}
			if err := writeMethodologySteps(ctx, tx, s, created.ID, f.Methodology.Steps); err != nil {
				return err
			}
			outcome = methodologyCreated
			return nil
		case err != nil:
			return fmt.Errorf("look up methodology %s %s: %w", f.Methodology.Slug, f.Methodology.Version, err)
		}

		if origin != "system" || edited {
			outcome = methodologySkipped
			return nil
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM methodology_step WHERE methodology_id = ?`, id); err != nil {
			return fmt.Errorf("clear steps of methodology %s: %w", id, err)
		}
		if err := writeMethodologySteps(ctx, tx, s, id, f.Methodology.Steps); err != nil {
			return err
		}
		outcome = methodologyUpdated
		return nil
	})
	if err != nil {
		return "", err
	}
	return outcome, nil
}

// writeMethodologySteps inserts every one of steps under methodologyID (Origin "system", Edited
// false), in order, resolving each step's own technique external_ids against the technique table
// and linking them at their position in the step's own list. Called both when a methodology is
// created for the first time and when an existing system, unedited one is reimported -- the caller
// is responsible for methodologyID already having no existing methodology_step rows in the reimport
// case (methodology_step_technique cascades away with its own step, ON DELETE CASCADE).
func writeMethodologySteps(ctx context.Context, tx *sql.Tx, s *Store, methodologyID string, steps []methodologies.Step) error {
	resolved := make(map[string]string, len(steps)) // external_id -> technique_id, cached across steps
	for _, step := range steps {
		stepID := s.ids.NewULID(time.Now().UTC())
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO methodology_step (id, methodology_id, position, title, objective, origin, edited)
			VALUES (?, ?, ?, ?, ?, 'system', 0)`,
			stepID, methodologyID, step.Position, step.Title, step.Objective,
		); err != nil {
			return fmt.Errorf("insert step %q of methodology %s: %w", step.Title, methodologyID, err)
		}

		for position, externalID := range step.Techniques {
			techniqueID, ok := resolved[externalID]
			if !ok {
				err := tx.QueryRowContext(ctx,
					`SELECT id FROM technique WHERE external_id = ?`, externalID,
				).Scan(&techniqueID)
				if errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("%w: %s (step %q)", ErrUnknownTechniqueRef, externalID, step.Title)
				}
				if err != nil {
					return fmt.Errorf("look up technique %s: %w", externalID, err)
				}
				resolved[externalID] = techniqueID
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO methodology_step_technique (id, methodology_step_id, technique_id, position)
				VALUES (?, ?, ?, ?)`,
				s.ids.NewULID(time.Now().UTC()), stepID, techniqueID, position,
			); err != nil {
				return fmt.Errorf("link technique %s to step %q: %w", externalID, step.Title, err)
			}
		}
	}
	return nil
}

// ImportBundledExecutionPlane imports every bundled technique, then every bundled methodology, in
// that order: a methodology's own steps reference techniques by external_id, so
// ImportBundledMethodologies fails with ErrUnknownTechniqueRef unless ImportBundledTechniques has
// already run first. No route or command calls this yet -- the same "hook ready, endpoint deferred"
// stance ImportBundledTechniques already took -- but whichever one eventually does (an
// administrator-triggered import, or a seed step) should call this rather than the two functions
// separately, so the ordering this whole package depends on is enforced in one place instead of
// left to whoever wires it in to remember.
func ImportBundledExecutionPlane(ctx context.Context, s *Store) (TechniqueImportResult, MethodologyImportResult, error) {
	techResult, err := ImportBundledTechniques(ctx, s)
	if err != nil {
		return techResult, MethodologyImportResult{}, fmt.Errorf("store: import bundled execution plane: %w", err)
	}
	methResult, err := ImportBundledMethodologies(ctx, s)
	if err != nil {
		return techResult, methResult, fmt.Errorf("store: import bundled execution plane: %w", err)
	}
	return techResult, methResult, nil
}
