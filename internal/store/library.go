// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// LibraryItem is a reusable finding template, docs/prd.md section 9: the same content fields as a
// Finding, copied -- never referenced -- into one at use time (readLibraryItemForCopy,
// CreateFindingFromLibraryItem, finding.go). Version and UsageCount are read only from the HTTP
// layer's point of view; this package is the only writer of either.
type LibraryItem struct {
	ID                                                                  string
	Title                                                               string
	Class                                                               domain.FindingClass
	Severity                                                            domain.Severity
	ExecutiveSummary, TechnicalDescription, Recommendation, DefenseNote string
	ReferencesNote                                                      string
	ExploitationSteps                                                   string
	Tags                                                                []string
	Mappings                                                            []domain.FindingMapping
	Version, UsageCount                                                 int
	IsActive                                                            bool
	CreatedBy                                                           *string
	CreatedAt, UpdatedAt                                                string
}

// LibraryItemInput is the create/update shape: docs/prd.md section 9's content fields plus tags,
// mappings and IsActive. See api/openapi.yaml's LibraryItemInput.
//
// IsActive is a pointer because POST and PATCH share this one shape (the same schema, no separate
// partial-update type): CreateLibraryItem ignores it outright, a new item is always active, but
// UpdateLibraryItem must tell "the caller omitted is_active" apart from "the caller explicitly
// asked to retire it" -- nil is the former and leaves the current value alone, exactly the
// COALESCE UpdateLibraryItem's own UPDATE statement uses. A plain bool could not make that
// distinction: its zero value and an explicit false are the same bit pattern.
type LibraryItemInput struct {
	Title                                                               string
	Class                                                               domain.FindingClass
	Severity                                                            domain.Severity
	ExecutiveSummary, TechnicalDescription, Recommendation, DefenseNote string
	ReferencesNote                                                      string
	ExploitationSteps                                                   string
	Tags                                                                []string
	Mappings                                                            []domain.FindingMapping
	IsActive                                                            *bool
}

// LibraryItemFilter is GET /library/items' own two query parameters: free text and an exact tag.
type LibraryItemFilter struct {
	// Query matches against title, every content field, and any mapping's code or label --
	// docs/prd.md section 9: "pesquisáveis por título, texto e mapeamento CWE/OWASP."
	Query string
	Tag   string
}

// CreateLibraryItem inserts a new library item from in, along with its tags and mappings in the
// same transaction. Version starts at 1; UsageCount at 0, since nothing has copied it into a
// finding yet.
func (s *Store) CreateLibraryItem(
	ctx context.Context, in LibraryItemInput, createdBy *string,
) (item LibraryItem, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()
		item = LibraryItem{
			ID: s.ids.NewULID(now), Title: in.Title, Class: defaultFindingClass(in.Class), Severity: in.Severity,
			ExecutiveSummary: in.ExecutiveSummary, TechnicalDescription: in.TechnicalDescription,
			Recommendation: in.Recommendation, ReferencesNote: in.ReferencesNote,
			DefenseNote: in.DefenseNote, ExploitationSteps: in.ExploitationSteps,
			Tags: in.Tags, Mappings: in.Mappings, Version: 1, UsageCount: 0, IsActive: true,
			CreatedBy: createdBy, CreatedAt: formatTime(now), UpdatedAt: formatTime(now),
		}

		_, err := tx.ExecContext(ctx, `
			INSERT INTO library_item (
				id, title, class, severity, executive_summary, technical_description, recommendation,
				references_note, defense_note, exploitation_steps, version, usage_count, is_active, created_by,
				created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 0, 1, ?, ?, ?)`,
			item.ID, item.Title, string(item.Class), string(item.Severity), item.ExecutiveSummary,
			item.TechnicalDescription, item.Recommendation, item.ReferencesNote, item.DefenseNote, item.ExploitationSteps,
			item.CreatedBy, item.CreatedAt, item.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("insert library item: %w", err)
		}

		if err := replaceLibraryItemTags(ctx, tx, item.ID, item.Tags); err != nil {
			return err
		}
		return replaceLibraryItemMappings(ctx, tx, s, item.ID, item.Mappings)
	})
	if err != nil {
		return LibraryItem{}, err
	}
	return item, nil
}

