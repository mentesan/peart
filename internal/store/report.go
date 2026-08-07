package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
)

// GeneratedReport is one row of generated_report, task 7.4's asynchronous generation state machine:
// born pending with no artefact, moving to exactly one of ready (storage_path, size_bytes and
// sha256 all set) or failed (error non-empty), never back. See migrations/0004_report_generation_
// state.sql's own CHECK constraints, which enforce this shape at the database layer independently of
// every function in this file.
type GeneratedReport struct {
	ID           string
	EngagementID string
	ProfileID    *string
	ProfileName  string
	Format       domain.ReportFormat
	Locale       string
	Status       domain.ReportStatus
	Error        string
	StoragePath  *string
	SizeBytes    *int64
	SHA256       *string
	EncScheme    string
	GeneratedBy  *string
	GeneratedAt  string
	ReleasedAt   *string
	ReleasedBy   *string
}

// CreateGeneratedReport inserts a new pending row, scoped to engagementID: the moment a generation
// job is accepted, docs/ux-flows.md section 8's "a geração é assíncrona e a tela acompanha o
// progresso" needs something to poll from the instant the route answers 202, before any rendering
// has actually happened. profileID is nullable because a caller may generate against a profile that
// is later deleted -- profileName is copied in alongside it for exactly that reason, denormalised so
// the row still says what produced it.
func (s *Store) CreateGeneratedReport(
	ctx context.Context, engagementID string, profileID *string, profileName string,
	format domain.ReportFormat, locale string, generatedBy *string,
) (GeneratedReport, error) {
	var result GeneratedReport
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireEngagementExists(ctx, tx, engagementID); err != nil {
			return err
		}

		now := time.Now().UTC()
		r := GeneratedReport{
			ID: s.ids.NewULID(now), EngagementID: engagementID, ProfileID: profileID, ProfileName: profileName,
			Format: format, Locale: locale, Status: domain.ReportStatusPending, EncScheme: "age",
			GeneratedBy: generatedBy, GeneratedAt: formatTime(now),
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO generated_report (
				id, engagement_id, profile_id, profile_name, format, locale,
				status, error, enc_scheme, generated_by, generated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?)`,
			r.ID, r.EngagementID, r.ProfileID, r.ProfileName, string(r.Format), r.Locale,
			string(r.Status), r.EncScheme, r.GeneratedBy, r.GeneratedAt,
		); err != nil {
			return fmt.Errorf("insert generated_report: %w", err)
		}
		result = r
		return nil
	})
	if err != nil {
		return GeneratedReport{}, fmt.Errorf("store: create generated report for engagement %s: %w", engagementID, err)
	}
	return result, nil
}

// ReportScope resolves reportID to its owning engagement, the same shape EvidenceScope and
// RetestScope give every other flat, engagement-independent path (here, GET /reports/{reportId}) so
// a handler can confirm actor may see that engagement before returning anything.
func (s *Store) ReportScope(ctx context.Context, reportID string) (engagementID string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT engagement_id FROM generated_report WHERE id = ?`, reportID).Scan(&engagementID)
	if err != nil {
		return "", fmt.Errorf("store: report scope of %s: %w", reportID, wrapNotFound(err))
	}
	return engagementID, nil
}

// GetGeneratedReport returns reportID's current state, scoped to engagementID. This is the read
// docs/ux-flows.md section 8's polling loop repeats until status leaves pending.
func (s *Store) GetGeneratedReport(ctx context.Context, engagementID, reportID string) (GeneratedReport, error) {
	r, err := scanGeneratedReport(ctx, s.db, engagementID, reportID)
	if err != nil {
		return GeneratedReport{}, fmt.Errorf(
			"store: get generated report %s in engagement %s: %w", reportID, engagementID, err)
	}
	return r, nil
}

func scanGeneratedReport(ctx context.Context, q querier, engagementID, reportID string) (GeneratedReport, error) {
	var r GeneratedReport
	var format, status string
	err := q.QueryRowContext(ctx, `
		SELECT id, engagement_id, profile_id, profile_name, format, locale, status, error,
		       storage_path, size_bytes, sha256, enc_scheme, generated_by, generated_at, released_at, released_by
		FROM generated_report WHERE id = ? AND engagement_id = ?`, reportID, engagementID,
	).Scan(
		&r.ID, &r.EngagementID, &r.ProfileID, &r.ProfileName, &format, &r.Locale, &status, &r.Error,
		&r.StoragePath, &r.SizeBytes, &r.SHA256, &r.EncScheme, &r.GeneratedBy, &r.GeneratedAt, &r.ReleasedAt, &r.ReleasedBy,
	)
	if err != nil {
		return GeneratedReport{}, wrapNotFound(err)
	}
	r.Format, r.Status = domain.ReportFormat(format), domain.ReportStatus(status)
	return r, nil
}

