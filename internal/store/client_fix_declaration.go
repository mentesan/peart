// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ClientFixState is what a client says about a finding they have worked on: the third axis of the
// model (ADR 0021), with a vocabulary of its own.
//
// It deliberately shares no value with domain.VerificationStatus, which is what the consultancy
// verified, or with the disposition values, which are what the consultancy declared. A reader who
// confuses the three is the failure this separation exists to prevent, and identical words are how
// that confusion would start.
type ClientFixState string

// The three states a client can declare. Withdrawn is how a declaration is taken back: an absence
// stated as a claim, so that nothing is ever deleted and the history stays readable.
const (
	ClientFixFixed     ClientFixState = "fixed"
	ClientFixMitigated ClientFixState = "mitigated"
	ClientFixWithdrawn ClientFixState = "withdrawn"
)

// Valid reports whether s is one of the three declared states.
func (s ClientFixState) Valid() bool {
	switch s {
	case ClientFixFixed, ClientFixMitigated, ClientFixWithdrawn:
		return true
	}
	return false
}

// ErrInvalidClientFixState means a value is not one of the three states a client may declare.
var ErrInvalidClientFixState = errors.New("store: invalid client fix state")

// ClientFixDeclaration is one statement a client made about one finding, at one moment.
//
// DeclaredBy and DeclaredByLabel travel together and neither is a foreign key: removing the portal
// account that declared must leave this row readable, which is the whole reason the column is
// plain (see the migration, and A-PORTAL-ACCOUNT-CAN-BE-REMOVED-NOT-ONLY-SILENCED).
type ClientFixDeclaration struct {
	ID              string
	FindingID       string
	State           ClientFixState
	Note            string
	DeclaredBy      string
	DeclaredByLabel string
	DeclaredAt      time.Time
}

// ClientFixDeclarationInput is one new declaration. There is no update and no delete: correcting a
// declaration is making another one.
type ClientFixDeclarationInput struct {
	FindingID       string
	State           ClientFixState
	Note            string
	DeclaredBy      string
	DeclaredByLabel string
}

// DeclareClientFix appends one declaration and returns it.
//
// Append only, always: this never updates or deletes, so a client cannot take back what they said
// after a retest contradicted it. Scope is not checked here and must not be -- the caller resolves
// the finding against the client first, which is the only place that knows who is asking (see
// internal/portal's own DeclareFix).
func (s *Store) DeclareClientFix(
	ctx context.Context, in ClientFixDeclarationInput, now time.Time,
) (ClientFixDeclaration, error) {
	if !in.State.Valid() {
		return ClientFixDeclaration{}, fmt.Errorf("%w: %q", ErrInvalidClientFixState, in.State)
	}
	rec := ClientFixDeclaration{
		ID:              s.ids.NewULID(now),
		FindingID:       in.FindingID,
		State:           in.State,
		Note:            in.Note,
		DeclaredBy:      in.DeclaredBy,
		DeclaredByLabel: in.DeclaredByLabel,
		DeclaredAt:      now.UTC(),
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO client_fix_declaration (
			id, finding_id, state, note, declared_by, declared_by_label, declared_at
		) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.FindingID, string(rec.State), rec.Note, rec.DeclaredBy, rec.DeclaredByLabel,
		formatTime(rec.DeclaredAt),
	)
	if err != nil {
		return ClientFixDeclaration{}, fmt.Errorf("store: declare client fix on %s: %w", in.FindingID, err)
	}
	return rec, nil
}

// clientFixColumns and clientFixOrder are shared by the two reads below, so "the newest" means the
// same thing in both. The tie-break on id matters: two declarations in the same second must have
// one order, or the screen shuffles between loads for a reason no reader can name.
const clientFixColumns = `id, finding_id, state, note, declared_by, declared_by_label, declared_at`

const clientFixOrder = ` ORDER BY declared_at DESC, id DESC`

// ListClientFixDeclarations returns every declaration made about findingID, newest first. The whole
// history, because the history is the point: a client who declared, withdrew and declared again
// left three rows and all three are part of the record.
func (s *Store) ListClientFixDeclarations(ctx context.Context, findingID string) ([]ClientFixDeclaration, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+clientFixColumns+` FROM client_fix_declaration WHERE finding_id = ?`+clientFixOrder,
		findingID)
	if err != nil {
		return nil, fmt.Errorf("store: list client fix declarations for %s: %w", findingID, err)
	}
	defer func() { _ = rows.Close() }()

	var out []ClientFixDeclaration
	for rows.Next() {
		rec, err := scanClientFixDeclaration(rows)
		if err != nil {
			return nil, fmt.Errorf("store: list client fix declarations for %s: %w", findingID, err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list client fix declarations for %s: %w", findingID, err)
	}
	return out, nil
}

// LatestClientFixDeclaration returns the newest declaration for findingID, or ErrNotFound when the
// client has never said anything about it. The current state is a read of the last row rather than
// a stored column, so there is no second place for it to disagree with the history.
func (s *Store) LatestClientFixDeclaration(ctx context.Context, findingID string) (ClientFixDeclaration, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+clientFixColumns+` FROM client_fix_declaration WHERE finding_id = ?`+clientFixOrder+` LIMIT 1`,
		findingID)
	rec, err := scanClientFixDeclaration(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ClientFixDeclaration{}, ErrNotFound
		}
		return ClientFixDeclaration{}, fmt.Errorf("store: latest client fix declaration for %s: %w", findingID, err)
	}
	return rec, nil
}

// CountClientFixDeclaredFindings counts the findings of one engagement whose newest declaration is
// a claim rather than a withdrawal. It is what the engagement dashboard shows the pentester.
//
// The correlated subquery picks the newest row per finding with the same ordering the reads use, so
// a withdrawal correctly removes a finding from the count instead of leaving it there forever.
func (s *Store) CountClientFixDeclaredFindings(ctx context.Context, engagementID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM finding f
		WHERE f.engagement_id = ?
		  AND (
			SELECT d.state FROM client_fix_declaration d
			WHERE d.finding_id = f.id
			ORDER BY d.declared_at DESC, d.id DESC LIMIT 1
		  ) IN ('fixed', 'mitigated')`, engagementID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: count client fix declared findings of %s: %w", engagementID, err)
	}
	return n, nil
}

// rowScanner is what *sql.Row and *sql.Rows have in common, so one scan serves both reads.
type rowScanner interface {
	Scan(dest ...any) error
}

func scanClientFixDeclaration(sc rowScanner) (ClientFixDeclaration, error) {
	var (
		rec        ClientFixDeclaration
		state      string
		declaredBy sql.NullString
		declaredAt string
	)
	if err := sc.Scan(
		&rec.ID, &rec.FindingID, &state, &rec.Note, &declaredBy, &rec.DeclaredByLabel, &declaredAt,
	); err != nil {
		return ClientFixDeclaration{}, err
	}
	rec.State = ClientFixState(state)
	rec.DeclaredBy = declaredBy.String
	at, err := time.Parse(time.RFC3339, declaredAt)
	if err != nil {
		return ClientFixDeclaration{}, fmt.Errorf("declared_at %q: %w", declaredAt, err)
	}
	rec.DeclaredAt = at
	return rec, nil
}
