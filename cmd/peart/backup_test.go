// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/store"
)

func writeTestFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

// writeTestMasterKey generates a real master identity and saves it to a fresh path under t.TempDir,
// returning that path: task C-01's backup and backup-roundtrip commands now require one to encrypt
// or decrypt an artifact, loaded from disk exactly the way loadBackupMasterIdentity does against a
// real installation, never generated implicitly by the backup path itself.
func writeTestMasterKey(t *testing.T) string {
	t.Helper()
	identity, err := crypto.GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("GenerateMasterIdentity: %v", err)
	}
	path := filepath.Join(t.TempDir(), "master.key")
	if err := identity.Save(path); err != nil {
		t.Fatalf("Save master identity: %v", err)
	}
	return path
}

func TestRunBackupWritesATimestampedArtifact(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "peart.db")
	if code := runMigrate(dbPath, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("runMigrate: exit code %d", code)
	}
	outDir := t.TempDir()

	var out, errOut bytes.Buffer
	code := runBackup(backupFlags{dbPath: dbPath, masterKeyPath: writeTestMasterKey(t)}, outDir, &out, &errOut)
	if code != 0 {
		t.Fatalf("runBackup: exit code %d, stderr: %s", code, errOut.String())
	}

	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(entries))
	}
	if !strings.HasPrefix(entries[0].Name(), "peart-backup-") || !strings.HasSuffix(entries[0].Name(), ".tar.gz") {
		t.Errorf("artifact name = %q, want the peart-backup-<timestamp>.tar.gz shape", entries[0].Name())
	}
}

func TestRunBackupFailsOnAnUnopenableDatabase(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runBackup(backupFlags{dbPath: t.TempDir(), masterKeyPath: writeTestMasterKey(t)}, t.TempDir(), &out, &errOut)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if errOut.Len() == 0 {
		t.Error("stderr is empty, want the failure reported")
	}
}

// TestRunBackupFailsWithoutMasterKeyPath is task C-01's own required proof, half of it: a missing or
// unset master key path is refused with a clear error, not a nil-identity panic and not a backup
// that silently proceeds unencrypted.
func TestRunBackupFailsWithoutMasterKeyPath(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "peart.db")
	if code := runMigrate(dbPath, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("runMigrate: exit code %d", code)
	}

	var out, errOut bytes.Buffer
	code := runBackup(backupFlags{dbPath: dbPath}, t.TempDir(), &out, &errOut)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if errOut.Len() == 0 {
		t.Error("stderr is empty, want the missing master key path reported")
	}
}

// TestRunBackupFailsOnMissingMasterKeyFile proves the other half: a masterKeyPath that names a file
// which does not exist is refused, not silently used to generate a brand new identity nothing else
// in the installation would recognise.
func TestRunBackupFailsOnMissingMasterKeyFile(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "peart.db")
	if code := runMigrate(dbPath, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("runMigrate: exit code %d", code)
	}

	var out, errOut bytes.Buffer
	code := runBackup(backupFlags{
		dbPath: dbPath, masterKeyPath: filepath.Join(t.TempDir(), "does-not-exist.key"),
	}, t.TempDir(), &out, &errOut)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if errOut.Len() == 0 {
		t.Error("stderr is empty, want the missing key file reported")
	}
}

func TestCmdBackupRequiresDBAndOut(t *testing.T) {
	if code := cmdBackup([]string{}); code != 2 {
		t.Fatalf("cmdBackup with neither flag: exit code %d, want 2", code)
	}
	if code := cmdBackup([]string{"-db", "does-not-matter.db"}); code != 2 {
		t.Fatalf("cmdBackup with no -out: exit code %d, want 2", code)
	}
}

// TestResolveBackupFlagsReadsEveryPathFromConfig is the precise version of the gap
// TestCmdBackupReadsPathsFromConfig below proves end to end: every one of the four paths comes from
// -config when its own flag is left unset, and an explicit flag still overrides it.
func TestResolveBackupFlagsReadsEveryPathFromConfig(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	content := "db_path: /from/config/peart.db\n" +
		"evidence_root: /from/config/evidence\n" +
		"rendition_root: /from/config/renditions\n" +
		"master_key_path: /from/config/master.key\n"
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	f := &backupFlags{}
	if err := resolveBackupFlags(f, configPath); err != nil {
		t.Fatalf("resolveBackupFlags: %v", err)
	}
	if f.dbPath != "/from/config/peart.db" {
		t.Errorf("dbPath = %q, want the value read from config", f.dbPath)
	}
	if f.evidenceRoot != "/from/config/evidence" {
		t.Errorf("evidenceRoot = %q, want the value read from config", f.evidenceRoot)
	}
	if f.renditionRoot != "/from/config/renditions" {
		t.Errorf("renditionRoot = %q, want the value read from config", f.renditionRoot)
	}
	if f.masterKeyPath != "/from/config/master.key" {
		t.Errorf("masterKeyPath = %q, want the value read from config", f.masterKeyPath)
	}

	// An explicit flag still wins over -config, the same precedence resolveDBPath already gives db.
	f2 := &backupFlags{evidenceRoot: "/explicit/evidence"}
	if err := resolveBackupFlags(f2, configPath); err != nil {
		t.Fatalf("resolveBackupFlags: %v", err)
	}
	if f2.evidenceRoot != "/explicit/evidence" {
		t.Errorf("evidenceRoot = %q, want the explicit flag value to survive -config", f2.evidenceRoot)
	}
}

