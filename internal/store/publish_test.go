// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// completeFindingInput is a FindingInput with every field docs/prd.md section 4.2 marks
// Obrigatório and Validate checks actually filled in, the shape a draft needs before Publish will
// accept it.
func completeFindingInput(assetID string) FindingInput {
	return FindingInput{
		AssetID:              assetID,
		Title:                "SQL injection in login",
		Severity:             domain.SeverityCritical,
		ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
		TechnicalDescription: "The password parameter is concatenated directly into the query.",
		Recommendation:       "Use parameterized queries throughout.",
	}
}

func mustCreateCompleteFinding(t *testing.T, s *Store, engagementID, assetID string) Finding {
	t.Helper()
	f, err := s.CreateFinding(context.Background(), engagementID, completeFindingInput(assetID), nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	return f
}

func TestPublishCreatesFirstRevision(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	result, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if !result.Created {
		t.Fatal("Created = false, want true for a first publish")
	}
	if result.Revision.Number != 1 {
		t.Errorf("Revision.Number = %d, want 1", result.Revision.Number)
	}
	if result.ChangedFields != nil {
		t.Errorf("ChangedFields = %v, want nil: a first publish has nothing to diff against", result.ChangedFields)
	}
	if result.Finding.PublishedRevisionID == nil || *result.Finding.PublishedRevisionID != result.Revision.ID {
		t.Errorf("Finding.PublishedRevisionID = %v, want %q", result.Finding.PublishedRevisionID, result.Revision.ID)
	}
	if result.Finding.HasPendingChanges {
		t.Error("HasPendingChanges = true after a successful publish, want false")
	}
}

// TestPublishSnapshotIncludesRisk is task FIELD-RISK's own required proof: risk is optional and
// never checked by Validate, but once set it must still freeze into the published snapshot exactly
// like the three required content fields do.
func TestPublishSnapshotIncludesRisk(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	in := completeFindingInput(a.ID)
	in.Risk = "Client data exposure and reputational damage if exploited."
	f, err := s.CreateFinding(ctx, e.ID, in, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	result, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if result.Revision.Snapshot.Risk != in.Risk {
		t.Errorf("Revision.Snapshot.Risk = %q, want %q", result.Revision.Snapshot.Risk, in.Risk)
	}
}

// TestPublishRefusedWithEmptyRequiredFieldNeverCreatesARevision is the first half of the task's
// first named test: a finding that has never been published, with a required field left empty,
// must be refused, and no finding_revision row created at all.
func TestPublishRefusedWithEmptyRequiredFieldNeverCreatesARevision(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	in := completeFindingInput(a.ID)
	in.ExecutiveSummary = ""
	f, err := s.CreateFinding(ctx, e.ID, in, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	_, err = s.Publish(ctx, e.ID, f.ID, "", nil)
	if !errors.Is(err, domain.ErrIncompleteSnapshot) {
		t.Fatalf("Publish error = %v, want it to wrap domain.ErrIncompleteSnapshot", err)
	}
	if !strings.Contains(err.Error(), "executive_summary") {
		t.Errorf("Publish error %q does not name the missing field", err)
	}

	if n := countRows(t, s, `SELECT count(*) FROM finding_revision WHERE finding_id = ?`, f.ID); n != 0 {
		t.Errorf("finding_revision rows = %d, want 0: the refused publish must not create one", n)
	}
	reloaded, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.PublishedRevisionID != nil {
		t.Errorf("PublishedRevisionID = %v, want nil", reloaded.PublishedRevisionID)
	}
}

// TestPublishRefusedWithEmptyRequiredFieldLeavesPreviousRevisionIntact is the second half: once a
// finding has a published revision, a later publish attempt with an emptied required field must be
// refused without disturbing that existing revision or the pointer to it.
func TestPublishRefusedWithEmptyRequiredFieldLeavesPreviousRevisionIntact(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	first, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("first Publish: %v", err)
	}

	broken := completeFindingInput(a.ID)
	broken.Title = "Edited title"
	broken.Recommendation = ""
	if _, err := s.UpdateFinding(ctx, e.ID, f.ID, broken); err != nil {
		t.Fatalf("UpdateFinding: %v", err)
	}

	_, err = s.Publish(ctx, e.ID, f.ID, "", nil)
	if !errors.Is(err, domain.ErrIncompleteSnapshot) {
		t.Fatalf("second Publish error = %v, want it to wrap domain.ErrIncompleteSnapshot", err)
	}

	if n := countRows(t, s, `SELECT count(*) FROM finding_revision WHERE finding_id = ?`, f.ID); n != 1 {
		t.Errorf("finding_revision rows = %d, want 1: still just the first, successful publish", n)
	}
	reloaded, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.PublishedRevisionID == nil || *reloaded.PublishedRevisionID != first.Revision.ID {
		t.Errorf("PublishedRevisionID = %v, want it still pointing at the first revision %q",
			reloaded.PublishedRevisionID, first.Revision.ID)
	}

	stillFirst, err := scanFindingRevisionByID(ctx, s.db, first.Revision.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stillFirst.ContentHash != first.Revision.ContentHash {
		t.Error("the first revision's content_hash changed after the refused second publish")
	}
}

// TestPublishTwiceWithoutChangeCreatesOnlyOneRevision is the task's second named test: publishing
// again with a canonical hash identical to the currently published revision must not create a
// second revision, and docs/ux-flows.md section 5 asks for the caller to be told that, which is
// PublishResult.Created.
func TestPublishTwiceWithoutChangeCreatesOnlyOneRevision(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	first, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("first Publish: %v", err)
	}
	if !first.Created {
		t.Fatal("first Publish did not create a revision")
	}

	second, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("second Publish: %v", err)
	}
	if second.Created {
		t.Error("second Publish reported Created = true, want false: nothing changed")
	}
	if second.Revision.ID != first.Revision.ID || second.Revision.Number != first.Revision.Number {
		t.Errorf("second Publish returned a different revision (%+v) than the first (%+v)",
			second.Revision, first.Revision)
	}

	if n := countRows(t, s, `SELECT count(*) FROM finding_revision WHERE finding_id = ?`, f.ID); n != 1 {
		t.Errorf("finding_revision rows = %d, want 1", n)
	}
}

// TestPublishNoOpStillClearsPendingChanges covers the edge the task's second named test does not
// spell out but ux-flows.md's state table implies: editing the working copy back to match what is
// already published leaves no content difference to publish, but the working copy did change and
// change back, so the pending indicator still needs to come down.
func TestPublishNoOpStillClearsPendingChanges(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if _, err := s.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("first Publish: %v", err)
	}

	// Edit away from the published content and back to it, so has_pending_changes is set, then
	// republish with the original content restored.
	edited := completeFindingInput(a.ID)
	edited.Title = "Temporarily different title"
	if _, err := s.UpdateFinding(ctx, e.ID, f.ID, edited); err != nil {
		t.Fatal(err)
	}
	restored, err := s.UpdateFinding(ctx, e.ID, f.ID, completeFindingInput(a.ID))
	if err != nil {
		t.Fatal(err)
	}
	if !restored.HasPendingChanges {
		t.Fatal("test setup broken: HasPendingChanges should be true after editing a published finding")
	}

	result, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if result.Created {
		t.Error("Created = true, want false: the content matches the already published revision")
	}
	if result.Finding.HasPendingChanges {
		t.Error("HasPendingChanges = true after a no-op publish, want false")
	}
}

