// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// Package-level tuning constants for the Painel's own aggregate (task PAINEL): how many rows each
// capped list carries, and how many days out counts as "the window is ending soon." Named here,
// not scattered as magic numbers through the queries below, so the ticket's own "listas com
// limite" requirement has one place to read and adjust.
const (
	portfolioEngagementListLimit  = 20
	portfolioAttentionListLimit   = 12
	portfolioActivityListLimit    = 12
	portfolioWindowEndingSoonDays = 7
)

// PortfolioScope narrows every widget of PortfolioDashboard to what one actor may see: the same
// negation-by-default rule every other engagement-scoped read in this package already follows
// (invariant #1, CLAUDE.md). Empty MemberUserID means unscoped -- an admin, who sees every
// engagement -- mirroring EngagementFilter.MemberUserID's own convention (engagement.go) exactly,
// so a caller building this from an httpapi Actor does the identical "role admin -> empty, else
// actor.UserID" translation ListEngagements' own handler already does.
type PortfolioScope struct {
	MemberUserID string
}

// PortfolioDashboard is the Painel's own one-shot aggregate: every widget the portfolio home
// renders, computed in one authorization-scoped pass. Nothing here is stored anywhere -- every
// number is read live from a column that already carries it (engagement.status, coverage tables,
// finding.severity/disposition/verification_status/remediation_due_on, generated_report.status,
// finding_revision/retest timestamps) -- and nothing here is recomputed that another part of the
// system already derives once and freezes (remediation_due_on in particular is read as-is, never
// added to again).
type PortfolioDashboard struct {
	// Resume is nil when the caller supplied no last-engagement id, or one outside scope, or one
	// that no longer exists: the resume strip is then simply omitted, never an error and never a
	// silent leak of an engagement the caller cannot see.
	Resume      *PortfolioResume
	KPIs        PortfolioKPIs
	Engagements []PortfolioEngagement
	Attention   []PortfolioAttentionItem
	Activity    []PortfolioActivityItem
}

// PortfolioResume is the "retomar de onde parou" strip: hydrated server-side from the one
// engagement id the caller already resolved client-side (web/js/nav-state.js's own
// lastEngagementId(), the identical mechanism the Cockpit nav link already uses to jump to a
// user's last engagement) -- this function only ever confirms scope and reads current data for
// that one id, it never itself decides which engagement was "last."
type PortfolioResume struct {
	EngagementID    string
	EngagementTitle string
	ClientName      string
	LastActivityAt  string
	CoverageTested  int
	CoverageTotal   int
}

// PortfolioKPIs is the top KPI row. EngagementsByStatus carries planning/in_progress/reporting
// (closed engagements are out of "ativos" scope by construction, see listActiveEngagementsForPortfolio);
// ReadyToReleaseEngagements is the refinement of the reporting bucket the ticket names explicitly
// ("'A liberar' não é status próprio"): the subset of EngagementsByStatus[reporting] whose
// engagement has at least one generated_report with status='ready' and released_at IS NULL. A
// caller wanting "em revisão" alone subtracts ReadyToReleaseEngagements from
// EngagementsByStatus[reporting] itself, rather than this type carrying two overlapping counts
// that could drift apart.
type PortfolioKPIs struct {
	EngagementsByStatus       map[domain.EngagementStatus]int
	ReadyToReleaseEngagements int

	// OpenFindingsTotal/BySeverity is every finding across scope with disposition = 'none' -- a
	// live, undismissed finding still worth triage -- counted by its own finding.severity, per the
	// ticket's explicit "agregando finding.severity", never severity_adjusted (that column is a
	// client-negotiated report-facing override; this KPI is the pentester's own authored view).
	OpenFindingsTotal      int
	OpenFindingsBySeverity map[domain.Severity]int

	// ReportsReadyToRelease counts generated_report ROWS (status='ready', released_at IS NULL),
	// not engagements -- an engagement with two ready-but-unreleased reports (two profiles, say)
	// counts twice here, unlike ReadyToReleaseEngagements above, which counts that engagement once.
	ReportsReadyToRelease int

	// OverdueRetestCount is len() of the "overdue_retest" attention items below, before that list
	// is capped for display -- the KPI number and the attention list share one query so they can
	// never disagree about which findings qualify.
	OverdueRetestCount int
}

