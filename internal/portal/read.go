// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// AuditRecorder is the one write ReadService is allowed: api/openapi-portal.yaml's own header
// names the audit trail as the second exception alongside the session (task 6.2's
// PortalSessionStore is the first). *store.Store implements it.
type AuditRecorder interface {
	RecordAuditEvent(ctx context.Context, in store.AuditEventInput) (store.AuditEvent, error)
}

var _ AuditRecorder = (*store.Store)(nil)

// ReadService answers every read-only query the portal surface needs beyond authentication:
// engagements, findings and released reports, always scoped to one client account. It holds the
// read-only connection OpenDB (task 6.1) returns for everything it reads, and audit, a second,
// narrowly-typed handle to the write-capable connection OpenSessionStore (task 6.2) returns, for
// the one write this package is allowed beyond the session: docs/security.md section 9's own
// minimum audit list names "acesso do cliente a engajamento e a achado" directly, and
// api/openapi-portal.yaml's GET /engagements says a cross-client attempt specifically "is audited
// as denied." See auditEngagementAccess and auditFindingAccess.
//
// Every method in this file runs a SELECT that names its columns explicitly, never SELECT *. That
// is how internal_only content is kept out, not a filter applied afterward: exploitation_steps,
// reproduction_checklist, objection_draft, presentation_notes and origin_test_case_id
// (docs/prd.md section 4.2) are never once named in any query text below, so there is no path by
// which a value from one of them could reach a Go variable, an in-memory struct or a response --
// the same property domain.FindingSnapshot already gives finding_revision.snapshot at the content
// layer (revision.go), reproduced here at the query layer for everything this file reads besides
// the snapshot. See TestGetFindingNeverTouchesInternalOnlyColumns.
type ReadService struct {
	db                        *sql.DB
	audit                     AuditRecorder
	renditionRoot, reportRoot string
}

// NewReadService returns a ReadService backed by db for reads and audit for the one write it is
// allowed to make. renditionRoot and reportRoot are where GetRenditionContent and
// GetReportContent (download.go, task 6.5) read a served file's bytes from; see that file's own
// doc comment for why this process can only ever serve a file whose enc_scheme is 'none'.
func NewReadService(db *sql.DB, audit AuditRecorder, renditionRoot, reportRoot string) *ReadService {
	return &ReadService{db: db, audit: audit, renditionRoot: renditionRoot, reportRoot: reportRoot}
}

// wrapNotFound translates sql.ErrNoRows into store.ErrNotFound, the sentinel every scoped lookup
// in this file reports instead, mirroring internal/store's own wrapNotFound for the same reason:
// a caller outside this file should not need to know this package reached SQLite to get here.
func wrapNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

func nullStringPtr(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	v := n.String
	return &v
}

// ---------------------------------------------------------------------------------------------
// Engagements
// ---------------------------------------------------------------------------------------------

// PortalAsset is api/openapi-portal.yaml's PortalEngagement.assets entry.
type PortalAsset struct {
	ID, Name, Kind string
}

