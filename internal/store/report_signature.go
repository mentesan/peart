// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ErrReportNotReleased is ImportGeneratedReportSignature's own refusal for a report that has not
// been released yet (migrations/0024's own doc comment: a CHECK cannot express this, since it
// depends on generated_report's own released_at, a different table).
var ErrReportNotReleased = errors.New("store: report is not released")

// ErrSignatureAlreadyImported is ImportGeneratedReportSignature's own refusal for a report that
// already has one: a signed artefact is a document someone outside PEART attested to, and silently
// replacing it with a second upload -- the same document signed twice, or two different providers'
// own copies -- is never the right default. Re-signing the same milestone is a new milestone (a new
// generated_report row), not a second signature on the one already imported.
var ErrSignatureAlreadyImported = errors.New("store: report already has a signed artifact")

// GeneratedReportSignature is one externally-signed artefact attached to a released
// generated_report (task REPORT-SIGNED-IMPORT item 3): the bytes an admin got back from an external
// signing provider (ICP-Brasil, eIDAS, ...), stored opaque -- never parsed, recoded or executed,
// since recoding a signed PDF breaks the very signature this exists to carry -- alongside the
// operator-supplied metadata about who signed it and when. PEART records this metadata and the
// artefact's own hash; it does not verify the legal signature itself, which needs the external CA's
// own anchor, out of this package's scope entirely.
type GeneratedReportSignature struct {
	ID                string
	GeneratedReportID string
	StoragePath       string
	SizeBytes         int64
	// SHA256 is this artefact's own hash -- distinct from, and never expected to match,
	// generated_report.SHA256 (the PDF PEART generated): an external signature changes the bytes by
	// definition, so the two hashes naming the same milestone are still two different digests, each
	// labelled by which file it names, never compared to each other.
	SHA256     string
	EncScheme  string
	Provider   string
	SignedAt   string
	Reference  string
	ImportedBy *string
	ImportedAt string
}

// signatureFilePath mirrors reportFilePath: root joined with the storage path
// ImportGeneratedReportSignature assigns.
func signatureFilePath(root, storagePath string) string {
	return filepath.Join(root, filepath.FromSlash(storagePath))
}

// ImportGeneratedReportSignature writes plaintext (the externally-signed artefact, byte for byte,
// never re-encoded) to disk under root and records it against reportID, scoped to engagementID.
// Refuses unless the report is already released (ErrReportNotReleased) and unless it has no signed
// artefact yet (ErrSignatureAlreadyImported) -- both checked inside the one transaction that also
// writes the row, so a concurrent import of the same report cannot land two rows past the UNIQUE
// index either.
//
// The artefact is stored unencrypted, enc_scheme fixed to 'none', the same reasoning
// FinalizeGeneratedReport's own doc comment gives: it exists to be served by the portal, which holds
// no crypto.MasterIdentity at all (ADR 0007). That same sentence is why the file and its directory
// are created with servedFileMode and servedDirMode: the portal reads these bytes as a different
// user, and when a signature exists it is these bytes it serves, not the generated report's
// (internal/portal/download.go).
func (s *Store) ImportGeneratedReportSignature(
	ctx context.Context, engagementID, reportID string, plaintext []byte,
	provider, signedAt, reference string, importedBy *string, root string,
) (GeneratedReportSignature, error) {
	sum := sha256.Sum256(plaintext)
	digest := hex.EncodeToString(sum[:])
	storagePath := engagementID + "/" + reportID + "-signed"
	fullPath := signatureFilePath(root, storagePath)

	if err := os.MkdirAll(filepath.Dir(fullPath), servedDirMode); err != nil {
		return GeneratedReportSignature{}, fmt.Errorf(
			"store: import signature for report %s in engagement %s: create directory: %w", reportID, engagementID, err)
	}
	if err := os.WriteFile(fullPath, plaintext, servedFileMode); err != nil {
		return GeneratedReportSignature{}, fmt.Errorf(
			"store: import signature for report %s in engagement %s: write file: %w", reportID, engagementID, err)
	}

	var result GeneratedReportSignature
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		report, err := scanGeneratedReport(ctx, tx, engagementID, reportID)
		if err != nil {
			return err
		}
		if report.ReleasedAt == nil {
			return ErrReportNotReleased
		}

		var exists int
		if err := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM generated_report_signature WHERE generated_report_id = ?`, reportID,
		).Scan(&exists); err != nil {
			return fmt.Errorf("check existing signature: %w", err)
		}
		if exists > 0 {
			return ErrSignatureAlreadyImported
		}

		now := time.Now().UTC()
		id := s.ids.NewULID(now)
		importedAt := formatTime(now)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO generated_report_signature (
				id, generated_report_id, storage_path, size_bytes, sha256, enc_scheme,
				provider, signed_at, reference, imported_by, imported_at
			) VALUES (?, ?, ?, ?, ?, 'none', ?, ?, ?, ?, ?)`,
			id, reportID, storagePath, int64(len(plaintext)), digest,
			provider, signedAt, reference, importedBy, importedAt,
		); err != nil {
			return fmt.Errorf("insert generated_report_signature: %w", err)
		}

		// task REPORT-SIGNED-IMPORT item 3's own required event: who, when, which milestone, and the
		// signed artefact's own hash -- distinct from generated_report.SHA256's own audit trail
		// (FinalizeGeneratedReport's "generated_report.ready"), never the same field name as that one,
		// so nothing here invites comparing the two.
		if _, err := recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface: AuditSurfaceInternal, ActorUserID: importedBy, ActorKind: AuditActorInternal,
			Action: "generated_report.signature_imported", SubjectType: "generated_report", SubjectID: reportID,
			EngagementID: &engagementID,
			Detail:       map[string]any{"signature_sha256": digest, "provider": provider},
		}); err != nil {
			return err
		}

		result, err = scanGeneratedReportSignature(ctx, tx, reportID)
		return err
	})
	if err != nil {
		_ = os.Remove(fullPath)
		return GeneratedReportSignature{}, fmt.Errorf(
			"store: import signature for report %s in engagement %s: %w", reportID, engagementID, err)
	}
	return result, nil
}

