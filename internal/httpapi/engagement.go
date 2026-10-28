// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/jsonbody"
	"github.com/mentesan/peart/internal/store"
)

// RegisterEngagementRoutes registers every client, engagement and asset route api/openapi.yaml
// declares, against st. Patterns are relative to the spec's servers.url (/api/v1); mounting that
// prefix onto a live listener is the HTTP server bootstrap's job, a task this one does not reach.
//
// Client management (create, update, delete) is admin only: docs/prd.md's role table assigns
// "gestão de... clientes" to the administrator explicitly and says nothing of the kind for
// pentester. Reading a client is not "gestão" and has no engagement to scope it by, so both roles
// may list and get. Engagement and asset management is admin only too, resolved the same way for
// the gap the PRD leaves open there: pentesters only read what they are linked to
// (docs/security.md section 3.4), enforced by requireEngagement on every route that takes an
// engagementId.
func RegisterEngagementRoutes(r *Router, st *store.Store, evidenceRoot, renditionRoot, reportRoot string) {
	r.HandleFunc("GET /clients", Authenticated(), listClientsHandler(st))
	r.HandleFunc("POST /clients", AdminOnly(), createClientHandler(st))
	r.HandleFunc("GET /clients/{clientId}", Authenticated(), getClientHandler(st))
	r.HandleFunc("PATCH /clients/{clientId}", AdminOnly(), updateClientHandler(st))
	r.HandleFunc("DELETE /clients/{clientId}", AdminOnly(), deleteClientHandler(st))
	r.HandleFunc("GET /clients/{clientId}/contacts", Authenticated(), listClientContactsHandler(st))
	r.HandleFunc("PUT /clients/{clientId}/contacts", AdminOnly(), replaceClientContactsHandler(st))

	r.HandleFunc("GET /engagements", Authenticated(), listEngagementsHandler(st))
	r.HandleFunc("POST /engagements", AdminOnly(), createEngagementHandler(st))
	r.HandleFunc("GET /engagements/{engagementId}", Authenticated(), getEngagementHandler(st))
	r.HandleFunc("PATCH /engagements/{engagementId}", AdminOnly(), updateEngagementHandler(st))
	r.HandleFunc("GET /engagements/{engagementId}/members", Authenticated(), listEngagementMembersHandler(st))
	r.HandleFunc("PUT /engagements/{engagementId}/members", AdminOnly(), replaceEngagementMembersHandler(st))
	r.HandleFunc("POST /engagements/{engagementId}/purge",
		AdminOnly(), purgeEngagementHandler(st, evidenceRoot, renditionRoot, reportRoot))
	r.HandleFunc("POST /engagements/{engagementId}/clone", AdminOnly(), cloneEngagementHandler(st))

	r.HandleFunc("GET /engagements/{engagementId}/assets", Authenticated(), listAssetsHandler(st))
	r.HandleFunc("POST /engagements/{engagementId}/assets", AdminOnly(), createAssetHandler(st))
	r.HandleFunc("PATCH /engagements/{engagementId}/assets/{assetId}", AdminOnly(), updateAssetHandler(st))
	r.HandleFunc("DELETE /engagements/{engagementId}/assets/{assetId}", AdminOnly(), deleteAssetHandler(st, evidenceRoot))
}

// ---------------------------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// decodeJSON reads the request body into v and refuses a body carrying a field v does not declare.
// invalidBodyProblem below is the one place that turns its error into a Problem; no call site reads
// the error for anything other than passing it there.
func decodeJSON(r *http.Request, v any) error {
	return jsonbody.Decode(r, v)
}

// invalidBodyProblem is the single translation of a decodeJSON error into this surface's Problem.
//
// An undeclared field is named, because the route it reached already answers a legible validation
// problem and a caller who got here is authenticated. Anything else -- malformed JSON, a value of
// the wrong type -- keeps the generic detail it has always had: the standard library's message for
// those names Go types and byte offsets, and a response is no place for either.
//
// The eight routes that answer Unauthorized on a bad body do not call this, deliberately. Strictness
// applies to them, the body is still refused, and the answer stays exactly as opaque as it was:
// naming a field to an unauthenticated caller would tell them which fields the login payload
// declares, which is the one thing those routes are shaped to avoid (ADR 0023).
func invalidBodyProblem(err error) Problem {
	if field, ok := jsonbody.UnknownField(err); ok {
		return ValidationFailed("invalid request body", []FieldError{{
			Field:   field,
			Code:    "unknown",
			Message: "this field is not part of the request body for this route",
		}})
	}
	return ValidationFailed("invalid request body", nil)
}

