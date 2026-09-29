// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// PurgeOptions names the on-disk roots PurgeEngagement sweeps evidence originals, renditions and
// generated reports from, the same convention BackupOptions uses: a root left empty skips that
// sweep, useful for an engagement with nothing on disk in that category yet.
type PurgeOptions struct {
	EvidenceRoot  string
	RenditionRoot string
	ReportRoot    string
}

// ErrPurgeConfirmationMismatch means confirmCode did not match the engagement's own code exactly.
// Nothing is purged when this is returned: not the database, not a single file. This is
// docs/security.md section 10's "exige confirmação explícita" enforced at the data layer, so no
// caller can skip it by calling PurgeEngagement directly instead of going through whatever UI
// collects the typed confirmation.
var ErrPurgeConfirmationMismatch = errors.New("store: purge confirmation code does not match the engagement code")

// PurgeResult reports what a successful PurgeEngagement removed.
type PurgeResult struct {
	AuditEventID  string
	FindingCount  int
	EvidenceCount int
	FilesRemoved  int
	// FileErrors collects a per-file error deleting from disk. By the time these can happen, the
	// database purge and its audit record are already committed; see PurgeEngagement.
	FileErrors []error
}

// PurgeEngagement is docs/security.md section 10's expurgo. It removes engagementID's entire
// content tree from the database in one transaction, then deletes its evidence, rendition and
// generated report files from disk, and it is the reason audit_event.engagement_id,
// engagement_code and client_id are plain columns and not foreign keys (audit.go): the audit event
// this writes for the purge itself is, per docs/data-model.md section 8, "a única coisa que
// sobrevive."
//
// confirmCode must equal the engagement's own Code exactly, or PurgeEngagement returns
// ErrPurgeConfirmationMismatch without touching anything. actorUserID is recorded on the audit
// event; whether that user is actually allowed to purge this engagement is an authorization
// decision for the HTTP layer to make before ever calling this, the same division of
// responsibility ForceReleaseLock already uses.
//
// The database side is a single DELETE FROM engagement, relying on the cascade
// docs/data-model.md section 7 documents for deleting an engagement, and on the same "the
// referencing row is leaving in the same operation" resolution that section already verifies for
// finding.published_revision_id <-> finding_revision. Here the pair is
// generated_report_revision.revision_id (RESTRICT) against finding_revision cascading away through
// finding, from the very same top level delete: see
// TestPurgeEngagementDeletesThroughGeneratedReportRevisionRestrict, which exists specifically to
// confirm that empirically rather than assume it from the shape of the first case.
//
// engagement.data_key_enc is not cleared as a separate step. It lives on the row this statement
// removes, so it is gone the instant the transaction commits along with everything else the row
// and its cascade carried; there is no surviving row left for a separate "destroy the key" write to
// record against, matching docs/data-model.md's own account that the audit event, not a tombstoned
// engagement row, is what is left.
//
// File deletion runs only after the database transaction commits, so the irreversible half of the
// purge -- no query can return this engagement's data anymore -- is durable even if a file turns
// out to already be gone or on a path this process cannot remove. Every such error is collected in
// PurgeResult.FileErrors instead of returned as a top level error: by that point the operation this
// function promises has already succeeded.
func (s *Store) PurgeEngagement(ctx context.Context, engagementID, confirmCode, actorUserID string, opts PurgeOptions) (PurgeResult, error) {
	var (
		result PurgeResult
		files  []string
	)

	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var code, clientID string
		row := tx.QueryRowContext(ctx, `SELECT code, client_id FROM engagement WHERE id = ?`, engagementID)
		if err := row.Scan(&code, &clientID); err != nil {
			return wrapNotFound(err)
		}
		if confirmCode != code {
			return ErrPurgeConfirmationMismatch
		}

		var err error
		files, err = collectPurgeFiles(ctx, tx, engagementID, opts)
		if err != nil {
			return fmt.Errorf("collect files to remove: %w", err)
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM finding WHERE engagement_id = ?`, engagementID).Scan(&result.FindingCount); err != nil {
			return fmt.Errorf("count findings: %w", err)
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM evidence WHERE engagement_id = ?`, engagementID).Scan(&result.EvidenceCount); err != nil {
			return fmt.Errorf("count evidence: %w", err)
		}

		res, err := tx.ExecContext(ctx, `DELETE FROM engagement WHERE id = ?`, engagementID)
		if err != nil {
			return fmt.Errorf("delete engagement: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		event, err := recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface:        AuditSurfaceInternal,
			ActorUserID:    &actorUserID,
			ActorKind:      AuditActorInternal,
			Action:         "engagement.purged",
			SubjectType:    "engagement",
			SubjectID:      engagementID,
			EngagementID:   &engagementID,
			EngagementCode: &code,
			ClientID:       &clientID,
			Detail: map[string]any{
				"finding_count":  result.FindingCount,
				"evidence_count": result.EvidenceCount,
				"file_count":     len(files),
			},
		})
		if err != nil {
			return fmt.Errorf("record purge audit event: %w", err)
		}
		result.AuditEventID = event.ID
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrPurgeConfirmationMismatch) || errors.Is(err, ErrNotFound) {
			return PurgeResult{}, err
		}
		return PurgeResult{}, fmt.Errorf("store: purge engagement %s: %w", engagementID, err)
	}

	for _, path := range files {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			result.FileErrors = append(result.FileErrors, fmt.Errorf("remove %s: %w", path, err))
			continue
		}
		result.FilesRemoved++
	}
	return result, nil
}

// collectPurgeFiles reads every on-disk path PurgeEngagement is responsible for removing, resolved
// against opts' roots, before any row is deleted: once the transaction that deletes them commits,
// nothing can query these paths back out of the database again.
func collectPurgeFiles(ctx context.Context, tx *sql.Tx, engagementID string, opts PurgeOptions) ([]string, error) {
	var files []string

	if opts.EvidenceRoot != "" {
		rel, err := queryStoragePaths(ctx, tx, `SELECT storage_path FROM evidence WHERE engagement_id = ?`, engagementID)
		if err != nil {
			return nil, fmt.Errorf("evidence: %w", err)
		}
		files = append(files, joinAll(opts.EvidenceRoot, rel)...)
	}
	if opts.RenditionRoot != "" {
		rel, err := queryStoragePaths(ctx, tx, `
			SELECT er.storage_path FROM evidence_rendition er
			JOIN evidence e ON e.id = er.evidence_id
			WHERE e.engagement_id = ?`, engagementID)
		if err != nil {
			return nil, fmt.Errorf("rendition: %w", err)
		}
		files = append(files, joinAll(opts.RenditionRoot, rel)...)
	}
	if opts.ReportRoot != "" {
		rel, err := queryStoragePaths(ctx, tx, `SELECT storage_path FROM generated_report WHERE engagement_id = ?`, engagementID)
		if err != nil {
			return nil, fmt.Errorf("generated report: %w", err)
		}
		files = append(files, joinAll(opts.ReportRoot, rel)...)
	}
	return files, nil
}

func joinAll(root string, rel []string) []string {
	joined := make([]string, len(rel))
	for i, r := range rel {
		joined[i] = filepath.Join(root, r)
	}
	return joined
}

func queryStoragePaths(ctx context.Context, tx *sql.Tx, query, engagementID string) (paths []string, err error) {
	rows, err := tx.QueryContext(ctx, query, engagementID)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}
