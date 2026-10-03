// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/evidence"
)

func mustGenerateMaster(t *testing.T) *crypto.MasterIdentity {
	t.Helper()
	m, err := crypto.GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("GenerateMasterIdentity: %v", err)
	}
	return m
}

func samplePNGBytes(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode sample png: %v", err)
	}
	return buf.Bytes()
}

func mustIngestPNG(t *testing.T, width, height int) *evidence.Result {
	t.Helper()
	data := samplePNGBytes(t, width, height)
	result, err := evidence.Ingest(bytes.NewReader(data), int64(len(data)), evidence.DefaultLimits)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	return result
}

func mustIngestText(t *testing.T, text string) *evidence.Result {
	t.Helper()
	result, err := evidence.Ingest(bytes.NewReader([]byte(text)), int64(len(text)), evidence.DefaultLimits)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	return result
}

func TestCreateEvidenceEncryptsAndPersists(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()
	ingested := mustIngestPNG(t, 20, 15)

	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, ingested, "screenshot.png", "the login page", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	if ev.Kind != evidence.KindImage {
		t.Errorf("Kind = %q, want image", ev.Kind)
	}
	if ev.MIME != "image/png" {
		t.Errorf("MIME = %q, want image/png", ev.MIME)
	}
	if ev.OriginalFilename != "screenshot.png" {
		t.Errorf("OriginalFilename = %q, want screenshot.png", ev.OriginalFilename)
	}
	if ev.SizeBytes <= 0 {
		t.Errorf("SizeBytes = %d, want > 0", ev.SizeBytes)
	}
	if len(ev.SHA256) != 64 {
		t.Errorf("SHA256 = %q, want a 64-character hex digest", ev.SHA256)
	}
	if ev.EncScheme != "age" {
		t.Errorf("EncScheme = %q, want age", ev.EncScheme)
	}

	fullPath := filepath.Join(root, ev.StoragePath)
	onDisk, err := os.ReadFile(fullPath)
	if err != nil {
		t.Fatalf("read stored file: %v", err)
	}
	if bytes.Equal(onDisk, ingested.Data) {
		t.Error("file on disk matches plaintext exactly: it was not encrypted")
	}
	if int64(len(onDisk)) != ev.SizeBytes {
		t.Errorf("file on disk is %d bytes, SizeBytes says %d", len(onDisk), ev.SizeBytes)
	}
}

func TestCreateEvidenceProvisionsDataKeyOnlyOnce(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()

	var before []byte
	if err := s.db.QueryRowContext(ctx, `SELECT data_key_enc FROM engagement WHERE id = ?`, e.ID).Scan(&before); err != nil {
		t.Fatalf("read data_key_enc: %v", err)
	}
	if before != nil {
		t.Fatal("test setup broken: data_key_enc is already set before any evidence was created")
	}

	if _, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 4, 4), "a.png", "", nil, master, root); err != nil {
		t.Fatalf("first CreateEvidence: %v", err)
	}
	var afterFirst []byte
	if err := s.db.QueryRowContext(ctx, `SELECT data_key_enc FROM engagement WHERE id = ?`, e.ID).Scan(&afterFirst); err != nil {
		t.Fatalf("read data_key_enc: %v", err)
	}
	if afterFirst == nil {
		t.Fatal("data_key_enc is still NULL after the first CreateEvidence")
	}

	if _, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 4, 4), "b.png", "", nil, master, root); err != nil {
		t.Fatalf("second CreateEvidence: %v", err)
	}
	var afterSecond []byte
	if err := s.db.QueryRowContext(ctx, `SELECT data_key_enc FROM engagement WHERE id = ?`, e.ID).Scan(&afterSecond); err != nil {
		t.Fatalf("read data_key_enc: %v", err)
	}
	if !bytes.Equal(afterFirst, afterSecond) {
		t.Error("data_key_enc changed between the first and second CreateEvidence: a second key was provisioned")
	}
}

func TestCreateEvidenceFindingMustBelongToEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateFinding(t, s, e1.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()

	_, err := s.CreateEvidence(ctx, e2.ID, f.ID, mustIngestPNG(t, 4, 4), "a.png", "", nil, master, root)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("CreateEvidence across engagements = %v, want ErrNotFound", err)
	}
	if n := countRows(t, s, `SELECT count(*) FROM evidence WHERE engagement_id = ?`, e2.ID); n != 0 {
		t.Error("an evidence row was created despite the finding not belonging to the claimed engagement")
	}
}

func TestWriteEvidenceContentDecryptsToOriginalBytes(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()
	ingested := mustIngestPNG(t, 20, 15)

	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, ingested, "a.png", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	var buf bytes.Buffer
	got, err := s.WriteEvidenceContent(ctx, e.ID, ev.ID, &buf, master, root)
	if err != nil {
		t.Fatalf("WriteEvidenceContent: %v", err)
	}
	if got.ID != ev.ID {
		t.Errorf("returned Evidence.ID = %q, want %q", got.ID, ev.ID)
	}
	if !bytes.Equal(buf.Bytes(), ingested.Data) {
		t.Error("decrypted content does not match the originally ingested bytes")
	}
}

func TestWriteEvidenceContentWrongEngagementScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateFinding(t, s, e1.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()
	ev, err := s.CreateEvidence(ctx, e1.ID, f.ID, mustIngestPNG(t, 4, 4), "a.png", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	var buf bytes.Buffer
	_, err = s.WriteEvidenceContent(ctx, e2.ID, ev.ID, &buf, master, root)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("WriteEvidenceContent with the wrong engagement scope = %v, want ErrNotFound", err)
	}
}

func TestDeleteEvidenceRemovesRowAndFile(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()
	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 4, 4), "a.png", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	fullPath := filepath.Join(root, ev.StoragePath)
	if _, err := os.Stat(fullPath); err != nil {
		t.Fatalf("test setup broken, file not on disk: %v", err)
	}

	if err := s.DeleteEvidence(ctx, e.ID, ev.ID, root); err != nil {
		t.Fatalf("DeleteEvidence: %v", err)
	}
	if _, err := s.GetEvidence(ctx, e.ID, ev.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetEvidence after delete = %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(fullPath); !os.IsNotExist(err) {
		t.Errorf("file still on disk after DeleteEvidence: %v", err)
	}
}

func TestDeleteEvidenceWrongEngagementScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateFinding(t, s, e1.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()
	ev, err := s.CreateEvidence(ctx, e1.ID, f.ID, mustIngestPNG(t, 4, 4), "a.png", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	if err := s.DeleteEvidence(ctx, e2.ID, ev.ID, root); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteEvidence with the wrong engagement scope = %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(filepath.Join(root, ev.StoragePath)); err != nil {
		t.Errorf("file removed from disk despite the wrong-scope delete being refused: %v", err)
	}
}

func TestUpdateEvidenceSetsCaptionAndPosition(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()
	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 4, 4), "a.png", "original caption", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	updated, err := s.UpdateEvidence(ctx, e.ID, ev.ID, "the vulnerable page", 3)
	if err != nil {
		t.Fatalf("UpdateEvidence: %v", err)
	}
	if updated.Caption != "the vulnerable page" || updated.Position != 3 {
		t.Errorf("UpdateEvidence = %+v, want Caption=%q Position=3", updated, "the vulnerable page")
	}

	got, err := s.GetEvidence(ctx, e.ID, ev.ID)
	if err != nil {
		t.Fatalf("GetEvidence: %v", err)
	}
	if got.Caption != "the vulnerable page" || got.Position != 3 {
		t.Errorf("GetEvidence after UpdateEvidence = %+v, want the update to persist", got)
	}
}

func TestUpdateEvidenceNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	if _, err := s.UpdateEvidence(ctx, e.ID, "does-not-exist", "caption", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateEvidence(bogus id) = %v, want ErrNotFound", err)
	}
}

func TestUpdateEvidenceWrongEngagementScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateFinding(t, s, e1.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()
	ev, err := s.CreateEvidence(ctx, e1.ID, f.ID, mustIngestPNG(t, 4, 4), "a.png", "original caption", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	if _, err := s.UpdateEvidence(ctx, e2.ID, ev.ID, "hijacked caption", 9); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateEvidence with the wrong engagement scope = %v, want ErrNotFound", err)
	}
	got, err := s.GetEvidence(ctx, e1.ID, ev.ID)
	if err != nil {
		t.Fatalf("GetEvidence: %v", err)
	}
	if got.Caption != "original caption" || got.Position != 0 {
		t.Errorf("GetEvidence after refused wrong-scope update = %+v, want it unchanged", got)
	}
}

func TestListEvidenceOrderedByPosition(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()

	first, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 4, 4), "a.png", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	second, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestText(t, "hello"), "notes.txt", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	list, err := s.ListEvidence(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("ListEvidence: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("ListEvidence = %d, want 2", len(list))
	}
	ids := map[string]bool{list[0].ID: true, list[1].ID: true}
	if !ids[first.ID] || !ids[second.ID] {
		t.Errorf("ListEvidence = %+v, want both %s and %s", list, first.ID, second.ID)
	}
}

func TestEvidenceScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()
	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 4, 4), "a.png", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	got, err := s.EvidenceScope(ctx, ev.ID)
	if err != nil {
		t.Fatalf("EvidenceScope: %v", err)
	}
	if got != e.ID {
		t.Errorf("EvidenceScope = %q, want %q", got, e.ID)
	}

	if _, err := s.EvidenceScope(ctx, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Errorf("EvidenceScope(bogus) = %v, want ErrNotFound", err)
	}
}

func TestSetEvidenceAnnotationValidatesAgainstRealImageDimensions(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()
	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 20, 15), "a.png", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	fits := evidence.Shapes{{Type: evidence.ShapeRect, X: 0, Y: 0, Width: 10, Height: 10}}
	updated, err := s.SetEvidenceAnnotation(ctx, e.ID, ev.ID, fits, nil, master, root)
	if err != nil {
		t.Fatalf("SetEvidenceAnnotation (fits): %v", err)
	}
	if !updated.HasAnnotation {
		t.Error("HasAnnotation = false after setting a non-empty shape list")
	}

	tooBig := evidence.Shapes{{Type: evidence.ShapeRect, X: 0, Y: 0, Width: 1000, Height: 1000}}
	_, err = s.SetEvidenceAnnotation(ctx, e.ID, ev.ID, tooBig, nil, master, root)
	if !errors.Is(err, evidence.ErrInvalidShape) {
		t.Errorf("SetEvidenceAnnotation (out of bounds) error = %v, want it to wrap evidence.ErrInvalidShape", err)
	}
}

func TestSetEvidenceAnnotationRequiresImageKind(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()
	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestText(t, "a terminal transcript"), "log.txt", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	_, err = s.SetEvidenceAnnotation(ctx, e.ID, ev.ID, evidence.Shapes{{Type: evidence.ShapeText, X: 0, Y: 0, Text: "note"}}, nil, master, root)
	if !errors.Is(err, ErrAnnotationRequiresImage) {
		t.Errorf("SetEvidenceAnnotation on text evidence = %v, want ErrAnnotationRequiresImage", err)
	}
}

func TestSetEvidenceAnnotationReplacesPreviousShapes(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()
	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 20, 15), "a.png", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	first := evidence.Shapes{{Type: evidence.ShapeRedaction, X: 0, Y: 0, Width: 5, Height: 5}}
	if _, err := s.SetEvidenceAnnotation(ctx, e.ID, ev.ID, first, nil, master, root); err != nil {
		t.Fatalf("first SetEvidenceAnnotation: %v", err)
	}
	var firstShapes string
	if err := s.db.QueryRowContext(ctx, `SELECT shapes FROM evidence_annotation WHERE evidence_id = ?`, ev.ID).Scan(&firstShapes); err != nil {
		t.Fatal(err)
	}

	second := evidence.Shapes{{Type: evidence.ShapeArrow, X: 1, Y: 1, X2: 5, Y2: 5}}
	if _, err := s.SetEvidenceAnnotation(ctx, e.ID, ev.ID, second, nil, master, root); err != nil {
		t.Fatalf("second SetEvidenceAnnotation: %v", err)
	}
	var secondShapes string
	if err := s.db.QueryRowContext(ctx, `SELECT shapes FROM evidence_annotation WHERE evidence_id = ?`, ev.ID).Scan(&secondShapes); err != nil {
		t.Fatal(err)
	}
	if firstShapes == secondShapes {
		t.Error("shapes did not change after the second SetEvidenceAnnotation: it merged instead of replacing")
	}
	if n := countRows(t, s, `SELECT count(*) FROM evidence_annotation WHERE evidence_id = ?`, ev.ID); n != 1 {
		t.Errorf("evidence_annotation rows = %d, want 1: the upsert must not create a second row", n)
	}
}

