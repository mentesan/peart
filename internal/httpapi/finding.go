// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// RegisterFindingRoutes registers the finding routes api/openapi.yaml declares for task 5.6: list,
// create, read and update. Unlike client/engagement/asset management (engagement.go), finding
// read and write are Authenticated(), not AdminOnly(): docs/prd.md's role table gives a pentester
// "achados... nos engajamentos aos quais está vinculado" directly, so a pentester may create and
// edit findings in any engagement it is a member of, the same way an admin may in any engagement at
// all. requireEngagement (for the two routes with engagementId in the path) and requireFinding (for
// the two that address a finding by its own id, per the flat /findings/{findingId} shape the
// contract uses) are what turn "Authenticated()" into "a member of the right engagement,"
// consistently returning ErrNotFound rather than Forbidden either way -- see docs/security.md
// section 3.4 and this task's own instruction to test cross-engagement access by identifier.
//
// Disposition has its own route already, in retest.go (task 5.8). Severity override and mapping
// management gained theirs in task 9.19: /findings/{findingId}/severity-adjustment and /mappings.
// findingPatch still carries both fields over from the current record unchanged, on purpose --
// PATCH /findings/{findingId} has no way to touch either, only these dedicated routes do, the same
// separation disposition already has from the ordinary working-copy edit.
// evidenceRoot is passed only for DELETE /findings/{findingId} (task 14.9): deleting a finding
// cascades to its evidence rows at the schema level, but the encrypted files those rows point to
// live on disk, outside anything SQLite's own ON DELETE CASCADE can reach -- store.DeleteFinding's
// own doc comment explains why removing them is a second step, after the transaction commits.
func RegisterFindingRoutes(r *Router, st *store.Store, evidenceRoot string) {
	r.HandleFunc("GET /engagements/{engagementId}/findings", Authenticated(), listFindingsHandler(st))
	r.HandleFunc("POST /engagements/{engagementId}/findings", Authenticated(), createFindingHandler(st))
	r.HandleFunc("POST /engagements/{engagementId}/import-findings", Authenticated(), importFindingsHandler(st))
	r.HandleFunc("GET /findings/{findingId}", Authenticated(), getFindingHandler(st))
	r.HandleFunc("PATCH /findings/{findingId}", Authenticated(), updateFindingHandler(st))
	r.HandleFunc("DELETE /findings/{findingId}", Authenticated(), deleteFindingHandler(st, evidenceRoot))
	r.HandleFunc("PUT /findings/{findingId}/severity-adjustment", Authenticated(), setSeverityAdjustmentHandler(st))
	r.HandleFunc("DELETE /findings/{findingId}/severity-adjustment", Authenticated(), clearSeverityAdjustmentHandler(st))
	r.HandleFunc("PUT /findings/{findingId}/mappings", Authenticated(), setFindingMappingsHandler(st))
	r.HandleFunc("GET /findings/{findingId}/mappings", Authenticated(), getFindingMappingsHandler(st))
	r.HandleFunc("PUT /findings/{findingId}/mappings/exclusions", Authenticated(),
		setFindingMappingExclusionsHandler(st))
}

// requireFinding resolves findingID to its owning engagement and confirms actor may see that
// engagement, failing with store.ErrNotFound indistinguishably whether the finding does not exist
// at all or belongs to an engagement actor -- a pentester -- is not a member of. This is the same
// negation-by-default property requireEngagement (engagement.go) enforces for routes that carry an
// engagementId in the path; requireFinding is what that property becomes for a route that
// addresses its resource by a bare, engagement-independent identifier instead. The engagement id is
// never taken from anything the client supplies here -- there is no such parameter on this route --
// only from the finding row itself (store.FindingEngagementID), then validated against the
// session-derived actor, exactly the "escopo vem da sessão, nunca de parâmetro do cliente sem
// validação de pertinência" this task asks for.
func requireFinding(ctx context.Context, st *store.Store, actor Actor, findingID string) (store.Finding, error) {
	engagementID, err := st.FindingEngagementID(ctx, findingID)
	if err != nil {
		return store.Finding{}, err
	}
	if !actor.CanSeeEngagement(ctx, engagementID) {
		return store.Finding{}, store.ErrNotFound
	}
	return st.GetFinding(ctx, engagementID, findingID)
}

// ---------------------------------------------------------------------------------------------
// Response shapes
// ---------------------------------------------------------------------------------------------

// findingSummaryResponse is api/openapi.yaml's FindingSummary schema: the shape list endpoints
// return, excluding the long content fields.
type findingSummaryResponse struct {
	ID                 string   `json:"id"`
	DisplayID          string   `json:"display_id"`
	AssetID            string   `json:"asset_id"`
	Title              string   `json:"title"`
	Class              string   `json:"class"`
	Severity           string   `json:"severity"`
	SeverityAdjusted   *string  `json:"severity_adjusted"`
	CVSSScore          *float64 `json:"cvss_score"`
	VerificationStatus string   `json:"verification_status"`
	Disposition        string   `json:"disposition"`
	PublicationState   string   `json:"publication_state"`
	// RemediationDueDays is the pentester-editable window; RemediationDueOn is the derived date it
	// turns into at first report release, read-only from this route's point of view (task 16.7).
	RemediationDueDays *int    `json:"remediation_due_days"`
	RemediationDueOn   *string `json:"remediation_due_on"`
	IsOverdue          bool    `json:"is_overdue"`
	RetestCount        int     `json:"retest_count"`
	LockedBy           *string `json:"locked_by"`
	UpdatedAt          string  `json:"updated_at"`
}