// PortalEngagement is api/openapi-portal.yaml's PortalEngagement schema.
type PortalEngagement struct {
	ID, Code, Title                      string
	StartsOn, EndsOn                     *string
	TestWindowStart, TestWindowEnd       *string
	Timezone, ScopeText, MethodologyText string
	Assets                               []PortalAsset
	// FindingCounts is keyed by effective severity (severity_adjusted when set, else severity),
	// counting only published findings -- see findingCounts.
	FindingCounts map[string]int
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanPortalEngagement(s rowScanner) (PortalEngagement, error) {
	var e PortalEngagement
	var startsOn, endsOn, testStart, testEnd sql.NullString
	err := s.Scan(
		&e.ID, &e.Code, &e.Title, &startsOn, &endsOn, &testStart, &testEnd,
		&e.Timezone, &e.ScopeText, &e.MethodologyText,
	)
	if err != nil {
		return PortalEngagement{}, err
	}
	e.StartsOn = nullStringPtr(startsOn)
	e.EndsOn = nullStringPtr(endsOn)
	e.TestWindowStart = nullStringPtr(testStart)
	e.TestWindowEnd = nullStringPtr(testEnd)
	return e, nil
}

const engagementColumns = `id, code, title, starts_on, ends_on, test_window_start, test_window_end,
	timezone, scope_text, methodology_text`

// ListEngagements returns every Engagement belonging to actor's client -- api/openapi-portal.yaml's
// GET /engagements. Scope comes from actor, resolved by AuthService.Authenticate from the session,
// never from a caller-supplied parameter: CLAUDE.md's invariant that no scoped read exists without
// a scope argument. Not itself audited: docs/security.md section 9's minimum names "acesso... a
// engajamento," a specific one, not "listou os seus próprios."
func (r *ReadService) ListEngagements(ctx context.Context, actor Actor) ([]PortalEngagement, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+engagementColumns+`
		FROM engagement WHERE client_id = ? ORDER BY code DESC`, actor.ClientID)
	if err != nil {
		return nil, fmt.Errorf("portal: list engagements: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var engagements []PortalEngagement
	for rows.Next() {
		e, err := scanPortalEngagement(rows)
		if err != nil {
			return nil, fmt.Errorf("portal: list engagements: %w", err)
		}
		engagements = append(engagements, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("portal: list engagements: %w", err)
	}

	for i := range engagements {
		if err := r.fillEngagementDetail(ctx, &engagements[i]); err != nil {
			return nil, fmt.Errorf("portal: list engagements: %w", err)
		}
	}
	return engagements, nil
}

// GetEngagement returns the Engagement identified by engagementID, scoped to actor's client, or
// store.ErrNotFound -- whether engagementID names nothing at all, or names an engagement of a
// different client, the two read identically, the same indistinguishability
// internal/httpapi.requireEngagement already established for the internal surface's own
// membership scope (task 5.5). Every call is audited, success or denial: docs/security.md section
// 9's own minimum list names "acesso do cliente a engajamento" directly.
func (r *ReadService) GetEngagement(ctx context.Context, actor Actor, engagementID string) (PortalEngagement, error) {
	row := r.db.QueryRowContext(ctx, `SELECT `+engagementColumns+`
		FROM engagement WHERE id = ? AND client_id = ?`, engagementID, actor.ClientID)
	e, err := scanPortalEngagement(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			r.auditEngagementAccess(ctx, actor, engagementID, store.AuditResultDenied)
		}
		return PortalEngagement{}, fmt.Errorf("portal: get engagement %s: %w", engagementID, wrapNotFound(err))
	}
	if err := r.fillEngagementDetail(ctx, &e); err != nil {
		return PortalEngagement{}, fmt.Errorf("portal: get engagement %s: %w", engagementID, err)
	}
	r.auditEngagementAccess(ctx, actor, engagementID, store.AuditResultSuccess)
	return e, nil
}

// auditEngagementAccess records docs/security.md section 9's own minimum: "acesso do cliente a
// engajamento." result is Denied when engagementID named nothing belonging to actor's client --
// another client's engagement or nothing at all, indistinguishably, the same scope check that
// already decided the response -- and Success otherwise. The write itself never fails the caller:
// a logging failure after the access decision already happened is not a reason to change that
// decision or fail the request a second time over it, the same reasoning AuthService.audit
// (auth.go) already documents.
func (r *ReadService) auditEngagementAccess(
	ctx context.Context, actor Actor, engagementID string, result store.AuditResult,
) {
	userID, clientID := actor.UserID, actor.ClientID
	_, _ = r.audit.RecordAuditEvent(ctx, store.AuditEventInput{
		Surface: store.AuditSurfacePortal, ActorUserID: &userID, ActorKind: store.AuditActorClient,
		Action: "portal.engagement.access", SubjectType: "engagement", SubjectID: engagementID,
		EngagementID: &engagementID, ClientID: &clientID, Result: result,
	})
}

func (r *ReadService) fillEngagementDetail(ctx context.Context, e *PortalEngagement) error {
	assets, err := r.listAssets(ctx, e.ID)
	if err != nil {
		return err
	}
	e.Assets = assets

	counts, err := r.findingCounts(ctx, e.ID)
	if err != nil {
		return err
	}
	e.FindingCounts = counts
	return nil
}

func (r *ReadService) listAssets(ctx context.Context, engagementID string) ([]PortalAsset, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, name, kind FROM asset WHERE engagement_id = ? ORDER BY position, id`, engagementID)
	if err != nil {
		return nil, fmt.Errorf("list assets of engagement %s: %w", engagementID, err)
	}
	defer func() { _ = rows.Close() }()

	var assets []PortalAsset
	for rows.Next() {
		var a PortalAsset
		if err := rows.Scan(&a.ID, &a.Name, &a.Kind); err != nil {
			return nil, fmt.Errorf("list assets of engagement %s: %w", engagementID, err)
		}
		assets = append(assets, a)
	}
	return assets, rows.Err()
}

// findingCounts tallies every published finding of engagementID by effective severity --
// severity_adjusted when the snapshot carries one, else severity. It reads only
// finding_revision.snapshot, joined through finding.published_revision_id, never finding.severity
// or finding.severity_adjusted directly: those working-copy columns can differ from what was last
// published while an edit is in progress, and docs/adr/0006 is explicit that the portal shows the
// published content until the next publish, not the draft in progress.
func (r *ReadService) findingCounts(ctx context.Context, engagementID string) (map[string]int, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT fr.snapshot
		FROM finding f
		JOIN finding_revision fr ON fr.id = f.published_revision_id
		WHERE f.engagement_id = ?`, engagementID)
	if err != nil {
		return nil, fmt.Errorf("count findings of engagement %s: %w", engagementID, err)
	}
	defer func() { _ = rows.Close() }()

	counts := map[string]int{}
	for rows.Next() {
		var snapshotJSON string
		if err := rows.Scan(&snapshotJSON); err != nil {
			return nil, fmt.Errorf("count findings of engagement %s: %w", engagementID, err)
		}
		snap, err := decodeSnapshot(snapshotJSON)
		if err != nil {
			return nil, fmt.Errorf("count findings of engagement %s: %w", engagementID, err)
		}
		counts[effectiveSeverity(snap)]++
	}
	return counts, rows.Err()
}

func decodeSnapshot(snapshotJSON string) (domain.FindingSnapshot, error) {
	var snap domain.FindingSnapshot
	if err := json.Unmarshal([]byte(snapshotJSON), &snap); err != nil {
		return domain.FindingSnapshot{}, fmt.Errorf("decode finding snapshot: %w", err)
	}
	return snap, nil
}

func effectiveSeverity(snap domain.FindingSnapshot) string {
	if snap.SeverityAdjusted != nil {
		return string(*snap.SeverityAdjusted)
	}
	return string(snap.Severity)
}

// ---------------------------------------------------------------------------------------------
// Findings
// ---------------------------------------------------------------------------------------------

// PortalFindingSummary is api/openapi-portal.yaml's PortalFindingSummary schema.
type PortalFindingSummary struct {
	ID, EngagementID, DisplayID, AssetID, Title string
	Class, Severity                             string
	SeverityAdjusted                            *string
	VerificationStatus, Disposition             string
	RemediationDueOn                            *string
	UnderRevision                               bool
	PublishedAt                                 string
}

// PortalMapping is api/openapi-portal.yaml's mapping entry of PortalFinding.mappings.
type PortalMapping struct {
	Taxonomy, Code, Label string
}

// PortalEvidenceRef is api/openapi-portal.yaml's evidence entry: rendition metadata only, never
// the file itself. Downloading the bytes is GET /evidence/{renditionId}, out of this task's scope
// (see the final report).
type PortalEvidenceRef struct {
	RenditionID, Kind, Caption string
	Position                   int
}

// PortalRetest is api/openapi-portal.yaml's PortalFinding.retests entry.
type PortalRetest struct {
	PerformedOn, Result, Notes string
	Evidence                   []PortalEvidenceRef
}

// PortalFinding is api/openapi-portal.yaml's PortalFinding schema: PortalFindingSummary plus the
// full content, gated field by field through the engagement's assigned report profile.
type PortalFinding struct {
	PortalFindingSummary
	SeverityAdjustReason                                   string
	CVSSVector                                             *string
	CVSSScore                                              *float64
	DispositionReason                                      string
	ExecutiveSummary, TechnicalDescription, Recommendation string
	Risk                                                   string
	ReferencesNote                                         string
	DefenseNote, DeepeningImpact, ChainNote                string
	Mappings                                               []PortalMapping
	Evidence                                               []PortalEvidenceRef
	Retests                                                []PortalRetest
	RevisionNumber                                         int
	// ClientFixDeclaration is this client's own latest statement about the finding, or nil when
	// they have said nothing. Read here so the screen can show what was last declared rather than
	// making a client guess whether their own statement landed (ADR 0021).
	ClientFixDeclaration *PortalClientFixDeclaration
}

// PortalClientFixDeclaration is the client's own statement, as their own screen reads it back. No
// author id: the client is looking at their own client's declaration, and the label is what a reader
// needs.
type PortalClientFixDeclaration struct {
	State           string
	Note            string
	DeclaredAt      string
	DeclaredByLabel string
}

// findingListColumns and findingListJoin are shared by ListFindings and GetFinding: both start
// from the same published-only, client-scoped join, one row per finding. remediation_due_on is read
// through this join too, live off f, not off fr.snapshot: task 16.7 makes it decoupled from
// publication the same way verification_status and disposition already are (see
// domain.FindingSnapshot's own doc comment for why it left the snapshot).
const findingListJoin = `
	FROM finding f
	JOIN engagement e ON e.id = f.engagement_id
	JOIN finding_revision fr ON fr.id = f.published_revision_id
	WHERE e.client_id = ?`

// FindingFilter narrows ListFindings. A zero value matches every published finding.
type FindingFilter struct {
	Severity           []string
	Class              string
	VerificationStatus string
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ListFindings returns every published finding of engagementID visible to actor's client, matching
// filter -- api/openapi-portal.yaml's GET /engagements/{engagementId}/findings. An engagementID
// that does not exist, or belongs to a different client, returns an empty list rather than an
// error: the same negation-by-default shape a list endpoint takes elsewhere in this codebase
// (internal/httpapi's TestListEngagementsScopesToRealMembershipForPentester, task 5.5) -- silence,
// not a 404, is what "não confirmar existência" looks like when there is no single resource to
// name as missing. Not itself audited, the same reasoning ListEngagements documents.
//
// severity and class filter on the published snapshot's own content (a draft severity change is
// invisible until published, the same reasoning findingCounts documents); verification_status
// filters on the live column, since ADR 0006 says that field is deliberately not frozen into the
// snapshot. Pagination does not exist yet: every match is returned, a deliberate, reported
// simplification -- see the final report.
func (r *ReadService) ListFindings(
	ctx context.Context, actor Actor, engagementID string, filter FindingFilter,
) ([]PortalFindingSummary, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.id, f.engagement_id, f.has_pending_changes, f.verification_status, f.disposition,
		       f.remediation_due_on, fr.snapshot, fr.created_at`+
		findingListJoin+` AND f.engagement_id = ? AND (? = '' OR f.verification_status = ?)
		ORDER BY fr.created_at, f.id`,
		actor.ClientID, engagementID, filter.VerificationStatus, filter.VerificationStatus)
	if err != nil {
		return nil, fmt.Errorf("portal: list findings of engagement %s: %w", engagementID, err)
	}
	defer func() { _ = rows.Close() }()

	var summaries []PortalFindingSummary
	for rows.Next() {
		var row findingRow
		if err := row.scan(rows); err != nil {
			return nil, fmt.Errorf("portal: list findings of engagement %s: %w", engagementID, err)
		}
		snap, err := decodeSnapshot(row.snapshotJSON)
		if err != nil {
			return nil, fmt.Errorf("portal: list findings of engagement %s: %w", engagementID, err)
		}

		if filter.Class != "" && string(snap.Class) != filter.Class {
			continue
		}
		if len(filter.Severity) > 0 && !containsString(filter.Severity, effectiveSeverity(snap)) {
			continue
		}

		summaries = append(summaries, newPortalFindingSummary(row, snap))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("portal: list findings of engagement %s: %w", engagementID, err)
	}
	sortBySeverityThenDisplayID(summaries)
	return summaries, nil
}

// severityRank orders the five severities by how bad they are, which is the order a reader needs and
// is not the order their labels sort in. Anything unrecognised ranks last rather than first: a value
// nobody planned for must not be able to push itself to the top of a client's list.
//
// Built from the domain constants rather than spelled out. Spelled out, the first version of this map
// said "informational" where the value is "info", so that key never matched and the fallback happened
// to put it last anyway -- right answer, wrong reason, and it would have stayed that way until
// someone changed the fallback.
var severityRank = map[string]int{
	string(domain.SeverityCritical): 0,
	string(domain.SeverityHigh):     1,
	string(domain.SeverityMedium):   2,
	string(domain.SeverityLow):      3,
	string(domain.SeverityInfo):     4,
}

// sortBySeverityThenDisplayID puts the worst first, which is what the client opens the portal to see.
//
// The default used to be fr.created_at, the order things were published in, and a real delivery came
// out Medium, Informational, Low, Low, Low, Informational: the first thing on screen was not the
// worst thing found (task THE-CLIENT-SEES-THE-WORST-FIRST-AND-CAN-REORDER).
//
// In Go and not in SQL because severity is not a column: it lives inside fr.snapshot, which is why
// the severity and class filters above are applied after decoding too. Sorting it in SQL would mean
// changing the model, and the model is right -- the snapshot is what was published.
//
// The severity is the EFFECTIVE one, so an adjusted finding sorts where the client sees it and not
// where it was first filed. display_id breaks ties so two loads of the same list come out in the
// same order; without it the screen looks shuffled for no reason a reader can name.
// findingGravity is one summary's place in severityRank, reading the adjusted severity when there is
// one because that is the severity the client is shown.
//
// A package-level function rather than a closure inside the sort, because the cursor that resumes a
// walk has to locate a position in this same order (task THE-CURSOR-NAMES-A-PLACE-NOT-A-COUNT). Two
// copies of this rule would be two orders that agree until they do not, and the way that failure
// shows up is a finding served twice or not at all -- which is the defect the cursor exists to
// prevent. There is one rule, in one place, used by both.
func findingGravity(s PortalFindingSummary) int {
	sev := s.Severity
	if s.SeverityAdjusted != nil {
		sev = *s.SeverityAdjusted
	}
	if r, ok := severityRank[sev]; ok {
		return r
	}
	return len(severityRank)
}

func sortBySeverityThenDisplayID(summaries []PortalFindingSummary) {
	sort.SliceStable(summaries, func(i, j int) bool {
		if ri, rj := findingGravity(summaries[i]), findingGravity(summaries[j]); ri != rj {
			return ri < rj
		}
		return summaries[i].DisplayID < summaries[j].DisplayID
	})
}

// findingRow is the shared scan target for ListFindings and GetFinding's own first query: both
// start from the exact same published-only, client-scoped columns.
type findingRow struct {
	id, engagementID, verificationStatus, disposition, snapshotJSON, publishedAt string
	hasPendingChanges                                                            bool
	remediationDueOn                                                             *string
}

func (row *findingRow) scan(s rowScanner) error {
	return s.Scan(
		&row.id, &row.engagementID, &row.hasPendingChanges, &row.verificationStatus, &row.disposition,
		&row.remediationDueOn, &row.snapshotJSON, &row.publishedAt,
	)
}

func newPortalFindingSummary(row findingRow, snap domain.FindingSnapshot) PortalFindingSummary {
	s := PortalFindingSummary{
		ID: row.id, EngagementID: row.engagementID, DisplayID: snap.DisplayID, AssetID: snap.AssetID, Title: snap.Title,
		Class: string(snap.Class), Severity: string(snap.Severity),
		VerificationStatus: row.verificationStatus, Disposition: row.disposition,
		RemediationDueOn: row.remediationDueOn, UnderRevision: row.hasPendingChanges,
		PublishedAt: row.publishedAt,
	}
	if snap.SeverityAdjusted != nil {
		v := string(*snap.SeverityAdjusted)
		s.SeverityAdjusted = &v
	}
	return s
}

// GetFinding returns the published finding identified by findingID, scoped to actor's client --
// flat, per api/openapi-portal.yaml's GET /findings/{findingId}, not nested under an engagement
// path -- so the query itself must resolve and check scope together: findingID naming a finding of
// a different client's engagement, or naming a finding with no published revision at all -- which
// includes a finding that is a genuine draft, never published, docs/adr/0006's "o portal lê
// exclusivamente a revisão publicada" -- both return store.ErrNotFound, indistinguishable from
// findingID naming nothing. Every call is audited, success or denial: docs/security.md section 9's
// own minimum list names "acesso do cliente... a achado" directly.
func (r *ReadService) GetFinding(ctx context.Context, actor Actor, findingID string) (PortalFinding, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT f.id, f.engagement_id, f.has_pending_changes, f.verification_status, f.disposition,
		       f.disposition_reason, f.remediation_due_on, e.portal_profile_id, fr.number, fr.snapshot,
		       fr.created_at`+
		findingListJoin+` AND f.id = ?`,
		actor.ClientID, findingID)

	var (
		fr                findingRow
		dispositionReason string
		portalProfileID   sql.NullString
		revisionNumber    int
	)
	err := row.Scan(&fr.id, &fr.engagementID, &fr.hasPendingChanges, &fr.verificationStatus, &fr.disposition,
		&dispositionReason, &fr.remediationDueOn, &portalProfileID, &revisionNumber, &fr.snapshotJSON, &fr.publishedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			r.auditFindingAccess(ctx, actor, findingID, store.AuditResultDenied)
		}
		return PortalFinding{}, fmt.Errorf("portal: get finding %s: %w", findingID, wrapNotFound(err))
	}

	snap, err := decodeSnapshot(fr.snapshotJSON)
	if err != nil {
		return PortalFinding{}, fmt.Errorf("portal: get finding %s: %w", findingID, err)
	}

	visible, err := r.fieldVisibility(ctx, portalProfileID, findingID)
	if err != nil {
		return PortalFinding{}, fmt.Errorf("portal: get finding %s: %w", findingID, err)
	}

	// The client's own statement, read through the writable store's own read method. Silence leaves
	// it nil, so the screen can tell "never said anything" from "said and withdrew".
	var declaration *PortalClientFixDeclaration
	switch latest, dErr := r.declarations(ctx, findingID); {
	case dErr == nil:
		declaration = latest
	case errors.Is(dErr, store.ErrNotFound):
	default:
		return PortalFinding{}, fmt.Errorf("portal: get finding %s: %w", findingID, dErr)
	}

	pf := PortalFinding{
		PortalFindingSummary: newPortalFindingSummary(fr, snap),
		ClientFixDeclaration: declaration,
		DispositionReason:    dispositionReason,
		ExecutiveSummary:     snap.ExecutiveSummary,
		TechnicalDescription: snap.TechnicalDescription,
		Recommendation:       snap.Recommendation,
		Risk:                 snap.Risk,
		RevisionNumber:       revisionNumber,
	}
	// remediation_due_on and severity_adjusted already sit on PortalFindingSummary, unconditionally:
	// api/openapi-portal.yaml's own PortalFindingSummary schema shows both there with no separate
	// visibility gate, and docs/prd.md section 4.2 lists them as client_facing without naming them
	// among the profile's toggleable subsections (section 10: "subseções de achado").
	if visible("severity_adjust_reason") {
		pf.SeverityAdjustReason = snap.SeverityAdjustReason
	}
	if visible("cvss_vector") {
		pf.CVSSVector = snap.CVSSVector
	}
	if visible("cvss_score") {
		pf.CVSSScore = snap.CVSSScore
	}
	if visible("references_note") {
		pf.ReferencesNote = snap.ReferencesNote
	}
	if visible("defense_note") {
		pf.DefenseNote = snap.DefenseNote
	}
	if visible("deepening_impact") {
		pf.DeepeningImpact = snap.DeepeningImpact
	}
	if visible("chain_note") {
		pf.ChainNote = snap.ChainNote
	}
	if visible("mappings") {
		for _, m := range snap.Mappings {
			pf.Mappings = append(pf.Mappings, PortalMapping{Taxonomy: m.Taxonomy, Code: m.Code, Label: m.Label})
		}
	}

	evidence, err := r.listFindingEvidence(ctx, findingID)
	if err != nil {
		return PortalFinding{}, fmt.Errorf("portal: get finding %s: %w", findingID, err)
	}
	pf.Evidence = evidence

	retests, err := r.listRetests(ctx, findingID)
	if err != nil {
		return PortalFinding{}, fmt.Errorf("portal: get finding %s: %w", findingID, err)
	}
	pf.Retests = retests

	r.auditFindingAccess(ctx, actor, findingID, store.AuditResultSuccess)
	return pf, nil
}

