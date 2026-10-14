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
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/evidence"
)

// Evidence is one uploaded file attached to a Finding (or, per the schema, a Retest -- no route
// this package backs creates one of those yet). SizeBytes and SHA256 cover the bytes as stored on
// disk, ciphertext once EncScheme is "age", matching cmd/peart/fsck's own integrity check, which
// verifies storage without ever needing the master key.
type Evidence struct {
	ID               string
	EngagementID     string
	FindingID        *string
	RetestID         *string
	Kind             evidence.Kind
	MIME             string
	OriginalFilename string
	StoragePath      string
	SizeBytes        int64
	SHA256           string
	EncScheme        string
	Caption          string
	Position         int
	CreatedBy        *string
	CreatedAt        string
	// HasAnnotation and RenditionStale are read alongside every Evidence row: api/openapi.yaml's
	// Evidence schema carries both, denormalised the same way engagement.go's ListEngagements
	// carries filter results and coverage.go's ListCoverage carries the catalogue join, rather than
	// requiring a second round trip per row.
	HasAnnotation  bool
	RenditionStale bool
	// Shapes is the current annotation, empty when evidence_annotation has no row for this evidence
	// at all -- the ordinary state before SetEvidenceAnnotation is ever called. Read alongside the
	// row for the same reason HasAnnotation is: without it, re-opening an already annotated evidence
	// item for editing has no way to show what is already there, and a caller saving from a blank
	// canvas would silently discard it.
	Shapes evidence.Shapes
}

// ErrAnnotationRequiresImage means SetEvidenceAnnotation was asked to annotate evidence whose Kind
// is not KindImage. A shape's coordinates are validated against a real, decoded image's width and
// height (evidence.Shapes.Validate); text and video evidence have no such frame to validate against.
var ErrAnnotationRequiresImage = errors.New("store: annotation requires image evidence")

// evidenceStorageRoot and evidenceMaster are not stored on Store itself, the same way
// BackupOptions/PurgeOptions take EvidenceRoot as an explicit parameter rather than configuration
// baked into the constructor: every function in this file that touches disk or the master identity
// takes them as arguments, so a caller (internal/httpapi) supplies exactly what one request needs
// and nothing here holds key material longer than a single call.