// GetGeneratedReportSignature returns reportID's own signed artefact, or ErrNotFound when none has
// been imported -- the portal's own read path (internal/portal/read.go) uses that distinction
// directly to decide which bytes to serve.
func (s *Store) GetGeneratedReportSignature(
	ctx context.Context, engagementID, reportID string,
) (GeneratedReportSignature, error) {
	if err := requireReportInEngagement(ctx, s.db, engagementID, reportID); err != nil {
		return GeneratedReportSignature{}, fmt.Errorf(
			"store: get signature for report %s in engagement %s: %w", reportID, engagementID, err)
	}
	sig, err := scanGeneratedReportSignature(ctx, s.db, reportID)
	if err != nil {
		return GeneratedReportSignature{}, fmt.Errorf(
			"store: get signature for report %s in engagement %s: %w", reportID, engagementID, err)
	}
	return sig, nil
}

func scanGeneratedReportSignature(ctx context.Context, q querier, reportID string) (GeneratedReportSignature, error) {
	var sig GeneratedReportSignature
	err := q.QueryRowContext(ctx, `
		SELECT id, generated_report_id, storage_path, size_bytes, sha256, enc_scheme,
		       provider, signed_at, reference, imported_by, imported_at
		FROM generated_report_signature WHERE generated_report_id = ?`, reportID,
	).Scan(
		&sig.ID, &sig.GeneratedReportID, &sig.StoragePath, &sig.SizeBytes, &sig.SHA256, &sig.EncScheme,
		&sig.Provider, &sig.SignedAt, &sig.Reference, &sig.ImportedBy, &sig.ImportedAt,
	)
	if err != nil {
		return GeneratedReportSignature{}, wrapNotFound(err)
	}
	return sig, nil
}

// GetGeneratedReportSignatureContent reads reportID's own signed artefact bytes from disk under
// root, mirroring GetGeneratedReportContent's own shape for the unsigned artefact.
func (s *Store) GetGeneratedReportSignatureContent(
	ctx context.Context, engagementID, reportID, root string,
) ([]byte, error) {
	sig, err := s.GetGeneratedReportSignature(ctx, engagementID, reportID)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(signatureFilePath(root, sig.StoragePath))
	if err != nil {
		return nil, fmt.Errorf(
			"store: read signature content for report %s in engagement %s: %w", reportID, engagementID, err)
	}
	return data, nil
}
