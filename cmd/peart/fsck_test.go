// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

func mustTestStore(t *testing.T) (*store.Store, *sql.DB) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "peart.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	return store.New(db), db
}

// mustFixtureFinding creates a client, engagement, asset and a complete Finding, entirely through
// the public Store API: cmd/peart has no more access to internal/store's unexported test helpers
// than any other external package would.
func mustFixtureFinding(t *testing.T, s *store.Store) (engagementID, findingID string) {
	t.Helper()
	ctx := context.Background()

	c, err := s.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := s.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := s.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	f, err := s.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID:              a.ID,
		Title:                "A completely unremarkable finding title that must never appear in fsck output",
		Severity:             domain.SeverityHigh,
		ExecutiveSummary:     "exec summary",
		TechnicalDescription: "technical description",
		Recommendation:       "recommendation",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	return e.ID, f.ID
}

func insertRawEvidence(t *testing.T, db *sql.DB, id, engagementID, findingID, storagePath, sha256 string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.ExecContext(context.Background(), `
		INSERT INTO evidence (id, engagement_id, finding_id, kind, mime, storage_path, size_bytes, sha256, created_at)
		VALUES (?, ?, ?, 'image', 'image/png', ?, 10, ?, ?)`,
		id, engagementID, findingID, storagePath, sha256, now,
	)
	if err != nil {
		t.Fatalf("insert raw evidence %s: %v", id, err)
	}
}