// auditFindingAccess records docs/security.md section 9's own minimum: "acesso do cliente...
// a achado." result is Denied when findingID named nothing belonging to actor's client -- another
// client's finding, a genuine draft never published, or nothing at all, indistinguishably -- and
// Success otherwise. See auditEngagementAccess for why the write itself never fails the caller.
func (r *ReadService) auditFindingAccess(ctx context.Context, actor Actor, findingID string, result store.AuditResult) {
	userID, clientID := actor.UserID, actor.ClientID
	_, _ = r.audit.RecordAuditEvent(ctx, store.AuditEventInput{
		Surface: store.AuditSurfacePortal, ActorUserID: &userID, ActorKind: store.AuditActorClient,
		Action: "portal.finding.access", SubjectType: "finding", SubjectID: findingID,
		ClientID: &clientID, Result: result,
	})
}

// fieldVisibility loads profileID's report_profile_field defaults, if profileID is set, and
// findingID's report_profile_field_override rows, and returns a closure a caller applies once per
// field_key, through domain.FieldVisibility -- the same precedence, and the same unconditional
// internal_only refusal, that function's own doc comment specifies. An engagement with no assigned
// profile (portal_profile_id IS NULL) sees every optional field as not visible: negação por
// padrão, the same stance FieldVisibility itself takes for a field neither map mentions.
func (r *ReadService) fieldVisibility(
	ctx context.Context, profileID sql.NullString, findingID string,
) (func(string) bool, error) {
	if !profileID.Valid {
		return func(string) bool { return false }, nil
	}

	defaults, err := r.profileFieldDefaults(ctx, profileID.String)
	if err != nil {
		return nil, err
	}
	overrides, err := r.profileFieldOverrides(ctx, profileID.String, findingID)
	if err != nil {
		return nil, err
	}
	return func(fieldKey string) bool {
		return domain.FieldVisibility(fieldKey, defaults, overrides)
	}, nil
}

