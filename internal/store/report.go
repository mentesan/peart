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
	"strings"
	"time"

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
	// DocumentKind says what this row is, as opposed to how it is encoded (ADR 0018): the
	// engagement's report proper, or the retest summary that carries its outcome and no finding
	// content at all. Every row written before the kind existed reads back as full.
	DocumentKind domain.ReportDocumentKind
	// SummaryOfReportID is the full report a summary was generated against, frozen at the moment the
	// job was accepted. Null on every full report, and on a summary generated when the engagement had
	// no released full report -- which the summary then says in writing.
	SummaryOfReportID *string
	// ReleaseNotes is the only free-text part of the automatic version-control table
	// (migrations/0012_report_release_notes.sql): what the pentester typed when releasing this
	// version, everything else in a version-history row (date, version number, author) derived from
	// other columns. Empty for a report never released, or released before this column existed.
	ReleaseNotes string
}

// CreateGeneratedReport inserts a new pending row, scoped to engagementID: the moment a generation
// job is accepted, docs/ux-flows.md section 8's "a geração é assíncrona e a tela acompanha o
// progresso" needs something to poll from the instant the route answers 202, before any rendering
// has actually happened. profileID is nullable because a caller may generate against a profile that
// is later deleted -- profileName is copied in alongside it for exactly that reason, denormalised so
// the row still says what produced it.
func (s *Store) CreateGeneratedReport(
	ctx context.Context, engagementID string, profileID *string, profileName string,
	format domain.ReportFormat, kind domain.ReportDocumentKind, locale string, generatedBy *string,
) (GeneratedReport, error) {
	var result GeneratedReport
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireEngagementExists(ctx, tx, engagementID); err != nil {
			return err
		}

		now := time.Now().UTC()
		// EncScheme is always "none", the same design internal/store/rendition.go's own
		// GenerateRenditions doc comment explains: a released report is served to the portal, which
		// has no master key to decrypt against (ADR 0007), and an internal-only copy just duplicates
		// content the database already holds in claro. See docs/adr/0008's own correction note,
		// TestCreateGeneratedReportStartsPending and TestFinalizeGeneratedReportWritesPlaintextAndManifest.
		if !kind.Valid() {
			return fmt.Errorf("%w: %q", domain.ErrInvalidReportDocumentKind, kind)
		}
		if !kind.AllowsFormat(format) {
			return fmt.Errorf("%w: %s cannot be written as %s", ErrReportKindFormatMismatch, kind, format)
		}

		r := GeneratedReport{
			ID: s.ids.NewULID(now), EngagementID: engagementID, ProfileID: profileID, ProfileName: profileName,
			Format: format, DocumentKind: kind, Locale: locale, Status: domain.ReportStatusPending,
			EncScheme: "none", GeneratedBy: generatedBy, GeneratedAt: formatTime(now),
		}
		// Resolved here, inside the same transaction as the insert, and never again: the generator
		// reads it back off this row rather than deciding a second time, which is what makes ADR
		// 0018's "the stored reference and the printed one are the same" structural instead of a rule
		// someone has to keep. The cost is that a release landing between the request and the
		// rendering is not picked up -- the summary cites what was released when it was asked for,
		// which is the reading its own date supports.
		if kind == domain.ReportDocumentKindRetestSummary {
			referenced, err := latestReleasedFullReport(ctx, tx, engagementID, locale)
			if err != nil {
				return err
			}
			r.SummaryOfReportID = referenced
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO generated_report (
				id, engagement_id, profile_id, profile_name, format, document_kind, summary_of_report_id,
				locale, status, error, enc_scheme, generated_by, generated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?)`,
			r.ID, r.EngagementID, r.ProfileID, r.ProfileName, string(r.Format), string(r.DocumentKind),
			r.SummaryOfReportID, r.Locale, string(r.Status), r.EncScheme, r.GeneratedBy, r.GeneratedAt,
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

// ErrReportKindFormatMismatch means CreateGeneratedReport was asked for a document in an encoding
// its kind does not have: today, a retest summary in anything but PDF. The database refuses the same
// pairing through its own CHECK; this exists so the refusal has a name before the row is attempted.
var ErrReportKindFormatMismatch = errors.New("store: report document kind cannot use that format")

// latestReleasedFullReport is the report a summary cites: the full document, ready and released, of
// this engagement and this locale, with the most recent release, in any format a client may receive.
//
// Every part of that is a decision (ADR 0018, decision 2). Same locale, because the summary reprints
// the engagement's own scope text and a reader comparing the two documents has to find them in one
// language. Released rather than merely ready, because an internal draft is not something a third
// party can be pointed at -- and a withdrawal clears released_at, so a withdrawn report stops being
// eligible by the same condition. Any releasable format, because what is being cited is the report,
// not one encoding of it; kit is excluded for the reason it is never releasable at all.
//
// Null, not an error, when nothing satisfies it: the summary is still a valid document, and says in
// writing that no full report had been released when it was generated.
func latestReleasedFullReport(ctx context.Context, q querier, engagementID, locale string) (*string, error) {
	formats := domain.ReleasableReportFormats()
	args := []any{engagementID, locale, string(domain.ReportDocumentKindFull), string(domain.ReportStatusReady)}
	placeholders := make([]string, 0, len(formats))
	for _, f := range formats {
		placeholders = append(placeholders, "?")
		args = append(args, string(f))
	}
	// The format list is built from domain.ReleasableReportFormats, never spelled out here, so this
	// cannot drift from Releasable; the placeholders are bound, the values never interpolated.
	query := `
		SELECT id FROM generated_report
		WHERE engagement_id = ? AND locale = ? AND document_kind = ? AND status = ?
		  AND released_at IS NOT NULL
		  AND format IN (` + strings.Join(placeholders, ", ") + `)
		ORDER BY released_at DESC, id DESC
		LIMIT 1`

	var id string
	switch err := q.QueryRowContext(ctx, query, args...).Scan(&id); {
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("resolve the full report for a summary of engagement %s: %w", engagementID, err)
	}
	return &id, nil
}

// ListReportRevisions returns the delivery manifest FinalizeGeneratedReport recorded for reportID,
// scoped to engagementID: the finding_revision ids docs/prd.md section 12.1 asks a generated report
// to answer for, months later. Empty, not an error, for a report that never reached ready -- there
// is no manifest to have written yet.
func (s *Store) ListReportRevisions(ctx context.Context, engagementID, reportID string) ([]string, error) {
	if err := requireReportInEngagement(ctx, s.db, engagementID, reportID); err != nil {
		return nil, fmt.Errorf("store: list revisions of report %s in engagement %s: %w", reportID, engagementID, err)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT revision_id FROM generated_report_revision WHERE report_id = ? ORDER BY revision_id`, reportID)
	if err != nil {
		return nil, fmt.Errorf("store: list revisions of report %s in engagement %s: %w", reportID, engagementID, err)
	}
	defer func() { _ = rows.Close() }()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("store: list revisions of report %s in engagement %s: %w", reportID, engagementID, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list revisions of report %s in engagement %s: %w", reportID, engagementID, err)
	}
	return ids, nil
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

// GetGeneratedReportContent returns reportID's own artefact bytes together with its metadata,
// scoped to engagementID. Refused with ErrReportNotReady unless status is "ready" -- a pending or
// failed report has no storage_path to read at all, the same check ReleaseGeneratedReport already
// makes before letting a report reach the portal. Unlike WriteEvidenceContent this needs no
// crypto.MasterIdentity: FinalizeGeneratedReport's own doc comment is explicit that the artefact is
// written unencrypted, "gerar não é entregar" enforced by released_at rather than by cryptography.
func (s *Store) GetGeneratedReportContent(
	ctx context.Context, engagementID, reportID, root string,
) (GeneratedReport, []byte, error) {
	r, err := scanGeneratedReport(ctx, s.db, engagementID, reportID)
	if err != nil {
		return GeneratedReport{}, nil, fmt.Errorf(
			"store: get content of report %s in engagement %s: %w", reportID, engagementID, err)
	}
	if r.Status != domain.ReportStatusReady || r.StoragePath == nil {
		return GeneratedReport{}, nil, fmt.Errorf(
			"store: get content of report %s in engagement %s: %w", reportID, engagementID, ErrReportNotReady)
	}

	data, err := os.ReadFile(reportFilePath(root, *r.StoragePath))
	if err != nil {
		return GeneratedReport{}, nil, fmt.Errorf(
			"store: get content of report %s in engagement %s: read file: %w", reportID, engagementID, err)
	}
	return r, data, nil
}

// ListGeneratedReports returns every report generated for engagementID, newest first. Unlike
// portal.ReadService's own ListReports (internal/portal/read.go), this is not filtered by
// released_at: the pentester who generated a pending or failed report is exactly who needs to see it
// to poll it or to diagnose why it failed, not only the ones already visible to the client.
func (s *Store) ListGeneratedReports(ctx context.Context, engagementID string) ([]GeneratedReport, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, engagement_id, profile_id, profile_name, format, document_kind, summary_of_report_id,
		       locale, status, error,
		       storage_path, size_bytes, sha256, enc_scheme, generated_by, generated_at, released_at, released_by,
		       release_notes
		FROM generated_report WHERE engagement_id = ?
		ORDER BY generated_at DESC, id DESC`, engagementID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list generated reports of engagement %s: %w", engagementID, err)
	}
	defer func() { _ = rows.Close() }()

	reports := []GeneratedReport{}
	for rows.Next() {
		var r GeneratedReport
		var format, kind, status string
		if err := rows.Scan(
			&r.ID, &r.EngagementID, &r.ProfileID, &r.ProfileName, &format, &kind, &r.SummaryOfReportID,
			&r.Locale, &status, &r.Error,
			&r.StoragePath, &r.SizeBytes, &r.SHA256, &r.EncScheme, &r.GeneratedBy, &r.GeneratedAt, &r.ReleasedAt, &r.ReleasedBy,
			&r.ReleaseNotes,
		); err != nil {
			return nil, fmt.Errorf("store: list generated reports of engagement %s: %w", engagementID, err)
		}
		r.Format, r.Status = domain.ReportFormat(format), domain.ReportStatus(status)
		r.DocumentKind = domain.ReportDocumentKind(kind)
		reports = append(reports, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list generated reports of engagement %s: %w", engagementID, err)
	}
	return reports, nil
}

// ReleasedReportVersion is one row of the report's own automatic version-control table
// (docs/prd.md's "controle de versões do documento"): a single past release of the document, in any
// profile or format -- the version history is a property of the engagement's own delivery, not of
// one particular report profile. AuthorDisplayName is resolved here, not left as a bare user id, so
// internal/report never needs its own account lookup just to render a name in the table.
type ReleasedReportVersion struct {
	ReleasedAt        string
	AuthorDisplayName string
	ReleaseNotes      string
}

// ListReleasedReportVersions returns every release of any report ever generated for engagementID,
// oldest first -- the order a version-control table reads top to bottom, first release as v1. Only
// released_at IS NOT NULL rows qualify: a pending, failed, or generated-but-never-released report is
// not a version of the document that ever reached the client, so it has no row here.
// released_by is guaranteed non-null on every row this returns (migrations/0004's own
// CHECK ((released_at IS NULL) = (released_by IS NULL))), so the join to user_account is inner, not
// left: a released row with no resolvable author would be a data integrity bug worth surfacing as an
// error, not silently rendering an empty name.
func (s *Store) ListReleasedReportVersions(ctx context.Context, engagementID string) ([]ReleasedReportVersion, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT gr.released_at, ua.display_name, gr.release_notes
		FROM generated_report gr
		JOIN user_account ua ON ua.id = gr.released_by
		WHERE gr.engagement_id = ? AND gr.released_at IS NOT NULL AND gr.document_kind = ?
		ORDER BY gr.released_at ASC, gr.id ASC`,
		engagementID, string(domain.ReportDocumentKindFull),
	)
	if err != nil {
		return nil, fmt.Errorf("store: list released report versions of engagement %s: %w", engagementID, err)
	}
	defer func() { _ = rows.Close() }()

	versions := []ReleasedReportVersion{}
	for rows.Next() {
		var v ReleasedReportVersion
		if err := rows.Scan(&v.ReleasedAt, &v.AuthorDisplayName, &v.ReleaseNotes); err != nil {
			return nil, fmt.Errorf("store: list released report versions of engagement %s: %w", engagementID, err)
		}
		versions = append(versions, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list released report versions of engagement %s: %w", engagementID, err)
	}
	return versions, nil
}

func scanGeneratedReport(ctx context.Context, q querier, engagementID, reportID string) (GeneratedReport, error) {
	var r GeneratedReport
	var format, kind, status string
	err := q.QueryRowContext(ctx, `
		SELECT id, engagement_id, profile_id, profile_name, format, document_kind, summary_of_report_id,
		       locale, status, error,
		       storage_path, size_bytes, sha256, enc_scheme, generated_by, generated_at, released_at, released_by,
		       release_notes
		FROM generated_report WHERE id = ? AND engagement_id = ?`, reportID, engagementID,
	).Scan(
		&r.ID, &r.EngagementID, &r.ProfileID, &r.ProfileName, &format, &kind, &r.SummaryOfReportID,
		&r.Locale, &status, &r.Error,
		&r.StoragePath, &r.SizeBytes, &r.SHA256, &r.EncScheme, &r.GeneratedBy, &r.GeneratedAt, &r.ReleasedAt, &r.ReleasedBy,
		&r.ReleaseNotes,
	)
	if err != nil {
		return GeneratedReport{}, wrapNotFound(err)
	}
	r.Format, r.Status = domain.ReportFormat(format), domain.ReportStatus(status)
	r.DocumentKind = domain.ReportDocumentKind(kind)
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

// FinalizeGeneratedReport writes plaintext to reportID's own storage path under root, records the
// delivery manifest -- revisionIDs, the exact finding_revision rows this artefact was built from,
// docs/prd.md section 12.1 -- and moves the row from pending to ready with the delivery hash and
// size, all in one transaction: a report is never ready without the manifest that answers, months
// later, exactly what went into it. Called exactly once per report, by the queue worker that just
// finished rendering; never by anything reachable from a client request.
//
// The artefact is stored unencrypted, not wrapped in the engagement's data key the way evidence is:
// the portal process that eventually serves a released report holds no crypto.MasterIdentity at
// all (ADR 0007) and structurally cannot decrypt anything, the same reasoning
// GenerateRenditions (rendition.go) already applies to evidence renditions. "Gerar não é entregar"
// is enforced by released_at IS NULL -- an application-level gate portal.ReadService checks on
// every read -- not by cryptography; docs/security.md section 13 already declares the database
// itself, which holds the same content in the clear, unencrypted by design.
func (s *Store) FinalizeGeneratedReport(
	ctx context.Context, engagementID, reportID string, plaintext []byte, revisionIDs []string, root string,
) (GeneratedReport, error) {
	sum := sha256.Sum256(plaintext)
	digest := hex.EncodeToString(sum[:])
	storagePath := engagementID + "/" + reportID
	fullPath := reportFilePath(root, storagePath)

	if err := os.MkdirAll(filepath.Dir(fullPath), servedDirMode); err != nil {
		return GeneratedReport{}, fmt.Errorf(
			"store: finalize report %s in engagement %s: create report directory: %w", reportID, engagementID, err)
	}
	if err := os.WriteFile(fullPath, plaintext, servedFileMode); err != nil {
		return GeneratedReport{}, fmt.Errorf(
			"store: finalize report %s in engagement %s: write report file: %w", reportID, engagementID, err)
	}

	var result GeneratedReport
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireReportInEngagement(ctx, tx, engagementID, reportID); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE generated_report SET status = 'ready', storage_path = ?, size_bytes = ?, sha256 = ?
			WHERE id = ?`,
			storagePath, int64(len(plaintext)), digest, reportID,
		); err != nil {
			return fmt.Errorf("mark generated_report %s ready: %w", reportID, err)
		}

		for _, revisionID := range revisionIDs {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO generated_report_revision (report_id, revision_id) VALUES (?, ?)`,
				reportID, revisionID,
			); err != nil {
				return fmt.Errorf("record manifest revision %s: %w", revisionID, err)
			}
		}

		// task REPORT-SIGNED-IMPORT item 2: the integrity fingerprint exposed on the report view
		// (internal/httpapi/reports.go's own generatedReportResponse.SHA256) also lands in the audit
		// trail the moment it exists, not only in a response nobody may ever have requested. Fired by
		// the queue worker itself, not an HTTP handler, so there is no request actor to attribute this
		// to -- AuditActorSystem/ActorLabel "report_queue" is the same shape account.go's own bootstrap
		// event uses for a system action with nobody at the keyboard.
		if _, err := recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface: AuditSurfaceInternal, ActorKind: AuditActorSystem, ActorLabel: "report_queue",
			Action: "generated_report.ready", SubjectType: "generated_report", SubjectID: reportID,
			EngagementID: &engagementID, Detail: map[string]any{"sha256": digest},
		}); err != nil {
			return err
		}

		var err error
		result, err = scanGeneratedReport(ctx, tx, engagementID, reportID)
		return err
	})
	if err != nil {
		_ = os.Remove(fullPath)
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
		// The other half of what FinalizeGeneratedReport records. Only the success was audited, so the
		// trail described a system where report generation never goes wrong: a reader saw documents
		// become ready and never saw one fail. Same actor and label as the ready event, because it is
		// the same queue worker acting with nobody at the keyboard, and the same transaction, so a
		// report cannot end up failed with no entry or carry an entry it never earned.
		//
		// The detail is the reason that just went into the row and nothing more. The trail and the
		// report tell one story; a reason here that the column does not have would be the audit
		// knowing something the record denies.
		if _, err := recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface: AuditSurfaceInternal, ActorKind: AuditActorSystem, ActorLabel: "report_queue",
			Action: auditActionReportFailed, SubjectType: "generated_report", SubjectID: reportID,
			EngagementID: &engagementID, Detail: map[string]any{"reason": reason},
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: mark report %s failed in engagement %s: %w", reportID, engagementID, err)
	}
	return nil
}

