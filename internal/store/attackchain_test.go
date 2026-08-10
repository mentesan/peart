package store

import (
	"context"
	"errors"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

func TestCreateAttackChain(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	tests := []struct {
		name         string
		engagementID string
		in           AttackChainInput
		wantErr      error
	}{
		{
			name:         "valid chain",
			engagementID: e.ID,
			in: AttackChainInput{
				Title: "SSRF to full compromise", Summary: "Chained SSRF with an internal API to reach admin.",
				Narrative: "Step one... step two...", ResultingSeverity: domain.SeverityCritical,
			},
		},
		{
			name:         "unknown engagement",
			engagementID: "does-not-exist",
			in: AttackChainInput{
				Title: "X", ResultingSeverity: domain.SeverityHigh,
			},
			wantErr: ErrNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.CreateAttackChain(ctx, tt.engagementID, tt.in, nil)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("CreateAttackChain: err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("CreateAttackChain: %v", err)
			}
			if got.ID == "" {
				t.Error("ID is empty")
			}
			if got.EngagementID != tt.engagementID {
				t.Errorf("EngagementID = %q, want %q", got.EngagementID, tt.engagementID)
			}
			if got.Title != tt.in.Title {
				t.Errorf("Title = %q, want %q", got.Title, tt.in.Title)
			}
			if got.ResultingSeverity != tt.in.ResultingSeverity {
				t.Errorf("ResultingSeverity = %q, want %q", got.ResultingSeverity, tt.in.ResultingSeverity)
			}
		})
	}
}

func TestAddAttackChainStep(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f1 := mustCreateFinding(t, s, e.ID, a.ID)
	f2 := mustCreateFinding(t, s, e.ID, a.ID)
	chain, err := s.CreateAttackChain(ctx, e.ID, AttackChainInput{Title: "Chain", ResultingSeverity: domain.SeverityHigh}, nil)
	if err != nil {
		t.Fatalf("CreateAttackChain: %v", err)
	}

	otherEngagement := mustCreateEngagement(t, s, c.ID)
	otherAsset := mustCreateAsset(t, s, otherEngagement.ID)
	foreignFinding := mustCreateFinding(t, s, otherEngagement.ID, otherAsset.ID)

	tests := []struct {
		name         string
		engagementID string
		chainID      string
		in           AttackChainStepInput
		wantErr      error
	}{
		{
			name: "first step", engagementID: e.ID, chainID: chain.ID,
			in: AttackChainStepInput{FindingID: f1.ID, Position: 0, Note: "Initial foothold."},
		},
		{
			name: "second step", engagementID: e.ID, chainID: chain.ID,
			in: AttackChainStepInput{FindingID: f2.ID, Position: 1, Note: "Privilege escalation."},
		},
		{
			name: "unknown chain", engagementID: e.ID, chainID: "does-not-exist",
			in: AttackChainStepInput{FindingID: f1.ID, Position: 0}, wantErr: ErrNotFound,
		},
		{
			name: "finding from a different engagement", engagementID: e.ID, chainID: chain.ID,
			in: AttackChainStepInput{FindingID: foreignFinding.ID, Position: 2}, wantErr: ErrNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.AddAttackChainStep(ctx, tt.engagementID, tt.chainID, tt.in)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("AddAttackChainStep: err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("AddAttackChainStep: %v", err)
			}
			if got.FindingID != tt.in.FindingID || got.Position != tt.in.Position || got.Note != tt.in.Note {
				t.Errorf("step = %+v, want %+v", got, tt.in)
			}
		})
	}

	steps, err := s.ListAttackChainSteps(ctx, e.ID, chain.ID)
	if err != nil {
		t.Fatalf("ListAttackChainSteps: %v", err)
	}
	if len(steps) != 2 {
		t.Fatalf("len(steps) = %d, want 2", len(steps))
	}
	if steps[0].FindingID != f1.ID || steps[1].FindingID != f2.ID {
		t.Errorf("steps not in position order: %+v", steps)
	}
}

// TestAddAttackChainStepRefusesDuplicatePosition covers attack_chain_step's own UNIQUE (chain_id,
// position): two steps cannot share one slot in the narrative.
func TestAddAttackChainStepRefusesDuplicatePosition(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f1 := mustCreateFinding(t, s, e.ID, a.ID)
	f2 := mustCreateFinding(t, s, e.ID, a.ID)
	chain, err := s.CreateAttackChain(ctx, e.ID, AttackChainInput{Title: "Chain", ResultingSeverity: domain.SeverityHigh}, nil)
	if err != nil {
		t.Fatalf("CreateAttackChain: %v", err)
	}

	if _, err := s.AddAttackChainStep(ctx, e.ID, chain.ID, AttackChainStepInput{FindingID: f1.ID, Position: 0}); err != nil {
		t.Fatalf("AddAttackChainStep(f1): %v", err)
	}
	if _, err := s.AddAttackChainStep(ctx, e.ID, chain.ID, AttackChainStepInput{FindingID: f2.ID, Position: 0}); err == nil {
		t.Fatal("AddAttackChainStep: want an error for a duplicate position, got nil")
	}
}

func TestListAttackChains(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	empty, err := s.ListAttackChains(ctx, e.ID)
	if err != nil {
		t.Fatalf("ListAttackChains (empty): %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("len(empty) = %d, want 0", len(empty))
	}

	first, err := s.CreateAttackChain(ctx, e.ID, AttackChainInput{Title: "First", ResultingSeverity: domain.SeverityLow}, nil)
	if err != nil {
		t.Fatalf("CreateAttackChain(First): %v", err)
	}
	second, err := s.CreateAttackChain(ctx, e.ID, AttackChainInput{Title: "Second", ResultingSeverity: domain.SeverityMedium}, nil)
	if err != nil {
		t.Fatalf("CreateAttackChain(Second): %v", err)
	}

	otherEngagement := mustCreateEngagement(t, s, c.ID)
	if _, err := s.CreateAttackChain(ctx, otherEngagement.ID, AttackChainInput{Title: "Other", ResultingSeverity: domain.SeverityInfo}, nil); err != nil {
		t.Fatalf("CreateAttackChain(Other): %v", err)
	}

	got, err := s.ListAttackChains(ctx, e.ID)
	if err != nil {
		t.Fatalf("ListAttackChains: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2 (own engagement only)", len(got))
	}
	if got[0].ID != first.ID || got[1].ID != second.ID {
		t.Errorf("chains not in creation order: %+v", got)
	}
}
