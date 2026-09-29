// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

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

// findingsCursor is the place a continuation token names, plus the fingerprint of the request that
// issued it.
//
// A place, not a count. It carries the last item served -- its gravity and its display identifier,
// which is exactly the key ReadService.ListFindings already sorts by -- and the next page begins at
// the first item strictly after it.
//
// It used to carry an offset, and an offset is a count of what went before rather than a position in
// the list. A finding that stopped being published between two requests shifted everything after it
// one place up, so the item at that offset was silently skipped and the walk came back short with
// nobody the wiser (task THE-CURSOR-NAMES-A-PLACE-NOT-A-COUNT). It is a narrow window, milliseconds
// wide, and it is the same defect this series has been removing everywhere else: a list that arrives
// incomplete looking complete.
//
// Naming a place has a second effect that falls out for free: the item the cursor names does not
// have to still exist. Resuming looks for the first item past that position in the order, so a
// cursor whose own finding was unpublished keeps working rather than refusing or repeating.
//
// The token stays opaque to the client. On the day this ordering descends into SQL -- severity in a
// column, a real keyset -- this pair is already the key that keyset needs, and the change stops
// being visible to anyone outside.
type findingsCursor struct {
	Gravity     int    `json:"gravity"`
	DisplayID   string `json:"display_id"`
	Fingerprint string `json:"fingerprint"`
}

// cursorChecksumBytes is how much of the payload's SHA-256 is framed in front of it.
//
// A checksum, deliberately, and not a keyed MAC. A cursor here is not a capability: it names a
// position inside a list this caller is already entitled to read in full, the scope comes from the
// session on every request, and forging one buys nothing that `limit` and a second request do not
// already give. What the checksum is for is catching a token that arrived corrupted or edited, so
// the answer is a refusal instead of a page from somewhere nobody asked about. Signing it would
// say, wrongly, that holding the token means something.
const cursorChecksumBytes = 8

var errInvalidCursor = errors.New("portal: cursor is not readable")

func encodeFindingsCursor(c findingsCursor) string {
	// Marshalling two exported fields of basic type cannot fail, and there is no half-written
	// cursor to propagate if the impossible happened.
	payload, _ := json.Marshal(c)
	sum := sha256.Sum256(payload)
	return base64.RawURLEncoding.EncodeToString(append(sum[:cursorChecksumBytes], payload...))
}

func decodeFindingsCursor(raw string) (findingsCursor, error) {
	framed, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(framed) <= cursorChecksumBytes {
		return findingsCursor{}, errInvalidCursor
	}
	payload := framed[cursorChecksumBytes:]
	sum := sha256.Sum256(payload)
	if !bytes.Equal(sum[:cursorChecksumBytes], framed[:cursorChecksumBytes]) {
		return findingsCursor{}, errInvalidCursor
	}
	var c findingsCursor
	if err := json.Unmarshal(payload, &c); err != nil {
		return findingsCursor{}, errInvalidCursor
	}
	if c.Gravity < 0 {
		return findingsCursor{}, errInvalidCursor
	}
	return c, nil
}

// resumeAfter returns the index of the first summary strictly past the place the cursor names, in
// the order the list is already sorted in.
//
// Strictly past, by the same two-part key the sort uses, so the item the cursor named is never
// served twice and the one after it is never skipped. Binary search because the slice is sorted:
// the walk costs nothing extra beyond the read the service already did.
//
// A cursor pointing past everything returns len(summaries), which is an empty final page and not an
// error: the list got shorter while it was being read, and there is honestly nothing left.
func resumeAfter(summaries []PortalFindingSummary, c findingsCursor) int {
	return sort.Search(len(summaries), func(i int) bool {
		g := findingGravity(summaries[i])
		if g != c.Gravity {
			return g > c.Gravity
		}
		return summaries[i].DisplayID > c.DisplayID
	})
}