// UpdateLibraryItem replaces the library item identified by id with in, and bumps its version.
// docs/prd.md section 9's own acceptance criterion is what this method must never do: change any
// finding already created from this item. It cannot -- CreateFindingFromLibraryItem copies every
// content field at creation time and never reads back through library_item_id afterward -- so
// this method itself carries none of that guarantee; it is a property of the copy, not of the
// update.
func (s *Store) UpdateLibraryItem(ctx context.Context, id string, in LibraryItemInput) (item LibraryItem, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := formatTime(time.Now().UTC())
		result, err := tx.ExecContext(ctx, `
			UPDATE library_item SET
				title = ?, class = ?, severity = ?, executive_summary = ?, technical_description = ?,
				recommendation = ?, references_note = ?, defense_note = ?, exploitation_steps = ?, is_active = COALESCE(?, is_active),
				version = version + 1, updated_at = ?
			WHERE id = ?`,
			in.Title, string(defaultFindingClass(in.Class)), string(in.Severity), in.ExecutiveSummary,
			in.TechnicalDescription, in.Recommendation, in.ReferencesNote, in.DefenseNote, in.ExploitationSteps, in.IsActive, now, id,
		)
		if err != nil {
			return fmt.Errorf("update library item %s: %w", id, err)
		}
		if err := requireRowsAffected(result); err != nil {
			return fmt.Errorf("update library item %s: %w", id, err)
		}

		if err := replaceLibraryItemTags(ctx, tx, id, in.Tags); err != nil {
			return err
		}
		if err := replaceLibraryItemMappings(ctx, tx, s, id, in.Mappings); err != nil {
			return err
		}

		item, err = getLibraryItem(ctx, tx, id)
		return err
	})
	if err != nil {
		return LibraryItem{}, err
	}
	return item, nil
}

