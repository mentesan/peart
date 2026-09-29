// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/crypto"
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

// TestBackupRestoreFullCycle is the task the CI step of the same intent runs on every release, now
// under task C-01's mandatory encryption: it seeds a real database and real evidence files, backs
// them up encrypted to a freshly generated master identity, restores database and files with that
// same identity into entirely fresh locations, and checks the restored state matches the original --
// the finding is readable from the restored database, and the evidence file's bytes match what was
// backed up.
func TestBackupRestoreFullCycle(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	master := mustGenerateMaster(t)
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
		EvidenceRoot:   evidenceRoot,
		MasterIdentity: master,
		PeartVersion:   "test-1.2.3",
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
	if _, err := RestoreDatabase(ctx, artifactPath, restoredDBPath, master); err != nil {
		t.Fatalf("RestoreDatabase: %v", err)
	}
	restoredEvidenceRoot := filepath.Join(t.TempDir(), "restored-evidence")
	if _, err := RestoreFiles(ctx, artifactPath, restoredEvidenceRoot, "", master); err != nil {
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

// TestBackupArtifactIsEncryptedNotPlainGzip is task C-01's own required proof that encryption
// actually happened, not merely that the roundtrip works end to end (TestBackupRestoreFullCycle
// already proves that, and would keep passing even against a bug that encrypted and then
// transparently decrypted nothing at all). Reading the artifact's raw bytes as a plain gzip stream,
// the way every backup before this task would have produced, must fail: age's own STREAM
// construction does not begin with gzip's magic bytes.
func TestBackupArtifactIsEncryptedNotPlainGzip(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	master := mustGenerateMaster(t)

	artifactPath := filepath.Join(t.TempDir(), "backup.tar.gz")
	if _, err := s.Backup(ctx, BackupOptions{MasterIdentity: master, PeartVersion: "test"}, artifactPath); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	raw, err := os.ReadFile(artifactPath)
	if err != nil {
		t.Fatalf("read artifact: %v", err)
	}
	if _, err := gzip.NewReader(bytes.NewReader(raw)); err == nil {
		t.Fatal("gzip.NewReader over the raw artifact succeeded, want it to fail: the artifact must not be plain gzip")
	}
	if !bytes.HasPrefix(raw, []byte("age-encryption.org/v1")) {
		t.Errorf("artifact does not start with age's own STREAM header; first bytes: %q", raw[:min(len(raw), 32)])
	}
}

// TestRestoreDatabaseRejectsWrongMasterIdentity is task C-01's own required proof that a restore
// against the wrong identity fails outright instead of producing garbage: age's own authentication
// refuses to decrypt ciphertext for an identity it was not encrypted to, before RestoreDatabase ever
// reaches the manifest or the database bytes.
func TestRestoreDatabaseRejectsWrongMasterIdentity(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	master := mustGenerateMaster(t)
	wrongMaster := mustGenerateMaster(t)

	artifactPath := filepath.Join(t.TempDir(), "backup.tar.gz")
	if _, err := s.Backup(ctx, BackupOptions{MasterIdentity: master, PeartVersion: "test"}, artifactPath); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	_, err := RestoreDatabase(ctx, artifactPath, filepath.Join(t.TempDir(), "out.db"), wrongMaster)
	if err == nil {
		t.Fatal("RestoreDatabase with the wrong master identity succeeded, want an error")
	}
}

// TestBackupNeverIncludesMasterKey is the task's other named requirement: a file at MasterKeyPath
// must never enter the artifact, even when it physically sits inside a directory Backup would
// otherwise archive whole -- the misconfiguration this check exists for in the first place. Still
// true once the artifact itself is encrypted: excludeMasterKey runs before writeArtifact ever sees
// the source list, encryption or not.
func TestBackupNeverIncludesMasterKey(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	master := mustGenerateMaster(t)

	evidenceRoot := filepath.Join(t.TempDir(), "evidence")
	writeFile(t, filepath.Join(evidenceRoot, "real-evidence.png"), []byte("real evidence"))
	// Simulate the master key file accidentally sitting inside the evidence tree.
	keyPath := filepath.Join(evidenceRoot, "master.key")
	writeFile(t, keyPath, []byte("this must never leave the host"))

	artifactPath := filepath.Join(t.TempDir(), "backup.tar.gz")
	manifest, err := s.Backup(ctx, BackupOptions{
		EvidenceRoot:   evidenceRoot,
		MasterKeyPath:  keyPath,
		MasterIdentity: master,
		PeartVersion:   "test",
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
	if _, err := RestoreFiles(ctx, artifactPath, restoredRoot, "", master); err != nil {
		t.Fatalf("RestoreFiles: %v", err)
	}
	if _, err := os.Stat(filepath.Join(restoredRoot, "master.key")); !os.IsNotExist(err) {
		t.Errorf("master.key was restored from the artifact (stat err = %v), want it never to have been there", err)
	}
	if _, err := os.Stat(filepath.Join(restoredRoot, "real-evidence.png")); err != nil {
		t.Errorf("the real evidence file did not survive the backup/restore cycle: %v", err)
	}
}

// TestBackupRequiresMasterIdentity proves Backup refuses to run at all without one, rather than
// silently falling back to writing an unencrypted artifact: task C-01's "cifragem sempre ligada, sem
// opção de desligar."
func TestBackupRequiresMasterIdentity(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	artifactPath := filepath.Join(t.TempDir(), "backup.tar.gz")
	_, err := s.Backup(ctx, BackupOptions{PeartVersion: "test"}, artifactPath)
	if err == nil {
		t.Fatal("Backup without a MasterIdentity succeeded, want an error")
	}
	if _, statErr := os.Stat(artifactPath); !os.IsNotExist(statErr) {
		t.Errorf("Backup without a MasterIdentity left a file at %s, want none written", artifactPath)
	}
}

// TestRestoreDatabaseAloneDoesNotRequireFiles is docs/security.md section 8's own requirement:
// restoring only the database must not fail, or otherwise break, because the evidence files it
// references were never restored. A finding's evidence row still exists and is queryable; whether
// the file behind it is actually present is a question for fsck (Task 2.11), not this restore.
func TestRestoreDatabaseAloneDoesNotRequireFiles(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	master := mustGenerateMaster(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	insertRawEvidence(t, s, "ev1", e.ID, f.ID, "never-backed-up.png", "irrelevant-hash-for-this-test")

	artifactPath := filepath.Join(t.TempDir(), "backup.tar.gz")
	// No EvidenceRoot at all: the artifact carries only the database.
	if _, err := s.Backup(ctx, BackupOptions{MasterIdentity: master, PeartVersion: "test"}, artifactPath); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	restoredDBPath := filepath.Join(t.TempDir(), "restored", "peart.db")
	if _, err := RestoreDatabase(ctx, artifactPath, restoredDBPath, master); err != nil {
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

	_, err := RestoreDatabase(context.Background(), artifactPath, filepath.Join(t.TempDir(), "out.db"), mustGenerateMaster(t))
	if err == nil {
		t.Fatal("RestoreDatabase on a corrupt artifact succeeded, want an error")
	}
}

func TestRestoreFilesSkipsRootsThatWerentRequested(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	master := mustGenerateMaster(t)

	evidenceRoot := filepath.Join(t.TempDir(), "evidence")
	writeFile(t, filepath.Join(evidenceRoot, "e.png"), []byte("evidence"))

	artifactPath := filepath.Join(t.TempDir(), "backup.tar.gz")
	if _, err := s.Backup(ctx, BackupOptions{EvidenceRoot: evidenceRoot, MasterIdentity: master, PeartVersion: "test"}, artifactPath); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	// Passing "" for evidenceRoot must skip restoring evidence entirely, not error and not write
	// anywhere unexpected.
	restoredRenditions := filepath.Join(t.TempDir(), "renditions")
	if _, err := RestoreFiles(ctx, artifactPath, "", restoredRenditions, master); err != nil {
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
	master := mustGenerateMaster(t)

	artifactPath1 := filepath.Join(t.TempDir(), "backup1.tar.gz")
	artifactPath2 := filepath.Join(t.TempDir(), "backup2.tar.gz")

	if _, err := s.Backup(ctx, BackupOptions{MasterIdentity: master, PeartVersion: "test"}, artifactPath1); err != nil {
		t.Fatalf("first Backup: %v", err)
	}
	if _, err := s.Backup(ctx, BackupOptions{MasterIdentity: master, PeartVersion: "test"}, artifactPath2); err != nil {
		t.Fatalf("second Backup: %v", err)
	}
}

func TestRestoreDatabaseRejectsMissingArtifactPath(t *testing.T) {
	_, err := RestoreDatabase(context.Background(),
		filepath.Join(t.TempDir(), "does-not-exist.tar.gz"), filepath.Join(t.TempDir(), "out.db"), mustGenerateMaster(t))
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("RestoreDatabase on a nonexistent artifact = %v, want it to wrap os.ErrNotExist", err)
	}
}

// TestRestoreDatabaseRejectsArtifactWithoutDatabaseEntry exercises RestoreDatabase against a
// hand-built, encrypted artifact that has a valid manifest but no db/peart.db entry at all -- not an
// artifact this package's own Backup would ever produce, but a malformed or foreign one that a
// restore should still fail cleanly against instead of hanging or panicking.
func TestRestoreDatabaseRejectsArtifactWithoutDatabaseEntry(t *testing.T) {
	master := mustGenerateMaster(t)
	artifactPath := filepath.Join(t.TempDir(), "no-db-entry.tar.gz")
	writeManifestOnlyArtifact(t, artifactPath, BackupManifest{PeartVersion: "test"}, master)

	_, err := RestoreDatabase(context.Background(), artifactPath, filepath.Join(t.TempDir(), "out.db"), master)
	if err == nil {
		t.Fatal("RestoreDatabase on an artifact with no database entry succeeded, want an error")
	}
}

// TestRestoreDatabaseRejectsHashMismatch hand-builds an encrypted artifact whose db/peart.db bytes
// do not hash to what its own manifest claims -- a corrupted or tampered artifact -- and confirms
// RestoreDatabase refuses it instead of silently writing bytes that do not match what was supposedly
// backed up. Encryption authenticates the ciphertext as a whole (age's own STREAM construction), not
// the plaintext's own claimed hash inside the manifest -- the two checks are independent, and this
// test is the one that still catches a tampered plaintext an attacker who somehow re-encrypted it
// correctly could otherwise have produced.
func TestRestoreDatabaseRejectsHashMismatch(t *testing.T) {
	master := mustGenerateMaster(t)
	artifactPath := filepath.Join(t.TempDir(), "bad-hash.tar.gz")
	content := []byte("these bytes will not match the hash the manifest claims")
	writeSingleFileArtifact(t, artifactPath, BackupManifest{
		PeartVersion: "test",
		Files: []BackupFileEntry{
			{Path: backupDatabaseEntryName, SHA256: "0000000000000000000000000000000000000000000000000000000000000000", Size: int64(len(content))},
		},
	}, backupDatabaseEntryName, content, master)

	_, err := RestoreDatabase(context.Background(), artifactPath, filepath.Join(t.TempDir(), "out.db"), master)
	if err == nil {
		t.Fatal("RestoreDatabase over a hash mismatch succeeded, want an error")
	}
}

// TestRestoreDatabaseRejectsUnexpectedEntryType is invariant 19's own claim held for RestoreDatabase
// too, not only RestoreFiles: an entry named exactly backupDatabaseEntryName but of the wrong tar
// type is refused before extraction, the same defence RestoreFiles' own hostile-entry test proves.
func TestRestoreDatabaseRejectsUnexpectedEntryType(t *testing.T) {
	master := mustGenerateMaster(t)
	artifactPath := filepath.Join(t.TempDir(), "wrong-type-db.tar.gz")
	entries := []rawTarEntry{
		{header: tar.Header{Name: backupDatabaseEntryName, Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}},
	}
	writeArtifactWithEntries(t, artifactPath, BackupManifest{PeartVersion: "test"}, entries, master)

	_, err := RestoreDatabase(context.Background(), artifactPath, filepath.Join(t.TempDir(), "out.db"), master)
	if err == nil {
		t.Fatal("RestoreDatabase over a symlink-typed database entry succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "unexpected type") {
		t.Errorf("error = %q, want it to name the unexpected type", err.Error())
	}
}

// writeSingleFileArtifact and writeManifestOnlyArtifact hand-build an artifact through the same
// file ← age ← gzip ← tar chain writeArtifact itself uses, so a malformed-but-encrypted artifact can
// still be exercised against a real master identity instead of failing at the decryption step before
// the malformation under test is ever reached.

func writeSingleFileArtifact(t *testing.T, path string, manifest BackupManifest, entryName string, content []byte, master *crypto.MasterIdentity) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeT(t, f) }()

	enc, err := crypto.EncryptWriter(f, master.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeT(t, enc) }()

	gz := gzip.NewWriter(enc)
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

func writeManifestOnlyArtifact(t *testing.T, path string, manifest BackupManifest, master *crypto.MasterIdentity) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeT(t, f) }()

	enc, err := crypto.EncryptWriter(f, master.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeT(t, enc) }()

	gz := gzip.NewWriter(enc)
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

// rawTarEntry is one entry writeArtifactWithEntries writes verbatim, header and content entirely
// under the caller's own control -- unlike writeSingleFileArtifact above, which always writes a
// well-formed TypeReg entry. This is what lets the adversarial tests below build the exact malformed
// shapes a hostile artifact could carry: an absolute name, a ".." escape, a symlink, an unexpected
// entry type.
type rawTarEntry struct {
	header  tar.Header
	content []byte
}

func writeArtifactWithEntries(
	t *testing.T, path string, manifest BackupManifest, entries []rawTarEntry, master *crypto.MasterIdentity,
) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeT(t, f) }()

	enc, err := crypto.EncryptWriter(f, master.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeT(t, enc) }()

	gz := gzip.NewWriter(enc)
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

	for _, e := range entries {
		hdr := e.header
		hdr.Size = int64(len(e.content))
		if err := tw.WriteHeader(&hdr); err != nil {
			t.Fatal(err)
		}
		if len(e.content) > 0 {
			if _, err := tw.Write(e.content); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestContainedPath is task RESTORE-TAR-TRAVERSAL's direct unit coverage of the canonical Go
// containment idiom itself, independent of tar or encryption: an absolute name is refused outright, a
// ".." that resolves outside root is refused, and a ".." that resolves back inside root (a shape a
// real backup never produces, but not itself dangerous) is accepted rather than over-rejected.
func TestContainedPath(t *testing.T) {
	root := filepath.Join(string(os.PathSeparator), "data", "evidence")

	tests := []struct {
		name    string
		entry   string
		wantErr bool
	}{
		{name: "a plain relative file stays inside root", entry: "ev1.png"},
		{name: "a relative path through a subdirectory stays inside root", entry: filepath.Join("sub", "ev1.png")},
		{
			name:    "an absolute name is refused outright",
			entry:   filepath.Join(string(os.PathSeparator), "etc", "passwd"),
			wantErr: true,
		},
		{name: "climbing past root with .. is refused", entry: filepath.Join("..", "..", "etc", "passwd"), wantErr: true},
		{name: "a .. that resolves back inside root is not an escape", entry: filepath.Join("sub", "..", "ev1.png")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dest, err := containedPath(root, tt.entry)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("containedPath(%q, %q) = %q, want error", root, tt.entry, dest)
				}
				return
			}
			if err != nil {
				t.Fatalf("containedPath(%q, %q): %v", root, tt.entry, err)
			}
			if dest != root && !strings.HasPrefix(dest, root+string(os.PathSeparator)) {
				t.Errorf("containedPath(%q, %q) = %q, not inside root", root, tt.entry, dest)
			}
		})
	}
}

// TestVerifyEntryType is task RESTORE-TAR-TRAVERSAL's direct unit coverage of the entry-type
// allowlist: only the type Backup's own writeArtifact ever produces (a plain file, Typeflag left at
// its Go zero value, which archive/tar normalises to TypeReg on read-back) is accepted.
func TestVerifyEntryType(t *testing.T) {
	tests := []struct {
		name     string
		typeflag byte
		wantErr  bool
	}{
		{name: "TypeReg, what Backup's own writer produces", typeflag: tar.TypeReg},
		{name: "TypeSymlink is refused", typeflag: tar.TypeSymlink, wantErr: true},
		{name: "TypeLink (hard link) is refused", typeflag: tar.TypeLink, wantErr: true},
		{name: "TypeDir is refused: a real backup never writes one", typeflag: tar.TypeDir, wantErr: true},
		{name: "TypeChar is refused", typeflag: tar.TypeChar, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := verifyEntryType(&tar.Header{Name: "evidence/x", Typeflag: tt.typeflag})
			if tt.wantErr && err == nil {
				t.Fatalf("verifyEntryType(Typeflag=%q) = nil, want error", tt.typeflag)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("verifyEntryType(Typeflag=%q): %v", tt.typeflag, err)
			}
		})
	}
}

// TestRestoreFilesRejectsHostileEntries is the adversary-input coverage RESTORE-TAR-TRAVERSAL's own
// ticket requires: a hand-built, validly encrypted artifact whose entries carry the exact shapes Zip
// Slip (CWE-22) and its symlink variant use, run through the real RestoreFiles, over the real file ←
// age ← gzip ← tar chain -- not just the two pure-unit tests above, since those alone would not catch
// a wiring bug that built a hostile artifact correctly but forgot to call containedPath or
// verifyEntryType at the one call site that matters. Every case must fail, naming the offending entry,
// and must leave parentDir -- the directory one level above the restore root itself -- exactly as it
// was: nothing a hostile entry aimed outside the root may land anywhere on disk.
func TestRestoreFilesRejectsHostileEntries(t *testing.T) {
	master := mustGenerateMaster(t)
	escapeTarget := filepath.Join(t.TempDir(), "escaped-from-elsewhere.txt")

	tests := []struct {
		name        string
		entries     []rawTarEntry
		wantErrLike string
	}{
		{
			name: "a .. entry escapes the destination root",
			entries: []rawTarEntry{
				{header: tar.Header{Name: "evidence/../escape.txt", Mode: 0o600}, content: []byte("pwned")},
			},
			wantErrLike: "escape.txt",
		},
		{
			name: "an absolute path, once the evidence/ prefix is stripped, is refused",
			entries: []rawTarEntry{
				// A literal double slash: TrimPrefix("evidence/") only removes the first one, so
				// the remainder still starts with "/" -- still absolute, exactly what a hostile
				// artifact using this shape gets.
				{header: tar.Header{Name: "evidence/" + escapeTarget, Mode: 0o600}, content: []byte("pwned")},
			},
			wantErrLike: "absolute",
		},
		{
			// wantErrLike matches verifyEntryType's own wording, not just the entry's name: this
			// codebase's extractVerified never calls os.Symlink, so a naive implementation that
			// skipped the type check would still fail here, but by accident (a later MkdirAll
			// colliding with the plain file evil-link actually became), with a confusing "not a
			// directory" OS error rather than a real, actionable one naming the type.
			name: "a symlink entry is refused before any later entry can write through it",
			entries: []rawTarEntry{
				{header: tar.Header{Name: "evidence/evil-link", Typeflag: tar.TypeSymlink, Linkname: "../../../../"}},
				{header: tar.Header{Name: "evidence/evil-link/payload.txt", Mode: 0o600}, content: []byte("pwned")},
			},
			wantErrLike: "unexpected type",
		},
		{
			name: "an unexpected entry type is refused",
			entries: []rawTarEntry{
				{header: tar.Header{Name: "evidence/weird", Typeflag: tar.TypeFifo}},
			},
			wantErrLike: "unexpected type",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parentDir := t.TempDir()
			evidenceRoot := filepath.Join(parentDir, "restored-evidence")
			artifactPath := filepath.Join(t.TempDir(), "hostile.tar.gz")

			// Every entry gets a real, correctly hashed manifest record: if the containment or
			// type check were ever missing, extraction must not merely fail on an unrelated
			// "manifest has no entry" lookup miss -- it has to actually be attempted, and rejected
			// for the reason under test, the same way a hostile artifact naming a file the
			// manifest also lists for real would reach this code path.
			var files []BackupFileEntry
			for _, e := range tt.entries {
				sum := sha256.Sum256(e.content)
				files = append(files, BackupFileEntry{
					Path: e.header.Name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(e.content)),
				})
			}
			writeArtifactWithEntries(t, artifactPath, BackupManifest{PeartVersion: "test", Files: files}, tt.entries, master)

			_, err := RestoreFiles(context.Background(), artifactPath, evidenceRoot, "", master)
			if err == nil {
				t.Fatal("RestoreFiles over a hostile artifact succeeded, want an error")
			}
			if !strings.Contains(err.Error(), tt.wantErrLike) {
				t.Errorf("error = %q, want it to name %q", err.Error(), tt.wantErrLike)
			}

			entries, readErr := os.ReadDir(parentDir)
			if readErr != nil {
				t.Fatalf("ReadDir(parentDir): %v", readErr)
			}
			for _, e := range entries {
				if e.Name() != "restored-evidence" {
					t.Errorf("parentDir contains unexpected entry %q: a hostile entry escaped the restore root", e.Name())
				}
			}
			if _, err := os.Stat(escapeTarget); !os.IsNotExist(err) {
				t.Errorf("escapeTarget %q exists after a rejected restore, want it absent", escapeTarget)
			}
		})
	}
}

// TestRestoreFilesHappyPathUnaffectedByContainmentCheck guards against the containment check above
// over-rejecting a legitimate artifact: a normal, nested file restores to exactly the path it always
// did, byte for byte.
func TestRestoreFilesHappyPathUnaffectedByContainmentCheck(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	master := mustGenerateMaster(t)

	evidenceRoot := filepath.Join(t.TempDir(), "evidence")
	content := []byte("a legitimate nested evidence file")
	writeFile(t, filepath.Join(evidenceRoot, "sub", "nested.png"), content)

	artifactPath := filepath.Join(t.TempDir(), "backup.tar.gz")
	if _, err := s.Backup(ctx, BackupOptions{EvidenceRoot: evidenceRoot, MasterIdentity: master, PeartVersion: "test"}, artifactPath); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	restoredRoot := filepath.Join(t.TempDir(), "restored")
	if _, err := RestoreFiles(ctx, artifactPath, restoredRoot, "", master); err != nil {
		t.Fatalf("RestoreFiles: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(restoredRoot, "sub", "nested.png"))
	if err != nil {
		t.Fatalf("read restored nested file: %v", err)
	}
	if string(got) != string(content) {
		t.Error("restored nested file content does not match the original")
	}
}