// findingListItemResponse is api/openapi.yaml's FindingListItem, GET /engagements/{id}/findings'
// own item shape: a FindingSummary plus its linked-technique count, computed for the page only
// (task FINDINGS-REDESIGN). GET /findings/{id} keeps returning the plain findingResponse (itself
// built on findingSummaryResponse) -- the count exists nowhere else, matching store.ClientListItem's
// and store.EngagementListItem's own separation from their plain resource types.
type findingListItemResponse struct {
	findingSummaryResponse
	TechniqueCount int `json:"technique_count"`
	// What the client last said about this finding, and when. Both absent when they have said nothing.
	//
	// The state and the timestamp only: the note is the first text a client writes for a pentester to
	// read, and it stays where its escape context is already decided and tested, which is the finding
	// itself. These two are a closed vocabulary and a server stamp, so the list carries nothing a
	// client typed.
	ClientDeclarationState *string `json:"client_declaration_state,omitempty"`
	ClientDeclarationAt    *string `json:"client_declaration_at,omitempty"`
}

// findingResponse is api/openapi.yaml's Finding schema: FindingSummary plus the long content
// fields and everything else only the single-resource routes return.
type findingResponse struct {
	findingSummaryResponse
	EngagementID          string  `json:"engagement_id"`
	SeverityAdjustReason  string  `json:"severity_adjust_reason"`
	CVSSVector            *string `json:"cvss_vector"`
	DispositionReason     string  `json:"disposition_reason"`
	ExecutiveSummary      string  `json:"executive_summary"`
	TechnicalDescription  string  `json:"technical_description"`
	Recommendation        string  `json:"recommendation"`
	Risk                  string  `json:"risk"`
	ReferencesNote        string  `json:"references_note"`
	DefenseNote           string  `json:"defense_note"`
	DeepeningImpact       string  `json:"deepening_impact"`
	ChainNote             string  `json:"chain_note"`
	ExploitationSteps     string  `json:"exploitation_steps"`
	ReproductionChecklist string  `json:"reproduction_checklist"`
	ObjectionDraft        string  `json:"objection_draft"`
	PresentationNotes     string  `json:"presentation_notes"`
	OriginTestCaseID      *string `json:"origin_test_case_id"`
	// OriginTechniqueID and OriginStepID are nil for a finding that did not come from a technique
	// (store.CreateFindingFromTechnique, task FINDING-FROM-TECHNIQUE); populated straight from
	// store.Finding's own fields of the same name once a finding is created that way. They are
	// provenance -- where this finding was born -- and task FINAL-1 moved "what it covers" to the
	// finding's own technique links, which a later route in that series exposes.
	//
	// technique_snapshot used to sit here, carrying the technique's content frozen at creation. It
	// is gone with the column: the techniques a finding covers are read live now, so a frozen copy
	// is a second, silently ageing answer to a question that has a current one.
	OriginTechniqueID  *string                 `json:"origin_technique_id"`
	OriginStepID       *string                 `json:"origin_step_id"`
	LibraryItemID      *string                 `json:"library_item_id"`
	LibraryItemVersion *int                    `json:"library_item_version"`
	Mappings           []domain.FindingMapping `json:"mappings"`
	// PublishedRevision is nil until the finding has ever been published (f.PublishedRevisionID ==
	// nil); populated in newFindingResponse via store.GetFindingRevisionByID once task 5.7 (Publish)
	// gives that a real row to read.
	PublishedRevision *findingRevisionResponse `json:"published_revision,omitempty"`

	// ClientFixDeclaration is the client's own latest statement about this finding, or absent when
	// they have said nothing (ADR 0021). It is shown to the pentester as input for deciding what to
	// reverify, and it is neither verification_status nor disposition: those two are the
	// consultancy's, and nothing here writes to either.
	ClientFixDeclaration *clientFixDeclarationResponse `json:"client_fix_declaration,omitempty"`
}

// findingRevisionResponse is api/openapi.yaml's FindingRevision schema, shared by the Finding
// response's published_revision field and every route in publish.go that returns a revision.
type findingRevisionResponse struct {
	ID          string `json:"id"`
	Number      int    `json:"number"`
	ContentHash string `json:"content_hash"`
	Note        string `json:"note"`
	CreatedBy   string `json:"created_by"`
	CreatedAt   string `json:"created_at"`
}

func newFindingRevisionResponse(rev store.FindingRevision) findingRevisionResponse {
	var createdBy string
	if rev.CreatedBy != nil {
		createdBy = *rev.CreatedBy
	}
	return findingRevisionResponse{
		ID: rev.ID, Number: rev.Number, ContentHash: rev.ContentHash, Note: rev.Note,
		CreatedBy: createdBy, CreatedAt: rev.CreatedAt,
	}
}

// isOverdue mirrors listFindingIDs' own SQL "overdue" predicate in store/finding.go: past
// remediation_due_on and not fixed. Kept in exact lexical-ISO-date agreement with that query so a
// finding's is_overdue field and its presence under ?overdue=true never disagree.
func isOverdue(f store.Finding) bool {
	if f.RemediationDueOn == nil || f.VerificationStatus == domain.VerificationFixed {
		return false
	}
	return *f.RemediationDueOn < time.Now().UTC().Format("2006-01-02")
}

func severityAdjustedString(s *domain.Severity) *string {
	if s == nil {
		return nil
	}
	v := string(*s)
	return &v
}