// TestPublishRevisionNumbersAreSequentialWithoutGaps is the task's third named criterion.
func TestPublishRevisionNumbersAreSequentialWithoutGaps(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	var numbers []int
	for i := 0; i < 3; i++ {
		in := completeFindingInput(a.ID)
		in.Title = completeFindingInput(a.ID).Title + " revision " + string(rune('A'+i))
		if _, err := s.UpdateFinding(ctx, e.ID, f.ID, in); err != nil {
			t.Fatalf("UpdateFinding %d: %v", i, err)
		}
		result, err := s.Publish(ctx, e.ID, f.ID, "", nil)
		if err != nil {
			t.Fatalf("Publish %d: %v", i, err)
		}
		if !result.Created {
			t.Fatalf("Publish %d: Created = false, want true", i)
		}
		numbers = append(numbers, result.Revision.Number)
	}

	want := []int{1, 2, 3}
	for i, n := range numbers {
		if n != want[i] {
			t.Errorf("revision numbers = %v, want %v", numbers, want)
			break
		}
	}
}

// TestPublishNeverMutatesAnExistingRevision is the task's fourth named criterion, checked two ways:
// mechanically, that no source file in this package issues UPDATE or DELETE against
// finding_revision at all, and behaviourally, that a revision's content survives a later publish
// byte for byte.
func TestPublishNeverMutatesAnExistingRevision(t *testing.T) {
	t.Run("no source file writes UPDATE or DELETE against finding_revision", func(t *testing.T) {
		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			raw, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			lower := strings.ToLower(string(raw))
			if strings.Contains(lower, "update finding_revision") {
				t.Errorf("%s contains an UPDATE against finding_revision", name)
			}
			if strings.Contains(lower, "delete from finding_revision") {
				t.Errorf("%s contains a DELETE against finding_revision", name)
			}
		}
	})

	t.Run("an earlier revision's content survives a later publish", func(t *testing.T) {
		ctx := context.Background()
		s := newTestStoreWithSchema(t)
		c := mustCreateClient(t, s)
		e := mustCreateEngagement(t, s, c.ID)
		a := mustCreateAsset(t, s, e.ID)
		f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

		first, err := s.Publish(ctx, e.ID, f.ID, "first revision note", nil)
		if err != nil {
			t.Fatalf("first Publish: %v", err)
		}

		edited := completeFindingInput(a.ID)
		edited.Title = "A materially different title"
		if _, err := s.UpdateFinding(ctx, e.ID, f.ID, edited); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Publish(ctx, e.ID, f.ID, "second revision note", nil); err != nil {
			t.Fatalf("second Publish: %v", err)
		}

		reread, err := scanFindingRevisionByID(ctx, s.db, first.Revision.ID)
		if err != nil {
			t.Fatalf("re-reading the first revision: %v", err)
		}
		// Compares every field at once -- Note and the audit columns included, not just the
		// snapshot -- so a mutation of any single column of finding_revision, not only the
		// content-bearing ones, fails this test.
		if !reflect.DeepEqual(reread, first.Revision) {
			t.Errorf("first revision changed after a later publish:\nbefore: %+v\nafter:  %+v", first.Revision, reread)
		}
	})
}

