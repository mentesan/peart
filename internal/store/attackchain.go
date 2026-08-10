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
// own record, which is why the note lives here and not on the finding.
type AttackChainStep struct {
	ChainID   string
	FindingID string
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

// AddAttackChainStep appends one finding to chainID's own ordered narrative, scoped to
// engagementID. It returns ErrNotFound if chainID does not name a chain of engagementID, or if
// in.FindingID does not name a finding of the same engagement -- the same belonging check
// requireFindingInEngagement already applies everywhere else a finding id crosses a package
// boundary. attack_chain_step's own PRIMARY KEY (chain_id, finding_id) and UNIQUE (chain_id,
// position) refuse a finding added twice to the same chain, or two steps sharing one position, at
// the schema itself; this method reports either as a plain wrapped error, not ErrNotFound, since
// neither is "does not exist."
func (s *Store) AddAttackChainStep(ctx context.Context, engagementID, chainID string, in AttackChainStepInput) (AttackChainStep, error) {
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
func (s *Store) ListAttackChainSteps(ctx context.Context, engagementID, chainID string) (steps []AttackChainStep, err error) {
	if err := requireChainInEngagement(ctx, s.db, engagementID, chainID); err != nil {
		return nil, fmt.Errorf("store: list steps of attack chain %s in engagement %s: %w", chainID, engagementID, err)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT chain_id, finding_id, position, note FROM attack_chain_step
		WHERE chain_id = ? ORDER BY position`, chainID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list steps of attack chain %s: %w", chainID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var st AttackChainStep
		if err := rows.Scan(&st.ChainID, &st.FindingID, &st.Position, &st.Note); err != nil {
			return nil, fmt.Errorf("store: scan attack chain step: %w", err)
		}
		steps = append(steps, st)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list steps of attack chain %s: %w", chainID, err)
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
