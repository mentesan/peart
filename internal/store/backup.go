// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mentesan/peart/internal/crypto"
)

// backupDatabaseEntryName is the fixed path, inside every backup artifact, of the database dump.
// RestoreDatabase looks for exactly this name; Backup writes exactly this name.
const backupDatabaseEntryName = "db/peart.db"

// BackupFileEntry is one file's record in a BackupManifest: enough to find it inside the artifact
// and prove, on restore, that what came out is byte for byte what went in.
type BackupFileEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// BackupManifest is what docs/security.md section 8 asks the backup artifact to carry: schema
// version, PEART version, date, and a hash inventory of every file -- never the master key's own
// entry, which Backup refuses to include at all. It is itself stored inside the artifact, as the
// tar entry "manifest.json".
type BackupManifest struct {
	SchemaVersion string            `json:"schema_version"`
	PeartVersion  string            `json:"peart_version"`
	CreatedAt     string            `json:"created_at"`
	Files         []BackupFileEntry `json:"files"`
}

// BackupOptions configures Backup. EvidenceRoot and RenditionRoot may be left empty, if there is
// nothing to back up there yet; MasterKeyPath, if set, names the one file Backup will never write
// into the artifact even if it is found under one of the roots above. MasterIdentity is required: it
// is the recipient the artifact is encrypted to, loaded by the caller from MasterKeyPath (Backup
// itself never reads a key file, the same division of responsibility CreateEvidence and the rest of
// this package already use for every other encrypted-at-rest artifact).
type BackupOptions struct {
	EvidenceRoot   string
	RenditionRoot  string
	MasterKeyPath  string
	MasterIdentity *crypto.MasterIdentity
	PeartVersion   string
}

// Backup produces a single artifact at artifactPath: an age-encrypted, gzip-compressed tar
// containing a consistent snapshot of the database, every file under EvidenceRoot and
// RenditionRoot, and a manifest naming them all with a SHA-256 each. The database snapshot uses
// VACUUM INTO -- never a plain copy of the live file, which docs/security.md section 8 documents as
// producing silent corruption under WAL.
//
// The artifact is encrypted to opts.MasterIdentity's own recipient, unconditionally: this closes
// the gap docs/adr/0016 recorded and fulfils docs/adr/0008 and docs/security.md section 8's "tudo
// cifrado" for backups, task C-01. Only the installation's master identity can decrypt it back
// (RestoreDatabase, RestoreFiles) -- the same identity every other encrypted-at-rest artifact in
// this system is ultimately protected by, since a backup spans every engagement plus the database
// itself, and no narrower identity covers that. The master key file is still never part of the
// artifact regardless of encryption: see excludeMasterKey and TestBackupNeverIncludesMasterKey.
func (s *Store) Backup(ctx context.Context, opts BackupOptions, artifactPath string) (BackupManifest, error) {
	if opts.MasterIdentity == nil {
		return BackupManifest{}, errors.New("store: backup: opts.MasterIdentity is required")
	}
	tmpDBPath, cleanupTmpDB, err := vacuumIntoTempFile(ctx, s.db)
	if err != nil {
		return BackupManifest{}, fmt.Errorf("store: backup: %w", err)
	}
	defer cleanupTmpDB()

	schemaVersion, err := latestSchemaVersion(ctx, s.db)
	if err != nil {
		return BackupManifest{}, fmt.Errorf("store: backup: %w", err)
	}

	sources := []backupSource{{archivePath: backupDatabaseEntryName, diskPath: tmpDBPath}}
	if opts.EvidenceRoot != "" {
		found, err := collectBackupSources(opts.EvidenceRoot, "evidence")
		if err != nil {
			return BackupManifest{}, fmt.Errorf("store: backup: %w", err)
		}
		sources = append(sources, found...)
	}
	if opts.RenditionRoot != "" {
		found, err := collectBackupSources(opts.RenditionRoot, "renditions")
		if err != nil {
			return BackupManifest{}, fmt.Errorf("store: backup: %w", err)
		}
		sources = append(sources, found...)
	}
	sources = excludeMasterKey(sources, opts.MasterKeyPath)

	manifest := BackupManifest{
		SchemaVersion: schemaVersion,
		PeartVersion:  opts.PeartVersion,
		CreatedAt:     formatTime(time.Now().UTC()),
	}
	for _, src := range sources {
		sum, size, err := sha256File(src.diskPath)
		if err != nil {
			return BackupManifest{}, fmt.Errorf("store: backup: hash %s: %w", src.diskPath, err)
		}
		manifest.Files = append(manifest.Files, BackupFileEntry{Path: src.archivePath, SHA256: sum, Size: size})
	}

	if err := writeArtifact(artifactPath, manifest, sources, opts.MasterIdentity); err != nil {
		return BackupManifest{}, fmt.Errorf("store: backup: %w", err)
	}
	return manifest, nil
}

