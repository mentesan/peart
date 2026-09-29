// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/mentesan/peart/internal/store"
)

// RegisterReadRoutes registers every read-only route beyond /auth against authSvc (for
// RequireSession) and readSvc: api/openapi-portal.yaml's engagement, finding and report listing
// and detail routes. Every one of them is Authenticated() and wrapped in RequireSession -- there is
// no route in this file a request without a valid session can reach.
func RegisterReadRoutes(r *Router, authSvc *AuthService, readSvc *ReadService) {
	wrap := RequireSession(authSvc)

	r.Handle("GET /engagements", Authenticated(), wrap(listEngagementsHandler(readSvc)))
	r.Handle("GET /engagements/{engagementId}", Authenticated(), wrap(getEngagementHandler(readSvc)))
	r.Handle("GET /engagements/{engagementId}/findings", Authenticated(), wrap(listFindingsHandler(readSvc)))
	r.Handle("GET /findings/{findingId}", Authenticated(), wrap(getFindingHandler(readSvc)))
	r.Handle("GET /engagements/{engagementId}/reports", Authenticated(), wrap(listReportsHandler(readSvc)))
	r.Handle("GET /notifications", Authenticated(), wrap(listNotificationsHandler(readSvc)))
}

// ---------------------------------------------------------------------------------------------
// Engagements
// ---------------------------------------------------------------------------------------------

type portalAssetResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type portalEngagementResponse struct {
	ID              string                `json:"id"`
	Code            string                `json:"code"`
	Title           string                `json:"title"`
	StartsOn        *string               `json:"starts_on"`
	EndsOn          *string               `json:"ends_on"`
	TestWindowStart *string               `json:"test_window_start"`
	TestWindowEnd   *string               `json:"test_window_end"`
	Timezone        string                `json:"timezone"`
	ScopeText       string                `json:"scope_text"`
	MethodologyText string                `json:"methodology_text"`
	Assets          []portalAssetResponse `json:"assets"`
	FindingCounts   map[string]int        `json:"finding_counts"`
}

func newPortalEngagementResponse(e PortalEngagement) portalEngagementResponse {
	assets := make([]portalAssetResponse, len(e.Assets))
	for i, a := range e.Assets {
		assets[i] = portalAssetResponse(a)
	}
	counts := e.FindingCounts
	if counts == nil {
		counts = map[string]int{}
	}
	return portalEngagementResponse{
		ID: e.ID, Code: e.Code, Title: e.Title,
		StartsOn: e.StartsOn, EndsOn: e.EndsOn,
		TestWindowStart: e.TestWindowStart, TestWindowEnd: e.TestWindowEnd,
		Timezone: e.Timezone, ScopeText: e.ScopeText, MethodologyText: e.MethodologyText,
		Assets: assets, FindingCounts: counts,
	}
}

func listEngagementsHandler(readSvc *ReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _ := ActorFromContext(r.Context())
		engagements, err := readSvc.ListEngagements(r.Context(), actor)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		out := make([]portalEngagementResponse, len(engagements))
		for i, e := range engagements {
			out[i] = newPortalEngagementResponse(e)
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func getEngagementHandler(readSvc *ReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _ := ActorFromContext(r.Context())
		e, err := readSvc.GetEngagement(r.Context(), actor, r.PathValue("engagementId"))
		if err != nil {
			writePortalReadError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, newPortalEngagementResponse(e))
	}
}

// writePortalReadError maps a ReadService error to the Problem a handler in this file returns.
// store.ErrNotFound is the only sentinel any of them ever produce, for a resource genuinely
// missing or belonging to another client, indistinguishably; docs/ux-flows.md section 9's own
// error rule -- "não encontrado, nunca proibido" -- means there is no separate Forbidden branch to
// add here even for the cross-client case.
func writePortalReadError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		WriteProblem(w, NotFound("no such resource"))
		return
	}
	WriteProblem(w, InternalError(r.Context(), err))
}

// ---------------------------------------------------------------------------------------------
// Findings
// ---------------------------------------------------------------------------------------------

type portalMappingResponse struct {
	Taxonomy string `json:"taxonomy"`
	Code     string `json:"code"`
	Label    string `json:"label"`
}

type portalEvidenceRefResponse struct {
	RenditionID string `json:"rendition_id"`
	Kind        string `json:"kind"`
	Caption     string `json:"caption"`
	Position    int    `json:"position"`
}

func newPortalEvidenceRefResponses(refs []PortalEvidenceRef) []portalEvidenceRefResponse {
	out := make([]portalEvidenceRefResponse, len(refs))
	for i, e := range refs {
		out[i] = portalEvidenceRefResponse(e)
	}
	return out
}

