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
	return getReportProfile(ctx, s.db, id)
}

func getReportProfile(ctx context.Context, q querier, id string) (ReportProfile, error) {
	row := q.QueryRowContext(ctx, `SELECT `+reportProfileColumns+` FROM report_profile WHERE id = ?`, id)
	p, err := scanReportProfile(row)
	if err != nil {
		return ReportProfile{}, fmt.Errorf("store: get report profile %s: %w", id, wrapNotFound(err))
	}
	return p, nil
}

// ListReportProfiles returns every report profile the installation has, built-in ones first, then
// custom ones alphabetically -- api/openapi.yaml's GET /report-profiles has no pagination of its
// own because an installation realistically has a handful of these, not thousands.
func (s *Store) ListReportProfiles(ctx context.Context) (profiles []ReportProfile, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+reportProfileColumns+` FROM report_profile ORDER BY is_builtin DESC, name`)
	if err != nil {
		return nil, fmt.Errorf("store: list report profiles: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var p ReportProfile
		var chainMode, coverageDetail string
		if err := rows.Scan(
			&p.ID, &p.Slug, &p.Name, &p.IsBuiltin, &chainMode, &coverageDetail, &p.Locale,
			&p.WatermarkText, &p.ConfidentialityLabel, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("store: list report profiles: %w", err)
		}
		p.ChainMode = domain.ChainMode(chainMode)
		p.CoverageDetail = domain.CoverageDetail(coverageDetail)
		profiles = append(profiles, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list report profiles: %w", err)
	}
	return profiles, nil
}

// ErrBuiltinReportProfile means the operation targeted one of the three profiles migrations/0007
// seeds (executivo, técnico completo, reteste). docs/prd.md section 10's shipped defaults are not
// something a caller can edit or remove out from under an installation that expects them to keep
// meaning what their name says; creating a custom profile is always available instead.
var ErrBuiltinReportProfile = errors.New("store: report profile is built in and cannot be changed")

// ErrProfileSlugConflict means the slug CreateReportProfile derived from ReportProfileInput.Name
// is already in use by another report profile.
var ErrProfileSlugConflict = errors.New("store: a report profile with this slug already exists")

// ErrReportProfileInUse means DeleteReportProfile targeted a profile still assigned as some
// engagement's portal profile (engagement.portal_profile_id). api/openapi.yaml's DELETE
// /report-profiles/{id} description: refusing this outright, rather than letting ON DELETE SET
// NULL silently clear the column, is what keeps a client's portal view from losing its
// field-visibility rules with no warning to whoever deleted the profile.
var ErrReportProfileInUse = errors.New("store: report profile is assigned as an engagement's portal profile")

// ReportProfileInput is the create/update shape for a report profile: docs/prd.md section 10's
// full configuration surface, sections and fields carried in the same payload since a caller edits
// them together, never one at a time. See api/openapi.yaml's ReportProfileInput schema.
type ReportProfileInput struct {
	Name                                string
	ChainMode                           domain.ChainMode
	CoverageDetail                      domain.CoverageDetail
	Locale                              *string
	WatermarkText, ConfidentialityLabel string
	Sections                            []ReportProfileSection
	Fields                              map[string]bool
}

// profileSlug turns name into a lowercase, URL-safe identifier: a run of anything that is not an
// ASCII letter or digit collapses to one hyphen, trimmed from both ends. It is a legibility aid,
// not the primary key -- id is -- so folding an accented letter into a hyphen rather than
// transliterating it is an acceptable loss, the same tradeoff frameworkSlug's own simplicity makes
// for a framework's family/version/locale identity.
func profileSlug(name string) string {
	var b strings.Builder
	pendingHyphen := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if pendingHyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			pendingHyphen = false
			b.WriteRune(r)
		default:
			pendingHyphen = true
		}
	}
	return b.String()
}

// defaultChainMode is domain.ChainModeNone when the caller leaves ChainMode unset, the same
// "empty string means the sensible default" pattern CreateFinding's own defaultFindingClass and
// defaultDisposition already use -- report_profile.chain_mode has no DB-level DEFAULT clause that
// would rescue an empty string, since "" is not itself one of the three values its own CHECK
// constraint allows.
func defaultChainMode(m domain.ChainMode) domain.ChainMode {
	if m == "" {
		return domain.ChainModeNone
	}
	return m
}

