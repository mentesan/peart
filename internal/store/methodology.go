// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Methodology is one row of the methodology table: an ordered testing plan an engagement can
// adopt, header only -- GetMethodology returns the full tree (steps and their own technique
// links). Edited marks a system-origin methodology an installation has since modified in place
// (migrations/0019_methodology_edited.sql), the same pair Origin and Edited already form on
// Technique.
//
// StepCount and TechniqueCount are ListMethodologies' own addition (task METHODOLOGIES-SCREEN-2):
// neither is a column, both are counted live from methodology_step and methodology_step_technique
// on every read, the same denormalisation-free pattern Framework.TestCaseCount already established
// for its own live count. Left unset (zero) by every other constructor in this file -- CreateMethodology,
// getMethodologyHeader, GetMethodology's own header -- since a caller with the full step tree already
// in hand (MethodologyDetail.Steps) can count it directly and has no need of a second, potentially
// stale count sitting next to it.
type Methodology struct {
	ID             string
	Slug           string
	Title          string
	Version        string
	Origin         string
	Edited         bool
	StepCount      int
	TechniqueCount int
}

// MethodologyStepTechniqueLink is one row of methodology_step_technique, joined against technique
// for its own external_id: enough to display and reorder a step's own technique list without
// resolving the technique's seven translatable fields, which is GetTechnique's own job
// (TECHNIQUES-READ), not this one's.
type MethodologyStepTechniqueLink struct {
	TechniqueID string
	ExternalID  string
	Position    int
}

// MethodologyStep is one row of methodology_step, with its own technique links attached, ordered
// by position. Edited mirrors Methodology.Edited for the step itself.
type MethodologyStep struct {
	ID         string
	Position   int
	Title      string
	Objective  string
	Origin     string
	Edited     bool
	Techniques []MethodologyStepTechniqueLink
}

// MethodologyDetail is GetMethodology's own result: the header plus every step, ordered by
// position, each with its own technique links, ordered by position.
type MethodologyDetail struct {
	Methodology
	Steps []MethodologyStep
}

// Errors this file's own writes return, named so a caller can distinguish them from an ordinary
// wrapped database failure with errors.Is.
var (
	// ErrMethodologyIdentityConflict means the slug and version CreateMethodology or
	// CloneMethodology was asked to write already identify an existing methodology
	// (idx_methodology_slug_version).
	ErrMethodologyIdentityConflict = errors.New("store: a methodology with this slug and version already exists")
	// ErrMethodologyAmbiguousRef means GetMethodology or CloneMethodology was asked for a slug that
	// matches more than one methodology version. See resolveMethodologyID's own doc comment for why
	// this is refused rather than guessing "the most recent."
	ErrMethodologyAmbiguousRef = errors.New("store: slug matches more than one methodology version; use its id instead")
	// ErrStepPositionConflict means AddStep was asked to write a position idx_methodology_step_position
	// already holds for this methodology.
	ErrStepPositionConflict = errors.New("store: a step already occupies this position in the methodology")
	// ErrStepReorderMismatch means ReorderSteps was not given exactly the methodology's own current
	// steps, each named once.
	ErrStepReorderMismatch = errors.New("store: reorder must include exactly the methodology's own current steps, each once")
	// ErrTechniqueAlreadyLinked means LinkTechniqueToStep was asked to link a technique
	// idx_step_technique_unique already links to this step.
	ErrTechniqueAlreadyLinked = errors.New("store: this technique is already linked to this step")
	// ErrStepTechniqueReorderMismatch means ReorderStepTechniques was not given exactly the step's
	// own current technique links, each named once.
	ErrStepTechniqueReorderMismatch = errors.New("store: reorder must include exactly the step's own current technique links, each once")
	// ErrMethodologyNotDeletable means DeleteMethodology was asked to remove a methodology whose
	// Origin is not "user". A system-origin methodology is the embedded baseline;
	// ImportBundledMethodologies would only recreate it on the next reimport, so deleting it would
	// be an illusion.
	ErrMethodologyNotDeletable = errors.New("store: only a user-authored methodology can be deleted")
	// ErrMethodologyInUse means DeleteMethodology was asked to remove a methodology an engagement
	// has adopted (engagement_methodology), or one of whose steps is still referenced by execution
	// coverage or a finding's own technique links (execution_coverage, finding_technique) -- the
	// same two protections methodology_id and methodology_step_id's own ON DELETE RESTRICT already
	// enforce at the database level, checked here explicitly first so the caller gets a message
	// naming the reason instead of a raw constraint failure.
	ErrMethodologyInUse = errors.New(
		"store: methodology is adopted by an engagement or in use by execution coverage or a finding")
)