// ErrReportNotReady means ReleaseGeneratedReport was asked to release a report whose status is not
// ready: still pending, or failed. api/openapi.yaml's own 409 for POST /reports/{reportId}/release.
var ErrReportNotReady = errors.New("store: report is not ready")

// ErrReportFormatNotReleasable means ReleaseGeneratedReport was asked to release a report whose
// format is not one of docs/prd.md section 12's three delivered formats -- domain.ReportFormat.
// Releasable's own doc comment covers why the manual assembly kit specifically can never reach the
// portal. Reported directly: nothing stopped a kit-format report from being released and served to
// a client exactly like any other, which is not merely undocumented, it hands the client a document
// meant only as the pentester's own drafting aid. Also a 409, the same family as ErrReportNotReady.
var ErrReportFormatNotReleasable = errors.New("store: report format is not releasable")

// ReleaseGeneratedReport makes reportID visible to the client portal, scoped to engagementID:
// docs/prd.md section 12.1, "gerar não é entregar." migrations/0004's own CHECK
// (released_at IS NULL OR status = 'ready') enforces the same rule this function checks first, so a
// release can never succeed against anything but a ready report even if this check were bypassed.
//
// This is also the sole writer of finding.remediation_due_on (task 16.7, mirroring
// recomputeVerificationStatus's own "one owning service" shape in retest.go): every finding this
// release's manifest (generated_report_revision) includes, that has never been released before
// (remediation_due_on IS NULL), gets it fixed to this release's own released_at plus its own
// remediation_due_days. "Never released before" is exactly what the IS NULL guard proves -- an
// earlier release that already included the finding would have set it already -- so no separate
// MIN(released_at) lookup across every past release is needed; the guard itself is that lookup.
// Deliberately skips a finding whose remediation_due_days is still unset (data from before this
// column existed): computing a date from nothing would invent a number nobody chose, and the finding
// stays reachable to fix later, the same "known, accepted gap" CLAUDE.md already asks
// FindingInput.CVSSVector and .CVSSScore's own doc comment to name rather than paper over.
//
// Also the sole writer of generated_report_compliance_control (task COMPLIANCE-OVERRIDE-CHECKPOINT,
// freezeComplianceControlsAtRelease below, generalized by task SELECTION-2-FREEZE from NIST alone to
// every enabled framework): every finding in this release's own manifest gets its current, composed
// view (derived plus whatever the specialist has curated) written down as of this exact release, for
// each compliance framework engagementID has enabled at that instant, with each framework's own
// crosswalk provenance -- "o checkpoint de liberação apresenta os mapeamentos finais... e os
// congela." Idempotent per report for the same reason remediation_due_on's own fix is: a re-release
// after a withdrawal does not recompute or overwrite what an earlier release of the same report
// already froze.
func (s *Store) ReleaseGeneratedReport(
	ctx context.Context, engagementID, reportID string, releasedBy *string, releaseNotes string,
) (GeneratedReport, error) {
	var result GeneratedReport
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		r, err := scanGeneratedReport(ctx, tx, engagementID, reportID)
		if err != nil {
			return err
		}
		if r.Status != domain.ReportStatusReady {
			return ErrReportNotReady
		}
		if !r.Format.Releasable() {
			return ErrReportFormatNotReleasable
		}
		// Already released, so nothing to do -- and doing it again would be four separate lies (task
		// RELEASE-ONLY-WHAT-IS-NOT-RELEASED). The delivery date of a document the client already holds
		// would become the date of the second click, its release notes would be overwritten (with
		// empty, when the second call carries none), the client would be notified of a document that
		// is not new, and the trail would show two releases of one delivery.
		//
		// After the refusals above, never before: a re-sent request on a report that is not ready, or
		// in a format that cannot be delivered, still gets the error that names why.
		//
		// This is about a second release of the same release. Releasing again after a withdrawal is a
		// real event -- the document goes back into circulation -- and reaches everything below,
		// because released_at is null by then.
		if r.ReleasedAt != nil {
			result = r
			return nil
		}

		now := formatTime(time.Now().UTC())
		if _, err := tx.ExecContext(ctx,
			`UPDATE generated_report SET released_at = ?, released_by = ?, release_notes = ? WHERE id = ?`,
			now, releasedBy, releaseNotes, reportID,
		); err != nil {
			return fmt.Errorf("release generated_report %s: %w", reportID, err)
		}

		if err := fixRemediationDueOnForFirstRelease(ctx, tx, reportID, now); err != nil {
			return err
		}
		if err := freezeComplianceControlsAtRelease(ctx, tx, s, engagementID, reportID); err != nil {
			return err
		}

		// task NOTIFICATIONS-1's own report_ready trigger: unconditional, unlike Publish's own
		// severity-gated one -- a report has no severity of its own to check against config, and
		// every successful release, first or a re-release after WithdrawGeneratedReport, is
		// exactly the "vira visível ao cliente" moment the client is meant to hear about. Anchored
		// here, not in FinalizeGeneratedReport (mere generation): a report that exists but is
		// never released must never notify, the same "released_at nulo... não existe para o
		// cliente" rule this file's own doc comment above already states for the portal's own read.
		if err := insertNotification(ctx, tx, s, NotificationTypeReportReady, engagementID, reportID, nil); err != nil {
			return err
		}

		if err := recordReportReleaseEvent(ctx, tx, s, reportReleaseEvent{
			action: auditActionReportReleased, actor: releasedBy, engagementID: engagementID,
			reportID: reportID, kind: r.DocumentKind, format: r.Format,
		}); err != nil {
			return err
		}

		result, err = scanGeneratedReport(ctx, tx, engagementID, reportID)
		return err
	})
	if err != nil {
		return GeneratedReport{}, fmt.Errorf("store: release report %s in engagement %s: %w", reportID, engagementID, err)
	}
	return result, nil
}

