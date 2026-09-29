// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/mentesan/peart/internal/evidence"
)

func mustPublish(t *testing.T, s *Store, engagementID, findingID string) PublishResult {
	t.Helper()
	result, err := s.Publish(context.Background(), engagementID, findingID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	return result
}

func TestGenerateRenditionsCreatesFileAndRow(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()

	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 20, 15), "a.png", "", nil, master, evidenceRoot)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	pub := mustPublish(t, s, e.ID, f.ID)

	if err := s.GenerateRenditions(ctx, e.ID, f.ID, pub.Revision.ID, master, evidenceRoot, renditionRoot); err != nil {
		t.Fatalf("GenerateRenditions: %v", err)
	}

	r, err := s.GetEvidenceRendition(ctx, e.ID, ev.ID)
	if err != nil {
		t.Fatalf("GetEvidenceRendition: %v", err)
	}
	if r.EncScheme != "none" {
		t.Errorf("EncScheme = %q, want %q: the portal has no master key and must read this file directly", r.EncScheme, "none")
	}
	if r.RevisionID == nil || *r.RevisionID != pub.Revision.ID {
		t.Errorf("RevisionID = %v, want a pointer to %q", r.RevisionID, pub.Revision.ID)
	}
	if r.SizeBytes <= 0 {
		t.Errorf("SizeBytes = %d, want > 0", r.SizeBytes)
	}
	if len(r.SHA256) != 64 {
		t.Errorf("SHA256 = %q, want a 64-character hex digest", r.SHA256)
	}

	data, err := os.ReadFile(renditionFilePath(renditionRoot, r.StoragePath))
	if err != nil {
		t.Fatalf("read rendition file: %v", err)
	}
	if int64(len(data)) != r.SizeBytes {
		t.Errorf("file size = %d, row SizeBytes = %d, want equal", len(data), r.SizeBytes)
	}
}

func TestGenerateRenditionsSkipsNonImageEvidence(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()

	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestText(t, "some notes"), "notes.txt", "", nil, master, evidenceRoot)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	pub := mustPublish(t, s, e.ID, f.ID)

	if err := s.GenerateRenditions(ctx, e.ID, f.ID, pub.Revision.ID, master, evidenceRoot, renditionRoot); err != nil {
		t.Fatalf("GenerateRenditions: %v", err)
	}

	if _, err := s.GetEvidenceRendition(ctx, e.ID, ev.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetEvidenceRendition on text evidence = %v, want ErrNotFound", err)
	}
}

