// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/evidence"
)

// EvidenceRendition is the client-facing derivative of one image evidence item: shapes flattened
// destructively, metadata stripped by the same reencode evidence.Render performs. GenerateRenditions
// is the only writer; GetEvidenceRendition and the portal's own reads (internal/portal/download.go)
// are the only readers.
type EvidenceRendition struct {
	ID          string
	EvidenceID  string
	RevisionID  *string
	StoragePath string
	SizeBytes   int64
	SHA256      string
	EncScheme   string
	ShapesHash  string
	CreatedAt   string
}

// renditionFilePath mirrors evidenceFilePath: root joined with the storage path GenerateRenditions
// assigns, engagementID/ULID with no extension.
func renditionFilePath(root, storagePath string) string {
	return filepath.Join(root, filepath.FromSlash(storagePath))
}

// GetEvidenceRendition returns evidenceID's rendition, scoped to engagementID the same way
// GetEvidence is. ErrNotFound covers both "no such evidence" and "evidence exists but has no
// rendition yet" -- its kind is not image, or GenerateRenditions has never run for it.
func (s *Store) GetEvidenceRendition(ctx context.Context, engagementID, evidenceID string) (EvidenceRendition, error) {
	var r EvidenceRendition
	err := s.db.QueryRowContext(ctx, `
		SELECT er.id, er.evidence_id, er.revision_id, er.storage_path, er.size_bytes, er.sha256,
		       er.enc_scheme, er.shapes_hash, er.created_at
		FROM evidence_rendition er
		JOIN evidence e ON e.id = er.evidence_id
		WHERE e.engagement_id = ? AND er.evidence_id = ?`,
		engagementID, evidenceID,
	).Scan(&r.ID, &r.EvidenceID, &r.RevisionID, &r.StoragePath, &r.SizeBytes, &r.SHA256,
		&r.EncScheme, &r.ShapesHash, &r.CreatedAt)
	if err != nil {
		return EvidenceRendition{}, fmt.Errorf(
			"store: get rendition of evidence %s in engagement %s: %w", evidenceID, engagementID, wrapNotFound(err))
	}
	return r, nil
}

// ErrRenditionFileMissing means the rendition row exists and the file it names is not on disk. Its
// own sentinel rather than ErrEvidenceFileMissing, because the two are different facts about the
// installation: a rendition is derived and a republish makes it again, while an original that is
// gone is gone. The HTTP layer answers both with the same term, which is the contract; keeping them
// apart here is what lets that be revisited without coming back to this package, the same way
// ErrNoClientLogo and its siblings already work.
var ErrRenditionFileMissing = errors.New("store: rendition file is missing from disk")

// GetEvidenceRenditionContent returns evidenceID's own rendition bytes together with its metadata,
// scoped to engagementID. Refused with ErrNotFound under the same two conditions GetEvidenceRendition
// already documents -- no such evidence, or evidence that has never been rendered -- so a caller
// cannot distinguish "not published yet" from "not an image" from the response alone, matching
// api/openapi.yaml's own 404 for this route. No crypto.MasterIdentity, for the same reason
// GenerateRenditions writes enc_scheme "none": the portal must be able to read this file directly.
func (s *Store) GetEvidenceRenditionContent(
	ctx context.Context, engagementID, evidenceID, root string,
) (EvidenceRendition, []byte, error) {
	r, err := s.GetEvidenceRendition(ctx, engagementID, evidenceID)
	if err != nil {
		return EvidenceRendition{}, nil, fmt.Errorf(
			"store: get rendition content of evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}

	data, err := os.ReadFile(renditionFilePath(root, r.StoragePath))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return EvidenceRendition{}, nil, fmt.Errorf(
				"store: get rendition content of evidence %s in engagement %s: read file: %w: %w",
				evidenceID, engagementID, ErrRenditionFileMissing, err)
		}
		return EvidenceRendition{}, nil, fmt.Errorf(
			"store: get rendition content of evidence %s in engagement %s: read file: %w", evidenceID, engagementID, err)
	}
	return r, data, nil
}

// GenerateRenditions (re)creates the client-facing rendition of every image evidence item attached
// to findingID, from the evidence and annotation current right now. This is the store-side half
// evidence.Render's own doc comment names as belonging here: "finding evidence at publication ...
// the resulting evidence_rendition row belongs to whichever internal/store service calls this
// function," docs/data-model.md section 6 invariant 9. The caller (internal/httpapi's publish
// handler) calls this once, right after a successful Store.Publish, passing the revision Publish
// just created.
//
// It is deliberately not run inside Publish's own transaction: Publish's contract predates this
// method and already has real callers and tests depending on its exact signature, and a rendition
// failure is not a reason to have refused the publish that already committed -- the client-facing
// text is correct and frozen either way, and a missing or stale rendition is something a retry can
// still fix later. GenerateRenditions returns its own error for the caller to log; it does not, and
// structurally cannot, undo the publish.
//
// A rendition is unique per evidence item (idx_rendition_evidence), not per revision: republishing
// an already-published finding overwrites the previous rendition file in place rather than minting a
// new one, so no superseded copy of a redacted image is ever left reachable on disk.
//
// enc_scheme is always written as "none", never inherited from the original evidence's "age": ADR
// 0007 gives the portal process no master key at all, so a rendition it must be able to serve
// directly has to be plaintext on disk from the moment it is written, not merely "not yet
// encrypted." docs/security.md section 6.3's redaction guarantee is what makes this safe: a
// rendition is the already-flattened derivative, never the original.
//
// Video, text and document evidence have no rendition: evidence.Render only knows how to flatten an
// image. Retest evidence is out of scope entirely -- no route in this codebase creates evidence
// scoped to a retest yet (Evidence's own doc comment already says as much), so there is nothing
// there to render; docs/data-model.md section 6 invariant 9's "retest evidence when the retest is
// recorded" half stays undone until that upload path exists.
func (s *Store) GenerateRenditions(
	ctx context.Context, engagementID, findingID, revisionID string,
	master *crypto.MasterIdentity, evidenceRoot, renditionRoot string,
) error {
	items, err := s.ListEvidence(ctx, engagementID, findingID)
	if err != nil {
		return fmt.Errorf("store: generate renditions for finding %s in engagement %s: %w", findingID, engagementID, err)
	}

	for _, item := range items {
		if item.Kind != evidence.KindImage {
			continue
		}
		if err := s.generateRendition(ctx, engagementID, item, revisionID, master, evidenceRoot, renditionRoot); err != nil {
			return fmt.Errorf(
				"store: generate rendition of evidence %s for finding %s in engagement %s: %w",
				item.ID, findingID, engagementID, err)
		}
	}
	return nil
}

