// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/mentesan/peart/internal/domain"
)

// EvidenceFile is what an integrity check needs about one evidence file: where it should be, and
// what its stored bytes should hash to. StoragePath is relative to whatever evidence root the
// caller resolves it against; this package never derives a filesystem path from a database value
// itself (docs/security.md's own invariant that no file path is derived from user data), it only
// reports what the database says.
type EvidenceFile struct {
	ID           string
	EngagementID string
	StoragePath  string
	SHA256       string
}

// ListEvidenceFiles returns every Evidence row in the installation, for a full integrity sweep
// rather than one engagement's worth: fsck runs against the whole database.
func (s *Store) ListEvidenceFiles(ctx context.Context) (files []EvidenceFile, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, engagement_id, storage_path, sha256 FROM evidence ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("store: list evidence files: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var f EvidenceFile
		if err := rows.Scan(&f.ID, &f.EngagementID, &f.StoragePath, &f.SHA256); err != nil {
			return nil, fmt.Errorf("store: list evidence files: %w", err)
		}
		files = append(files, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list evidence files: %w", err)
	}
	return files, nil
}

// StaleRendition is one evidence_rendition whose shapes_hash no longer matches the evidence's
// current evidence_annotation.shapes_hash: the annotation moved (a redaction added, a callout
// repositioned) after the rendition was flattened, so the rendition on disk no longer reflects
// what the working copy says the redacted version should look like.
type StaleRendition struct {
	EvidenceID   string
	EngagementID string
	RenditionID  string
}

// ListStaleRenditions returns every evidence_rendition whose shapes_hash disagrees with its
// evidence's current annotation. Evidence with no rendition yet, or no annotation yet, is not
// stale by this definition; there is nothing to compare.
func (s *Store) ListStaleRenditions(ctx context.Context) (stale []StaleRendition, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT er.evidence_id, e.engagement_id, er.id
		FROM evidence_rendition er
		JOIN evidence_annotation ea ON ea.evidence_id = er.evidence_id
		JOIN evidence e ON e.id = er.evidence_id
		WHERE er.shapes_hash != ea.shapes_hash
		ORDER BY er.evidence_id`)
	if err != nil {
		return nil, fmt.Errorf("store: list stale renditions: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var r StaleRendition
		if err := rows.Scan(&r.EvidenceID, &r.EngagementID, &r.RenditionID); err != nil {
			return nil, fmt.Errorf("store: list stale renditions: %w", err)
		}
		stale = append(stale, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list stale renditions: %w", err)
	}
	return stale, nil
}

// VerificationStatusDivergence is one Finding whose stored finding.verification_status disagrees
// with what domain.DeriveVerificationStatus computes fresh from its retest history right now. This
// is the divergence ADR 0013 accepts as the price of storing a derived column instead of computing
// it in every query, and the reason this whole command exists: recomputation happens transactionally
// with every retest mutation (internal/store/retest.go), so a divergence here means either a bug in
// that path, or a row written some other way.
type VerificationStatusDivergence struct {
	FindingID  string
	DisplayID  string
	Stored     domain.VerificationStatus
	Recomputed domain.VerificationStatus
}

// ListVerificationStatusDivergence recomputes verification_status for every Finding in the
// installation from its full retest history and returns the ones that disagree with what is
// actually stored. It never writes: fixing a divergence, if that is ever wanted, is a decision for
// whoever runs the check, not something this read makes for them.
func (s *Store) ListVerificationStatusDivergence(ctx context.Context) ([]VerificationStatusDivergence, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, display_id, verification_status FROM finding ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("store: list verification status divergence: %w", err)
	}

	type findingStatus struct {
		id, displayID string
		stored        domain.VerificationStatus
	}
	var findings []findingStatus
	for rows.Next() {
		var f findingStatus
		if err := rows.Scan(&f.id, &f.displayID, &f.stored); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("store: list verification status divergence: %w", err)
		}
		findings = append(findings, f)
	}
	closeErr := rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list verification status divergence: %w", err)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("store: list verification status divergence: %w", closeErr)
	}

	var divergences []VerificationStatusDivergence
	for _, f := range findings {
		recomputed, err := deriveVerificationStatusFromHistory(ctx, s.db, f.id)
		if err != nil {
			return nil, fmt.Errorf("store: list verification status divergence: %w", err)
		}
		if recomputed != f.stored {
			divergences = append(divergences, VerificationStatusDivergence{
				FindingID: f.id, DisplayID: f.displayID, Stored: f.stored, Recomputed: recomputed,
			})
		}
	}
	return divergences, nil
}