func insertRawAnnotationAndRendition(t *testing.T, db *sql.DB, evidenceID, renditionID, annotationHash, renditionHash string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.ExecContext(context.Background(),
		`INSERT INTO evidence_annotation (evidence_id, shapes_hash, updated_at) VALUES (?, ?, ?)`,
		evidenceID, annotationHash, now,
	); err != nil {
		t.Fatalf("insert raw annotation for %s: %v", evidenceID, err)
	}
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO evidence_rendition (id, evidence_id, storage_path, size_bytes, sha256, shapes_hash, created_at)
		VALUES (?, ?, ?, 10, 'deadbeef', ?, ?)`,
		renditionID, evidenceID, "renditions/"+renditionID, renditionHash, now,
	); err != nil {
		t.Fatalf("insert raw rendition %s: %v", renditionID, err)
	}
}

func TestRunFsckCleanDatabase(t *testing.T) {
	s, _ := mustTestStore(t)
	var out bytes.Buffer

	code := runFsck(context.Background(), s, "", &out)
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "no problems found") {
		t.Errorf("output = %q, want it to report no problems", out.String())
	}
}

func TestRunFsckSkipsEvidenceChecksWithoutEvidenceRoot(t *testing.T) {
	s, _ := mustTestStore(t)
	var out bytes.Buffer

	code := runFsck(context.Background(), s, "", &out)
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "skipping evidence file checks") {
		t.Errorf("output = %q, want a note that evidence checks were skipped", out.String())
	}
}

func TestRunFsckReportsMissingEvidenceFile(t *testing.T) {
	s, db := mustTestStore(t)
	engagementID, findingID := mustFixtureFinding(t, s)
	insertRawEvidence(t, db, "ev1", engagementID, findingID, "evidence/does-not-exist.png", "abc123")

	evidenceRoot := t.TempDir()
	var out bytes.Buffer
	code := runFsck(context.Background(), s, evidenceRoot, &out)

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(out.String(), "ev1") || !strings.Contains(out.String(), "file missing") {
		t.Errorf("output = %q, want it to report evidence ev1's file missing", out.String())
	}
}

func TestRunFsckReportsHashMismatch(t *testing.T) {
	s, db := mustTestStore(t)
	engagementID, findingID := mustFixtureFinding(t, s)

	evidenceRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(evidenceRoot, "real-file.png"), []byte("actual bytes on disk"), 0o600); err != nil {
		t.Fatal(err)
	}
	insertRawEvidence(t, db, "ev1", engagementID, findingID, "real-file.png", "0000000000000000000000000000000000000000000000000000000000000000")

	var out bytes.Buffer
	code := runFsck(context.Background(), s, evidenceRoot, &out)

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(out.String(), "ev1") || !strings.Contains(out.String(), "hash mismatch") {
		t.Errorf("output = %q, want it to report evidence ev1's hash mismatch", out.String())
	}
}

func TestRunFsckCleanEvidencePassesFileCheck(t *testing.T) {
	s, db := mustTestStore(t)
	engagementID, findingID := mustFixtureFinding(t, s)

	evidenceRoot := t.TempDir()
	content := []byte("actual bytes on disk")
	if err := os.WriteFile(filepath.Join(evidenceRoot, "real-file.png"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	sum, err := sha256File(filepath.Join(evidenceRoot, "real-file.png"))
	if err != nil {
		t.Fatal(err)
	}
	insertRawEvidence(t, db, "ev1", engagementID, findingID, "real-file.png", sum)

	var out bytes.Buffer
	code := runFsck(context.Background(), s, evidenceRoot, &out)

	if code != 0 {
		t.Errorf("exit code = %d, want 0, output: %s", code, out.String())
	}
}

func TestRunFsckReportsStaleRendition(t *testing.T) {
	s, db := mustTestStore(t)
	engagementID, findingID := mustFixtureFinding(t, s)
	insertRawEvidence(t, db, "ev1", engagementID, findingID, "evidence/ev1.png", "abc123")
	insertRawAnnotationAndRendition(t, db, "ev1", "rend1", "hash-current", "hash-stale")

	var out bytes.Buffer
	code := runFsck(context.Background(), s, "", &out)

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(out.String(), "rend1") || !strings.Contains(out.String(), "stale") {
		t.Errorf("output = %q, want it to report rendition rend1 as stale", out.String())
	}
}

func TestRunFsckReportsVerificationStatusDivergence(t *testing.T) {
	s, db := mustTestStore(t)
	_, findingID := mustFixtureFinding(t, s)

	if _, err := db.ExecContext(context.Background(),
		`UPDATE finding SET verification_status = 'fixed' WHERE id = ?`, findingID,
	); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	code := runFsck(context.Background(), s, "", &out)

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(out.String(), "verification_status") {
		t.Errorf("output = %q, want it to report the verification_status divergence", out.String())
	}
}

// TestRunFsckNeverPrintsFieldContent guards the task's explicit requirement: the finding created
// by mustFixtureFinding has a title chosen specifically to be unmistakable if it leaked, and no
// scenario in this file, clean or dirty, may print it.
func TestRunFsckNeverPrintsFieldContent(t *testing.T) {
	s, db := mustTestStore(t)
	engagementID, findingID := mustFixtureFinding(t, s)
	insertRawEvidence(t, db, "ev1", engagementID, findingID, "evidence/does-not-exist.png", "abc123")
	if _, err := db.ExecContext(context.Background(),
		`UPDATE finding SET verification_status = 'fixed' WHERE id = ?`, findingID,
	); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	runFsck(context.Background(), s, t.TempDir(), &out)

	forbidden := "must never appear in fsck output"
	if strings.Contains(out.String(), forbidden) {
		t.Errorf("output contains finding content: %q", out.String())
	}
}

// TestCmdFsckReadsDBPathAndEvidenceRootFromConfig proves fsck can resolve both db_path and
// evidence_root from the same config.yaml `peart serve` reads, the same drift migrate_test.go's own
// TestCmdMigrateReadsDBPathFromConfig guards against for migrate.
func TestCmdFsckReadsDBPathAndEvidenceRootFromConfig(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "peart.db")
	if code := runMigrate(dbPath, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("runMigrate: exit code %d", code)
	}
	evidenceRoot := t.TempDir()

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	content := "db_path: " + dbPath + "\nevidence_root: " + evidenceRoot + "\n"
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if code := cmdFsck([]string{"-config", configPath}); code != 0 {
		t.Fatalf("cmdFsck: exit code %d, want 0 for a clean database with an empty evidence root", code)
	}
}