// storeErrorProblem turns an internal/store error into the Problem a handler returns: ErrNotFound
// becomes 404, every documented conflict sentinel below becomes 409, and everything else -- a real
// database failure -- goes through InternalError so its text never reaches the response body.
func storeErrorProblem(ctx context.Context, err error) Problem {
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrNoClientLogo), errors.Is(err, store.ErrNoAccountAvatar),
		errors.Is(err, store.ErrNoCoverImage), errors.Is(err, store.ErrNoHeaderImage),
		errors.Is(err, store.ErrNoEngagementCoverImage), errors.Is(err, store.ErrNoEngagementHeaderImage):
		return NotFound("no such resource")
	case errors.Is(err, store.ErrClientHasEngagements):
		return Conflict("client still has engagements")
	case errors.Is(err, store.ErrClientHasPortalAccounts):
		return Conflict("client still has portal accounts; remove them first")
	case errors.Is(err, store.ErrClientNotFound):
		return NotFound("no such client")
	case errors.Is(err, store.ErrPortalAccountHasHistory):
		return Conflict("portal account still has history and cannot be removed")
	case errors.Is(err, store.ErrAssetHasPublishedFindings):
		return ValidationFailed("validation failed", []FieldError{
			{Field: "assetId", Code: "has_published_findings", Message: "asset has published findings and cannot be deleted"},
		})
	case errors.Is(err, store.ErrAssetDeleteConfirmationRequired):
		return ValidationFailed("validation failed", []FieldError{
			{Field: "confirm", Code: "required", Message: "asset has findings; pass confirm=true to delete them together with the asset"},
		})
	case errors.Is(err, store.ErrReportNotReady):
		return Conflict("report is not ready")
	case errors.Is(err, store.ErrReportFormatNotReleasable):
		return Conflict("report format is not releasable")
	case errors.Is(err, store.ErrReportNotReleased):
		return Conflict("report has not been released")
	case errors.Is(err, store.ErrSignatureAlreadyImported):
		return Conflict("report already has a signed artifact")
	case errors.Is(err, store.ErrBuiltinReportProfile):
		return Conflict("built-in report profile cannot be changed")
	case errors.Is(err, store.ErrProfileSlugConflict):
		return Conflict("a report profile with this name already exists")
	case errors.Is(err, store.ErrReportProfileInUse):
		return Conflict("report profile is assigned as an engagement's portal profile")
	case errors.Is(err, store.ErrFrameworkIdentityConflict):
		return Conflict("a framework with this family, version and locale already exists")
	case errors.Is(err, store.ErrMethodologyAmbiguousRef):
		return Conflict("slug matches more than one methodology version; use its id instead")
	case errors.Is(err, store.ErrMethodologyNotDeletable):
		return Conflict("only a user-authored methodology can be deleted")
	case errors.Is(err, store.ErrMethodologyInUse):
		return Conflict("methodology is adopted by an engagement or in use by execution coverage or a finding")
	case errors.Is(err, store.ErrCategoryCodeConflict):
		return Conflict("a category with this code already exists in this framework")
	case errors.Is(err, store.ErrTestCaseCodeConflict):
		return Conflict("a test case with this code already exists in this framework")
	case errors.Is(err, store.ErrCategoryHasTestCases):
		return Conflict("category still has test cases and cannot be deleted")
	case errors.Is(err, store.ErrFrameworkNotDeletable):
		return Conflict("only a derived framework can be deleted")
	case errors.Is(err, store.ErrFrameworkCovered):
		return Conflict("framework has test cases already covered by an engagement and cannot be deleted")
	case errors.Is(err, store.ErrFrameworkAdopted):
		return ValidationFailed("validation failed", []FieldError{
			{Field: "frameworkId", Code: "adopted", Message: "framework is adopted by an engagement and is immutable; derive a copy to edit"},
		})
	case errors.Is(err, store.ErrLastActiveAdmin):
		return ValidationFailed("validation failed", []FieldError{
			{Field: "is_active", Code: "last_active_admin", Message: "cannot remove the last active administrator"},
		})
	case errors.Is(err, store.ErrAccountHasHistory):
		return ValidationFailed("validation failed", []FieldError{
			{Field: "userId", Code: "has_history", Message: "account still has history and cannot be deleted; deactivate it instead"},
		})
	case errors.Is(err, store.ErrFindingPublished):
		return ValidationFailed("validation failed", []FieldError{
			{Field: "findingId", Code: "published", Message: "finding has been published and cannot be deleted"},
		})
	case errors.Is(err, store.ErrInvalidHeaderImagePosition):
		return ValidationFailed("validation failed", []FieldError{
			{Field: "position", Code: "invalid", Message: "position must be left or right"},
		})
	case errors.Is(err, store.ErrImportFindingsDifferentClient):
		return ValidationFailed("validation failed", []FieldError{
			{
				Field: "source_engagement_id", Code: "different_client",
				Message: "source and target engagements belong to different clients",
			},
		})
	default:
		return InternalError(ctx, err)
	}
}

// requireEngagement fetches the Engagement identified by engagementID and confirms actor may see
// it, failing with store.ErrNotFound indistinguishably whether the engagement does not exist at
// all or actor -- a pentester -- is simply not a member of it. This is the literal
// negation-by-default property this task names: a request against someone else's engagement id
// must read no differently than one against an id nobody ever used. See CanSeeEngagement (actor.go)
// and docs/security.md section 3.4.
func requireEngagement(ctx context.Context, st *store.Store, actor Actor, engagementID string) (store.Engagement, error) {
	if !actor.CanSeeEngagement(ctx, engagementID) {
		return store.Engagement{}, store.ErrNotFound
	}
	return st.GetEngagement(ctx, engagementID)
}

// ---------------------------------------------------------------------------------------------
// Client
// ---------------------------------------------------------------------------------------------

// clientResponse is api/openapi.yaml's Client schema.
type clientResponse struct {
	ID          string `json:"id"`
	LegalName   string `json:"legal_name"`
	DisplayName string `json:"display_name"`
	Notes       string `json:"notes"`
	HasLogo     bool   `json:"has_logo"`
	IsActive    bool   `json:"is_active"`
	CreatedAt   string `json:"created_at"`
}

// newClientResponse converts c to the wire shape. HasLogo reports only whether one is stored, per
// the Client schema's own reasoning: the logo bytes themselves are served, not embedded, by
// GET /clients/{clientId}/logo.
func newClientResponse(c store.Client) clientResponse {
	return clientResponse{
		ID: c.ID, LegalName: c.LegalName, DisplayName: c.DisplayName, Notes: c.Notes,
		HasLogo: c.LogoPath != nil, IsActive: c.IsActive, CreatedAt: c.CreatedAt,
	}
}

// clientListItemResponse is api/openapi.yaml's ClientListItem, GET /clients' own item shape: a
// Client plus its engagement count computed for the page only (task CLIENTS-REDESIGN). GET
// /clients/{clientId}, POST and PATCH all keep using the plain clientResponse -- the count exists
// nowhere else, matching store.ClientListItem's own separation from store.Client.
type clientListItemResponse struct {
	clientResponse
	EngagementCount int `json:"engagement_count"`
}

func newClientListItemResponse(item store.ClientListItem) clientListItemResponse {
	return clientListItemResponse{
		clientResponse:  newClientResponse(item.Client),
		EngagementCount: item.EngagementCount,
	}
}

// clientBody is api/openapi.yaml's ClientInput, decoded for create. Every field is required to
// arrive in a POST body regardless of zero value, per ClientInput's own required list.
type clientBody struct {
	LegalName   string `json:"legal_name"`
	DisplayName string `json:"display_name"`
	Notes       string `json:"notes"`
	IsActive    bool   `json:"is_active"`
}

func (b clientBody) toInput() store.ClientInput {
	return store.ClientInput{LegalName: b.LegalName, DisplayName: b.DisplayName, Notes: b.Notes, IsActive: b.IsActive}
}

func (b clientBody) validate() []FieldError {
	var errs []FieldError
	if b.LegalName == "" {
		errs = append(errs, FieldError{Field: "legal_name", Code: "required", Message: "legal_name is required"})
	}
	if b.DisplayName == "" {
		errs = append(errs, FieldError{Field: "display_name", Code: "required", Message: "display_name is required"})
	}
	return errs
}

// clientPatch is ClientInput decoded with every field optional, for PATCH: a field absent from the
// request body leaves the current value untouched instead of overwriting it with a zero value.
// internal/store.UpdateClient itself always overwrites every column it is given; this is the merge
// step its own doc comment says a partial-update HTTP handler must do first.
type clientPatch struct {
	LegalName   *string `json:"legal_name"`
	DisplayName *string `json:"display_name"`
	Notes       *string `json:"notes"`
	IsActive    *bool   `json:"is_active"`
}

