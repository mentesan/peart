// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/mentesan/peart/internal/config"
	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/store"
)

// backupFlags is the flag set shared by cmdBackup and cmdBackupRoundtrip: which database and which
// two file roots to include, and where the installation's master key lives, so both commands
// refuse to include it (store.Backup's own exclusion, applied here by naming the same path both
// subcommands must be told about).
type backupFlags struct {
	dbPath, evidenceRoot, renditionRoot, masterKeyPath string
}

// registerBackupFlags registers the flags backup and backup-roundtrip share -- -db, -evidence-root,
// -rendition-root and -key, each overriding the same-named field read from -config -- and returns
// the config path flag alongside f for resolveBackupFlags to read after fs.Parse runs.
func registerBackupFlags(fs *flag.FlagSet) (f *backupFlags, configPath *string) {
	f = &backupFlags{}
	configPath = fs.String("config", "",
		"path to config.yaml to read db_path, evidence_root, rendition_root and master_key_path from -- the same file `peart serve` reads")
	fs.StringVar(&f.dbPath, "db", "", "path to the SQLite database (overrides db_path read from -config)")
	fs.StringVar(&f.evidenceRoot, "evidence-root", "",
		"directory holding evidence files, included in the backup if set (overrides evidence_root read from -config)")
	fs.StringVar(&f.renditionRoot, "rendition-root", "",
		"directory holding evidence renditions, included in the backup if set (overrides rendition_root read from -config)")
	fs.StringVar(&f.masterKeyPath, "key", "",
		"path to the master identity file, always excluded from the backup even if it lives under one of the roots above (overrides master_key_path read from -config)")
	return f, configPath
}