func TestGenerateRenditionsOverwritesInPlaceOnRepublish(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()

	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 20, 15), "a.png", "", nil, master, evidenceRoot)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	firstPub := mustPublish(t, s, e.ID, f.ID)

	if err := s.GenerateRenditions(ctx, e.ID, f.ID, firstPub.Revision.ID, master, evidenceRoot, renditionRoot); err != nil {
		t.Fatalf("GenerateRenditions (first): %v", err)
	}
	first, err := s.GetEvidenceRendition(ctx, e.ID, ev.ID)
	if err != nil {
		t.Fatalf("GetEvidenceRendition (first): %v", err)
	}

	// A redaction added between publishes changes what Render produces, so the second rendition's
	// hash must differ from the first even though it lands at the same id and storage path.
	// Annotation is not part of the snapshot Publish hashes, so a second publish with no text
	// change still returns Created=false -- exactly the case GenerateRenditions must still refresh.
	redaction := evidence.Shapes{{Type: evidence.ShapeRedaction, X: 0, Y: 0, Width: 10, Height: 10}}
	if _, err := s.SetEvidenceAnnotation(ctx, e.ID, ev.ID, redaction, nil, master, evidenceRoot); err != nil {
		t.Fatalf("SetEvidenceAnnotation: %v", err)
	}
	secondPub := mustPublish(t, s, e.ID, f.ID)
	if secondPub.Created {
		t.Fatal("second publish reported Created = true, want false: no snapshot field changed, only the annotation")
	}

	if err := s.GenerateRenditions(ctx, e.ID, f.ID, secondPub.Revision.ID, master, evidenceRoot, renditionRoot); err != nil {
		t.Fatalf("GenerateRenditions (second): %v", err)
	}
	second, err := s.GetEvidenceRendition(ctx, e.ID, ev.ID)
	if err != nil {
		t.Fatalf("GetEvidenceRendition (second): %v", err)
	}

	if second.ID != first.ID {
		t.Errorf("ID changed across republish: %q -> %q, want the same rendition overwritten in place", first.ID, second.ID)
	}
	if second.StoragePath != first.StoragePath {
		t.Errorf("StoragePath changed across republish: %q -> %q, want the same path reused", first.StoragePath, second.StoragePath)
	}
	if second.SHA256 == first.SHA256 {
		t.Error("SHA256 unchanged across republish despite a new redaction shape, want it to differ")
	}

	// Exactly one row per evidence item: idx_rendition_evidence is UNIQUE(evidence_id).
	var count int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM evidence_rendition WHERE evidence_id = ?`, ev.ID,
	).Scan(&count); err != nil {
		t.Fatalf("count evidence_rendition rows: %v", err)
	}
	if count != 1 {
		t.Errorf("evidence_rendition row count = %d, want 1", count)
	}
}

func TestGetEvidenceRenditionScopedToEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateCompleteFinding(t, s, e1.ID, a.ID)
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()

	ev, err := s.CreateEvidence(ctx, e1.ID, f.ID, mustIngestPNG(t, 20, 15), "a.png", "", nil, master, evidenceRoot)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	pub := mustPublish(t, s, e1.ID, f.ID)
	if err := s.GenerateRenditions(ctx, e1.ID, f.ID, pub.Revision.ID, master, evidenceRoot, renditionRoot); err != nil {
		t.Fatalf("GenerateRenditions: %v", err)
	}

	if _, err := s.GetEvidenceRendition(ctx, e2.ID, ev.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetEvidenceRendition from a different engagement = %v, want ErrNotFound", err)
	}
}

func TestGetEvidenceRenditionContentReturnsBytes(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()

	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 20, 15), "a.png", "", nil, master, evidenceRoot)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	pub := mustPublish(t, s, e.ID, f.ID)
	if err := s.GenerateRenditions(ctx, e.ID, f.ID, pub.Revision.ID, master, evidenceRoot, renditionRoot); err != nil {
		t.Fatalf("GenerateRenditions: %v", err)
	}

	r, data, err := s.GetEvidenceRenditionContent(ctx, e.ID, ev.ID, renditionRoot)
	if err != nil {
		t.Fatalf("GetEvidenceRenditionContent: %v", err)
	}
	if int64(len(data)) != r.SizeBytes {
		t.Errorf("len(data) = %d, r.SizeBytes = %d, want equal", len(data), r.SizeBytes)
	}
	onDisk, err := os.ReadFile(renditionFilePath(renditionRoot, r.StoragePath))
	if err != nil {
		t.Fatalf("read rendition file directly: %v", err)
	}
	if string(data) != string(onDisk) {
		t.Error("GetEvidenceRenditionContent's data does not match the file on disk")
	}
}

func TestGetEvidenceRenditionContentUnrendered(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	evidenceRoot := t.TempDir()

	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 20, 15), "a.png", "", nil, master, evidenceRoot)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	if _, _, err := s.GetEvidenceRenditionContent(ctx, e.ID, ev.ID, t.TempDir()); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetEvidenceRenditionContent before GenerateRenditions = %v, want ErrNotFound", err)
	}
}

func TestGetEvidenceRenditionContentScopedToEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateCompleteFinding(t, s, e1.ID, a.ID)
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()

	ev, err := s.CreateEvidence(ctx, e1.ID, f.ID, mustIngestPNG(t, 20, 15), "a.png", "", nil, master, evidenceRoot)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	pub := mustPublish(t, s, e1.ID, f.ID)
	if err := s.GenerateRenditions(ctx, e1.ID, f.ID, pub.Revision.ID, master, evidenceRoot, renditionRoot); err != nil {
		t.Fatalf("GenerateRenditions: %v", err)
	}

	if _, _, err := s.GetEvidenceRenditionContent(ctx, e2.ID, ev.ID, renditionRoot); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetEvidenceRenditionContent from a different engagement = %v, want ErrNotFound", err)
	}
}