// DeleteLibraryItem removes the library item identified by id. Its own tags and mappings cascade
// away with it (library_item_tag.item_id and library_item_mapping.item_id are both ON DELETE
// CASCADE, migrations/0001); a finding created from it keeps its own content unchanged -- copied at
// creation time and never referenced afterward, CreateFindingFromLibraryItem's own doc comment
// already establishes this -- and loses only the provenance pointer, library_item_id set to NULL by
// that same column's own ON DELETE SET NULL. No "in use" guard: unlike store.DeleteMethodology,
// nothing can break by deleting a library item, so the schema's own two FK actions are the whole
// implementation; this method is the DELETE statement they act on.
func (s *Store) DeleteLibraryItem(ctx context.Context, id string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `DELETE FROM library_item WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("delete library item %s: %w", id, err)
		}
		return requireRowsAffected(result)
	})
	if err != nil {
		return fmt.Errorf("store: delete library item %s: %w", id, err)
	}
	return nil
}

func getLibraryItem(ctx context.Context, q querier, id string) (LibraryItem, error) {
	var item LibraryItem
	var class, severity string
	err := q.QueryRowContext(ctx, `
		SELECT id, title, class, severity, executive_summary, technical_description, recommendation,
		       references_note, defense_note, exploitation_steps, version, usage_count, is_active, created_by,
		       created_at, updated_at
		FROM library_item WHERE id = ?`, id,
	).Scan(&item.ID, &item.Title, &class, &severity, &item.ExecutiveSummary, &item.TechnicalDescription,
		&item.Recommendation, &item.ReferencesNote, &item.DefenseNote, &item.ExploitationSteps, &item.Version, &item.UsageCount,
		&item.IsActive, &item.CreatedBy, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return LibraryItem{}, fmt.Errorf("store: get library item %s: %w", id, wrapNotFound(err))
	}
	item.Class = domain.FindingClass(class)
	item.Severity = domain.Severity(severity)

	item.Tags, err = listLibraryItemTags(ctx, q, id)
	if err != nil {
		return LibraryItem{}, err
	}
	item.Mappings, err = readLibraryItemMappingsForCopy(ctx, q, id)
	if err != nil {
		return LibraryItem{}, err
	}
	return item, nil
}

// ListLibraryItems returns active library items matching filter, newest first, keyset paginated by
// id exactly like listFindingIDs: after is the last id of the previous page, or "" for the first
// one, and limit rows are returned when at least that many still match. A retired item
// (is_active = 0) never appears in search results -- api/openapi.yaml's LibraryItemInput.is_active
// comment: "retire an item without deleting it," and a template nobody should reuse belongs out of
// the search a pentester picks one from, not merely marked somehow in it.
func (s *Store) ListLibraryItems(
	ctx context.Context, filter LibraryItemFilter, after string, limit int,
) (items []LibraryItem, err error) {
	var b strings.Builder
	args := []any{}
	b.WriteString(`SELECT DISTINCT li.id FROM library_item li`)
	if filter.Query != "" {
		b.WriteString(` LEFT JOIN library_item_mapping m ON m.item_id = li.id`)
	}
	b.WriteString(` WHERE li.is_active = 1`)

	if filter.Query != "" {
		b.WriteString(` AND (
			li.title LIKE '%' || ? || '%' OR li.executive_summary LIKE '%' || ? || '%' OR
			li.technical_description LIKE '%' || ? || '%' OR li.recommendation LIKE '%' || ? || '%' OR
			li.references_note LIKE '%' || ? || '%' OR
			li.defense_note LIKE '%' || ? || '%' OR li.exploitation_steps LIKE '%' || ? || '%' OR
			m.code LIKE '%' || ? || '%' OR m.label LIKE '%' || ? || '%'
		)`)
		for range 9 {
			args = append(args, filter.Query)
		}
	}
	if filter.Tag != "" {
		b.WriteString(` AND EXISTS (SELECT 1 FROM library_item_tag t WHERE t.item_id = li.id AND t.tag = ?)`)
		args = append(args, filter.Tag)
	}
	if after != "" {
		b.WriteString(` AND li.id > ?`)
		args = append(args, after)
	}
	b.WriteString(` ORDER BY li.id LIMIT ?`)
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("store: list library items: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("store: list library items: %w", err)
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, fmt.Errorf("store: list library items: %w", err)
	}

	items = make([]LibraryItem, 0, len(ids))
	for _, id := range ids {
		item, err := getLibraryItem(ctx, s.db, id)
		if err != nil {
			return nil, fmt.Errorf("store: list library items: %w", err)
		}
		items = append(items, item)
	}
	return items, nil
}

func listLibraryItemTags(ctx context.Context, q querier, itemID string) (tags []string, err error) {
	rows, err := q.QueryContext(ctx, `SELECT tag FROM library_item_tag WHERE item_id = ? ORDER BY tag`, itemID)
	if err != nil {
		return nil, fmt.Errorf("list tags of library item %s: %w", itemID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return nil, fmt.Errorf("list tags of library item %s: %w", itemID, err)
		}
		tags = append(tags, tag)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list tags of library item %s: %w", itemID, err)
	}
	return tags, nil
}

// replaceLibraryItemTags is replaceFindingMappings' own counterpart for library_item_tag: delete
// every existing row for itemID, then insert exactly the set tags names. A duplicate name in tags
// collapses to one row, since library_item_tag's primary key is (item_id, tag).
func replaceLibraryItemTags(ctx context.Context, tx *sql.Tx, itemID string, tags []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM library_item_tag WHERE item_id = ?`, itemID); err != nil {
		return fmt.Errorf("clear tags of library item %s: %w", itemID, err)
	}
	for _, tag := range tags {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO library_item_tag (item_id, tag) VALUES (?, ?)`, itemID, tag,
		); err != nil {
			return fmt.Errorf("insert tag of library item %s: %w", itemID, err)
		}
	}
	return nil
}

// replaceLibraryItemMappings is replaceFindingMappings' own counterpart for library_item_mapping.
func replaceLibraryItemMappings(
	ctx context.Context, tx *sql.Tx, s *Store, itemID string, mappings []domain.FindingMapping,
) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM library_item_mapping WHERE item_id = ?`, itemID); err != nil {
		return fmt.Errorf("clear mappings of library item %s: %w", itemID, err)
	}
	for _, m := range mappings {
		id := s.ids.NewULID(time.Now().UTC())
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO library_item_mapping (id, item_id, taxonomy, code, label) VALUES (?, ?, ?, ?, ?)`,
			id, itemID, m.Taxonomy, m.Code, m.Label,
		); err != nil {
			return fmt.Errorf("insert mapping of library item %s: %w", itemID, err)
		}
	}
	return nil
}
