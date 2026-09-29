// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Technique is one row of the technique table: PEART's own frozen spine for a testing procedure --
// title, applies_to, keywords, mappings and references, identical across every locale translating it
// (internal/techniques.Technique's own doc comment). Origin distinguishes a technique PEART ships
// ("system") from one an installation wrote or customised ("user"); Edited marks a system technique
// an installation has since modified in place, so a later reimport of the same ExternalID knows not
// to overwrite it silently.
type Technique struct {
	ID         string
	ExternalID string
	Title      string
	AppliesTo  []string
	Keywords   []string
	Origin     string
	Edited     bool
	CreatedAt  string
	UpdatedAt  string
}

// TechniqueMapping is one row of technique_mapping: a checklist entry or weakness a technique
// corresponds to. Version and Title are empty for the framework they do not apply to
// (internal/techniques.Mapping's own doc comment: WSTG/ASVS carry Version and leave Title empty;
// CWE carries Title and leaves Version empty). JSON tags exist so this type serializes cleanly into
// finding.technique_snapshot (CreateFindingFromTechnique), the same snake_case convention
// domain.FindingSnapshot already uses for its own canonical JSON.
type TechniqueMapping struct {
	ID        string `json:"id"`
	Framework string `json:"framework"`
	Code      string `json:"code"`
	Version   string `json:"version"`
	Title     string `json:"title"`
}

// TechniqueReference is one row of technique_reference: further reading a technique points to.
type TechniqueReference struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Publisher string `json:"publisher"`
	Type      string `json:"type"`
	URL       string `json:"url"`
}

// TechniqueLocaleInput is UpsertTechniqueLocale's own input: one locale's own translation of a
// technique's seven translatable fields.
type TechniqueLocaleInput struct {
	Locale         string
	Objective      string
	Requirements   []string
	Procedure      []string
	SecureBehavior string
	Evidence       []string
	Safety         string
	Remediation    string
}

// TechniqueWriteOutcome names what UpsertTechnique actually did with the technique row it was
// asked to write: the three-way provenance rule ImportBundledTechniques applies, spelled out as a
// value its own caller can count rather than re-derive.
type TechniqueWriteOutcome string

const (
	TechniqueInserted TechniqueWriteOutcome = "inserted"
	TechniqueUpdated  TechniqueWriteOutcome = "updated"
	TechniqueSkipped  TechniqueWriteOutcome = "skipped"
)

// TechniqueUpsertInput is UpsertTechnique's own input: the frozen-spine fields alone, identified by
// ExternalID. Mappings and references are written separately, by ReplaceTechniqueMappings and
// ReplaceTechniqueReferences, so a caller correcting only a technique's own title never has to
// resend its whole reference list.
type TechniqueUpsertInput struct {
	ExternalID string
	Title      string
	AppliesTo  []string
	Keywords   []string
}

// UpsertTechnique creates or updates the technique identified by in.ExternalID, honouring
// provenance: absent, it is inserted with Origin "system" and Edited false, returning
// TechniqueInserted; present with Origin "system" and Edited false, its spine (title, applies_to,
// keywords) is overwritten from in, returning TechniqueUpdated; present with Origin "user" or
// Edited true, it is left untouched, returning TechniqueSkipped -- an installation's own
// customisation, or a technique it wrote itself, is never silently overwritten by a reimport of the
// bundled seed.
func (s *Store) UpsertTechnique(ctx context.Context, in TechniqueUpsertInput) (tech Technique, outcome TechniqueWriteOutcome, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var innerErr error
		tech, outcome, innerErr = upsertTechniqueSpine(ctx, tx, s, in)
		return innerErr
	})
	if err != nil {
		return Technique{}, "", fmt.Errorf("store: upsert technique %s: %w", in.ExternalID, err)
	}
	return tech, outcome, nil
}