// cascadeWithdrawSummaries takes every released retest summary of the engagement down with the full
// report being withdrawn, in the same transaction (ADR 0018, decision 3).
//
// Wider than "the summary that cites this report", deliberately. A summary's numbers come from the
// engagement's own frozen revisions, not from any one report, so a summary generated before anything
// had been released -- which cites nothing at all -- would survive the withdrawal that exposes its
// numbers as wrong. The cost of the wider rule is a gesture: releasing again, one document at a time.
// The cost of the narrower one is a document making a false claim while it circulates.
//
// Only summaries, and only released ones: withdrawing a summary is not a reason to touch anything
// else, and a summary nobody released has nothing to take away.
func cascadeWithdrawSummaries(
	ctx context.Context, tx *sql.Tx, s *Store, cause GeneratedReport, actor *string,
) error {
	if cause.DocumentKind != domain.ReportDocumentKindFull {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT id FROM generated_report
		WHERE engagement_id = ? AND document_kind = ? AND released_at IS NOT NULL AND id <> ?
		ORDER BY id`,
		cause.EngagementID, string(domain.ReportDocumentKindRetestSummary), cause.ID,
	)
	if err != nil {
		return fmt.Errorf("list released summaries of engagement %s: %w", cause.EngagementID, err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan released summary of engagement %s: %w", cause.EngagementID, err)
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("list released summaries of engagement %s: %w", cause.EngagementID, err)
	}

	// Read and closed before writing: SQLite will not let the same transaction update a table it is
	// still walking a cursor over, and a loop that wrote as it read would work until the day the
	// driver stopped buffering.
	for _, id := range ids {
		summary, err := scanGeneratedReport(ctx, tx, cause.EngagementID, id)
		if err != nil {
			return err
		}
		if err := withdrawOne(ctx, tx, s, summary, actor, &cause); err != nil {
			return err
		}
	}
	return nil
}

// The two report lifecycle events (ADR 0018, decision 4). Neither existed before: a release left its
// trace on the row itself (released_at, released_by) and a withdrawal cleared both and left nothing
// at all, so "who un-published the document a client had already downloaded" had no answer anywhere.
const (
	auditActionReportReleased  = "generated_report.released"
	auditActionReportWithdrawn = "generated_report.withdrawn"
	auditActionReportFailed    = "generated_report.failed"
)

// reportReleaseEvent is one lifecycle event's own inputs. causedBy names the report whose withdrawal
// forced this one, and is empty on the gesture someone actually made: reading the trail afterwards,
// that is the difference between "I withdrew this" and "this went with that", and without it a
// cascade looks like a consultant withdrawing three documents in the same second.
type reportReleaseEvent struct {
	action       string
	actor        *string
	engagementID string
	reportID     string
	kind         domain.ReportDocumentKind
	format       domain.ReportFormat
	causedBy     string
}

func recordReportReleaseEvent(ctx context.Context, tx *sql.Tx, s *Store, e reportReleaseEvent) error {
	// Identifiers and enums only, never a field of report content: CLAUDE.md's own rule for the audit
	// trail. The kind is what makes a cascade readable at all, since every row in one is a summary.
	detail := map[string]any{"document_kind": string(e.kind), "format": string(e.format)}
	if e.causedBy != "" {
		detail["caused_by_report_id"] = e.causedBy
	}
	actorKind := AuditActorInternal
	if e.actor == nil {
		actorKind = AuditActorSystem
	}
	_, err := recordAuditEvent(ctx, tx, s, AuditEventInput{
		Surface: AuditSurfaceInternal, ActorUserID: e.actor, ActorKind: actorKind,
		Action: e.action, SubjectType: "generated_report", SubjectID: e.reportID,
		EngagementID: &e.engagementID, Detail: detail,
	})
	return err
}

// withdrawOne clears one report's release and records it. Split out because a cascade withdraws
// several in one transaction and every one of them has to leave the same trace.
func withdrawOne(
	ctx context.Context, tx *sql.Tx, s *Store, r GeneratedReport, actor *string, causedBy *GeneratedReport,
) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE generated_report SET released_at = NULL, released_by = NULL WHERE id = ?`, r.ID,
	); err != nil {
		return fmt.Errorf("withdraw generated_report %s: %w", r.ID, err)
	}
	event := reportReleaseEvent{
		action: auditActionReportWithdrawn, actor: actor, engagementID: r.EngagementID,
		reportID: r.ID, kind: r.DocumentKind, format: r.Format,
	}
	if causedBy != nil {
		event.causedBy = causedBy.ID
	}
	return recordReportReleaseEvent(ctx, tx, s, event)
}