// PortfolioEngagement is one row of the "Engajamentos ativos" list (left column): status,
// coverage, severity mix and window, everything the ticket names, each read from its own existing
// column -- nothing here is a new derivation. MethodologyTitle is nil when the engagement has
// adopted none yet -- an engagement adopts at most one (engagement_methodology, single-owner),
// and adoption is optional, so the honest value here is a possibly-nil pointer, not a forced "".
type PortfolioEngagement struct {
	ID, Title        string
	ClientID         string
	ClientName       string
	Status           domain.EngagementStatus
	ReadyToRelease   bool
	TestWindowStart  *string
	TestWindowEnd    *string
	CoverageTested   int
	CoverageTotal    int
	FindingsTotal    int
	SeverityCounts   map[domain.Severity]int
	LastActivityAt   string
	MethodologyTitle *string
}

// PortfolioAttentionKind names which of the four attention rules (section "Precisa de atenção" of
// the ticket) produced a PortfolioAttentionItem.
type PortfolioAttentionKind string

const (
	AttentionOverdueRetest   PortfolioAttentionKind = "overdue_retest"
	AttentionNoDisposition   PortfolioAttentionKind = "no_disposition"
	AttentionReportToRelease PortfolioAttentionKind = "report_to_release"
	AttentionWindowEnding    PortfolioAttentionKind = "window_ending"
)

// PortfolioAttentionItem is one actionable row: Title and Detail are already composed, plain text
// (never a template the caller must fill in), and Subject/SubjectID name the specific finding or
// report the item is about, when it is about one (nil for the two engagement-level kinds,
// no_disposition and window_ending).
type PortfolioAttentionItem struct {
	Kind            PortfolioAttentionKind
	EngagementID    string
	EngagementTitle string
	ClientName      string
	SubjectID       string
	Title           string
	Detail          string
	// SortKey orders items within their own kind (oldest overdue first, soonest window first); it
	// is never shown, only compared.
	SortKey string
}

// PortfolioActivityKind names which existing table's own timestamp+actor columns produced a
// PortfolioActivityItem. Deliberately not audit_event: task PAINEL's own research turned up that
// this codebase's audit trail does not record finding creation, publication, report freezing or
// retest events today (only auth and account-lifecycle actions do) -- adding four new
// RecordAuditEvent call sites to finding.go/publish.go/report.go/retest.go would be a real,
// unrequested change to those write paths, exactly what this ticket's own "fora do escopo: nenhuma
// mudança no modelo de dados" (and the spirit of "nada de dado novo inventado") argues against.
// Every one of these four tables already carries its own actor + timestamp column from the moment
// the event happened (finding.created_by/created_at, finding_revision.created_by/created_at,
// generated_report.generated_by/generated_at, retest.performed_by/created_at); reading those
// directly is truer to "cada número sai de coluna que já existe" than inventing a new audit action
// string would be.
type PortfolioActivityKind string

const (
	ActivityFindingCreated   PortfolioActivityKind = "finding_created"
	ActivityFindingPublished PortfolioActivityKind = "finding_published"
	ActivityReportFrozen     PortfolioActivityKind = "report_frozen"
	ActivityRetestRecorded   PortfolioActivityKind = "retest_recorded"
)

// PortfolioActivityItem is one row of the "Atividade recente" feed. ActorUserID is nil for a
// system-authored row (none of these four kinds are ever system-authored today, but the column
// itself is nullable, so this mirrors that rather than assuming).
type PortfolioActivityItem struct {
	Kind             PortfolioActivityKind
	EngagementID     string
	EngagementTitle  string
	ClientName       string
	ActorUserID      *string
	ActorDisplayName string
	Subject          string
	OccurredAt       string
}