// defaultCoverageDetail is defaultChainMode's own counterpart for coverage_detail.
func defaultCoverageDetail(d domain.CoverageDetail) domain.CoverageDetail {
	if d == "" {
		return domain.CoverageDetailNone
	}
	return d
}

// CreateReportProfile creates a new, non built-in report profile from in. Only the section and
// field entries in.Sections and in.Fields that are enabled are actually persisted; see
// writeReportProfileSections and writeReportProfileFields.
func (s *Store) CreateReportProfile(ctx context.Context, in ReportProfileInput) (p ReportProfile, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := formatTime(time.Now().UTC())
		p = ReportProfile{
			ID: s.ids.NewULID(time.Now().UTC()), Slug: profileSlug(in.Name), Name: in.Name, IsBuiltin: false,
			ChainMode: defaultChainMode(in.ChainMode), CoverageDetail: defaultCoverageDetail(in.CoverageDetail),
			Locale: in.Locale, WatermarkText: in.WatermarkText, ConfidentialityLabel: in.ConfidentialityLabel,
			CreatedAt: now, UpdatedAt: now,
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO report_profile (
				id, slug, name, is_builtin, chain_mode, coverage_detail, locale,
				watermark_text, confidentiality_label, created_at, updated_at
			) VALUES (?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Slug, p.Name, string(p.ChainMode), string(p.CoverageDetail), p.Locale,
			p.WatermarkText, p.ConfidentialityLabel, now, now,
		)
		if err != nil {
			if isConstraintViolation(err) {
				return fmt.Errorf("%w: slug=%s", ErrProfileSlugConflict, p.Slug)
			}
			return fmt.Errorf("insert report profile: %w", err)
		}

		if err := writeReportProfileSections(ctx, tx, p.ID, in.Sections); err != nil {
			return err
		}
		return writeReportProfileFields(ctx, tx, p.ID, in.Fields)
	})
	if err != nil {
		return ReportProfile{}, err
	}
	return p, nil
}

// UpdateReportProfile replaces the report profile identified by id with in: name, chain mode,
// coverage detail, locale, watermark, confidentiality label, and its full set of sections and
// fields. Refused with ErrBuiltinReportProfile for any of the three profiles migrations/0007
// seeds. The is_builtin check and the write happen in the same transaction, not as two round
// trips, the same discipline UpdateFramework's own freeze check already uses: what Build read is
// still true at the moment of the UPDATE, not merely at the moment this method started.
func (s *Store) UpdateReportProfile(
	ctx context.Context, id string, in ReportProfileInput,
) (p ReportProfile, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var builtin bool
		if scanErr := tx.QueryRowContext(ctx, `SELECT is_builtin FROM report_profile WHERE id = ?`, id).
			Scan(&builtin); scanErr != nil {
			return fmt.Errorf("store: get report profile %s: %w", id, wrapNotFound(scanErr))
		}
		if builtin {
			return fmt.Errorf("%w: %s", ErrBuiltinReportProfile, id)
		}

		now := formatTime(time.Now().UTC())
		result, err := tx.ExecContext(ctx, `
			UPDATE report_profile SET
				name = ?, chain_mode = ?, coverage_detail = ?, locale = ?,
				watermark_text = ?, confidentiality_label = ?, updated_at = ?
			WHERE id = ?`,
			in.Name, string(defaultChainMode(in.ChainMode)), string(defaultCoverageDetail(in.CoverageDetail)), in.Locale,
			in.WatermarkText, in.ConfidentialityLabel, now, id,
		)
		if err != nil {
			return fmt.Errorf("update report profile %s: %w", id, err)
		}
		if err := requireRowsAffected(result); err != nil {
			return fmt.Errorf("update report profile %s: %w", id, err)
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM report_profile_section WHERE profile_id = ?`, id); err != nil {
			return fmt.Errorf("clear sections of report profile %s: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM report_profile_field WHERE profile_id = ?`, id); err != nil {
			return fmt.Errorf("clear fields of report profile %s: %w", id, err)
		}
		if err := writeReportProfileSections(ctx, tx, id, in.Sections); err != nil {
			return err
		}
		if err := writeReportProfileFields(ctx, tx, id, in.Fields); err != nil {
			return err
		}

		p, err = getReportProfile(ctx, tx, id)
		return err
	})
	if err != nil {
		return ReportProfile{}, err
	}
	return p, nil
}