func (p clientPatch) applyTo(c store.Client) store.ClientInput {
	in := store.ClientInput{LegalName: c.LegalName, DisplayName: c.DisplayName, Notes: c.Notes, IsActive: c.IsActive}
	if p.LegalName != nil {
		in.LegalName = *p.LegalName
	}
	if p.DisplayName != nil {
		in.DisplayName = *p.DisplayName
	}
	if p.Notes != nil {
		in.Notes = *p.Notes
	}
	if p.IsActive != nil {
		in.IsActive = *p.IsActive
	}
	return in
}

func listClientsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		limit := ParseLimit(r.URL.Query().Get("limit"))
		after, err := DecodeCursor(r.URL.Query().Get("cursor"))
		if err != nil {
			WriteProblem(w, ValidationFailed("invalid cursor", nil))
			return
		}

		clients, err := st.ListClients(r.Context(), r.URL.Query().Get("q"), after, limit+1)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		page := NewPage(clients, limit, func(c store.ClientListItem) string { return c.ID })
		items := make([]clientListItemResponse, len(page.Items))
		for i, c := range page.Items {
			items[i] = newClientListItemResponse(c)
		}
		writeJSON(w, http.StatusOK, Page[clientListItemResponse]{Items: items, NextCursor: page.NextCursor})
	}
}

func createClientHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body clientBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		if errs := body.validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		c, err := st.CreateClient(r.Context(), body.toInput())
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, newClientResponse(c))
	}
}

func getClientHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		c, err := st.GetClient(r.Context(), r.PathValue("clientId"))
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newClientResponse(c))
	}
}

func updateClientHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		clientID := r.PathValue("clientId")
		current, err := st.GetClient(r.Context(), clientID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var patch clientPatch
		if err := decodeJSON(r, &patch); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		in := patch.applyTo(current)
		if errs := (clientBody{LegalName: in.LegalName, DisplayName: in.DisplayName}).validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		updated, err := st.UpdateClient(r.Context(), clientID, in)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newClientResponse(updated))
	}
}

func deleteClientHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		if err := st.DeleteClient(r.Context(), r.PathValue("clientId")); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// ---------------------------------------------------------------------------------------------
// Client contacts
//
// Task 5.12: authorisers appear on the cover of every report for this client's engagements, which
// is why they are structured data rather than free text -- api/openapi.yaml's own words for it.
// Reading follows GET /clients/{clientId}'s own authorization (both roles); replacing the whole
// list is client management, admin only, same as create/update/delete above.
// ---------------------------------------------------------------------------------------------

// clientContactResponse is api/openapi.yaml's ClientContact schema.
type clientContactResponse struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Email        *string `json:"email"`
	Phone        *string `json:"phone"`
	Role         string  `json:"role"`
	IsAuthorizer bool    `json:"is_authorizer"`
}

func newClientContactResponses(contacts []store.ClientContact) []clientContactResponse {
	resp := make([]clientContactResponse, len(contacts))
	for i, c := range contacts {
		resp[i] = clientContactResponse{
			ID: c.ID, Name: c.Name, Email: c.Email, Phone: c.Phone, Role: c.Role, IsAuthorizer: c.IsAuthorizer,
		}
	}
	return resp
}

func listClientContactsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		clientID := r.PathValue("clientId")
		if _, err := st.GetClient(r.Context(), clientID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		contacts, err := st.ListClientContacts(r.Context(), clientID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newClientContactResponses(contacts))
	}
}

type clientContactBody struct {
	Name         string  `json:"name"`
	Email        *string `json:"email"`
	Phone        *string `json:"phone"`
	Role         string  `json:"role"`
	IsAuthorizer bool    `json:"is_authorizer"`
}

func replaceClientContactsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		clientID := r.PathValue("clientId")
		if _, err := st.GetClient(r.Context(), clientID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body []clientContactBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}

		in := make([]store.ClientContactInput, len(body))
		var errs []FieldError
		for i, b := range body {
			if b.Name == "" {
				errs = append(errs, FieldError{Field: fmt.Sprintf("%d.name", i), Code: "required", Message: "name is required"})
			}
			in[i] = store.ClientContactInput{Name: b.Name, Email: b.Email, Phone: b.Phone, Role: b.Role, IsAuthorizer: b.IsAuthorizer}
		}
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		contacts, err := st.ReplaceClientContacts(r.Context(), clientID, in)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newClientContactResponses(contacts))
	}
}

// ---------------------------------------------------------------------------------------------
// Engagement
// ---------------------------------------------------------------------------------------------

// engagementResponse is api/openapi.yaml's Engagement schema.
type engagementResponse struct {
	ID              string   `json:"id"`
	ClientID        string   `json:"client_id"`
	Code            string   `json:"code"`
	Title           string   `json:"title"`
	Status          string   `json:"status"`
	LeadUserID      *string  `json:"lead_user_id"`
	StartsOn        *string  `json:"starts_on"`
	EndsOn          *string  `json:"ends_on"`
	TestWindowStart *string  `json:"test_window_start"`
	TestWindowEnd   *string  `json:"test_window_end"`
	SourceIPs       []string `json:"source_ips"`
	Timezone        string   `json:"timezone"`
	ReportLocale    string   `json:"report_locale"`
	PortalProfileID *string  `json:"portal_profile_id"`
	ScopeText       string   `json:"scope_text"`
	MethodologyText string   `json:"methodology_text"`
	RetentionUntil  *string  `json:"retention_until"`
	RetentionOwner  string   `json:"retention_owner"`

	// ClientFixDeclaredFindings is how many of this engagement's findings the client has declared
	// fixed or mitigated and not withdrawn (ADR 0021). It is the pentester's cue for what to
	// reverify, and it changes nothing the report asserts.
	ClientFixDeclaredFindings int `json:"client_fix_declared_findings"`

	ReportOpeningTitle   string `json:"report_opening_title"`
	ReportOpeningText    string `json:"report_opening_text"`
	ConfidentialityText  string `json:"confidentiality_text"`
	ScopeLimitationsText string `json:"scope_limitations_text"`
	TestTypeNotes        string `json:"test_type_notes"`
	ObjectiveText        string `json:"objective_text"`
	LegalNotesText       string `json:"legal_notes_text"`
	ContactInfoText      string `json:"contact_info_text"`
	ConclusionText       string `json:"conclusion_text"`

	// HasCoverImage/HasHeaderImage report only whether this engagement has its own override, the
	// same reasoning installationSettingsResponse's own fields already establish; the bytes
	// themselves are served by GET .../cover-image and .../header-image. HeaderImagePosition is
	// nullable here (unlike InstallationSettings' own, always-set field): null means this
	// engagement inherits the installation's own side.
	HasCoverImage       bool    `json:"has_cover_image"`
	HasHeaderImage      bool    `json:"has_header_image"`
	HeaderImagePosition *string `json:"header_image_position"`

	CreatedAt string `json:"created_at"`
}

