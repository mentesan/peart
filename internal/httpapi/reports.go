// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/report"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webhook"
)

// Report generation is the most expensive thing this surface can be asked to do, and these two
// values are the only place its rate is stated.
//
// Thirty in ten minutes is chosen against the heaviest legitimate pattern, not against a guess: a
// pentester tuning a profile regenerates the same engagement in every format plus the retest summary,
// which is five submissions in one pass, and even an unusually iterative session stays far below
// thirty. A limit that refuses real work is worse than none, because it teaches people to work around
// it. Sustained, it caps a flood at three a minute, which is below the sidecar's own two-at-a-time, so
// this limiter is never what makes rendering slow in normal use -- the semaphore is.
const (
	reportSubmitLimit  = 30
	reportSubmitWindow = 10 * time.Minute
)

// RegisterReportRoutes registers tasks 7.4, 7.5 and 9.18's routes: list generated reports, submit a
// generation job, poll its state, download the artefact, release it to the client portal, and
// withdraw it. All Authenticated(): generating, listing, downloading and releasing a report is part
// of the same "achados... nos engajamentos aos quais está vinculado" grant every other
// engagement-scoped route already relies on.
//
// dispatcher and portalPublicURL are task NOTIFICATIONS-3's own outbound push, fired by
// releaseReportHandler alone: store.ReleaseGeneratedReport writes a report_ready notification row
// unconditionally on every successful release (unlike Publish's own severity gate), so this route
// dispatches unconditionally too, whenever the release itself succeeds.
func RegisterReportRoutes(
	r *Router, st *store.Store, q *report.Queue, reportRoot string, dispatcher webhook.Dispatcher, portalPublicURL string,
) {
	r.HandleFunc("GET /engagements/{engagementId}/reports", Authenticated(), listGeneratedReportsHandler(st))
	// One limiter for the process, built here rather than inside the handler: a counter rebuilt per
	// request counts nothing.
	r.HandleFunc("POST /engagements/{engagementId}/reports", Authenticated(),
		submitReportHandler(st, q, NewRateLimiter(reportSubmitLimit, reportSubmitWindow)))
	r.HandleFunc("GET /reports/{reportId}", Authenticated(), getReportHandler(st))
	r.HandleFunc("GET /reports/{reportId}/download", Authenticated(), downloadReportHandler(st, reportRoot))
	r.HandleFunc("POST /reports/{reportId}/release", Authenticated(),
		releaseReportHandler(st, dispatcher, portalPublicURL))
	r.HandleFunc("DELETE /reports/{reportId}/release", Authenticated(), withdrawReportHandler(st))
}

// requireReportScope resolves reportID to its owning engagement and confirms actor may see it, the
// same negation-by-default shape requireEvidenceScope and requireRetestScope apply to their own flat
// paths, for /reports/{reportId}.
func requireReportScope(ctx context.Context, st *store.Store, actor Actor, reportID string) (engagementID string, err error) {
	engagementID, err = st.ReportScope(ctx, reportID)
	if err != nil {
		return "", err
	}
	if !actor.CanSeeEngagement(ctx, engagementID) {
		return "", store.ErrNotFound
	}
	return engagementID, nil
}

// generatedReportResponse is api/openapi.yaml's GeneratedReport schema.
type generatedReportResponse struct {
	ID           string  `json:"id"`
	EngagementID string  `json:"engagement_id"`
	ProfileID    *string `json:"profile_id"`
	ProfileName  string  `json:"profile_name"`
	Format       string  `json:"format"`
	// DocumentKind says what the document is, as opposed to how it is encoded (ADR 0018): a PDF is
	// either the engagement's full report or the retest summary, and the format no longer tells them
	// apart. SummaryOfReportID is the full report a summary cites, null on a full report and on a
	// summary generated when nothing had been released.
	DocumentKind      string   `json:"document_kind"`
	SummaryOfReportID *string  `json:"summary_of_report_id"`
	Locale            string   `json:"locale"`
	Status            string   `json:"status"`
	SizeBytes         *int64   `json:"size_bytes"`
	SHA256            *string  `json:"sha256"`
	RevisionIDs       []string `json:"revision_ids"`
	GeneratedBy       *string  `json:"generated_by"`
	GeneratedAt       string   `json:"generated_at"`
	ReleasedAt        *string  `json:"released_at"`
	ReleasedBy        *string  `json:"released_by"`
	ReleaseNotes      string   `json:"release_notes"`
	Error             string   `json:"error"`

	// Signature is task REPORT-SIGNED-IMPORT item 3's own imported artefact, nil for a report that
	// has none -- fetched the same lenient way RevisionIDs is, just below: any error (there is, in
	// practice, only ever store.ErrNotFound) means "no signature," never a failure of the whole
	// response.
	Signature *generatedReportSignatureResponse `json:"signature"`
}