// PortfolioDashboard computes the Painel's entire aggregate in one authorization-scoped pass.
// resumeEngagementID is the client-resolved "last engagement" id (nav-state.js's own
// lastEngagementId(), read from localStorage) -- empty when the caller has none yet (a fresh
// session, or an installation nobody has used); an id outside scope or naming nothing produces a
// nil Resume, never an error.
//
// Every widget below is scoped to the SAME active-engagement id set (status != 'closed', and
// membership-restricted per scope): "Engajamentos ativos" names the whole page's own scope, not
// only its own list widget's name, so the KPIs, attention list and activity feed all read the
// identical universe the engagement list itself shows, rather than a second, silently different
// notion of "portfolio."
func (s *Store) PortfolioDashboard(
	ctx context.Context, scope PortfolioScope, resumeEngagementID string,
) (PortfolioDashboard, error) {
	rows, err := listActiveEngagementsForPortfolio(ctx, s.db, scope)
	if err != nil {
		return PortfolioDashboard{}, fmt.Errorf("store: portfolio dashboard: %w", err)
	}

	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.id
	}

	coverage, err := coverageTotalsForEngagements(ctx, s.db, ids)
	if err != nil {
		return PortfolioDashboard{}, fmt.Errorf("store: portfolio dashboard: coverage: %w", err)
	}
	severity, err := findingTalliesByEngagement(ctx, s.db, ids)
	if err != nil {
		return PortfolioDashboard{}, fmt.Errorf("store: portfolio dashboard: severity: %w", err)
	}
	openSeverity, openTotal, err := openFindingTalliesForEngagements(ctx, s.db, ids)
	if err != nil {
		return PortfolioDashboard{}, fmt.Errorf("store: portfolio dashboard: open findings: %w", err)
	}
	readyToRelease, reportsReadyCount, err := reportsReadyToReleaseForEngagements(ctx, s.db, ids)
	if err != nil {
		return PortfolioDashboard{}, fmt.Errorf("store: portfolio dashboard: reports ready: %w", err)
	}

	engagements := make([]PortfolioEngagement, 0, len(rows))
	byStatus := map[domain.EngagementStatus]int{}
	readyToReleaseCount := 0
	for _, r := range rows {
		byStatus[r.status]++
		ready := r.status == domain.EngagementReporting && readyToRelease[r.id]
		if ready {
			readyToReleaseCount++
		}
		cov := coverage[r.id]
		tally := severity[r.id]
		// LastActivityAt is COALESCE(MAX(finding.updated_at), engagement.updated_at), the identical
		// semantics EngagementListItem.LastActivityAt already documents (engagement.go): a finding
		// write never touches the engagement row itself, so sorting by r.updatedAt alone would leave
		// an engagement a pentester is actively working findings into sitting wherever it last had
		// its own title or status edited, which is not "recently active" in any sense this list means.
		lastActivityAt := r.updatedAt
		if tally.lastActivityAt > lastActivityAt {
			lastActivityAt = tally.lastActivityAt
		}
		engagements = append(engagements, PortfolioEngagement{
			ID: r.id, Title: r.title, ClientID: r.clientID, ClientName: r.clientName,
			Status: r.status, ReadyToRelease: ready,
			TestWindowStart: r.testWindowStart, TestWindowEnd: r.testWindowEnd,
			CoverageTested: cov.tested, CoverageTotal: cov.total,
			FindingsTotal: tally.total, SeverityCounts: tally.bySeverity,
			LastActivityAt: lastActivityAt, MethodologyTitle: r.methodologyTitle,
		})
	}
	sortPortfolioEngagementsByRecency(engagements)
	if len(engagements) > portfolioEngagementListLimit {
		engagements = engagements[:portfolioEngagementListLimit]
	}

	attention, overdueCount, err := s.portfolioAttentionItems(ctx, ids, rows, readyToRelease)
	if err != nil {
		return PortfolioDashboard{}, fmt.Errorf("store: portfolio dashboard: attention: %w", err)
	}
	activity, err := portfolioActivityItems(ctx, s.db, ids, rows)
	if err != nil {
		return PortfolioDashboard{}, fmt.Errorf("store: portfolio dashboard: activity: %w", err)
	}
	resume, err := portfolioResume(ctx, s.db, scope, resumeEngagementID)
	if err != nil {
		return PortfolioDashboard{}, fmt.Errorf("store: portfolio dashboard: resume: %w", err)
	}

	return PortfolioDashboard{
		Resume: resume,
		KPIs: PortfolioKPIs{
			EngagementsByStatus: byStatus, ReadyToReleaseEngagements: readyToReleaseCount,
			OpenFindingsTotal: openTotal, OpenFindingsBySeverity: openSeverity,
			ReportsReadyToRelease: reportsReadyCount, OverdueRetestCount: overdueCount,
		},
		Engagements: engagements,
		Attention:   attention,
		Activity:    activity,
	}, nil
}

// activeEngagementRow is listActiveEngagementsForPortfolio's own private row shape, enough for
// every widget that needs to know which engagements exist and their own name/client/status/window,
// without yet touching finding, coverage or report_generation data.
type activeEngagementRow struct {
	id, title, clientID, clientName string
	status                          domain.EngagementStatus
	testWindowStart, testWindowEnd  *string
	updatedAt                       string
	methodologyTitle                *string
}