// resolveMethodologyID resolves ref -- a methodology's own id or slug -- to its id. Tried as an id
// first, then as a slug: a slug matching more than one version is refused with
// ErrMethodologyAmbiguousRef rather than guessing "the most recent," which has no well-defined
// meaning for an arbitrary TEXT version (this schema never assumes a version string is sortable,
// e.g. framework.Version's own convention). ListMethodologies already shows every (id, slug,
// version) triple, so a caller facing ambiguity always has the id to fall back to.
func resolveMethodologyID(ctx context.Context, q querier, ref string) (string, error) {
	var id string
	err := q.QueryRowContext(ctx, `SELECT id FROM methodology WHERE id = ?`, ref).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("look up methodology %s by id: %w", ref, err)
	}

	rows, err := q.QueryContext(ctx, `SELECT id FROM methodology WHERE slug = ?`, ref)
	if err != nil {
		return "", fmt.Errorf("look up methodology %s by slug: %w", ref, err)
	}
	defer func() {
		_ = rows.Close()
	}()

	var ids []string
	for rows.Next() {
		var candidate string
		if err := rows.Scan(&candidate); err != nil {
			return "", fmt.Errorf("look up methodology %s by slug: scan: %w", ref, err)
		}
		ids = append(ids, candidate)
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("look up methodology %s by slug: %w", ref, err)
	}

	switch len(ids) {
	case 0:
		return "", ErrNotFound
	case 1:
		return ids[0], nil
	default:
		return "", fmt.Errorf("%w: %s", ErrMethodologyAmbiguousRef, ref)
	}
}

// MethodologyInput is CreateMethodology's and CloneMethodology's own input: the identity
// (slug, version) and display title of a new methodology.
type MethodologyInput struct {
	Slug    string
	Title   string
	Version string
}

// CreateMethodology creates a new methodology authored by this installation (Origin "user" --
// there is no bundled methodology importer yet, docs/data-model.md's own "plano de execução"
// section notes this gap). Refused with ErrMethodologyIdentityConflict if slug and version already
// identify an existing methodology.
func (s *Store) CreateMethodology(ctx context.Context, in MethodologyInput) (m Methodology, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var innerErr error
		m, innerErr = insertMethodology(ctx, tx, s, in, "user")
		return innerErr
	})
	if err != nil {
		return Methodology{}, fmt.Errorf("store: create methodology: %w", err)
	}
	return m, nil
}

