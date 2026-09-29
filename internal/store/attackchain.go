// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// AttackChain links several findings into a single narrative that shows a resulting impact worse
// than any one finding alone -- docs/prd.md section 8. ResultingSeverity is authored, never
// derived: chaining a medium and a low may reasonably resolve to critical, and no formula owns
// that judgment.
type AttackChain struct {
	ID                string
	EngagementID      string
	Title             string
	Summary           string
	Narrative         string
	ResultingSeverity domain.Severity
	CreatedBy         *string
	CreatedAt         string
	UpdatedAt         string
}

// AttackChainInput is the subset of AttackChain a caller supplies on create.
type AttackChainInput struct {
	Title             string
	Summary           string
	Narrative         string
	ResultingSeverity domain.Severity
}

// AttackChainStep is one finding's own position within a chain's narrative, with its own note
// (docs/data-model.md section 6.1) -- the same finding referenced from a different angle than its
// own record, which is why the note lives here and not on the finding. DisplayID is joined in from
// the finding at read time, never stored on attack_chain_step itself: docs/prd.md section 8, "a
// cadeia não duplica a descrição dos achados: referencia identificadores" -- the display id is a
// convenience for the caller, not content this table is allowed to have its own copy of.
type AttackChainStep struct {
	ChainID   string
	FindingID string
	DisplayID string
	Position  int
	Note      string
}

// AttackChainStepInput is the subset of AttackChainStep a caller supplies on create.
type AttackChainStepInput struct {
	FindingID string
	Position  int
	Note      string
}

// CreateAttackChain inserts a new AttackChain scoped to engagementID. It returns ErrNotFound if
// engagementID does not name an existing Engagement, the same belonging check every other create
// in this package makes before writing a child row.
func (s *Store) CreateAttackChain(ctx context.Context, engagementID string, in AttackChainInput, createdBy *string) (AttackChain, error) {
	now := time.Now().UTC()
	c := AttackChain{
		ID: s.ids.NewULID(now), EngagementID: engagementID,
		Title: in.Title, Summary: in.Summary, Narrative: in.Narrative,
		ResultingSeverity: in.ResultingSeverity, CreatedBy: createdBy,
		CreatedAt: formatTime(now), UpdatedAt: formatTime(now),
	}

	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM engagement WHERE id = ?`, engagementID).Scan(&exists); err != nil {
			return fmt.Errorf("check engagement %s exists: %w", engagementID, err)
		}
		if exists == 0 {
			return ErrNotFound
		}

		_, err := tx.ExecContext(ctx, `
			INSERT INTO attack_chain (id, engagement_id, title, summary, narrative, resulting_severity, created_by, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.ID, c.EngagementID, c.Title, c.Summary, c.Narrative, string(c.ResultingSeverity), c.CreatedBy, c.CreatedAt, c.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("insert attack chain: %w", err)
		}
		return nil
	})
	if err != nil {
		return AttackChain{}, fmt.Errorf("store: create attack chain in engagement %s: %w", engagementID, err)
	}
	return c, nil
}

// AttackChainEngagementID returns the id of the Engagement chainID belongs to, or ErrNotFound.
// Mirrors FindingEngagementID (finding.go): the HTTP layer's own requireAttackChain resolves scope
// from this before trusting anything else about the chain, the same way requireFinding does for a
// finding addressed by its own flat id.
func (s *Store) AttackChainEngagementID(ctx context.Context, chainID string) (string, error) {
	var engagementID string
	err := s.db.QueryRowContext(ctx, `SELECT engagement_id FROM attack_chain WHERE id = ?`, chainID).Scan(&engagementID)
	if err != nil {
		return "", fmt.Errorf("store: attack chain engagement of %s: %w", chainID, wrapNotFound(err))
	}
	return engagementID, nil
}

// GetAttackChain returns the AttackChain identified by chainID, or ErrNotFound.
func (s *Store) GetAttackChain(ctx context.Context, chainID string) (AttackChain, error) {
	return getAttackChain(ctx, s.db, chainID)
}

func getAttackChain(ctx context.Context, q querier, chainID string) (AttackChain, error) {
	var c AttackChain
	err := q.QueryRowContext(ctx, `
		SELECT id, engagement_id, title, summary, narrative, resulting_severity, created_by, created_at, updated_at
		FROM attack_chain WHERE id = ?`, chainID,
	).Scan(&c.ID, &c.EngagementID, &c.Title, &c.Summary, &c.Narrative, &c.ResultingSeverity,
		&c.CreatedBy, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return AttackChain{}, fmt.Errorf("store: get attack chain %s: %w", chainID, wrapNotFound(err))
	}
	return c, nil
}

