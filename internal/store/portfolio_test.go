// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// mustCreateEngagementWithStatus is mustCreateEngagement's own variant for the statuses/titles a
// portfolio test needs to distinguish between several engagements at once, which the generic
// fixture (always "Test engagement", always planning) cannot give.
func mustCreateEngagementWithStatus(
	t *testing.T, s *Store, clientID, title string, status domain.EngagementStatus,
) Engagement {
	t.Helper()
	e, err := s.CreateEngagement(context.Background(), EngagementInput{
		ClientID: clientID, Title: title, Status: status,
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	return e
}

func mustCreateSeverityFinding(t *testing.T, s *Store, engagementID, assetID string, severity domain.Severity) Finding {
	t.Helper()
	f, err := s.CreateFinding(context.Background(), engagementID, FindingInput{
		AssetID: assetID, Title: "Test finding", Severity: severity,
		ExecutiveSummary: "x", TechnicalDescription: "x", Recommendation: "x",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	return f
}

// mustBackdateRemediationDueOn directly rewrites finding.remediation_due_on, the same
// "raw SQL for a state the ordinary API path cannot conveniently produce" technique
// insertRawLibraryItem/insertRawUser already use elsewhere in this package: remediation_due_on only
// ever freezes to today-plus-N-days at release, and every domain.Severity's own
// DefaultRemediationDueDays is positive, so no engagement created through the real API during a
// test run can ever have a due date in the past without this.
func mustBackdateRemediationDueOn(t *testing.T, s *Store, findingID, dueOn string) {
	t.Helper()
	if _, err := s.db.ExecContext(context.Background(),
		`UPDATE finding SET remediation_due_on = ? WHERE id = ?`, dueOn, findingID,
	); err != nil {
		t.Fatalf("backdate remediation_due_on: %v", err)
	}
}

func TestPortfolioDashboardEmptyStateHasNoError(t *testing.T) {
	s := newTestStoreWithSchema(t)
	got, err := s.PortfolioDashboard(context.Background(), PortfolioScope{}, "")
	if err != nil {
		t.Fatalf("PortfolioDashboard: %v", err)
	}
	if got.Resume != nil {
		t.Errorf("Resume = %+v, want nil", got.Resume)
	}
	if len(got.Engagements) != 0 || len(got.Attention) != 0 || len(got.Activity) != 0 {
		t.Errorf("Engagements/Attention/Activity = %+v/%+v/%+v, want all empty",
			got.Engagements, got.Attention, got.Activity)
	}
	if got.KPIs.OpenFindingsTotal != 0 || got.KPIs.ReportsReadyToRelease != 0 || got.KPIs.OverdueRetestCount != 0 {
		t.Errorf("KPIs = %+v, want all zero", got.KPIs)
	}
	for _, sev := range []domain.Severity{
		domain.SeverityCritical, domain.SeverityHigh, domain.SeverityMedium, domain.SeverityLow, domain.SeverityInfo,
	} {
		if got.KPIs.OpenFindingsBySeverity[sev] != 0 {
			t.Errorf("OpenFindingsBySeverity[%s] = %d, want 0", sev, got.KPIs.OpenFindingsBySeverity[sev])
		}
	}
}

// TestPortfolioDashboardAggregatesKPIsAndEngagementList builds a small, deliberately varied
// portfolio (two clients, four active engagements across three statuses, one closed engagement
// that must never appear anywhere, findings of different severities and dispositions, one
// engagement with a ready-but-unreleased report) and checks every KPI and list entry against the
// numbers hand-computed from that fixture -- the same "assembled case, known answer" shape the
// ticket's own "Testes" section asks for.
func TestPortfolioDashboardAggregatesKPIsAndEngagementList(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)

	planning := mustCreateEngagementWithStatus(t, s, client.ID, "Planning eng", domain.EngagementPlanning)
	inProgress := mustCreateEngagementWithStatus(t, s, client.ID, "In progress eng", domain.EngagementInProgress)
	reviewing := mustCreateEngagementWithStatus(t, s, client.ID, "Reviewing eng", domain.EngagementReporting)
	readyToRelease := mustCreateEngagementWithStatus(t, s, client.ID, "Ready eng", domain.EngagementReporting)
	closed := mustCreateEngagementWithStatus(t, s, client.ID, "Closed eng", domain.EngagementClosed)

	aPlanning := mustCreateAsset(t, s, planning.ID)
	aInProgress := mustCreateAsset(t, s, inProgress.ID)
	aClosed := mustCreateAsset(t, s, closed.ID)

	// planning: one open critical, one dispositioned high (excluded from "open").
	mustCreateSeverityFinding(t, s, planning.ID, aPlanning.ID, domain.SeverityCritical)
	dispositioned := mustCreateSeverityFinding(t, s, planning.ID, aPlanning.ID, domain.SeverityHigh)
	_, err := s.SetDisposition(
		ctx, planning.ID, dispositioned.ID, domain.DispositionFalsePositive, "not exploitable", nil)
	if err != nil {
		t.Fatalf("SetDisposition: %v", err)
	}

	// in_progress: two open mediums.
	mustCreateSeverityFinding(t, s, inProgress.ID, aInProgress.ID, domain.SeverityMedium)
	mustCreateSeverityFinding(t, s, inProgress.ID, aInProgress.ID, domain.SeverityMedium)

	// closed: an open critical that must NEVER be counted anywhere -- "ativos" excludes closed.
	mustCreateSeverityFinding(t, s, closed.ID, aClosed.ID, domain.SeverityCritical)

	// readyToRelease: a ready, unreleased report -- the "a liberar" refinement.
	profileID := "profile-" + readyToRelease.ID
	insertRawReportProfile(t, s, profileID)
	report, err := s.CreateGeneratedReport(
		ctx, readyToRelease.ID, &profileID, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, readyToRelease.ID, report.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	got, err := s.PortfolioDashboard(ctx, PortfolioScope{}, "")
	if err != nil {
		t.Fatalf("PortfolioDashboard: %v", err)
	}

	if len(got.Engagements) != 4 {
		t.Fatalf("len(Engagements) = %d, want 4 (closed excluded)", len(got.Engagements))
	}
	for _, e := range got.Engagements {
		if e.ID == closed.ID {
			t.Errorf("closed engagement %s appears in the active list", closed.ID)
		}
	}

	wantByStatus := map[domain.EngagementStatus]int{
		domain.EngagementPlanning: 1, domain.EngagementInProgress: 1, domain.EngagementReporting: 2,
	}
	for status, want := range wantByStatus {
		if got.KPIs.EngagementsByStatus[status] != want {
			t.Errorf("EngagementsByStatus[%s] = %d, want %d", status, got.KPIs.EngagementsByStatus[status], want)
		}
	}
	if got.KPIs.ReadyToReleaseEngagements != 1 {
		t.Errorf("ReadyToReleaseEngagements = %d, want 1", got.KPIs.ReadyToReleaseEngagements)
	}
	if got.KPIs.ReportsReadyToRelease != 1 {
		t.Errorf("ReportsReadyToRelease = %d, want 1", got.KPIs.ReportsReadyToRelease)
	}

	// Open findings across the ACTIVE scope only: 1 critical (planning) + 2 medium (in_progress).
	// The dispositioned high and the closed engagement's own critical are both excluded.
	if got.KPIs.OpenFindingsTotal != 3 {
		t.Errorf("OpenFindingsTotal = %d, want 3", got.KPIs.OpenFindingsTotal)
	}
	if got.KPIs.OpenFindingsBySeverity[domain.SeverityCritical] != 1 {
		t.Errorf("OpenFindingsBySeverity[critical] = %d, want 1", got.KPIs.OpenFindingsBySeverity[domain.SeverityCritical])
	}
	if got.KPIs.OpenFindingsBySeverity[domain.SeverityMedium] != 2 {
		t.Errorf("OpenFindingsBySeverity[medium] = %d, want 2", got.KPIs.OpenFindingsBySeverity[domain.SeverityMedium])
	}
	if got.KPIs.OpenFindingsBySeverity[domain.SeverityHigh] != 0 {
		t.Errorf(
			"OpenFindingsBySeverity[high] = %d, want 0 (dispositioned)", got.KPIs.OpenFindingsBySeverity[domain.SeverityHigh])
	}

	var readyRow *PortfolioEngagement
	for i := range got.Engagements {
		if got.Engagements[i].ID == readyToRelease.ID {
			readyRow = &got.Engagements[i]
		}
	}
	if readyRow == nil {
		t.Fatal("readyToRelease engagement missing from the list")
	}
	if !readyRow.ReadyToRelease {
		t.Error("readyToRelease engagement's own ReadyToRelease = false, want true")
	}

	var reviewingRow *PortfolioEngagement
	for i := range got.Engagements {
		if got.Engagements[i].ID == reviewing.ID {
			reviewingRow = &got.Engagements[i]
		}
	}
	if reviewingRow == nil {
		t.Fatal("reviewing engagement missing from the list")
	}
	if reviewingRow.ReadyToRelease {
		t.Error("reviewing engagement's own ReadyToRelease = true, want false: it has no report at all")
	}

	var planningRow *PortfolioEngagement
	for i := range got.Engagements {
		if got.Engagements[i].ID == planning.ID {
			planningRow = &got.Engagements[i]
		}
	}
	if planningRow == nil {
		t.Fatal("planning engagement missing from the list")
	}
	if planningRow.FindingsTotal != 2 {
		t.Errorf("planning FindingsTotal = %d, want 2 (all findings, disposition irrelevant here)", planningRow.FindingsTotal)
	}
	if planningRow.SeverityCounts[domain.SeverityCritical] != 1 || planningRow.SeverityCounts[domain.SeverityHigh] != 1 {
		t.Errorf("planning SeverityCounts = %+v, want 1 critical and 1 high", planningRow.SeverityCounts)
	}
}

// TestPortfolioDashboardEngagementMethodologyTitle is task PAINEL-METHODOLOGY's own required proof:
// an engagement that has adopted a methodology reports that methodology's own title in its own
// PortfolioEngagement row, read live through a LEFT JOIN (engagement_methodology, methodology) --
// never a second, denormalised copy of the title -- and an engagement with no adoption at all (the
// ordinary case; adoption is optional) reports a nil pointer, not an empty string or a missing row.
func TestPortfolioDashboardEngagementMethodologyTitle(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)

	withMethodology := mustCreateEngagementWithStatus(t, s, client.ID, "Adopted eng", domain.EngagementPlanning)
	withoutMethodology := mustCreateEngagementWithStatus(t, s, client.ID, "Unadopted eng", domain.EngagementPlanning)

	methodology := mustCreateMethodology(t, s, MethodologyInput{
		Slug: "portfolio-methodology-test", Title: "Portfolio Test Methodology", Version: "1.0",
	})
	if err := s.BindEngagementMethodology(ctx, withMethodology.ID, methodology.ID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	got, err := s.PortfolioDashboard(ctx, PortfolioScope{}, "")
	if err != nil {
		t.Fatalf("PortfolioDashboard: %v", err)
	}
	if len(got.Engagements) != 2 {
		t.Fatalf("len(Engagements) = %d, want 2", len(got.Engagements))
	}

	var adoptedRow, unadoptedRow *PortfolioEngagement
	for i := range got.Engagements {
		switch got.Engagements[i].ID {
		case withMethodology.ID:
			adoptedRow = &got.Engagements[i]
		case withoutMethodology.ID:
			unadoptedRow = &got.Engagements[i]
		}
	}
	if adoptedRow == nil {
		t.Fatal("engagement with an adopted methodology missing from the list")
	}
	if unadoptedRow == nil {
		t.Fatal("engagement with no adopted methodology missing from the list")
	}

	if adoptedRow.MethodologyTitle == nil {
		t.Error("adopted engagement's own MethodologyTitle = nil, want the methodology's own title")
	} else if *adoptedRow.MethodologyTitle != "Portfolio Test Methodology" {
		t.Errorf("adopted engagement's own MethodologyTitle = %q, want %q",
			*adoptedRow.MethodologyTitle, "Portfolio Test Methodology")
	}
	if unadoptedRow.MethodologyTitle != nil {
		t.Errorf("unadopted engagement's own MethodologyTitle = %q, want nil", *unadoptedRow.MethodologyTitle)
	}
}

// TestPortfolioDashboardAuthorizationScoping is the ticket's own central test: a member sees only
// engagements they belong to, in every widget (list, KPIs, attention, activity); an admin
// (PortfolioScope{} -- empty MemberUserID) sees everything. Table-driven over the two roles against
// the identical two-engagement fixture, so the only thing that varies between the two subtests is
// scope itself.
func TestPortfolioDashboardAuthorizationScoping(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	member := mustCreateTestUser(t, s, "member@example.com")

	mine := mustCreateEngagementWithStatus(t, s, client.ID, "Mine", domain.EngagementInProgress)
	if _, err := s.SetEngagementMembers(ctx, mine.ID, []string{member}, nil); err != nil {
		t.Fatalf("SetEngagementMembers: %v", err)
	}
	other := mustCreateEngagementWithStatus(t, s, client.ID, "Not mine", domain.EngagementInProgress)

	aMine := mustCreateAsset(t, s, mine.ID)
	aOther := mustCreateAsset(t, s, other.ID)
	mustCreateSeverityFinding(t, s, mine.ID, aMine.ID, domain.SeverityHigh)
	mustCreateSeverityFinding(t, s, other.ID, aOther.ID, domain.SeverityCritical)

	tests := []struct {
		name          string
		scope         PortfolioScope
		wantEngIDs    map[string]bool
		wantOpenTotal int
	}{
		{
			name: "member sees only their own engagement", scope: PortfolioScope{MemberUserID: member},
			wantEngIDs: map[string]bool{mine.ID: true}, wantOpenTotal: 1,
		},
		{
			name: "admin (unscoped) sees every engagement", scope: PortfolioScope{},
			wantEngIDs: map[string]bool{mine.ID: true, other.ID: true}, wantOpenTotal: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.PortfolioDashboard(ctx, tt.scope, "")
			if err != nil {
				t.Fatalf("PortfolioDashboard: %v", err)
			}
			if len(got.Engagements) != len(tt.wantEngIDs) {
				t.Fatalf("len(Engagements) = %d, want %d: %+v", len(got.Engagements), len(tt.wantEngIDs), got.Engagements)
			}
			for _, e := range got.Engagements {
				if !tt.wantEngIDs[e.ID] {
					t.Errorf("engagement %s (%s) is out of scope but appeared in the list", e.ID, e.Title)
				}
			}
			if got.KPIs.OpenFindingsTotal != tt.wantOpenTotal {
				t.Errorf("OpenFindingsTotal = %d, want %d", got.KPIs.OpenFindingsTotal, tt.wantOpenTotal)
			}
			for _, item := range got.Attention {
				if !tt.wantEngIDs[item.EngagementID] {
					t.Errorf("attention item %+v names an out-of-scope engagement", item)
				}
			}
			for _, item := range got.Activity {
				if !tt.wantEngIDs[item.EngagementID] {
					t.Errorf("activity item %+v names an out-of-scope engagement", item)
				}
			}
		})
	}
}

// TestPortfolioResumeRespectsScope is the same authorization guarantee applied to the resume
// strip specifically: a client-supplied engagement id outside scope must never leak that
// engagement's own name or data, and must not error either -- Resume is simply nil, negation by
// default, the same as every other read in this package.
func TestPortfolioResumeRespectsScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	member := mustCreateTestUser(t, s, "member@example.com")

	notMine := mustCreateEngagementWithStatus(t, s, client.ID, "Not mine", domain.EngagementInProgress)

	got, err := s.PortfolioDashboard(ctx, PortfolioScope{MemberUserID: member}, notMine.ID)
	if err != nil {
		t.Fatalf("PortfolioDashboard: %v", err)
	}
	if got.Resume != nil {
		t.Errorf("Resume = %+v, want nil: %s is out of scope for %s", got.Resume, notMine.ID, member)
	}

	adminGot, err := s.PortfolioDashboard(ctx, PortfolioScope{}, notMine.ID)
	if err != nil {
		t.Fatalf("PortfolioDashboard (admin): %v", err)
	}
	if adminGot.Resume == nil || adminGot.Resume.EngagementID != notMine.ID {
		t.Errorf("Resume (admin) = %+v, want it populated for %s", adminGot.Resume, notMine.ID)
	}
}

// TestPortfolioDashboardOverdueRetestReusesFrozenDueDate is the ticket's own required proof that
// "reteste vencido" reuses the already-frozen remediation_due_on rather than recomputing anything:
// two published, still-open findings get the identical backdated due date, but only the one whose
// verification_status is still open/reopened counts -- a 'fixed' finding past the same date is not
// overdue, the identical exclusion httpapi's own isOverdue (finding.go) applies, reimplemented here
// (store cannot import httpapi) but checked against the same two-condition shape.
func TestPortfolioDashboardOverdueRetestReusesFrozenDueDate(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	engagement := mustCreateEngagementWithStatus(t, s, client.ID, "Overdue eng", domain.EngagementInProgress)
	asset := mustCreateAsset(t, s, engagement.ID)

	stillOpen := mustCreateCompleteFinding(t, s, engagement.ID, asset.ID)
	if _, err := s.Publish(ctx, engagement.ID, stillOpen.ID, "", nil); err != nil {
		t.Fatalf("Publish (stillOpen): %v", err)
	}
	mustBackdateRemediationDueOn(t, s, stillOpen.ID, "2020-01-01")

	fixed, err := s.CreateFinding(ctx, engagement.ID, completeFindingInput(asset.ID), nil)
	if err != nil {
		t.Fatalf("CreateFinding (fixed): %v", err)
	}
	if _, err := s.Publish(ctx, engagement.ID, fixed.ID, "", nil); err != nil {
		t.Fatalf("Publish (fixed): %v", err)
	}
	mustBackdateRemediationDueOn(t, s, fixed.ID, "2020-01-01")
	if _, err := s.db.ExecContext(ctx,
		`UPDATE finding SET verification_status = 'fixed' WHERE id = ?`, fixed.ID,
	); err != nil {
		t.Fatalf("mark fixed: %v", err)
	}

	got, err := s.PortfolioDashboard(ctx, PortfolioScope{}, "")
	if err != nil {
		t.Fatalf("PortfolioDashboard: %v", err)
	}
	if got.KPIs.OverdueRetestCount != 1 {
		t.Fatalf("OverdueRetestCount = %d, want 1 (only the still-open finding)", got.KPIs.OverdueRetestCount)
	}
	var overdueItems []PortfolioAttentionItem
	for _, item := range got.Attention {
		if item.Kind == AttentionOverdueRetest {
			overdueItems = append(overdueItems, item)
		}
	}
	if len(overdueItems) != 1 || overdueItems[0].SubjectID != stillOpen.ID {
		t.Fatalf("overdue attention items = %+v, want exactly one naming %s", overdueItems, stillOpen.ID)
	}
}

// TestPortfolioDashboardEngagementsOrderedByRecentActivity is the store-level proof behind the
// Painel's own list ordering: most recently active first, where "active" means a finding write
// inside the engagement, not only an edit to the engagement row itself -- the identical
// COALESCE(MAX(finding.updated_at), engagement.updated_at) semantics EngagementListItem.
// LastActivityAt already documents (engagement.go), applied here instead of the engagement row's
// own updated_at alone.
func TestPortfolioDashboardEngagementsOrderedByRecentActivity(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)

	// touchedByFinding is created FIRST (so its own engagement.updated_at is the OLDEST of the two),
	// but a finding is added to it AFTER the second engagement already exists -- proving the list
	// follows finding activity, not engagement row creation order.
	touchedByFinding := mustCreateEngagementWithStatus(t, s, client.ID, "Touched by finding", domain.EngagementInProgress)
	untouched := mustCreateEngagementWithStatus(t, s, client.ID, "Untouched", domain.EngagementInProgress)

	asset := mustCreateAsset(t, s, touchedByFinding.ID)
	mustCreateSeverityFinding(t, s, touchedByFinding.ID, asset.ID, domain.SeverityLow)

	got, err := s.PortfolioDashboard(ctx, PortfolioScope{}, "")
	if err != nil {
		t.Fatalf("PortfolioDashboard: %v", err)
	}
	if len(got.Engagements) != 2 {
		t.Fatalf("len(Engagements) = %d, want 2", len(got.Engagements))
	}
	if got.Engagements[0].ID != touchedByFinding.ID {
		t.Errorf("Engagements[0] = %q, want %q (most recent finding activity, despite being created first)",
			got.Engagements[0].Title, touchedByFinding.Title)
	}
	if got.Engagements[1].ID != untouched.ID {
		t.Errorf("Engagements[1] = %q, want %q", got.Engagements[1].Title, untouched.Title)
	}
}