type portalRetestResponse struct {
	PerformedOn string                      `json:"performed_on"`
	Result      string                      `json:"result"`
	Notes       string                      `json:"notes"`
	Evidence    []portalEvidenceRefResponse `json:"evidence"`
}

type portalFindingSummaryResponse struct {
	ID                 string  `json:"id"`
	EngagementID       string  `json:"engagement_id"`
	DisplayID          string  `json:"display_id"`
	AssetID            string  `json:"asset_id"`
	Title              string  `json:"title"`
	Class              string  `json:"class"`
	Severity           string  `json:"severity"`
	SeverityAdjusted   *string `json:"severity_adjusted"`
	VerificationStatus string  `json:"verification_status"`
	Disposition        string  `json:"disposition"`
	RemediationDueOn   *string `json:"remediation_due_on"`
	UnderRevision      bool    `json:"under_revision"`
	PublishedAt        string  `json:"published_at"`
}

func newPortalFindingSummaryResponse(s PortalFindingSummary) portalFindingSummaryResponse {
	return portalFindingSummaryResponse(s)
}

type listFindingsResponse struct {
	Items      []portalFindingSummaryResponse `json:"items"`
	NextCursor *string                        `json:"next_cursor"`
}

const (
	findingsDefaultLimit = 50
	findingsMaxLimit     = 200
)

// parseLimit reads the limit query parameter, defaulting and clamping exactly as
// api/openapi-portal.yaml declares for GET /engagements/{engagementId}/findings ([1, 200], default
// 50). An unparsable value falls back to the default rather than failing the request: this
// parameter only ever narrows a result the caller is otherwise fully entitled to see.
func parseLimit(r *http.Request) int {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return findingsDefaultLimit
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return findingsDefaultLimit
	}
	if n > findingsMaxLimit {
		return findingsMaxLimit
	}
	return n
}

// listFindingsHandler is GET /engagements/{engagementId}/findings. ReadService.ListFindings does
// not paginate at the query layer yet (its own doc comment: "a deliberate, reported
// simplification"), so limit is honoured by truncating the full, already-scoped result in Go, and
// next_cursor is always null -- a caller cannot page past the first `limit` items today. This
// carries the existing, already-reported gap into the HTTP layer rather than silently resolving or
// hiding it; building real cursor pagination for this route is future work, not this task's.
func listFindingsHandler(readSvc *ReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _ := ActorFromContext(r.Context())
		filter := FindingFilter{
			Severity:           r.URL.Query()["severity"],
			Class:              r.URL.Query().Get("class"),
			VerificationStatus: r.URL.Query().Get("verification_status"),
		}
		summaries, err := readSvc.ListFindings(r.Context(), actor, r.PathValue("engagementId"), filter)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		limit := parseLimit(r)
		if len(summaries) > limit {
			summaries = summaries[:limit]
		}
		items := make([]portalFindingSummaryResponse, len(summaries))
		for i, s := range summaries {
			items[i] = newPortalFindingSummaryResponse(s)
		}
		writeJSON(w, http.StatusOK, listFindingsResponse{Items: items, NextCursor: nil})
	}
}

type portalFindingResponse struct {
	portalFindingSummaryResponse
	SeverityAdjustReason string                      `json:"severity_adjust_reason"`
	CVSSVector           *string                     `json:"cvss_vector"`
	CVSSScore            *float64                    `json:"cvss_score"`
	DispositionReason    string                      `json:"disposition_reason"`
	ExecutiveSummary     string                      `json:"executive_summary"`
	TechnicalDescription string                      `json:"technical_description"`
	Recommendation       string                      `json:"recommendation"`
	Risk                 string                      `json:"risk"`
	ReferencesNote       string                      `json:"references_note"`
	DefenseNote          string                      `json:"defense_note"`
	DeepeningImpact      string                      `json:"deepening_impact"`
	ChainNote            string                      `json:"chain_note"`
	Mappings             []portalMappingResponse     `json:"mappings"`
	Evidence             []portalEvidenceRefResponse `json:"evidence"`
	Retests              []portalRetestResponse      `json:"retests"`
	RevisionNumber       int                         `json:"revision_number"`
}