func (r *ReadService) profileFieldDefaults(ctx context.Context, profileID string) (map[string]bool, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT field_key, enabled FROM report_profile_field WHERE profile_id = ?`, profileID)
	if err != nil {
		return nil, fmt.Errorf("load field defaults of profile %s: %w", profileID, err)
	}
	defer func() { _ = rows.Close() }()

	defaults := map[string]bool{}
	for rows.Next() {
		var key string
		var enabled bool
		if err := rows.Scan(&key, &enabled); err != nil {
			return nil, fmt.Errorf("load field defaults of profile %s: %w", profileID, err)
		}
		defaults[key] = enabled
	}
	return defaults, rows.Err()
}

func (r *ReadService) profileFieldOverrides(ctx context.Context, profileID, findingID string) (map[string]bool, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT field_key, visible FROM report_profile_field_override
		WHERE profile_id = ? AND finding_id = ?`, profileID, findingID)
	if err != nil {
		return nil, fmt.Errorf("load field overrides of finding %s: %w", findingID, err)
	}
	defer func() { _ = rows.Close() }()

	overrides := map[string]bool{}
	for rows.Next() {
		var key string
		var visible bool
		if err := rows.Scan(&key, &visible); err != nil {
			return nil, fmt.Errorf("load field overrides of finding %s: %w", findingID, err)
		}
		overrides[key] = visible
	}
	return overrides, rows.Err()
}