// CreateAttackChainWithSteps creates a chain and its full ordered set of steps in one transaction:
// api/openapi.yaml's AttackChainInput requires steps up front (minItems 2, docs/prd.md section 8's
// own "relaciona dois ou mais achados"), so a chain and a narrative with no findings attached to it
// is not a state this method can ever produce, unlike CreateAttackChain followed by separate
// AddAttackChainStep calls (still used standalone by cmd/peart/seed.go, untouched here), where a
// caller could stop after the chain and leave it stepless.
func (s *Store) CreateAttackChainWithSteps(
	ctx context.Context, engagementID string, in AttackChainInput, steps []AttackChainStepInput, createdBy *string,
) (chain AttackChain, chainSteps []AttackChainStep, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var exists int
		existsErr := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM engagement WHERE id = ?`, engagementID,
		).Scan(&exists)
		if existsErr != nil {
			return fmt.Errorf("check engagement %s exists: %w", engagementID, existsErr)
		}
		if exists == 0 {
			return ErrNotFound
		}

		now := time.Now().UTC()
		chain = AttackChain{
			ID: s.ids.NewULID(now), EngagementID: engagementID,
			Title: in.Title, Summary: in.Summary, Narrative: in.Narrative,
			ResultingSeverity: in.ResultingSeverity, CreatedBy: createdBy,
			CreatedAt: formatTime(now), UpdatedAt: formatTime(now),
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO attack_chain (
				id, engagement_id, title, summary, narrative, resulting_severity, created_by, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			chain.ID, chain.EngagementID, chain.Title, chain.Summary, chain.Narrative,
			string(chain.ResultingSeverity), chain.CreatedBy, chain.CreatedAt, chain.UpdatedAt,
		); err != nil {
			return fmt.Errorf("insert attack chain: %w", err)
		}

		if err := writeAttackChainSteps(ctx, tx, engagementID, chain.ID, steps); err != nil {
			return err
		}
		chainSteps, err = listAttackChainSteps(ctx, tx, chain.ID)
		return err
	})
	if err != nil {
		return AttackChain{}, nil, fmt.Errorf("store: create attack chain with steps in engagement %s: %w", engagementID, err)
	}
	return chain, chainSteps, nil
}

// UpdateAttackChain replaces the chain identified by chainID with in and its full set of steps,
// scoped to engagementID. Every existing attack_chain_step row for this chain is deleted and
// replaced, the same full-replacement PATCH semantics UpdateReportProfile and UpdateLibraryItem
// already use: the request carries the complete desired step list, not a delta.
func (s *Store) UpdateAttackChain(
	ctx context.Context, engagementID, chainID string, in AttackChainInput, steps []AttackChainStepInput,
) (chain AttackChain, chainSteps []AttackChainStep, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireChainInEngagement(ctx, tx, engagementID, chainID); err != nil {
			return err
		}

		now := formatTime(time.Now().UTC())
		if _, err := tx.ExecContext(ctx, `
			UPDATE attack_chain SET title = ?, summary = ?, narrative = ?, resulting_severity = ?, updated_at = ?
			WHERE id = ?`,
			in.Title, in.Summary, in.Narrative, string(in.ResultingSeverity), now, chainID,
		); err != nil {
			return fmt.Errorf("update attack chain %s: %w", chainID, err)
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM attack_chain_step WHERE chain_id = ?`, chainID); err != nil {
			return fmt.Errorf("clear steps of attack chain %s: %w", chainID, err)
		}
		if err := writeAttackChainSteps(ctx, tx, engagementID, chainID, steps); err != nil {
			return err
		}

		chain, err = getAttackChain(ctx, tx, chainID)
		if err != nil {
			return err
		}
		chainSteps, err = listAttackChainSteps(ctx, tx, chainID)
		return err
	})
	if err != nil {
		return AttackChain{}, nil, fmt.Errorf(
			"store: update attack chain %s in engagement %s: %w", chainID, engagementID, err)
	}
	return chain, chainSteps, nil
}

// DeleteAttackChain deletes the chain identified by chainID, scoped to engagementID.
// attack_chain_step rows cascade with it (ON DELETE CASCADE, migrations/0001_init.sql); nothing
// else references an attack chain, so no further cleanup is needed.
func (s *Store) DeleteAttackChain(ctx context.Context, engagementID, chainID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireChainInEngagement(ctx, tx, engagementID, chainID); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM attack_chain WHERE id = ?`, chainID)
		if err != nil {
			return fmt.Errorf("delete attack chain %s: %w", chainID, err)
		}
		return requireRowsAffected(result)
	})
	if err != nil {
		return fmt.Errorf("store: delete attack chain %s in engagement %s: %w", chainID, engagementID, err)
	}
	return nil
}

// writeAttackChainSteps inserts each of steps for chainID, in order, validating every FindingID
// belongs to engagementID first -- the same belonging check AddAttackChainStep already makes, one
// step at a time; here it covers the whole set CreateAttackChainWithSteps and UpdateAttackChain
// write atomically.
func writeAttackChainSteps(
	ctx context.Context, tx *sql.Tx, engagementID, chainID string, steps []AttackChainStepInput,
) error {
	for _, step := range steps {
		if err := requireFindingInEngagement(ctx, tx, engagementID, step.FindingID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO attack_chain_step (chain_id, finding_id, position, note) VALUES (?, ?, ?, ?)`,
			chainID, step.FindingID, step.Position, step.Note,
		); err != nil {
			return fmt.Errorf("insert attack chain step for finding %s: %w", step.FindingID, err)
		}
	}
	return nil
}

