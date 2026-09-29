// SPDX-License-Identifier: AGPL-3.0-only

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

// ErrMethodologyStepInUse means a reimport would have had to delete a step some engagement already
// records execution coverage against, because the bundled file no longer carries that position.
// execution_coverage.methodology_step_id is ON DELETE RESTRICT, so the database refuses it either
// way; this exists so the refusal arrives as a sentence naming what happened rather than as a bare
// "FOREIGN KEY constraint failed". Removing a step that engagements have already been tested against
// is a content migration decision -- which coverage rows mean what now -- not something an import
// gets to decide in silence.
var ErrMethodologyStepInUse = errors.New("store: bundled methodology dropped a step that has execution coverage")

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

		if err := reconcileMethodologySteps(ctx, tx, s, id, f.Methodology.Steps); err != nil {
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
// false), in order, resolving each step's own technique external_ids against the technique table and
// linking them at their position in the step's own list. This is the create path only, where
// methodologyID is a methodology row this transaction has just inserted and therefore has no steps
// of its own yet; a reimport goes through reconcileMethodologySteps below, which cannot insert
// blindly because the ids it would replace are referenced elsewhere.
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
		if err := linkStepTechniques(ctx, tx, s, stepID, step, resolved); err != nil {
			return err
		}
	}
	return nil
}

// reconcileMethodologySteps brings methodologyID's own steps in line with steps without ever
// replacing a step's id.
//
// The identity of a step across reimports of the same version is its position: that is what
// idx_methodology_step_position already declares unique, and what execution coverage was recorded
// against. This used to delete every step and insert the file's own again with fresh ULIDs, which
// broke twice over once the execution plane started referencing steps -- execution_coverage's own
// ON DELETE RESTRICT refuses the delete outright, failing `peart migrate` on any database with
// coverage in it, and had it not, the new ids would have left every coverage row pointing at a step
// that no longer existed. The RESTRICT was never the bug; it is what caught the bug.
//
// So each position is upserted in place: a new position is inserted, an existing one keeps its id
// and takes the file's title and objective. Its technique links are then rewritten wholesale, which
// is safe where replacing the step is not -- nothing in the schema references
// methodology_step_technique, and coverage names a step and a technique directly rather than the row
// that joins them.
//
// A position the file no longer carries is deleted only when no coverage references it, and refused
// with ErrMethodologyStepInUse when some does. Within a fixed bundled version that set is empty and
// this loop does nothing at all.
func reconcileMethodologySteps(
	ctx context.Context, tx *sql.Tx, s *Store, methodologyID string, steps []methodologies.Step,
) error {
	resolved := make(map[string]string, len(steps)) // external_id -> technique_id, cached across steps
	seen := make(map[int]bool, len(steps))
	for _, step := range steps {
		stepID, err := upsertMethodologyStep(ctx, tx, s, methodologyID, step)
		if err != nil {
			return err
		}
		seen[step.Position] = true

		if _, err := tx.ExecContext(ctx,
			`DELETE FROM methodology_step_technique WHERE methodology_step_id = ?`, stepID,
		); err != nil {
			return fmt.Errorf("clear technique links of step %q: %w", step.Title, err)
		}
		if err := linkStepTechniques(ctx, tx, s, stepID, step, resolved); err != nil {
			return err
		}
	}
	return dropSurplusMethodologySteps(ctx, tx, methodologyID, seen)
}

// upsertMethodologyStep writes one step at its own position and returns the id of the row that now
// holds it -- the freshly generated one when the position is new, and the id the row already had
// when it is not. The conflict clause deliberately does not touch id, methodology_id or position:
// those three are the identity coverage was recorded against, and the whole point of this function
// is that they survive a reimport.
func upsertMethodologyStep(
	ctx context.Context, tx *sql.Tx, s *Store, methodologyID string, step methodologies.Step,
) (string, error) {
	var stepID string
	err := tx.QueryRowContext(ctx, `
		INSERT INTO methodology_step (id, methodology_id, position, title, objective, origin, edited)
		VALUES (?, ?, ?, ?, ?, 'system', 0)
		ON CONFLICT (methodology_id, position) DO UPDATE SET
			title = excluded.title, objective = excluded.objective
		RETURNING id`,
		s.ids.NewULID(time.Now().UTC()), methodologyID, step.Position, step.Title, step.Objective,
	).Scan(&stepID)
	if err != nil {
		return "", fmt.Errorf("upsert step %q of methodology %s: %w", step.Title, methodologyID, err)
	}
	return stepID, nil
}

// dropSurplusMethodologySteps removes the steps of methodologyID whose positions the bundled file no
// longer carries, refusing with ErrMethodologyStepInUse for any that execution coverage still points
// at. The count is asked for explicitly rather than letting the delete fail against the foreign key,
// so the error can say which step, by title, and why it matters.
func dropSurplusMethodologySteps(ctx context.Context, tx *sql.Tx, methodologyID string, seen map[int]bool) error {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, position, title FROM methodology_step WHERE methodology_id = ? ORDER BY position`,
		methodologyID,
	)
	if err != nil {
		return fmt.Errorf("list steps of methodology %s: %w", methodologyID, err)
	}
	type surplus struct {
		id    string
		title string
	}
	var drop []surplus
	for rows.Next() {
		var id, title string
		var position int
		if err := rows.Scan(&id, &position, &title); err != nil {
			return errors.Join(fmt.Errorf("scan step of methodology %s: %w", methodologyID, err), rows.Close())
		}
		if !seen[position] {
			drop = append(drop, surplus{id: id, title: title})
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("list steps of methodology %s: %w", methodologyID, err)
	}

	for _, step := range drop {
		var covered int
		if err := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM execution_coverage WHERE methodology_step_id = ?`, step.id,
		).Scan(&covered); err != nil {
			return fmt.Errorf("count coverage of step %s: %w", step.id, err)
		}
		if covered > 0 {
			return fmt.Errorf("%w: %q (%d coverage rows)", ErrMethodologyStepInUse, step.title, covered)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM methodology_step WHERE id = ?`, step.id); err != nil {
			return fmt.Errorf("delete step %q of methodology %s: %w", step.title, methodologyID, err)
		}
	}
	return nil
}

// linkStepTechniques writes step's own technique links under stepID, in the order the file lists
// them, resolving each external_id against the technique table. resolved is the caller's own cache
// across every step of one methodology, since a technique commonly appears in more than one step.
func linkStepTechniques(
	ctx context.Context, tx *sql.Tx, s *Store, stepID string, step methodologies.Step, resolved map[string]string,
) error {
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
