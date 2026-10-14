// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"testing"

	"github.com/mentesan/peart/internal/compliance"
	"github.com/mentesan/peart/internal/domain"
)

func strp(s string) *string { return &s }

// TestCloneEngagementCopiesShellAndResetsState is task CLONE-A1's own required proof, in one test:
// config and narrative copy verbatim (including an empty, herda-state field staying empty), the code
// and id are genuinely new, frameworks/assets/members/source IPs (address and note both) are copied,
// coverage resets tested_* to not_tested but preserves not_applicable exactly, asset_id on the
// copied coverage row is remapped to the clone's own new asset, status resets to planning, dates and
// retention reset to nil/"", and the source's own data key is never copied onto the clone.
func TestCloneEngagementCopiesShellAndResetsState(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)

	leadUserID := mustCreateInternalUser(t, s, "lead@example.com")
	memberUserID := mustCreateInternalUser(t, s, "member@example.com")
	actorUserID := mustCreateInternalUser(t, s, "actor@example.com")

	source, err := s.CreateEngagement(ctx, EngagementInput{
		ClientID: c.ID, Title: "Q1 recurring pentest", Status: domain.EngagementInProgress,
		LeadUserID:      &leadUserID,
		StartsOn:        strp("2026-01-01"),
		EndsOn:          strp("2026-01-31"),
		TestWindowStart: strp("2026-01-01T09:00:00Z"),
		TestWindowEnd:   strp("2026-01-31T18:00:00Z"),
		SourceIPs:       []string{"203.0.113.5"},
		Timezone:        "America/Sao_Paulo", ReportLocale: "pt-BR",
		ScopeText: "In scope: app.example.com", MethodologyText: "OWASP WSTG",
		RetentionUntil: strp("2027-01-01"), RetentionOwner: "Legal",
		ReportOpeningTitle:  "Web Application Penetration Test Report",
		ConfidentialityText: "", // deliberately empty: proves the herda ('') state survives cloning
		ObjectiveText:       "Identify exploitable vulnerabilities.",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}

	// engagement_source_ip.note has no Go-level field anywhere (SourceIPs is address-only), so it is
	// set directly, the same way the task's own ticket singles it out as a column worth a dedicated
	// mention.
	if _, err := s.db.ExecContext(ctx,
		`UPDATE engagement_source_ip SET note = ? WHERE engagement_id = ? AND address = ?`,
		"office VPN", source.ID, "203.0.113.5",
	); err != nil {
		t.Fatalf("set source ip note: %v", err)
	}

	// A non-NULL data_key_enc on the source, so "never copied" is a real assertion, not a vacuous
	// NULL-equals-NULL one: ensureEngagementIdentity's own doc comment is what makes this column
	// meaningful, but a raw bytes value is enough to prove CloneEngagement never reads it.
	if _, err := s.db.ExecContext(ctx,
		`UPDATE engagement SET data_key_enc = ? WHERE id = ?`, []byte("fake-wrapped-key"), source.ID,
	); err != nil {
		t.Fatalf("set fake data key: %v", err)
	}

	frameworkID := "clone-fw"
	insertRawFramework(t, s, frameworkID)
	if _, err := s.SetEngagementFrameworks(ctx, source.ID, []string{frameworkID}); err != nil {
		t.Fatalf("SetEngagementFrameworks: %v", err)
	}
	if err := s.SetEngagementComplianceFrameworks(ctx, source.ID, []string{compliance.FrameworkLGPD}); err != nil {
		t.Fatalf("SetEngagementComplianceFrameworks: %v", err)
	}

	assetA, err := s.CreateAsset(ctx, source.ID, AssetInput{
		Name: "app.example.com", Kind: domain.AssetKindWebApp, TestType: domain.TestTypeGrayBox,
		ScopeText: "Login and checkout flows only.", Position: 0,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}

	categoryID := "clone-cat"
	insertRawCategory(t, s, categoryID, frameworkID)
	insertRawTestCase(t, s, "clone-tc-tested", frameworkID, categoryID, true)
	insertRawTestCase(t, s, "clone-tc-na", frameworkID, categoryID, true)

	if _, err := s.SetCoverage(ctx, source.ID, assetA.ID, "clone-tc-tested", CoverageInput{
		Status: domain.CoverageTestedWithFinding,
	}, &actorUserID); err != nil {
		t.Fatalf("SetCoverage (tested): %v", err)
	}
	if _, err := s.SetCoverage(ctx, source.ID, assetA.ID, "clone-tc-na", CoverageInput{
		Status: domain.CoverageNotApplicable, Reason: "No admin panel in this engagement's scope.",
	}, &actorUserID); err != nil {
		t.Fatalf("SetCoverage (not_applicable): %v", err)
	}

	// The lead travels in the list, because the lead is a member (task
	// THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT): dropping them here without naming another is refused now,
	// and this fixture wants the source engagement in the state the product actually writes.
	if _, err := s.SetEngagementMembers(ctx, source.ID, []string{memberUserID, leadUserID}, &leadUserID); err != nil {
		t.Fatalf("SetEngagementMembers: %v", err)
	}

	clone, err := s.CloneEngagement(ctx, source.ID, nil, &actorUserID)
	if err != nil {
		t.Fatalf("CloneEngagement: %v", err)
	}

	// --- identity: new id, new code, never the source's own ---
	if clone.ID == source.ID {
		t.Error("clone.ID equals source.ID, want a new id")
	}
	if clone.Code == source.Code {
		t.Errorf("clone.Code = %q, want different from source's own %q", clone.Code, source.Code)
	}

	// --- config and narrative: copied verbatim, empty stays empty ---
	if clone.ClientID != source.ClientID {
		t.Errorf("ClientID = %q, want %q", clone.ClientID, source.ClientID)
	}
	if clone.Title != source.Title {
		t.Errorf("Title = %q, want %q (no override given)", clone.Title, source.Title)
	}
	if clone.LeadUserID == nil || *clone.LeadUserID != leadUserID {
		t.Errorf("LeadUserID = %v, want %q", clone.LeadUserID, leadUserID)
	}
	if clone.Timezone != "America/Sao_Paulo" || clone.ReportLocale != "pt-BR" {
		t.Errorf("Timezone/ReportLocale = %q/%q, want America/Sao_Paulo/pt-BR", clone.Timezone, clone.ReportLocale)
	}
	if clone.ScopeText != source.ScopeText || clone.MethodologyText != source.MethodologyText {
		t.Errorf("ScopeText/MethodologyText = %q/%q, want %q/%q",
			clone.ScopeText, clone.MethodologyText, source.ScopeText, source.MethodologyText)
	}
	if clone.ReportOpeningTitle != source.ReportOpeningTitle {
		t.Errorf("ReportOpeningTitle = %q, want %q", clone.ReportOpeningTitle, source.ReportOpeningTitle)
	}
	if clone.ObjectiveText != source.ObjectiveText {
		t.Errorf("ObjectiveText = %q, want %q", clone.ObjectiveText, source.ObjectiveText)
	}
	if clone.ConfidentialityText != "" {
		t.Errorf("ConfidentialityText = %q, want empty: the herda ('') state must survive cloning", clone.ConfidentialityText)
	}

	// --- reset: status, dates, retention ---
	if clone.Status != domain.EngagementPlanning {
		t.Errorf("Status = %q, want planning", clone.Status)
	}
	if clone.StartsOn != nil || clone.EndsOn != nil || clone.TestWindowStart != nil || clone.TestWindowEnd != nil {
		t.Errorf("dates = %v/%v/%v/%v, want all nil",
			clone.StartsOn, clone.EndsOn, clone.TestWindowStart, clone.TestWindowEnd)
	}
	if clone.RetentionUntil != nil {
		t.Errorf("RetentionUntil = %v, want nil", clone.RetentionUntil)
	}
	if clone.RetentionOwner != "" {
		t.Errorf("RetentionOwner = %q, want empty", clone.RetentionOwner)
	}

	// --- source IPs: address and note both ---
	if len(clone.SourceIPs) != 1 || clone.SourceIPs[0] != "203.0.113.5" {
		t.Fatalf("SourceIPs = %v, want [203.0.113.5]", clone.SourceIPs)
	}
	var cloneIPNote string
	if err := s.db.QueryRowContext(ctx,
		`SELECT note FROM engagement_source_ip WHERE engagement_id = ? AND address = ?`, clone.ID, "203.0.113.5",
	).Scan(&cloneIPNote); err != nil {
		t.Fatalf("read cloned source ip note: %v", err)
	}
	if cloneIPNote != "office VPN" {
		t.Errorf("cloned source ip note = %q, want %q", cloneIPNote, "office VPN")
	}

	// --- frameworks ---
	cloneFrameworks, err := s.ListEngagementFrameworks(ctx, clone.ID)
	if err != nil {
		t.Fatalf("ListEngagementFrameworks: %v", err)
	}
	if len(cloneFrameworks) != 1 || cloneFrameworks[0].ID != frameworkID {
		t.Fatalf("cloned frameworks = %+v, want [%s]", cloneFrameworks, frameworkID)
	}

	// --- compliance framework selection (task SELECTION-1) ---
	cloneComplianceFrameworks, err := s.GetEnabledComplianceFrameworks(ctx, clone.ID)
	if err != nil {
		t.Fatalf("GetEnabledComplianceFrameworks: %v", err)
	}
	wantCompliance := []string{compliance.FrameworkNIST80053, compliance.FrameworkLGPD}
	if len(cloneComplianceFrameworks) != len(wantCompliance) ||
		cloneComplianceFrameworks[0] != wantCompliance[0] || cloneComplianceFrameworks[1] != wantCompliance[1] {
		t.Fatalf("cloned compliance frameworks = %v, want %v (LGPD opt-in must survive the clone)",
			cloneComplianceFrameworks, wantCompliance)
	}

	// --- assets: same content, new ids ---
	cloneAssets, err := s.ListAssets(ctx, clone.ID)
	if err != nil {
		t.Fatalf("ListAssets: %v", err)
	}
	if len(cloneAssets) != 1 {
		t.Fatalf("len(cloneAssets) = %d, want 1", len(cloneAssets))
	}
	cloneAsset := cloneAssets[0]
	if cloneAsset.ID == assetA.ID {
		t.Error("cloned asset id equals the source asset id, want a new id")
	}
	if cloneAsset.Name != assetA.Name || cloneAsset.ScopeText != assetA.ScopeText || cloneAsset.Kind != assetA.Kind {
		t.Errorf("cloned asset = %+v, want it to match source asset %+v in name/kind/scope_text", cloneAsset, assetA)
	}

	// --- coverage: tested_* resets, not_applicable preserved, asset_id remapped ---
	var (
		testedStatus, testedReason, testedOrigin string
		testedAssetID                            string
	)
	if err := s.db.QueryRowContext(ctx,
		`SELECT asset_id, status, reason, origin FROM coverage WHERE engagement_id = ? AND test_case_id = ?`,
		clone.ID, "clone-tc-tested",
	).Scan(&testedAssetID, &testedStatus, &testedReason, &testedOrigin); err != nil {
		t.Fatalf("read cloned tested coverage: %v", err)
	}
	if testedStatus != string(domain.CoverageNotTested) {
		t.Errorf("cloned tested_with_finding row status = %q, want not_tested", testedStatus)
	}
	if testedOrigin != string(CoverageOriginDefault) {
		t.Errorf("cloned tested_with_finding row origin = %q, want default", testedOrigin)
	}
	if testedReason != "" {
		t.Errorf("cloned tested_with_finding row reason = %q, want empty", testedReason)
	}
	if testedAssetID != cloneAsset.ID {
		t.Errorf("cloned tested_with_finding row asset_id = %q, want the clone's own asset %q", testedAssetID, cloneAsset.ID)
	}

	var naStatus, naReason, naOrigin string
	if err := s.db.QueryRowContext(ctx,
		`SELECT status, reason, origin FROM coverage WHERE engagement_id = ? AND test_case_id = ?`,
		clone.ID, "clone-tc-na",
	).Scan(&naStatus, &naReason, &naOrigin); err != nil {
		t.Fatalf("read cloned not_applicable coverage: %v", err)
	}
	if naStatus != string(domain.CoverageNotApplicable) {
		t.Errorf("cloned not_applicable row status = %q, want not_applicable", naStatus)
	}
	if naOrigin != string(CoverageOriginManual) {
		t.Errorf("cloned not_applicable row origin = %q, want manual (preserved)", naOrigin)
	}
	if naReason != "No admin panel in this engagement's scope." {
		t.Errorf("cloned not_applicable row reason = %q, want it preserved verbatim", naReason)
	}

	// --- members ---
	cloneMembers, err := s.ListEngagementMembers(ctx, clone.ID)
	if err != nil {
		t.Fatalf("ListEngagementMembers: %v", err)
	}
	cloned := map[string]bool{}
	for _, m := range cloneMembers {
		cloned[m.UserID] = true
	}
	if len(cloneMembers) != 2 || !cloned[memberUserID] || !cloned[leadUserID] {
		t.Fatalf("cloned members = %+v, want both %s and the lead %s", cloneMembers, memberUserID, leadUserID)
	}

	// --- the data key is never copied ---
	var cloneDataKey []byte
	var cloneDataKeyDestroyedAt *string
	if err := s.db.QueryRowContext(ctx,
		`SELECT data_key_enc, data_key_destroyed_at FROM engagement WHERE id = ?`, clone.ID,
	).Scan(&cloneDataKey, &cloneDataKeyDestroyedAt); err != nil {
		t.Fatalf("read cloned engagement data key columns: %v", err)
	}
	if cloneDataKey != nil {
		t.Error("clone's own data_key_enc is non-nil, want nil: the source's own key must never be copied")
	}
	if cloneDataKeyDestroyedAt != nil {
		t.Error("clone's own data_key_destroyed_at is non-nil, want nil")
	}

	// --- no findings/evidence/reports in the clone ---
	var findingCount int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM finding WHERE engagement_id = ?`, clone.ID,
	).Scan(&findingCount); err != nil {
		t.Fatalf("count cloned findings: %v", err)
	}
	if findingCount != 0 {
		t.Errorf("finding count in clone = %d, want 0", findingCount)
	}
}

// TestCloneEngagementTitleOverride proves the optional newTitle argument: non-nil and non-empty
// overrides the source's own title, exactly once, without disturbing anything else copied.
func TestCloneEngagementTitleOverride(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	source := mustCreateEngagement(t, s, c.ID)

	newTitle := "Q2 follow-up engagement"
	clone, err := s.CloneEngagement(ctx, source.ID, &newTitle, nil)
	if err != nil {
		t.Fatalf("CloneEngagement: %v", err)
	}
	if clone.Title != newTitle {
		t.Errorf("Title = %q, want the override %q", clone.Title, newTitle)
	}
}

// TestCloneEngagementNotFound proves ErrNotFound for a source id that does not exist -- the same
// negation-by-default shape GetEngagement itself already has.
func TestCloneEngagementNotFound(t *testing.T) {
	if _, err := newTestStoreWithSchema(t).CloneEngagement(context.Background(), "does-not-exist", nil, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("CloneEngagement error = %v, want ErrNotFound", err)
	}
}

// TestCloneEngagementIsAtomicOnFailure proves task CLONE-A1's own "transação única" requirement: an
// actor id that does not exist in user_account violates coverage.updated_by's own foreign key
// exactly when the coverage-copy step runs, well after the new engagement row and its asset have
// already been inserted on the same *sql.Tx -- if the whole clone were not one transaction, a
// partial engagement (with no coverage) would survive this failure. Neither the engagement count nor
// the asset count changes, proving nothing partial was left behind.
func TestCloneEngagementIsAtomicOnFailure(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	source := mustCreateEngagement(t, s, c.ID)
	asset := mustCreateAsset(t, s, source.ID)

	categoryID := "atomic-cat"
	insertRawFramework(t, s, "atomic-fw")
	insertRawCategory(t, s, categoryID, "atomic-fw")
	insertRawTestCase(t, s, "atomic-tc", "atomic-fw", categoryID, true)
	if _, err := s.SetCoverage(ctx, source.ID, asset.ID, "atomic-tc", CoverageInput{
		Status: domain.CoverageTestedNoFinding,
	}, nil); err != nil {
		t.Fatalf("SetCoverage: %v", err)
	}

	beforeEngagements := countRows(t, s, `SELECT count(*) FROM engagement`)
	beforeAssets := countRows(t, s, `SELECT count(*) FROM asset`)

	bogusActor := "does-not-exist-in-user-account"
	if _, err := s.CloneEngagement(ctx, source.ID, nil, &bogusActor); err == nil {
		t.Fatal("CloneEngagement with a nonexistent actor = nil error, want a foreign key failure")
	}

	afterEngagements := countRows(t, s, `SELECT count(*) FROM engagement`)
	afterAssets := countRows(t, s, `SELECT count(*) FROM asset`)
	if afterEngagements != beforeEngagements {
		t.Errorf("engagement count = %d after a failed clone, want unchanged %d", afterEngagements, beforeEngagements)
	}
	if afterAssets != beforeAssets {
		t.Errorf("asset count = %d after a failed clone, want unchanged %d", afterAssets, beforeAssets)
	}
}
