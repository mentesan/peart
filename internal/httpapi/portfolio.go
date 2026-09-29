// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// RegisterPortfolioRoutes registers task PAINEL's own route: the portfolio home's one-shot
// aggregate. Authenticated(): every pentester may see their own portfolio, the same
// "achados... nos engajamentos aos quais está vinculado" grant every other engagement-scoped route
// already relies on -- authorization scoping itself happens inside the handler (a pentester is
// always restricted to their own membership, never the query string's own choice), not at the
// route-declaration level, since both roles hit the same route.
func RegisterPortfolioRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /portfolio/dashboard", Authenticated(), portfolioDashboardHandler(st))
}

// ---------------------------------------------------------------------------------------------
// Response shapes
// ---------------------------------------------------------------------------------------------

type portfolioResumeResponse struct {
	EngagementID    string `json:"engagement_id"`
	EngagementTitle string `json:"engagement_title"`
	ClientName      string `json:"client_name"`
	LastActivityAt  string `json:"last_activity_at"`
	CoverageTested  int    `json:"coverage_tested"`
	CoverageTotal   int    `json:"coverage_total"`
}

type portfolioKPIsResponse struct {
	EngagementsByStatus       map[string]int `json:"engagements_by_status"`
	ReadyToReleaseEngagements int            `json:"ready_to_release_engagements"`
	OpenFindingsTotal         int            `json:"open_findings_total"`
	OpenFindingsBySeverity    map[string]int `json:"open_findings_by_severity"`
	ReportsReadyToRelease     int            `json:"reports_ready_to_release"`
	OverdueRetestCount        int            `json:"overdue_retest_count"`
}

type portfolioEngagementResponse struct {
	ID               string         `json:"id"`
	Title            string         `json:"title"`
	ClientID         string         `json:"client_id"`
	ClientName       string         `json:"client_name"`
	Status           string         `json:"status"`
	ReadyToRelease   bool           `json:"ready_to_release"`
	TestWindowStart  *string        `json:"test_window_start"`
	TestWindowEnd    *string        `json:"test_window_end"`
	CoverageTested   int            `json:"coverage_tested"`
	CoverageTotal    int            `json:"coverage_total"`
	FindingsTotal    int            `json:"findings_total"`
	SeverityCounts   map[string]int `json:"severity_counts"`
	LastActivityAt   string         `json:"last_activity_at"`
	MethodologyTitle *string        `json:"methodology_title"`
}

type portfolioAttentionItemResponse struct {
	Kind            string `json:"kind"`
	EngagementID    string `json:"engagement_id"`
	EngagementTitle string `json:"engagement_title"`
	ClientName      string `json:"client_name"`
	SubjectID       string `json:"subject_id,omitempty"`
	Title           string `json:"title,omitempty"`
	Detail          string `json:"detail"`
}

type portfolioActivityItemResponse struct {
	Kind             string  `json:"kind"`
	EngagementID     string  `json:"engagement_id"`
	EngagementTitle  string  `json:"engagement_title"`
	ClientName       string  `json:"client_name"`
	ActorUserID      *string `json:"actor_user_id"`
	ActorDisplayName string  `json:"actor_display_name"`
	Subject          string  `json:"subject"`
	OccurredAt       string  `json:"occurred_at"`
}

type portfolioDashboardResponse struct {
	Resume      *portfolioResumeResponse         `json:"resume"`
	KPIs        portfolioKPIsResponse            `json:"kpis"`
	Engagements []portfolioEngagementResponse    `json:"engagements"`
	Attention   []portfolioAttentionItemResponse `json:"attention"`
	Activity    []portfolioActivityItemResponse  `json:"activity"`
}

func severityCountsResponse(counts map[domain.Severity]int) map[string]int {
	out := make(map[string]int, len(counts))
	for sev, n := range counts {
		out[string(sev)] = n
	}
	return out
}