func newEngagementResponse(e store.Engagement) engagementResponse {
	sourceIPs := e.SourceIPs
	if sourceIPs == nil {
		sourceIPs = []string{}
	}
	return engagementResponse{
		ID: e.ID, ClientID: e.ClientID, Code: e.Code, Title: e.Title, Status: string(e.Status),
		LeadUserID: e.LeadUserID, StartsOn: e.StartsOn, EndsOn: e.EndsOn,
		TestWindowStart: e.TestWindowStart, TestWindowEnd: e.TestWindowEnd, SourceIPs: sourceIPs,
		Timezone: e.Timezone, ReportLocale: e.ReportLocale, PortalProfileID: e.PortalProfileID,
		ScopeText: e.ScopeText, MethodologyText: e.MethodologyText, RetentionUntil: e.RetentionUntil,
		RetentionOwner:       e.RetentionOwner,
		ReportOpeningTitle:   e.ReportOpeningTitle,
		ReportOpeningText:    e.ReportOpeningText,
		ConfidentialityText:  e.ConfidentialityText,
		ScopeLimitationsText: e.ScopeLimitationsText,
		TestTypeNotes:        e.TestTypeNotes,
		ObjectiveText:        e.ObjectiveText,
		LegalNotesText:       e.LegalNotesText,
		ContactInfoText:      e.ContactInfoText,
		ConclusionText:       e.ConclusionText,
		HasCoverImage:        e.CoverImagePath != nil,
		HasHeaderImage:       e.HeaderImagePath != nil,
		HeaderImagePosition:  e.HeaderImagePosition,
		CreatedAt:            e.CreatedAt,
	}
}

// engagementListItemResponse is api/openapi.yaml's EngagementListItem, GET /engagements' own item
// shape: an Engagement plus finding counters computed for the page only (task UI-05a). GET
// /engagements/{id}, POST and PATCH all keep using the plain engagementResponse -- the counters
// exist nowhere else, matching store.EngagementListItem's own separation from store.Engagement.
type engagementListItemResponse struct {
	engagementResponse
	FindingCount   int            `json:"finding_count"`
	SeverityCounts map[string]int `json:"severity_counts"`
	LastActivityAt string         `json:"last_activity_at"`
}

func newEngagementListItemResponse(item store.EngagementListItem) engagementListItemResponse {
	// item.SeverityCounts already carries all five domain.Severity keys (store.zeroSeverityCounts),
	// whether or not the engagement has any finding; this only converts the key type for JSON.
	severityCounts := make(map[string]int, len(item.SeverityCounts))
	for severity, count := range item.SeverityCounts {
		severityCounts[string(severity)] = count
	}
	return engagementListItemResponse{
		engagementResponse: newEngagementResponse(item.Engagement),
		FindingCount:       item.FindingCount,
		SeverityCounts:     severityCounts,
		LastActivityAt:     item.LastActivityAt,
	}
}

// engagementBody is api/openapi.yaml's EngagementInput, decoded for create.
type engagementBody struct {
	ClientID        string   `json:"client_id"`
	Title           string   `json:"title"`
	Status          string   `json:"status"`
	LeadUserID      *string  `json:"lead_user_id"`
	StartsOn        *string  `json:"starts_on"`
	EndsOn          *string  `json:"ends_on"`
	TestWindowStart *string  `json:"test_window_start"`
	TestWindowEnd   *string  `json:"test_window_end"`
	SourceIPs       []string `json:"source_ips"`
	Timezone        string   `json:"timezone"`
	ReportLocale    string   `json:"report_locale"`
	PortalProfileID *string  `json:"portal_profile_id"`
	ScopeText       string   `json:"scope_text"`
	MethodologyText string   `json:"methodology_text"`
	RetentionUntil  *string  `json:"retention_until"`
	RetentionOwner  string   `json:"retention_owner"`

	ReportOpeningTitle   string `json:"report_opening_title"`
	ReportOpeningText    string `json:"report_opening_text"`
	ConfidentialityText  string `json:"confidentiality_text"`
	ScopeLimitationsText string `json:"scope_limitations_text"`
	TestTypeNotes        string `json:"test_type_notes"`
	ObjectiveText        string `json:"objective_text"`
	LegalNotesText       string `json:"legal_notes_text"`
	ContactInfoText      string `json:"contact_info_text"`
	ConclusionText       string `json:"conclusion_text"`
}

func (b engagementBody) toInput() store.EngagementInput {
	return store.EngagementInput{
		ClientID: b.ClientID, Title: b.Title, Status: domain.EngagementStatus(b.Status),
		LeadUserID: b.LeadUserID, StartsOn: b.StartsOn, EndsOn: b.EndsOn,
		TestWindowStart: b.TestWindowStart, TestWindowEnd: b.TestWindowEnd, SourceIPs: b.SourceIPs,
		Timezone: b.Timezone, ReportLocale: b.ReportLocale, PortalProfileID: b.PortalProfileID,
		ScopeText: b.ScopeText, MethodologyText: b.MethodologyText, RetentionUntil: b.RetentionUntil,
		RetentionOwner:       b.RetentionOwner,
		ReportOpeningTitle:   b.ReportOpeningTitle,
		ReportOpeningText:    b.ReportOpeningText,
		ConfidentialityText:  b.ConfidentialityText,
		ScopeLimitationsText: b.ScopeLimitationsText,
		TestTypeNotes:        b.TestTypeNotes,
		ObjectiveText:        b.ObjectiveText,
		LegalNotesText:       b.LegalNotesText,
		ContactInfoText:      b.ContactInfoText,
		ConclusionText:       b.ConclusionText,
	}
}

// supportedReportLocales mirrors internal/report/labels.go's own reportCatalogues: the locales that
// package ships a complete Labels catalogue for. It is a literal set here rather than an import of
// that package's internals, the same choice optionalReportProfileSectionKeys already makes in
// profile.go for the same reason -- and it is deliberately not i18n.AvailableLocales, which answers
// a different question (which interface catalogue exists), one internal/report's own doc comment
// says must never be confused with this one. A third report locale is a code change in both places.
//
// ResolveLabels falls back to English for anything outside this set, silently, which is exactly what
// report_locale being a free-text field used to produce: a pentester typing "portugues" got an
// English report and no error anywhere.
var supportedReportLocales = []string{"en", "pt-BR"}

