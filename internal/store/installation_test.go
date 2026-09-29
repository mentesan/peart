// SPDX-License-Identifier: AGPL-3.0-only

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

// TestReportNarrativeDefaultsEmptyOnFreshInstall is task 2a's own regression proof at the store
// layer: migrations/0016_installation_report_narrative_defaults.sql seeds every existing and every
// newly created installation with all nine defaults empty, the state internal/report's own
// firstNonEmpty treats as "nothing configured, behave exactly like before this migration existed."
func TestReportNarrativeDefaultsEmptyOnFreshInstall(t *testing.T) {
	got, err := newTestStoreWithSchema(t).GetInstallationSettings(context.Background())
	if err != nil {
		t.Fatalf("GetInstallationSettings: %v", err)
	}
	defaults := map[string]string{
		"DefaultReportOpeningTitle":   got.DefaultReportOpeningTitle,
		"DefaultReportOpeningText":    got.DefaultReportOpeningText,
		"DefaultConfidentialityText":  got.DefaultConfidentialityText,
		"DefaultScopeLimitationsText": got.DefaultScopeLimitationsText,
		"DefaultTestTypeNotes":        got.DefaultTestTypeNotes,
		"DefaultObjectiveText":        got.DefaultObjectiveText,
		"DefaultLegalNotesText":       got.DefaultLegalNotesText,
		"DefaultContactInfoText":      got.DefaultContactInfoText,
		"DefaultConclusionText":       got.DefaultConclusionText,
	}
	for name, v := range defaults {
		if v != "" {
			t.Errorf("%s = %q, want empty on a fresh install", name, v)
		}
	}
}

// TestSetReportNarrativeDefaultsRoundTrips is task 2a's own required proof: every one of the nine
// defaults SetReportNarrativeDefaults writes comes back unchanged from GetInstallationSettings, and
// the singleton's own unrelated fields (header image position, in this case) are left exactly as
// they were -- a full replace of the nine narrative columns, never of the row as a whole.
func TestSetReportNarrativeDefaultsRoundTrips(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	if _, err := s.SetHeaderImagePosition(ctx, "right"); err != nil {
		t.Fatalf("SetHeaderImagePosition: %v", err)
	}

	in := ReportNarrativeDefaultsInput{
		ReportOpeningTitle:   "Web Application Penetration Test Report",
		ReportOpeningText:    "This report presents the results of the engagement.",
		ConfidentialityText:  "This document is confidential and intended solely for the client.",
		ScopeLimitationsText: "Testing excluded any third-party payment processor.",
		TestTypeNotes:        "Grey-box testing performed with valid, low-privilege credentials.",
		ObjectiveText:        "Identify and demonstrate exploitable vulnerabilities.",
		LegalNotesText:       "Testing was authorized in writing ahead of any activity.",
		ContactInfoText:      "Security Team <security@example.com>",
		ConclusionText:       "Overall security posture is adequate, with the noted exceptions.",
	}
	updated, err := s.SetReportNarrativeDefaults(ctx, in)
	if err != nil {
		t.Fatalf("SetReportNarrativeDefaults: %v", err)
	}

	got, err := s.GetInstallationSettings(ctx)
	if err != nil {
		t.Fatalf("GetInstallationSettings: %v", err)
	}

	for _, settings := range []InstallationSettings{updated, got} {
		if settings.DefaultReportOpeningTitle != in.ReportOpeningTitle {
			t.Errorf("DefaultReportOpeningTitle = %q, want %q", settings.DefaultReportOpeningTitle, in.ReportOpeningTitle)
		}
		if settings.DefaultReportOpeningText != in.ReportOpeningText {
			t.Errorf("DefaultReportOpeningText = %q, want %q", settings.DefaultReportOpeningText, in.ReportOpeningText)
		}
		if settings.DefaultConfidentialityText != in.ConfidentialityText {
			t.Errorf("DefaultConfidentialityText = %q, want %q", settings.DefaultConfidentialityText, in.ConfidentialityText)
		}
		if settings.DefaultScopeLimitationsText != in.ScopeLimitationsText {
			t.Errorf("DefaultScopeLimitationsText = %q, want %q",
				settings.DefaultScopeLimitationsText, in.ScopeLimitationsText)
		}
		if settings.DefaultTestTypeNotes != in.TestTypeNotes {
			t.Errorf("DefaultTestTypeNotes = %q, want %q", settings.DefaultTestTypeNotes, in.TestTypeNotes)
		}
		if settings.DefaultObjectiveText != in.ObjectiveText {
			t.Errorf("DefaultObjectiveText = %q, want %q", settings.DefaultObjectiveText, in.ObjectiveText)
		}
		if settings.DefaultLegalNotesText != in.LegalNotesText {
			t.Errorf("DefaultLegalNotesText = %q, want %q", settings.DefaultLegalNotesText, in.LegalNotesText)
		}
		if settings.DefaultContactInfoText != in.ContactInfoText {
			t.Errorf("DefaultContactInfoText = %q, want %q", settings.DefaultContactInfoText, in.ContactInfoText)
		}
		if settings.DefaultConclusionText != in.ConclusionText {
			t.Errorf("DefaultConclusionText = %q, want %q", settings.DefaultConclusionText, in.ConclusionText)
		}
		if settings.HeaderImagePosition != "right" {
			t.Errorf("HeaderImagePosition = %q, want right: SetReportNarrativeDefaults must not disturb it",
				settings.HeaderImagePosition)
		}
	}
}
