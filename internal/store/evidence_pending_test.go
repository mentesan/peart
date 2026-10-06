// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
)

// evidencePendingScene is one engagement with two published-capable findings and one image evidence
// on the first. The second finding exists to catch the opposite defect: "the target is marked" also
// holds for a write that marks every finding it can reach.
type evidencePendingScene struct {
	s            *Store
	engagementID string
	assetID      string
	findingID    string
	otherID      string
	evidenceID   string
	master       *crypto.MasterIdentity
	root         string
}

func newEvidencePendingScene(t *testing.T) evidencePendingScene {
	t.Helper()
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	e, err := s.CreateEngagement(ctx, EngagementInput{ClientID: client.ID, Title: "Pending by evidence"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := s.CreateAsset(ctx, e.ID, AssetInput{Name: "app.example.com", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	other := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	master := mustGenerateMaster(t)
	root := t.TempDir()
	item, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 16, 12), "shot.png", "a caption", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	return evidencePendingScene{
		s: s, engagementID: e.ID, assetID: a.ID, findingID: f.ID, otherID: other.ID,
		evidenceID: item.ID, master: master, root: root,
	}
}

// publicationStateOf reads the state the API derives, not the column, because the column alone
// cannot tell a draft from a published finding with nothing pending.
func publicationStateOf(t *testing.T, s *Store, engagementID, findingID string) domain.PublicationState {
	t.Helper()
	f, err := s.GetFinding(context.Background(), engagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	return domain.DerivePublicationState(f.PublishedRevisionID, f.HasPendingChanges)
}

func mustPublishForPending(t *testing.T, s *Store, engagementID, findingID string) {
	t.Helper()
	if _, err := s.Publish(context.Background(), engagementID, findingID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}
}

// evidenceWrites are the four writes task THE-EVIDENCE-COUNTS-AS-A-CHANGE is about, each one a
// change to what the client receives: renditions are regenerated on every successful publish, so a
// published finding whose evidence moved has a deliverable that diverged from the client's copy.
var evidenceWrites = []struct {
	name  string
	write func(t *testing.T, sc evidencePendingScene)
}{
	{
		name: "CreateEvidence",
		write: func(t *testing.T, sc evidencePendingScene) {
			if _, err := sc.s.CreateEvidence(context.Background(), sc.engagementID, sc.findingID,
				mustIngestPNG(t, 8, 8), "second.png", "", nil, sc.master, sc.root); err != nil {
				t.Fatalf("CreateEvidence: %v", err)
			}
		},
	},
	{
		name: "UpdateEvidence",
		write: func(t *testing.T, sc evidencePendingScene) {
			if _, err := sc.s.UpdateEvidence(context.Background(), sc.engagementID, sc.evidenceID,
				"a different caption", 1); err != nil {
				t.Fatalf("UpdateEvidence: %v", err)
			}
		},
	},
	{
		name: "SetEvidenceAnnotation",
		write: func(t *testing.T, sc evidencePendingScene) {
			shapes := evidence.Shapes{{Type: "rect", X: 1, Y: 1, Width: 4, Height: 4, Color: "#ff0000"}}
			if _, err := sc.s.SetEvidenceAnnotation(context.Background(), sc.engagementID, sc.evidenceID,
				shapes, nil, sc.master, sc.root); err != nil {
				t.Fatalf("SetEvidenceAnnotation: %v", err)
			}
		},
	},
	{
		name: "DeleteEvidence",
		write: func(t *testing.T, sc evidencePendingScene) {
			if err := sc.s.DeleteEvidence(context.Background(), sc.engagementID, sc.evidenceID, sc.root); err != nil {
				t.Fatalf("DeleteEvidence: %v", err)
			}
		},
	},
}

// TestEvidenceWritesMarkAPublishedFindingAsChanged is the first half of the pair: each of the four
// writes leaves a published finding saying so. Against the code before this task all four left it
// reading "published", with the client still holding the old image and nothing on screen saying it.
func TestEvidenceWritesMarkAPublishedFindingAsChanged(t *testing.T) {
	for _, tt := range evidenceWrites {
		t.Run(tt.name, func(t *testing.T) {
			sc := newEvidencePendingScene(t)
			mustPublishForPending(t, sc.s, sc.engagementID, sc.findingID)
			mustPublishForPending(t, sc.s, sc.engagementID, sc.otherID)

			tt.write(t, sc)

			want := domain.PublicationPublishedWithPendingChanges
			if got := publicationStateOf(t, sc.s, sc.engagementID, sc.findingID); got != want {
				t.Errorf("after %s the finding is %q, want %q", tt.name, got, want)
			}
			if got := publicationStateOf(t, sc.s, sc.engagementID, sc.otherID); got != domain.PublicationPublished {
				t.Errorf("%s marked a finding it never touched (%q): marking everything reachable is"+
					" worse than marking nothing", tt.name, got)
			}

			// The flag is only worth anything if publishing still clears it, including on the
			// republish that creates no new revision because nothing in the snapshot moved.
			mustPublishForPending(t, sc.s, sc.engagementID, sc.findingID)
			if got := publicationStateOf(t, sc.s, sc.engagementID, sc.findingID); got != domain.PublicationPublished {
				t.Errorf("after republishing, the finding is %q, want %q", got, domain.PublicationPublished)
			}
		})
	}
}

// TestEvidenceWritesLeaveADraftAlone is the other half, and the one that keeps the fix from
// degenerating into marking everything: a finding never published has nothing a client could be
// holding, and markPendingChanges' own condition on published_revision_id is what guarantees it.
func TestEvidenceWritesLeaveADraftAlone(t *testing.T) {
	for _, tt := range evidenceWrites {
		t.Run(tt.name, func(t *testing.T) {
			sc := newEvidencePendingScene(t)

			tt.write(t, sc)

			if got := publicationStateOf(t, sc.s, sc.engagementID, sc.findingID); got != domain.PublicationDraft {
				t.Errorf("after %s on a never-published finding the state is %q, want %q",
					tt.name, got, domain.PublicationDraft)
			}
		})
	}
}

// TestTheListFilterFollowsAnEvidenceWrite is the state seen the way the pentester sees it: the
// finding leaves the published filter and appears in the pending one, which is what makes the
// column worth setting at all.
func TestTheListFilterFollowsAnEvidenceWrite(t *testing.T) {
	ctx := context.Background()
	sc := newEvidencePendingScene(t)
	mustPublishForPending(t, sc.s, sc.engagementID, sc.findingID)

	inFilter := func(state domain.PublicationState) bool {
		t.Helper()
		page, err := sc.s.ListFindings(ctx, sc.engagementID, FindingFilter{PublicationState: state}, "", "", 50)
		if err != nil {
			t.Fatalf("ListFindings(%s): %v", state, err)
		}
		for _, f := range page {
			if f.ID == sc.findingID {
				return true
			}
		}
		return false
	}

	if !inFilter(domain.PublicationPublished) {
		t.Fatal("the finding is not in the published filter before the evidence write")
	}

	if _, err := sc.s.UpdateEvidence(ctx, sc.engagementID, sc.evidenceID, "recaptioned", 0); err != nil {
		t.Fatalf("UpdateEvidence: %v", err)
	}

	if inFilter(domain.PublicationPublished) {
		t.Error("the finding is still in the published filter after its evidence changed")
	}
	if !inFilter(domain.PublicationPublishedWithPendingChanges) {
		t.Error("the finding did not appear in the pending filter after its evidence changed")
	}
}
