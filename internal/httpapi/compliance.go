// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"strings"

	"github.com/mentesan/peart/internal/compliance"
	"github.com/mentesan/peart/internal/store"
)

// RegisterComplianceRoutes registers task COMPLIANCE-OVERRIDE-CHECKPOINT's own routes: reading and
// curating a finding's compliance-control overrides (the normal editor's own Mappings card, editable
// any time, not a release-only special editor), and the release checkpoint's own read-only review of
// every finding a report's manifest covers. All Authenticated(): curating a finding's own compliance
// mapping is part of the same "achados... nos engajamentos aos quais está vinculado" grant every
// other engagement-scoped finding route already relies on (RegisterFindingRoutes' own doc comment),
// and the review route reuses requireReportScope (reports.go) for the identical reasoning applied to
// a report instead of a finding.
//
// GET/PUT /engagements/{engagementId}/compliance-frameworks (task SELECTION-1) are the same
// Authenticated() stance as every other engagement-scoped route that is not itself a management
// action restricted to admins (requireEngagement below draws the actual line: a pentester sees and
// sets this only for an engagement they are a member of). This is deliberately foundation only --
// nothing here reads engagement_compliance_framework except this file's own handlers, and neither
// derives from nor feeds internal/report: an engagement with LGPD enabled renders a report identical
// to one without, until a future task wires DerivePrivacyNexuses into the report path.
func RegisterComplianceRoutes(r *Router, st *store.Store) {
	r.HandleFunc(
		"GET /engagements/{engagementId}/compliance-frameworks",
		Authenticated(), getEngagementComplianceFrameworksHandler(st))
	r.HandleFunc(
		"PUT /engagements/{engagementId}/compliance-frameworks",
		Authenticated(), setEngagementComplianceFrameworksHandler(st))
	r.HandleFunc(
		"GET /findings/{findingId}/compliance-controls", Authenticated(), getFindingComplianceControlsHandler(st))
	r.HandleFunc(
		"PUT /findings/{findingId}/compliance-overrides", Authenticated(), upsertComplianceOverrideHandler(st))
	r.HandleFunc(
		"DELETE /findings/{findingId}/compliance-overrides/{overrideId}",
		Authenticated(), removeComplianceOverrideHandler(st))
	r.HandleFunc("GET /reports/{reportId}/compliance-review", Authenticated(), complianceReviewHandler(st))
}

// ---------------------------------------------------------------------------------------------
// Engagement compliance-framework selection (task SELECTION-1)
// ---------------------------------------------------------------------------------------------

// optInComplianceFrameworks is the closed set PUT /engagements/{id}/compliance-frameworks accepts in
// its own request body, api/openapi.yaml's EngagementComplianceFrameworksInput.frameworks enum: only
// compliance.FrameworkLGPD and compliance.FrameworkGDPR. compliance.FrameworkNIST80053 is
// deliberately absent -- NIST is the installation's own always-on baseline, never a per-engagement
// toggle, store.GetEnabledComplianceFrameworks' own doc comment explains why -- so naming it here
// fails validation with its own distinct message, not the generic "not a recognized value" every
// other unknown value gets. Mirrors validComplianceFrameworks (above, PUT
// /findings/{id}/compliance-overrides' own accepted set) in shape, kept separate on purpose: the two
// routes validate different things (a NIST control override vs. an engagement's own privacy-law
// opt-in) and would only ever coincidentally share a set today.
var optInComplianceFrameworks = map[string]bool{
	compliance.FrameworkLGPD: true,
	compliance.FrameworkGDPR: true,
}

// engagementComplianceFrameworksResponse is api/openapi.yaml's EngagementComplianceFrameworks
// schema: the engagement's own full enabled set, NIST included, exactly what
// store.GetEnabledComplianceFrameworks itself returns.
type engagementComplianceFrameworksResponse struct {
	Frameworks []string `json:"frameworks"`
}

func getEngagementComplianceFrameworksHandler(st *store.Store) http.HandlerFunc {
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

		frameworks, err := st.GetEnabledComplianceFrameworks(r.Context(), engagementID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, engagementComplianceFrameworksResponse{Frameworks: frameworks})
	}
}