// canonicalReportLocale reports whether locale names a supported report locale, and returns that
// locale's own canonical spelling.
//
// The comparison is case-insensitive because a BCP 47 tag is case-insensitive by specification
// (RFC 5646 section 2.1.1), but the canonical spelling is what gets stored, because reportCatalogues
// is an exact-keyed map: "pt-br" is a valid way to name the locale and would pass any honest
// validation, then miss the catalogue and render English anyway. Accepting the tag and storing the
// spelling that resolves is what keeps validation and rendering from disagreeing -- task
// LOCALE-MATCH was this same mismatch one layer down, in technique content.
func canonicalReportLocale(locale string) (string, bool) {
	for _, supported := range supportedReportLocales {
		if strings.EqualFold(locale, supported) {
			return supported, true
		}
	}
	return "", false
}

// validate checks the fields EngagementInput requires and, for status, that a value supplied at
// all is one the schema's CHECK constraint allows -- an empty status is left to
// store.CreateEngagement's own default, but a non-empty, invalid one is refused here rather than
// surfacing as an opaque constraint-violation 500 from the database.
func (b engagementBody) validate() []FieldError {
	var errs []FieldError
	if b.ClientID == "" {
		errs = append(errs, FieldError{Field: "client_id", Code: "required", Message: "client_id is required"})
	}
	if b.Title == "" {
		errs = append(errs, FieldError{Field: "title", Code: "required", Message: "title is required"})
	}
	if b.Status != "" {
		if _, err := domain.ParseEngagementStatus(b.Status); err != nil {
			errs = append(errs, FieldError{Field: "status", Code: "invalid", Message: "status is not a recognized value"})
		}
	}
	if b.ReportLocale != "" {
		if _, ok := canonicalReportLocale(b.ReportLocale); !ok {
			errs = append(errs, FieldError{
				Field: "report_locale", Code: "invalid", Message: "report_locale is not a supported report locale",
			})
		}
	}
	if err := validateTimezone(b.Timezone); err != nil {
		errs = append(errs, *err)
	}
	errs = append(errs, validateTestWindow(b.TestWindowStart, b.TestWindowEnd)...)
	return errs
}

// testWindowLayout is the shape a declared test window has: wall time, no zone, exactly what a
// datetime-local produces and what the column holds (task THE-WINDOW-IS-NOT-A-TIMESTAMP).
const testWindowLayout = "2006-01-02T15:04"

// validateTestWindow refuses a test window that is not wall time in that shape, naming whichever
// end failed.
//
// Nothing validated these before, so the API accepted "banana" in both and printed it in the
// document the client receives. Parsed rather than pattern-matched, so a shape that looks right and
// names no real moment -- 2026-02-31T09:00 -- is refused too.
//
// Write only, deliberately. An installation holds windows written when nothing checked, and
// validating on read would break screens that work today: criterion 3 of that task is a test that
// such a row stays readable, listable and renderable. A value already stored is never rewritten by
// this.
//
// Seconds are not accepted and that is not an oversight: a datetime-local does not produce them,
// and accepting a second shape would mean two spellings of the same declaration in one column.
func validateTestWindow(start, end *string) []FieldError {
	var errs []FieldError
	for _, side := range []struct {
		field string
		value *string
	}{{"test_window_start", start}, {"test_window_end", end}} {
		if side.value == nil || *side.value == "" {
			continue
		}
		if _, err := time.Parse(testWindowLayout, *side.value); err != nil {
			errs = append(errs, FieldError{
				Field: side.field, Code: "invalid",
				Message: side.field + " must be wall time in the engagement's own timezone," +
					" as YYYY-MM-DDTHH:MM, for example 2026-07-31T09:00. It is not an instant and" +
					" carries no offset: the engagement's timezone is what gives it meaning",
			})
		}
	}
	return errs
}

// validateTimezone refuses a timezone the IANA database does not know (task
// THE-WINDOW-SAYS-WHICH-CLOCK-IT-MEANS). The field was free text with no check anywhere, and it is
// the label printed beside the test window in the report the client receives: a label nothing ever
// compared against a real zone can say one thing while the hours mean another.
//
// Asked of the database rather than of a list in this file, so the set of accepted values is
// whatever the Go runtime can actually load -- and the binary carries that database itself, because
// the production image has no zoneinfo (see the time/tzdata import in cmd/peart).
//
// Empty is accepted and is not a zone: CreateEngagement fills it with UTC, and a PATCH that does not
// carry the field never reaches here at all.
func validateTimezone(name string) *FieldError {
	if name == "" {
		return nil
	}
	if _, err := time.LoadLocation(name); err != nil {
		return &FieldError{
			Field: "timezone", Code: "invalid",
			Message: "timezone must be an IANA zone identifier, for example America/Sao_Paulo or UTC",
		}
	}
	return nil
}

// engagementPatch is EngagementInput decoded with every field optional, for PATCH: see clientPatch.
type engagementPatch struct {
	ClientID *string `json:"client_id"`
	Title    *string `json:"title"`
	Status   *string `json:"status"`
	// LeadUserID is decoded only to be refused. The field moved to PUT .../members (task
	// THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT), and a client that still sends one has to be told where it
	// went. Declared here, the handler answers the "moved" FieldError naming the new route; dropped
	// from the struct, the refusal would be the generic undeclared-field one, which names no
	// destination. Until task THE-BODY-IS-REFUSED-WHEN-IT-CARRIES-WHAT-NOBODY-DECLARED the reason
	// was stronger still, because an undeclared field was dropped in silence and the client saw a
	// 200. LeadUserIDSet distinguishes a body that carried the field, null included, from one that
	// did not.
	LeadUserID      *string  `json:"lead_user_id"`
	LeadUserIDSet   bool     `json:"-"`
	StartsOn        *string  `json:"starts_on"`
	EndsOn          *string  `json:"ends_on"`
	TestWindowStart *string  `json:"test_window_start"`
	TestWindowEnd   *string  `json:"test_window_end"`
	SourceIPs       []string `json:"source_ips"`
	SourceIPsSet    bool     `json:"-"`
	Timezone        *string  `json:"timezone"`
	ReportLocale    *string  `json:"report_locale"`
	PortalProfileID *string  `json:"portal_profile_id"`
	ScopeText       *string  `json:"scope_text"`
	MethodologyText *string  `json:"methodology_text"`
	RetentionUntil  *string  `json:"retention_until"`
	RetentionOwner  *string  `json:"retention_owner"`

	ReportOpeningTitle   *string `json:"report_opening_title"`
	ReportOpeningText    *string `json:"report_opening_text"`
	ConfidentialityText  *string `json:"confidentiality_text"`
	ScopeLimitationsText *string `json:"scope_limitations_text"`
	TestTypeNotes        *string `json:"test_type_notes"`
	ObjectiveText        *string `json:"objective_text"`
	LegalNotesText       *string `json:"legal_notes_text"`
	ContactInfoText      *string `json:"contact_info_text"`
	ConclusionText       *string `json:"conclusion_text"`
}

