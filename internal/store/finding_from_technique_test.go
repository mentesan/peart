// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

func TestBuildFindingDefaultsFromTechnique(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)

	defaults, err := s.BuildFindingDefaultsFromTechnique(ctx, "TECH-CONF-001", "en")
	if err != nil {
		t.Fatalf("BuildFindingDefaultsFromTechnique: %v", err)
	}

	want, err := s.GetTechnique(ctx, "TECH-CONF-001", "en")
	if err != nil {
		t.Fatalf("GetTechnique: %v", err)
	}
	if defaults.Title != want.Title {
		t.Errorf("Title = %q, want %q", defaults.Title, want.Title)
	}
	if defaults.TechnicalDescription != want.Objective {
		t.Errorf("TechnicalDescription = %q, want objective %q", defaults.TechnicalDescription, want.Objective)
	}
	if defaults.Recommendation != want.Remediation {
		t.Errorf("Recommendation = %q, want remediation %q", defaults.Recommendation, want.Remediation)
	}
	if defaults.ReferencesNote == "" {
		t.Fatalf("ReferencesNote is empty, want a formatted list (TECH-CONF-001 has references)")
	}
	for _, r := range want.References {
		if !strings.Contains(defaults.ReferencesNote, r.Title) || !strings.Contains(defaults.ReferencesNote, r.URL) {
			t.Errorf("ReferencesNote missing reference %+v: %q", r, defaults.ReferencesNote)
		}
	}

	// Fields with no technique-derived default stay zero.
	if defaults.AssetID != "" || defaults.Severity != "" {
		t.Errorf("AssetID/Severity should stay zero, got %+v", defaults)
	}

	// The caller's own FindingInput overrides these defaults wholesale, field by field: this is a
	// plain Go value, so "overridden by findingInput" is just the caller assigning over it before
	// passing it to CreateFindingFromTechnique -- nothing in this store package needs to merge
	// anything.
	overridden := defaults
	overridden.Title = "Pentester's own title"
	if overridden.Title == defaults.Title {
		t.Fatalf("test setup broken: override did not change Title")
	}
}

// technique2CreationFixture is TestCreateFindingFromTechnique's own shared setup: an engagement, an
// asset, the bundled methodology (imported with its steps and technique links), and a real user.
type findingFromTechniqueFixture struct {
	s            *Store
	engagementID string
	assetID      string
	stepID       string
	techniqueID  string
	externalID   string
	userID       string
}

func setupFindingFromTechniqueFixture(t *testing.T) findingFromTechniqueFixture {
	t.Helper()
	ctx := context.Background()
	s := newMethodologyLibrary(t)
	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)
	asset := mustCreateAsset(t, s, engagement.ID)
	userID := mustCreateInternalUser(t, s, "pentester@example.com")

	m, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	var stepID, techniqueID, externalID string
	for _, st := range m.Steps {
		if st.Title == "Configuration and deployment" {
			stepID = st.ID
			techniqueID = st.Techniques[0].TechniqueID
			externalID = st.Techniques[0].ExternalID
		}
	}
	if stepID == "" || techniqueID == "" {
		t.Fatalf("fixture step/technique not found")
	}

	return findingFromTechniqueFixture{
		s: s, engagementID: engagement.ID, assetID: asset.ID,
		stepID: stepID, techniqueID: techniqueID, externalID: externalID, userID: userID,
	}
}

func TestCreateFindingFromTechnique(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)

	findingID, err := f.s.CreateFindingFromTechnique(ctx, f.engagementID, f.assetID, f.stepID, f.techniqueID,
		FindingInput{Title: "Weak transport security", Severity: domain.SeverityMedium}, &f.userID)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}
	if findingID == "" {
		t.Fatalf("empty finding id")
	}

	var originTechniqueID, originStepID sql.NullString
	var title string
	if err := f.s.db.QueryRowContext(ctx,
		`SELECT title, origin_technique_id, origin_step_id FROM finding WHERE id = ?`, findingID,
	).Scan(&title, &originTechniqueID, &originStepID); err != nil {
		t.Fatalf("query finding: %v", err)
	}
	if title != "Weak transport security" {
		t.Errorf("title = %q, want caller's own value (findingInput prevails)", title)
	}
	if !originTechniqueID.Valid || originTechniqueID.String != f.techniqueID {
		t.Errorf("origin_technique_id = %v, want %s", originTechniqueID, f.techniqueID)
	}
	if !originStepID.Valid || originStepID.String != f.stepID {
		t.Errorf("origin_step_id = %v, want %s", originStepID, f.stepID)
	}
	// The primary link, which is what task FINAL-1 replaced the frozen technique_snapshot with: the
	// finding says which technique it answers to, and that technique's own text is read live.
	links, err := f.s.ListFindingTechniques(ctx, findingID)
	if err != nil {
		t.Fatalf("ListFindingTechniques: %v", err)
	}
	if len(links) != 1 || links[0].TechniqueID != f.techniqueID || links[0].MethodologyStepID != f.stepID {
		t.Fatalf("links = %+v, want exactly the technique and step it was created from", links)
	}
	if links[0].Position != 0 {
		t.Errorf("link position = %d, want 0 (the primary link)", links[0].Position)
	}

	coverage, err := f.s.GetExecutionCoverage(ctx, f.engagementID, "")
	if err != nil {
		t.Fatalf("GetExecutionCoverage: %v", err)
	}
	var found bool
	for _, c := range coverage {
		if c.MethodologyStepID == f.stepID && c.TechniqueID == f.techniqueID {
			found = true
			if c.Status != domain.CoverageTestedWithFinding {
				t.Errorf("status = %q, want tested_with_finding", c.Status)
			}
			if c.UpdatedBy == nil || *c.UpdatedBy != f.userID {
				t.Errorf("updated_by = %v, want %s", c.UpdatedBy, f.userID)
			}
		}
	}
	if !found {
		t.Fatalf("no execution_coverage row for step %s, technique %s", f.stepID, f.techniqueID)
	}
}

