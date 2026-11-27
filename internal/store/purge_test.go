// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

func insertRawEvidenceRendition(t *testing.T, s *Store, id, evidenceID, storagePath string) {
	t.Helper()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO evidence_rendition (id, evidence_id, storage_path, size_bytes, sha256, shapes_hash, created_at)
		VALUES (?, ?, ?, 10, ?, ?, ?)`,
		id, evidenceID, storagePath, id, id, now,
	)
	if err != nil {
		t.Fatalf("insert raw evidence rendition %s: %v", id, err)
	}
}

func insertRawGeneratedReport(t *testing.T, s *Store, id, engagementID, storagePath string) {
	t.Helper()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO generated_report (id, engagement_id, profile_name, format, locale, storage_path, size_bytes, sha256, generated_at)
		VALUES (?, ?, 'default', 'pdf', 'en', ?, 10, ?, ?)`,
		id, engagementID, storagePath, id, now,
	)
	if err != nil {
		t.Fatalf("insert raw generated report %s: %v", id, err)
	}
}

// insertRawGeneratedReportRevision links a generated report to a finding revision:
// generated_report_revision.revision_id references finding_revision with ON DELETE RESTRICT,
// exactly the constraint TestPurgeEngagementDeletesThroughGeneratedReportRevisionRestrict exists to
// prove PurgeEngagement's single DELETE FROM engagement does not get blocked by.
func insertRawGeneratedReportRevision(t *testing.T, s *Store, reportID, revisionID string) {
	t.Helper()
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO generated_report_revision (report_id, revision_id) VALUES (?, ?)`,
		reportID, revisionID,
	)
	if err != nil {
		t.Fatalf("insert raw generated report revision (%s, %s): %v", reportID, revisionID, err)
	}
}

func assertTableEmpty(ctx context.Context, t *testing.T, s *Store, label, query string) {
	t.Helper()
	var count int
	if err := s.db.QueryRowContext(ctx, query).Scan(&count); err != nil {
		t.Fatalf("count %s: %v", label, err)
	}
	if count != 0 {
		t.Errorf("table %s has %d rows after purge, want 0", label, count)
	}
}

// TestPurgeEngagementRemovesAllDataDeletesFilesAndKeepsAuditRecord is task 3.7's required test in
// one pass: it builds a full content tree, including a generated report referencing a published
// finding revision -- the case
// TestPurgeEngagementDeletesThroughGeneratedReportRevisionRestrict isolates on its own -- calls
// PurgeEngagement, and then checks that no query returns the engagement's data, that every file was
// removed from disk, and that the purge's own audit event is still there.
func TestPurgeEngagementRemovesAllDataDeletesFilesAndKeepsAuditRecord(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	pub, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}

	_, testCaseIDs := mustSetUpCategory(t, s, 1)
	if _, err := s.SetCoverage(ctx, e.ID, a.ID, testCaseIDs[0], CoverageInput{Status: domain.CoverageTestedNoFinding}, nil); err != nil {
		t.Fatalf("SetCoverage: %v", err)
	}
	if _, err := s.CreateRetest(ctx, e.ID, f.ID, RetestInput{PerformedOn: "2026-01-01", Result: domain.RetestEffective}); err != nil {
		t.Fatalf("CreateRetest: %v", err)
	}

	root := t.TempDir()
	evidenceRoot := filepath.Join(root, "evidence")
	renditionRoot := filepath.Join(root, "renditions")
	reportRoot := filepath.Join(root, "reports")

	insertRawEvidence(t, s, "ev1", e.ID, f.ID, "ev1.png", "ev1hash")
	writeFile(t, filepath.Join(evidenceRoot, "ev1.png"), []byte("evidence bytes"))
	insertRawEvidenceRendition(t, s, "rd1", "ev1", "rd1.png")
	writeFile(t, filepath.Join(renditionRoot, "rd1.png"), []byte("rendition bytes"))
	insertRawGeneratedReport(t, s, "rep1", e.ID, "rep1.pdf")
	writeFile(t, filepath.Join(reportRoot, "rep1.pdf"), []byte("report bytes"))
	insertRawGeneratedReportRevision(t, s, "rep1", pub.Revision.ID)

	opts := PurgeOptions{EvidenceRoot: evidenceRoot, RenditionRoot: renditionRoot, ReportRoot: reportRoot}
	result, err := s.PurgeEngagement(ctx, e.ID, e.Code, "admin1", opts)
	if err != nil {
		t.Fatalf("PurgeEngagement: %v", err)
	}
	if result.FindingCount != 1 {
		t.Errorf("FindingCount = %d, want 1", result.FindingCount)
	}
	if result.EvidenceCount != 1 {
		t.Errorf("EvidenceCount = %d, want 1", result.EvidenceCount)
	}
	if result.FilesRemoved != 3 {
		t.Errorf("FilesRemoved = %d, want 3", result.FilesRemoved)
	}
	if len(result.FileErrors) != 0 {
		t.Errorf("FileErrors = %v, want none", result.FileErrors)
	}

	// No query returns the engagement's data.
	if _, err := s.GetEngagement(ctx, e.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetEngagement after purge: err = %v, want ErrNotFound", err)
	}
	if _, err := s.GetAsset(ctx, e.ID, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetAsset after purge: err = %v, want ErrNotFound", err)
	}
	if _, err := s.GetFinding(ctx, e.ID, f.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetFinding after purge: err = %v, want ErrNotFound", err)
	}
	assertTableEmpty(ctx, t, s, "finding", `SELECT COUNT(*) FROM finding`)
	assertTableEmpty(ctx, t, s, "coverage", `SELECT COUNT(*) FROM coverage`)
	assertTableEmpty(ctx, t, s, "retest", `SELECT COUNT(*) FROM retest`)
	assertTableEmpty(ctx, t, s, "evidence", `SELECT COUNT(*) FROM evidence`)
	assertTableEmpty(ctx, t, s, "evidence_rendition", `SELECT COUNT(*) FROM evidence_rendition`)
	assertTableEmpty(ctx, t, s, "generated_report", `SELECT COUNT(*) FROM generated_report`)
	assertTableEmpty(ctx, t, s, "generated_report_revision", `SELECT COUNT(*) FROM generated_report_revision`)

	// The client itself is untouched: purge removes the engagement's content, not the client it
	// belonged to.
	if _, err := s.GetClient(ctx, c.ID); err != nil {
		t.Errorf("GetClient after purge: %v, want the client to survive", err)
	}

	// The files are gone from disk.
	for _, path := range []string{
		filepath.Join(evidenceRoot, "ev1.png"),
		filepath.Join(renditionRoot, "rd1.png"),
		filepath.Join(reportRoot, "rep1.pdf"),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("file %s still exists after purge (stat err = %v)", path, err)
		}
	}

	// The purge's own audit record survives.
	events, err := s.ListAuditEvents(ctx, AuditEventFilter{EngagementID: e.ID}, "", 1000)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	var found bool
	for _, ev := range events {
		if ev.ID == result.AuditEventID {
			found = true
			if ev.Action != "engagement.purged" {
				t.Errorf("audit event action = %q, want %q", ev.Action, "engagement.purged")
			}
			if ev.EngagementCode == nil || *ev.EngagementCode != e.Code {
				t.Errorf("audit event engagement_code = %v, want %q", ev.EngagementCode, e.Code)
			}
			if ev.ClientID == nil || *ev.ClientID != c.ID {
				t.Errorf("audit event client_id = %v, want %q", ev.ClientID, c.ID)
			}
		}
	}
	if !found {
		t.Fatal("the purge's own audit event is not in ListAuditEvents, want it to survive the purge")
	}
}

// TestPurgeEngagementDeletesThroughGeneratedReportRevisionRestrict verifies empirically, rather
// than assuming from docs/data-model.md section 7's already-verified account of a different
// circular reference, that generated_report_revision.revision_id (ON DELETE RESTRICT against
// finding_revision) does not block PurgeEngagement's single DELETE FROM engagement, because
// generated_report_revision is itself being cascaded away, through engagement -> generated_report,
// in the very same delete.
func TestPurgeEngagementDeletesThroughGeneratedReportRevisionRestrict(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	pub, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	insertRawGeneratedReport(t, s, "rep1", e.ID, "rep1.pdf")
	insertRawGeneratedReportRevision(t, s, "rep1", pub.Revision.ID)

	if _, err := s.PurgeEngagement(ctx, e.ID, e.Code, "admin1", PurgeOptions{}); err != nil {
		t.Fatalf("PurgeEngagement: %v", err)
	}
}

// TestPurgeEngagementLeavesNoRowCarryingTheEngagementKey is the assertion PurgeEngagement's own
// account of data_key_enc had been going without. Cryptographic destruction is the strongest thing
// docs/security.md section 10 claims of the purge, and it is the one claim every other assertion in
// this file would still hold under: a purge that committed while leaving the wrapped key on a
// surviving row empties no table and fails no lookup here.
//
// The key is provisioned lazily, on the first CreateEvidence, so the test earns its precondition
// before asserting the postcondition: it reads the wrapped key out of the row while the engagement
// still exists, and only then purges. Both questions are then asked, because they fail apart: a row
// that survived with the column blanked would answer the first one the way a destroyed row does,
// and the claim is that the key goes with the row rather than being cleared beside it.
//
// Naming the column in SQL is the point and not a leak of the implementation into the test. There is
// no schema invariant in this package asserting that name, and this test breaking on a rename is the
// behaviour wanted: whoever renames the column has to come here and say what the new name is.
func TestPurgeEngagementLeavesNoRowCarryingTheEngagementKey(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()

	if _, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 4, 4), "a.png", "", nil, master, root); err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	var wrapped []byte
	if err := s.db.QueryRowContext(ctx,
		`SELECT data_key_enc FROM engagement WHERE id = ?`, e.ID).Scan(&wrapped); err != nil {
		t.Fatalf("read data_key_enc before the purge: %v", err)
	}
	if len(wrapped) == 0 {
		t.Fatal("test setup broken: data_key_enc is empty before the purge, so its absence afterwards proves nothing")
	}

	if _, err := s.PurgeEngagement(ctx, e.ID, e.Code, "admin1", PurgeOptions{EvidenceRoot: root}); err != nil {
		t.Fatalf("PurgeEngagement: %v", err)
	}

	var carrying int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM engagement WHERE id = ? AND data_key_enc IS NOT NULL`, e.ID,
	).Scan(&carrying); err != nil {
		t.Fatalf("count rows still carrying data_key_enc: %v", err)
	}
	if carrying != 0 {
		t.Errorf("%d row(s) still carry data_key_enc for the purged engagement, want 0: the material the "+
			"engagement's evidence was encrypted to survived the purge", carrying)
	}

	var surviving int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM engagement WHERE id = ?`, e.ID).Scan(&surviving); err != nil {
		t.Fatalf("count the purged engagement's own row: %v", err)
	}
	if surviving != 0 {
		t.Errorf("the purged engagement's row survives (%d row(s)), so whatever happened to data_key_enc, it was "+
			"not destroyed with the row this purge is supposed to remove", surviving)
	}
}

func TestPurgeEngagementRefusesWrongConfirmationCode(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	_, err := s.PurgeEngagement(ctx, e.ID, "wrong-code", "admin1", PurgeOptions{})
	if !errors.Is(err, ErrPurgeConfirmationMismatch) {
		t.Fatalf("PurgeEngagement with wrong code: err = %v, want ErrPurgeConfirmationMismatch", err)
	}

	if _, err := s.GetEngagement(ctx, e.ID); err != nil {
		t.Errorf("GetEngagement after refused purge: %v, want the engagement to still exist", err)
	}
}

func TestPurgeEngagementRefusesUnknownEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	_, err := s.PurgeEngagement(ctx, "does-not-exist", "anything", "admin1", PurgeOptions{})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("PurgeEngagement on unknown engagement: err = %v, want ErrNotFound", err)
	}
}

// TestPurgeEngagementReportsMissingFileWithoutFailing confirms a file already absent from disk --
// which docs/prd.md section 15 treats as an expected, displayable condition elsewhere, not an
// error -- does not make PurgeEngagement itself fail: the database purge, the compliance critical
// half, must still succeed and commit.
func TestPurgeEngagementReportsMissingFileWithoutFailing(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	evidenceRoot := t.TempDir()
	insertRawEvidence(t, s, "ev1", e.ID, f.ID, "does-not-exist.png", "ev1hash")
	// Deliberately not written to disk.

	result, err := s.PurgeEngagement(ctx, e.ID, e.Code, "admin1", PurgeOptions{EvidenceRoot: evidenceRoot})
	if err != nil {
		t.Fatalf("PurgeEngagement: %v", err)
	}
	if len(result.FileErrors) != 0 {
		t.Errorf("FileErrors = %v, want none: a missing file is not an error", result.FileErrors)
	}
	if _, err := s.GetEngagement(ctx, e.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetEngagement after purge: err = %v, want ErrNotFound", err)
	}
}