// vacuumIntoTempFile runs VACUUM INTO against a fresh temporary path -- VACUUM INTO refuses to
// write to a path that already exists, so the temp file this creates to reserve a name is removed
// again before VACUUM INTO runs -- and returns that path along with a cleanup function the caller
// must run once the snapshot has been fully read.
func vacuumIntoTempFile(ctx context.Context, db querier) (path string, cleanup func(), err error) {
	f, err := os.CreateTemp("", "peart-backup-*.db")
	if err != nil {
		return "", nil, fmt.Errorf("reserve temporary snapshot path: %w", err)
	}
	tmpPath := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", nil, fmt.Errorf("reserve temporary snapshot path: %w", err)
	}
	if err := os.Remove(tmpPath); err != nil {
		return "", nil, fmt.Errorf("reserve temporary snapshot path: %w", err)
	}

	cleanup = func() { _ = os.Remove(tmpPath) }

	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", tmpPath); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("vacuum into snapshot: %w", err)
	}
	return tmpPath, cleanup, nil
}

func latestSchemaVersion(ctx context.Context, db querier) (string, error) {
	var version string
	err := db.QueryRowContext(ctx, `SELECT version FROM schema_migration ORDER BY version DESC LIMIT 1`).Scan(&version)
	if err != nil {
		return "", fmt.Errorf("read schema version: %w", wrapNotFound(err))
	}
	return version, nil
}

type backupSource struct {
	archivePath string
	diskPath    string
}

// collectBackupSources walks root and returns one backupSource per regular file found, with
// archivePath set to archivePrefix joined with the file's path relative to root, always using "/"
// regardless of host OS, since the artifact format is not platform specific.
func collectBackupSources(root, archivePrefix string) ([]backupSource, error) {
	var found []backupSource
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		found = append(found, backupSource{
			archivePath: archivePrefix + "/" + filepath.ToSlash(rel),
			diskPath:    path,
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", root, err)
	}
	return found, nil
}

// excludeMasterKey returns sources with any entry whose diskPath names masterKeyPath removed.
// docs/adr/0008: "a chave mestra não pode estar no mesmo backup que os dados, e o comando de backup
// recusa incluí-la. Se estivesse, a cifragem seria teatro." In ordinary operation the master key
// lives outside both EvidenceRoot and RenditionRoot and this never matches anything; it exists as
// the check that makes that a guarantee instead of an assumption about directory layout nobody
// enforces. See TestBackupNeverIncludesMasterKey.
func excludeMasterKey(sources []backupSource, masterKeyPath string) []backupSource {
	if masterKeyPath == "" {
		return sources
	}
	clean := filepath.Clean(masterKeyPath)
	filtered := sources[:0:0]
	for _, src := range sources {
		if filepath.Clean(src.diskPath) == clean {
			continue
		}
		filtered = append(filtered, src)
	}
	return filtered
}

func sha256File(path string) (sum string, size int64, err error) {
	// G304 false positive: every caller of this file's own exported functions is reachable only
	// from `peart backup`/`restore`/`backup-roundtrip` (cmd/peart/backup.go's own CLI flags),
	// operator-invoked and never network-reachable.
	f, err := os.Open(path) //nolint:gosec
	if err != nil {
		return "", 0, err
	}
	defer func() {
		err = errors.Join(err, f.Close())
	}()

	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// writeArtifact writes manifest as the tar entry "manifest.json", first, followed by every source
// in order, through the chain file ← age(master.Recipient()) ← gzip ← tar. Manifest first, rather
// than last, is what lets RestoreDatabase and RestoreFiles verify each file's hash as it streams
// past in a single forward pass instead of buffering the whole artifact in memory or reading it
// twice. The age writer sits directly on out, and its own defer is registered directly after out's,
// so the close order at return time is exactly tar, then gzip, then age (writing the STREAM
// construction's own MAC), then the file -- age.Writer.Close must run after tar and gzip have
// finished writing everything they will ever write, and before the underlying file is closed.
func writeArtifact(artifactPath string, manifest BackupManifest, sources []backupSource, master *crypto.MasterIdentity) (err error) {
	// G304 false positive: see sha256File's own suppression above -- CLI-driven, operator-invoked.
	out, err := os.Create(artifactPath) //nolint:gosec
	if err != nil {
		return fmt.Errorf("create artifact: %w", err)
	}
	defer func() {
		err = errors.Join(err, out.Close())
	}()

	enc, err := crypto.EncryptWriter(out, master.Recipient())
	if err != nil {
		return fmt.Errorf("encrypt artifact: %w", err)
	}
	defer func() {
		err = errors.Join(err, enc.Close())
	}()

	gz := gzip.NewWriter(enc)
	defer func() {
		err = errors.Join(err, gz.Close())
	}()

	tw := tar.NewWriter(gz)
	defer func() {
		err = errors.Join(err, tw.Close())
	}()

	manifestJSON, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode manifest: %w", err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(manifestJSON))}); err != nil {
		return fmt.Errorf("write manifest header: %w", err)
	}
	if _, err := tw.Write(manifestJSON); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}

	for _, src := range sources {
		if err := addFileToTar(tw, src); err != nil {
			return fmt.Errorf("add %s: %w", src.archivePath, err)
		}
	}
	return nil
}

