package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/mentesan/peart/internal/domain"
)

// ReportProfile is a reusable report configuration: docs/prd.md section 10. It is not itself the
// resolved document -- internal/report.Resolve (task 7.1) is what turns one of these, plus an
// engagement's own data, into that -- only the configuration a document is resolved against.
type ReportProfile struct {
	ID, Slug, Name                      string
	IsBuiltin                           bool
	ChainMode                           domain.ChainMode
	CoverageDetail                      domain.CoverageDetail
	Locale                              *string
	WatermarkText, ConfidentialityLabel string
	CreatedAt, UpdatedAt                string
}

const reportProfileColumns = `id, slug, name, is_builtin, chain_mode, coverage_detail, locale,
	watermark_text, confidentiality_label, created_at, updated_at`

func scanReportProfile(row *sql.Row) (ReportProfile, error) {
	var p ReportProfile
	var chainMode, coverageDetail string
	err := row.Scan(
		&p.ID, &p.Slug, &p.Name, &p.IsBuiltin, &chainMode, &coverageDetail, &p.Locale,
		&p.WatermarkText, &p.ConfidentialityLabel, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return ReportProfile{}, err
	}
	p.ChainMode = domain.ChainMode(chainMode)
	p.CoverageDetail = domain.CoverageDetail(coverageDetail)
	return p, nil
}

// GetReportProfile returns the ReportProfile identified by id, or ErrNotFound.
func (s *Store) GetReportProfile(ctx context.Context, id string) (ReportProfile, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+reportProfileColumns+` FROM report_profile WHERE id = ?`, id)
	p, err := scanReportProfile(row)
	if err != nil {
		return ReportProfile{}, fmt.Errorf("store: get report profile %s: %w", id, wrapNotFound(err))
	}
	return p, nil
}

// ReportProfileSection is one row of report_profile_section: whether one optional document
// section (docs/prd.md section 11's "Opcionais") is active for a profile, and where it sits
// relative to the others. A section absent from this list is not active -- negação por padrão,
// the same stance report_profile_field and domain.FieldVisibility take for a field.
type ReportProfileSection struct {
	SectionKey string
	Enabled    bool
	Position   int
}

// ListReportProfileSections returns every report_profile_section row for profileID, ordered by
// Position.
func (s *Store) ListReportProfileSections(
	ctx context.Context, profileID string,
) (sections []ReportProfileSection, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT section_key, enabled, position FROM report_profile_section
		WHERE profile_id = ? ORDER BY position, section_key`, profileID)
	if err != nil {
		return nil, fmt.Errorf("store: list sections of report profile %s: %w", profileID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var sec ReportProfileSection
		if err := rows.Scan(&sec.SectionKey, &sec.Enabled, &sec.Position); err != nil {
			return nil, fmt.Errorf("store: list sections of report profile %s: %w", profileID, err)
		}
		sections = append(sections, sec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list sections of report profile %s: %w", profileID, err)
	}
	return sections, nil
}

// ListReportProfileFields returns profileID's report_profile_field rows as a field_key -> enabled
// map, exactly the shape domain.FieldVisibility's profileDefaults parameter expects.
func (s *Store) ListReportProfileFields(ctx context.Context, profileID string) (fields map[string]bool, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT field_key, enabled FROM report_profile_field WHERE profile_id = ?`, profileID)
	if err != nil {
		return nil, fmt.Errorf("store: list fields of report profile %s: %w", profileID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	fields = map[string]bool{}
	for rows.Next() {
		var key string
		var enabled bool
		if err := rows.Scan(&key, &enabled); err != nil {
			return nil, fmt.Errorf("store: list fields of report profile %s: %w", profileID, err)
		}
		fields[key] = enabled
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list fields of report profile %s: %w", profileID, err)
	}
	return fields, nil
}

// ListReportProfileFieldOverrides returns findingID's report_profile_field_override rows for
// profileID as a field_key -> visible map, exactly the shape domain.FieldVisibility's
// findingOverrides parameter expects. report_profile_field_override is sparse by design
// (migrations/0001_init.sql's own comment): most findings have none, and a nil map is a valid,
// empty result, not an error.
func (s *Store) ListReportProfileFieldOverrides(
	ctx context.Context, profileID, findingID string,
) (overrides map[string]bool, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT field_key, visible FROM report_profile_field_override
		WHERE profile_id = ? AND finding_id = ?`, profileID, findingID)
	if err != nil {
		return nil, fmt.Errorf("store: list field overrides of finding %s: %w", findingID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	overrides = map[string]bool{}
	for rows.Next() {
		var key string
		var visible bool
		if err := rows.Scan(&key, &visible); err != nil {
			return nil, fmt.Errorf("store: list field overrides of finding %s: %w", findingID, err)
		}
		overrides[key] = visible
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list field overrides of finding %s: %w", findingID, err)
	}
	return overrides, nil
}