// setEngagementComplianceFrameworksBody is api/openapi.yaml's
// EngagementComplianceFrameworksInput, decoded for PUT /engagements/{id}/compliance-frameworks:
// Frameworks is the desired opt-in set, LGPD/GDPR only -- never NIST, never the full enabled set
// GET's own response carries, since NIST is not this route's to toggle.
type setEngagementComplianceFrameworksBody struct {
	Frameworks []string `json:"frameworks"`
}

// validate applies the same "reject in validation, not as an opaque store error or a 500 constraint
// violation" treatment complianceOverrideBody.validate already gives PUT
// /findings/{id}/compliance-overrides: compliance.FrameworkNIST80053 gets its own message (it is a
// recognized value, just not a togglable one here), anything else outside optInComplianceFrameworks
// gets the generic one.
func (b setEngagementComplianceFrameworksBody) validate() []FieldError {
	for _, f := range b.Frameworks {
		if f == compliance.FrameworkNIST80053 {
			return []FieldError{{
				Field: "frameworks", Code: "invalid",
				Message: "NIST-800-53 is always enabled and cannot be toggled",
			}}
		}
		if !optInComplianceFrameworks[f] {
			return []FieldError{{
				Field: "frameworks", Code: "invalid",
				Message: "frameworks may only name LGPD or GDPR",
			}}
		}
	}
	return nil
}

func setEngagementComplianceFrameworksHandler(st *store.Store) http.HandlerFunc {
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

		var body setEngagementComplianceFrameworksBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		if errs := body.validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		if err := st.SetEngagementComplianceFrameworks(r.Context(), engagementID, body.Frameworks); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		frameworks, err := st.GetEnabledComplianceFrameworks(r.Context(), engagementID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, engagementComplianceFrameworksResponse{Frameworks: frameworks})
	}
}

// ---------------------------------------------------------------------------------------------
// Response shapes
// ---------------------------------------------------------------------------------------------

// composedControlResponse is api/openapi.yaml's ComposedControl schema: one control in a finding's
// own final, curation-aware view, exactly compliance.ComposedControl's own fields.
type composedControlResponse struct {
	Framework  string `json:"framework"`
	ControlID  string `json:"control_id"`
	Relation   string `json:"relation"`
	Confidence string `json:"confidence"`
	Condition  string `json:"condition"`
	Curated    bool   `json:"curated"`
}

func newComposedControlsResponse(controls []compliance.ComposedControl) []composedControlResponse {
	out := make([]composedControlResponse, 0, len(controls))
	for _, c := range controls {
		out = append(out, composedControlResponse{
			Framework: c.Framework, ControlID: c.ControlID, Relation: c.Relation,
			Confidence: c.Confidence, Condition: c.Condition, Curated: c.Curated,
		})
	}
	return out
}

// complianceOverrideResponse is api/openapi.yaml's ComplianceControlOverride schema: one curated row
// exactly as stored, Relation/Confidence nil for an OpRemove row the same way store.
// ComplianceControlOverride itself carries them.
type complianceOverrideResponse struct {
	ID         string  `json:"id"`
	Framework  string  `json:"framework"`
	Control    string  `json:"control"`
	Op         string  `json:"op"`
	Relation   *string `json:"relation"`
	Confidence *string `json:"confidence"`
	Condition  string  `json:"condition"`
	CreatedBy  *string `json:"created_by"`
	CreatedAt  string  `json:"created_at"`
}

func newComplianceOverrideResponse(o store.ComplianceControlOverride) complianceOverrideResponse {
	return complianceOverrideResponse{
		ID: o.ID, Framework: o.Framework, Control: o.Control, Op: string(o.Op),
		Relation: o.Relation, Confidence: o.Confidence, Condition: o.Condition,
		CreatedBy: o.CreatedBy, CreatedAt: o.CreatedAt,
	}
}

// findingComplianceControlsResponse is GET/PUT's own shared response body: Controls is the final,
// composed view the Mappings card renders (derived plus curation applied); Overrides is the raw
// curated rows behind it, each carrying its own id so the editor can target a DELETE at exactly one
// of them -- Controls alone cannot do that, since an add/refine override and the derived control it
// touches collapse into a single composed entry.
type findingComplianceControlsResponse struct {
	Controls  []composedControlResponse    `json:"controls"`
	Overrides []complianceOverrideResponse `json:"overrides"`
}