// newGeneratedReportResponse builds the response body, fetching the delivery manifest fresh: a
// report only has one once FinalizeGeneratedReport has run, so revisionIDs comes back empty for
// anything still pending or failed, never an error worth failing the whole response over.
func newGeneratedReportResponse(ctx context.Context, st *store.Store, r store.GeneratedReport) generatedReportResponse {
	revisionIDs, err := st.ListReportRevisions(ctx, r.EngagementID, r.ID)
	if err != nil || revisionIDs == nil {
		revisionIDs = []string{}
	}
	var signature *generatedReportSignatureResponse
	if sig, err := st.GetGeneratedReportSignature(ctx, r.EngagementID, r.ID); err == nil {
		resp := newGeneratedReportSignatureResponse(sig)
		signature = &resp
	}
	return generatedReportResponse{
		ID: r.ID, EngagementID: r.EngagementID, ProfileID: r.ProfileID, ProfileName: r.ProfileName,
		Format: string(r.Format), DocumentKind: string(r.DocumentKind), SummaryOfReportID: r.SummaryOfReportID,
		Locale: r.Locale, Status: string(r.Status),
		SizeBytes: r.SizeBytes, SHA256: r.SHA256, RevisionIDs: revisionIDs,
		GeneratedBy: r.GeneratedBy, GeneratedAt: r.GeneratedAt,
		ReleasedAt: r.ReleasedAt, ReleasedBy: r.ReleasedBy, ReleaseNotes: r.ReleaseNotes, Error: r.Error,
		Signature: signature,
	}
}

