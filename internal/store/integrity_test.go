// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

func insertRawEvidence(t *testing.T, s *Store, id, engagementID, findingID, storagePath, sha256 string) {
	t.Helper()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO evidence (id, engagement_id, finding_id, kind, mime, storage_path, size_bytes, sha256, created_at)
		VALUES (?, ?, ?, 'image', 'image/png', ?, 10, ?, ?)`,
		id, engagementID, findingID, storagePath, sha256, now,
	)
	if err != nil {
		t.Fatalf("insert raw evidence %s: %v", id, err)
	}
}

func insertRawAnnotation(t *testing.T, s *Store, evidenceID, shapesHash string) {
	t.Helper()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO evidence_annotation (evidence_id, shapes_hash, updated_at) VALUES (?, ?, ?)`,
		evidenceID, shapesHash, now,
	)
	if err != nil {
		t.Fatalf("insert raw annotation for %s: %v", evidenceID, err)
	}
}

func insertRawRendition(t *testing.T, s *Store, id, evidenceID, shapesHash string) {
	t.Helper()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO evidence_rendition (id, evidence_id, storage_path, size_bytes, sha256, shapes_hash, created_at)
		VALUES (?, ?, ?, 10, 'deadbeef', ?, ?)`,
		id, evidenceID, "renditions/"+id, shapesHash, now,
	)
	if err != nil {
		t.Fatalf("insert raw rendition %s: %v", id, err)
	}
}

func TestListEvidenceFiles(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawEvidence(t, s, "ev1", e.ID, f.ID, "evidence/ev1.png", "abc123")

	files, err := s.ListEvidenceFiles(ctx)
	if err != nil {
		t.Fatalf("ListEvidenceFiles: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("ListEvidenceFiles = %d, want 1", len(files))
	}
	if files[0].StoragePath != "evidence/ev1.png" || files[0].SHA256 != "abc123" {
		t.Errorf("ListEvidenceFiles[0] = %+v", files[0])
	}
}

func TestListStaleRenditions(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	insertRawEvidence(t, s, "ev1", e.ID, f.ID, "evidence/ev1.png", "abc123")
	insertRawAnnotation(t, s, "ev1", "hash-v2")
	insertRawRendition(t, s, "rend1", "ev1", "hash-v1") // stale: rendition was flattened from v1

	insertRawEvidence(t, s, "ev2", e.ID, f.ID, "evidence/ev2.png", "def456")
	insertRawAnnotation(t, s, "ev2", "hash-current")
	insertRawRendition(t, s, "rend2", "ev2", "hash-current") // fresh

	stale, err := s.ListStaleRenditions(ctx)
	if err != nil {
		t.Fatalf("ListStaleRenditions: %v", err)
	}
	if len(stale) != 1 {
		t.Fatalf("ListStaleRenditions = %d, want 1", len(stale))
	}
	if stale[0].EvidenceID != "ev1" {
		t.Errorf("ListStaleRenditions[0].EvidenceID = %q, want ev1", stale[0].EvidenceID)
	}
}

func TestListStaleRenditionsSkipsUpToDateOrIncomplete(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	// Evidence with no annotation and no rendition at all: nothing to compare, not stale.
	insertRawEvidence(t, s, "ev1", e.ID, f.ID, "evidence/ev1.png", "abc123")

	stale, err := s.ListStaleRenditions(ctx)
	if err != nil {
		t.Fatalf("ListStaleRenditions: %v", err)
	}
	if len(stale) != 0 {
		t.Errorf("ListStaleRenditions = %v, want none", stale)
	}
}

func TestListVerificationStatusDivergence(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if _, err := s.CreateRetest(ctx, e.ID, f.ID, RetestInput{PerformedOn: "2026-06-01", Result: domain.RetestEffective}); err != nil {
		t.Fatalf("CreateRetest: %v", err)
	}

	// No divergence yet: CreateRetest already recomputed it correctly.
	divergences, err := s.ListVerificationStatusDivergence(ctx)
	if err != nil {
		t.Fatalf("ListVerificationStatusDivergence: %v", err)
	}
	if len(divergences) != 0 {
		t.Fatalf("ListVerificationStatusDivergence = %v, want none before corrupting the column", divergences)
	}

	// Corrupt the stored column directly, bypassing retest.go entirely, the way a bug or a
	// hand-run UPDATE might.
	if _, err := s.db.ExecContext(ctx, `UPDATE finding SET verification_status = 'open' WHERE id = ?`, f.ID); err != nil {
		t.Fatal(err)
	}

	divergences, err = s.ListVerificationStatusDivergence(ctx)
	if err != nil {
		t.Fatalf("ListVerificationStatusDivergence: %v", err)
	}
	if len(divergences) != 1 {
		t.Fatalf("ListVerificationStatusDivergence = %d, want 1", len(divergences))
	}
	d := divergences[0]
	if d.FindingID != f.ID || d.Stored != domain.VerificationOpen || d.Recomputed != domain.VerificationFixed {
		t.Errorf("divergence = %+v, want stored=open recomputed=fixed for finding %s", d, f.ID)
	}
}