func newFindingComplianceControlsResponse(
	controls []compliance.ComposedControl, overrides []store.ComplianceControlOverride,
) findingComplianceControlsResponse {
	overrideResponses := make([]complianceOverrideResponse, 0, len(overrides))
	for _, o := range overrides {
		overrideResponses = append(overrideResponses, newComplianceOverrideResponse(o))
	}
	return findingComplianceControlsResponse{
		Controls: newComposedControlsResponse(controls), Overrides: overrideResponses,
	}
}

// ---------------------------------------------------------------------------------------------
// GET /findings/{findingId}/compliance-controls
// ---------------------------------------------------------------------------------------------

func getFindingComplianceControlsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		findingID := r.PathValue("findingId")
		f, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		controls, err := st.ComposedNISTControls(r.Context(), f.EngagementID, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		overrides, err := st.ListComplianceControlOverrides(r.Context(), f.EngagementID, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newFindingComplianceControlsResponse(controls, overrides))
	}
}

// ---------------------------------------------------------------------------------------------
// PUT /findings/{findingId}/compliance-overrides
// ---------------------------------------------------------------------------------------------

// validComplianceFrameworks is the closed set of framework identifiers this route accepts today,
// api/openapi.yaml's own ComplianceOverrideInput.framework enum: only compliance.FrameworkNIST80053
// has real data (task COMPLIANCE-OVERRIDE-CHECKPOINT's own "ainda só dados de NIST"), even though
// storage and composition are already framework-generic. A future ISO/LGPD/CIS slice adds its own
// framework constant here and to this set, never a change to the validation shape itself.
var validComplianceFrameworks = map[string]bool{compliance.FrameworkNIST80053: true}

var validComplianceOps = map[string]bool{
	string(compliance.OpAdd): true, string(compliance.OpRemove): true, string(compliance.OpRefine): true,
}

// validComplianceRelations and validComplianceConfidences mirror the shipped NIST crosswalk's own
// closed sets (internal/compliance/nist_test.go's validRelations/validConfidences), the same
// vocabulary an override's own Relation/Confidence must speak to compose sensibly against a derived
// control.
var (
	validComplianceRelations   = map[string]bool{"mitigates": true, "supports": true}
	validComplianceConfidences = map[string]bool{"high": true, "conditional": true}
)

// complianceOverrideBody is api/openapi.yaml's ComplianceOverrideInput, decoded for
// PUT /findings/{findingId}/compliance-overrides.
type complianceOverrideBody struct {
	Framework  string `json:"framework"`
	Control    string `json:"control"`
	Op         string `json:"op"`
	Relation   string `json:"relation"`
	Confidence string `json:"confidence"`
	Condition  string `json:"condition"`
}

// nistControlIDExamples are the ids the refusal below shows, and they are a variable rather than
// literal text inside the sentence so a test can hold each one against
// compliance.NISTControlIDPattern. A refusal that teaches a shape the rule does not accept is worse
// than one that teaches nothing, which is the defect the old message had in its own way: it named
// what was wrong and never what would be right, so the second attempt was guesswork.
var nistControlIDExamples = []string{"AC-3", "SI-10(6)", "IA-2(8)"}

// malformedControlMessage is what a specialist who typed something else reads. It carries the shape
// in prose as well as by example, because the two fail differently: prose alone leaves someone
// wondering whether the parentheses are literal, and examples alone leave them guessing how many
// digits are allowed. Empty gets its own sentence, since forgetting the field and writing the
// framework name into it are different mistakes and a single text served neither.
//
// English, like the hundred other FieldError messages in this repository. Translating this one
// alone would read worse than the inconsistency it fixed, and the language is a decision of its own.
func malformedControlMessage() string {
	return "control must be a NIST 800-53 control id: two uppercase letters, a dash, digits, and an" +
		" optional enhancement in parentheses (" + strings.Join(nistControlIDExamples, ", ") + ")"
}