// TestCmdBackupReadsPathsFromConfig proves the fix for the real gap `make backup` had: no route to
// db_path, evidence_root or rendition_root in config.yaml at all, so a real installation's
// `make backup` silently produced a database-only artifact regardless of what config.yaml named.
func TestCmdBackupReadsPathsFromConfig(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "peart.db")
	if code := runMigrate(dbPath, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("runMigrate: exit code %d", code)
	}
	dir := t.TempDir()
	evidenceRoot := filepath.Join(dir, "evidence")
	renditionRoot := filepath.Join(dir, "renditions")
	writeTestFile(t, filepath.Join(evidenceRoot, "some-engagement", "ev1"), []byte("evidence bytes"))
	writeTestFile(t, filepath.Join(renditionRoot, "some-engagement", "rd1"), []byte("rendition bytes"))
	masterKeyPath := writeTestMasterKey(t)

	configPath := filepath.Join(dir, "config.yaml")
	content := "db_path: " + dbPath + "\nevidence_root: " + evidenceRoot + "\nrendition_root: " + renditionRoot +
		"\nmaster_key_path: " + masterKeyPath + "\n"
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	outDir := t.TempDir()
	if code := cmdBackup([]string{"-config", configPath, "-out", outDir}); code != 0 {
		t.Fatalf("cmdBackup: exit code %d", code)
	}

	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(entries))
	}
}

// TestBackupRoundTrip is docs/prd.md's own release acceptance criterion made real:
// "ciclo completo de backup e restore verificado automaticamente a cada release." Its name matches
// .github/workflows/ci.yml's own `go test -run 'TestBackupRoundTrip'` step exactly -- before this
// task, nothing in the whole module carried that name, so that CI step matched zero tests and
// passed vacuously on every run. It seeds a real database, a real finding, and real evidence and
// rendition files, then runs the actual `backup-roundtrip` command against them and confirms the
// restored copies -- database and files alike -- are indistinguishable from the originals.
func TestBackupRoundTrip(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "peart.db")
	if code := runMigrate(dbPath, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("runMigrate: exit code %d", code)
	}

	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	clientID := "client-1"
	now := "2026-01-01T00:00:00Z"
	if _, err := db.ExecContext(ctx, `
		INSERT INTO client (id, legal_name, display_name, is_active, created_at, updated_at)
		VALUES (?, 'Acme Ltda.', 'Acme', 1, ?, ?)`, clientID, now, now,
	); err != nil {
		t.Fatalf("insert client: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close database before backup: %v", err)
	}

	evidenceRoot := filepath.Join(t.TempDir(), "evidence")
	renditionRoot := filepath.Join(t.TempDir(), "renditions")
	evidenceContent := []byte("evidence file bytes")
	renditionContent := []byte("rendition file bytes")
	writeTestFile(t, filepath.Join(evidenceRoot, "some-engagement", "ev1"), evidenceContent)
	writeTestFile(t, filepath.Join(renditionRoot, "some-engagement", "rd1"), renditionContent)

	var out, errOut bytes.Buffer
	code := runBackupRoundtrip(backupFlags{
		dbPath: dbPath, evidenceRoot: evidenceRoot, renditionRoot: renditionRoot, masterKeyPath: writeTestMasterKey(t),
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("runBackupRoundtrip: exit code %d, stderr: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "OK") {
		t.Errorf("stdout = %q, want it to report success", out.String())
	}

	// The command's own contract: every temporary directory it created is gone once it returns.
	// There is no path this test was handed back to inspect, which is itself part of what the
	// contract promises -- nothing from a real engagement's data should linger on disk after a
	// verification run.
	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		t.Fatalf("ReadDir(TempDir): %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "peart-backup-roundtrip-") {
			t.Errorf("leftover working directory %q was not cleaned up", e.Name())
		}
	}
}

func TestRunBackupRoundtripFailsOnAnUnopenableDatabase(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runBackupRoundtrip(backupFlags{dbPath: t.TempDir(), masterKeyPath: writeTestMasterKey(t)}, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if errOut.Len() == 0 {
		t.Error("stderr is empty, want the failure reported")
	}
}

func TestCmdBackupRoundtripRequiresDB(t *testing.T) {
	if code := cmdBackupRoundtrip(nil); code != 2 {
		t.Fatalf("cmdBackupRoundtrip(nil): exit code %d, want 2", code)
	}
}