// TestGetPublishedSnapshotReturnsPreviousContentWhilePending is the product guarantee the task
// singles out by name: while an edit is pending, unpublished, a read through the published
// revision must return the previous content, byte for byte, not a mix of old and new fields.
func TestGetPublishedSnapshotReturnsPreviousContentWhilePending(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	published, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	publishedCanonical, err := published.Revision.Snapshot.Canonical()
	if err != nil {
		t.Fatal(err)
	}

	edited := completeFindingInput(a.ID)
	edited.Title = "A title nobody has published yet"
	edited.TechnicalDescription = "A technical description nobody has published yet"
	updated, err := s.UpdateFinding(ctx, e.ID, f.ID, edited)
	if err != nil {
		t.Fatalf("UpdateFinding: %v", err)
	}
	if !updated.HasPendingChanges {
		t.Fatal("test setup broken: HasPendingChanges should be true after editing a published finding")
	}
	if updated.Title != edited.Title {
		t.Fatalf("test setup broken: working copy title = %q, want %q", updated.Title, edited.Title)
	}

	snapshot, err := s.GetPublishedSnapshot(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetPublishedSnapshot: %v", err)
	}
	snapshotCanonical, err := snapshot.Canonical()
	if err != nil {
		t.Fatal(err)
	}

	if string(snapshotCanonical) != string(publishedCanonical) {
		t.Errorf("GetPublishedSnapshot returned different bytes while an edit is pending:\ngot:  %s\nwant: %s",
			snapshotCanonical, publishedCanonical)
	}
	if snapshot.Title == edited.Title {
		t.Error("GetPublishedSnapshot returned the pending, unpublished title")
	}
	if snapshot.Title != completeFindingInput(a.ID).Title {
		t.Errorf("GetPublishedSnapshot title = %q, want the originally published %q",
			snapshot.Title, completeFindingInput(a.ID).Title)
	}
}

func TestGetPublishedSnapshotNotFoundWhenNeverPublished(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	_, err := s.GetPublishedSnapshot(ctx, e.ID, f.ID)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("GetPublishedSnapshot on a never-published finding = %v, want ErrNotFound", err)
	}
}