// AddAttackChainStep appends one finding to chainID's own ordered narrative, scoped to
// engagementID. It returns ErrNotFound if chainID does not name a chain of engagementID, or if
// in.FindingID does not name a finding of the same engagement -- the same belonging check
// requireFindingInEngagement already applies everywhere else a finding id crosses a package
// boundary. attack_chain_step's own PRIMARY KEY (chain_id, finding_id) and UNIQUE (chain_id,
// position) refuse a finding added twice to the same chain, or two steps sharing one position, at
// the schema itself; this method reports either as a plain wrapped error, not ErrNotFound, since
// neither is "does not exist."
func (s *Store) AddAttackChainStep(
	ctx context.Context, engagementID, chainID string, in AttackChainStepInput,
) (AttackChainStep, error) {
	step := AttackChainStep{ChainID: chainID, FindingID: in.FindingID, Position: in.Position, Note: in.Note}

	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireChainInEngagement(ctx, tx, engagementID, chainID); err != nil {
			return err
		}
		if err := requireFindingInEngagement(ctx, tx, engagementID, in.FindingID); err != nil {
			return err
		}

		_, err := tx.ExecContext(ctx, `
			INSERT INTO attack_chain_step (chain_id, finding_id, position, note) VALUES (?, ?, ?, ?)`,
			step.ChainID, step.FindingID, step.Position, step.Note,
		)
		if err != nil {
			return fmt.Errorf("insert attack chain step: %w", err)
		}
		return nil
	})
	if err != nil {
		return AttackChainStep{}, fmt.Errorf(
			"store: add step for finding %s to attack chain %s in engagement %s: %w", in.FindingID, chainID, engagementID, err)
	}
	return step, nil
}

// ListAttackChains returns every AttackChain of engagementID, oldest first.
func (s *Store) ListAttackChains(ctx context.Context, engagementID string) (chains []AttackChain, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, engagement_id, title, summary, narrative, resulting_severity, created_by, created_at, updated_at
		FROM attack_chain WHERE engagement_id = ? ORDER BY created_at, id`, engagementID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list attack chains of engagement %s: %w", engagementID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var c AttackChain
		if err := rows.Scan(
			&c.ID, &c.EngagementID, &c.Title, &c.Summary, &c.Narrative, &c.ResultingSeverity,
			&c.CreatedBy, &c.CreatedAt, &c.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("store: scan attack chain: %w", err)
		}
		chains = append(chains, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list attack chains of engagement %s: %w", engagementID, err)
	}
	return chains, nil
}

// ListAttackChainSteps returns every AttackChainStep of chainID, scoped to engagementID, in
// position order. It returns ErrNotFound if chainID does not name a chain of engagementID.
func (s *Store) ListAttackChainSteps(ctx context.Context, engagementID, chainID string) ([]AttackChainStep, error) {
	if err := requireChainInEngagement(ctx, s.db, engagementID, chainID); err != nil {
		return nil, fmt.Errorf("store: list steps of attack chain %s in engagement %s: %w", chainID, engagementID, err)
	}
	steps, err := listAttackChainSteps(ctx, s.db, chainID)
	if err != nil {
		return nil, fmt.Errorf("store: list steps of attack chain %s: %w", chainID, err)
	}
	return steps, nil
}

// listAttackChainSteps is ListAttackChainSteps' own querier-based core, reused by
// CreateAttackChainWithSteps and UpdateAttackChain to read back what they just wrote, inside the
// same transaction, with the same display_id join.
func listAttackChainSteps(ctx context.Context, q querier, chainID string) (steps []AttackChainStep, err error) {
	rows, err := q.QueryContext(ctx, `
		SELECT s.chain_id, s.finding_id, f.display_id, s.position, s.note
		FROM attack_chain_step s JOIN finding f ON f.id = s.finding_id
		WHERE s.chain_id = ? ORDER BY s.position`, chainID,
	)
	if err != nil {
		return nil, fmt.Errorf("query attack chain steps: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var st AttackChainStep
		if err := rows.Scan(&st.ChainID, &st.FindingID, &st.DisplayID, &st.Position, &st.Note); err != nil {
			return nil, fmt.Errorf("scan attack chain step: %w", err)
		}
		steps = append(steps, st)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query attack chain steps: %w", err)
	}
	return steps, nil
}

// requireChainInEngagement returns ErrNotFound unless chainID names an AttackChain that belongs to
// engagementID, the same belonging check requireFindingInEngagement makes for a finding id.
func requireChainInEngagement(ctx context.Context, q querier, engagementID, chainID string) error {
	var exists int
	err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM attack_chain WHERE id = ? AND engagement_id = ?`, chainID, engagementID,
	).Scan(&exists)
	if err != nil {
		return fmt.Errorf("check attack chain %s belongs to engagement %s: %w", chainID, engagementID, err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	return nil
}