// listGeneratedReportsHandler backs GET /engagements/{engagementId}/reports: every report ever
// generated for the engagement, newest first, including pending and failed rows -- the pentester
// polling a generation or diagnosing a failure needs those too, unlike the portal's own list
// (internal/portal/read.go's ListReports), which only ever shows released, ready reports.
func listGeneratedReportsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		engagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		reports, err := st.ListGeneratedReports(r.Context(), engagementID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		resp := make([]generatedReportResponse, len(reports))
		for i, rep := range reports {
			resp[i] = newGeneratedReportResponse(r.Context(), st, rep)
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

// submitReportRequestBody is POST .../reports' request shape: profile_id and format are required,
// locale is optional and falls back to the engagement's own ReportLocale, and document_kind is
// optional and defaults to the full report -- every caller written before the kind existed keeps
// asking for exactly what it always got.
type submitReportRequestBody struct {
	ProfileID    string `json:"profile_id"`
	Format       string `json:"format"`
	DocumentKind string `json:"document_kind"`
	Locale       string `json:"locale"`
}

func submitReportHandler(st *store.Store, q *report.Queue, limiter *RateLimiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		// Keyed by the account, and deliberately not by RateLimiter.Middleware, which keys on
		// config.ClientIPFrom. An address is the right key on a login route, where it is all that
		// exists before anyone has proved who they are. Here the caller is already authenticated, and
		// an address would be wrong in both directions: two pentesters behind one NAT would share a
		// budget they never agreed to share, and one pentester on two networks would get two. The key
		// is never empty because the route is Authenticated(), proved by the 401 case in
		// TestReportGenerationRefusesAboveTheLimitPerAccount.
		//
		// What this is and is not: an in-memory fixed-window counter, so it resets when the process
		// restarts and is not shared across instances, which is enough for a single-process
		// self-hosted deployment. Per account, it contains individual abuse and says nothing about
		// many accounts acting together.
		if !limiter.Allow(actor.UserID, time.Now()) {
			WriteProblem(w, TooManyRequests("rate limit exceeded, try again later"))
			return
		}

		engagementID := r.PathValue("engagementId")
		engagement, err := requireEngagement(r.Context(), st, actor, engagementID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body submitReportRequestBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		var fields []FieldError
		if body.ProfileID == "" {
			fields = append(fields, FieldError{Field: "profile_id", Code: "required", Message: "profile_id is required"})
		}
		format, err := domain.ParseReportFormat(body.Format)
		if err != nil {
			fields = append(fields, FieldError{
				Field: "format", Code: "invalid", Message: "format must be one of pdf, markdown, xlsx, kit",
			})
		}
		kind := domain.ReportDocumentKindFull
		if body.DocumentKind != "" {
			kind, err = domain.ParseReportDocumentKind(body.DocumentKind)
			if err != nil {
				fields = append(fields, FieldError{
					Field: "document_kind", Code: "invalid",
					Message: "document_kind must be one of full, retest_summary",
				})
			}
		}
		// Refused here rather than left to the database's own CHECK: the caller gets the field name
		// and the reason, which a constraint violation surfacing as a 500 would not give them.
		if err == nil && !kind.AllowsFormat(format) {
			fields = append(fields, FieldError{
				Field: "document_kind", Code: "invalid",
				Message: "document_kind retest_summary is only available as pdf",
			})
		}
		if len(fields) > 0 {
			WriteProblem(w, ValidationFailed("invalid request body", fields))
			return
		}

		locale := body.Locale
		if locale == "" {
			locale = engagement.ReportLocale
		}

		userID := actor.UserID
		result, err := q.Submit(r.Context(), engagementID, body.ProfileID, format, kind, locale, &userID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				WriteProblem(w, ValidationFailed("invalid request body", []FieldError{
					{Field: "profile_id", Code: "not_found", Message: "profile_id does not exist"},
				}))
				return
			}
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		writeJSON(w, http.StatusAccepted, newGeneratedReportResponse(r.Context(), st, result))
	}
}

func getReportHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		reportID := r.PathValue("reportId")
		engagementID, err := requireReportScope(r.Context(), st, actor, reportID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		result, err := st.GetGeneratedReport(r.Context(), engagementID, reportID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		writeJSON(w, http.StatusOK, newGeneratedReportResponse(r.Context(), st, result))
	}
}

// downloadReportHandler backs GET /reports/{reportId}/download: the internal surface's own path to
// the artefact, distinct from the portal's, which only ever reads a released report. The headers
// mirror getEvidenceContentHandler and exportFrameworkHandler's own download hygiene. Unlike
// evidence this needs no crypto.MasterIdentity: GetGeneratedReportContent's own doc comment already
// explains why the artefact is unencrypted on disk.
func downloadReportHandler(st *store.Store, reportRoot string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		reportID := r.PathValue("reportId")
		engagementID, err := requireReportScope(r.Context(), st, actor, reportID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		result, data, err := st.GetGeneratedReportContent(r.Context(), engagementID, reportID, reportRoot)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		filename := result.DocumentKind.FileBaseName() + "." + result.Format.FileExtension()
		h := w.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

// releaseReportBody is api/openapi.yaml's ReleaseReportInput, decoded for release. The whole body is
// optional -- release_notes is the only field it could ever carry, and a caller with nothing to say
// about this version skips the body entirely rather than send an empty JSON object.
type releaseReportBody struct {
	ReleaseNotes string `json:"release_notes"`
}

// releaseReportHandler backs POST /reports/{reportId}/release: docs/prd.md section 12.1, "gerar não
// é entregar." A report not yet ready gets the 409 api/openapi.yaml declares for this route.
func releaseReportHandler(st *store.Store, dispatcher webhook.Dispatcher, portalPublicURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		reportID := r.PathValue("reportId")
		engagementID, err := requireReportScope(r.Context(), st, actor, reportID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body releaseReportBody
		if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		userID := actor.UserID
		result, err := st.ReleaseGeneratedReport(r.Context(), engagementID, reportID, &userID, body.ReleaseNotes)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		// Task NOTIFICATIONS-3: unconditional, unlike the finding_published webhook's own severity
		// gate (publish.go) -- store.ReleaseGeneratedReport's own doc comment is explicit that every
		// successful release writes a notification row unconditionally, so this dispatches on every
		// successful release too, first or a re-release after withdrawal alike.
		dispatchReportReadyWebhook(r.Context(), st, dispatcher, engagementID, reportID, portalPublicURL)

		writeJSON(w, http.StatusOK, newGeneratedReportResponse(r.Context(), st, result))
	}
}

// dispatchReportReadyWebhook fires the outbound notification webhook (task NOTIFICATIONS-3) for a
// report_ready event -- see dispatchFindingPublishedWebhook's own doc comment (publish.go) for the
// background-goroutine, best-effort, "logged and audited, never propagated" contract this mirrors
// exactly, including running the engagement lookup its own engagement_code field needs inside the
// same detached goroutine, off releaseReportHandler's own response path.
func dispatchReportReadyWebhook(
	ctx context.Context, st *store.Store, dispatcher webhook.Dispatcher, engagementID, reportID, portalPublicURL string,
) {
	if dispatcher == nil {
		return
	}
	bg := context.WithoutCancel(ctx)
	go func() {
		eng, err := st.GetEngagement(bg, engagementID)
		if err != nil {
			slog.ErrorContext(bg, "webhook: resolve engagement for report_ready event",
				"engagement_id", engagementID, "report_id", reportID, "error", err)
			return
		}

		reportIDCopy := reportID
		event := webhook.Event{
			Type: webhook.TypeReportReady, EngagementCode: eng.Code,
			ReportID:   &reportIDCopy,
			OccurredAt: time.Now().UTC().Format(time.RFC3339),
			URL:        portalEngagementURL(portalPublicURL, engagementID),
		}
		if err := dispatcher.Dispatch(bg, event); err != nil {
			slog.ErrorContext(bg, "webhook: dispatch report_ready event failed",
				"engagement_id", engagementID, "report_id", reportID, "error", err)
			_, _ = st.RecordAuditEvent(bg, store.AuditEventInput{
				Surface: store.AuditSurfaceInternal, ActorKind: store.AuditActorSystem,
				Action: "notification.webhook_failed", SubjectType: "generated_report", SubjectID: reportID,
				EngagementID: &engagementID, EngagementCode: &eng.Code,
				Result: store.AuditResultFailure,
				Detail: map[string]any{"type": webhook.TypeReportReady},
			})
		}
	}()
}

// portalEngagementURL builds the client portal's own link to engagementID -- see portalFindingURL's
// own doc comment (publish.go) for the shape this mirrors and why an unconfigured
// portal.public_url degrades to "" rather than refusing to dispatch. A report_ready event links to
// the engagement page itself, not deep-linked to its own Reports tab: nothing in this ticket's
// scope touches the portal frontend, matching task NOTIFICATIONS-2's own identical boundary for its
// notification centre's own report links.
func portalEngagementURL(portalPublicURL, engagementID string) string {
	if portalPublicURL == "" {
		return ""
	}
	return portalPublicURL + "/engagement.html?" + url.Values{"id": {engagementID}}.Encode()
}

// withdrawReportHandler backs DELETE /reports/{reportId}/release: removes the artefact from the
// portal, keeping both the release and the withdrawal in the audit trail, docs/security.md section
// 13's own declared limit on what withdrawal can still control.
func withdrawReportHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		reportID := r.PathValue("reportId")
		engagementID, err := requireReportScope(r.Context(), st, actor, reportID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		userID := actor.UserID
		if _, err := st.WithdrawGeneratedReport(r.Context(), engagementID, reportID, &userID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}