// newFindingSummaryResponse builds the wire shape from f, resolving retest_count and locked_by
// through internal/store's own ListRetests and GetLock -- reads only, no business logic of
// task 5.8's (retest) or the lock endpoints' (still unbuilt) own.
func newFindingSummaryResponse(ctx context.Context, st *store.Store, f store.Finding) (findingSummaryResponse, error) {
	retests, err := st.ListRetests(ctx, f.EngagementID, f.ID)
	if err != nil {
		return findingSummaryResponse{}, err
	}

	var lockedBy *string
	lock, err := st.GetLock(ctx, f.EngagementID, f.ID)
	switch {
	case err == nil:
		userID := lock.UserID
		lockedBy = &userID
	case errors.Is(err, store.ErrNotFound):
		// No live lock; lockedBy stays nil.
	default:
		return findingSummaryResponse{}, err
	}

	return findingSummaryResponse{
		ID: f.ID, DisplayID: f.DisplayID, AssetID: f.AssetID, Title: f.Title,
		Class: string(f.Class), Severity: string(f.Severity),
		SeverityAdjusted:   severityAdjustedString(f.SeverityAdjusted),
		CVSSScore:          f.CVSSScore,
		VerificationStatus: string(f.VerificationStatus),
		Disposition:        string(f.Disposition),
		PublicationState:   string(domain.DerivePublicationState(f.PublishedRevisionID, f.HasPendingChanges)),
		RemediationDueDays: f.RemediationDueDays,
		RemediationDueOn:   f.RemediationDueOn,
		IsOverdue:          isOverdue(f),
		RetestCount:        len(retests),
		LockedBy:           lockedBy,
		UpdatedAt:          f.UpdatedAt,
	}, nil
}

// clientFixDeclarationResponse is one client statement as the internal surface reports it. The note
// travels raw, like every other piece of content in this product: it is escaped on output, and the
// fact that a client wrote it changes nothing about the rule, only about where it came from.
type clientFixDeclarationResponse struct {
	State           string `json:"state"`
	Note            string `json:"note"`
	DeclaredAt      string `json:"declared_at"`
	DeclaredByLabel string `json:"declared_by_label"`
}

func newFindingResponse(ctx context.Context, st *store.Store, f store.Finding) (findingResponse, error) {
	summary, err := newFindingSummaryResponse(ctx, st, f)
	if err != nil {
		return findingResponse{}, err
	}
	mappings := f.Mappings
	if mappings == nil {
		mappings = []domain.FindingMapping{}
	}

	var publishedRevision *findingRevisionResponse
	if f.PublishedRevisionID != nil {
		rev, err := st.GetFindingRevisionByID(ctx, *f.PublishedRevisionID)
		if err != nil {
			return findingResponse{}, err
		}
		resp := newFindingRevisionResponse(rev)
		publishedRevision = &resp
	}

	// Silence is absence, not a state: a client who has said nothing leaves this off the response
	// entirely, so the screen can tell "nothing said" from "said and withdrawn".
	var declaration *clientFixDeclarationResponse
	switch latest, err := st.LatestClientFixDeclaration(ctx, f.ID); {
	case err == nil:
		declaration = &clientFixDeclarationResponse{
			State: string(latest.State), Note: latest.Note,
			DeclaredAt:      latest.DeclaredAt.Format(time.RFC3339),
			DeclaredByLabel: latest.DeclaredByLabel,
		}
	case errors.Is(err, store.ErrNotFound):
	default:
		return findingResponse{}, err
	}

	return findingResponse{
		findingSummaryResponse: summary,
		EngagementID:           f.EngagementID,
		SeverityAdjustReason:   f.SeverityAdjustReason,
		CVSSVector:             f.CVSSVector,
		DispositionReason:      f.DispositionReason,
		ExecutiveSummary:       f.ExecutiveSummary,
		TechnicalDescription:   f.TechnicalDescription,
		Recommendation:         f.Recommendation,
		Risk:                   f.Risk,
		ReferencesNote:         f.ReferencesNote,
		DefenseNote:            f.DefenseNote,
		DeepeningImpact:        f.DeepeningImpact,
		ChainNote:              f.ChainNote,
		ExploitationSteps:      f.ExploitationSteps,
		ReproductionChecklist:  f.ReproductionChecklist,
		ObjectionDraft:         f.ObjectionDraft,
		PresentationNotes:      f.PresentationNotes,
		OriginTestCaseID:       f.OriginTestCaseID,
		OriginTechniqueID:      f.OriginTechniqueID,
		OriginStepID:           f.OriginStepID,
		LibraryItemID:          f.LibraryItemID,
		LibraryItemVersion:     f.LibraryItemVersion,
		Mappings:               mappings,
		PublishedRevision:      publishedRevision,
		ClientFixDeclaration:   declaration,
	}, nil
}

// ---------------------------------------------------------------------------------------------
// Request shapes
// ---------------------------------------------------------------------------------------------