func TestUpdateFindingPendingChangesFollowsPublicationState(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if f.HasPendingChanges {
		t.Fatal("a freshly created finding has HasPendingChanges = true, want false")
	}

	stillDraft, err := s.UpdateFinding(ctx, e.ID, f.ID, completeFindingInput(a.ID))
	if err != nil {
		t.Fatal(err)
	}
	if stillDraft.HasPendingChanges {
		t.Error("editing a never-published finding set HasPendingChanges = true, want false: it is a draft, not \"pending\"")
	}

	if _, err := s.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	editedAfterPublish, err := s.UpdateFinding(ctx, e.ID, f.ID, completeFindingInput(a.ID))
	if err != nil {
		t.Fatal(err)
	}
	if !editedAfterPublish.HasPendingChanges {
		t.Error("editing a published finding did not set HasPendingChanges = true")
	}
}

func TestListFindingRevisionsNewestFirst(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if _, err := s.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("first Publish: %v", err)
	}
	edited := completeFindingInput(a.ID)
	edited.Title = "Second title"
	if _, err := s.UpdateFinding(ctx, e.ID, f.ID, edited); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("second Publish: %v", err)
	}

	revs, err := s.ListFindingRevisions(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("ListFindingRevisions: %v", err)
	}
	if len(revs) != 2 || revs[0].Number != 2 || revs[1].Number != 1 {
		numbers := make([]int, len(revs))
		for i, r := range revs {
			numbers[i] = r.Number
		}
		t.Fatalf("revision numbers = %v, want [2, 1] (newest first)", numbers)
	}
}

func TestListFindingRevisionsWrongEngagementScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateCompleteFinding(t, s, e1.ID, a.ID)
	if _, err := s.Publish(ctx, e1.ID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	_, err := s.ListFindingRevisions(ctx, e2.ID, f.ID)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("ListFindingRevisions with the wrong engagement scope = %v, want ErrNotFound", err)
	}
}

func TestGetFindingRevisionByNumber(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	first, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}

	got, err := s.GetFindingRevisionByNumber(ctx, e.ID, f.ID, 1)
	if err != nil {
		t.Fatalf("GetFindingRevisionByNumber: %v", err)
	}
	if got.ID != first.Revision.ID {
		t.Errorf("GetFindingRevisionByNumber(1) = %+v, want %+v", got, first.Revision)
	}

	if _, err := s.GetFindingRevisionByNumber(ctx, e.ID, f.ID, 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetFindingRevisionByNumber(2) on a finding with only one revision = %v, want ErrNotFound", err)
	}
}

func TestGetFindingRevisionByID(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	published, err := s.Publish(ctx, e.ID, f.ID, "a note", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}

	got, err := s.GetFindingRevisionByID(ctx, published.Revision.ID)
	if err != nil {
		t.Fatalf("GetFindingRevisionByID: %v", err)
	}
	if got.Note != "a note" || got.Number != 1 {
		t.Errorf("GetFindingRevisionByID = %+v, want Note=%q Number=1", got, "a note")
	}

	if _, err := s.GetFindingRevisionByID(ctx, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetFindingRevisionByID(bogus) = %v, want ErrNotFound", err)
	}
}