// UnmarshalJSON tracks whether source_ips was present in the body at all, distinct from present-
// but-empty (clearing the list) and absent (leaving it alone) -- a plain nil slice cannot tell
// those two apart on its own.
func (p *engagementPatch) UnmarshalJSON(data []byte) error {
	type alias engagementPatch
	var a alias
	// Strict here too, and this is the only place it has to be repeated: the decoder handed this
	// method the bytes and stopped deciding anything, so jsonbody.Decode's own DisallowUnknownFields
	// never reached inside. The set of known keys is this struct's own tags, read by the standard
	// library; a list written by hand here would be a second declaration of the same thing and would
	// fall behind the first field someone adds above.
	if err := jsonbody.DecodeFrom(bytes.NewReader(data), &a); err != nil {
		return err
	}
	*p = engagementPatch(a)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	_, p.SourceIPsSet = raw["source_ips"]
	_, p.LeadUserIDSet = raw["lead_user_id"]
	return nil
}

func (p engagementPatch) applyTo(e store.Engagement) store.EngagementInput {
	in := store.EngagementInput{
		ClientID: e.ClientID, Title: e.Title, Status: e.Status, LeadUserID: e.LeadUserID,
		StartsOn: e.StartsOn, EndsOn: e.EndsOn, TestWindowStart: e.TestWindowStart,
		TestWindowEnd: e.TestWindowEnd, SourceIPs: e.SourceIPs, Timezone: e.Timezone,
		ReportLocale: e.ReportLocale, PortalProfileID: e.PortalProfileID, ScopeText: e.ScopeText,
		MethodologyText: e.MethodologyText, RetentionUntil: e.RetentionUntil,
		RetentionOwner:       e.RetentionOwner,
		ReportOpeningTitle:   e.ReportOpeningTitle,
		ReportOpeningText:    e.ReportOpeningText,
		ConfidentialityText:  e.ConfidentialityText,
		ScopeLimitationsText: e.ScopeLimitationsText,
		TestTypeNotes:        e.TestTypeNotes,
		ObjectiveText:        e.ObjectiveText,
		LegalNotesText:       e.LegalNotesText,
		ContactInfoText:      e.ContactInfoText,
		ConclusionText:       e.ConclusionText,
	}
	if p.ClientID != nil {
		in.ClientID = *p.ClientID
	}
	if p.Title != nil {
		in.Title = *p.Title
	}
	if p.Status != nil {
		in.Status = domain.EngagementStatus(*p.Status)
	}
	if p.StartsOn != nil {
		in.StartsOn = p.StartsOn
	}
	if p.EndsOn != nil {
		in.EndsOn = p.EndsOn
	}
	if p.TestWindowStart != nil {
		in.TestWindowStart = p.TestWindowStart
	}
	if p.TestWindowEnd != nil {
		in.TestWindowEnd = p.TestWindowEnd
	}
	if p.SourceIPsSet {
		in.SourceIPs = p.SourceIPs
	}
	if p.Timezone != nil {
		in.Timezone = *p.Timezone
	}
	if p.ReportLocale != nil {
		in.ReportLocale = *p.ReportLocale
	}
	if p.PortalProfileID != nil {
		in.PortalProfileID = p.PortalProfileID
	}
	if p.ScopeText != nil {
		in.ScopeText = *p.ScopeText
	}
	if p.MethodologyText != nil {
		in.MethodologyText = *p.MethodologyText
	}
	if p.RetentionUntil != nil {
		in.RetentionUntil = p.RetentionUntil
	}
	if p.RetentionOwner != nil {
		in.RetentionOwner = *p.RetentionOwner
	}
	if p.ReportOpeningTitle != nil {
		in.ReportOpeningTitle = *p.ReportOpeningTitle
	}
	if p.ReportOpeningText != nil {
		in.ReportOpeningText = *p.ReportOpeningText
	}
	if p.ConfidentialityText != nil {
		in.ConfidentialityText = *p.ConfidentialityText
	}
	if p.ScopeLimitationsText != nil {
		in.ScopeLimitationsText = *p.ScopeLimitationsText
	}
	if p.TestTypeNotes != nil {
		in.TestTypeNotes = *p.TestTypeNotes
	}
	if p.ObjectiveText != nil {
		in.ObjectiveText = *p.ObjectiveText
	}
	if p.LegalNotesText != nil {
		in.LegalNotesText = *p.LegalNotesText
	}
	if p.ContactInfoText != nil {
		in.ContactInfoText = *p.ContactInfoText
	}
	if p.ConclusionText != nil {
		in.ConclusionText = *p.ConclusionText
	}
	return in
}

func listEngagementsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		limit := ParseLimit(r.URL.Query().Get("limit"))
		after, err := DecodeCursor(r.URL.Query().Get("cursor"))
		if err != nil {
			WriteProblem(w, ValidationFailed("invalid cursor", nil))
			return
		}

		status := r.URL.Query().Get("status")
		if status != "" {
			if _, err := domain.ParseEngagementStatus(status); err != nil {
				WriteProblem(w, ValidationFailed("invalid status", []FieldError{
					{Field: "status", Code: "invalid", Message: "status is not a recognized value"},
				}))
				return
			}
		}

		filter := store.EngagementFilter{ClientID: r.URL.Query().Get("client_id"), Status: domain.EngagementStatus(status)}
		// A pentester sees only engagements they are a member of; an admin's Actor never has this
		// filter narrowed, per docs/security.md section 3.4.
		if actor.Role != domain.UserRoleAdmin {
			filter.MemberUserID = actor.UserID
		}

		engagements, err := st.ListEngagements(r.Context(), filter, after, limit+1)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		page := NewPage(engagements, limit, func(item store.EngagementListItem) string { return item.ID })
		items := make([]engagementListItemResponse, len(page.Items))
		for i, item := range page.Items {
			items[i] = newEngagementListItemResponse(item)
		}
		writeJSON(w, http.StatusOK, Page[engagementListItemResponse]{Items: items, NextCursor: page.NextCursor})
	}
}

func createEngagementHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body engagementBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		if errs := body.validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}
		if canonical, ok := canonicalReportLocale(body.ReportLocale); ok {
			body.ReportLocale = canonical
		}

		e, err := st.CreateEngagement(r.Context(), body.toInput())
		if err != nil {
			// Creation writes the lead's membership row with the lead (task
			// THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT), so it now refuses an account that cannot hold one.
			// Named on lead_user_id because that is the only field of this body that can carry a
			// user id: the caller is told which value to fix, not that something was wrong.
			if errors.Is(err, store.ErrUnknownMember) {
				WriteProblem(w, ValidationFailed("validation failed", []FieldError{
					{Field: "lead_user_id", Code: "invalid", Message: "lead_user_id does not name an internal account"},
				}))
				return
			}
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, newEngagementResponse(e))
	}
}

func getEngagementHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		e, err := requireEngagement(r.Context(), st, actor, r.PathValue("engagementId"))
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		out := newEngagementResponse(e)
		// Read here rather than inside newEngagementResponse: that constructor is pure over
		// store.Engagement and shared by several callers, and this needs the database.
		declared, err := st.CountClientFixDeclaredFindings(r.Context(), e.ID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		out.ClientFixDeclaredFindings = declared
		writeJSON(w, http.StatusOK, out)
	}
}

func updateEngagementHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		engagementID := r.PathValue("engagementId")
		current, err := requireEngagement(r.Context(), st, actor, engagementID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var patch engagementPatch
		if err := decodeJSON(r, &patch); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		if patch.LeadUserIDSet {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "lead_user_id", Code: "moved", Message: "the lead is set by PUT /engagements/{engagementId}" +
					"/members, together with the member list: the lead has to be one of the members, and one" +
					" request writing both is what keeps that true"},
			}))
			return
		}
		in := patch.applyTo(current)
		// report_locale is validated only when this request actually carried one: an engagement
		// stored before this field was validated may hold anything, and a PATCH of some other field
		// must not start failing over a value it never touched. Setting it is what has to be a
		// supported locale.
		toValidate := engagementBody{ClientID: in.ClientID, Title: in.Title, Status: string(in.Status)}
		if patch.ReportLocale != nil {
			toValidate.ReportLocale = *patch.ReportLocale
		}
		// Same reasoning as report_locale directly above, and it matters more here: an engagement
		// stored before timezone was checked may hold anything, and a PATCH of some other field must
		// not start failing over a value it never touched. Setting it is what has to be a real zone.
		if patch.Timezone != nil {
			toValidate.Timezone = *patch.Timezone
		}
		// Same reasoning once more, and the same shape: a window stored before this was checked must
		// not make a patch of some other field start failing. Setting one is what has to be wall
		// time.
		toValidate.TestWindowStart = patch.TestWindowStart
		toValidate.TestWindowEnd = patch.TestWindowEnd
		if errs := toValidate.validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}
		if patch.ReportLocale != nil {
			if canonical, ok := canonicalReportLocale(in.ReportLocale); ok {
				in.ReportLocale = canonical
			}
		}

		updated, err := st.UpdateEngagement(r.Context(), engagementID, in)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newEngagementResponse(updated))
	}
}

// ---------------------------------------------------------------------------------------------
// Engagement members
//
// Task 5.12: "o vínculo de pentester a engajamento não é cosmético... quem não é membro não vê o
// engajamento." requireEngagement (above) is what actually enforces that, for every route that
// takes an engagementId; these two routes are how the membership rows it reads get written and
// read back. Assignment itself is admin only, the same reasoning as engagement management: a
// pentester decides nothing about who else is on their own engagement.
// ---------------------------------------------------------------------------------------------

// engagementMemberResponse is api/openapi.yaml's EngagementMember schema. DeactivatedAt rides on
// the member row rather than being crossed against GET /users by the client, for the reason
// store.EngagementMember's own comment gives: a label resolved from a second response is a label
// that depends on which request landed first. It is not is_active, which answers a different
// question and would call an invited account deactivated (ADR 0025).
type engagementMemberResponse struct {
	UserID        string  `json:"user_id"`
	DisplayName   string  `json:"display_name"`
	DeactivatedAt *string `json:"deactivated_at"`
	AddedAt       string  `json:"added_at"`
}

func newEngagementMemberResponses(members []store.EngagementMember) []engagementMemberResponse {
	resp := make([]engagementMemberResponse, len(members))
	for i, m := range members {
		resp[i] = engagementMemberResponse{
			UserID: m.UserID, DisplayName: m.DisplayName, DeactivatedAt: m.DeactivatedAt, AddedAt: m.AddedAt,
		}
	}
	return resp
}

func listEngagementMembersHandler(st *store.Store) http.HandlerFunc {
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

		members, err := st.ListEngagementMembers(r.Context(), engagementID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newEngagementMemberResponses(members))
	}
}

func replaceEngagementMembersHandler(st *store.Store) http.HandlerFunc {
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

		var body struct {
			UserIDs    []string `json:"user_ids"`
			LeadUserID *string  `json:"lead_user_id"`
		}
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}

		members, err := st.SetEngagementMembers(r.Context(), engagementID, body.UserIDs, body.LeadUserID)
		if err != nil {
			switch {
			case errors.Is(err, store.ErrUnknownMember):
				WriteProblem(w, ValidationFailed("validation failed", []FieldError{
					{Field: "user_ids", Code: "invalid", Message: "one or more user_ids do not name an internal account"},
				}))
			case errors.Is(err, store.ErrLeadNotMember):
				WriteProblem(w, ValidationFailed("validation failed", []FieldError{
					{Field: "lead_user_id", Code: "not_a_member", Message: "the lead must be one of the user_ids" +
						" sent with it: a lead who is not a member cannot see the engagement they lead"},
				}))
			case errors.Is(err, store.ErrLeadRemoved):
				WriteProblem(w, ValidationFailed("validation failed", []FieldError{
					{Field: "lead_user_id", Code: "lead_removed", Message: "this would remove the current lead from" +
						" the engagement without naming another: send lead_user_id naming one of the user_ids," +
						" or keep the current lead among them"},
				}))
			default:
				WriteProblem(w, storeErrorProblem(r.Context(), err))
			}
			return
		}
		writeJSON(w, http.StatusOK, newEngagementMemberResponses(members))
	}
}

