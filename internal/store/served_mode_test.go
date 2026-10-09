// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// withKnownUmask pins the process umask for the duration of a test and puts it back.
//
// Without it these tests assert the developer's umask as much as the code: 0027 or 0077 strips
// exactly the group bit they are about, so the same tree would be green on one machine and red on
// another for a reason having nothing to do with the code. 0022 is what systemd gives a unit that
// sets no UMask of its own, and none of this product's units does, so it is also what production
// gets.
//
// The umask is per process and these tests do not run in parallel; the restore is deferred so a
// failure does not leak it into the rest of the package.
func withKnownUmask(t *testing.T) {
	t.Helper()
	old := syscall.Umask(0o022)
	t.Cleanup(func() { syscall.Umask(old) })
}

// assertMode compares what the filesystem reports against a mode spelled out here.
//
// Spelled out, and never servedFileMode or servedDirMode, which is the whole difference between a
// test and a tautology: comparing against the constant the code uses asserts "the file has the mode
// the constant says", which holds for every value the constant could take. Written that way first,
// it passed with both constants put back to 0600 and 0700 -- the exact defect it exists to catch.
//
// The directory is checked at 0750 and not 2750 on purpose: the setgid bit belongs to the root the
// operator creates, and what a subdirectory inherits from it is the group, not the bit. See
// servedDirMode's own comment for the measurement.
//
// Never "can this open the file": everything in this suite runs as one user, and that user reads
// its own 0600 file perfectly well. A test written that way would have been green for the whole
// life of the defect, which is precisely why nothing caught it.
//
// The comparison keeps setuid, setgid and sticky rather than using fs.FileMode.Perm(), which drops
// exactly the bit that keeps the group on everything created inside a directory afterwards.
func assertMode(t *testing.T, path string, want fs.FileMode, what string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s (%s): %v", path, what, err)
	}
	got := info.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
	if got != want {
		t.Errorf("%s is %04o, want %04o. The portal runs as another user: without the group bit it"+
			" cannot read what this product puts it in charge of serving",
			what, permBits(got), permBits(want))
	}
}

// permBits renders a mode the way chmod states it, so a failure reads as 0600 against 0640 rather
// than as Go's own "-rw-------" spelling.
func permBits(m fs.FileMode) uint32 {
	bits := uint32(m.Perm())
	for flag, bit := range map[fs.FileMode]uint32{
		fs.ModeSetgid: 0o2000, fs.ModeSetuid: 0o4000, fs.ModeSticky: 0o1000,
	} {
		if m&flag != 0 {
			bits |= bit
		}
	}
	return bits
}

// TestAGeneratedReportIsBornReadableByTheGroupThatServesIt is criterion 2. A generated report is one
// of the two things the portal reads from disk, and it answered 500 on a real installation: the
// query found the row and the os.ReadFile after it could not open the file.
func TestAGeneratedReportIsBornReadableByTheGroupThatServesIt(t *testing.T) {
	withKnownUmask(t)
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	root := t.TempDir()
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("%PDF-1.4 pretend"), nil, root); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	path := filepath.Join(root, e.ID, r.ID)
	assertMode(t, path, 0o640, "the generated report file")
	assertMode(t, filepath.Dir(path), 0o750, "the directory holding it")
}

// TestARenditionIsBornReadableByTheGroupThatServesIt is criterion 1, driven through the real path:
// evidence uploaded and encrypted, then GenerateRenditions, which is what publishing calls.
//
// This is the failure the installation reported as broken images on the portal: the rendition is the
// only form of evidence the client ever sees (invariant 7), and the portal could not open it.
func TestARenditionIsBornReadableByTheGroupThatServesIt(t *testing.T) {
	withKnownUmask(t)
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()

	if _, err := s.CreateEvidence(
		ctx, e.ID, f.ID, mustIngestPNG(t, 20, 15), "screenshot.png", "", nil, master, evidenceRoot,
	); err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	// A real revision row: evidence_rendition references it, so a made-up id fails the foreign key
	// before the file is ever written.
	revID := mustInsertRevisionFor(t, s, f.ID)
	if err := s.GenerateRenditions(ctx, e.ID, f.ID, revID, master, evidenceRoot, renditionRoot); err != nil {
		t.Fatalf("GenerateRenditions: %v", err)
	}

	path := onlyFileUnder(t, renditionRoot)
	assertMode(t, path, 0o640, "the rendition file")
	assertMode(t, filepath.Dir(path), 0o750, "the directory holding it")
}