// listFindingEvidence returns findingID's own evidence renditions -- not retest evidence, see
// listRetestEvidence. The inner join to evidence_rendition is what excludes evidence with no
// rendition yet: a rendition is only created at publication (migrations/0001_init.sql's own
// comment on evidence_rendition), so unpublished evidence has no row here to join to and never
// appears, with no separate "is this published" check needed.
func (r *ReadService) listFindingEvidence(ctx context.Context, findingID string) ([]PortalEvidenceRef, error) {
	return r.listEvidenceRenditions(ctx, "e.finding_id = ?", findingID)
}

func (r *ReadService) listRetestEvidence(ctx context.Context, retestID string) ([]PortalEvidenceRef, error) {
	return r.listEvidenceRenditions(ctx, "e.retest_id = ?", retestID)
}

// whereClause is never request-controlled: listEvidenceRenditions is unexported, and both of its
// callers just above pass one of exactly two literal strings, never anything built from r.
// CLAUDE.md invariant 5 permits a dynamic SQL fragment on exactly this condition -- from a closed,
// code-defined allowlist, the same rule that already governs an ORDER BY column elsewhere in this
// codebase -- which is what both call sites are. id itself is still a bound parameter, never
// concatenated. G202 false positive: gosec's own static check flags the shape (string
// concatenation into a query) without the call-graph analysis to see whereClause is closed.
func (r *ReadService) listEvidenceRenditions(ctx context.Context, whereClause, id string) ([]PortalEvidenceRef, error) {
	//nolint:gosec // G202: whereClause is closed, see this function's own doc comment above
	query := `
		SELECT er.id, e.kind, e.caption, e.position
		FROM evidence_rendition er JOIN evidence e ON e.id = er.evidence_id
		WHERE ` + whereClause + `
		ORDER BY e.position, er.id`
	rows, err := r.db.QueryContext(ctx, query, id)
	if err != nil {
		return nil, fmt.Errorf("list evidence renditions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var refs []PortalEvidenceRef
	for rows.Next() {
		var ref PortalEvidenceRef
		if err := rows.Scan(&ref.RenditionID, &ref.Kind, &ref.Caption, &ref.Position); err != nil {
			return nil, fmt.Errorf("list evidence renditions: %w", err)
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

func (r *ReadService) listRetests(ctx context.Context, findingID string) ([]PortalRetest, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, performed_on, result, notes FROM retest WHERE finding_id = ? ORDER BY performed_on, id`, findingID)
	if err != nil {
		return nil, fmt.Errorf("list retests of finding %s: %w", findingID, err)
	}

	type rawRetest struct{ id, performedOn, result, notes string }
	var raw []rawRetest
	for rows.Next() {
		var rt rawRetest
		if err := rows.Scan(&rt.id, &rt.performedOn, &rt.result, &rt.notes); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("list retests of finding %s: %w", findingID, err)
		}
		raw = append(raw, rt)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("list retests of finding %s: %w", findingID, err)
	}
	_ = rows.Close()

	retests := make([]PortalRetest, 0, len(raw))
	for _, rt := range raw {
		evidence, err := r.listRetestEvidence(ctx, rt.id)
		if err != nil {
			return nil, fmt.Errorf("list retests of finding %s: %w", findingID, err)
		}
		retests = append(retests, PortalRetest{
			PerformedOn: rt.performedOn, Result: rt.result, Notes: rt.notes, Evidence: evidence,
		})
	}
	return retests, nil
}

// ---------------------------------------------------------------------------------------------
// Session
// ---------------------------------------------------------------------------------------------

// GetClientName returns the display name of the client identified by clientID -- the one piece of
// client-facing data GET /auth/session (task 8.12) needs that AuthService.Actor does not already
// carry, since AuthService only ever reads user_account, never client. Not audited: reading the
// name of your own client is not among docs/security.md section 9's minimum list of client access
// events, unlike an engagement or a finding.
func (r *ReadService) GetClientName(ctx context.Context, clientID string) (string, error) {
	var name string
	err := r.db.QueryRowContext(ctx, `SELECT display_name FROM client WHERE id = ?`, clientID).Scan(&name)
	if err != nil {
		return "", fmt.Errorf("portal: get client name %s: %w", clientID, wrapNotFound(err))
	}
	return name, nil
}

// ---------------------------------------------------------------------------------------------
// Reports
// ---------------------------------------------------------------------------------------------

// PortalReport is api/openapi-portal.yaml's PortalReport schema.
type PortalReport struct {
	ID, Format, Locale, SHA256 string
	// DocumentKind says which document this is, because two of them arrive here as PDFs and the
	// client has no other way to tell the engagement's report from the retest summary (ADR 0018).
	// summary_of_report_id deliberately does not come: the client sees what the document prints, not
	// the link the system keeps.
	DocumentKind string
	SizeBytes    int64
	GeneratedAt  string

	// Signed, SignedProvider and SignedAt are task REPORT-SIGNED-IMPORT item 4's own highlight: when
	// true, SHA256/SizeBytes above already name the signed artefact (generated_report_signature),
	// never the PEART-generated one -- the portal only ever exposes the hash of whichever bytes it
	// will actually serve on download, so there is exactly one hash here, never two to compare
	// against each other. SignedProvider/SignedAt are empty unless Signed.
	Signed         bool
	SignedProvider string
	SignedAt       string
}

// ListReports returns every report released to actor's client for engagementID, newest first --
// api/openapi-portal.yaml's GET /engagements/{engagementId}/reports. released_at IS NOT NULL is
// the filter migrations/0003_report_release.sql built idx_report_released for: "the portal reads
// through this index and never sees an unreleased row." An engagementID belonging to a different
// client returns an empty list, the same shape ListFindings uses. Not itself audited, the same
// reasoning ListEngagements documents.
//
// The LEFT JOIN to generated_report_signature is item 4's own "todos os liberados, com destaque nos
// assinados": every released report stays listed and downloadable regardless of whether it has a
// signed artefact (never only the signed ones), and COALESCE prefers the signature's own sha256/
// size_bytes over the generated report's whenever one exists, since GetReportContent (download.go)
// serves the signed bytes in that case -- the two must always agree on which hash names what a
// download will actually return.
func (r *ReadService) ListReports(ctx context.Context, actor Actor, engagementID string) ([]PortalReport, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT gr.id, gr.format, gr.document_kind, gr.locale,
		       COALESCE(grs.sha256, gr.sha256), COALESCE(grs.size_bytes, gr.size_bytes), gr.generated_at,
		       grs.provider, grs.signed_at
		FROM generated_report gr
		JOIN engagement e ON e.id = gr.engagement_id
		LEFT JOIN generated_report_signature grs ON grs.generated_report_id = gr.id
		WHERE gr.engagement_id = ? AND e.client_id = ? AND gr.released_at IS NOT NULL
		ORDER BY gr.generated_at DESC, gr.id DESC`, engagementID, actor.ClientID)
	if err != nil {
		return nil, fmt.Errorf("portal: list reports of engagement %s: %w", engagementID, err)
	}
	defer func() { _ = rows.Close() }()

	var reports []PortalReport
	for rows.Next() {
		var rep PortalReport
		var provider, signedAt sql.NullString
		if err := rows.Scan(
			&rep.ID, &rep.Format, &rep.DocumentKind, &rep.Locale, &rep.SHA256, &rep.SizeBytes,
			&rep.GeneratedAt, &provider, &signedAt,
		); err != nil {
			return nil, fmt.Errorf("portal: list reports of engagement %s: %w", engagementID, err)
		}
		if provider.Valid {
			rep.Signed, rep.SignedProvider, rep.SignedAt = true, provider.String, signedAt.String
		}
		reports = append(reports, rep)
	}
	return reports, rows.Err()
}

// ---------------------------------------------------------------------------------------------
// Notifications (task NOTIFICATIONS-2)
// ---------------------------------------------------------------------------------------------

// PortalNotification is api/openapi-portal.yaml's PortalNotification schema: identifier and
// classification only, the same boundary migrations/0028_notification.sql's own comment states for
// the table this reads -- no title, description or evidence, ever. Code and DisplayID are the only
// two fields this method resolves by join, purely so the portal can show a human-readable label
// without the client having to dereference an id itself; the read-vs-write link this row points at
// (the finding page, or the engagement page for a report) is built by the frontend directly from
// Type, SubjectID and EngagementID, needing neither of them.
type PortalNotification struct {
	ID           string
	Type         string
	EngagementID string
	Code         string
	SubjectID    string
	// DisplayID is the finding's own display_id, resolved only for Type == "finding_published" --
	// nil for a report_ready row (no finding at all) or, for an old finding_published row, if the
	// finding was since deleted (the LEFT JOIN then simply finds nothing, degrading the label, not
	// the notification's own existence: notification carries no FK to finding, on purpose, so a
	// finding's later deletion never erases the historical record that it was once published).
	DisplayID *string
	// Severity is the effective severity frozen onto the row at publish time (store.Publish's own
	// effectiveSeverity), nil for report_ready, which has none of its own.
	Severity   *string
	OccurredAt string
}

const notificationColumns = `
	n.id, n.type, n.engagement_id, e.code, n.subject_id, f.display_id, n.severity, n.occurred_at`

// ListNotifications returns every notification belonging to actor's client, newest first --
// api/openapi-portal.yaml's GET /notifications. Scope comes from actor.ClientID, the same "no
// scoped read without a scope argument" invariant ListEngagements already follows, filtered
// directly against notification's own denormalised client_id column rather than through a join --
// the same reason that column is denormalised onto the row in the first place (migrations/
// 0028_notification.sql's own comment: "the portal can filter by the logged-in client with no
// join"). Not itself audited: docs/security.md section 9's minimum list names "acesso a engajamento
// e a achado" specifically, the same reasoning ListEngagements' own doc comment gives for why a
// list of the client's own things is not that.
func (r *ReadService) ListNotifications(ctx context.Context, actor Actor) ([]PortalNotification, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+notificationColumns+`
		FROM notification n
		JOIN engagement e ON e.id = n.engagement_id
		LEFT JOIN finding f ON f.id = n.subject_id AND n.type = 'finding_published'
		WHERE n.client_id = ?
		ORDER BY n.occurred_at DESC, n.id DESC`, actor.ClientID)
	if err != nil {
		return nil, fmt.Errorf("portal: list notifications: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []PortalNotification
	for rows.Next() {
		var n PortalNotification
		var displayID, severity sql.NullString
		if err := rows.Scan(
			&n.ID, &n.Type, &n.EngagementID, &n.Code, &n.SubjectID, &displayID, &severity, &n.OccurredAt,
		); err != nil {
			return nil, fmt.Errorf("portal: list notifications: %w", err)
		}
		n.DisplayID = nullStringPtr(displayID)
		n.Severity = nullStringPtr(severity)
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("portal: list notifications: %w", err)
	}
	return out, nil
}

// declarations reads the newest client declaration about findingID straight off the read-only
// connection. It is a read, so it belongs on the read connection; the write path is elsewhere and
// deliberately narrow (declare.go).
func (r *ReadService) declarations(ctx context.Context, findingID string) (*PortalClientFixDeclaration, error) {
	var state, note, declaredAt, label string
	err := r.db.QueryRowContext(ctx, `
		SELECT state, note, declared_at, declared_by_label FROM client_fix_declaration
		WHERE finding_id = ? ORDER BY declared_at DESC, id DESC LIMIT 1`, findingID,
	).Scan(&state, &note, &declaredAt, &label)
	if err != nil {
		return nil, wrapNotFound(err)
	}
	return &PortalClientFixDeclaration{
		State: state, Note: note, DeclaredAt: declaredAt, DeclaredByLabel: label,
	}, nil
}