func upsertTechniqueSpine(ctx context.Context, tx *sql.Tx, s *Store, in TechniqueUpsertInput) (Technique, TechniqueWriteOutcome, error) {
	appliesTo, err := marshalStringList(in.AppliesTo)
	if err != nil {
		return Technique{}, "", fmt.Errorf("encode applies_to of technique %s: %w", in.ExternalID, err)
	}
	keywords, err := marshalStringList(in.Keywords)
	if err != nil {
		return Technique{}, "", fmt.Errorf("encode keywords of technique %s: %w", in.ExternalID, err)
	}

	var id, origin string
	var edited bool
	err = tx.QueryRowContext(ctx,
		`SELECT id, origin, edited FROM technique WHERE external_id = ?`, in.ExternalID,
	).Scan(&id, &origin, &edited)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		now := formatTime(time.Now().UTC())
		tech := Technique{
			ID: s.ids.NewULID(time.Now().UTC()), ExternalID: in.ExternalID, Title: in.Title,
			AppliesTo: in.AppliesTo, Keywords: in.Keywords, Origin: "system", Edited: false, CreatedAt: now, UpdatedAt: now,
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO technique (id, external_id, title, applies_to, keywords, origin, edited, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 'system', 0, ?, ?)`,
			tech.ID, tech.ExternalID, tech.Title, appliesTo, keywords, now, now,
		); err != nil {
			return Technique{}, "", fmt.Errorf("insert technique %s: %w", in.ExternalID, err)
		}
		return tech, TechniqueInserted, nil
	case err != nil:
		return Technique{}, "", fmt.Errorf("look up technique %s: %w", in.ExternalID, err)
	}

	if origin != "system" || edited {
		existing, err := getTechnique(ctx, tx, id)
		if err != nil {
			return Technique{}, "", err
		}
		return existing, TechniqueSkipped, nil
	}

	now := formatTime(time.Now().UTC())
	if _, err := tx.ExecContext(ctx,
		`UPDATE technique SET title = ?, applies_to = ?, keywords = ?, updated_at = ? WHERE id = ?`,
		in.Title, appliesTo, keywords, now, id,
	); err != nil {
		return Technique{}, "", fmt.Errorf("update technique %s: %w", in.ExternalID, err)
	}
	updated, err := getTechnique(ctx, tx, id)
	if err != nil {
		return Technique{}, "", err
	}
	return updated, TechniqueUpdated, nil
}

func getTechnique(ctx context.Context, q querier, id string) (Technique, error) {
	var t Technique
	var appliesTo, keywords string
	err := q.QueryRowContext(ctx, `
		SELECT id, external_id, title, applies_to, keywords, origin, edited, created_at, updated_at
		FROM technique WHERE id = ?`, id,
	).Scan(&t.ID, &t.ExternalID, &t.Title, &appliesTo, &keywords, &t.Origin, &t.Edited, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return Technique{}, fmt.Errorf("store: get technique %s: %w", id, wrapNotFound(err))
	}
	if err := json.Unmarshal([]byte(appliesTo), &t.AppliesTo); err != nil {
		return Technique{}, fmt.Errorf("store: get technique %s: decode applies_to: %w", id, err)
	}
	if err := json.Unmarshal([]byte(keywords), &t.Keywords); err != nil {
		return Technique{}, fmt.Errorf("store: get technique %s: decode keywords: %w", id, err)
	}
	return t, nil
}

// ReplaceTechniqueMappings replaces techniqueID's entire technique_mapping set with mappings, the
// same delete-then-insert semantics replaceFindingMappings already uses for finding_mapping.
func (s *Store) ReplaceTechniqueMappings(ctx context.Context, techniqueID string, mappings []TechniqueMapping) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return replaceTechniqueMappings(ctx, tx, s, techniqueID, mappings)
	})
	if err != nil {
		return fmt.Errorf("store: replace mappings of technique %s: %w", techniqueID, err)
	}
	return nil
}

func replaceTechniqueMappings(ctx context.Context, tx *sql.Tx, s *Store, techniqueID string, mappings []TechniqueMapping) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM technique_mapping WHERE technique_id = ?`, techniqueID); err != nil {
		return fmt.Errorf("clear mappings of technique %s: %w", techniqueID, err)
	}
	for _, m := range mappings {
		id := s.ids.NewULID(time.Now().UTC())
		var version, title any
		if m.Version != "" {
			version = m.Version
		}
		if m.Title != "" {
			title = m.Title
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO technique_mapping (id, technique_id, framework, code, version, title) VALUES (?, ?, ?, ?, ?, ?)`,
			id, techniqueID, m.Framework, m.Code, version, title,
		); err != nil {
			return fmt.Errorf("insert mapping of technique %s: %w", techniqueID, err)
		}
	}
	return nil
}

// ReplaceTechniqueReferences replaces techniqueID's entire technique_reference set with refs, the
// same delete-then-insert semantics ReplaceTechniqueMappings uses for its own sibling table.
func (s *Store) ReplaceTechniqueReferences(ctx context.Context, techniqueID string, refs []TechniqueReference) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return replaceTechniqueReferences(ctx, tx, s, techniqueID, refs)
	})
	if err != nil {
		return fmt.Errorf("store: replace references of technique %s: %w", techniqueID, err)
	}
	return nil
}

func replaceTechniqueReferences(ctx context.Context, tx *sql.Tx, s *Store, techniqueID string, refs []TechniqueReference) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM technique_reference WHERE technique_id = ?`, techniqueID); err != nil {
		return fmt.Errorf("clear references of technique %s: %w", techniqueID, err)
	}
	for _, r := range refs {
		id := s.ids.NewULID(time.Now().UTC())
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO technique_reference (id, technique_id, title, publisher, type, url) VALUES (?, ?, ?, ?, ?, ?)`,
			id, techniqueID, r.Title, r.Publisher, r.Type, r.URL,
		); err != nil {
			return fmt.Errorf("insert reference of technique %s: %w", techniqueID, err)
		}
	}
	return nil
}

// UpsertTechniqueLocale writes one locale's own translation of techniqueID's seven translatable
// fields, keyed by (technique_id, locale) -- idx_technique_locale_unique. A caller rewriting the
// same technique's same locale overwrites it wholesale; there is no partial-field update.
func (s *Store) UpsertTechniqueLocale(ctx context.Context, techniqueID string, in TechniqueLocaleInput) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return upsertTechniqueLocale(ctx, tx, s, techniqueID, in)
	})
	if err != nil {
		return fmt.Errorf("store: upsert locale %s of technique %s: %w", in.Locale, techniqueID, err)
	}
	return nil
}

func upsertTechniqueLocale(ctx context.Context, tx *sql.Tx, s *Store, techniqueID string, in TechniqueLocaleInput) error {
	requirements, err := marshalStringList(in.Requirements)
	if err != nil {
		return fmt.Errorf("encode requirements of technique %s locale %s: %w", techniqueID, in.Locale, err)
	}
	procedure, err := marshalStringList(in.Procedure)
	if err != nil {
		return fmt.Errorf("encode procedure of technique %s locale %s: %w", techniqueID, in.Locale, err)
	}
	evidenceList, err := marshalStringList(in.Evidence)
	if err != nil {
		return fmt.Errorf("encode evidence of technique %s locale %s: %w", techniqueID, in.Locale, err)
	}

	id := s.ids.NewULID(time.Now().UTC())
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO technique_locale (
			id, technique_id, locale, objective, requirements, procedure, secure_behavior, evidence, safety, remediation
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (technique_id, locale) DO UPDATE SET
			objective = excluded.objective, requirements = excluded.requirements, procedure = excluded.procedure,
			secure_behavior = excluded.secure_behavior, evidence = excluded.evidence,
			safety = excluded.safety, remediation = excluded.remediation`,
		id, techniqueID, in.Locale, in.Objective, requirements, procedure,
		in.SecureBehavior, evidenceList, in.Safety, in.Remediation,
	); err != nil {
		return fmt.Errorf("upsert technique_locale technique=%s locale=%s: %w", techniqueID, in.Locale, err)
	}
	return nil
}

// marshalStringList JSON-encodes list for a column using this schema's own JSON-as-TEXT convention
// (migrations/0017_execution_plane.sql's own header comment). A nil list encodes as "[]", never
// "null", so a caller that left a field unset reads back an empty list, not one it has to nil-check
// separately from one that was genuinely emptied.
func marshalStringList(list []string) (string, error) {
	if list == nil {
		list = []string{}
	}
	data, err := json.Marshal(list)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
