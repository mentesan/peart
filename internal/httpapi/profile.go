// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// RegisterReportProfileRoutes registers report profile management, task 9.12. Listing is
// Authenticated(): any pentester needs to read the installation's profiles to pick a profile_id
// when submitting a report (POST /engagements/{id}/reports). Create, update and delete are
// AdminOnly(): a report profile is shared configuration across every engagement in the
// installation, the same "installation-wide, not per-engagement" territory user and client logo
// management already occupy in admin.go, not a pentester's own editorial work. Setting a finding's
// field overrides is Authenticated() instead, scoped through requireFinding exactly like
// PATCH /findings/{id}: it customises one finding within one engagement a pentester already has
// access to, ordinary report-preparation work, not installation configuration.
func RegisterReportProfileRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /report-profiles", Authenticated(), listReportProfilesHandler(st))
	r.HandleFunc("POST /report-profiles", AdminOnly(), createReportProfileHandler(st))
	r.HandleFunc("PATCH /report-profiles/{profileId}", AdminOnly(), updateReportProfileHandler(st))
	r.HandleFunc("DELETE /report-profiles/{profileId}", AdminOnly(), deleteReportProfileHandler(st))
	r.HandleFunc("PUT /report-profiles/{profileId}/overrides/{findingId}",
		Authenticated(), setReportProfileOverridesHandler(st))
}

// ---------------------------------------------------------------------------------------------
// Response and request shapes
// ---------------------------------------------------------------------------------------------

// reportProfileSectionResponse is one entry of api/openapi.yaml's ReportProfile.sections.
type reportProfileSectionResponse struct {
	Key      string `json:"key"`
	Enabled  bool   `json:"enabled"`
	Position int    `json:"position"`
}

// reportProfileResponse is api/openapi.yaml's ReportProfile schema.
type reportProfileResponse struct {
	ID                   string                         `json:"id"`
	Slug                 string                         `json:"slug"`
	Name                 string                         `json:"name"`
	IsBuiltin            bool                           `json:"is_builtin"`
	ChainMode            string                         `json:"chain_mode"`
	CoverageDetail       string                         `json:"coverage_detail"`
	Locale               *string                        `json:"locale"`
	WatermarkText        string                         `json:"watermark_text"`
	ConfidentialityLabel string                         `json:"confidentiality_label"`
	Sections             []reportProfileSectionResponse `json:"sections"`
	Fields               map[string]bool                `json:"fields"`
}

// newReportProfileResponse composes p with its own sections and fields, two extra reads
// GetReportProfile/CreateReportProfile/UpdateReportProfile do not carry themselves: those methods
// return only the report_profile row, the same layering finding.go's own newFindingResponse
// already uses for a response that reaches across more than one table.
func newReportProfileResponse(
	w http.ResponseWriter, r *http.Request, st *store.Store, p store.ReportProfile,
) (reportProfileResponse, bool) {
	sections, err := st.ListReportProfileSections(r.Context(), p.ID)
	if err != nil {
		WriteProblem(w, InternalError(r.Context(), err))
		return reportProfileResponse{}, false
	}
	fields, err := st.ListReportProfileFields(r.Context(), p.ID)
	if err != nil {
		WriteProblem(w, InternalError(r.Context(), err))
		return reportProfileResponse{}, false
	}

	sectionItems := make([]reportProfileSectionResponse, len(sections))
	for i, sec := range sections {
		sectionItems[i] = reportProfileSectionResponse{Key: sec.SectionKey, Enabled: sec.Enabled, Position: sec.Position}
	}

	return reportProfileResponse{
		ID: p.ID, Slug: p.Slug, Name: p.Name, IsBuiltin: p.IsBuiltin,
		ChainMode: string(p.ChainMode), CoverageDetail: string(p.CoverageDetail), Locale: p.Locale,
		WatermarkText: p.WatermarkText, ConfidentialityLabel: p.ConfidentialityLabel,
		Sections: sectionItems, Fields: fields,
	}, true
}

// reportProfileSectionBody is one entry of ReportProfileInput.sections in the request body.
type reportProfileSectionBody struct {
	Key      string `json:"key"`
	Enabled  bool   `json:"enabled"`
	Position int    `json:"position"`
}

// reportProfileBody is api/openapi.yaml's ReportProfileInput schema.
type reportProfileBody struct {
	Name                 string                     `json:"name"`
	ChainMode            string                     `json:"chain_mode"`
	CoverageDetail       string                     `json:"coverage_detail"`
	Locale               *string                    `json:"locale"`
	WatermarkText        string                     `json:"watermark_text"`
	ConfidentialityLabel string                     `json:"confidentiality_label"`
	Sections             []reportProfileSectionBody `json:"sections"`
	Fields               map[string]bool            `json:"fields"`
}