// findingBody is api/openapi.yaml's FindingInput, decoded for create, plus the sibling
// library_item_id field the create request body adds. It deliberately has no disposition,
// severity_adjusted or mappings fields: FindingInput's HTTP schema does not expose them.
type findingBody struct {
	AssetID    string   `json:"asset_id"`
	Title      string   `json:"title"`
	Class      string   `json:"class"`
	Severity   string   `json:"severity"`
	CVSSVector *string  `json:"cvss_vector"`
	CVSSScore  *float64 `json:"cvss_score"`
	// RemediationDueDays is optional: store.CreateFinding defaults it from severity when nil
	// (domain.Severity.DefaultRemediationDueDays). There is no remediation_due_on here at all -- it
	// is derived, task 16.7 makes it write-only by report release.
	RemediationDueDays    *int    `json:"remediation_due_days"`
	OriginTestCaseID      *string `json:"origin_test_case_id"`
	ExecutiveSummary      string  `json:"executive_summary"`
	TechnicalDescription  string  `json:"technical_description"`
	Recommendation        string  `json:"recommendation"`
	Risk                  string  `json:"risk"`
	ReferencesNote        string  `json:"references_note"`
	DefenseNote           string  `json:"defense_note"`
	DeepeningImpact       string  `json:"deepening_impact"`
	ChainNote             string  `json:"chain_note"`
	ExploitationSteps     string  `json:"exploitation_steps"`
	ReproductionChecklist string  `json:"reproduction_checklist"`
	ObjectionDraft        string  `json:"objection_draft"`
	PresentationNotes     string  `json:"presentation_notes"`
	LibraryItemID         *string `json:"library_item_id"`
}

func (b findingBody) toInput() store.FindingInput {
	return store.FindingInput{
		AssetID: b.AssetID, Title: b.Title, Class: domain.FindingClass(b.Class), Severity: domain.Severity(b.Severity),
		CVSSVector: b.CVSSVector, CVSSScore: b.CVSSScore, RemediationDueDays: b.RemediationDueDays,
		OriginTestCaseID:      b.OriginTestCaseID,
		ExecutiveSummary:      b.ExecutiveSummary,
		TechnicalDescription:  b.TechnicalDescription,
		Recommendation:        b.Recommendation,
		Risk:                  b.Risk,
		ReferencesNote:        b.ReferencesNote,
		DefenseNote:           b.DefenseNote,
		DeepeningImpact:       b.DeepeningImpact,
		ChainNote:             b.ChainNote,
		ExploitationSteps:     b.ExploitationSteps,
		ReproductionChecklist: b.ReproductionChecklist,
		ObjectionDraft:        b.ObjectionDraft,
		PresentationNotes:     b.PresentationNotes,
	}
}

// validateFindingInput checks the invariants FindingInput's HTTP schema and finding's own CHECK
// constraints both require: asset_id and title present, severity present and recognized, class
// recognized when given, and cvss fields refused outside class vulnerability. It runs identically
// after a create body is converted and after a patch is merged onto the current record, since both
// end up as the same store.FindingInput shape and must satisfy the same rules either way.
func validateFindingInput(in store.FindingInput) []FieldError {
	var errs []FieldError
	if in.AssetID == "" {
		errs = append(errs, FieldError{Field: "asset_id", Code: "required", Message: "asset_id is required"})
	}
	if in.Title == "" {
		errs = append(errs, FieldError{Field: "title", Code: "required", Message: "title is required"})
	}

	class := in.Class
	if class == "" {
		class = domain.FindingClassVulnerability
	} else if _, err := domain.ParseFindingClass(string(class)); err != nil {
		errs = append(errs, FieldError{Field: "class", Code: "invalid", Message: "class is not a recognized value"})
	}

	if in.Severity == "" {
		errs = append(errs, FieldError{Field: "severity", Code: "required", Message: "severity is required"})
	} else if _, err := domain.ParseSeverity(string(in.Severity)); err != nil {
		errs = append(errs, FieldError{Field: "severity", Code: "invalid", Message: "severity is not a recognized value"})
	}

	if class != domain.FindingClassVulnerability && (in.CVSSVector != nil || in.CVSSScore != nil) {
		errs = append(errs, FieldError{Field: "cvss_vector", Code: "invalid", Message: "cvss fields are only accepted when class is vulnerability"})
	}
	if in.CVSSScore != nil && (*in.CVSSScore < 0 || *in.CVSSScore > 10) {
		errs = append(errs, FieldError{Field: "cvss_score", Code: "invalid", Message: "cvss_score must be between 0 and 10"})
	}
	if in.RemediationDueDays != nil && *in.RemediationDueDays < 0 {
		errs = append(errs, FieldError{Field: "remediation_due_days", Code: "invalid", Message: "remediation_due_days must not be negative"})
	}
	return errs
}

// findingPatch is FindingInput decoded with every field optional, for PATCH: a field absent from
// the request body leaves the current value untouched instead of overwriting it with a zero value
// -- see clientPatch (engagement.go) for the general pattern.
//
// It has no disposition, severity_adjusted or mappings fields for the same reason findingBody does
// not: applyTo carries those over from the current record unconditionally, since this route has no
// way to change them at all.
type findingPatch struct {
	AssetID               *string  `json:"asset_id"`
	Title                 *string  `json:"title"`
	Class                 *string  `json:"class"`
	Severity              *string  `json:"severity"`
	CVSSVector            *string  `json:"cvss_vector"`
	CVSSScore             *float64 `json:"cvss_score"`
	RemediationDueDays    *int     `json:"remediation_due_days"`
	OriginTestCaseID      *string  `json:"origin_test_case_id"`
	ExecutiveSummary      *string  `json:"executive_summary"`
	TechnicalDescription  *string  `json:"technical_description"`
	Recommendation        *string  `json:"recommendation"`
	Risk                  *string  `json:"risk"`
	ReferencesNote        *string  `json:"references_note"`
	DefenseNote           *string  `json:"defense_note"`
	DeepeningImpact       *string  `json:"deepening_impact"`
	ChainNote             *string  `json:"chain_note"`
	ExploitationSteps     *string  `json:"exploitation_steps"`
	ReproductionChecklist *string  `json:"reproduction_checklist"`
	ObjectionDraft        *string  `json:"objection_draft"`
	PresentationNotes     *string  `json:"presentation_notes"`
}