func newPortalFindingResponse(f PortalFinding) portalFindingResponse {
	mappings := make([]portalMappingResponse, len(f.Mappings))
	for i, m := range f.Mappings {
		mappings[i] = portalMappingResponse(m)
	}
	retests := make([]portalRetestResponse, len(f.Retests))
	for i, rt := range f.Retests {
		retests[i] = portalRetestResponse{
			PerformedOn: rt.PerformedOn, Result: rt.Result, Notes: rt.Notes,
			Evidence: newPortalEvidenceRefResponses(rt.Evidence),
		}
	}
	return portalFindingResponse{
		portalFindingSummaryResponse: newPortalFindingSummaryResponse(f.PortalFindingSummary),
		SeverityAdjustReason:         f.SeverityAdjustReason,
		CVSSVector:                   f.CVSSVector,
		CVSSScore:                    f.CVSSScore,
		DispositionReason:            f.DispositionReason,
		ExecutiveSummary:             f.ExecutiveSummary,
		TechnicalDescription:         f.TechnicalDescription,
		Recommendation:               f.Recommendation,
		Risk:                         f.Risk,
		ReferencesNote:               f.ReferencesNote,
		DefenseNote:                  f.DefenseNote,
		DeepeningImpact:              f.DeepeningImpact,
		ChainNote:                    f.ChainNote,
		Mappings:                     mappings,
		Evidence:                     newPortalEvidenceRefResponses(f.Evidence),
		Retests:                      retests,
		RevisionNumber:               f.RevisionNumber,
	}
}

func getFindingHandler(readSvc *ReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _ := ActorFromContext(r.Context())
		f, err := readSvc.GetFinding(r.Context(), actor, r.PathValue("findingId"))
		if err != nil {
			writePortalReadError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, newPortalFindingResponse(f))
	}
}

// ---------------------------------------------------------------------------------------------
// Reports
// ---------------------------------------------------------------------------------------------

type portalReportResponse struct {
	ID     string `json:"id"`
	Format string `json:"format"`
	// DocumentKind is what this document is, as opposed to how it is encoded: two of them arrive as
	// PDFs and nothing else on this screen tells the engagement's report from the retest summary.
	// summary_of_report_id stays out of the portal on purpose -- the client sees what the document
	// prints, never the link the system keeps.
	DocumentKind string `json:"document_kind"`
	Locale       string `json:"locale"`
	SizeBytes    int64  `json:"size_bytes"`
	SHA256       string `json:"sha256"`
	GeneratedAt  string `json:"generated_at"`
	// Signed, SignedProvider and SignedAt are task REPORT-SIGNED-IMPORT item 4's own highlight: the
	// front end shows the "assinado digitalmente" seal only when Signed is true, with
	// SignedProvider/SignedAt beside it. SHA256/SizeBytes above already name the signed artefact in
	// that case (ReadService.ListReports' own doc comment).
	Signed         bool   `json:"signed"`
	SignedProvider string `json:"signed_provider"`
	SignedAt       string `json:"signed_at"`
}

func listReportsHandler(readSvc *ReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _ := ActorFromContext(r.Context())
		reports, err := readSvc.ListReports(r.Context(), actor, r.PathValue("engagementId"))
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		out := make([]portalReportResponse, len(reports))
		for i, rep := range reports {
			out[i] = portalReportResponse{
				ID: rep.ID, Format: rep.Format, DocumentKind: rep.DocumentKind, Locale: rep.Locale,
				SizeBytes: rep.SizeBytes, SHA256: rep.SHA256, GeneratedAt: rep.GeneratedAt,
				Signed: rep.Signed, SignedProvider: rep.SignedProvider, SignedAt: rep.SignedAt,
			}
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// ---------------------------------------------------------------------------------------------
// Notifications (task NOTIFICATIONS-2)
// ---------------------------------------------------------------------------------------------

// portalNotificationResponse is api/openapi-portal.yaml's PortalNotification schema. Field order
// mirrors ReadService.PortalNotification exactly, the same reason newPortalNotificationResponse
// can convert directly between the two rather than naming every field again.
type portalNotificationResponse struct {
	ID           string  `json:"id"`
	Type         string  `json:"type"`
	EngagementID string  `json:"engagement_id"`
	Code         string  `json:"code"`
	SubjectID    string  `json:"subject_id"`
	DisplayID    *string `json:"display_id"`
	Severity     *string `json:"severity"`
	OccurredAt   string  `json:"occurred_at"`
}

func newPortalNotificationResponse(n PortalNotification) portalNotificationResponse {
	return portalNotificationResponse(n)
}

func listNotificationsHandler(readSvc *ReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _ := ActorFromContext(r.Context())
		notifications, err := readSvc.ListNotifications(r.Context(), actor)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		out := make([]portalNotificationResponse, len(notifications))
		for i, n := range notifications {
			out[i] = newPortalNotificationResponse(n)
		}
		writeJSON(w, http.StatusOK, out)
	}
}
