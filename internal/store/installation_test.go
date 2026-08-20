package store

import (
	"bytes"
	"context"
	"os"
	"testing"
)

func TestGetInstallationSettingsReturnsTheSeededSingletonRow(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	got, err := s.GetInstallationSettings(ctx)
	if err != nil {
		t.Fatalf("GetInstallationSettings: %v", err)
	}
	if got.CoverImagePath != nil || got.CoverImageMime != nil {
		t.Errorf("cover image = %v/%v, want both nil on a fresh install", got.CoverImagePath, got.CoverImageMime)
	}
	if got.HeaderImagePath != nil || got.HeaderImageMime != nil {
		t.Errorf("header image = %v/%v, want both nil on a fresh install", got.HeaderImagePath, got.HeaderImageMime)
	}
	if got.HeaderImagePosition != "left" {
		t.Errorf("HeaderImagePosition = %q, want the migration's own default %q", got.HeaderImagePosition, "left")
	}
}

func TestSetCoverImageStoresUnencryptedAndReplacesPrevious(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	root := t.TempDir()

	first, err := s.SetCoverImage(ctx, samplePNGForLogo(t, 8, 6), root)
	if err != nil {
		t.Fatalf("SetCoverImage: %v", err)
	}
	if first.CoverImagePath == nil || first.CoverImageMime == nil {
		t.Fatalf("CoverImagePath/CoverImageMime = %v/%v, want both set", first.CoverImagePath, first.CoverImageMime)
	}
	if *first.CoverImageMime != "image/png" {
		t.Errorf("CoverImageMime = %q, want image/png", *first.CoverImageMime)
	}
	firstPath := installationImageFilePath(root, *first.CoverImagePath)
	onDisk, err := os.ReadFile(firstPath)
	if err != nil {
		t.Fatalf("read stored cover image: %v", err)
	}
	ingested := samplePNGForLogo(t, 8, 6)
	if !bytes.Equal(onDisk, ingested.Data) {
		t.Error("stored cover image bytes differ from a freshly-ingested equivalent: unlike evidence, this is not encrypted")
	}

	second, err := s.SetCoverImage(ctx, samplePNGForLogo(t, 5, 5), root)
	if err != nil {
		t.Fatalf("second SetCoverImage: %v", err)
	}
	if *second.CoverImagePath == *first.CoverImagePath {
		t.Fatal("second cover image reused the first's storage path")
	}
	if _, err := os.Stat(firstPath); !os.IsNotExist(err) {
		t.Errorf("first cover image file still on disk after replacement: %v", err)
	}
}

func TestDeleteCoverImageRemovesFileAndClearsFields(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	root := t.TempDir()
	set, err := s.SetCoverImage(ctx, samplePNGForLogo(t, 4, 4), root)
	if err != nil {
		t.Fatalf("SetCoverImage: %v", err)
	}
	fullPath := installationImageFilePath(root, *set.CoverImagePath)

	updated, err := s.DeleteCoverImage(ctx, root)
	if err != nil {
		t.Fatalf("DeleteCoverImage: %v", err)
	}
	if updated.CoverImagePath != nil || updated.CoverImageMime != nil {
		t.Errorf("CoverImagePath/CoverImageMime = %v/%v after delete, want both nil", updated.CoverImagePath, updated.CoverImageMime)
	}
	if _, err := os.Stat(fullPath); !os.IsNotExist(err) {
		t.Errorf("cover image file still on disk after DeleteCoverImage: %v", err)
	}
}

func TestDeleteCoverImageNoOpWithoutOne(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	got, err := s.DeleteCoverImage(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("DeleteCoverImage on an installation with no cover image: %v", err)
	}
	if got.CoverImagePath != nil {
		t.Errorf("CoverImagePath = %v, want nil", got.CoverImagePath)
	}
}

func TestReadCoverImageReturnsErrNoCoverImageWhenUnset(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	if _, _, err := s.ReadCoverImage(ctx, t.TempDir()); err == nil {
		t.Fatal("ReadCoverImage on an installation with no cover image = nil error, want ErrNoCoverImage")
	}
}

// TestHeaderImageIsIndependentOfCoverImage proves the two images share no column: setting one must
// never disturb the other.
func TestHeaderImageIsIndependentOfCoverImage(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	root := t.TempDir()

	afterCover, err := s.SetCoverImage(ctx, samplePNGForLogo(t, 4, 4), root)
	if err != nil {
		t.Fatalf("SetCoverImage: %v", err)
	}

	afterHeader, err := s.SetHeaderImage(ctx, samplePNGForLogo(t, 4, 4), root)
	if err != nil {
		t.Fatalf("SetHeaderImage: %v", err)
	}
	if afterHeader.CoverImagePath == nil || *afterHeader.CoverImagePath != *afterCover.CoverImagePath {
		t.Error("SetHeaderImage disturbed the cover image already set")
	}
	if afterHeader.HeaderImagePath == nil || afterHeader.HeaderImageMime == nil {
		t.Fatal("HeaderImagePath/HeaderImageMime not set after SetHeaderImage")
	}

	afterDelete, err := s.DeleteHeaderImage(ctx, root)
	if err != nil {
		t.Fatalf("DeleteHeaderImage: %v", err)
	}
	if afterDelete.HeaderImagePath != nil {
		t.Error("HeaderImagePath still set after DeleteHeaderImage")
	}
	if afterDelete.CoverImagePath == nil {
		t.Error("DeleteHeaderImage cleared the cover image, want it undisturbed")
	}
}

func TestSetHeaderImagePositionRejectsInvalidValue(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	if _, err := s.SetHeaderImagePosition(ctx, "center"); err == nil {
		t.Fatal("SetHeaderImagePosition(center) = nil error, want ErrInvalidHeaderImagePosition")
	}

	got, err := s.SetHeaderImagePosition(ctx, "right")
	if err != nil {
		t.Fatalf("SetHeaderImagePosition(right): %v", err)
	}
	if got.HeaderImagePosition != "right" {
		t.Errorf("HeaderImagePosition = %q, want right", got.HeaderImagePosition)
	}
}