// optionalReportProfileSectionKeys mirrors internal/report/model.go's own optionalSectionKeys:
// the mandatory sections (docs/prd.md section 11, "Obrigatórias") are never toggled through a
// profile at all, so a key outside this set is not a section report_profile_section may name. Kept
// as its own literal set rather than exported from internal/report to avoid a new dependency of
// that package's own internals on this one; internal/report/model.go's comment on
// optionalSectionKeys already documents that validating this vocabulary is a route's job, not
// its own.
var optionalReportProfileSectionKeys = map[string]bool{
	"attack_chains": true, "strategic_recommendations": true, "remediation_matrix": true,
	"coverage_annex": true, "technical_attachments": true, "glossary": true, "residual_risks": true,
}

// reportProfileFieldKeys is every field_key internal/report/model.go's findingVisibility and
// internal/portal/read.go's own equivalent actually gate behind domain.FieldVisibility -- the
// core content fields (title, description, and the rest) are never profile-gated at all, so they
// have no key here.
var reportProfileFieldKeys = map[string]bool{
	"severity_adjusted": true, "severity_adjust_reason": true, "cvss_vector": true, "cvss_score": true,
	"references_note": true, "defense_note": true, "deepening_impact": true, "chain_note": true, "remediation_due_on": true,
	"mappings": true, "disposition": true, "disposition_reason": true,
}

func (b reportProfileBody) toInput() (store.ReportProfileInput, []FieldError) {
	var errs []FieldError

	in := store.ReportProfileInput{
		Name: b.Name, Locale: b.Locale, WatermarkText: b.WatermarkText, ConfidentialityLabel: b.ConfidentialityLabel,
		Fields: map[string]bool{},
	}

	if b.Name == "" {
		errs = append(errs, FieldError{Field: "name", Code: "required", Message: "name is required"})
	}

	if b.ChainMode != "" {
		if m, err := domain.ParseChainMode(b.ChainMode); err != nil {
			errs = append(errs, FieldError{
				Field: "chain_mode", Code: "invalid", Message: "chain_mode is not a recognized value",
			})
		} else {
			in.ChainMode = m
		}
	}
	if b.CoverageDetail != "" {
		if d, err := domain.ParseCoverageDetail(b.CoverageDetail); err != nil {
			errs = append(errs, FieldError{
				Field: "coverage_detail", Code: "invalid", Message: "coverage_detail is not a recognized value",
			})
		} else {
			in.CoverageDetail = d
		}
	}

	for _, sec := range b.Sections {
		if !optionalReportProfileSectionKeys[sec.Key] {
			errs = append(errs, FieldError{Field: "sections", Code: "invalid", Message: "unknown section key: " + sec.Key})
			continue
		}
		in.Sections = append(in.Sections,
			store.ReportProfileSection{SectionKey: sec.Key, Enabled: sec.Enabled, Position: sec.Position})
	}
	for key, enabled := range b.Fields {
		if !reportProfileFieldKeys[key] {
			errs = append(errs, FieldError{Field: "fields", Code: "invalid", Message: "unknown field key: " + key})
			continue
		}
		in.Fields[key] = enabled
	}

	return in, errs
}

// ---------------------------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------------------------

func listReportProfilesHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		profiles, err := st.ListReportProfiles(r.Context())
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		items := make([]reportProfileResponse, 0, len(profiles))
		for _, p := range profiles {
			resp, ok := newReportProfileResponse(w, r, st, p)
			if !ok {
				return
			}
			items = append(items, resp)
		}
		writeJSON(w, http.StatusOK, items)
	}
}

func createReportProfileHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body reportProfileBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		in, errs := body.toInput()
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		p, err := st.CreateReportProfile(r.Context(), in)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		resp, ok := newReportProfileResponse(w, r, st, p)
		if !ok {
			return
		}
		writeJSON(w, http.StatusCreated, resp)
	}
}

func updateReportProfileHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body reportProfileBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		in, errs := body.toInput()
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		p, err := st.UpdateReportProfile(r.Context(), r.PathValue("profileId"), in)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		resp, ok := newReportProfileResponse(w, r, st, p)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func deleteReportProfileHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		if err := st.DeleteReportProfile(r.Context(), r.PathValue("profileId")); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func setReportProfileOverridesHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		findingID := r.PathValue("findingId")
		if _, err := requireFinding(r.Context(), st, actor, findingID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		profileID := r.PathValue("profileId")
		if _, err := st.GetReportProfile(r.Context(), profileID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var overrides map[string]bool
		if err := decodeJSON(r, &overrides); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		var errs []FieldError
		for key := range overrides {
			if !reportProfileFieldKeys[key] {
				errs = append(errs, FieldError{Field: key, Code: "invalid", Message: "unknown field key: " + key})
			}
		}
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		if err := st.SetReportProfileFieldOverrides(r.Context(), profileID, findingID, overrides); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}