func (p findingPatch) applyTo(f store.Finding) store.FindingInput {
	in := store.FindingInput{
		AssetID: f.AssetID, Title: f.Title, Class: f.Class, Severity: f.Severity,
		CVSSVector: f.CVSSVector, CVSSScore: f.CVSSScore, RemediationDueDays: f.RemediationDueDays,
		OriginTestCaseID:      f.OriginTestCaseID,
		ExecutiveSummary:      f.ExecutiveSummary,
		TechnicalDescription:  f.TechnicalDescription,
		Recommendation:        f.Recommendation,
		Risk:                  f.Risk,
		ReferencesNote:        f.ReferencesNote,
		DefenseNote:           f.DefenseNote,
		DeepeningImpact:       f.DeepeningImpact,
		ChainNote:             f.ChainNote,
		ExploitationSteps:     f.ExploitationSteps,
		ReproductionChecklist: f.ReproductionChecklist,
		ObjectionDraft:        f.ObjectionDraft,
		PresentationNotes:     f.PresentationNotes,
		SeverityAdjusted:      f.SeverityAdjusted,
		SeverityAdjustReason:  f.SeverityAdjustReason,
		SeverityAdjustedBy:    f.SeverityAdjustedBy,
		SeverityAdjustedAt:    f.SeverityAdjustedAt,
		Disposition:           f.Disposition,
		DispositionReason:     f.DispositionReason,
		DispositionBy:         f.DispositionBy,
		DispositionAt:         f.DispositionAt,
		Mappings:              f.Mappings,
	}
	if p.AssetID != nil {
		in.AssetID = *p.AssetID
	}
	if p.Title != nil {
		in.Title = *p.Title
	}
	if p.Class != nil {
		in.Class = domain.FindingClass(*p.Class)
	}
	if p.Severity != nil {
		in.Severity = domain.Severity(*p.Severity)
	}
	if p.CVSSVector != nil {
		in.CVSSVector = p.CVSSVector
	}
	if p.CVSSScore != nil {
		in.CVSSScore = p.CVSSScore
	}
	if p.RemediationDueDays != nil {
		in.RemediationDueDays = p.RemediationDueDays
	}
	if p.OriginTestCaseID != nil {
		in.OriginTestCaseID = p.OriginTestCaseID
	}
	if p.ExecutiveSummary != nil {
		in.ExecutiveSummary = *p.ExecutiveSummary
	}
	if p.TechnicalDescription != nil {
		in.TechnicalDescription = *p.TechnicalDescription
	}
	if p.Recommendation != nil {
		in.Recommendation = *p.Recommendation
	}
	if p.Risk != nil {
		in.Risk = *p.Risk
	}
	if p.ReferencesNote != nil {
		in.ReferencesNote = *p.ReferencesNote
	}
	if p.DefenseNote != nil {
		in.DefenseNote = *p.DefenseNote
	}
	if p.DeepeningImpact != nil {
		in.DeepeningImpact = *p.DeepeningImpact
	}
	if p.ChainNote != nil {
		in.ChainNote = *p.ChainNote
	}
	if p.ExploitationSteps != nil {
		in.ExploitationSteps = *p.ExploitationSteps
	}
	if p.ReproductionChecklist != nil {
		in.ReproductionChecklist = *p.ReproductionChecklist
	}
	if p.ObjectionDraft != nil {
		in.ObjectionDraft = *p.ObjectionDraft
	}
	if p.PresentationNotes != nil {
		in.PresentationNotes = *p.PresentationNotes
	}
	return in
}

// ---------------------------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------------------------