// generateRendition renders one evidence item and writes the result, reusing its previous
// rendition's id and storage path when one already exists so a republish overwrites in place.
func (s *Store) generateRendition(
	ctx context.Context, engagementID string, item Evidence, revisionID string,
	master *crypto.MasterIdentity, evidenceRoot, renditionRoot string,
) error {
	var original bytes.Buffer
	if _, err := s.WriteEvidenceContent(ctx, engagementID, item.ID, &original, master, evidenceRoot); err != nil {
		return fmt.Errorf("read original: %w", err)
	}

	shapes, err := s.getEvidenceAnnotationShapes(ctx, item.ID)
	if err != nil {
		return fmt.Errorf("read annotation: %w", err)
	}
	shapesHash, err := shapes.Hash()
	if err != nil {
		return fmt.Errorf("hash annotation: %w", err)
	}

	rendered, err := evidence.Render(original.Bytes(), item.MIME, shapes)
	if err != nil {
		return fmt.Errorf("render: %w", err)
	}

	var id, storagePath string
	existing, err := s.GetEvidenceRendition(ctx, engagementID, item.ID)
	switch {
	case err == nil:
		id, storagePath = existing.ID, existing.StoragePath
	case errors.Is(err, ErrNotFound):
		now := time.Now().UTC()
		id = s.ids.NewULID(now)
		storagePath = engagementID + "/" + id
	default:
		return fmt.Errorf("check existing rendition: %w", err)
	}

	fullPath := renditionFilePath(renditionRoot, storagePath)
	if err := os.MkdirAll(filepath.Dir(fullPath), servedDirMode); err != nil {
		return fmt.Errorf("create rendition directory: %w", err)
	}
	// G304 false positive: fullPath is built from engagementID+"/"+id, id a server-generated ULID
	// -- same pattern internal/store/evidence.go's own CreateEvidence documents.
	f, err := os.OpenFile(fullPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, servedFileMode) //nolint:gosec
	if err != nil {
		return fmt.Errorf("create rendition file: %w", err)
	}
	defer func() { _ = f.Close() }()

	hasher := sha256.New()
	if _, err := f.Write(rendered.Data); err != nil {
		return fmt.Errorf("write rendition file: %w", err)
	}
	hasher.Write(rendered.Data)
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync rendition file: %w", err)
	}

	now := formatTime(time.Now().UTC())
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO evidence_rendition (
			id, evidence_id, revision_id, storage_path, size_bytes, sha256, enc_scheme, shapes_hash, created_at
		) VALUES (?, ?, ?, ?, ?, ?, 'none', ?, ?)
		ON CONFLICT (evidence_id) DO UPDATE SET
			revision_id = excluded.revision_id, storage_path = excluded.storage_path,
			size_bytes = excluded.size_bytes, sha256 = excluded.sha256,
			enc_scheme = excluded.enc_scheme, shapes_hash = excluded.shapes_hash,
			created_at = excluded.created_at`,
		id, item.ID, revisionID, storagePath, int64(len(rendered.Data)), hex.EncodeToString(hasher.Sum(nil)), shapesHash, now,
	)
	if err != nil {
		return fmt.Errorf("upsert evidence_rendition: %w", err)
	}
	return nil
}

// getEvidenceAnnotationShapes returns evidenceID's current annotation, or an empty Shapes if none
// was ever set: a pristine, unmarked image is still a valid rendition, since reencoding alone
// already satisfies the metadata-removal guarantee evidence.Render's own doc comment describes.
func (s *Store) getEvidenceAnnotationShapes(ctx context.Context, evidenceID string) (evidence.Shapes, error) {
	var raw string
	err := s.db.QueryRowContext(ctx,
		`SELECT shapes FROM evidence_annotation WHERE evidence_id = ?`, evidenceID,
	).Scan(&raw)
	if err != nil {
		if err == sql.ErrNoRows {
			return evidence.Shapes{}, nil
		}
		return nil, fmt.Errorf("read annotation of evidence %s: %w", evidenceID, err)
	}
	var shapes evidence.Shapes
	if err := json.Unmarshal([]byte(raw), &shapes); err != nil {
		return nil, fmt.Errorf("decode annotation of evidence %s: %w", evidenceID, err)
	}
	return shapes, nil
}
