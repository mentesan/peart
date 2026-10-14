// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/mentesan/peart/internal/evidence"
)

// InstallationSettings is migrations/0013_installation_settings.sql's own singleton row: the
// consultancy's own report branding, shared by every engagement's report unless an engagement
// overrides it (a later migration). CoverImagePath/CoverImageMime are set together and cleared
// together, the same either/or discipline Client.LogoPath/LogoMime already establishes; the same
// holds for HeaderImagePath/HeaderImageMime independently of the cover pair.
//
// The nine Default* fields (migrations/0016_installation_report_narrative_defaults.sql) are the
// installation-wide fallback for the matching store.Engagement narrative field: task 2a's two-state
// model, resolved by internal/report's own firstNonEmpty, never by anything in this package -- store
// only reads and writes the raw column, the same "no resolution logic here" discipline every other
// field on this type already keeps.
type InstallationSettings struct {
	CoverImagePath, CoverImageMime   *string
	HeaderImagePath, HeaderImageMime *string
	HeaderImagePosition              string

	DefaultReportOpeningTitle, DefaultReportOpeningText string
	DefaultConfidentialityText                          string
	DefaultScopeLimitationsText                         string
	DefaultTestTypeNotes                                string
	DefaultObjectiveText                                string
	DefaultLegalNotesText                               string
	DefaultContactInfoText                              string
	DefaultConclusionText                               string

	UpdatedAt string
}

func scanInstallationSettings(row *sql.Row) (InstallationSettings, error) {
	var s InstallationSettings
	err := row.Scan(
		&s.CoverImagePath, &s.CoverImageMime, &s.HeaderImagePath, &s.HeaderImageMime,
		&s.HeaderImagePosition,
		&s.DefaultReportOpeningTitle, &s.DefaultReportOpeningText, &s.DefaultConfidentialityText,
		&s.DefaultScopeLimitationsText, &s.DefaultTestTypeNotes, &s.DefaultObjectiveText,
		&s.DefaultLegalNotesText, &s.DefaultContactInfoText, &s.DefaultConclusionText,
		&s.UpdatedAt,
	)
	if err != nil {
		return InstallationSettings{}, err
	}
	return s, nil
}

