package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/report"
	"github.com/mentesan/peart/internal/store"
)

// RegisterReportRoutes registers task 7.4's two routes: submit a generation job and poll its state.
// Both are Authenticated(): generating a report is part of the same "achados... nos engajamentos aos
// quais está vinculado" grant every other engagement-scoped route already relies on.
//
// List (GET .../reports), release, download and delete are in api/openapi.yaml but out of this
// task's scope, which names only making generation itself asynchronous and consultable; each is its
// own task -- 7.5's delivery manifest in particular is what release and download actually need.
func RegisterReportRoutes(r *Router, st *store.Store, q *report.Queue) {
	r.HandleFunc("POST /engagements/{engagementId}/reports", Authenticated(), submitReportHandler(st, q))
	r.HandleFunc("GET /reports/{reportId}", Authenticated(), getReportHandler(st))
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
	ID           string   `json:"id"`
	EngagementID string   `json:"engagement_id"`
	ProfileID    *string  `json:"profile_id"`
	ProfileName  string   `json:"profile_name"`
	Format       string   `json:"format"`
	Locale       string   `json:"locale"`
	Status       string   `json:"status"`
	SizeBytes    *int64   `json:"size_bytes"`
	SHA256       *string  `json:"sha256"`
	RevisionIDs  []string `json:"revision_ids"`
	GeneratedBy  *string  `json:"generated_by"`
	GeneratedAt  string   `json:"generated_at"`
	ReleasedAt   *string  `json:"released_at"`
	ReleasedBy   *string  `json:"released_by"`
	Error        string   `json:"error"`
}

func newGeneratedReportResponse(r store.GeneratedReport) generatedReportResponse {
	return generatedReportResponse{
		ID: r.ID, EngagementID: r.EngagementID, ProfileID: r.ProfileID, ProfileName: r.ProfileName,
		Format: string(r.Format), Locale: r.Locale, Status: string(r.Status),
		SizeBytes: r.SizeBytes, SHA256: r.SHA256,
		// Always empty until task 7.5's delivery manifest (generated_report_revision) exists; this
		// route never writes that table.
		RevisionIDs: []string{},
		GeneratedBy: r.GeneratedBy, GeneratedAt: r.GeneratedAt,
		ReleasedAt: r.ReleasedAt, ReleasedBy: r.ReleasedBy, Error: r.Error,
	}
}

// submitReportRequestBody is POST .../reports' request shape: profile_id and format are required,
// locale is optional and falls back to the engagement's own ReportLocale.
type submitReportRequestBody struct {
	ProfileID string `json:"profile_id"`
	Format    string `json:"format"`
	Locale    string `json:"locale"`
}

func submitReportHandler(st *store.Store, q *report.Queue) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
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
		if len(fields) > 0 {
			WriteProblem(w, ValidationFailed("invalid request body", fields))
			return
		}

		locale := body.Locale
		if locale == "" {
			locale = engagement.ReportLocale
		}

		userID := actor.UserID
		result, err := q.Submit(r.Context(), engagementID, body.ProfileID, format, locale, &userID)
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

		writeJSON(w, http.StatusAccepted, newGeneratedReportResponse(result))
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

		writeJSON(w, http.StatusOK, newGeneratedReportResponse(result))
	}
}