// onlyFileUnder finds the single file a root holds, and fails if there is not exactly one. The
// rendition's name is a server-generated ULID, so the test cannot spell the path; insisting on
// exactly one is what keeps it from silently measuring whichever file it found first.
func onlyFileUnder(t *testing.T, root string) string {
	t.Helper()
	var found []string
	if err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			found = append(found, p)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	if len(found) != 1 {
		t.Fatalf("expected exactly one file under %s, found %d: %v", root, len(found), found)
	}
	return found[0]
}

// TestOriginalEvidenceStaysClosedToTheGroup is criterion 3, and it is what separates this task from
// loosening whatever was in the way. The portal is never handed the evidence root at all
// (cmd/peart-portal/serve.go), and original evidence is the material the client must not reach:
// invariant 7 of CLAUDE.md. If a later edit reaches for the same constants here, this fails.
func TestOriginalEvidenceStaysClosedToTheGroup(t *testing.T) {
	withKnownUmask(t)
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()

	if _, err := s.CreateEvidence(
		ctx, e.ID, f.ID, mustIngestPNG(t, 8, 8), "screenshot.png", "", nil, master, root,
	); err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	path := onlyFileUnder(t, root)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat the evidence file: %v", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Errorf("the original evidence file is %04o: it is readable beyond its owner, and it is the"+
			" one thing the portal must never reach", permBits(info.Mode()))
	}
	// The exact mode as well, and not only the absence of group and other bits, because the two say
	// different things and docs/security-verification.md's line claims both. 0700 on a file keeps
	// group and other closed and so satisfies the check above, while carrying the execute bit the
	// property says is not there; 0500 on the directory satisfies it while dropping write.
	//
	// Spelled out here rather than read from the constants internal/store/evidence.go uses, for the
	// reason assertMode's own comment gives: comparing against the value the code chose asserts "the
	// mode is whatever the code says", which holds for every value the code could choose.
	if got := permBits(info.Mode()); got != 0o600 {
		t.Errorf("the original evidence file is %04o, want exactly 0600. Invariant 7 of CLAUDE.md is"+
			" that original evidence is not readable by the group, and 0600 is that invariant's shape on"+
			" disk; anything else here, the execute bit above all, is a deliberate change that belongs"+
			" in this assertion too", got)
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat the evidence directory: %v", err)
	}
	if dir.Mode().Perm()&0o077 != 0 {
		t.Errorf("the original evidence directory is %04o, want it closed to everyone but its owner",
			permBits(dir.Mode()))
	}
	if got := permBits(dir.Mode()); got != 0o700 {
		t.Errorf("the original evidence directory is %04o, want exactly 0700. The owner needs all"+
			" three bits to create and read back inside it, and nobody else needs any; a mode that"+
			" merely happens to close the group is not the same claim", got)
	}
}

// mustInsertRevisionFor gives a finding one revision row, which is the least this task needs: a
// rendition references the revision it was generated for.
func mustInsertRevisionFor(t *testing.T, s *Store, findingID string) string {
	t.Helper()
	id := "rev-served-mode"
	if _, err := s.db.ExecContext(context.Background(), `
		INSERT INTO finding_revision (id, finding_id, number, snapshot, content_hash, note, created_at)
		VALUES (?, ?, 1, '{}', ?, '', ?)`,
		id, findingID, id+"-hash", formatTime(time.Now().UTC()),
	); err != nil {
		t.Fatalf("insert finding revision: %v", err)
	}
	return id
}