// fixRemediationDueOnForFirstRelease is ReleaseGeneratedReport's own helper: see that function's doc
// comment for the design this implements. reportID's own manifest is joined through
// generated_report_revision -> finding_revision to reach the finding ids it covers.
func fixRemediationDueOnForFirstRelease(ctx context.Context, tx *sql.Tx, reportID, releasedAt string) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE finding
		SET remediation_due_on = date(?, '+' || remediation_due_days || ' days')
		WHERE remediation_due_on IS NULL
		  AND remediation_due_days IS NOT NULL
		  AND id IN (
		      SELECT DISTINCT fr.finding_id
		      FROM generated_report_revision grr
		      JOIN finding_revision fr ON fr.id = grr.revision_id
		      WHERE grr.report_id = ?
		  )`,
		releasedAt, reportID,
	); err != nil {
		return fmt.Errorf("fix remediation_due_on for report %s: %w", reportID, err)
	}
	return nil
}

// WithdrawGeneratedReport removes reportID from the client portal, scoped to engagementID, by
// clearing released_at and released_by. It is idempotent -- withdrawing an already-unreleased or
// never-released report is not an error, the same way DELETE routes elsewhere in this codebase
// treat "already in the target state" as success, not a conflict.
//
// The file on disk is left exactly where it is: docs/security.md section 13 already declares that
// what a client downloaded while released is out of this system's control, and this artefact was
// never encrypted to begin with (FinalizeGeneratedReport's own doc comment), so there is no key to
// destroy and no re-encryption step that would meaningfully change what withdrawal protects.
func (s *Store) WithdrawGeneratedReport(
	ctx context.Context, engagementID, reportID string, withdrawnBy *string,
) (GeneratedReport, error) {
	var result GeneratedReport
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		r, err := scanGeneratedReport(ctx, tx, engagementID, reportID)
		if err != nil {
			return err
		}
		// Nothing to withdraw, so nothing happens: no update, no event, no cascade (task
		// WITHDRAW-ONLY-WHAT-WAS-RELEASED). The route stays idempotent and still answers 204 -- the
		// state asked for is the state already there -- but idempotent has to mean the second call
		// does nothing, not that it repeats every effect of the first.
		//
		// It matters here more than it looks. Before the cascade existed this was an UPDATE nulling
		// two already-null columns; now the same gesture on a ready-but-never-released full report
		// would withdraw every released summary of the engagement, and would write a
		// generated_report.withdrawn for a document that was never in circulation. On a trail that
		// exists to say who took what out of circulation, both are false entries.
		if r.ReleasedAt == nil {
			result = r
			return nil
		}
		if err := withdrawOne(ctx, tx, s, r, withdrawnBy, nil); err != nil {
			return err
		}
		if err := cascadeWithdrawSummaries(ctx, tx, s, r, withdrawnBy); err != nil {
			return err
		}

		result, err = scanGeneratedReport(ctx, tx, engagementID, reportID)
		return err
	})
	if err != nil {
		return GeneratedReport{}, fmt.Errorf("store: withdraw report %s in engagement %s: %w", reportID, engagementID, err)
	}
	return result, nil
}

// FailPendingReports marks every generated report still sitting at pending as failed, with reason,
// and returns how many it moved.
//
// Deliberately unscoped, which is the one place in this file that is: every other read and write here
// takes an engagement id because the caller's scope comes from a session (CLAUDE.md, invariant 1).
// This one has no session and no caller scope to take -- it runs at start-up, on behalf of the process
// itself, and covering only one engagement would be the bug rather than the safeguard. The scope is
// the database this process owns.
//
// Its correctness rests on there being one internal surface per database. That is true today and the
// in-memory queue already assumes it; two instances over one database would have this routine fail
// whatever the other one is generating right now. The premise is invisible from here, so it is
// written down.
//
// It reads the pending rows and then walks them through MarkReportFailed one at a time, rather than
// doing the whole thing in one UPDATE. That is what gives the reconciliation its audit trail without
// any code of its own: a batch UPDATE left the rows failed and the trail silent, so the one moment a
// process admits it lost work was the one moment nothing recorded it. N transactions instead of one is
// the price, and it is small where it is paid -- once per boot, over the handful of reports a single
// process had in flight when it died.
func (s *Store) FailPendingReports(ctx context.Context, reason string) (int, error) {
	type pending struct{ reportID, engagementID string }

	var orphans []pending
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			`SELECT id, engagement_id FROM generated_report WHERE status = 'pending' ORDER BY id`)
		if err != nil {
			return fmt.Errorf("list pending generated_report rows: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var p pending
			if err := rows.Scan(&p.reportID, &p.engagementID); err != nil {
				return fmt.Errorf("scan pending generated_report row: %w", err)
			}
			orphans = append(orphans, p)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, fmt.Errorf("store: list pending reports: %w", err)
	}

	for _, p := range orphans {
		if err := s.MarkReportFailed(ctx, p.engagementID, p.reportID, reason); err != nil {
			return 0, fmt.Errorf("store: fail pending reports: %w", err)
		}
	}
	return len(orphans), nil
}
