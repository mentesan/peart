// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"os"
	"testing"
)

func TestEngagementHasNoImageOverridesByDefault(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	got, err := s.GetEngagement(ctx, e.ID)
	if err != nil {
		t.Fatalf("GetEngagement: %v", err)
	}
	if got.CoverImagePath != nil || got.CoverImageMime != nil {
		t.Errorf("cover image = %v/%v, want both nil on a fresh engagement", got.CoverImagePath, got.CoverImageMime)
	}
	if got.HeaderImagePath != nil || got.HeaderImageMime != nil {
		t.Errorf("header image = %v/%v, want both nil on a fresh engagement", got.HeaderImagePath, got.HeaderImageMime)
	}
	if got.HeaderImagePosition != nil {
		t.Errorf("HeaderImagePosition = %v, want nil (inherit) on a fresh engagement", got.HeaderImagePosition)
	}
}

func TestSetEngagementCoverImageStoresUnencryptedAndReplacesPrevious(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	root := t.TempDir()

	first, err := s.SetEngagementCoverImage(ctx, e.ID, samplePNGForLogo(t, 8, 6), root)
	if err != nil {
		t.Fatalf("SetEngagementCoverImage: %v", err)
	}
	if first.CoverImagePath == nil || first.CoverImageMime == nil {
		t.Fatalf("CoverImagePath/CoverImageMime = %v/%v, want both set", first.CoverImagePath, first.CoverImageMime)
	}
	firstPath := engagementImageFilePath(root, *first.CoverImagePath)
	if _, err := os.Stat(firstPath); err != nil {
		t.Fatalf("stored cover image missing: %v", err)
	}

	second, err := s.SetEngagementCoverImage(ctx, e.ID, samplePNGForLogo(t, 5, 5), root)
	if err != nil {
		t.Fatalf("second SetEngagementCoverImage: %v", err)
	}
	if *second.CoverImagePath == *first.CoverImagePath {
		t.Fatal("second cover image reused the first's storage path")
	}
	if _, err := os.Stat(firstPath); !os.IsNotExist(err) {
		t.Errorf("first cover image file still on disk after replacement: %v", err)
	}
}

func TestDeleteEngagementCoverImageRemovesFileAndClearsFields(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	root := t.TempDir()
	set, err := s.SetEngagementCoverImage(ctx, e.ID, samplePNGForLogo(t, 4, 4), root)
	if err != nil {
		t.Fatalf("SetEngagementCoverImage: %v", err)
	}
	fullPath := engagementImageFilePath(root, *set.CoverImagePath)

	updated, err := s.DeleteEngagementCoverImage(ctx, e.ID, root)
	if err != nil {
		t.Fatalf("DeleteEngagementCoverImage: %v", err)
	}
	if updated.CoverImagePath != nil || updated.CoverImageMime != nil {
		t.Errorf("CoverImagePath/CoverImageMime = %v/%v after delete, want both nil", updated.CoverImagePath, updated.CoverImageMime)
	}
	if _, err := os.Stat(fullPath); !os.IsNotExist(err) {
		t.Errorf("cover image file still on disk after DeleteEngagementCoverImage: %v", err)
	}
}

func TestReadEngagementCoverImageReturnsErrWhenUnset(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	if _, _, err := s.ReadEngagementCoverImage(ctx, e.ID, t.TempDir()); err == nil {
		t.Fatal("ReadEngagementCoverImage on an engagement with no override = nil error, want ErrNoEngagementCoverImage")
	}
}

// TestEngagementHeaderImageIsIndependentOfCoverImage mirrors installation_test.go's own
// TestHeaderImageIsIndependentOfCoverImage, at the engagement scope.
func TestEngagementHeaderImageIsIndependentOfCoverImage(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	root := t.TempDir()

	afterCover, err := s.SetEngagementCoverImage(ctx, e.ID, samplePNGForLogo(t, 4, 4), root)
	if err != nil {
		t.Fatalf("SetEngagementCoverImage: %v", err)
	}

	afterHeader, err := s.SetEngagementHeaderImage(ctx, e.ID, samplePNGForLogo(t, 4, 4), root)
	if err != nil {
		t.Fatalf("SetEngagementHeaderImage: %v", err)
	}
	if afterHeader.CoverImagePath == nil || *afterHeader.CoverImagePath != *afterCover.CoverImagePath {
		t.Error("SetEngagementHeaderImage disturbed the cover image override already set")
	}

	afterDelete, err := s.DeleteEngagementHeaderImage(ctx, e.ID, root)
	if err != nil {
		t.Fatalf("DeleteEngagementHeaderImage: %v", err)
	}
	if afterDelete.HeaderImagePath != nil {
		t.Error("HeaderImagePath still set after DeleteEngagementHeaderImage")
	}
	if afterDelete.CoverImagePath == nil {
		t.Error("DeleteEngagementHeaderImage cleared the cover image override, want it undisturbed")
	}
}

func TestSetEngagementHeaderImagePositionAcceptsNilToInherit(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	right := "right"
	got, err := s.SetEngagementHeaderImagePosition(ctx, e.ID, &right)
	if err != nil {
		t.Fatalf("SetEngagementHeaderImagePosition(right): %v", err)
	}
	if got.HeaderImagePosition == nil || *got.HeaderImagePosition != "right" {
		t.Fatalf("HeaderImagePosition = %v, want right", got.HeaderImagePosition)
	}

	got, err = s.SetEngagementHeaderImagePosition(ctx, e.ID, nil)
	if err != nil {
		t.Fatalf("SetEngagementHeaderImagePosition(nil): %v", err)
	}
	if got.HeaderImagePosition != nil {
		t.Errorf("HeaderImagePosition = %v after clearing, want nil (inherit)", got.HeaderImagePosition)
	}
}

func TestSetEngagementHeaderImagePositionRejectsInvalidValue(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	center := "center"
	if _, err := s.SetEngagementHeaderImagePosition(ctx, e.ID, &center); err == nil {
		t.Fatal("SetEngagementHeaderImagePosition(center) = nil error, want ErrInvalidHeaderImagePosition")
	}
}