// mustReleaseReportInto is the shared setup for the two signature tests below: a released
// generated_report whose generated PDF was finalized under the root the caller names.
//
// report_signature_test.go's own mustReleaseGeneratedReport finalizes into a root it picks itself,
// which these two cannot use: one of them is about the import receiving a root where the engagement
// directory does not exist yet, and that claim only means something when the test decides both
// roots.
func mustReleaseReportInto(
	t *testing.T, ctx context.Context, s *Store, root string,
) (Engagement, GeneratedReport) {
	t.Helper()
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("%PDF-1.4 generated"), nil, root); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := "releaser-" + r.ID
	insertRawUser(t, s, releaser)
	released, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, "")
	if err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}
	return e, released
}

// mustImportSignature runs the import with the metadata these tests do not care about, so what each
// one shows is the root it passes and the mode it then measures.
func mustImportSignature(
	t *testing.T, ctx context.Context, s *Store, engagementID, reportID, root string,
) GeneratedReportSignature {
	t.Helper()
	importer := "importer-" + reportID
	insertRawUser(t, s, importer)
	sig, err := s.ImportGeneratedReportSignature(
		ctx, engagementID, reportID, []byte("%PDF-1.4 pretend signed bytes"),
		"ICP-Brasil / DocuSign", "2026-10-01T12:00:00Z", "ref-signed-mode", &importer, root)
	if err != nil {
		t.Fatalf("ImportGeneratedReportSignature: %v", err)
	}
	return sig
}

// TestASignedArtefactIsBornReadableByTheGroupThatServesIt is criterion 1, driven through the real
// path: the report created, finalized, released, and only then the signature imported, because
// ImportGeneratedReportSignature refuses every other order (ErrReportNotReleased).
//
// The signed artefact is the third thing the portal serves from disk and the one
// WHAT-THE-PORTAL-SERVES-THE-PORTAL-CAN-READ left behind. It is worse than the generated report's
// own 500 was: GetReportContent prefers the signature path whenever a row exists, so an
// installation with separate users got the badge saying the document is signed next to a download
// that could never answer.
//
// The import gets the same root the finalisation used, so the directory is already there and the
// only mode this test can be measuring is the file's own.
func TestASignedArtefactIsBornReadableByTheGroupThatServesIt(t *testing.T) {
	withKnownUmask(t)
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	root := t.TempDir()
	e, r := mustReleaseReportInto(t, ctx, s, root)

	sig := mustImportSignature(t, ctx, s, e.ID, r.ID, root)

	assertMode(t, signatureFilePath(root, sig.StoragePath), 0o640, "the signed artefact file")
}

// TestTheSignedArtefactsDirectoryIsBornTraversableByThatGroup is criterion 2.
//
// The import gets a root the finalisation never touched, which is the point: with the report's own
// root reused, the engagement directory already exists and MkdirAll returns without creating
// anything, so the mode asserted would be FinalizeGeneratedReport's work and this function could ask
// for anything at all and stay green. An import root of its own is the only way the directory under
// test is the one ImportGeneratedReportSignature made.
//
// 0750 and not 2750 for the reason servedDirMode's own comment measures: the setgid bit belongs to
// the root the operator creates, and what a child inherits from it is the group, not the bit.
func TestTheSignedArtefactsDirectoryIsBornTraversableByThatGroup(t *testing.T) {
	withKnownUmask(t)
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	reportRoot, signatureRoot := t.TempDir(), t.TempDir()
	e, r := mustReleaseReportInto(t, ctx, s, reportRoot)
	if _, err := os.Stat(filepath.Join(signatureRoot, e.ID)); !os.IsNotExist(err) {
		t.Fatalf("the signature root already holds the engagement directory: stat err = %v, want not exist", err)
	}

	sig := mustImportSignature(t, ctx, s, e.ID, r.ID, signatureRoot)

	path := signatureFilePath(signatureRoot, sig.StoragePath)
	assertMode(t, filepath.Dir(path), 0o750, "the directory holding the signed artefact")
}