// GetInstallationSettings returns the one row installation_settings ever has: the migration that
// creates the table seeds it, so this is a plain SELECT with no "does the row exist yet" branch.
func (s *Store) GetInstallationSettings(ctx context.Context) (InstallationSettings, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT cover_image_path, cover_image_mime, header_image_path, header_image_mime,
		       header_image_position,
		       default_report_opening_title, default_report_opening_text, default_confidentiality_text,
		       default_scope_limitations_text, default_test_type_notes, default_objective_text,
		       default_legal_notes_text, default_contact_info_text, default_conclusion_text,
		       updated_at
		FROM installation_settings WHERE id = 'singleton'`,
	)
	settings, err := scanInstallationSettings(row)
	if err != nil {
		return InstallationSettings{}, fmt.Errorf("store: get installation settings: %w", err)
	}
	return settings, nil
}

// ReportNarrativeDefaultsInput is the nine installation-wide narrative fallback fields
// SetReportNarrativeDefaults writes in one UPDATE -- a struct, not nine positional string
// parameters, the same "one input type per multi-field write" shape ClientInput, EngagementInput
// and every other *Input type in this package already use, for the same reason: nine bare strings
// in a call is a silent-transposition bug waiting to happen, a named field is not.
type ReportNarrativeDefaultsInput struct {
	ReportOpeningTitle, ReportOpeningText string
	ConfidentialityText                   string
	ScopeLimitationsText                  string
	TestTypeNotes                         string
	ObjectiveText                         string
	LegalNotesText                        string
	ContactInfoText                       string
	ConclusionText                        string
}

// SetReportNarrativeDefaults overwrites all nine installation-wide narrative defaults in one UPDATE
// and returns the updated singleton, the same round-trip-through-Get shape SetCoverImage and
// SetHeaderImagePosition already use. A field left empty in in clears that default -- this is a full
// replace, not a per-field patch, matching UpdateEngagement's own narrative fields.
func (s *Store) SetReportNarrativeDefaults(
	ctx context.Context, in ReportNarrativeDefaultsInput,
) (InstallationSettings, error) {
	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx, `
		UPDATE installation_settings SET
			default_report_opening_title = ?, default_report_opening_text = ?,
			default_confidentiality_text = ?, default_scope_limitations_text = ?,
			default_test_type_notes = ?, default_objective_text = ?,
			default_legal_notes_text = ?, default_contact_info_text = ?,
			default_conclusion_text = ?, updated_at = ?
		WHERE id = 'singleton'`,
		in.ReportOpeningTitle, in.ReportOpeningText, in.ConfidentialityText, in.ScopeLimitationsText,
		in.TestTypeNotes, in.ObjectiveText, in.LegalNotesText, in.ContactInfoText, in.ConclusionText, now,
	); err != nil {
		return InstallationSettings{}, fmt.Errorf("store: set report narrative defaults: %w", err)
	}
	return s.GetInstallationSettings(ctx)
}

// installationImageFilePath joins root and the storage path Set{Cover,Header}Image assigns: a bare
// ULID, no extension -- the same "random name, no user-derived component" discipline
// clientLogoFilePath already follows for the same reason (docs/security.md section 5 step 7).
func installationImageFilePath(root, storagePath string) string {
	return filepath.Join(root, storagePath)
}

// SetCoverImage replaces the installation's own cover image with ingested's bytes -- already run
// through evidence.Ingest by the caller -- stored unencrypted under root: this branding is not
// confidential pentest material, it is the same image every report's cover shows. Any previous
// cover image file is removed only after the new one is safely written and the row updated, so a
// failed upload never leaves the installation without the image it had before -- SetClientLogo's
// own ordering, reused here for the same reason.
func (s *Store) SetCoverImage(ctx context.Context, ingested *evidence.Result, root string) (InstallationSettings, error) {
	previous, err := s.GetInstallationSettings(ctx)
	if err != nil {
		return InstallationSettings{}, fmt.Errorf("store: set cover image: %w", err)
	}

	id := s.ids.NewULID(time.Now().UTC())
	fullPath := installationImageFilePath(root, id)
	if err := os.MkdirAll(root, privateDirMode); err != nil {
		return InstallationSettings{}, fmt.Errorf("store: set cover image: create image directory: %w", err)
	}
	if err := os.WriteFile(fullPath, ingested.Data, privateFileMode); err != nil {
		return InstallationSettings{}, fmt.Errorf("store: set cover image: write image file: %w", err)
	}

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE installation_settings SET cover_image_path = ?, cover_image_mime = ?, updated_at = ? WHERE id = 'singleton'`,
		id, ingested.MIME, now,
	); err != nil {
		_ = os.Remove(fullPath)
		return InstallationSettings{}, fmt.Errorf("store: set cover image: %w", err)
	}

	if previous.CoverImagePath != nil {
		_ = os.Remove(installationImageFilePath(root, *previous.CoverImagePath))
	}
	return s.GetInstallationSettings(ctx)
}

// DeleteCoverImage removes the installation's own cover image file and clears cover_image_path and
// cover_image_mime. Not an error when there is no cover image; there is simply nothing to do.
func (s *Store) DeleteCoverImage(ctx context.Context, root string) (InstallationSettings, error) {
	settings, err := s.GetInstallationSettings(ctx)
	if err != nil {
		return InstallationSettings{}, fmt.Errorf("store: delete cover image: %w", err)
	}
	if settings.CoverImagePath == nil {
		return settings, nil
	}

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE installation_settings SET cover_image_path = NULL, cover_image_mime = NULL, updated_at = ? WHERE id = 'singleton'`,
		now,
	); err != nil {
		return InstallationSettings{}, fmt.Errorf("store: delete cover image: %w", err)
	}

	if err := os.Remove(installationImageFilePath(root, *settings.CoverImagePath)); err != nil && !os.IsNotExist(err) {
		return InstallationSettings{}, fmt.Errorf("store: delete cover image: remove file: %w", err)
	}
	return s.GetInstallationSettings(ctx)
}

// ErrNoCoverImage means the installation has no cover image stored: CoverImagePath is nil.
var ErrNoCoverImage = errors.New("store: installation has no cover image")

// ReadCoverImage returns the raw bytes and detected MIME type of the installation's own stored
// cover image, or ErrNoCoverImage if there is none.
func (s *Store) ReadCoverImage(ctx context.Context, root string) (data []byte, mime string, err error) {
	settings, err := s.GetInstallationSettings(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("store: read cover image: %w", err)
	}
	if settings.CoverImagePath == nil {
		return nil, "", fmt.Errorf("store: read cover image: %w", ErrNoCoverImage)
	}

	data, err = os.ReadFile(installationImageFilePath(root, *settings.CoverImagePath))
	if err != nil {
		return nil, "", fmt.Errorf("store: read cover image: %w", err)
	}
	return data, *settings.CoverImageMime, nil
}

// SetHeaderImage replaces the installation's own header image with ingested's bytes, the same
// stored-unencrypted, previous-file-removed-last discipline SetCoverImage applies to its own image,
// independently: the two images share no column and are never assumed to be uploaded together.
func (s *Store) SetHeaderImage(ctx context.Context, ingested *evidence.Result, root string) (InstallationSettings, error) {
	previous, err := s.GetInstallationSettings(ctx)
	if err != nil {
		return InstallationSettings{}, fmt.Errorf("store: set header image: %w", err)
	}

	id := s.ids.NewULID(time.Now().UTC())
	fullPath := installationImageFilePath(root, id)
	if err := os.MkdirAll(root, privateDirMode); err != nil {
		return InstallationSettings{}, fmt.Errorf("store: set header image: create image directory: %w", err)
	}
	if err := os.WriteFile(fullPath, ingested.Data, privateFileMode); err != nil {
		return InstallationSettings{}, fmt.Errorf("store: set header image: write image file: %w", err)
	}

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE installation_settings SET header_image_path = ?, header_image_mime = ?, updated_at = ? WHERE id = 'singleton'`,
		id, ingested.MIME, now,
	); err != nil {
		_ = os.Remove(fullPath)
		return InstallationSettings{}, fmt.Errorf("store: set header image: %w", err)
	}

	if previous.HeaderImagePath != nil {
		_ = os.Remove(installationImageFilePath(root, *previous.HeaderImagePath))
	}
	return s.GetInstallationSettings(ctx)
}