func listFindingsHandler(st *store.Store) http.HandlerFunc {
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

		q := r.URL.Query()
		limit := ParseLimit(q.Get("limit"))
		after, err := DecodeCursor(q.Get("cursor"))
		if err != nil {
			WriteProblem(w, ValidationFailed("invalid cursor", nil))
			return
		}

		var errs []FieldError
		filter := store.FindingFilter{AssetID: q.Get("asset_id"), Query: q.Get("q")}

		// technique_id (task COCKPIT-TECHNIQUE-FINDINGS) gets the same format check DecodeCursor
		// (page.go) already applies to a cursor -- looksLikeULID, this package's own established
		// shape for "malformed id is a 422, never a 500 constraint surprise" -- rather than passing an
		// arbitrary string straight into the store's own EXISTS filter unexamined.
		if raw := q.Get("technique_id"); raw != "" {
			if !looksLikeULID(raw) {
				errs = append(errs, FieldError{
					Field: "technique_id", Code: "invalid", Message: "technique_id is not a well-formed id",
				})
			} else {
				filter.TechniqueID = raw
			}
		}

		for _, raw := range q["severity"] {
			sev, err := domain.ParseSeverity(raw)
			if err != nil {
				errs = append(errs, FieldError{Field: "severity", Code: "invalid", Message: "severity is not a recognized value"})
				continue
			}
			filter.Severity = append(filter.Severity, sev)
		}
		if raw := q.Get("class"); raw != "" {
			class, err := domain.ParseFindingClass(raw)
			if err != nil {
				errs = append(errs, FieldError{Field: "class", Code: "invalid", Message: "class is not a recognized value"})
			}
			filter.Class = class
		}
		if raw := q.Get("verification_status"); raw != "" {
			vs, err := domain.ParseVerificationStatus(raw)
			if err != nil {
				errs = append(errs, FieldError{Field: "verification_status", Code: "invalid", Message: "verification_status is not a recognized value"})
			}
			filter.VerificationStatus = vs
		}
		if raw := q.Get("disposition"); raw != "" {
			d, err := domain.ParseDisposition(raw)
			if err != nil {
				errs = append(errs, FieldError{Field: "disposition", Code: "invalid", Message: "disposition is not a recognized value"})
			}
			filter.Disposition = d
		}
		if raw := q.Get("publication_state"); raw != "" {
			ps, err := domain.ParsePublicationState(raw)
			if err != nil {
				errs = append(errs, FieldError{Field: "publication_state", Code: "invalid", Message: "publication_state is not a recognized value"})
			}
			filter.PublicationState = ps
		}
		if raw := q.Get("overdue"); raw != "" {
			b, err := strconv.ParseBool(raw)
			if err != nil {
				errs = append(errs, FieldError{Field: "overdue", Code: "invalid", Message: "overdue must be a boolean"})
			} else {
				filter.Overdue = &b
			}
		}
		sort, err := store.ParseFindingSort(q.Get("sort"))
		if err != nil {
			errs = append(errs, FieldError{Field: "sort", Code: "invalid", Message: "sort is not a recognized value"})
		}
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		findings, err := st.ListFindings(r.Context(), engagementID, filter, sort, after, limit+1)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		page := NewPage(findings, limit, func(f store.Finding) string { return f.ID })

		ids := make([]string, len(page.Items))
		for i, f := range page.Items {
			ids[i] = f.ID
		}
		techniqueCounts, err := st.TechniqueCountsByFinding(r.Context(), ids)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		// One read for the page, like the technique counts above: a client declaration arriving is
		// something the pentester has to be able to see without opening every finding in turn, and
		// finding it out one row at a time is what made it invisible in the first place.
		declarations, err := st.LatestClientDeclarationsByFinding(r.Context(), ids)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		items := make([]findingListItemResponse, len(page.Items))
		for i, f := range page.Items {
			summary, err := newFindingSummaryResponse(r.Context(), st, f)
			if err != nil {
				WriteProblem(w, InternalError(r.Context(), err))
				return
			}
			items[i] = findingListItemResponse{findingSummaryResponse: summary, TechniqueCount: techniqueCounts[f.ID]}
			if latest, ok := declarations[f.ID]; ok {
				state, declaredAt := string(latest.State), latest.DeclaredAt.Format(time.RFC3339)
				items[i].ClientDeclarationState = &state
				items[i].ClientDeclarationAt = &declaredAt
			}
		}
		writeJSON(w, http.StatusOK, Page[findingListItemResponse]{Items: items, NextCursor: page.NextCursor})
	}
}

// createFindingHandler branches on whether the body names a library_item_id: when it does, content
// is copied server-side (store.CreateFindingFromLibraryItem) and this handler only requires
// asset_id, per api/openapi.yaml's own description that the content fields are copied, not
// authored, in that path; when it does not, the full FindingInput validation applies.
func createFindingHandler(st *store.Store) http.HandlerFunc {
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

		var body findingBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		userID := actor.UserID
		var f store.Finding
		var err error
		if body.LibraryItemID != nil && *body.LibraryItemID != "" {
			if body.AssetID == "" {
				WriteProblem(w, ValidationFailed("validation failed", []FieldError{
					{Field: "asset_id", Code: "required", Message: "asset_id is required"},
				}))
				return
			}
			f, err = st.CreateFindingFromLibraryItem(r.Context(), engagementID, body.AssetID, *body.LibraryItemID, &userID)
		} else {
			in := body.toInput()
			if errs := validateFindingInput(in); len(errs) > 0 {
				WriteProblem(w, ValidationFailed("validation failed", errs))
				return
			}
			f, err = st.CreateFinding(r.Context(), engagementID, in, &userID)
		}
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		resp, err := newFindingResponse(r.Context(), st, f)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, resp)
	}
}

// importFindingsBody is api/openapi.yaml's ImportFindingsRequest: which engagement to copy from,
// and which of its own findings.
type importFindingsBody struct {
	SourceEngagementID string   `json:"source_engagement_id"`
	FindingIDs         []string `json:"finding_ids"`
}

// importFindingsSkipResponse is api/openapi.yaml's ImportFindingsSkip: one finding
// store.ImportFindingsForRetest declined to copy, and why.
type importFindingsSkipResponse struct {
	FindingID string `json:"finding_id"`
	Reason    string `json:"reason"`
}

// importFindingsResponse is api/openapi.yaml's ImportFindingsResult.
type importFindingsResponse struct {
	Imported []findingResponse            `json:"imported"`
	Skipped  []importFindingsSkipResponse `json:"skipped"`
}

