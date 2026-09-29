// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// executionFixture is every test below's shared starting point: a real engagement and asset, the
// bundled methodology (peart-web-baseline) imported with its steps and technique links, and a real
// user for updated_by.
type executionFixture struct {
	s            *Store
	engagementID string
	assetID      string
	methodology  MethodologyDetail
	userID       string
}

func setupExecutionFixture(t *testing.T) executionFixture {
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
	return executionFixture{s: s, engagementID: engagement.ID, assetID: asset.ID, methodology: m, userID: userID}
}

// stepByTitle finds the fixture's own methodology step by title, failing the test if it is not
// there -- the seed file's own content (METHODOLOGY-IMPORTER) is what every test below relies on.
func (f executionFixture) stepByTitle(t *testing.T, title string) MethodologyStep {
	t.Helper()
	for _, st := range f.methodology.Steps {
		if st.Title == title {
			return st
		}
	}
	t.Fatalf("step %q not found in methodology", title)
	return MethodologyStep{}
}

func TestSetExecutionCoverageUpsert(t *testing.T) {
	ctx := context.Background()
	f := setupExecutionFixture(t)
	step := f.stepByTitle(t, "Configuration and deployment")
	techniqueID := step.Techniques[0].TechniqueID

	first, err := f.s.SetExecutionCoverage(ctx, f.engagementID, f.assetID, step.ID, techniqueID,
		ExecutionCoverageInput{Status: domain.CoverageTestedNoFinding}, &f.userID)
	if err != nil {
		t.Fatalf("SetExecutionCoverage (create): %v", err)
	}
	if first.ID == "" {
		t.Fatalf("empty id")
	}
	if first.Origin != "manual" {
		t.Errorf("origin = %q, want manual", first.Origin)
	}
	if first.Status != domain.CoverageTestedNoFinding {
		t.Errorf("status = %q, want tested_no_finding", first.Status)
	}
	if first.UpdatedBy == nil || *first.UpdatedBy != f.userID {
		t.Errorf("updated_by = %v, want %s", first.UpdatedBy, f.userID)
	}

	second, err := f.s.SetExecutionCoverage(ctx, f.engagementID, f.assetID, step.ID, techniqueID,
		ExecutionCoverageInput{Status: domain.CoverageTestedWithFinding}, &f.userID)
	if err != nil {
		t.Fatalf("SetExecutionCoverage (update): %v", err)
	}
	if second.ID != first.ID {
		t.Errorf("id changed across upsert: %s -> %s", first.ID, second.ID)
	}
	if second.Status != domain.CoverageTestedWithFinding {
		t.Errorf("status = %q, want tested_with_finding", second.Status)
	}

	rows, err := f.s.GetExecutionCoverage(ctx, f.engagementID, "")
	if err != nil {
		t.Fatalf("GetExecutionCoverage: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("len(rows) = %d, want 1 (upsert must not duplicate the unique row)", len(rows))
	}
	if rows[0].Status != domain.CoverageTestedWithFinding {
		t.Errorf("stored row status = %q, want tested_with_finding", rows[0].Status)
	}
}

func TestSetExecutionCoverageReasonRequired(t *testing.T) {
	ctx := context.Background()
	f := setupExecutionFixture(t)
	step := f.stepByTitle(t, "Configuration and deployment")
	techniqueID := step.Techniques[0].TechniqueID

	if _, err := f.s.SetExecutionCoverage(ctx, f.engagementID, f.assetID, step.ID, techniqueID,
		ExecutionCoverageInput{Status: domain.CoverageNotApplicable}, &f.userID,
	); !errors.Is(err, ErrCoverageReasonRequired) {
		t.Fatalf("err = %v, want ErrCoverageReasonRequired", err)
	}
	if _, err := f.s.SetExecutionCoverage(ctx, f.engagementID, f.assetID, step.ID, techniqueID,
		ExecutionCoverageInput{Status: domain.CoverageNotTested}, &f.userID,
	); !errors.Is(err, ErrCoverageReasonRequired) {
		t.Fatalf("not_tested: err = %v, want ErrCoverageReasonRequired", err)
	}

	if _, err := f.s.SetExecutionCoverage(ctx, f.engagementID, f.assetID, step.ID, techniqueID,
		ExecutionCoverageInput{Status: domain.CoverageNotApplicable, Reason: "Out of scope for this asset"}, &f.userID,
	); err != nil {
		t.Fatalf("SetExecutionCoverage with reason: %v", err)
	}

	if rows, err := f.s.GetExecutionCoverage(ctx, f.engagementID, ""); err != nil {
		t.Fatalf("GetExecutionCoverage: %v", err)
	} else if len(rows) != 1 {
		t.Errorf("len(rows) = %d, want 1: the two refused writes above must not have written anything, only the valid one did", len(rows))
	}
}

func TestGetExecutionCoverage(t *testing.T) {
	ctx := context.Background()
	f := setupExecutionFixture(t)
	asset2 := mustCreateAsset(t, f.s, f.engagementID)

	confStep := f.stepByTitle(t, "Configuration and deployment") // position 2, 2 techniques
	authnStep := f.stepByTitle(t, "Authentication")              // position 4

	set := func(assetID, stepID, techniqueID string, status domain.CoverageStatus) {
		t.Helper()
		if _, err := f.s.SetExecutionCoverage(ctx, f.engagementID, assetID, stepID, techniqueID,
			ExecutionCoverageInput{Status: status}, &f.userID,
		); err != nil {
			t.Fatalf("SetExecutionCoverage: %v", err)
		}
	}
	set(f.assetID, confStep.ID, confStep.Techniques[0].TechniqueID, domain.CoverageTestedNoFinding)
	set(f.assetID, confStep.ID, confStep.Techniques[1].TechniqueID, domain.CoverageTestedNoFinding)
	set(f.assetID, authnStep.ID, authnStep.Techniques[0].TechniqueID, domain.CoverageTestedWithFinding)
	set(asset2.ID, confStep.ID, confStep.Techniques[0].TechniqueID, domain.CoverageTestedNoFinding)

	all, err := f.s.GetExecutionCoverage(ctx, f.engagementID, "")
	if err != nil {
		t.Fatalf("GetExecutionCoverage (no filter): %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("len(all) = %d, want 4", len(all))
	}

	stepPosition := make(map[string]int, len(f.methodology.Steps))
	for _, st := range f.methodology.Steps {
		stepPosition[st.ID] = st.Position
	}
	lastPos := -1 << 31
	for _, r := range all {
		p := stepPosition[r.MethodologyStepID]
		if p < lastPos {
			t.Errorf("rows not ordered by step position: %+v", all)
		}
		lastPos = p
	}

	filtered, err := f.s.GetExecutionCoverage(ctx, f.engagementID, f.assetID)
	if err != nil {
		t.Fatalf("GetExecutionCoverage (asset filter): %v", err)
	}
	if len(filtered) != 3 {
		t.Fatalf("len(filtered) = %d, want 3", len(filtered))
	}
	for _, r := range filtered {
		if r.AssetID != f.assetID {
			t.Errorf("row for asset %s returned under filter for asset %s", r.AssetID, f.assetID)
		}
	}
}

func TestExecutionFindingRollup(t *testing.T) {
	ctx := context.Background()
	f := setupExecutionFixture(t)

	confStep := f.stepByTitle(t, "Configuration and deployment")
	confTechnique := confStep.Techniques[0].TechniqueID
	authnStep := f.stepByTitle(t, "Authentication")
	authnTechnique := authnStep.Techniques[0].TechniqueID

	f1 := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{Title: "F1", Severity: domain.SeverityHigh})
	f2 := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{Title: "F2", Severity: domain.SeverityCritical})
	f3 := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{Title: "F3 no origin", Severity: domain.SeverityLow})
	f4 := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{Title: "F4 adjusted", Severity: domain.SeverityMedium})

	// Links, not origins: task FINAL-1 made the rollup count what a finding covers rather than where
	// it was born, because a finding now covers as many techniques as the pentester links it to and
	// counting the birth column would leave every technique after the first reading zero.
	link := func(findingID, techniqueID, stepID string) {
		t.Helper()
		if _, err := f.s.LinkTechnique(ctx, findingID, techniqueID, stepID); err != nil {
			t.Fatalf("LinkTechnique(%s): %v", findingID, err)
		}
	}
	link(f1.ID, confTechnique, confStep.ID)
	link(f2.ID, confTechnique, confStep.ID)
	link(f4.ID, authnTechnique, authnStep.ID)
	// f3 is linked to nothing, deliberately.

	// f4's effective severity is its adjustment (critical), not its base one (medium).
	if _, err := f.s.db.ExecContext(ctx,
		`UPDATE finding SET severity_adjusted = 'critical', severity_adjust_reason = 'test adjustment' WHERE id = ?`, f4.ID,
	); err != nil {
		t.Fatalf("adjust severity of f4: %v", err)
	}

	byStep, byTechnique, err := f.s.ExecutionFindingRollup(ctx, f.engagementID, "")
	if err != nil {
		t.Fatalf("ExecutionFindingRollup: %v", err)
	}

	confRollup, ok := byStep[confStep.ID]
	if !ok {
		t.Fatalf("no rollup for step %s", confStep.ID)
	}
	if confRollup.Total != 2 {
		t.Errorf("conf step total = %d, want 2", confRollup.Total)
	}
	wantConfBySev := map[domain.Severity]int{domain.SeverityHigh: 1, domain.SeverityCritical: 1}
	if !reflect.DeepEqual(confRollup.BySeverity, wantConfBySev) {
		t.Errorf("conf step by severity = %v, want %v", confRollup.BySeverity, wantConfBySev)
	}

	authnRollup, ok := byStep[authnStep.ID]
	if !ok {
		t.Fatalf("no rollup for step %s", authnStep.ID)
	}
	if authnRollup.Total != 1 {
		t.Errorf("authn step total = %d, want 1", authnRollup.Total)
	}
	if authnRollup.BySeverity[domain.SeverityCritical] != 1 {
		t.Errorf("authn step by severity = %v, want the adjusted severity (critical), not the base one (medium)", authnRollup.BySeverity)
	}

	totalByStep := 0
	for _, r := range byStep {
		totalByStep += r.Total
	}
	if totalByStep != 3 {
		t.Errorf("total findings rolled up by step = %d, want 3 (f3 has no origin and must be excluded)", totalByStep)
	}
	_ = f3 // referenced only to document it is deliberately excluded, not forgotten

	techRollup, ok := byTechnique[confTechnique]
	if !ok {
		t.Fatalf("no rollup for technique %s", confTechnique)
	}
	if techRollup.Total != 2 || !reflect.DeepEqual(techRollup.BySeverity, wantConfBySev) {
		t.Errorf("technique rollup = %+v, want total 2 and %v", techRollup, wantConfBySev)
	}

	filteredByStep, _, err := f.s.ExecutionFindingRollup(ctx, f.engagementID, f.assetID)
	if err != nil {
		t.Fatalf("ExecutionFindingRollup (asset filter): %v", err)
	}
	if !reflect.DeepEqual(filteredByStep, byStep) {
		t.Errorf("asset filter changed the result even though every finding is on the same asset: %+v vs %+v", filteredByStep, byStep)
	}

	otherAsset := mustCreateAsset(t, f.s, f.engagementID)
	byStepOtherAsset, byTechniqueOtherAsset, err := f.s.ExecutionFindingRollup(ctx, f.engagementID, otherAsset.ID)
	if err != nil {
		t.Fatalf("ExecutionFindingRollup (other asset): %v", err)
	}
	if len(byStepOtherAsset) != 0 || len(byTechniqueOtherAsset) != 0 {
		t.Errorf("rollup for an unrelated asset is not empty: byStep=%v byTechnique=%v", byStepOtherAsset, byTechniqueOtherAsset)
	}
}