// DeleteHeaderImage removes the installation's own header image file and clears header_image_path
// and header_image_mime. Not an error when there is no header image; there is simply nothing to do.
func (s *Store) DeleteHeaderImage(ctx context.Context, root string) (InstallationSettings, error) {
	settings, err := s.GetInstallationSettings(ctx)
	if err != nil {
		return InstallationSettings{}, fmt.Errorf("store: delete header image: %w", err)
	}
	if settings.HeaderImagePath == nil {
		return settings, nil
	}

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE installation_settings SET header_image_path = NULL, header_image_mime = NULL, updated_at = ? WHERE id = 'singleton'`,
		now,
	); err != nil {
		return InstallationSettings{}, fmt.Errorf("store: delete header image: %w", err)
	}

	if err := os.Remove(installationImageFilePath(root, *settings.HeaderImagePath)); err != nil && !os.IsNotExist(err) {
		return InstallationSettings{}, fmt.Errorf("store: delete header image: remove file: %w", err)
	}
	return s.GetInstallationSettings(ctx)
}

// ErrNoHeaderImage means the installation has no header image stored: HeaderImagePath is nil.
var ErrNoHeaderImage = errors.New("store: installation has no header image")

// ReadHeaderImage returns the raw bytes and detected MIME type of the installation's own stored
// header image, or ErrNoHeaderImage if there is none.
func (s *Store) ReadHeaderImage(ctx context.Context, root string) (data []byte, mime string, err error) {
	settings, err := s.GetInstallationSettings(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("store: read header image: %w", err)
	}
	if settings.HeaderImagePath == nil {
		return nil, "", fmt.Errorf("store: read header image: %w", ErrNoHeaderImage)
	}

	data, err = os.ReadFile(installationImageFilePath(root, *settings.HeaderImagePath))
	if err != nil {
		return nil, "", fmt.Errorf("store: read header image: %w", err)
	}
	return data, *settings.HeaderImageMime, nil
}

// ErrInvalidHeaderImagePosition means SetHeaderImagePosition was asked to set a value other than
// "left" or "right" -- the same two values migrations/0013's own CHECK constraint allows, refused
// here first so a bad request never reaches the database as an opaque constraint-violation error.
var ErrInvalidHeaderImagePosition = errors.New("store: header image position must be left or right")

// SetHeaderImagePosition updates which side (left or right) the header image renders on. Valid
// independently of whether a header image is currently set: choosing a side ahead of uploading the
// image it will apply to is not an error, the same as scope_text on an engagement with no findings
// yet is not an error.
func (s *Store) SetHeaderImagePosition(ctx context.Context, position string) (InstallationSettings, error) {
	if position != "left" && position != "right" {
		return InstallationSettings{}, fmt.Errorf("store: set header image position: %w", ErrInvalidHeaderImagePosition)
	}
	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE installation_settings SET header_image_position = ?, updated_at = ? WHERE id = 'singleton'`,
		position, now,
	); err != nil {
		return InstallationSettings{}, fmt.Errorf("store: set header image position: %w", err)
	}
	return s.GetInstallationSettings(ctx)
}