func addFileToTar(tw *tar.Writer, src backupSource) (err error) {
	f, err := os.Open(src.diskPath)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, f.Close())
	}()

	info, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: src.archivePath, Mode: 0o600, Size: info.Size()}); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

// RestoreDatabase extracts db/peart.db from artifactPath, verifies it against the artifact's own
// manifest, and writes it to destDBPath. It touches nothing else: restoring only the database must
// not require, or even look at, evidence or rendition files, per docs/security.md section 8 --
// "restaurar apenas o banco não pode quebrar o sistema" -- and a Finding whose evidence file the
// files backup never restored, or restored to a different path, is exactly the "arquivo ausente"
// condition Task 2.11's fsck already reports as a finding, not a crash.
//
// master must be the same installation identity the artifact was encrypted to (Backup's own
// opts.MasterIdentity); any other identity is refused by age's own authentication rather than
// producing garbage output, the same guarantee DecryptReader's doc comment describes.
func RestoreDatabase(ctx context.Context, artifactPath, destDBPath string, master *crypto.MasterIdentity) (BackupManifest, error) {
	manifest, tr, closeArtifact, err := openArtifactAfterManifest(artifactPath, master)
	if err != nil {
		return BackupManifest{}, fmt.Errorf("store: restore database: %w", err)
	}
	defer func() {
		_ = closeArtifact()
	}()

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return BackupManifest{}, fmt.Errorf("store: restore database: artifact has no %s entry", backupDatabaseEntryName)
		}
		if err != nil {
			return BackupManifest{}, fmt.Errorf("store: restore database: %w", err)
		}
		if hdr.Name != backupDatabaseEntryName {
			continue
		}
		if err := verifyEntryType(hdr); err != nil {
			return BackupManifest{}, fmt.Errorf("store: restore database: %w", err)
		}

		entry, ok := manifestEntry(manifest, hdr.Name)
		if !ok {
			return BackupManifest{}, fmt.Errorf("store: restore database: manifest has no entry for %s", hdr.Name)
		}
		if err := extractVerified(tr, destDBPath, entry); err != nil {
			return BackupManifest{}, fmt.Errorf("store: restore database: %w", err)
		}
		return manifest, nil
	}
}