// TestCreateFindingFromTechniqueKeepsContentWhenTheTechniqueChanges is what replaced this file's own
// snapshot-immutability test when task FINAL-1 retired technique_snapshot. The guarantee moved but
// did not weaken: the finding's own content is authored, sovereign and untouched by anything that
// happens to the technique afterwards, and the link keeps naming that technique so the editor can
// show its current text as a live suggestion instead of a copy made on the day.
func TestCreateFindingFromTechniqueKeepsContentWhenTheTechniqueChanges(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)

	findingID, err := f.s.CreateFindingFromTechnique(ctx, f.engagementID, f.assetID, f.stepID, f.techniqueID,
		FindingInput{
			Title: "Weak transport security", Severity: domain.SeverityMedium,
			TechnicalDescription: "The server negotiates TLS 1.0.",
		}, &f.userID)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}

	before, err := f.s.GetFinding(ctx, f.engagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding before: %v", err)
	}

	// Edit the technique after the finding was created: title, objective and a reference all change.
	if _, err := f.s.db.ExecContext(ctx,
		`UPDATE technique SET title = 'Edited after the finding was created' WHERE id = ?`, f.techniqueID,
	); err != nil {
		t.Fatalf("edit technique title: %v", err)
	}
	if _, err := f.s.db.ExecContext(ctx,
		`UPDATE technique_locale SET objective = 'Edited objective' WHERE technique_id = ? AND locale = 'en'`, f.techniqueID,
	); err != nil {
		t.Fatalf("edit technique objective: %v", err)
	}
	if err := f.s.ReplaceTechniqueReferences(ctx, f.techniqueID, []TechniqueReference{
		{Title: "A brand new reference", URL: "https://example.invalid/new"},
	}); err != nil {
		t.Fatalf("edit technique references: %v", err)
	}

	after, err := f.s.GetFinding(ctx, f.engagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding after: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("the finding changed when the technique was edited:\nbefore=%+v\nafter=%+v", before, after)
	}

	links, err := f.s.ListFindingTechniques(ctx, findingID)
	if err != nil {
		t.Fatalf("ListFindingTechniques: %v", err)
	}
	if len(links) != 1 || links[0].TechniqueID != f.techniqueID {
		t.Fatalf("links = %+v, want the same technique still linked", links)
	}
	if links[0].TechniqueTitle != "Edited after the finding was created" {
		t.Errorf("link technique title = %q, want the technique's current title: the link is a live "+
			"reference, not a copy", links[0].TechniqueTitle)
	}
}

// TestCreateFindingFromTechniqueIsAtomic proves the whole write -- finding, mappings, execution
// coverage -- is one transaction: a failure partway through (here, a methodologyStepID that does
// not exist, which fails insertFinding's own origin_step_id foreign key) leaves no finding row and
// no execution_coverage row behind, rather than a finding created with the coverage update never
// reached.
func TestCreateFindingFromTechniqueIsAtomic(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)

	beforeFindings := countRows(t, f.s, `SELECT count(*) FROM finding`)
	beforeCoverage := countRows(t, f.s, `SELECT count(*) FROM execution_coverage`)

	_, err := f.s.CreateFindingFromTechnique(ctx, f.engagementID, f.assetID, "nonexistent-step-id", f.techniqueID,
		FindingInput{Title: "Should not be created", Severity: domain.SeverityLow}, &f.userID)
	if err == nil {
		t.Fatalf("expected an error for a nonexistent methodology step, got nil")
	}

	if got := countRows(t, f.s, `SELECT count(*) FROM finding`); got != beforeFindings {
		t.Errorf("finding count changed despite the failed call: %d -> %d (the transaction did not roll back)", beforeFindings, got)
	}
	if got := countRows(t, f.s, `SELECT count(*) FROM execution_coverage`); got != beforeCoverage {
		t.Errorf("execution_coverage count changed despite the failed call: %d -> %d", beforeCoverage, got)
	}
}

func TestExecutionFindingRollupCountsFindingFromTechnique(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)

	findingID, err := f.s.CreateFindingFromTechnique(ctx, f.engagementID, f.assetID, f.stepID, f.techniqueID,
		FindingInput{Title: "Weak transport security", Severity: domain.SeverityHigh}, &f.userID)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}

	byStep, byTechnique, err := f.s.ExecutionFindingRollup(ctx, f.engagementID, "")
	if err != nil {
		t.Fatalf("ExecutionFindingRollup: %v", err)
	}

	stepRollup, ok := byStep[f.stepID]
	if !ok || stepRollup.Total != 1 || stepRollup.BySeverity[domain.SeverityHigh] != 1 {
		t.Errorf("byStep[%s] = %+v (ok=%v), want total 1, high 1", f.stepID, stepRollup, ok)
	}
	techRollup, ok := byTechnique[f.techniqueID]
	if !ok || techRollup.Total != 1 || techRollup.BySeverity[domain.SeverityHigh] != 1 {
		t.Errorf("byTechnique[%s] = %+v (ok=%v), want total 1, high 1", f.techniqueID, techRollup, ok)
	}
	_ = findingID
}