// purgeEngagementHandler exposes store.PurgeEngagement, docs/security.md section 10's expurgo:
// irreversible, confirmed by the caller typing the engagement's own code back, admin only per
// api/openapi.yaml's own description. The confirmation mismatch is reported as a field error on
// confirm_code rather than through storeErrorProblem's generic switch, the same way
// replaceEngagementMembersHandler reports ErrUnknownMember on user_ids: both name the one field the
// caller needs to fix, which a bare 422 with no detail would not.
func purgeEngagementHandler(st *store.Store, evidenceRoot, renditionRoot, reportRoot string) http.HandlerFunc {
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

		var body struct {
			ConfirmCode string `json:"confirm_code"`
		}
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}

		_, err := st.PurgeEngagement(r.Context(), engagementID, body.ConfirmCode, actor.UserID, store.PurgeOptions{
			EvidenceRoot: evidenceRoot, RenditionRoot: renditionRoot, ReportRoot: reportRoot,
		})
		if err != nil {
			if errors.Is(err, store.ErrPurgeConfirmationMismatch) {
				WriteProblem(w, ValidationFailed("validation failed", []FieldError{
					{Field: "confirm_code", Code: "invalid", Message: "confirm_code does not match the engagement code"},
				}))
				return
			}
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// cloneEngagementRequest is api/openapi.yaml's EngagementCloneRequest: title, the only field a
// caller may supply, overrides the source's own title when present and non-empty; omitted or empty
// falls back to the source's title unchanged.
type cloneEngagementRequest struct {
	Title string `json:"title"`
}

// cloneEngagementHandler is task CLONE-A1's own route, AdminOnly() for the same reason
// createEngagementHandler is: an engagement, cloned or created from scratch, is not one pentester's
// call to make alone. requireEngagement, not a bare id check, so a nonexistent source id and one a
// non-admin merely cannot see would read identically -- moot for an admin, who is never membership
// restricted, but the same negation-by-default shape every other engagement-scoped route already has.
func cloneEngagementHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		sourceID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, sourceID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body cloneEngagementRequest
		if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		var newTitle *string
		if body.Title != "" {
			newTitle = &body.Title
		}

		clone, err := st.CloneEngagement(r.Context(), sourceID, newTitle, &actor.UserID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, newEngagementResponse(clone))
	}
}

// ---------------------------------------------------------------------------------------------
// Asset
// ---------------------------------------------------------------------------------------------

// assetResponse is api/openapi.yaml's Asset schema.
type assetResponse struct {
	ID           string `json:"id"`
	EngagementID string `json:"engagement_id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	KindOther    string `json:"kind_other"`
	TestType     string `json:"test_type"`
	ScopeText    string `json:"scope_text"`
	Position     int    `json:"position"`
}

func newAssetResponse(a store.Asset) assetResponse {
	return assetResponse{
		ID: a.ID, EngagementID: a.EngagementID, Name: a.Name, Kind: string(a.Kind),
		KindOther: a.KindOther, TestType: string(a.TestType), ScopeText: a.ScopeText, Position: a.Position,
	}
}

// assetBody is api/openapi.yaml's AssetInput, decoded for create.
type assetBody struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	KindOther string `json:"kind_other"`
	TestType  string `json:"test_type"`
	ScopeText string `json:"scope_text"`
	Position  int    `json:"position"`
}

func (b assetBody) toInput() store.AssetInput {
	return store.AssetInput{
		Name: b.Name, Kind: domain.AssetKind(b.Kind), KindOther: b.KindOther,
		TestType: domain.TestType(b.TestType), ScopeText: b.ScopeText, Position: b.Position,
	}
}

// validate checks the fields AssetInput requires: name and kind, kind itself must be one of the
// schema's eight values, and kind_other must be supplied when kind is "other" -- the spec's own
// description for that field, enforced here rather than left to the CHECK the database has no
// equivalent constraint for.
func (b assetBody) validate() []FieldError {
	var errs []FieldError
	if b.Name == "" {
		errs = append(errs, FieldError{Field: "name", Code: "required", Message: "name is required"})
	}
	kind, err := domain.ParseAssetKind(b.Kind)
	if err != nil {
		errs = append(errs, FieldError{Field: "kind", Code: "invalid", Message: "kind is not a recognized value"})
	} else if kind == domain.AssetKindOther && b.KindOther == "" {
		errs = append(errs, FieldError{Field: "kind_other", Code: "required", Message: "kind_other is required when kind is other"})
	}
	if b.TestType != "" {
		if _, err := domain.ParseTestType(b.TestType); err != nil {
			errs = append(errs, FieldError{Field: "test_type", Code: "invalid", Message: "test_type is not a recognized value"})
		}
	}
	return errs
}

// assetPatch is AssetInput decoded with every field optional, for PATCH: see clientPatch.
type assetPatch struct {
	Name      *string `json:"name"`
	Kind      *string `json:"kind"`
	KindOther *string `json:"kind_other"`
	TestType  *string `json:"test_type"`
	ScopeText *string `json:"scope_text"`
	Position  *int    `json:"position"`
}

func (p assetPatch) applyTo(a store.Asset) store.AssetInput {
	in := store.AssetInput{
		Name: a.Name, Kind: a.Kind, KindOther: a.KindOther, TestType: a.TestType,
		ScopeText: a.ScopeText, Position: a.Position,
	}
	if p.Name != nil {
		in.Name = *p.Name
	}
	if p.Kind != nil {
		in.Kind = domain.AssetKind(*p.Kind)
	}
	if p.KindOther != nil {
		in.KindOther = *p.KindOther
	}
	if p.TestType != nil {
		in.TestType = domain.TestType(*p.TestType)
	}
	if p.ScopeText != nil {
		in.ScopeText = *p.ScopeText
	}
	if p.Position != nil {
		in.Position = *p.Position
	}
	return in
}

func listAssetsHandler(st *store.Store) http.HandlerFunc {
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

		assets, err := st.ListAssets(r.Context(), engagementID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		items := make([]assetResponse, len(assets))
		for i, a := range assets {
			items[i] = newAssetResponse(a)
		}
		writeJSON(w, http.StatusOK, items)
	}
}

func createAssetHandler(st *store.Store) http.HandlerFunc {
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

		var body assetBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		if errs := body.validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		a, err := st.CreateAsset(r.Context(), engagementID, body.toInput())
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, newAssetResponse(a))
	}
}

func updateAssetHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		engagementID, assetID := r.PathValue("engagementId"), r.PathValue("assetId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		current, err := st.GetAsset(r.Context(), engagementID, assetID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var patch assetPatch
		if err := decodeJSON(r, &patch); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		in := patch.applyTo(current)
		if errs := (assetBody{Name: in.Name, Kind: string(in.Kind), KindOther: in.KindOther}).validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		updated, err := st.UpdateAsset(r.Context(), engagementID, assetID, in)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newAssetResponse(updated))
	}
}

// deleteAssetHandler is DELETE /engagements/{engagementId}/assets/{assetId}. ?confirm=true is the
// caller's acknowledgement that the asset has findings, none of them published, that will be
// deleted along with it -- store.DeleteAsset enforces the same three-way split
// (store.ErrAssetHasPublishedFindings unconditionally refuses; store.ErrAssetDeleteConfirmationRequired
// refuses only until this flag is set) regardless of what a client believes it already showed the
// pentester, since the confirmation UI itself is not this route's job to trust.
func deleteAssetHandler(st *store.Store, evidenceRoot string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		engagementID, assetID := r.PathValue("engagementId"), r.PathValue("assetId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		confirm := r.URL.Query().Get("confirm") == "true"
		if err := st.DeleteAsset(r.Context(), engagementID, assetID, confirm, evidenceRoot); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