// DeleteReportProfile deletes the report profile identified by id. Refused with
// ErrBuiltinReportProfile for any of the three seeded profiles, and with ErrReportProfileInUse for
// one still set as an engagement's portal_profile_id. Deleting an unused, non built-in profile
// cascades to its own report_profile_section, report_profile_field and
// report_profile_field_override rows (ON DELETE CASCADE, migrations/0001_init.sql); it never
// touches generated_report, which keeps its own denormalised profile_name specifically so a
// deleted profile does not erase the record of what produced an already delivered artefact.
func (s *Store) DeleteReportProfile(ctx context.Context, id string) error {
	return s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var builtin bool
		if err := tx.QueryRowContext(ctx, `SELECT is_builtin FROM report_profile WHERE id = ?`, id).
			Scan(&builtin); err != nil {
			return fmt.Errorf("store: get report profile %s: %w", id, wrapNotFound(err))
		}
		if builtin {
			return fmt.Errorf("%w: %s", ErrBuiltinReportProfile, id)
		}

		var inUse bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM engagement WHERE portal_profile_id = ?)`, id,
		).Scan(&inUse); err != nil {
			return fmt.Errorf("check portal profile usage of report profile %s: %w", id, err)
		}
		if inUse {
			return fmt.Errorf("%w: %s", ErrReportProfileInUse, id)
		}

		result, err := tx.ExecContext(ctx, `DELETE FROM report_profile WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("delete report profile %s: %w", id, err)
		}
		return requireRowsAffected(result)
	})
}

// writeReportProfileSections inserts one report_profile_section row for each entry in sections
// that is Enabled. An entry that is not enabled is simply not written -- a row this function does
// not create is exactly as disabled as one explicitly marked false, so there is never a reason to
// store both, matching migrations/0007's own seed data.
func writeReportProfileSections(
	ctx context.Context, tx *sql.Tx, profileID string, sections []ReportProfileSection,
) error {
	for _, sec := range sections {
		if !sec.Enabled {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO report_profile_section (profile_id, section_key, enabled, position) VALUES (?, ?, 1, ?)`,
			profileID, sec.SectionKey, sec.Position,
		); err != nil {
			return fmt.Errorf("insert report profile section %s: %w", sec.SectionKey, err)
		}
	}
	return nil
}

// writeReportProfileFields is writeReportProfileSections' own counterpart for report_profile_field.
func writeReportProfileFields(ctx context.Context, tx *sql.Tx, profileID string, fields map[string]bool) error {
	for key, enabled := range fields {
		if !enabled {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO report_profile_field (profile_id, field_key, enabled) VALUES (?, ?, 1)`,
			profileID, key,
		); err != nil {
			return fmt.Errorf("insert report profile field %s: %w", key, err)
		}
	}
	return nil
}

// SetReportProfileFieldOverrides replaces every report_profile_field_override row for
// (profileID, findingID) with overrides. PUT is a full replacement of this pair's override set --
// api/openapi.yaml's own "sparse by design... only fields that depart from the profile default
// are stored" describes the table's shape, not a partial-merge form of this call.
func (s *Store) SetReportProfileFieldOverrides(
	ctx context.Context, profileID, findingID string, overrides map[string]bool,
) error {
	return s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM report_profile_field_override WHERE profile_id = ? AND finding_id = ?`,
			profileID, findingID,
		); err != nil {
			return fmt.Errorf("clear field overrides of finding %s: %w", findingID, err)
		}
		for key, visible := range overrides {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO report_profile_field_override (profile_id, finding_id, field_key, visible)
				VALUES (?, ?, ?, ?)`,
				profileID, findingID, key, visible,
			); err != nil {
				return fmt.Errorf("insert field override %s of finding %s: %w", key, findingID, err)
			}
		}
		return nil
	})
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
