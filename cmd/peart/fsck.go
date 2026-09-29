// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/mentesan/peart/internal/config"
	"github.com/mentesan/peart/internal/store"
)

// cmdFsck parses the fsck subcommand's flags, opens the database, and runs runFsck against it.
// Flag parsing and process-level concerns (opening the real database file, writing to the real
// stderr) live here so runFsck itself stays a plain function of its inputs, testable without a
// subprocess.
func cmdFsck(args []string) int {
	fs := flag.NewFlagSet("fsck", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (overrides db_path read from -config)")
	configPath := fs.String("config", "", "path to config.yaml to read db_path and evidence_root from -- the same file `peart serve` reads")
	evidenceRoot := fs.String("evidence-root", "",
		"directory evidence.storage_path is relative to; evidence file checks are skipped if empty (overrides evidence_root read from -config)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	resolvedDBPath, err := resolveDBPath(*dbPath, *configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fsck: %v\n", err)
		return 2
	}
	resolvedEvidenceRoot := *evidenceRoot
	if resolvedEvidenceRoot == "" && *configPath != "" {
		cfg, err := config.Load(*configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "fsck: %v\n", err)
			return 2
		}
		resolvedEvidenceRoot = cfg.EvidenceRoot
	}

	db, err := store.Open(resolvedDBPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fsck: %v\n", err)
		return 2
	}
	defer func() {
		if err := db.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "fsck: close database: %v\n", err)
		}
	}()

	return runFsck(context.Background(), store.New(db), resolvedEvidenceRoot, os.Stdout)
}

// runFsck runs every integrity check docs/security.md section 8 and ADR 0013 ask for and writes a
// human-readable report to out, one problem per line, naming only identifiers, paths and enum
// values -- never a content field. It returns the process exit code: 0 clean, 1 if it found any
// problem, 2 if a check itself could not run (a database error, not a database inconsistency).
//
// Recomputing verification_status here and comparing it to what is stored, without writing, is the
// reason this command exists at all: ADR 0013 accepts storing a derived column instead of
// computing it on every read, on the condition that this comparison exists as the safety net for
// when the two drift apart.
func runFsck(ctx context.Context, s *store.Store, evidenceRoot string, out io.Writer) int {
	var problems []string

	if evidenceRoot == "" {
		writeln(out, "fsck: -evidence-root not set, skipping evidence file checks")
	} else {
		files, err := s.ListEvidenceFiles(ctx)
		if err != nil {
			writef(out, "fsck: %v\n", err)
			return 2
		}
		for _, f := range files {
			problems = append(problems, checkEvidenceFile(evidenceRoot, f)...)
		}
	}

	stale, err := s.ListStaleRenditions(ctx)
	if err != nil {
		writef(out, "fsck: %v\n", err)
		return 2
	}
	for _, r := range stale {
		problems = append(problems, fmt.Sprintf(
			"rendition %s (evidence %s, engagement %s): stale, the annotation changed since this rendition was generated",
			r.RenditionID, r.EvidenceID, r.EngagementID))
	}

	divergences, err := s.ListVerificationStatusDivergence(ctx)
	if err != nil {
		writef(out, "fsck: %v\n", err)
		return 2
	}
	for _, d := range divergences {
		problems = append(problems, fmt.Sprintf(
			"finding %s: verification_status is stored as %q, recomputed from retest history as %q",
			d.DisplayID, d.Stored, d.Recomputed))
	}

	for _, p := range problems {
		writeln(out, p)
	}
	if len(problems) == 0 {
		writeln(out, "fsck: no problems found")
		return 0
	}
	writef(out, "fsck: %d problem(s) found\n", len(problems))
	return 1
}

// writeln and writef write to out and discard any write error. out is either the process's own
// stdout or, in tests, an in-memory buffer; there is no recovery this command could attempt for a
// failed write to either one, and a diagnostic tool that aborts mid-report because its own output
// stream misbehaved would hide whatever it had already found. Every write is one line, so a
// failure here does not risk a torn or ambiguous report, only a dropped line.
func writeln(out io.Writer, s string) {
	_, _ = fmt.Fprintln(out, s)
}

func writef(out io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(out, format, args...)
}

// checkEvidenceFile checks one evidence row against the file evidenceRoot/f.StoragePath actually
// on disk: that it exists, and that its bytes hash to f.SHA256. That hash covers the bytes as
// stored -- ciphertext, for evidence encrypted at rest -- not necessarily the plaintext: no
// decryption capability exists yet in this codebase (internal/crypto is still unwritten), and a
// storage-integrity check should hold for enc_scheme = 'none' too, so this deliberately checks
// only what is actually sitting on disk, not what it decrypts to.
func checkEvidenceFile(evidenceRoot string, f store.EvidenceFile) []string {
	full := filepath.Join(evidenceRoot, f.StoragePath)

	info, err := os.Stat(full)
	if os.IsNotExist(err) {
		return []string{fmt.Sprintf("evidence %s (engagement %s): file missing: %s", f.ID, f.EngagementID, f.StoragePath)}
	}
	if err != nil {
		return []string{fmt.Sprintf("evidence %s (engagement %s): %v", f.ID, f.EngagementID, err)}
	}
	if info.IsDir() {
		return []string{fmt.Sprintf("evidence %s (engagement %s): storage path is a directory, not a file: %s", f.ID, f.EngagementID, f.StoragePath)}
	}

	sum, err := sha256File(full)
	if err != nil {
		return []string{fmt.Sprintf("evidence %s (engagement %s): %v", f.ID, f.EngagementID, err)}
	}
	if sum != f.SHA256 {
		return []string{fmt.Sprintf("evidence %s (engagement %s): hash mismatch: file on disk hashes to %s, database has %s", f.ID, f.EngagementID, sum, f.SHA256)}
	}
	return nil
}

func sha256File(path string) (sum string, err error) {
	// G304 false positive: path is filepath.Join(evidenceRoot, f.StoragePath) -- evidenceRoot the
	// -evidence-root CLI flag, f.StoragePath a server-generated engagementID+"/"+ULID this codebase
	// never builds from a client-supplied filename (internal/store/evidence.go's own doc comment).
	file, err := os.Open(path) //nolint:gosec
	if err != nil {
		return "", err
	}
	defer func() {
		err = errors.Join(err, file.Close())
	}()

	h := sha256.New()
	if _, copyErr := io.Copy(h, file); copyErr != nil {
		return "", copyErr
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