// importFindingsHandler is task CLONE-B1's own route: {engagementId} in the path is the target,
// source_engagement_id in the body is the source. Authenticated(), not AdminOnly() -- unlike clone
// (CLONE-A2), which is admin-only because it duplicates an engagement's own config wholesale, this
// only ever moves findings between two engagements the actor can already see, docs/prd.md's own
// "achados... nos engajamentos aos quais está vinculado" reasoning createFindingHandler's own doc
// comment already gives. Both engagements go through requireEngagement -- the same
// negation-by-default check on the source as on the target, since a pentester who can see the
// target but not the source must not be able to use this route as a side channel to learn that
// finding ids in the source even exist, let alone their content. store.ImportFindingsForRetest
// itself enforces the same-client rule; this handler never trusts the request body's own claim of
// which client either engagement belongs to.
func importFindingsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		targetEngagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, targetEngagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body importFindingsBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		var fieldErrs []FieldError
		if body.SourceEngagementID == "" {
			fieldErrs = append(fieldErrs, FieldError{
				Field: "source_engagement_id", Code: "required", Message: "source_engagement_id is required",
			})
		}
		if len(body.FindingIDs) == 0 {
			fieldErrs = append(fieldErrs, FieldError{
				Field: "finding_ids", Code: "required", Message: "finding_ids must not be empty",
			})
		}
		if len(fieldErrs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", fieldErrs))
			return
		}

		if _, err := requireEngagement(r.Context(), st, actor, body.SourceEngagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		userID := actor.UserID
		imported, skipped, err := st.ImportFindingsForRetest(
			r.Context(), targetEngagementID, body.SourceEngagementID, body.FindingIDs, &userID,
		)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		importedResponses := make([]findingResponse, len(imported))
		for i, f := range imported {
			fr, err := newFindingResponse(r.Context(), st, f)
			if err != nil {
				WriteProblem(w, InternalError(r.Context(), err))
				return
			}
			importedResponses[i] = fr
		}
		skippedResponses := make([]importFindingsSkipResponse, len(skipped))
		for i, skip := range skipped {
			skippedResponses[i] = importFindingsSkipResponse{FindingID: skip.FindingID, Reason: skip.Reason}
		}

		writeJSON(w, http.StatusOK, importFindingsResponse{Imported: importedResponses, Skipped: skippedResponses})
	}
}

func getFindingHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		f, err := requireFinding(r.Context(), st, actor, r.PathValue("findingId"))
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		resp, err := newFindingResponse(r.Context(), st, f)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func updateFindingHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		findingID := r.PathValue("findingId")
		current, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var patch findingPatch
		if err := decodeJSON(r, &patch); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		in := patch.applyTo(current)
		if errs := validateFindingInput(in); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		updated, err := st.UpdateFinding(r.Context(), current.EngagementID, findingID, in)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		resp, err := newFindingResponse(r.Context(), st, updated)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