// findingsFilterFingerprint identifies the result set a cursor was cut from: every filter that
// changes which findings are in the list, and nothing else.
//
// The severities are sorted first because ?severity=high&severity=low and ?severity=low&severity=high
// select the same findings in the same order, and two requests that mean the same thing must not
// disagree about whether a cursor belongs to them.
//
// The limit used to be part of this, and is not any more. It belonged when the cursor carried an
// offset, because an offset only means something against the page size that produced it; a place in
// the order means the same thing at any page size. Changing limit mid-walk is now an ordinary,
// valid request, which is what anyone integrating against an opaque cursor would expect.
func findingsFilterFingerprint(filter FindingFilter) string {
	severities := append([]string(nil), filter.Severity...)
	sort.Strings(severities)
	raw := strings.Join([]string{
		strings.Join(severities, ","),
		filter.Class,
		filter.VerificationStatus,
	}, "\x00")
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:cursorChecksumBytes])
}

// listFindingsHandler is GET /engagements/{engagementId}/findings.
//
// ReadService.ListFindings returns every published finding that matches the filter, and this
// handler is what cuts the page and says whether anything was left behind. It used to cut the same
// page and answer next_cursor: null regardless, which in this contract's language means "that was
// all" -- so an engagement with more than fifty published findings showed the client a short list
// that looked complete, and the front end's own collectAllPages, which follows next_cursor until it
// comes back null, stopped after one page believing it had everything.
//
// A response from here carries a cursor exactly when there is something past its last item, and
// following that cursor returns the rest, in order, without repeating or skipping -- including when
// findings stopped being published between one request and the next, because the cursor names the
// last item served rather than counting how many went before it. A last page that exactly fills the
// limit carries no cursor: there is nothing beyond it, and a token that leads only to an empty page
// would be a second way of saying "the end" that every caller would have to learn.
//
// Cost, unchanged and worth naming: each page still reads the whole engagement, because the service
// materialises everything before it can order it. That is what already happened; what is different
// is that the answer is now true.
func listFindingsHandler(readSvc *ReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _ := ActorFromContext(r.Context())
		filter := FindingFilter{
			Severity:           r.URL.Query()["severity"],
			Class:              r.URL.Query().Get("class"),
			VerificationStatus: r.URL.Query().Get("verification_status"),
		}
		limit := parseLimit(r)
		fingerprint := findingsFilterFingerprint(filter)

		var resume *findingsCursor
		if raw := r.URL.Query().Get("cursor"); raw != "" {
			c, err := decodeFindingsCursor(raw)
			if err != nil || c.Fingerprint != fingerprint {
				// The two causes, and only these two: a token that does not survive its own checksum,
				// and one cut from a different set of filters. Both refuse rather than restart,
				// because neither has a correct page to return and silently serving the first one
				// would be this task's own defect wearing different clothes.
				WriteProblem(w, BadRequest(
					"The cursor does not belong to this request. List again without a cursor."))
				return
			}
			resume = &c
		}

		summaries, err := readSvc.ListFindings(r.Context(), actor, r.PathValue("engagementId"), filter)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		start := 0
		if resume != nil {
			start = resumeAfter(summaries, *resume)
		}
		page := summaries[start:]
		var next *string
		if len(page) > limit {
			page = page[:limit]
			last := page[len(page)-1]
			token := encodeFindingsCursor(findingsCursor{
				Gravity: findingGravity(last), DisplayID: last.DisplayID, Fingerprint: fingerprint,
			})
			next = &token
		}

		items := make([]portalFindingSummaryResponse, len(page))
		for i, s := range page {
			items[i] = newPortalFindingSummaryResponse(s)
		}
		writeJSON(w, http.StatusOK, listFindingsResponse{Items: items, NextCursor: next})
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
	// ClientFixDeclaration is this client's own latest statement, absent when they have said
	// nothing, so their screen can read back what it last sent (ADR 0021).
	ClientFixDeclaration *declareFixResponse `json:"client_fix_declaration,omitempty"`
}

func newPortalFindingResponse(f PortalFinding) portalFindingResponse {
	var declaration *declareFixResponse
	if d := f.ClientFixDeclaration; d != nil {
		declaration = &declareFixResponse{
			State: d.State, Note: d.Note, DeclaredAt: d.DeclaredAt, DeclaredByLabel: d.DeclaredByLabel,
		}
	}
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
		ClientFixDeclaration:         declaration,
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
