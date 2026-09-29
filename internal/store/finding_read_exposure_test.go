// SPDX-License-Identifier: AGPL-3.0-only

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
	// What the frozen technique_snapshot used to assert here is now a live link, which is task
	// FINAL-1's whole point: the finding records which technique it answers to, and the technique's
	// own text is read where it is shown rather than copied into the finding on the day.
	links, err := f.s.ListFindingTechniques(ctx, findingID)
	if err != nil {
		t.Fatalf("ListFindingTechniques: %v", err)
	}
	if len(links) != 1 {
		t.Fatalf("links = %d, want the one this finding was created from", len(links))
	}
	if links[0].TechniqueID != f.techniqueID || links[0].MethodologyStepID != f.stepID {
		t.Errorf("primary link = (%s, %s), want (%s, %s)",
			links[0].TechniqueID, links[0].MethodologyStepID, f.techniqueID, f.stepID)
	}
	if links[0].Position != 0 {
		t.Errorf("primary link position = %d, want 0", links[0].Position)
	}
	if links[0].TechniqueExternalID != f.externalID {
		t.Errorf("link technique external id = %q, want %q", links[0].TechniqueExternalID, f.externalID)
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
	links, err := s.ListFindingTechniques(ctx, created.ID)
	if err != nil {
		t.Fatalf("ListFindingTechniques: %v", err)
	}
	if len(links) != 0 {
		t.Errorf("links = %d, want none for a finding raised outside the execution plane", len(links))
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

	ordinary, ok := byID[plain.ID]
	if !ok {
		t.Fatalf("finding %s not found in list", plain.ID)
	}
	if ordinary.OriginTechniqueID != nil || ordinary.OriginStepID != nil {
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