// TestEveryWriteToASnapshotEntryMarksPendingChanges is task PENDING-CHANGES-COVERS-CLASSIFICATION: each
// write that changes what Publish would freeze leaves a published finding marked as changed, and a
// draft unmarked, through markPendingChanges. Mappings is the union of curation, exclusions and the
// linked techniques, so all four of those writes are here beside the field edit and the adjusted
// severity, which also lives in the snapshot and did not mark either.
//
// Every case keeps a second published finding in the same engagement untouched, and asserts it still
// clean at the end: "the target is marked" would also hold for a write that marked every finding it
// could reach. And every case publishes again at the end, since the flag is only useful if Publish
// still clears it.
func TestEveryWriteToASnapshotEntryMarksPendingChanges(t *testing.T) {
	type write func(t *testing.T, fx findingFromTechniqueFixture, findingID string)
	link := func(t *testing.T, fx findingFromTechniqueFixture, findingID string) {
		t.Helper()
		if _, err := fx.s.LinkTechnique(context.Background(), findingID, fx.techniqueID, fx.stepID); err != nil {
			t.Fatalf("LinkTechnique: %v", err)
		}
	}
	adjust := func(t *testing.T, fx findingFromTechniqueFixture, findingID string) {
		t.Helper()
		if _, err := fx.s.SetSeverityAdjustment(context.Background(), fx.engagementID, findingID,
			domain.SeverityLow, "negotiated with the client", &fx.userID); err != nil {
			t.Fatalf("SetSeverityAdjustment: %v", err)
		}
	}

	tests := []struct {
		name string
		// prepare runs before the finding is published, for a write that needs something to undo.
		prepare write
		write   write
	}{
		{
			name: "UpdateFinding",
			write: func(t *testing.T, fx findingFromTechniqueFixture, findingID string) {
				in := completeFindingInput(fx.assetID)
				in.Title = "SQL injection in login, reworded"
				if _, err := fx.s.UpdateFinding(context.Background(), fx.engagementID, findingID, in); err != nil {
					t.Fatalf("UpdateFinding: %v", err)
				}
			},
		},
		{name: "SetSeverityAdjustment", write: adjust},
		{
			name:    "ClearSeverityAdjustment",
			prepare: adjust,
			write: func(t *testing.T, fx findingFromTechniqueFixture, findingID string) {
				if _, err := fx.s.ClearSeverityAdjustment(context.Background(), fx.engagementID, findingID); err != nil {
					t.Fatalf("ClearSeverityAdjustment: %v", err)
				}
			},
		},
		{
			name: "SetFindingMappings",
			write: func(t *testing.T, fx findingFromTechniqueFixture, findingID string) {
				if _, err := fx.s.SetFindingMappings(context.Background(), fx.engagementID, findingID,
					[]domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"}},
				); err != nil {
					t.Fatalf("SetFindingMappings: %v", err)
				}
			},
		},
		{
			name: "SetFindingMappingExclusions",
			write: func(t *testing.T, fx findingFromTechniqueFixture, findingID string) {
				if _, err := fx.s.SetFindingMappingExclusions(context.Background(), fx.engagementID, findingID,
					[]MappingKey{{Taxonomy: "cwe", Code: "CWE-79"}},
				); err != nil {
					t.Fatalf("SetFindingMappingExclusions: %v", err)
				}
			},
		},
		{name: "LinkTechnique", write: link},
		{
			name:    "UnlinkTechnique",
			prepare: link,
			write: func(t *testing.T, fx findingFromTechniqueFixture, findingID string) {
				if err := fx.s.UnlinkTechnique(context.Background(), findingID, fx.techniqueID, fx.stepID); err != nil {
					t.Fatalf("UnlinkTechnique: %v", err)
				}
			},
		},
	}

	for _, tt := range tests {
		for _, published := range []bool{true, false} {
			name := tt.name + "/draft stays unmarked"
			if published {
				name = tt.name + "/published is marked"
			}
			t.Run(name, func(t *testing.T) {
				ctx := context.Background()
				fx := setupFindingFromTechniqueFixture(t)
				target := mustCreateCompleteFinding(t, fx.s, fx.engagementID, fx.assetID)
				control := mustCreateCompleteFinding(t, fx.s, fx.engagementID, fx.assetID)
				pending := func(findingID string) bool {
					t.Helper()
					f, err := fx.s.GetFinding(ctx, fx.engagementID, findingID)
					if err != nil {
						t.Fatalf("GetFinding: %v", err)
					}
					return f.HasPendingChanges
				}
				publish := func(findingID string) {
					t.Helper()
					if _, err := fx.s.Publish(ctx, fx.engagementID, findingID, "", &fx.userID); err != nil {
						t.Fatalf("Publish: %v", err)
					}
				}

				if tt.prepare != nil {
					tt.prepare(t, fx, target.ID)
				}
				if published {
					publish(target.ID)
				}
				publish(control.ID)
				if pending(target.ID) || pending(control.ID) {
					t.Fatal("a finding is already marked before the write under test: the case proves nothing")
				}

				tt.write(t, fx, target.ID)

				if got := pending(target.ID); got != published {
					t.Errorf("has_pending_changes after %s = %v, want %v (published: %v)", tt.name, got, published, published)
				}
				if pending(control.ID) {
					t.Errorf("%s marked another published finding of the same engagement", tt.name)
				}
				if published {
					publish(target.ID)
					if pending(target.ID) {
						t.Error("publishing again did not clear has_pending_changes")
					}
				}
			})
		}
	}
}