func insertMethodology(ctx context.Context, tx *sql.Tx, s *Store, in MethodologyInput, origin string) (Methodology, error) {
	m := Methodology{ID: s.ids.NewULID(time.Now().UTC()), Slug: in.Slug, Title: in.Title, Version: in.Version, Origin: origin}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO methodology (id, slug, title, version, origin) VALUES (?, ?, ?, ?, ?)`,
		m.ID, m.Slug, m.Title, m.Version, m.Origin,
	); err != nil {
		if isConstraintViolation(err) {
			return Methodology{}, fmt.Errorf("%w: slug=%s version=%s", ErrMethodologyIdentityConflict, in.Slug, in.Version)
		}
		return Methodology{}, fmt.Errorf("insert methodology: %w", err)
	}
	return m, nil
}

// ListMethodologies returns every methodology the installation has, ordered by slug then version --
// idx_methodology_slug_version's own column order, a stable and browsable order that does not
// depend on creation time. StepCount and TechniqueCount are correlated subselects, one query, no
// N+1 per row and no second round trip for detail.
func (s *Store) ListMethodologies(ctx context.Context) (list []Methodology, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.id, m.slug, m.title, m.version, m.origin, m.edited,
		       (SELECT count(*) FROM methodology_step ms WHERE ms.methodology_id = m.id),
		       (SELECT count(*) FROM methodology_step_technique mst
		        JOIN methodology_step ms ON ms.id = mst.methodology_step_id
		        WHERE ms.methodology_id = m.id)
		FROM methodology m
		ORDER BY m.slug, m.version`)
	if err != nil {
		return nil, fmt.Errorf("store: list methodologies: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var m Methodology
		if err := rows.Scan(
			&m.ID, &m.Slug, &m.Title, &m.Version, &m.Origin, &m.Edited, &m.StepCount, &m.TechniqueCount,
		); err != nil {
			return nil, fmt.Errorf("store: list methodologies: scan: %w", err)
		}
		list = append(list, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list methodologies: %w", err)
	}
	return list, nil
}

func getMethodologyHeader(ctx context.Context, q querier, id string) (Methodology, error) {
	var m Methodology
	err := q.QueryRowContext(ctx,
		`SELECT id, slug, title, version, origin, edited FROM methodology WHERE id = ?`, id,
	).Scan(&m.ID, &m.Slug, &m.Title, &m.Version, &m.Origin, &m.Edited)
	if err != nil {
		return Methodology{}, fmt.Errorf("get methodology %s: %w", id, wrapNotFound(err))
	}
	return m, nil
}

// GetMethodology returns ref's own header plus every step, ordered by position, each with its own
// technique links, ordered by position (technique_id, external_id, position -- the seven
// translatable fields of a linked technique are never resolved here; that is GetTechnique's own
// job). ref accepts a methodology's own id or slug, per resolveMethodologyID's own rule.
func (s *Store) GetMethodology(ctx context.Context, ref string) (MethodologyDetail, error) {
	id, err := resolveMethodologyID(ctx, s.db, ref)
	if err != nil {
		return MethodologyDetail{}, fmt.Errorf("store: get methodology %s: %w", ref, err)
	}
	header, err := getMethodologyHeader(ctx, s.db, id)
	if err != nil {
		return MethodologyDetail{}, fmt.Errorf("store: get methodology %s: %w", ref, err)
	}
	steps, err := listMethodologySteps(ctx, s.db, id)
	if err != nil {
		return MethodologyDetail{}, fmt.Errorf("store: get methodology %s: %w", ref, err)
	}
	return MethodologyDetail{Methodology: header, Steps: steps}, nil
}

// listMethodologySteps returns methodologyID's own steps, ordered by position, each with its own
// technique links attached, ordered by position. Two queries, not a single LEFT JOIN: the step
// rows must be fully read and their own Rows closed before the second query starts, since q may be
// a *sql.Tx pinned to one connection that will not run a second statement while the first's rows
// are still open.
func listMethodologySteps(ctx context.Context, q querier, methodologyID string) ([]MethodologyStep, error) {
	stepRows, err := q.QueryContext(ctx, `
		SELECT id, position, title, objective, origin, edited
		FROM methodology_step WHERE methodology_id = ? ORDER BY position`, methodologyID,
	)
	if err != nil {
		return nil, fmt.Errorf("list steps of methodology %s: %w", methodologyID, err)
	}
	var steps []MethodologyStep
	for stepRows.Next() {
		var st MethodologyStep
		if err := stepRows.Scan(&st.ID, &st.Position, &st.Title, &st.Objective, &st.Origin, &st.Edited); err != nil {
			_ = stepRows.Close()
			return nil, fmt.Errorf("scan step of methodology %s: %w", methodologyID, err)
		}
		steps = append(steps, st)
	}
	if err := stepRows.Err(); err != nil {
		_ = stepRows.Close()
		return nil, fmt.Errorf("list steps of methodology %s: %w", methodologyID, err)
	}
	if err := stepRows.Close(); err != nil {
		return nil, fmt.Errorf("list steps of methodology %s: %w", methodologyID, err)
	}

	index := make(map[string]int, len(steps))
	for i, st := range steps {
		index[st.ID] = i
	}

	linkRows, err := q.QueryContext(ctx, `
		SELECT mst.methodology_step_id, mst.technique_id, t.external_id, mst.position
		FROM methodology_step_technique mst
		JOIN methodology_step ms ON ms.id = mst.methodology_step_id
		JOIN technique t ON t.id = mst.technique_id
		WHERE ms.methodology_id = ?
		ORDER BY mst.methodology_step_id, mst.position`, methodologyID,
	)
	if err != nil {
		return nil, fmt.Errorf("list step technique links of methodology %s: %w", methodologyID, err)
	}
	defer func() {
		_ = linkRows.Close()
	}()
	for linkRows.Next() {
		var stepID, techniqueID, externalID string
		var position int
		if err := linkRows.Scan(&stepID, &techniqueID, &externalID, &position); err != nil {
			return nil, fmt.Errorf("scan step technique link of methodology %s: %w", methodologyID, err)
		}
		i, ok := index[stepID]
		if !ok {
			continue // The join is scoped to this methodology's own steps; unreachable in practice.
		}
		steps[i].Techniques = append(steps[i].Techniques, MethodologyStepTechniqueLink{
			TechniqueID: techniqueID, ExternalID: externalID, Position: position,
		})
	}
	if err := linkRows.Err(); err != nil {
		return nil, fmt.Errorf("list step technique links of methodology %s: %w", methodologyID, err)
	}
	return steps, nil
}

// MethodologyUpdateInput is UpdateMethodology's own patch: title alone. Identity (slug, version)
// is fixed at creation, the same "version nova é uma metodologia nova" restriction
// framework.Framework's own slug/version/locale already follows.
type MethodologyUpdateInput struct {
	Title string
}

// UpdateMethodology corrects the title of the methodology identified by id.
func (s *Store) UpdateMethodology(ctx context.Context, id string, in MethodologyUpdateInput) (m Methodology, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE methodology SET title = ? WHERE id = ?`, in.Title, id)
		if err != nil {
			return fmt.Errorf("update methodology %s: %w", id, err)
		}
		if err := requireRowsAffected(result); err != nil {
			return fmt.Errorf("update methodology %s: %w", id, err)
		}
		var innerErr error
		m, innerErr = getMethodologyHeader(ctx, tx, id)
		return innerErr
	})
	if err != nil {
		return Methodology{}, fmt.Errorf("store: update methodology %s: %w", id, err)
	}
	return m, nil
}

// CloneMethodology creates a new methodology (Origin "user", identity from in) as a deep copy of
// sourceRef's own steps and technique links, in one transaction: every methodology_step gets a new
// id (same position, title, objective; Origin "user" regardless of the source step's own origin --
// docs/framework-format.md section 4's "customização é derivação" applied here too), and every
// methodology_step_technique gets a new id pointing at the SAME technique_id and position as its
// source. Techniques themselves are never copied, only the links to them. The source is read, never
// written to, so it is left byte for byte unchanged regardless of its own origin or adoption state.
func (s *Store) CloneMethodology(ctx context.Context, sourceRef string, in MethodologyInput) (m Methodology, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		sourceID, err := resolveMethodologyID(ctx, tx, sourceRef)
		if err != nil {
			return err
		}
		sourceSteps, err := listMethodologySteps(ctx, tx, sourceID)
		if err != nil {
			return fmt.Errorf("list steps of source methodology %s: %w", sourceID, err)
		}

		clone, err := insertMethodology(ctx, tx, s, in, "user")
		if err != nil {
			return err
		}
		m = clone

		for _, step := range sourceSteps {
			newStepID := s.ids.NewULID(time.Now().UTC())
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO methodology_step (id, methodology_id, position, title, objective, origin)
				VALUES (?, ?, ?, ?, ?, 'user')`,
				newStepID, clone.ID, step.Position, step.Title, step.Objective,
			); err != nil {
				return fmt.Errorf("insert cloned step (source %s): %w", step.ID, err)
			}
			for _, link := range step.Techniques {
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO methodology_step_technique (id, methodology_step_id, technique_id, position)
					VALUES (?, ?, ?, ?)`,
					s.ids.NewULID(time.Now().UTC()), newStepID, link.TechniqueID, link.Position,
				); err != nil {
					return fmt.Errorf("insert cloned link to technique %s (source step %s): %w", link.TechniqueID, step.ID, err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return Methodology{}, fmt.Errorf("store: clone methodology %s: %w", sourceRef, err)
	}
	return m, nil
}

// DeleteMethodology removes the user-authored methodology identified by ref, along with its own
// steps and technique links (methodology_step and methodology_step_technique both cascade away
// with it). Refused with ErrMethodologyNotDeletable if ref does not name a "user"-origin
// methodology, and with ErrMethodologyInUse if an engagement has adopted it
// (engagement_methodology) or any of its steps is still referenced by execution coverage or a
// finding's own technique links (execution_coverage, finding_technique). The pre-check and the
// delete run inside one transaction, so nothing can adopt or reference the methodology between the
// check and the DELETE.
func (s *Store) DeleteMethodology(ctx context.Context, ref string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		id, err := resolveMethodologyID(ctx, tx, ref)
		if err != nil {
			return err
		}
		header, err := getMethodologyHeader(ctx, tx, id)
		if err != nil {
			return err
		}
		if header.Origin != "user" {
			return fmt.Errorf("%w: %s", ErrMethodologyNotDeletable, ref)
		}

		var adopted int
		if err := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM engagement_methodology WHERE methodology_id = ?`, id,
		).Scan(&adopted); err != nil {
			return fmt.Errorf("check engagement adoption of methodology %s: %w", id, err)
		}
		if adopted > 0 {
			return fmt.Errorf("%w: methodology %s is adopted by an engagement", ErrMethodologyInUse, ref)
		}

		var coverageInUse int
		if err := tx.QueryRowContext(ctx, `
			SELECT count(*) FROM execution_coverage
			WHERE methodology_step_id IN (SELECT id FROM methodology_step WHERE methodology_id = ?)`, id,
		).Scan(&coverageInUse); err != nil {
			return fmt.Errorf("check execution coverage of methodology %s: %w", id, err)
		}
		if coverageInUse > 0 {
			return fmt.Errorf("%w: methodology %s has execution coverage recorded against one of its steps",
				ErrMethodologyInUse, ref)
		}

		var findingInUse int
		if err := tx.QueryRowContext(ctx, `
			SELECT count(*) FROM finding_technique
			WHERE methodology_step_id IN (SELECT id FROM methodology_step WHERE methodology_id = ?)`, id,
		).Scan(&findingInUse); err != nil {
			return fmt.Errorf("check finding technique links of methodology %s: %w", id, err)
		}
		if findingInUse > 0 {
			return fmt.Errorf("%w: methodology %s has a finding linked to one of its steps", ErrMethodologyInUse, ref)
		}

		result, err := tx.ExecContext(ctx, `DELETE FROM methodology WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("delete methodology %s: %w", id, err)
		}
		return requireRowsAffected(result)
	})
	if err != nil {
		return fmt.Errorf("store: delete methodology %s: %w", ref, err)
	}
	return nil
}

// MethodologyStepInput is AddStep's own input.
type MethodologyStepInput struct {
	Position  int
	Title     string
	Objective string
}

// AddStep adds a new step (Origin "user") to methodologyID at in.Position. Refused with
// ErrNotFound if methodologyID does not name an existing methodology, or with
// ErrStepPositionConflict if in.Position is already occupied by another step of the same
// methodology (idx_methodology_step_position).
func (s *Store) AddStep(ctx context.Context, methodologyID string, in MethodologyStepInput) (step MethodologyStep, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := getMethodologyHeader(ctx, tx, methodologyID); err != nil {
			return err
		}

		step = MethodologyStep{
			ID: s.ids.NewULID(time.Now().UTC()), Position: in.Position, Title: in.Title, Objective: in.Objective, Origin: "user",
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO methodology_step (id, methodology_id, position, title, objective, origin)
			VALUES (?, ?, ?, ?, ?, 'user')`,
			step.ID, methodologyID, step.Position, step.Title, step.Objective,
		); err != nil {
			if isConstraintViolation(err) {
				return fmt.Errorf("%w: methodology=%s position=%d", ErrStepPositionConflict, methodologyID, in.Position)
			}
			return fmt.Errorf("insert step: %w", err)
		}
		return nil
	})
	if err != nil {
		return MethodologyStep{}, fmt.Errorf("store: add step to methodology %s: %w", methodologyID, err)
	}
	return step, nil
}

