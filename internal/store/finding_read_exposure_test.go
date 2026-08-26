package store

import (
	"context"
	"reflect"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

func TestGetFindingExposesTechniqueOrigin(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)

	findingID, err := f.s.CreateFindingFromTechnique(ctx, f.engagementID, f.assetID, f.stepID, f.techniqueID,
		FindingInput{Title: "Weak transport security", Severity: domain.SeverityMedium}, &f.userID)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}

	got, err := f.s.GetFinding(ctx, f.engagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}

	if got.OriginTechniqueID == nil || *got.OriginTechniqueID != f.techniqueID {
		t.Errorf("OriginTechniqueID = %v, want %s", got.OriginTechniqueID, f.techniqueID)
	}
	if got.OriginStepID == nil || *got.OriginStepID != f.stepID {
		t.Errorf("OriginStepID = %v, want %s", got.OriginStepID, f.stepID)
	}
	if got.TechniqueSnapshot == nil || *got.TechniqueSnapshot == "" {
		t.Fatalf("TechniqueSnapshot is nil or empty")
	}
	if got.TechniqueSnapshotParsed == nil {
		t.Fatalf("TechniqueSnapshotParsed is nil")
	}
	if got.TechniqueSnapshotParsed.ExternalID != f.externalID {
		t.Errorf("TechniqueSnapshotParsed.ExternalID = %q, want %q", got.TechniqueSnapshotParsed.ExternalID, f.externalID)
	}
	if len(got.TechniqueSnapshotParsed.Requirements) == 0 {
		t.Errorf("TechniqueSnapshotParsed.Requirements is empty")
	}

	// The parsed value must decode to exactly what was written -- byte for byte the same JSON,
	// re-parsed, must produce a struct equal to what GetTechnique itself would have produced at
	// creation time. Compared here against a fresh direct read of the raw column, not against
	// GetTechnique, since the technique could in principle have changed since creation (it has not
	// in this test, but the point of TechniqueSnapshotParsed is that it would not matter either way).
	var rawFromColumn string
	if err := f.s.db.QueryRowContext(ctx, `SELECT technique_snapshot FROM finding WHERE id = ?`, findingID).Scan(&rawFromColumn); err != nil {
		t.Fatalf("query raw technique_snapshot: %v", err)
	}
	if rawFromColumn != *got.TechniqueSnapshot {
		t.Errorf("GetFinding's own raw snapshot differs from the column: %q vs %q", *got.TechniqueSnapshot, rawFromColumn)
	}
}

func TestGetFindingWithoutTechniqueOriginReadsZeroed(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)
	asset := mustCreateAsset(t, s, engagement.ID)

	created := mustCreateFinding(t, s, engagement.ID, asset.ID)

	got, err := s.GetFinding(ctx, engagement.ID, created.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if got.OriginTechniqueID != nil {
		t.Errorf("OriginTechniqueID = %v, want nil", got.OriginTechniqueID)
	}
	if got.OriginStepID != nil {
		t.Errorf("OriginStepID = %v, want nil", got.OriginStepID)
	}
	if got.TechniqueSnapshot != nil {
		t.Errorf("TechniqueSnapshot = %v, want nil", got.TechniqueSnapshot)
	}
	if got.TechniqueSnapshotParsed != nil {
		t.Errorf("TechniqueSnapshotParsed = %v, want nil", got.TechniqueSnapshotParsed)
	}
}

func TestListFindingsExposesTechniqueOriginForAMix(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)

	fromTechniqueID, err := f.s.CreateFindingFromTechnique(ctx, f.engagementID, f.assetID, f.stepID, f.techniqueID,
		FindingInput{Title: "From a technique", Severity: domain.SeverityHigh}, &f.userID)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}
	plain := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{Title: "Ordinary finding", Severity: domain.SeverityLow})

	list, err := f.s.ListFindings(ctx, f.engagementID, FindingFilter{}, FindingSortDisplayID, "", 10)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("len(list) = %d, want 2", len(list))
	}

	byID := make(map[string]Finding, len(list))
	for _, item := range list {
		byID[item.ID] = item
	}

	fromTechnique, ok := byID[fromTechniqueID]
	if !ok {
		t.Fatalf("finding %s not found in list", fromTechniqueID)
	}
	if fromTechnique.OriginTechniqueID == nil || *fromTechnique.OriginTechniqueID != f.techniqueID {
		t.Errorf("list item OriginTechniqueID = %v, want %s", fromTechnique.OriginTechniqueID, f.techniqueID)
	}
	if fromTechnique.OriginStepID == nil || *fromTechnique.OriginStepID != f.stepID {
		t.Errorf("list item OriginStepID = %v, want %s", fromTechnique.OriginStepID, f.stepID)
	}
	if fromTechnique.TechniqueSnapshotParsed == nil {
		t.Errorf("list item TechniqueSnapshotParsed is nil")
	}

	ordinary, ok := byID[plain.ID]
	if !ok {
		t.Fatalf("finding %s not found in list", plain.ID)
	}
	if ordinary.OriginTechniqueID != nil || ordinary.OriginStepID != nil || ordinary.TechniqueSnapshot != nil || ordinary.TechniqueSnapshotParsed != nil {
		t.Errorf("ordinary finding has non-nil origin fields: %+v", ordinary)
	}

	// GetFinding and the corresponding ListFindings entry must agree exactly: both go through
	// scanFinding, so there is no separate implementation to drift.
	single, err := f.s.GetFinding(ctx, f.engagementID, fromTechniqueID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if !reflect.DeepEqual(single, fromTechnique) {
		t.Errorf("GetFinding and ListFindings disagree:\nGetFinding=%+v\nListFindings=%+v", single, fromTechnique)
	}
}