// listActiveEngagementsForPortfolio returns every non-closed engagement scope may see, joined to
// its own client for display_name, unordered by recency until the caller sorts (sortPortfolioEngagementsByRecency)
// -- "closed" is excluded here, once, so every subsequent aggregate in this file (coverage,
// severity, attention, activity) automatically shares the same "ativos" universe rather than each
// re-deriving it. Not paginated: a real consultancy's own simultaneously active engagement count is
// self-limiting (a handful to a few dozen), unlike its all-time engagement count, which is why this
// is the one place in this file with no LIMIT on the base query itself -- see
// portfolioEngagementListLimit for where the cap actually applies (display only, after every KPI
// has already counted the true universe).
func listActiveEngagementsForPortfolio(
	ctx context.Context, q querier, scope PortfolioScope,
) ([]activeEngagementRow, error) {
	// LEFT JOINs to the engagement's own adopted methodology (engagement_methodology, single-owner
	// per engagement, ON DELETE RESTRICT on methodology_id so a title never dangles): adoption is
	// optional, so m.title comes back NULL rather than dropping or duplicating the engagement row
	// for the common case of no methodology adopted yet.
	rows, err := q.QueryContext(ctx, `
		SELECT e.id, e.title, e.client_id, c.display_name, e.status,
		       e.test_window_start, e.test_window_end, e.updated_at, m.title
		FROM engagement e
		JOIN client c ON c.id = e.client_id
		LEFT JOIN engagement_methodology em2 ON em2.engagement_id = e.id
		LEFT JOIN methodology m ON m.id = em2.methodology_id
		WHERE e.status != 'closed'
		  AND (? = '' OR EXISTS (
		        SELECT 1 FROM engagement_member em
		        WHERE em.engagement_id = e.id AND em.user_id = ?
		      ))`,
		scope.MemberUserID, scope.MemberUserID,
	)
	if err != nil {
		return nil, fmt.Errorf("list active engagements: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	var out []activeEngagementRow
	for rows.Next() {
		var r activeEngagementRow
		var status string
		if err := rows.Scan(
			&r.id, &r.title, &r.clientID, &r.clientName, &status,
			&r.testWindowStart, &r.testWindowEnd, &r.updatedAt, &r.methodologyTitle,
		); err != nil {
			return nil, fmt.Errorf("scan active engagement: %w", err)
		}
		r.status = domain.EngagementStatus(status)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list active engagements: %w", err)
	}
	return out, nil
}

func sortPortfolioEngagementsByRecency(engagements []PortfolioEngagement) {
	sortStringsDesc(engagements, func(e PortfolioEngagement) string { return e.LastActivityAt })
}

// sortStringsDesc is a tiny insertion sort shared by every "cap this small, already-in-memory list
// to its own display limit, most recent first" step in this file: none of these lists is ever
// large enough (bounded by portfolioEngagementListLimit/AttentionListLimit/ActivityListLimit's own
// caller, or by an active-engagement count that is itself self-limiting) to justify sort.Slice's
// own reflection cost, and RFC3339 timestamps sort correctly as plain strings.
func sortStringsDesc[T any](items []T, key func(T) string) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && key(items[j]) > key(items[j-1]); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// coverageTotals is coverageTotalsForEngagements' own per-engagement result: Tested is
// execution_coverage rows already marked tested_no_finding/tested_with_finding; Total is the full
// scope size (asset count times the bound methodology's own step-technique link count), zero for
// an engagement with no bound methodology yet -- an honest zero, not a divide-by-zero a caller must
// guard against separately (a caller comparing Tested/Total for a percentage still checks Total > 0
// itself, the same as every other coverage percentage in this codebase already does).
type coverageTotals struct {
	tested, total int
}

// coverageTotalsForEngagements computes coverage for many engagements in three grouped queries,
// each supported by an existing index (idx_execution_coverage_engagement; asset's own
// engagement_id; engagement_methodology's own primary key) -- never a per-engagement round trip,
// and never a scan of execution_coverage or asset at large.
func coverageTotalsForEngagements(
	ctx context.Context, q querier, engagementIDs []string,
) (map[string]coverageTotals, error) {
	out := make(map[string]coverageTotals, len(engagementIDs))
	if len(engagementIDs) == 0 {
		return out, nil
	}
	placeholders, args := inClause(engagementIDs)

	testedRows, err := q.QueryContext(ctx, fmt.Sprintf(`
		SELECT engagement_id, COUNT(*)
		FROM execution_coverage
		WHERE engagement_id IN (%s) AND status IN ('tested_no_finding', 'tested_with_finding')
		GROUP BY engagement_id`, placeholders), args...)
	if err != nil {
		return nil, fmt.Errorf("count tested execution coverage: %w", err)
	}
	err = scanInto(testedRows, func(rows *sql.Rows) error {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		t := out[id]
		t.tested = n
		out[id] = t
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("count tested execution coverage: %w", err)
	}

	assetRows, err := q.QueryContext(ctx, fmt.Sprintf(`
		SELECT engagement_id, COUNT(*) FROM asset WHERE engagement_id IN (%s) GROUP BY engagement_id`,
		placeholders), args...)
	if err != nil {
		return nil, fmt.Errorf("count assets: %w", err)
	}
	assetCounts := map[string]int{}
	err = scanInto(assetRows, func(rows *sql.Rows) error {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		assetCounts[id] = n
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("count assets: %w", err)
	}

	stepTechRows, err := q.QueryContext(ctx, fmt.Sprintf(`
		SELECT em.engagement_id, COUNT(mst.id)
		FROM engagement_methodology em
		JOIN methodology_step ms ON ms.methodology_id = em.methodology_id
		JOIN methodology_step_technique mst ON mst.methodology_step_id = ms.id
		WHERE em.engagement_id IN (%s)
		GROUP BY em.engagement_id`, placeholders), args...)
	if err != nil {
		return nil, fmt.Errorf("count methodology step techniques: %w", err)
	}
	stepTechCounts := map[string]int{}
	err = scanInto(stepTechRows, func(rows *sql.Rows) error {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		stepTechCounts[id] = n
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("count methodology step techniques: %w", err)
	}

	for _, id := range engagementIDs {
		t := out[id]
		t.total = assetCounts[id] * stepTechCounts[id]
		out[id] = t
	}
	return out, nil
}

// openFindingTalliesForEngagements mirrors findingTalliesByEngagement's own shape (engagement.go),
// but scoped to disposition = 'none' -- a live, undismissed finding, the ticket's own "achados
// abertos" -- and grouped by the raw finding.severity, the ticket's own explicit choice, never
// severity_adjusted.
func openFindingTalliesForEngagements(
	ctx context.Context, q querier, engagementIDs []string,
) (bySeverity map[domain.Severity]int, total int, err error) {
	bySeverity = zeroSeverityCounts()
	if len(engagementIDs) == 0 {
		return bySeverity, 0, nil
	}
	placeholders, args := inClause(engagementIDs)
	rows, err := q.QueryContext(ctx, fmt.Sprintf(`
		SELECT severity, COUNT(*)
		FROM finding
		WHERE engagement_id IN (%s) AND disposition = 'none'
		GROUP BY severity`, placeholders), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("tally open findings: %w", err)
	}
	err = scanInto(rows, func(rows *sql.Rows) error {
		var severity string
		var n int
		if err := rows.Scan(&severity, &n); err != nil {
			return err
		}
		bySeverity[domain.Severity(severity)] = n
		total += n
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("tally open findings: %w", err)
	}
	return bySeverity, total, nil
}

// reportsReadyToReleaseForEngagements returns, per engagement, whether it has at least one
// generated_report row with status = 'ready' and released_at IS NULL -- migrations/0001's own
// CHECK (released_at IS NULL OR status = 'ready') already guarantees "released" implies "ready", so
// this is exactly "generated, never delivered" -- plus the total row COUNT across scope
// (PortfolioKPIs.ReportsReadyToRelease, which counts rows, not engagements).
func reportsReadyToReleaseForEngagements(
	ctx context.Context, q querier, engagementIDs []string,
) (byEngagement map[string]bool, total int, err error) {
	byEngagement = map[string]bool{}
	if len(engagementIDs) == 0 {
		return byEngagement, 0, nil
	}
	placeholders, args := inClause(engagementIDs)
	rows, err := q.QueryContext(ctx, fmt.Sprintf(`
		SELECT engagement_id, COUNT(*)
		FROM generated_report
		WHERE engagement_id IN (%s) AND status = 'ready' AND released_at IS NULL
		GROUP BY engagement_id`, placeholders), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("count reports ready to release: %w", err)
	}
	err = scanInto(rows, func(rows *sql.Rows) error {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		byEngagement[id] = n > 0
		total += n
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("count reports ready to release: %w", err)
	}
	return byEngagement, total, nil
}

// portfolioAttentionItems builds all four attention kinds, one query each, merges them in the
// ticket's own listed order (overdue retest, no disposition, report to release, window ending),
// and caps the merged list to portfolioAttentionListLimit -- overdueCount is the true count before
// capping, shared with PortfolioKPIs.OverdueRetestCount so the KPI and the list can never disagree.
func (s *Store) portfolioAttentionItems(
	ctx context.Context, engagementIDs []string, rows []activeEngagementRow, readyToRelease map[string]bool,
) (items []PortfolioAttentionItem, overdueCount int, err error) {
	byID := make(map[string]activeEngagementRow, len(rows))
	for _, r := range rows {
		byID[r.id] = r
	}
	if len(engagementIDs) == 0 {
		return nil, 0, nil
	}
	placeholders, args := inClause(engagementIDs)
	today := time.Now().UTC().Format("2006-01-02")

	// Overdue retest: a published finding, still open (not fixed, not partially fixed -- the
	// ticket's own narrower set than httpapi's isOverdue, which only excludes 'fixed'), whose
	// already-frozen remediation_due_on has passed. Never recomputed: remediation_due_on is read
	// exactly as store.ReleaseGeneratedReport's own fixRemediationDueOnForFirstRelease last wrote
	// it, months ago perhaps -- this function only compares it to today.
	overdueRows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT f.id, f.title, f.engagement_id, f.remediation_due_on
		FROM finding f
		WHERE f.engagement_id IN (%s) AND f.published_revision_id IS NOT NULL
		  AND f.verification_status IN ('open', 'reopened')
		  AND f.remediation_due_on IS NOT NULL AND f.remediation_due_on < ?
		ORDER BY f.remediation_due_on ASC`, placeholders), append(args, today)...)
	if err != nil {
		return nil, 0, fmt.Errorf("list overdue retests: %w", err)
	}
	err = scanInto(overdueRows, func(rows *sql.Rows) error {
		var findingID, title, engagementID, dueOn string
		if err := rows.Scan(&findingID, &title, &engagementID, &dueOn); err != nil {
			return err
		}
		overdueCount++
		eng := byID[engagementID]
		items = append(items, PortfolioAttentionItem{
			Kind: AttentionOverdueRetest, EngagementID: engagementID, EngagementTitle: eng.title,
			ClientName: eng.clientName, SubjectID: findingID, Title: title, Detail: dueOn, SortKey: dueOn,
		})
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list overdue retests: %w", err)
	}

	// No disposition: one item per engagement, naming how many, not one item per finding -- the
	// mockup's own "3 achados sem disposição" shape.
	noDispoRows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT engagement_id, COUNT(*) FROM finding
		WHERE engagement_id IN (%s) AND disposition = 'none'
		GROUP BY engagement_id`, placeholders), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list findings without disposition: %w", err)
	}
	err = scanInto(noDispoRows, func(rows *sql.Rows) error {
		var engagementID string
		var n int
		if err := rows.Scan(&engagementID, &n); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		eng := byID[engagementID]
		items = append(items, PortfolioAttentionItem{
			Kind: AttentionNoDisposition, EngagementID: engagementID, EngagementTitle: eng.title,
			ClientName: eng.clientName, Detail: fmt.Sprintf("%d", n), SortKey: eng.updatedAt,
		})
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list findings without disposition: %w", err)
	}

	// Report awaiting release: one item per engagement that has one, naming who generated the most
	// recent ready-but-unreleased report and when.
	reportRows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT gr.engagement_id, gr.id, gr.generated_by, gr.generated_at
		FROM generated_report gr
		WHERE gr.engagement_id IN (%s) AND gr.status = 'ready' AND gr.released_at IS NULL
		  AND gr.generated_at = (
		        SELECT MAX(gr2.generated_at) FROM generated_report gr2
		        WHERE gr2.engagement_id = gr.engagement_id AND gr2.status = 'ready' AND gr2.released_at IS NULL
		      )
		GROUP BY gr.engagement_id`, placeholders), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list reports awaiting release: %w", err)
	}
	err = scanInto(reportRows, func(rows *sql.Rows) error {
		var engagementID, reportID, generatedAt string
		var generatedBy sql.NullString
		if err := rows.Scan(&engagementID, &reportID, &generatedBy, &generatedAt); err != nil {
			return err
		}
		eng := byID[engagementID]
		items = append(items, PortfolioAttentionItem{
			Kind: AttentionReportToRelease, EngagementID: engagementID, EngagementTitle: eng.title,
			ClientName: eng.clientName, SubjectID: reportID, Detail: generatedBy.String, SortKey: generatedAt,
		})
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list reports awaiting release: %w", err)
	}

	// Window ending soon: still active, test_window_end within portfolioWindowEndingSoonDays.
	deadline := time.Now().UTC().AddDate(0, 0, portfolioWindowEndingSoonDays).Format("2006-01-02")
	for _, r := range rows {
		if r.testWindowEnd == nil || *r.testWindowEnd < today || *r.testWindowEnd > deadline {
			continue
		}
		items = append(items, PortfolioAttentionItem{
			Kind: AttentionWindowEnding, EngagementID: r.id, EngagementTitle: r.title,
			ClientName: r.clientName, Detail: *r.testWindowEnd, SortKey: *r.testWindowEnd,
		})
	}

	if len(items) > portfolioAttentionListLimit {
		items = items[:portfolioAttentionListLimit]
	}
	return items, overdueCount, nil
}

// portfolioActivityItems reads all four activity kinds independently (each capped at
// portfolioActivityListLimit before merging, so a single very active engagement cannot starve the
// other three kinds out of the merged, re-capped result), sorted most recent first.
func portfolioActivityItems(
	ctx context.Context, q querier, engagementIDs []string, rows []activeEngagementRow,
) ([]PortfolioActivityItem, error) {
	byID := make(map[string]activeEngagementRow, len(rows))
	for _, r := range rows {
		byID[r.id] = r
	}
	if len(engagementIDs) == 0 {
		return nil, nil
	}
	placeholders, args := inClause(engagementIDs)
	args = append(args, portfolioActivityListLimit)

	var items []PortfolioActivityItem

	createdRows, err := q.QueryContext(ctx, fmt.Sprintf(`
		SELECT f.id, f.title, f.engagement_id, f.created_by, u.display_name, f.created_at
		FROM finding f LEFT JOIN user_account u ON u.id = f.created_by
		WHERE f.engagement_id IN (%s)
		ORDER BY f.created_at DESC LIMIT ?`, placeholders), args...)
	if err != nil {
		return nil, fmt.Errorf("list finding-created activity: %w", err)
	}
	if err := appendPortfolioActivity(createdRows, ActivityFindingCreated, byID, &items); err != nil {
		return nil, fmt.Errorf("list finding-created activity: %w", err)
	}

	publishedRows, err := q.QueryContext(ctx, fmt.Sprintf(`
		SELECT fr.id, f.title, f.engagement_id, fr.created_by, u.display_name, fr.created_at
		FROM finding_revision fr
		JOIN finding f ON f.id = fr.finding_id
		LEFT JOIN user_account u ON u.id = fr.created_by
		WHERE f.engagement_id IN (%s)
		ORDER BY fr.created_at DESC LIMIT ?`, placeholders), args...)
	if err != nil {
		return nil, fmt.Errorf("list finding-published activity: %w", err)
	}
	if err := appendPortfolioActivity(publishedRows, ActivityFindingPublished, byID, &items); err != nil {
		return nil, fmt.Errorf("list finding-published activity: %w", err)
	}

	reportRows, err := q.QueryContext(ctx, fmt.Sprintf(`
		SELECT gr.id, gr.profile_name, gr.engagement_id, gr.generated_by, u.display_name, gr.generated_at
		FROM generated_report gr LEFT JOIN user_account u ON u.id = gr.generated_by
		WHERE gr.engagement_id IN (%s) AND gr.status = 'ready'
		ORDER BY gr.generated_at DESC LIMIT ?`, placeholders), args...)
	if err != nil {
		return nil, fmt.Errorf("list report-frozen activity: %w", err)
	}
	if err := appendPortfolioActivity(reportRows, ActivityReportFrozen, byID, &items); err != nil {
		return nil, fmt.Errorf("list report-frozen activity: %w", err)
	}

	retestRows, err := q.QueryContext(ctx, fmt.Sprintf(`
		SELECT r.id, f.title, f.engagement_id, r.performed_by, u.display_name, r.created_at
		FROM retest r
		JOIN finding f ON f.id = r.finding_id
		LEFT JOIN user_account u ON u.id = r.performed_by
		WHERE f.engagement_id IN (%s)
		ORDER BY r.created_at DESC LIMIT ?`, placeholders), args...)
	if err != nil {
		return nil, fmt.Errorf("list retest activity: %w", err)
	}
	if err := appendPortfolioActivity(retestRows, ActivityRetestRecorded, byID, &items); err != nil {
		return nil, fmt.Errorf("list retest activity: %w", err)
	}

	sortStringsDesc(items, func(a PortfolioActivityItem) string { return a.OccurredAt })
	if len(items) > portfolioActivityListLimit {
		items = items[:portfolioActivityListLimit]
	}
	return items, nil
}

// appendPortfolioActivity scans rows shaped (subjectID, subject, engagementID, actorUserID,
// actorDisplayName, occurredAt) -- the identical column order all four activity queries above
// share -- into items, tagged kind. The shared shape is what lets one scan helper serve all four
// instead of four near-identical copies.
func appendPortfolioActivity(
	rows *sql.Rows, kind PortfolioActivityKind, byID map[string]activeEngagementRow, items *[]PortfolioActivityItem,
) error {
	return scanInto(rows, func(rows *sql.Rows) error {
		var subjectID, subject, engagementID, occurredAt string
		var actorUserID, actorDisplayName sql.NullString
		if err := rows.Scan(&subjectID, &subject, &engagementID, &actorUserID, &actorDisplayName, &occurredAt); err != nil {
			return err
		}
		eng := byID[engagementID]
		item := PortfolioActivityItem{
			Kind: kind, EngagementID: engagementID, EngagementTitle: eng.title, ClientName: eng.clientName,
			ActorDisplayName: actorDisplayName.String, Subject: subject, OccurredAt: occurredAt,
		}
		if actorUserID.Valid {
			v := actorUserID.String
			item.ActorUserID = &v
		}
		*items = append(*items, item)
		return nil
	})
}

// portfolioResume hydrates PortfolioResume for engagementID, scoped: nil, no error, when
// engagementID is empty, names no engagement, or names one scope may not see -- the resume strip
// is simply absent in every one of those cases, never a leaked title or a 404 the caller has to
// handle specially.
func portfolioResume(
	ctx context.Context, q querier, scope PortfolioScope, engagementID string,
) (*PortfolioResume, error) {
	if engagementID == "" {
		return nil, nil
	}
	var title, clientName, updatedAt string
	err := q.QueryRowContext(ctx, `
		SELECT e.title, c.display_name, e.updated_at
		FROM engagement e
		JOIN client c ON c.id = e.client_id
		WHERE e.id = ?
		  AND (? = '' OR EXISTS (
		        SELECT 1 FROM engagement_member em WHERE em.engagement_id = e.id AND em.user_id = ?
		      ))`,
		engagementID, scope.MemberUserID, scope.MemberUserID,
	).Scan(&title, &clientName, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("resolve resume engagement %s: %w", engagementID, err)
	}

	var lastFindingActivity sql.NullString
	if err := q.QueryRowContext(ctx,
		`SELECT MAX(updated_at) FROM finding WHERE engagement_id = ?`, engagementID,
	).Scan(&lastFindingActivity); err != nil {
		return nil, fmt.Errorf("resolve last activity of engagement %s: %w", engagementID, err)
	}
	lastActivity := updatedAt
	if lastFindingActivity.Valid && lastFindingActivity.String > lastActivity {
		lastActivity = lastFindingActivity.String
	}

	cov, err := coverageTotalsForEngagements(ctx, q, []string{engagementID})
	if err != nil {
		return nil, fmt.Errorf("resolve coverage of engagement %s: %w", engagementID, err)
	}

	return &PortfolioResume{
		EngagementID: engagementID, EngagementTitle: title, ClientName: clientName,
		LastActivityAt: lastActivity, CoverageTested: cov[engagementID].tested, CoverageTotal: cov[engagementID].total,
	}, nil
}

// inClause is the shared "?, ?, ?" placeholder-and-args pair every multi-engagement query in this
// file needs for its own IN (...) clause -- findingTalliesByEngagement's (engagement.go) own
// inline version, factored out here since this file uses the identical pattern five times over.
func inClause(ids []string) (string, []any) {
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	return strings.Join(placeholders, ","), args
}

// scanInto runs fn over every row of rows, closing rows itself (joining a close error with
// whatever fn or rows.Err() already returned) -- the small "loop, scan, close, check Err" skeleton
// every query in this file otherwise repeats by hand.
func scanInto(rows *sql.Rows, fn func(*sql.Rows) error) (err error) {
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