// RestoreFiles extracts every entry under "evidence/" and "renditions/" from artifactPath into
// evidenceRoot and renditionRoot respectively, verifying each against the manifest. Either root may
// be empty to skip that half; the database entry is always skipped here regardless, since
// restoring it is RestoreDatabase's job, run separately, matching docs/security.md section 8's
// "restore é separado para banco e para arquivos, conforme requisito."
//
// master must be the same installation identity the artifact was encrypted to; see RestoreDatabase's
// own doc comment.
func RestoreFiles(ctx context.Context, artifactPath, evidenceRoot, renditionRoot string, master *crypto.MasterIdentity) (BackupManifest, error) {
	manifest, tr, closeArtifact, err := openArtifactAfterManifest(artifactPath, master)
	if err != nil {
		return BackupManifest{}, fmt.Errorf("store: restore files: %w", err)
	}
	defer func() {
		_ = closeArtifact()
	}()

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return BackupManifest{}, fmt.Errorf("store: restore files: %w", err)
		}

		root, rel, ok := restoreDestination(hdr.Name, evidenceRoot, renditionRoot)
		if !ok {
			continue
		}
		if err := verifyEntryType(hdr); err != nil {
			return BackupManifest{}, fmt.Errorf("store: restore files: %w", err)
		}
		destPath, err := containedPath(root, filepath.FromSlash(rel))
		if err != nil {
			return BackupManifest{}, fmt.Errorf("store: restore files: %w", err)
		}
		entry, ok := manifestEntry(manifest, hdr.Name)
		if !ok {
			return BackupManifest{}, fmt.Errorf("store: restore files: manifest has no entry for %s", hdr.Name)
		}
		if err := extractVerified(tr, destPath, entry); err != nil {
			return BackupManifest{}, fmt.Errorf("store: restore files: %w", err)
		}
	}
	return manifest, nil
}

// verifyEntryType refuses any tar entry whose type is not a plain file. Backup's own writeArtifact
// (through addFileToTar, and the manifest.json header right above it) never sets Typeflag at all,
// which archive/tar normalises to TypeReg on read-back; collectBackupSources walks only regular
// files, skipping every directory it finds rather than emitting an entry for it. A real artifact this
// package ever wrote therefore has no entry of any other type, so restore has nothing legitimate to
// lose by refusing the rest outright -- most pointedly TypeSymlink and TypeLink, invariant 19's own
// reason for existing: a symlink entry is exactly the vector the full form of Zip Slip uses to escape
// a check that only looks at the write behind a plain file, by pointing a link at something outside
// the destination root and then writing "through" it under a later entry's name.
func verifyEntryType(hdr *tar.Header) error {
	if hdr.Typeflag != tar.TypeReg {
		return fmt.Errorf("entry %q has unexpected type %q, refusing to extract", hdr.Name, hdr.Typeflag)
	}
	return nil
}

// containedPath resolves name -- a tar entry's own path, or the tail of one after a fixed prefix like
// "evidence/" has been stripped -- against root, and refuses any result that would not land inside
// it: an absolute name, or one whose ".." segments walk past root once filepath.Clean (inside Join)
// resolves them. name is never trusted: it comes from inside the artifact itself, which restore's own
// caller could be handing this process from anywhere -- another environment, a client, shared
// storage -- not only from this installation's own Backup. See invariant 19.
func containedPath(root, name string) (string, error) {
	if filepath.IsAbs(name) {
		return "", fmt.Errorf("entry %q is an absolute path", name)
	}
	cleanRoot := filepath.Clean(root)
	dest := filepath.Join(cleanRoot, name)
	if dest != cleanRoot && !strings.HasPrefix(dest, cleanRoot+string(os.PathSeparator)) {
		return "", fmt.Errorf("entry %q escapes destination root %q", name, root)
	}
	return dest, nil
}

// restoreDestination reports which root archiveName belongs under, and its path relative to that
// root, or ok = false for an entry RestoreFiles does not handle (the database, or an unrecognised
// prefix in some future artifact version). An empty root string means "skip this half of the
// restore", which is how RestoreFiles honours a caller passing "" for evidenceRoot or
// renditionRoot.
func restoreDestination(archiveName, evidenceRoot, renditionRoot string) (root, rel string, ok bool) {
	switch {
	case strings.HasPrefix(archiveName, "evidence/"):
		if evidenceRoot == "" {
			return "", "", false
		}
		return evidenceRoot, strings.TrimPrefix(archiveName, "evidence/"), true
	case strings.HasPrefix(archiveName, "renditions/"):
		if renditionRoot == "" {
			return "", "", false
		}
		return renditionRoot, strings.TrimPrefix(archiveName, "renditions/"), true
	default:
		return "", "", false
	}
}