// ensureEngagementIdentity returns engagementID's data key, generating and wrapping a fresh one on
// its first use if engagement.data_key_enc is still NULL. This is deliberately lazy rather than
// something CreateEngagement does: no route in this codebase writes evidence for an engagement that
// was never going to have any, and provisioning a key only once one is actually needed keeps
// engagement creation itself free of a crypto dependency it does not otherwise have. Once written,
// the key is never regenerated -- ADR 0008's key hierarchy gives each engagement exactly one.
func ensureEngagementIdentity(ctx context.Context, tx *sql.Tx, master *crypto.MasterIdentity, engagementID string) (*crypto.EngagementIdentity, error) {
	var wrapped []byte
	err := tx.QueryRowContext(ctx, `SELECT data_key_enc FROM engagement WHERE id = ?`, engagementID).Scan(&wrapped)
	if err != nil {
		return nil, fmt.Errorf("read data key of engagement %s: %w", engagementID, wrapNotFound(err))
	}
	if wrapped != nil {
		identity, err := crypto.UnwrapEngagementIdentity(master, wrapped)
		if err != nil {
			return nil, fmt.Errorf("unwrap data key of engagement %s: %w", engagementID, err)
		}
		return identity, nil
	}

	identity, err := crypto.GenerateEngagementIdentity()
	if err != nil {
		return nil, fmt.Errorf("generate data key for engagement %s: %w", engagementID, err)
	}
	newWrapped, err := crypto.WrapEngagementIdentity(master, identity)
	if err != nil {
		return nil, fmt.Errorf("wrap data key for engagement %s: %w", engagementID, err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE engagement SET data_key_enc = ? WHERE id = ?`, newWrapped, engagementID,
	); err != nil {
		return nil, fmt.Errorf("persist data key of engagement %s: %w", engagementID, err)
	}
	return identity, nil
}

// getEngagementIdentity reads and unwraps engagementID's already-provisioned data key. Unlike
// ensureEngagementIdentity, it never generates one: reaching this function with a NULL
// data_key_enc means evidence rows exist for an engagement with no key ever provisioned for them,
// a data integrity problem worth a clear error, not a silent fresh key that could not decrypt
// anything written before it.
func getEngagementIdentity(ctx context.Context, q querier, master *crypto.MasterIdentity, engagementID string) (*crypto.EngagementIdentity, error) {
	var wrapped []byte
	err := q.QueryRowContext(ctx, `SELECT data_key_enc FROM engagement WHERE id = ?`, engagementID).Scan(&wrapped)
	if err != nil {
		return nil, fmt.Errorf("read data key of engagement %s: %w", engagementID, wrapNotFound(err))
	}
	if wrapped == nil {
		return nil, fmt.Errorf("store: engagement %s has no data key provisioned", engagementID)
	}
	identity, err := crypto.UnwrapEngagementIdentity(master, wrapped)
	if err != nil {
		return nil, fmt.Errorf("unwrap data key of engagement %s: %w", engagementID, err)
	}
	return identity, nil
}

// evidenceFilePath joins root and the storage path CreateEvidence assigns: engagementID/ULID, no
// extension -- docs/security.md section 5 step 7's "nome em disco aleatório, sem extensão derivada
// do usuário e sem qualquer parte do nome original."
func evidenceFilePath(root, storagePath string) string {
	return filepath.Join(root, filepath.FromSlash(storagePath))
}

// CreateEvidence persists ingested to disk and to the evidence table, scoped to engagementID and
// findingID. It runs docs/security.md section 5 steps 7 through 10 -- everything evidence.Ingest's
// own doc comment leaves to its caller: a random ULID storage name, the hash and size of what is
// actually written to disk (ciphertext, not ingested.Data), encryption to the engagement's own data
// key (provisioned on first use, see ensureEngagementIdentity), and the write itself, into root with
// 0700 directory permissions and no execute bit on the file.
//
// The database row is written only after the file is safely on disk, and the reverse -- a database
// row with no matching file -- can only happen if the process crashes between the two, a narrower
// window than writing the row first and orphaning a file if the disk write then failed.
func (s *Store) CreateEvidence(
	ctx context.Context, engagementID, findingID string, ingested *evidence.Result,
	originalFilename, caption string, createdBy *string, master *crypto.MasterIdentity, root string,
) (Evidence, error) {
	var result Evidence
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}

		identity, err := ensureEngagementIdentity(ctx, tx, master, engagementID)
		if err != nil {
			return err
		}

		now := time.Now().UTC()
		id := s.ids.NewULID(now)
		storagePath := engagementID + "/" + id

		fullPath := evidenceFilePath(root, storagePath)
		if err := os.MkdirAll(filepath.Dir(fullPath), privateDirMode); err != nil {
			return fmt.Errorf("create evidence directory: %w", err)
		}
		// G304 false positive: fullPath is built two lines above from engagementID+"/"+id, id a
		// freshly generated ULID -- never the upload's own original filename (kept only as the
		// OriginalFilename DB column, this section's own doc comment names why).
		f, err := os.OpenFile(fullPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, privateFileMode) //nolint:gosec
		if err != nil {
			return fmt.Errorf("create evidence file: %w", err)
		}
		defer func() { _ = f.Close() }()

		hasher := sha256.New()
		dst := io.MultiWriter(f, hasher)
		if err := crypto.EncryptFile(dst, identity.Recipient(), bytes.NewReader(ingested.Data)); err != nil {
			_ = os.Remove(fullPath)
			return fmt.Errorf("encrypt evidence file: %w", err)
		}
		if err := f.Sync(); err != nil {
			_ = os.Remove(fullPath)
			return fmt.Errorf("sync evidence file: %w", err)
		}
		info, err := f.Stat()
		if err != nil {
			_ = os.Remove(fullPath)
			return fmt.Errorf("stat evidence file: %w", err)
		}

		e := Evidence{
			ID: id, EngagementID: engagementID, FindingID: &findingID,
			Kind: ingested.Kind, MIME: ingested.MIME, OriginalFilename: originalFilename,
			StoragePath: storagePath, SizeBytes: info.Size(), SHA256: hex.EncodeToString(hasher.Sum(nil)),
			EncScheme: "age", Caption: caption, Position: 0, CreatedBy: createdBy, CreatedAt: formatTime(now),
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO evidence (
				id, engagement_id, finding_id, kind, mime, original_filename, storage_path,
				size_bytes, sha256, enc_scheme, caption, position, created_by, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			e.ID, e.EngagementID, findingID, string(e.Kind), e.MIME, e.OriginalFilename, e.StoragePath,
			e.SizeBytes, e.SHA256, e.EncScheme, e.Caption, e.Position, e.CreatedBy, e.CreatedAt,
		); err != nil {
			_ = os.Remove(fullPath)
			return fmt.Errorf("insert evidence: %w", err)
		}

		if err := markPendingChanges(ctx, tx, findingID); err != nil {
			_ = os.Remove(fullPath)
			return err
		}

		result = e
		return nil
	})
	if err != nil {
		return Evidence{}, fmt.Errorf("store: create evidence for finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return result, nil
}

const evidenceSelectColumns = `
	e.id, e.engagement_id, e.finding_id, e.retest_id, e.kind, e.mime, e.original_filename,
	e.storage_path, e.size_bytes, e.sha256, e.enc_scheme, e.caption, e.position, e.created_by, e.created_at,
	EXISTS(SELECT 1 FROM evidence_annotation ea WHERE ea.evidence_id = e.id),
	EXISTS(
		SELECT 1 FROM evidence_rendition er
		JOIN evidence_annotation ea ON ea.evidence_id = er.evidence_id
		WHERE er.evidence_id = e.id AND er.shapes_hash != ea.shapes_hash
	),
	ann.shapes`

// evidenceFromClause left-joins evidence_annotation once, aliased distinctly from the EXISTS
// subqueries' own "ea" alias above (each scoped to its own subquery, but kept visually distinct
// regardless): a row with no annotation at all -- the ordinary state before SetEvidenceAnnotation
// is ever called -- must still return the evidence row, with ann.shapes simply NULL, not disappear
// from an inner join.
const evidenceFromClause = `evidence e LEFT JOIN evidence_annotation ann ON ann.evidence_id = e.id`

// decodeShapes parses raw's JSON text into evidence.Shapes, or returns an empty Shapes if raw is
// NULL (no evidence_annotation row exists for this evidence at all).
func decodeShapes(raw sql.NullString) (evidence.Shapes, error) {
	if !raw.Valid || raw.String == "" {
		return evidence.Shapes{}, nil
	}
	var shapes evidence.Shapes
	if err := json.Unmarshal([]byte(raw.String), &shapes); err != nil {
		return nil, fmt.Errorf("decode annotation shapes: %w", err)
	}
	return shapes, nil
}

func scanEvidenceRow(row *sql.Row) (Evidence, error) {
	var e Evidence
	var kind string
	var rawShapes sql.NullString
	err := row.Scan(&e.ID, &e.EngagementID, &e.FindingID, &e.RetestID, &kind, &e.MIME, &e.OriginalFilename,
		&e.StoragePath, &e.SizeBytes, &e.SHA256, &e.EncScheme, &e.Caption, &e.Position, &e.CreatedBy, &e.CreatedAt,
		&e.HasAnnotation, &e.RenditionStale, &rawShapes,
	)
	if err != nil {
		return Evidence{}, wrapNotFound(err)
	}
	e.Kind = evidence.Kind(kind)
	if e.Shapes, err = decodeShapes(rawShapes); err != nil {
		return Evidence{}, err
	}
	return e, nil
}

// GetEvidence returns the Evidence identified by evidenceID, scoped to engagementID: an evidence
// row that exists but belongs to a different engagement is reported as ErrNotFound, identically to
// one that does not exist, the same belonging check GetFinding applies.
func (s *Store) GetEvidence(ctx context.Context, engagementID, evidenceID string) (Evidence, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+evidenceSelectColumns+`
		FROM `+evidenceFromClause+` WHERE e.id = ? AND e.engagement_id = ?`, evidenceID, engagementID)
	e, err := scanEvidenceRow(row)
	if err != nil {
		return Evidence{}, fmt.Errorf("store: get evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}
	return e, nil
}

// EvidenceScope returns the id of the Engagement evidenceID belongs to, or ErrNotFound. It plays
// the same role for /evidence/{evidenceId}'s flat path that finding.go's FindingEngagementID and
// retest.go's RetestScope play for their own flat paths: the one deliberate exception that reads by
// a bare identifier with no scope already supplied, existing only so a caller can validate the
// returned engagement id against the current session before trusting anything else this id names.
func (s *Store) EvidenceScope(ctx context.Context, evidenceID string) (engagementID string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT engagement_id FROM evidence WHERE id = ?`, evidenceID).Scan(&engagementID)
	if err != nil {
		return "", fmt.Errorf("store: evidence scope of %s: %w", evidenceID, wrapNotFound(err))
	}
	return engagementID, nil
}

// ListEvidence returns every Evidence row of findingID, scoped to engagementID, in display order.
func (s *Store) ListEvidence(ctx context.Context, engagementID, findingID string) (items []Evidence, err error) {
	if err := requireFindingInEngagement(ctx, s.db, engagementID, findingID); err != nil {
		return nil, fmt.Errorf("store: list evidence of finding %s in engagement %s: %w", findingID, engagementID, err)
	}

	rows, err := s.db.QueryContext(ctx, `SELECT `+evidenceSelectColumns+`
		FROM `+evidenceFromClause+` WHERE e.finding_id = ? ORDER BY e.position, e.id`, findingID)
	if err != nil {
		return nil, fmt.Errorf("store: list evidence of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var e Evidence
		var kind string
		var rawShapes sql.NullString
		if err := rows.Scan(&e.ID, &e.EngagementID, &e.FindingID, &e.RetestID, &kind, &e.MIME, &e.OriginalFilename,
			&e.StoragePath, &e.SizeBytes, &e.SHA256, &e.EncScheme, &e.Caption, &e.Position, &e.CreatedBy, &e.CreatedAt,
			&e.HasAnnotation, &e.RenditionStale, &rawShapes,
		); err != nil {
			return nil, fmt.Errorf("store: list evidence of finding %s in engagement %s: %w", findingID, engagementID, err)
		}
		e.Kind = evidence.Kind(kind)
		if e.Shapes, err = decodeShapes(rawShapes); err != nil {
			return nil, fmt.Errorf("store: list evidence of finding %s in engagement %s: %w", findingID, engagementID, err)
		}
		items = append(items, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list evidence of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return items, nil
}

// ErrEvidenceFileMissing means the evidence row exists and the file it names is not on disk, the
// state an incomplete restore leaves behind. It is its own sentinel rather than ErrNotFound
// because the two are different facts about the installation: one says nobody ever stored this,
// the other says something was lost. The HTTP layer currently answers both with the same 404, the
// way it already does for ErrNoClientLogo and its siblings; keeping them apart here is what lets
// that decision be revisited without touching this package.
var ErrEvidenceFileMissing = errors.New("store: evidence file is missing from disk")

// EvidenceContent is one evidence item resolved far enough to be certain it can be served: the row
// is loaded, the engagement identity is unwrapped, and the file is open. Nothing has been
// decrypted and nothing has been written.
//
// It exists so a caller writing to a network connection can commit response headers only after
// every failure that is still reportable has already happened. Decryption failures found partway
// through the stream remain unreportable, which is a property of streaming and not of this split.
//
// The caller owns the open file and must Close it on every path out, including the error path of
// WriteTo.
type EvidenceContent struct {
	// Evidence is the row, so a caller has MIME and OriginalFilename without a second query.
	Evidence Evidence

	identity *crypto.EngagementIdentity
	file     *os.File
	describe string
}

// OpenEvidenceContent resolves the evidence identified by evidenceID, scoped to engagementID, and
// opens its file without reading from it. A file that is not there comes back as
// ErrEvidenceFileMissing; any other failure to open it (a mode that forbids reading, a directory
// where the file should be) comes back as itself, because a misconfigured installation must not
// read to a caller as a missing file.
func (s *Store) OpenEvidenceContent(
	ctx context.Context, engagementID, evidenceID string, master *crypto.MasterIdentity, root string,
) (*EvidenceContent, error) {
	describe := fmt.Sprintf("store: read content of evidence %s in engagement %s", evidenceID, engagementID)

	e, err := s.GetEvidence(ctx, engagementID, evidenceID)
	if err != nil {
		return nil, err
	}

	identity, err := getEngagementIdentity(ctx, s.db, master, engagementID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", describe, err)
	}

	f, err := os.Open(evidenceFilePath(root, e.StoragePath))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s: open file: %w: %w", describe, ErrEvidenceFileMissing, err)
		}
		return nil, fmt.Errorf("%s: open file: %w", describe, err)
	}

	// Opening is not enough to know the file can be served: on Unix a directory opens perfectly
	// well and only fails on the first read, which for a caller already streaming is too late.
	// Measured, not assumed: before this check a directory standing where the file should be
	// produced 200 with an empty body, the exact failure this whole split exists to remove.
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%s: stat file: %w", describe, err)
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%s: open file: not a regular file (mode %s)", describe, info.Mode())
	}
	return &EvidenceContent{Evidence: e, identity: identity, file: f, describe: describe}, nil
}

// Stream decrypts the open file and writes the plaintext to dst. This is the half that cannot
// fail cleanly for a caller already on the wire, and the reason OpenEvidenceContent exists.
//
// Not named WriteTo: that name belongs to io.WriterTo, whose contract returns the byte count, and
// go vet is right to refuse a method that wears the name without the shape.
func (c *EvidenceContent) Stream(dst io.Writer) error {
	if err := crypto.DecryptFile(dst, c.identity, c.file); err != nil {
		return fmt.Errorf("%s: %w", c.describe, err)
	}
	return nil
}

// Close releases the open file. Safe to call after Stream, successful or not.
func (c *EvidenceContent) Close() error {
	return c.file.Close()
}

// WriteEvidenceContent decrypts the evidence identified by evidenceID, scoped to engagementID, and
// streams the plaintext to dst. It returns the Evidence row so the caller has MIME and
// OriginalFilename for the response headers without a second query.
//
// For a caller writing into a buffer, resolving and transmitting in one call is the right shape:
// nothing is committed anywhere until the whole thing succeeded. A caller writing to a network
// connection wants OpenEvidenceContent instead, so that a file it cannot open is still a clean
// error rather than a truncated success.
func (s *Store) WriteEvidenceContent(ctx context.Context, engagementID, evidenceID string, dst io.Writer, master *crypto.MasterIdentity, root string) (Evidence, error) {
	c, err := s.OpenEvidenceContent(ctx, engagementID, evidenceID, master, root)
	if err != nil {
		return Evidence{}, err
	}
	defer func() { _ = c.Close() }()

	if err := c.Stream(dst); err != nil {
		return Evidence{}, err
	}
	return c.Evidence, nil
}

// markEvidenceOwnerPending marks the finding an evidence item belongs to as carrying changes the
// client has not received (task THE-EVIDENCE-COUNTS-AS-A-CHANGE). Attaching, removing, recaptioning,
// reordering and reannotating all change what the portal serves, because renditions are regenerated
// on every successful publish, so a published finding whose evidence moved is a finding whose
// deliverable has diverged from the client's copy.
//
// Nothing happens for evidence that belongs to a retest rather than a finding: there is no finding
// whose publication state could be stale, and markPendingChanges needs one.
//
// Nothing happens for a draft either, and that is markPendingChanges' own doing rather than a rule
// repeated here: it conditions the column on published_revision_id, so a finding never published
// cannot become pending.
//
// GenerateRenditions deliberately does not call this. It runs immediately after Publish, which has
// just cleared the column, and marking there would leave every finding pending the instant it was
// published, with the portal's own badge never going away again.
func markEvidenceOwnerPending(ctx context.Context, tx *sql.Tx, e Evidence) error {
	if e.FindingID == nil {
		return nil
	}
	return markPendingChanges(ctx, tx, *e.FindingID)
}

// DeleteEvidence removes the Evidence row identified by evidenceID, scoped to engagementID, and its
// file on disk. The row is deleted first, inside the transaction: if the file removal that follows
// fails, the transaction still commits -- an orphaned file on disk costs nothing but a few bytes,
// while a database row pointing at a file that silently refused to delete would be the more
// confusing state to leave a caller in.
func (s *Store) DeleteEvidence(ctx context.Context, engagementID, evidenceID, root string) error {
	e, err := s.GetEvidence(ctx, engagementID, evidenceID)
	if err != nil {
		return fmt.Errorf("store: delete evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}

	if err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			`DELETE FROM evidence WHERE id = ? AND engagement_id = ?`, evidenceID, engagementID)
		if err != nil {
			return err
		}
		if err := requireRowsAffected(result); err != nil {
			return err
		}
		return markEvidenceOwnerPending(ctx, tx, e)
	}); err != nil {
		return fmt.Errorf("store: delete evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}

	if err := os.Remove(evidenceFilePath(root, e.StoragePath)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("store: delete evidence %s in engagement %s: remove file: %w", evidenceID, engagementID, err)
	}
	return nil
}

// UpdateEvidence overwrites the caption and position of the Evidence identified by evidenceID,
// scoped to engagementID -- api/openapi.yaml's own PATCH /evidence/{evidenceId}: "the file itself
// is immutable... only the metadata around it is editable." caption and position are always the
// full values to persist, not a sparse patch: internal/httpapi's own handler reads the current row,
// applies whatever the request body actually carried on top of it, and calls this with the result,
// the same "read current, merge, call a full-column UPDATE" shape UpdateEngagement (engagement.go)
// already uses -- so this method never needs to tell "field absent from the request" apart from
// "field explicitly cleared," and a caption edit never reuses CreateEvidence's own insert path.
func (s *Store) UpdateEvidence(
	ctx context.Context, engagementID, evidenceID, caption string, position int,
) (Evidence, error) {
	current, err := s.GetEvidence(ctx, engagementID, evidenceID)
	if err != nil {
		return Evidence{}, fmt.Errorf("store: update evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}
	if err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			UPDATE evidence SET caption = ?, position = ? WHERE id = ? AND engagement_id = ?`,
			caption, position, evidenceID, engagementID,
		)
		if err != nil {
			return err
		}
		if err := requireRowsAffected(result); err != nil {
			return err
		}
		return markEvidenceOwnerPending(ctx, tx, current)
	}); err != nil {
		return Evidence{}, fmt.Errorf("store: update evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}
	return s.GetEvidence(ctx, engagementID, evidenceID)
}

// SetEvidenceAnnotation validates shapes against the real, decoded dimensions of the evidence
// identified by evidenceID, scoped to engagementID, and upserts evidence_annotation. It refuses
// with ErrAnnotationRequiresImage for anything but KindImage: shape coordinates are only meaningful
// against a decoded frame, which text and video evidence do not have.
func (s *Store) SetEvidenceAnnotation(
	ctx context.Context, engagementID, evidenceID string, shapes evidence.Shapes, updatedBy *string,
	master *crypto.MasterIdentity, root string,
) (Evidence, error) {
	e, err := s.GetEvidence(ctx, engagementID, evidenceID)
	if err != nil {
		return Evidence{}, fmt.Errorf("store: set annotation of evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}
	if e.Kind != evidence.KindImage {
		return Evidence{}, fmt.Errorf("store: set annotation of evidence %s in engagement %s: %w", evidenceID, engagementID, ErrAnnotationRequiresImage)
	}

	var buf bytes.Buffer
	if _, err := s.WriteEvidenceContent(ctx, engagementID, evidenceID, &buf, master, root); err != nil {
		return Evidence{}, fmt.Errorf("store: set annotation of evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}
	width, height, err := decodedImageDimensions(buf.Bytes(), e.MIME)
	if err != nil {
		return Evidence{}, fmt.Errorf("store: set annotation of evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}
	if err := shapes.Validate(width, height); err != nil {
		return Evidence{}, fmt.Errorf("store: set annotation of evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}

	canonical, err := shapes.Canonical()
	if err != nil {
		return Evidence{}, fmt.Errorf("store: set annotation of evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}
	hash, err := shapes.Hash()
	if err != nil {
		return Evidence{}, fmt.Errorf("store: set annotation of evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}

	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := formatTime(time.Now().UTC())
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO evidence_annotation (evidence_id, shapes, shapes_hash, updated_by, updated_at)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (evidence_id) DO UPDATE SET
				shapes = excluded.shapes, shapes_hash = excluded.shapes_hash,
				updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			evidenceID, string(canonical), hash, updatedBy, now,
		); err != nil {
			return fmt.Errorf("upsert evidence_annotation: %w", err)
		}
		return markEvidenceOwnerPending(ctx, tx, e)
	})
	if err != nil {
		return Evidence{}, fmt.Errorf("store: set annotation of evidence %s in engagement %s: %w", evidenceID, engagementID, err)
	}

	return s.GetEvidence(ctx, engagementID, evidenceID)
}

// decodedImageDimensions reads mime's header only -- not the full image -- to get the width and
// height evidence.Shapes.Validate needs. Ingested evidence is only ever image/png or image/jpeg:
// ingestImage (internal/evidence/ingest.go) reencodes every accepted image to one of those two, a
// WebP upload included, so no other image MIME can ever reach this function.
func decodedImageDimensions(data []byte, mime string) (width, height int, err error) {
	var cfg image.Config
	switch mime {
	case "image/png":
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return 0, 0, fmt.Errorf("read png header: %w", err)
		}
	case "image/jpeg":
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return 0, 0, fmt.Errorf("read jpeg header: %w", err)
		}
	default:
		return 0, 0, fmt.Errorf("cannot read dimensions of mime %q", mime)
	}
	return cfg.Width, cfg.Height, nil
}