// deleteFindingHandler is task 14.9's DELETE /findings/{findingId}: declared in api/openapi.yaml
// since it was first written ("Cascades to revisions, retests, evidence, mappings and chain
// steps"), never registered until this task. Refused with a clean 422 once
// store.ErrFindingPublished fires -- a finding with a published revision would otherwise cascade
// straight through it, which CLAUDE.md invariant 8 never allows.
func deleteFindingHandler(st *store.Store, evidenceRoot string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		findingID := r.PathValue("findingId")
		current, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		if err := st.DeleteFinding(r.Context(), current.EngagementID, findingID, evidenceRoot); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// severityAdjustmentBody is PUT /findings/{findingId}/severity-adjustment's request body.
// api/openapi.yaml requires both fields; there is no "none" severity value to accept here the way
// dispositionBody (retest.go) accepts DispositionNone -- an adjustment always names a severity, and
// DELETE, not an empty PUT, is this route's way to remove one.
type severityAdjustmentBody struct {
	SeverityAdjusted string `json:"severity_adjusted"`
	Reason           string `json:"reason"`
}

func (b severityAdjustmentBody) validate() (domain.Severity, []FieldError) {
	var errs []FieldError
	sev, err := domain.ParseSeverity(b.SeverityAdjusted)
	if err != nil {
		errs = append(errs, FieldError{
			Field: "severity_adjusted", Code: "invalid", Message: "severity_adjusted is not a recognized value",
		})
	}
	if b.Reason == "" {
		errs = append(errs, FieldError{Field: "reason", Code: "required", Message: "reason is required"})
	}
	if len(errs) > 0 {
		return "", errs
	}
	return sev, nil
}

func setSeverityAdjustmentHandler(st *store.Store) http.HandlerFunc {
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

		var body severityAdjustmentBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		severity, errs := body.validate()
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		userID := actor.UserID
		updated, err := st.SetSeverityAdjustment(r.Context(), f.EngagementID, findingID, severity, body.Reason, &userID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		resp, err := newFindingResponse(r.Context(), st, updated)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func clearSeverityAdjustmentHandler(st *store.Store) http.HandlerFunc {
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

		if _, err := st.ClearSeverityAdjustment(r.Context(), f.EngagementID, findingID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// validMappingTaxonomies mirrors finding_mapping.taxonomy's own CHECK constraint
// (migrations/0001_init.sql) and api/openapi.yaml's Mapping schema enum: refusing an unrecognized
// taxonomy here, in validation, is what this task asks for -- the same "recusada na validação, não
// como um erro 500 opaco" reasoning dispositionBody.validate() already documents -- rather than
// letting the CHECK constraint be the only thing that catches it.
var validMappingTaxonomies = map[string]bool{"cwe": true, "owasp": true, "capec": true, "other": true}

func validateMappings(mappings []domain.FindingMapping) []FieldError {
	var errs []FieldError
	for i, m := range mappings {
		if !validMappingTaxonomies[m.Taxonomy] {
			errs = append(errs, FieldError{
				Field: fmt.Sprintf("mappings[%d].taxonomy", i), Code: "invalid",
				Message: "taxonomy must be one of cwe, owasp, capec, other",
			})
		}
		if m.Code == "" {
			errs = append(errs, FieldError{
				Field: fmt.Sprintf("mappings[%d].code", i), Code: "required", Message: "code is required",
			})
		}
	}
	return errs
}

func setFindingMappingsHandler(st *store.Store) http.HandlerFunc {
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

		var mappings []domain.FindingMapping
		if err := decodeJSON(r, &mappings); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		if errs := validateMappings(mappings); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		updated, err := st.SetFindingMappings(r.Context(), f.EngagementID, findingID, mappings)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		if updated == nil {
			updated = []domain.FindingMapping{}
		}
		writeJSON(w, http.StatusOK, updated)
	}
}

// ---------------------------------------------------------------------------------------------
// GET /findings/{findingId}/mappings
// ---------------------------------------------------------------------------------------------

// getFindingMappingsHandler answers the finding's whole classification as a reader sees it: the
// pentester's own mappings and those of every technique it links, in one vocabulary, deduplicated,
// each entry saying which of the two it came from.
//
// The union used to be computed twice -- here in Go for what publication freezes, and again in
// JavaScript for the card on screen -- agreeing only because the same rule had been written twice.
// They already disagreed on labels. This route exists so the screen reads the server's answer
// instead of assembling its own from the technique catalogue, which is also what removes the last
// place a per-technique accumulation bug could live.
//
// Never a copy of the union: store.FindingMappingUnion calls unionFindingMappings, the same function
// publication calls, and TestFindingMappingsRouteAgreesWithPublication holds the two together.
func getFindingMappingsHandler(st *store.Store) http.HandlerFunc {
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

		entries, err := st.FindingMappingUnion(r.Context(), f.EngagementID, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		excluded, err := st.ListFindingMappingExclusions(r.Context(), f.EngagementID, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newFindingMappingsResponse(entries, excluded))
	}
}

// findingMappingsResponse carries the two lists apart on purpose. entries is what the finding IS
// classified as -- the union, which an exclusion is by definition not part of. excluded is the
// pentester's own record of codes that do not apply, returned so the editor can show them and offer
// to restore them: a state that changes the deliverable and appears nowhere is the defect this
// product has already paid for more than once.
//
// Mixing them into one list with a flag was the other option and is the one this avoids: every
// consumer of entries would then have to filter, which is the same argument that kept the exclusion
// out of finding_mapping's own table.
type findingMappingsResponse struct {
	Entries  []store.FindingMappingEntry `json:"entries"`
	Excluded []mappingKeyResponse        `json:"excluded"`
}

// mappingKeyResponse is one excluded (taxonomy, code) pair. No label: an exclusion names a code, and
// whatever label the technique gave it is the catalogue's business, not the exclusion's.
type mappingKeyResponse struct {
	Taxonomy string `json:"taxonomy"`
	Code     string `json:"code"`
}

func newFindingMappingsResponse(
	entries []store.FindingMappingEntry, excluded []store.MappingKey,
) findingMappingsResponse {
	out := findingMappingsResponse{
		Entries:  make([]store.FindingMappingEntry, 0, len(entries)),
		Excluded: make([]mappingKeyResponse, 0, len(excluded)),
	}
	out.Entries = append(out.Entries, entries...)
	for _, k := range excluded {
		out.Excluded = append(out.Excluded, mappingKeyResponse{Taxonomy: k.Taxonomy, Code: k.Code})
	}
	return out
}

// ---------------------------------------------------------------------------------------------
// PUT /findings/{findingId}/mappings/exclusions
// ---------------------------------------------------------------------------------------------

// setFindingMappingExclusionsHandler replaces the whole set, the same wholesale shape
// PUT /findings/{findingId}/mappings has, so both halves of curation behave alike: restoring one
// excluded code is sending the set without it.
//
// A whole-set PUT sent from a stale list can undo someone else's concurrent change. That risk is
// exactly the one curation already runs, and the finding's own edit lock is what contains it --
// accepted knowingly here, not overlooked.
//
// Nothing is validated against what the finding currently inherits: excluding a code no linked
// technique carries is inert rather than wrong, and has to stay recordable so a technique unlinked
// and linked again finds its exclusion still standing.
func setFindingMappingExclusionsHandler(st *store.Store) http.HandlerFunc {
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

		var body []mappingKeyResponse
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		keys := make([]store.MappingKey, 0, len(body))
		var errs []FieldError
		for i, k := range body {
			if !validMappingTaxonomies[k.Taxonomy] {
				errs = append(errs, FieldError{
					Field: fmt.Sprintf("[%d].taxonomy", i), Code: "invalid",
					Message: "taxonomy must be one of cwe, owasp, capec, other",
				})
			}
			if strings.TrimSpace(k.Code) == "" {
				errs = append(errs, FieldError{
					Field: fmt.Sprintf("[%d].code", i), Code: "required", Message: "code is required",
				})
			}
			keys = append(keys, store.MappingKey{Taxonomy: k.Taxonomy, Code: k.Code})
		}
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		updated, err := st.SetFindingMappingExclusions(r.Context(), f.EngagementID, findingID, keys)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		out := make([]mappingKeyResponse, 0, len(updated))
		for _, k := range updated {
			out = append(out, mappingKeyResponse{Taxonomy: k.Taxonomy, Code: k.Code})
		}
		writeJSON(w, http.StatusOK, out)
	}
}