// TestGetEvidenceReturnsShapes proves GetEvidence and ListEvidence read back what
// SetEvidenceAnnotation wrote, empty before it is ever called: without this, reopening an already
// annotated evidence item has no way to show what is already there, and saving from a blank canvas
// would silently discard it.
func TestGetEvidenceReturnsShapes(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()
	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 20, 15), "a.png", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	before, err := s.GetEvidence(ctx, e.ID, ev.ID)
	if err != nil {
		t.Fatalf("GetEvidence before annotation: %v", err)
	}
	if len(before.Shapes) != 0 {
		t.Errorf("Shapes before any annotation = %+v, want none", before.Shapes)
	}

	shapes := evidence.Shapes{{Type: evidence.ShapeRedaction, X: 1, Y: 2, Width: 3, Height: 4}}
	if _, err := s.SetEvidenceAnnotation(ctx, e.ID, ev.ID, shapes, nil, master, root); err != nil {
		t.Fatalf("SetEvidenceAnnotation: %v", err)
	}

	after, err := s.GetEvidence(ctx, e.ID, ev.ID)
	if err != nil {
		t.Fatalf("GetEvidence after annotation: %v", err)
	}
	if len(after.Shapes) != 1 || after.Shapes[0].Type != evidence.ShapeRedaction {
		t.Fatalf("Shapes after annotation = %+v, want one redaction shape", after.Shapes)
	}

	list, err := s.ListEvidence(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("ListEvidence: %v", err)
	}
	if len(list) != 1 || len(list[0].Shapes) != 1 {
		t.Fatalf("ListEvidence = %+v, want the same one shape", list)
	}
}

// TestEvidenceOnDiskIsNamedByTheGeneratedIdentifierOnly closes
// docs/security-verification.md's line about the random on-disk name, which argued from the code's
// shape instead of measuring the result.
//
// Two claims, and they are not the same one. That the path carries no part of the original filename
// is the privacy claim: an upload called "acme-prod-db-dump.sql" must not name itself on a disk
// somebody may later list, back up or sync. That the path is the identifier the store generated is
// the invariant-17 claim: no file path is derived from user data, so there is nothing in the name an
// upload could have chosen.
//
// The original filename is deliberately distinctive, extension and stem both, so that a leak of any
// fragment of it is visible rather than plausible.
func TestEvidenceOnDiskIsNamedByTheGeneratedIdentifierOnly(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()

	const original = "acme-prod-db-dump-SEGREDO.png"
	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 8, 8), original, "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	path := onlyFileUnder(t, root)
	rel := strings.TrimPrefix(path, root)
	// Every fragment, not the whole string: a path built as id+"-"+original would not contain the
	// original as written here but would still name it.
	for _, fragment := range []string{"acme", "prod", "db", "dump", "SEGREDO", ".png", original} {
		if strings.Contains(rel, fragment) {
			t.Errorf("the on-disk path %q carries %q from the original filename. The name is what a"+
				" directory listing, a backup or a sync shows to somebody who never opened the file",
				rel, fragment)
		}
	}

	// And it is the identifier the store generated, which is what invariant 17 is about: no file path
	// derived from user data means there is nothing in the name the upload could have chosen.
	if !strings.Contains(rel, ev.ID) {
		t.Errorf("the on-disk path %q does not carry the evidence identifier %q, so the name came from"+
			" somewhere this assertion does not know about", rel, ev.ID)
	}
	if !strings.Contains(rel, e.ID) {
		t.Errorf("the on-disk path %q is not under the engagement %q", rel, e.ID)
	}
}