// validate applies the same shape migrations/0022's own CHECK constraint enforces, but rejected here
// in validation rather than surfaced as an opaque 500 from a constraint violation -- validateMappings
// (finding.go) gives finding_mapping.taxonomy the identical treatment.
func (b complianceOverrideBody) validate() []FieldError {
	var errs []FieldError
	if !validComplianceFrameworks[b.Framework] {
		errs = append(errs, FieldError{
			Field: "framework", Code: "invalid", Message: "framework is not a recognized value",
		})
	}
	if b.Control == "" {
		errs = append(errs, FieldError{Field: "control", Code: "invalid", Message: "control is required"})
	} else if !compliance.NISTControlIDPattern.MatchString(b.Control) {
		errs = append(errs, FieldError{Field: "control", Code: "invalid", Message: malformedControlMessage()})
	}
	if !validComplianceOps[b.Op] {
		errs = append(errs, FieldError{Field: "op", Code: "invalid", Message: "op must be one of add, remove, refine"})
		return errs
	}
	if b.Op == string(compliance.OpRemove) {
		if b.Relation != "" || b.Confidence != "" || b.Condition != "" {
			errs = append(errs, FieldError{
				Field: "relation", Code: "invalid", Message: "remove does not take relation, confidence or condition",
			})
		}
		return errs
	}
	if !validComplianceRelations[b.Relation] {
		errs = append(errs, FieldError{
			Field: "relation", Code: "invalid", Message: "relation must be one of mitigates, supports",
		})
	}
	if !validComplianceConfidences[b.Confidence] {
		errs = append(errs, FieldError{
			Field: "confidence", Code: "invalid", Message: "confidence must be one of high, conditional",
		})
	}
	if b.Confidence == "conditional" && b.Condition == "" {
		errs = append(errs, FieldError{
			Field: "condition", Code: "required", Message: "condition is required when confidence is conditional",
		})
	}
	return errs
}

func upsertComplianceOverrideHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		findingID := r.PathValue("findingId")
		f, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body complianceOverrideBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		if errs := body.validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		userID := actor.UserID
		in := store.ComplianceControlOverrideInput{
			Framework: body.Framework, Control: body.Control, Op: compliance.Op(body.Op),
			Relation: body.Relation, Confidence: body.Confidence, Condition: body.Condition,
		}
		if _, err := st.UpsertComplianceControlOverride(r.Context(), f.EngagementID, findingID, in, &userID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		controls, err := st.ComposedNISTControls(r.Context(), f.EngagementID, findingID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		overrides, err := st.ListComplianceControlOverrides(r.Context(), f.EngagementID, findingID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newFindingComplianceControlsResponse(controls, overrides))
	}
}

// ---------------------------------------------------------------------------------------------
// DELETE /findings/{findingId}/compliance-overrides/{overrideId}
// ---------------------------------------------------------------------------------------------

func removeComplianceOverrideHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		findingID := r.PathValue("findingId")
		f, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		overrideID := r.PathValue("overrideId")
		if err := st.RemoveComplianceControlOverride(r.Context(), f.EngagementID, findingID, overrideID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// ---------------------------------------------------------------------------------------------
// GET /reports/{reportId}/compliance-review
// ---------------------------------------------------------------------------------------------

// complianceReviewFindingResponse is api/openapi.yaml's ComplianceReviewFinding schema: one entry of
// the release checkpoint's own review list (task COMPLIANCE-OVERRIDE-CHECKPOINT section 4), DisplayID
// and Title so the DPO can read the list without a second lookup per finding.
type complianceReviewFindingResponse struct {
	FindingID string                    `json:"finding_id"`
	DisplayID string                    `json:"display_id"`
	Title     string                    `json:"title"`
	Controls  []composedControlResponse `json:"controls"`
}

// complianceReviewHandler backs GET /reports/{reportId}/compliance-review: the release checkpoint's
// own read-only presentation of every finding in reportID's manifest with its current, live composed
// controls -- read before release, so this never reads generated_report_compliance_control (that
// table does not exist for this report yet; ReleaseGeneratedReport is what creates it).
func complianceReviewHandler(st *store.Store) http.HandlerFunc {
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

		findings, err := st.ComplianceReviewForRelease(r.Context(), engagementID, reportID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		resp := make([]complianceReviewFindingResponse, 0, len(findings))
		for _, f := range findings {
			resp = append(resp, complianceReviewFindingResponse{
				FindingID: f.FindingID, DisplayID: f.DisplayID, Title: f.Title,
				Controls: newComposedControlsResponse(f.Controls),
			})
		}
		writeJSON(w, http.StatusOK, resp)
	}
}