// resolveBackupFlags fills every path in f left unset by its own flag from configPath, the same
// file `peart serve` reads: db_path through resolveDBPath (migrate.go), and evidence_root,
// rendition_root and master_key_path the same way. Without this, `make backup` had its own
// hardcoded default database, independent of db_path in config.yaml, and never read evidence_root
// or rendition_root at all -- so a real installation's `make backup` silently produced a
// database-only artifact, missing the evidence and rendition directories docs/security.md section 8
// says a backup contains. An explicit flag always wins over -config.
func resolveBackupFlags(f *backupFlags, configPath string) error {
	dbPath, err := resolveDBPath(f.dbPath, configPath)
	if err != nil {
		return err
	}
	f.dbPath = dbPath
	if configPath == "" {
		return nil
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	if f.evidenceRoot == "" {
		f.evidenceRoot = cfg.EvidenceRoot
	}
	if f.renditionRoot == "" {
		f.renditionRoot = cfg.RenditionRoot
	}
	if f.masterKeyPath == "" {
		f.masterKeyPath = cfg.MasterKeyPath
	}
	return nil
}

// cmdBackup parses the backup subcommand's flags and writes one artifact into -out: a
// gzip-compressed tar of a consistent VACUUM INTO database snapshot plus, when named, every file
// under -evidence-root and -rendition-root, docs/security.md section 8's own required shape.
func cmdBackup(args []string) int {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	f, configPath := registerBackupFlags(fs)
	out := fs.String("out", "", "directory to write the backup artifact into (required)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := resolveBackupFlags(f, *configPath); err != nil {
		writef(os.Stderr, "backup: %v\n", err)
		return 2
	}
	if *out == "" {
		writeln(os.Stderr, "backup: -out is required")
		return 2
	}

	return runBackup(*f, *out, os.Stdout, os.Stderr)
}

// loadBackupMasterIdentity loads the installation's master identity from path for Backup or restore
// to encrypt or decrypt an artifact against: docs/security.md section 8 and docs/adr/0008 require
// every backup encrypted, task C-01. It never generates one -- an operator who has not yet run
// through first-boot bootstrap, or who mistyped -key, gets a clear refusal here rather than a
// command that silently mints a new identity nothing else in the installation would ever recognise.
func loadBackupMasterIdentity(path string) (*crypto.MasterIdentity, error) {
	if path == "" {
		return nil, fmt.Errorf("master key path is required to encrypt or decrypt a backup artifact (-key, or master_key_path in -config)")
	}
	identity, err := crypto.LoadMasterIdentity(path)
	if err != nil {
		return nil, fmt.Errorf("load master identity from %s: %w", path, err)
	}
	return identity, nil
}

// runBackup opens dbPath and writes one timestamped artifact into outDir, which must already
// exist: creating it silently would hide a typo'd path in exactly the command an operator runs
// when they most need the result to be trustworthy.
func runBackup(f backupFlags, outDir string, out, errOut io.Writer) int {
	master, err := loadBackupMasterIdentity(f.masterKeyPath)
	if err != nil {
		writef(errOut, "backup: %v\n", err)
		return 1
	}

	db, err := store.Open(f.dbPath)
	if err != nil {
		writef(errOut, "backup: %v\n", err)
		return 1
	}
	defer func() {
		if err := db.Close(); err != nil {
			writef(errOut, "backup: close database: %v\n", err)
		}
	}()
	st := store.New(db)

	artifactPath := filepath.Join(outDir, "peart-backup-"+time.Now().UTC().Format("20060102T150405Z")+".tar.gz")
	manifest, err := st.Backup(context.Background(), store.BackupOptions{
		EvidenceRoot: f.evidenceRoot, RenditionRoot: f.renditionRoot, MasterKeyPath: f.masterKeyPath,
		MasterIdentity: master, PeartVersion: version,
	}, artifactPath)
	if err != nil {
		writef(errOut, "backup: %v\n", err)
		return 1
	}

	writef(out, "backup: wrote %s (%d files)\n", artifactPath, len(manifest.Files))
	return 0
}

// cmdBackupRoundtrip parses the backup-roundtrip subcommand's flags and runs runBackupRoundtrip:
// docs/prd.md's own release acceptance criterion, "ciclo completo de backup e restore verificado
// automaticamente," made into a command an operator -- or a release pipeline -- can actually
// invoke, not only a unit test asserting the same property against internal/store directly.
func cmdBackupRoundtrip(args []string) int {
	fs := flag.NewFlagSet("backup-roundtrip", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	f, configPath := registerBackupFlags(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := resolveBackupFlags(f, *configPath); err != nil {
		writef(os.Stderr, "backup-roundtrip: %v\n", err)
		return 2
	}
	return runBackupRoundtrip(*f, os.Stdout, os.Stderr)
}

// runBackupRoundtrip backs dbPath up into a fresh temporary directory, restores the database and
// both file roots (when named) into a second temporary directory the artifact itself never
// touches, and opens the restored database to confirm it is a real, queryable SQLite file, not
// merely bytes that happened to pass their own checksum. Every temporary directory is removed
// before this function returns, success or failure: this command's job is proving the cycle works,
// not leaving a copy of the engagement's own data lying around afterward.
func runBackupRoundtrip(f backupFlags, out, errOut io.Writer) int {
	ctx := context.Background()

	master, err := loadBackupMasterIdentity(f.masterKeyPath)
	if err != nil {
		writef(errOut, "backup-roundtrip: %v\n", err)
		return 1
	}

	db, err := store.Open(f.dbPath)
	if err != nil {
		writef(errOut, "backup-roundtrip: %v\n", err)
		return 1
	}
	defer func() {
		if err := db.Close(); err != nil {
			writef(errOut, "backup-roundtrip: close database: %v\n", err)
		}
	}()
	st := store.New(db)

	workDir, err := os.MkdirTemp("", "peart-backup-roundtrip-*")
	if err != nil {
		writef(errOut, "backup-roundtrip: %v\n", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	artifactPath := filepath.Join(workDir, "backup.tar.gz")
	manifest, err := st.Backup(ctx, store.BackupOptions{
		EvidenceRoot: f.evidenceRoot, RenditionRoot: f.renditionRoot, MasterKeyPath: f.masterKeyPath,
		MasterIdentity: master, PeartVersion: version,
	}, artifactPath)
	if err != nil {
		writef(errOut, "backup-roundtrip: backup: %v\n", err)
		return 1
	}

	restoredDBPath := filepath.Join(workDir, "restored.db")
	if _, err := store.RestoreDatabase(ctx, artifactPath, restoredDBPath, master); err != nil {
		writef(errOut, "backup-roundtrip: restore database: %v\n", err)
		return 1
	}
	restoredDB, err := store.Open(restoredDBPath)
	if err != nil {
		writef(errOut, "backup-roundtrip: open restored database: %v\n", err)
		return 1
	}
	defer func() { _ = restoredDB.Close() }()
	var schemaVersionCount int
	row := restoredDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migration`)
	if err := row.Scan(&schemaVersionCount); err != nil {
		writef(errOut, "backup-roundtrip: query restored database: %v\n", err)
		return 1
	}

	if f.evidenceRoot != "" || f.renditionRoot != "" {
		restoredEvidenceRoot, restoredRenditionRoot := "", ""
		if f.evidenceRoot != "" {
			restoredEvidenceRoot = filepath.Join(workDir, "evidence")
		}
		if f.renditionRoot != "" {
			restoredRenditionRoot = filepath.Join(workDir, "renditions")
		}
		if _, err := store.RestoreFiles(ctx, artifactPath, restoredEvidenceRoot, restoredRenditionRoot, master); err != nil {
			writef(errOut, "backup-roundtrip: restore files: %v\n", err)
			return 1
		}
	}

	writef(out, "backup-roundtrip: OK, %d files verified, restored database has %d applied migration(s)\n",
		len(manifest.Files), schemaVersionCount)
	return 0
}