// MethodologyStepUpdateInput is UpdateStep's own patch: title and objective. Position is not
// editable through this method; use ReorderSteps.
type MethodologyStepUpdateInput struct {
	Title     string
	Objective string
}

// UpdateStep corrects the title and objective of the step identified by stepID.
func (s *Store) UpdateStep(ctx context.Context, stepID string, in MethodologyStepUpdateInput) (step MethodologyStep, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			`UPDATE methodology_step SET title = ?, objective = ? WHERE id = ?`, in.Title, in.Objective, stepID,
		)
		if err != nil {
			return fmt.Errorf("update step %s: %w", stepID, err)
		}
		if err := requireRowsAffected(result); err != nil {
			return fmt.Errorf("update step %s: %w", stepID, err)
		}
		var innerErr error
		step, innerErr = getMethodologyStep(ctx, tx, stepID)
		return innerErr
	})
	if err != nil {
		return MethodologyStep{}, fmt.Errorf("store: update step %s: %w", stepID, err)
	}
	return step, nil
}

func getMethodologyStep(ctx context.Context, q querier, stepID string) (MethodologyStep, error) {
	var st MethodologyStep
	err := q.QueryRowContext(ctx,
		`SELECT id, position, title, objective, origin, edited FROM methodology_step WHERE id = ?`, stepID,
	).Scan(&st.ID, &st.Position, &st.Title, &st.Objective, &st.Origin, &st.Edited)
	if err != nil {
		return MethodologyStep{}, fmt.Errorf("get step %s: %w", stepID, wrapNotFound(err))
	}
	return st, nil
}

