// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// ErrArtifactEncrypted means the rendition or report this process was asked to serve has
// enc_scheme = 'age'. This process holds no crypto.MasterIdentity (ADR 0007) and structurally
// cannot unwrap the engagement identity that would decrypt it, so store.ErrNotFound would be
// actively misleading here: the artifact exists and belongs to the caller, it is simply
// unreadable by a process built to never hold the key.
//
// Not reachable today in practice: every writer of an evidence_rendition, a released
// generated_report or a generated_report_signature row (internal/store's own rendition.go,
// report.go and report_signature.go) fixes enc_scheme to 'none' unconditionally, exactly because
// each exists only to be served by this process (ADR 0007, docs/security.md section 7.1). This
// error stays as the documented boundary for a future artifact table that does not.
var ErrArtifactEncrypted = errors.New("portal: artifact is encrypted; this process holds no key to decrypt it")

// PortalRenditionContent is what GetRenditionContent returns for api/openapi-portal.yaml's
// GET /evidence/{renditionId}.
type PortalRenditionContent struct {
	Data     []byte
	MIME     string
	Filename string
}

// GetRenditionContent returns the bytes of the rendition identified by renditionID, scoped to
// actor's client. ADR 0007: "serve exclusivamente as renditions client_facing... nunca o arquivo
// original" -- this reads only evidence_rendition.storage_path, under renditionRoot, never
// evidence.storage_path or the evidence root the internal surface uses; there is no path in this
// function that could reach the original file even by mistake, because it never queries the
// column that names it.
//
// A rendition attached directly to finding evidence is only reachable once its finding is
// published, the same gate GetFinding applies to the evidence it lists; a rendition attached to
// retest evidence has no such gate, matching ADR 0006's "reteste... visível ao cliente
// imediatamente, decoupled from publication." Either way, or renditionID naming nothing at all, or
// naming a rendition of a different client's engagement, all return store.ErrNotFound
// indistinguishably.
func (r *ReadService) GetRenditionContent(
	ctx context.Context, actor Actor, renditionID string,
) (PortalRenditionContent, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT er.storage_path, er.enc_scheme, e.mime, e.original_filename
		FROM evidence_rendition er
		JOIN evidence e ON e.id = er.evidence_id
		JOIN engagement eng ON eng.id = e.engagement_id
		LEFT JOIN finding f ON f.id = e.finding_id
		WHERE er.id = ? AND eng.client_id = ?
		  AND (e.finding_id IS NULL OR f.published_revision_id IS NOT NULL)`,
		renditionID, actor.ClientID)

	var storagePath, encScheme, mime, filename string
	if err := row.Scan(&storagePath, &encScheme, &mime, &filename); err != nil {
		return PortalRenditionContent{}, fmt.Errorf("portal: get rendition %s: %w", renditionID, wrapNotFound(err))
	}
	if encScheme != "none" {
		return PortalRenditionContent{}, fmt.Errorf("portal: get rendition %s: %w", renditionID, ErrArtifactEncrypted)
	}

	// G304 false positive: storagePath is evidence_rendition.storage_path, written only once, by
	// internal/store/rendition.go's own generateRendition, as engagementID+"/"+ULID -- never a
	// client-supplied filename. renditionID above is only ever a bound SQL parameter (the WHERE er.
	// id = ? this scan follows), never concatenated into a path.
	data, err := os.ReadFile(filepath.Join(r.renditionRoot, storagePath)) //nolint:gosec
	if err != nil {
		return PortalRenditionContent{}, fmt.Errorf("portal: read rendition %s: %w", renditionID, err)
	}
	return PortalRenditionContent{Data: data, MIME: mime, Filename: filename}, nil
}

// PortalReportContent is what GetReportContent returns for api/openapi-portal.yaml's
// GET /reports/{reportId}/download.
type PortalReportContent struct {
	Data     []byte
	Filename string
}

// GetReportContent returns the bytes of the report identified by reportID, scoped to actor's
// client. released_at IS NOT NULL is checked here independently of ListReports (task 6.3): a
// report visible in a list fetched a moment ago is not proof it is still downloadable now, the
// task's own instruction -- "apenas artefatos com released_at preenchido são listados ou
// baixáveis" -- names both, not one implying the other. A report withdrawn between the two calls
// must refuse the download exactly as if it had never been released.
//
// task REPORT-SIGNED-IMPORT item 4: a milestone with an imported signed artefact
// (generated_report_signature) serves that artefact's own bytes here instead of the PEART-generated
// ones -- the signed copy is the deliverable once one exists -- while a milestone with none serves
// exactly what it always has. ListReports' own SHA256/SizeBytes already reflect this same choice, so
// what a client reads in the list and what this route actually returns can never disagree about
// which bytes they are describing.
//
// Every call is audited, success or denial: docs/security.md section 9's own minimum list names
// "download de relatório" directly, distinct from the generation event a later, internal-surface
// task will audit on its own side.
func (r *ReadService) GetReportContent(ctx context.Context, actor Actor, reportID string) (PortalReportContent, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT gr.storage_path, gr.enc_scheme, gr.format, gr.document_kind, grs.storage_path
		FROM generated_report gr
		JOIN engagement e ON e.id = gr.engagement_id
		LEFT JOIN generated_report_signature grs ON grs.generated_report_id = gr.id
		WHERE gr.id = ? AND e.client_id = ? AND gr.released_at IS NOT NULL`,
		reportID, actor.ClientID)

	var storagePath, encScheme, format, documentKind string
	var signedStoragePath sql.NullString
	if err := row.Scan(&storagePath, &encScheme, &format, &documentKind, &signedStoragePath); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			r.auditReportAccess(ctx, actor, reportID, store.AuditResultDenied)
		}
		return PortalReportContent{}, fmt.Errorf("portal: get report %s: %w", reportID, wrapNotFound(err))
	}
	if encScheme != "none" {
		return PortalReportContent{}, fmt.Errorf("portal: get report %s: %w", reportID, ErrArtifactEncrypted)
	}

	servePath := storagePath
	if signedStoragePath.Valid {
		servePath = signedStoragePath.String
	}

	// G304 false positive: same pattern as GetRenditionContent above -- servePath is either
	// generated_report.storage_path or generated_report_signature.storage_path, both server-assigned,
	// never a client-supplied filename; reportID is only a bound SQL parameter.
	data, err := os.ReadFile(filepath.Join(r.reportRoot, servePath)) //nolint:gosec
	if err != nil {
		return PortalReportContent{}, fmt.Errorf("portal: read report %s: %w", reportID, err)
	}

	r.auditReportAccess(ctx, actor, reportID, store.AuditResultSuccess)
	// Named by what the document is, not only by how it is encoded: a summary and a report used to
	// arrive on a client's disk under the same name.
	filename := domain.ReportDocumentKind(documentKind).FileBaseName() + "." +
		domain.ReportFormat(format).FileExtension()
	return PortalReportContent{Data: data, Filename: filename}, nil
}

// auditReportAccess records docs/security.md section 9's own minimum: "download de relatório."
// See auditEngagementAccess (read.go) for why the write itself never fails the caller.
func (r *ReadService) auditReportAccess(ctx context.Context, actor Actor, reportID string, result store.AuditResult) {
	userID, clientID := actor.UserID, actor.ClientID
	_, _ = r.audit.RecordAuditEvent(ctx, store.AuditEventInput{
		Surface: store.AuditSurfacePortal, ActorUserID: &userID, ActorKind: store.AuditActorClient,
		Action: "portal.report.download", SubjectType: "report", SubjectID: reportID,
		ClientID: &clientID, Result: result,
	})
}
