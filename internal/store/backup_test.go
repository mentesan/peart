package store

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestBackupRestoreFullCycle is the test the task asks for by name: what CI runs on every release.
// It seeds a real database and real evidence files, backs them up, restores database and files
// into entirely fresh locations, and checks the restored state matches the original: the finding
// is readable from the restored database, and the evidence file's bytes match what was backed up.
func TestBackupRestoreFullCycle(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	evidenceRoot := filepath.Join(t.TempDir(), "evidence")
	evidenceContent := []byte("screenshot bytes, not that it matters for this test")
	writeFile(t, filepath.Join(evidenceRoot, "ev1.png"), evidenceContent)
	insertRawEvidence(t, s, "ev1", e.ID, f.ID, "ev1.png", "")
	sum, _, err := sha256File(filepath.Join(evidenceRoot, "ev1.png"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE evidence SET sha256 = ? WHERE id = ?`, sum, "ev1"); err != nil {
		t.Fatal(err)
	}

	artifactPath := filepath.Join(t.TempDir(), "backup.tar.gz")
	manifest, err := s.Backup(ctx, BackupOptions{
		EvidenceRoot: evidenceRoot,
		PeartVersion: "test-1.2.3",
	}, artifactPath)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	if manifest.PeartVersion != "test-1.2.3" {
		t.Errorf("manifest.PeartVersion = %q, want test-1.2.3", manifest.PeartVersion)
	}
	if manifest.SchemaVersion == "" {
		t.Error("manifest.SchemaVersion is empty")
	}
	if len(manifest.Files) != 2 { // db/peart.db + evidence/ev1.png
		t.Errorf("manifest.Files = %d entries, want 2", len(manifest.Files))
	}

	restoredDBPath := filepath.Join(t.TempDir(), "restored", "peart.db")
	if _, err := RestoreDatabase(ctx, artifactPath, restoredDBPath); err != nil {
		t.Fatalf("RestoreDatabase: %v", err)
	}
	restoredEvidenceRoot := filepath.Join(t.TempDir(), "restored-evidence")
	if _, err := RestoreFiles(ctx, artifactPath, restoredEvidenceRoot, ""); err != nil {
		t.Fatalf("RestoreFiles: %v", err)
	}

	restoredDB, err := Open(restoredDBPath)
	if err != nil {
		t.Fatalf("Open restored database: %v", err)
	}
	t.Cleanup(func() { closeT(t, restoredDB) })
	restoredStore := New(restoredDB)

	restoredFinding, err := restoredStore.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding on restored database: %v", err)
	}
	if restoredFinding.DisplayID != f.DisplayID {
		t.Errorf("restored finding DisplayID = %q, want %q", restoredFinding.DisplayID, f.DisplayID)
	}

	restoredContent, err := os.ReadFile(filepath.Join(restoredEvidenceRoot, "ev1.png"))
	if err != nil {
		t.Fatalf("read restored evidence file: %v", err)
	}
	if string(restoredContent) != string(evidenceContent) {
		t.Error("restored evidence file content does not match the original")
	}
}

// TestBackupNeverIncludesMasterKey is the task's other named requirement: a file at MasterKeyPath
// must never enter the artifact, even when it physically sits inside a directory Backup would
// otherwise archive whole -- the misconfiguration this check exists for in the first place.
func TestBackupNeverIncludesMasterKey(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	evidenceRoot := filepath.Join(t.TempDir(), "evidence")
	writeFile(t, filepath.Join(evidenceRoot, "real-evidence.png"), []byte("real evidence"))
	// Simulate the master key file accidentally sitting inside the evidence tree.
	keyPath := filepath.Join(evidenceRoot, "master.key")
	writeFile(t, keyPath, []byte("this must never leave the host"))

	artifactPath := filepath.Join(t.TempDir(), "backup.tar.gz")
	manifest, err := s.Backup(ctx, BackupOptions{
		EvidenceRoot:  evidenceRoot,
		MasterKeyPath: keyPath,
		PeartVersion:  "test",
	}, artifactPath)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}

	for _, file := range manifest.Files {
		if file.Path == "evidence/master.key" {
			t.Fatalf("manifest lists the master key: %+v", file)
		}
	}

	restoredRoot := filepath.Join(t.TempDir(), "restored")
	if _, err := RestoreFiles(ctx, artifactPath, restoredRoot, ""); err != nil {
		t.Fatalf("RestoreFiles: %v", err)
	}
	if _, err := os.Stat(filepath.Join(restoredRoot, "master.key")); !os.IsNotExist(err) {
		t.Errorf("master.key was restored from the artifact (stat err = %v), want it never to have been there", err)
	}
	if _, err := os.Stat(filepath.Join(restoredRoot, "real-evidence.png")); err != nil {
		t.Errorf("the real evidence file did not survive the backup/restore cycle: %v", err)
	}
}

// TestRestoreDatabaseAloneDoesNotRequireFiles is docs/security.md section 8's own requirement:
// restoring only the database must not fail, or otherwise break, because the evidence files it
// references were never restored. A finding's evidence row still exists and is queryable; whether
// the file behind it is actually present is a question for fsck (Task 2.11), not this restore.
func TestRestoreDatabaseAloneDoesNotRequireFiles(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawEvidence(t, s, "ev1", e.ID, f.ID, "never-backed-up.png", "irrelevant-hash-for-this-test")

	artifactPath := filepath.Join(t.TempDir(), "backup.tar.gz")
	// No EvidenceRoot at all: the artifact carries only the database.
	if _, err := s.Backup(ctx, BackupOptions{PeartVersion: "test"}, artifactPath); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	restoredDBPath := filepath.Join(t.TempDir(), "restored", "peart.db")
	if _, err := RestoreDatabase(ctx, artifactPath, restoredDBPath); err != nil {
		t.Fatalf("RestoreDatabase: %v", err)
	}

	restoredDB, err := Open(restoredDBPath)
	if err != nil {
		t.Fatalf("Open restored database: %v", err)
	}
	t.Cleanup(func() { closeT(t, restoredDB) })
	restoredStore := New(restoredDB)

	files, err := restoredStore.ListEvidenceFiles(ctx)
	if err != nil {
		t.Fatalf("ListEvidenceFiles on database-only restore: %v", err)
	}
	if len(files) != 1 || files[0].StoragePath != "never-backed-up.png" {
		t.Fatalf("ListEvidenceFiles = %+v, want the evidence row to survive a database-only restore", files)
	}
}

func TestRestoreDatabaseRejectsCorruptArtifact(t *testing.T) {
	artifactPath := filepath.Join(t.TempDir(), "not-a-real-artifact.tar.gz")
	writeFile(t, artifactPath, []byte("not actually a gzip file"))

	_, err := RestoreDatabase(context.Background(), artifactPath, filepath.Join(t.TempDir(), "out.db"))
	if err == nil {
		t.Fatal("RestoreDatabase on a corrupt artifact succeeded, want an error")
	}
}

func TestRestoreFilesSkipsRootsThatWerentRequested(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	evidenceRoot := filepath.Join(t.TempDir(), "evidence")
	writeFile(t, filepath.Join(evidenceRoot, "e.png"), []byte("evidence"))

	artifactPath := filepath.Join(t.TempDir(), "backup.tar.gz")
	if _, err := s.Backup(ctx, BackupOptions{EvidenceRoot: evidenceRoot, PeartVersion: "test"}, artifactPath); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	// Passing "" for evidenceRoot must skip restoring evidence entirely, not error and not write
	// anywhere unexpected.
	restoredRenditions := filepath.Join(t.TempDir(), "renditions")
	if _, err := RestoreFiles(ctx, artifactPath, "", restoredRenditions); err != nil {
		t.Fatalf("RestoreFiles: %v", err)
	}
	entries, err := os.ReadDir(restoredRenditions)
	if err == nil && len(entries) != 0 {
		t.Errorf("renditions root has %d entries, want 0: nothing in this backup was a rendition", len(entries))
	}
}

func TestBackupRefusesToOverwriteVacuumTargetTwice(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	artifactPath1 := filepath.Join(t.TempDir(), "backup1.tar.gz")
	artifactPath2 := filepath.Join(t.TempDir(), "backup2.tar.gz")

	if _, err := s.Backup(ctx, BackupOptions{PeartVersion: "test"}, artifactPath1); err != nil {
		t.Fatalf("first Backup: %v", err)
	}
	if _, err := s.Backup(ctx, BackupOptions{PeartVersion: "test"}, artifactPath2); err != nil {
		t.Fatalf("second Backup: %v", err)
	}
}

func TestRestoreDatabaseRejectsMissingArtifactPath(t *testing.T) {
	_, err := RestoreDatabase(context.Background(),
		filepath.Join(t.TempDir(), "does-not-exist.tar.gz"), filepath.Join(t.TempDir(), "out.db"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("RestoreDatabase on a nonexistent artifact = %v, want it to wrap os.ErrNotExist", err)
	}
}

// TestRestoreDatabaseRejectsArtifactWithoutDatabaseEntry exercises RestoreDatabase against a
// hand-built artifact that has a valid manifest but no db/peart.db entry at all -- not an artifact
// this package's own Backup would ever produce, but a malformed or foreign one that a restore
// should still fail cleanly against instead of hanging or panicking.
func TestRestoreDatabaseRejectsArtifactWithoutDatabaseEntry(t *testing.T) {
	artifactPath := filepath.Join(t.TempDir(), "no-db-entry.tar.gz")
	writeManifestOnlyArtifact(t, artifactPath, BackupManifest{PeartVersion: "test"})

	_, err := RestoreDatabase(context.Background(), artifactPath, filepath.Join(t.TempDir(), "out.db"))
	if err == nil {
		t.Fatal("RestoreDatabase on an artifact with no database entry succeeded, want an error")
	}
}

// TestRestoreDatabaseRejectsHashMismatch hand-builds an artifact whose db/peart.db bytes do not
// hash to what its own manifest claims -- a corrupted or tampered artifact -- and confirms
// RestoreDatabase refuses it instead of silently writing bytes that do not match what was
// supposedly backed up.
func TestRestoreDatabaseRejectsHashMismatch(t *testing.T) {
	artifactPath := filepath.Join(t.TempDir(), "bad-hash.tar.gz")
	content := []byte("these bytes will not match the hash the manifest claims")
	writeSingleFileArtifact(t, artifactPath, BackupManifest{
		PeartVersion: "test",
		Files: []BackupFileEntry{
			{Path: backupDatabaseEntryName, SHA256: "0000000000000000000000000000000000000000000000000000000000000000", Size: int64(len(content))},
		},
	}, backupDatabaseEntryName, content)

	_, err := RestoreDatabase(context.Background(), artifactPath, filepath.Join(t.TempDir(), "out.db"))
	if err == nil {
		t.Fatal("RestoreDatabase over a hash mismatch succeeded, want an error")
	}
}

func writeSingleFileArtifact(t *testing.T, path string, manifest BackupManifest, entryName string, content []byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeT(t, f) }()

	gz := gzip.NewWriter(f)
	defer func() { closeT(t, gz) }()
	tw := tar.NewWriter(gz)
	defer func() { closeT(t, tw) }()

	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(manifestJSON))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(manifestJSON); err != nil {
		t.Fatal(err)
	}

	if err := tw.WriteHeader(&tar.Header{Name: entryName, Mode: 0o600, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
}

func writeManifestOnlyArtifact(t *testing.T, path string, manifest BackupManifest) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeT(t, f) }()

	gz := gzip.NewWriter(f)
	defer func() { closeT(t, gz) }()
	tw := tar.NewWriter(gz)
	defer func() { closeT(t, tw) }()

	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(manifestJSON))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(manifestJSON); err != nil {
		t.Fatal(err)
	}
}