func newPortfolioDashboardResponse(d store.PortfolioDashboard) portfolioDashboardResponse {
	resp := portfolioDashboardResponse{
		KPIs: portfolioKPIsResponse{
			EngagementsByStatus:       map[string]int{},
			ReadyToReleaseEngagements: d.KPIs.ReadyToReleaseEngagements,
			OpenFindingsTotal:         d.KPIs.OpenFindingsTotal,
			OpenFindingsBySeverity:    severityCountsResponse(d.KPIs.OpenFindingsBySeverity),
			ReportsReadyToRelease:     d.KPIs.ReportsReadyToRelease,
			OverdueRetestCount:        d.KPIs.OverdueRetestCount,
		},
		Engagements: make([]portfolioEngagementResponse, 0, len(d.Engagements)),
		Attention:   make([]portfolioAttentionItemResponse, 0, len(d.Attention)),
		Activity:    make([]portfolioActivityItemResponse, 0, len(d.Activity)),
	}
	for status, n := range d.KPIs.EngagementsByStatus {
		resp.KPIs.EngagementsByStatus[string(status)] = n
	}
	if d.Resume != nil {
		resp.Resume = &portfolioResumeResponse{
			EngagementID: d.Resume.EngagementID, EngagementTitle: d.Resume.EngagementTitle,
			ClientName: d.Resume.ClientName, LastActivityAt: d.Resume.LastActivityAt,
			CoverageTested: d.Resume.CoverageTested, CoverageTotal: d.Resume.CoverageTotal,
		}
	}
	for _, e := range d.Engagements {
		resp.Engagements = append(resp.Engagements, portfolioEngagementResponse{
			ID: e.ID, Title: e.Title, ClientID: e.ClientID, ClientName: e.ClientName,
			Status: string(e.Status), ReadyToRelease: e.ReadyToRelease,
			TestWindowStart: e.TestWindowStart, TestWindowEnd: e.TestWindowEnd,
			CoverageTested: e.CoverageTested, CoverageTotal: e.CoverageTotal,
			FindingsTotal: e.FindingsTotal, SeverityCounts: severityCountsResponse(e.SeverityCounts),
			LastActivityAt: e.LastActivityAt, MethodologyTitle: e.MethodologyTitle,
		})
	}
	for _, a := range d.Attention {
		resp.Attention = append(resp.Attention, portfolioAttentionItemResponse{
			Kind: string(a.Kind), EngagementID: a.EngagementID, EngagementTitle: a.EngagementTitle,
			ClientName: a.ClientName, SubjectID: a.SubjectID, Title: a.Title, Detail: a.Detail,
		})
	}
	for _, a := range d.Activity {
		resp.Activity = append(resp.Activity, portfolioActivityItemResponse{
			Kind: string(a.Kind), EngagementID: a.EngagementID, EngagementTitle: a.EngagementTitle,
			ClientName: a.ClientName, ActorUserID: a.ActorUserID, ActorDisplayName: a.ActorDisplayName,
			Subject: a.Subject, OccurredAt: a.OccurredAt,
		})
	}
	return resp
}

// ---------------------------------------------------------------------------------------------
// GET /portfolio/dashboard
// ---------------------------------------------------------------------------------------------

// portfolioDashboardHandler translates actor into store.PortfolioScope the identical way
// listEngagementsHandler (engagement.go) already translates it for EngagementFilter.MemberUserID:
// an admin is unscoped by default, and may narrow to "só os meus" via ?scope=mine; a pentester is
// always scoped to their own membership, regardless of what the query string asks for -- the query
// parameter is never trusted to widen what a pentester may see, only to narrow what an admin sees.
func portfolioDashboardHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		scope := store.PortfolioScope{}
		if actor.Role != domain.UserRoleAdmin || r.URL.Query().Get("scope") == "mine" {
			scope.MemberUserID = actor.UserID
		}

		dashboard, err := st.PortfolioDashboard(r.Context(), scope, r.URL.Query().Get("last_engagement"))
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newPortfolioDashboardResponse(dashboard))
	}
}