// requireEngagementExists is CreateGeneratedReport's own belonging check: an engagement id that
// does not exist must fail here, not surface later as a foreign key error with no context.
func requireEngagementExists(ctx context.Context, q querier, engagementID string) error {
	var exists int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM engagement WHERE id = ?`, engagementID).Scan(&exists)
	if err != nil {
		return wrapNotFound(err)
	}
	return nil
}

// requireReportInEngagement confirms reportID belongs to engagementID before FinalizeGeneratedReport
// or MarkReportFailed writes to it, the same shape requireFindingInEngagement gives every other
// engagement-scoped mutation in this package.
func requireReportInEngagement(ctx context.Context, q querier, engagementID, reportID string) error {
	var exists int
	err := q.QueryRowContext(ctx,
		`SELECT 1 FROM generated_report WHERE id = ? AND engagement_id = ?`, reportID, engagementID,
	).Scan(&exists)
	if err != nil {
		return wrapNotFound(err)
	}
	return nil
}

// reportFilePath mirrors evidenceFilePath and renditionFilePath: root joined with the storage path
// FinalizeGeneratedReport assigns, engagementID/reportID, no extension.
func reportFilePath(root, storagePath string) string {
	return filepath.Join(root, filepath.FromSlash(storagePath))
}

// FinalizeGeneratedReport encrypts plaintext to reportID's own storage path under root, using
// engagementID's data key -- the same age construction and per-engagement key hierarchy
// CreateEvidence uses -- and moves the row from pending to ready with the delivery hash and size.
// Called exactly once per report, by the queue worker that just finished rendering; never by
// anything reachable from a client request.
//
// Both size_bytes and sha256 are computed over plaintext, before encryption, not over the
// ciphertext this function goes on to write to disk. This is a deliberate divergence from
// CreateEvidence, whose SHA256 covers ciphertext on disk for a different purpose entirely --
// verifying the stored file itself was never corrupted. GeneratedReport's own SHA256 field "answers
// what exactly was handed over" (its doc comment, api/openapi.yaml): the download route decrypts
// before a client ever receives a byte, mirroring WriteEvidenceContent's own pattern, so the only
// hash a client can actually verify their download against is the plaintext's.
func (s *Store) FinalizeGeneratedReport(
	ctx context.Context, engagementID, reportID string, plaintext []byte, master *crypto.MasterIdentity, root string,
) (GeneratedReport, error) {
	sum := sha256.Sum256(plaintext)
	digest := hex.EncodeToString(sum[:])

	var result GeneratedReport
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireReportInEngagement(ctx, tx, engagementID, reportID); err != nil {
			return err
		}
		// ensureEngagementIdentity, not getEngagementIdentity: a report can be the first thing
		// that ever needs this engagement's data key, for an engagement whose findings carry no
		// evidence at all. CreateEvidence makes the same choice for the same reason.
		identity, err := ensureEngagementIdentity(ctx, tx, master, engagementID)
		if err != nil {
			return err
		}

		storagePath := engagementID + "/" + reportID
		fullPath := reportFilePath(root, storagePath)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
			return fmt.Errorf("create report directory: %w", err)
		}
		f, err := os.OpenFile(fullPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fmt.Errorf("create report file: %w", err)
		}
		defer func() { _ = f.Close() }()

		if err := crypto.EncryptFile(f, identity.Recipient(), bytes.NewReader(plaintext)); err != nil {
			_ = os.Remove(fullPath)
			return fmt.Errorf("encrypt report file: %w", err)
		}
		if err := f.Sync(); err != nil {
			_ = os.Remove(fullPath)
			return fmt.Errorf("sync report file: %w", err)
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE generated_report SET status = 'ready', storage_path = ?, size_bytes = ?, sha256 = ?
			WHERE id = ?`,
			storagePath, int64(len(plaintext)), digest, reportID,
		); err != nil {
			_ = os.Remove(fullPath)
			return fmt.Errorf("mark generated_report %s ready: %w", reportID, err)
		}

		result, err = scanGeneratedReport(ctx, tx, engagementID, reportID)
		return err
	})
	if err != nil {
		return GeneratedReport{}, fmt.Errorf("store: finalize report %s in engagement %s: %w", reportID, engagementID, err)
	}
	return result, nil
}

// MarkReportFailed moves reportID from pending to failed, scoped to engagementID, with reason
// recorded verbatim -- docs/ux-flows.md section 8: "falha na renderização mostra a causa em
// linguagem útil, sem expor caminho de arquivo, versão de ferramenta ou detalhe interno." Producing
// a reason that already satisfies that guarantee is the caller's job (the queue), not this
// function's: migrations/0004's own CHECK only requires reason to be non-empty, not safe.
func (s *Store) MarkReportFailed(ctx context.Context, engagementID, reportID, reason string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireReportInEngagement(ctx, tx, engagementID, reportID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE generated_report SET status = 'failed', error = ? WHERE id = ?`, reason, reportID,
		); err != nil {
			return fmt.Errorf("mark generated_report %s failed: %w", reportID, err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: mark report %s failed in engagement %s: %w", reportID, engagementID, err)
	}
	return nil
}