func manifestEntry(manifest BackupManifest, path string) (BackupFileEntry, bool) {
	for _, f := range manifest.Files {
		if f.Path == path {
			return f, true
		}
	}
	return BackupFileEntry{}, false
}

// openArtifactAfterManifest opens artifactPath, decrypts it against master (the file → age → gzip →
// tar chain Backup's own writeArtifact produces, in reverse), and reads exactly its first tar entry,
// which Backup always writes as manifest.json. The returned *tar.Reader is positioned right after
// it, ready for a single forward pass over the remaining entries; the returned close function
// releases the gzip and file handles once the caller is done with that pass. A wrong master fails
// here, at age.Decrypt, before a single manifest byte is trusted -- see DecryptReader's own doc
// comment for the authentication guarantee that makes that true rather than merely likely.
func openArtifactAfterManifest(artifactPath string, master *crypto.MasterIdentity) (BackupManifest, *tar.Reader, func() error, error) {
	// G304 false positive: see sha256File's own suppression above -- CLI-driven, operator-invoked.
	f, err := os.Open(artifactPath) //nolint:gosec
	if err != nil {
		return BackupManifest{}, nil, nil, err
	}
	plaintext, err := crypto.DecryptReader(master, f)
	if err != nil {
		return BackupManifest{}, nil, nil, errors.Join(fmt.Errorf("decrypt artifact: %w", err), f.Close())
	}
	gz, err := gzip.NewReader(plaintext)
	if err != nil {
		return BackupManifest{}, nil, nil, errors.Join(fmt.Errorf("open artifact: %w", err), f.Close())
	}
	closeFn := func() error { return errors.Join(gz.Close(), f.Close()) }

	tr := tar.NewReader(gz)
	hdr, err := tr.Next()
	if err != nil {
		return BackupManifest{}, nil, nil, errors.Join(fmt.Errorf("read manifest entry: %w", err), closeFn())
	}
	if hdr.Name != "manifest.json" {
		return BackupManifest{}, nil, nil, errors.Join(
			fmt.Errorf("artifact's first entry is %q, want manifest.json", hdr.Name), closeFn())
	}
	var manifest BackupManifest
	if err := json.NewDecoder(tr).Decode(&manifest); err != nil {
		return BackupManifest{}, nil, nil, errors.Join(fmt.Errorf("decode manifest: %w", err), closeFn())
	}
	return manifest, tr, closeFn, nil
}

// extractVerified copies r to destPath, creating its parent directory, and confirms the bytes
// written hash to expected.SHA256. destPath is left in place either way: a partially written file
// that failed verification is evidence, in the "excluir o reteste mais recente" sense of the word
// this codebase already uses elsewhere, not something to clean up and hide.
//
// destPath is trusted here, not re-validated: RestoreFiles builds it through containedPath before
// ever calling this, and RestoreDatabase's own destDBPath is the caller's fixed local path, never
// derived from anything inside the artifact. See invariant 19 -- task RESTORE-TAR-TRAVERSAL closed
// the gap task SECURITY-MAKE-CHECK's own gosec triage had flagged and deliberately left open here.
func extractVerified(r io.Reader, destPath string, expected BackupFileEntry) (err error) {
	if err := os.MkdirAll(filepath.Dir(destPath), privateDirMode); err != nil {
		return fmt.Errorf("create destination directory: %w", err)
	}
	// G304 false positive: destPath is contained within its restore root by containedPath (or is
	// RestoreDatabase's own CLI-driven, operator-invoked path) before this is ever called -- see
	// this function's own doc comment above.
	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, privateFileMode) //nolint:gosec
	if err != nil {
		return fmt.Errorf("create %s: %w", destPath, err)
	}
	defer func() {
		err = errors.Join(err, out.Close())
	}()

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), r); err != nil {
		return fmt.Errorf("write %s: %w", destPath, err)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if sum != expected.SHA256 {
		return fmt.Errorf("hash mismatch restoring %s: got %s, manifest says %s", expected.Path, sum, expected.SHA256)
	}
	return nil
}