// DeleteStep removes the step identified by stepID. Its own technique links cascade away with it
// (methodology_step_technique.methodology_step_id is ON DELETE CASCADE); sibling steps keep their
// own position unchanged, leaving a gap rather than auto-renumbering -- ReorderSteps is the
// explicit, caller-driven way to close one.
func (s *Store) DeleteStep(ctx context.Context, stepID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `DELETE FROM methodology_step WHERE id = ?`, stepID)
		if err != nil {
			return fmt.Errorf("delete step %s: %w", stepID, err)
		}
		return requireRowsAffected(result)
	})
	if err != nil {
		return fmt.Errorf("store: delete step %s: %w", stepID, err)
	}
	return nil
}

// listStepIDs returns methodologyID's own step ids, in no particular order -- ReorderSteps' own
// set-equality check against the caller's proposed order, not a display listing.
func listStepIDs(ctx context.Context, q querier, methodologyID string) (ids []string, err error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM methodology_step WHERE methodology_id = ?`, methodologyID)
	if err != nil {
		return nil, fmt.Errorf("list step ids of methodology %s: %w", methodologyID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan step id of methodology %s: %w", methodologyID, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list step ids of methodology %s: %w", methodologyID, err)
	}
	return ids, nil
}

// sameIDSet reports whether a and b hold the same ids, each the same number of times, regardless
// of order.
func sameIDSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	count := make(map[string]int, len(a))
	for _, id := range a {
		count[id]++
	}
	for _, id := range b {
		count[id]--
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

// ReorderSteps replaces methodologyID's own step positions with stepIDs' own order (index 0 becomes
// position 0, and so on). stepIDs must name exactly the methodology's own current steps, each once --
// PUT-the-whole-list semantics, the same shape SetEngagementFrameworks already uses for the same
// reason: a caller never observes a partial reorder. Refused with ErrStepReorderMismatch otherwise.
//
// Writing happens in two passes, every step first moved to a negative position (which no step can
// already occupy) and only then to its final one: idx_methodology_step_position is checked
// immediately on each UPDATE, not deferred to commit, so writing final positions directly, one
// statement at a time, could collide with a sibling step's own position that has not moved yet.
func (s *Store) ReorderSteps(ctx context.Context, methodologyID string, stepIDs []string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		existing, err := listStepIDs(ctx, tx, methodologyID)
		if err != nil {
			return err
		}
		if !sameIDSet(existing, stepIDs) {
			return fmt.Errorf("%w: methodology=%s", ErrStepReorderMismatch, methodologyID)
		}

		for i, id := range stepIDs {
			if _, err := tx.ExecContext(ctx,
				`UPDATE methodology_step SET position = ? WHERE id = ?`, -(i + 1), id,
			); err != nil {
				return fmt.Errorf("shift step %s: %w", id, err)
			}
		}
		for i, id := range stepIDs {
			if _, err := tx.ExecContext(ctx,
				`UPDATE methodology_step SET position = ? WHERE id = ?`, i, id,
			); err != nil {
				return fmt.Errorf("set final position of step %s: %w", id, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: reorder steps of methodology %s: %w", methodologyID, err)
	}
	return nil
}

// LinkTechniqueToStep links techniqueID to stepID at position. Refused with
// ErrTechniqueAlreadyLinked if the pair already exists (idx_step_technique_unique), checked
// explicitly first so that outcome is never confused with the other constraint this INSERT can
// hit: techniqueID's own foreign key, which is what actually guarantees the technique exists --
// there is no separate existence check for it here, the database is the guarantee.
func (s *Store) LinkTechniqueToStep(ctx context.Context, stepID, techniqueID string, position int) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM methodology_step_technique WHERE methodology_step_id = ? AND technique_id = ?`,
			stepID, techniqueID,
		).Scan(&exists); err != nil {
			return fmt.Errorf("check existing link: %w", err)
		}
		if exists > 0 {
			return fmt.Errorf("%w: step=%s technique=%s", ErrTechniqueAlreadyLinked, stepID, techniqueID)
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO methodology_step_technique (id, methodology_step_id, technique_id, position)
			VALUES (?, ?, ?, ?)`,
			s.ids.NewULID(time.Now().UTC()), stepID, techniqueID, position,
		); err != nil {
			return fmt.Errorf("insert step technique link: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: link technique %s to step %s: %w", techniqueID, stepID, err)
	}
	return nil
}

// UnlinkTechniqueFromStep removes the link between techniqueID and stepID, if it exists.
func (s *Store) UnlinkTechniqueFromStep(ctx context.Context, stepID, techniqueID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			`DELETE FROM methodology_step_technique WHERE methodology_step_id = ? AND technique_id = ?`,
			stepID, techniqueID,
		)
		if err != nil {
			return fmt.Errorf("unlink technique %s from step %s: %w", techniqueID, stepID, err)
		}
		return requireRowsAffected(result)
	})
	if err != nil {
		return fmt.Errorf("store: unlink technique %s from step %s: %w", techniqueID, stepID, err)
	}
	return nil
}

func listStepTechniqueIDs(ctx context.Context, q querier, stepID string) (ids []string, err error) {
	rows, err := q.QueryContext(ctx, `SELECT technique_id FROM methodology_step_technique WHERE methodology_step_id = ?`, stepID)
	if err != nil {
		return nil, fmt.Errorf("list technique ids of step %s: %w", stepID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan technique id of step %s: %w", stepID, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list technique ids of step %s: %w", stepID, err)
	}
	return ids, nil
}

// ReorderStepTechniques replaces stepID's own technique link positions with techniqueIDs' own
// order. techniqueIDs must name exactly the step's own currently linked technique ids, each once --
// the same PUT-the-whole-list semantics ReorderSteps uses. Refused with
// ErrStepTechniqueReorderMismatch otherwise.
//
// Unlike ReorderSteps, this never needs a two-phase write: idx_step_technique_unique constrains
// (methodology_step_id, technique_id), a pair reordering never changes, and this table has no
// unique constraint on position itself, so no intermediate state can collide.
func (s *Store) ReorderStepTechniques(ctx context.Context, stepID string, techniqueIDs []string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		existing, err := listStepTechniqueIDs(ctx, tx, stepID)
		if err != nil {
			return err
		}
		if !sameIDSet(existing, techniqueIDs) {
			return fmt.Errorf("%w: step=%s", ErrStepTechniqueReorderMismatch, stepID)
		}

		for i, techniqueID := range techniqueIDs {
			if _, err := tx.ExecContext(ctx,
				`UPDATE methodology_step_technique SET position = ? WHERE methodology_step_id = ? AND technique_id = ?`,
				i, stepID, techniqueID,
			); err != nil {
				return fmt.Errorf("set position of technique %s in step %s: %w", techniqueID, stepID, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: reorder techniques of step %s: %w", stepID, err)
	}
	return nil
}

// BindEngagementMethodology sets engagementID's own adopted methodology to methodologyID, replacing
// whatever was bound before -- engagement_methodology's own primary key is engagement_id itself, one
// row per engagement (migrations/0017_execution_plane.sql's own header comment: "an engagement
// adopts at most one methodology"), the same single-owner shape finding_lock already uses for
// finding_id. Refused with ErrNotFound if either engagementID or methodologyID does not exist.
func (s *Store) BindEngagementMethodology(ctx context.Context, engagementID, methodologyID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var engagementExists int
		if err := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM engagement WHERE id = ?`, engagementID,
		).Scan(&engagementExists); err != nil {
			return fmt.Errorf("check engagement %s exists: %w", engagementID, err)
		}
		if engagementExists == 0 {
			return ErrNotFound
		}

		if _, err := getMethodologyHeader(ctx, tx, methodologyID); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO engagement_methodology (engagement_id, methodology_id) VALUES (?, ?)
			ON CONFLICT (engagement_id) DO UPDATE SET methodology_id = excluded.methodology_id`,
			engagementID, methodologyID,
		); err != nil {
			return fmt.Errorf("bind methodology %s to engagement %s: %w", methodologyID, engagementID, err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: bind methodology %s to engagement %s: %w", methodologyID, engagementID, err)
	}
	return nil
}

// GetEngagementMethodology returns the methodology currently bound to engagementID, or ErrNotFound
// if none is bound.
func (s *Store) GetEngagementMethodology(ctx context.Context, engagementID string) (Methodology, error) {
	var m Methodology
	err := s.db.QueryRowContext(ctx, `
		SELECT mth.id, mth.slug, mth.title, mth.version, mth.origin, mth.edited
		FROM engagement_methodology em
		JOIN methodology mth ON mth.id = em.methodology_id
		WHERE em.engagement_id = ?`, engagementID,
	).Scan(&m.ID, &m.Slug, &m.Title, &m.Version, &m.Origin, &m.Edited)
	if err != nil {
		return Methodology{}, fmt.Errorf("store: get methodology of engagement %s: %w", engagementID, wrapNotFound(err))
	}
	return m, nil
}
