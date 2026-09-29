// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/compliance"
	"github.com/mentesan/peart/internal/domain"
)

func TestCreateGeneratedReportStartsPending(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "Cliente Padrão", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "pt-BR", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if r.Status != domain.ReportStatusPending {
		t.Errorf("Status = %q, want %q", r.Status, domain.ReportStatusPending)
	}
	if r.StoragePath != nil || r.SizeBytes != nil || r.SHA256 != nil {
		t.Errorf("StoragePath/SizeBytes/SHA256 = %v/%v/%v, want all nil on a pending row",
			r.StoragePath, r.SizeBytes, r.SHA256)
	}
	if r.Error != "" {
		t.Errorf("Error = %q, want empty on a pending row", r.Error)
	}
	if r.EncScheme != "none" {
		t.Errorf("EncScheme = %q, want %q: the portal has no master key and must read this file directly", r.EncScheme, "none")
	}

	got, err := s.GetGeneratedReport(ctx, e.ID, r.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport: %v", err)
	}
	if !reflect.DeepEqual(got, r) {
		t.Errorf("GetGeneratedReport = %+v, want %+v", got, r)
	}
}

func TestCreateGeneratedReportUnknownEngagement(t *testing.T) {
	s := newTestStoreWithSchema(t)
	_, err := s.CreateGeneratedReport(
		context.Background(), "no-such-engagement", nil, "x",
		domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("CreateGeneratedReport for an unknown engagement = %v, want ErrNotFound", err)
	}
}

// TestListGeneratedReports is the required proof for the new "achado direto: nenhuma tela alcança
// GET /engagements/{id}/reports" gap: pending and failed rows must come back too, not only ready
// ones (that filtering is portal.ReadService.ListReports's own job, not this one's), newest first,
// and scoped to the engagement asked for.
func TestListGeneratedReports(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)

	pending, err := s.CreateGeneratedReport(
		ctx, e1.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport (pending): %v", err)
	}
	readyRaw, err := s.CreateGeneratedReport(
		ctx, e1.ID, nil, "x", domain.ReportFormatMarkdown, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport (ready): %v", err)
	}
	ready, err := s.FinalizeGeneratedReport(ctx, e1.ID, readyRaw.ID, []byte("x"), nil, t.TempDir())
	if err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	failedRaw, err := s.CreateGeneratedReport(
		ctx, e1.ID, nil, "x", domain.ReportFormatXLSX, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport (failed): %v", err)
	}
	if err := s.MarkReportFailed(ctx, e1.ID, failedRaw.ID, "boom"); err != nil {
		t.Fatalf("MarkReportFailed: %v", err)
	}
	failed, err := s.GetGeneratedReport(ctx, e1.ID, failedRaw.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport (failed): %v", err)
	}

	if _, err := s.CreateGeneratedReport(
		ctx, e2.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil); err != nil {
		t.Fatalf("CreateGeneratedReport (other engagement): %v", err)
	}

	got, err := s.ListGeneratedReports(ctx, e1.ID)
	if err != nil {
		t.Fatalf("ListGeneratedReports: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("len(ListGeneratedReports) = %d, want 3 (other engagement's report must not appear)", len(got))
	}
	wantIDs := []string{failed.ID, ready.ID, pending.ID}
	for i, r := range got {
		if r.ID != wantIDs[i] {
			t.Errorf("ListGeneratedReports[%d].ID = %q, want %q (newest generated_at first)", i, r.ID, wantIDs[i])
		}
	}
}

func TestFinalizeGeneratedReportWritesPlaintextAndManifest(t *testing.T) {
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
	plaintext := []byte("%PDF-1.4 pretend report bytes")
	revisionIDs := []string{"rev-1", "rev-2"}
	insertFindingRevisionStubs(t, s, revisionIDs)

	got, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, plaintext, revisionIDs, root)
	if err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	if got.Status != domain.ReportStatusReady {
		t.Errorf("Status = %q, want %q", got.Status, domain.ReportStatusReady)
	}
	if got.SizeBytes == nil || *got.SizeBytes != int64(len(plaintext)) {
		t.Errorf("SizeBytes = %v, want %d", got.SizeBytes, len(plaintext))
	}
	wantSum := sha256.Sum256(plaintext)
	wantDigest := hex.EncodeToString(wantSum[:])
	if got.SHA256 == nil || *got.SHA256 != wantDigest {
		t.Errorf("SHA256 = %v, want %q", got.SHA256, wantDigest)
	}
	if got.StoragePath == nil {
		t.Fatal("StoragePath = nil, want it set")
	}
	if got.EncScheme != "none" {
		t.Errorf("EncScheme = %q, want %q", got.EncScheme, "none")
	}

	onDisk, err := os.ReadFile(reportFilePath(root, *got.StoragePath))
	if err != nil {
		t.Fatalf("read report file: %v", err)
	}
	if string(onDisk) != string(plaintext) {
		t.Errorf("report file on disk = %q, want the plaintext %q verbatim: nothing here encrypts it", onDisk, plaintext)
	}

	gotRevisions, err := s.ListReportRevisions(ctx, e.ID, r.ID)
	if err != nil {
		t.Fatalf("ListReportRevisions: %v", err)
	}
	sort.Strings(gotRevisions)
	if !reflect.DeepEqual(gotRevisions, revisionIDs) {
		t.Errorf("ListReportRevisions = %v, want %v", gotRevisions, revisionIDs)
	}
}

// TestFinalizeGeneratedReportAuditsTheFingerprint is task REPORT-SIGNED-IMPORT item 2's own proof:
// the integrity fingerprint (sha256) is not only readable off the row afterward, it also lands in
// the audit trail the instant the report becomes ready, fired by the queue worker itself (no HTTP
// actor, AuditActorSystem).
func TestFinalizeGeneratedReportAuditsTheFingerprint(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	plaintext := []byte("%PDF-1.4 pretend report bytes")

	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, plaintext, nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	events, err := s.ListAuditEvents(ctx, AuditEventFilter{Action: "generated_report.ready"}, "", 1000)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("generated_report.ready audit events = %d, want 1", len(events))
	}
	ev := events[0]
	if ev.SubjectType != "generated_report" || ev.SubjectID != r.ID {
		t.Errorf("audit event subject = %s/%s, want generated_report/%s", ev.SubjectType, ev.SubjectID, r.ID)
	}
	if ev.ActorKind != AuditActorSystem {
		t.Errorf("audit event actor kind = %q, want %q", ev.ActorKind, AuditActorSystem)
	}
	wantSum := sha256.Sum256(plaintext)
	wantDigest := hex.EncodeToString(wantSum[:])
	if got, _ := ev.Detail["sha256"].(string); got != wantDigest {
		t.Errorf("audit event detail sha256 = %q, want %q", got, wantDigest)
	}
}

// insertFindingRevisionStubs writes minimal finding_revision rows so that generated_report_revision
// (report_id, revision_id REFERENCES finding_revision) accepts revisionIDs as real foreign keys.
func insertFindingRevisionStubs(t *testing.T, s *Store, revisionIDs []string) {
	t.Helper()
	ctx := context.Background()
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	for i, id := range revisionIDs {
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO finding_revision (id, finding_id, number, snapshot, content_hash, note, created_at)
			VALUES (?, ?, ?, '{}', ?, '', ?)`,
			id, f.ID, i+1, id+"-hash", formatTime(time.Now().UTC()),
		); err != nil {
			t.Fatalf("insert finding_revision stub %s: %v", id, err)
		}
	}
}

func TestGetGeneratedReportContentReturnsBytesWhenReady(t *testing.T) {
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
	plaintext := []byte("%PDF-1.4 pretend report bytes")
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, plaintext, nil, root); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	got, data, err := s.GetGeneratedReportContent(ctx, e.ID, r.ID, root)
	if err != nil {
		t.Fatalf("GetGeneratedReportContent: %v", err)
	}
	if string(data) != string(plaintext) {
		t.Errorf("data = %q, want %q verbatim", data, plaintext)
	}
	if got.Status != domain.ReportStatusReady {
		t.Errorf("Status = %q, want %q", got.Status, domain.ReportStatusReady)
	}
}

func TestGetGeneratedReportContentRefusesUnlessReady(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}

	if _, _, err := s.GetGeneratedReportContent(ctx, e.ID, r.ID, t.TempDir()); !errors.Is(err, ErrReportNotReady) {
		t.Errorf("GetGeneratedReportContent on a pending report = %v, want ErrReportNotReady", err)
	}

	if err := s.MarkReportFailed(ctx, e.ID, r.ID, "boom"); err != nil {
		t.Fatalf("MarkReportFailed: %v", err)
	}
	if _, _, err := s.GetGeneratedReportContent(ctx, e.ID, r.ID, t.TempDir()); !errors.Is(err, ErrReportNotReady) {
		t.Errorf("GetGeneratedReportContent on a failed report = %v, want ErrReportNotReady", err)
	}
}

func TestGetGeneratedReportContentUnknown(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	if _, _, err := s.GetGeneratedReportContent(ctx, e.ID, "no-such-report", t.TempDir()); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetGeneratedReportContent for an unknown id = %v, want ErrNotFound", err)
	}
}

func TestGetGeneratedReportContentScopedToEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e1.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	root := t.TempDir()
	if _, err := s.FinalizeGeneratedReport(ctx, e1.ID, r.ID, []byte("x"), nil, root); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	if _, _, err := s.GetGeneratedReportContent(ctx, e2.ID, r.ID, root); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetGeneratedReportContent from a different engagement = %v, want ErrNotFound", err)
	}
}

func TestGetGeneratedReportUnknown(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	if _, err := s.GetGeneratedReport(ctx, e.ID, "no-such-report"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetGeneratedReport for an unknown id = %v, want ErrNotFound", err)
	}
}

func TestMarkReportFailed(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}

	if err := s.MarkReportFailed(ctx, e.ID, r.ID, "sidecar unavailable"); err != nil {
		t.Fatalf("MarkReportFailed: %v", err)
	}

	got, err := s.GetGeneratedReport(ctx, e.ID, r.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport: %v", err)
	}
	if got.Status != domain.ReportStatusFailed {
		t.Errorf("Status = %q, want %q", got.Status, domain.ReportStatusFailed)
	}
	if got.Error != "sidecar unavailable" {
		t.Errorf("Error = %q, want %q", got.Error, "sidecar unavailable")
	}
	if got.StoragePath != nil {
		t.Errorf("StoragePath = %v, want nil on a failed row", got.StoragePath)
	}
}

func TestFinalizeOrFailReportScopedToEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e1.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}

	if _, err := s.FinalizeGeneratedReport(ctx, e2.ID, r.ID, []byte("x"), nil, t.TempDir()); !errors.Is(err, ErrNotFound) {
		t.Errorf("FinalizeGeneratedReport from a different engagement = %v, want ErrNotFound", err)
	}
	if err := s.MarkReportFailed(ctx, e2.ID, r.ID, "reason"); !errors.Is(err, ErrNotFound) {
		t.Errorf("MarkReportFailed from a different engagement = %v, want ErrNotFound", err)
	}

	got, err := s.GetGeneratedReport(ctx, e1.ID, r.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport: %v", err)
	}
	if got.Status != domain.ReportStatusPending {
		t.Errorf("Status = %q after cross-engagement writes were refused, want still %q", got.Status, domain.ReportStatusPending)
	}
}

func TestReleaseGeneratedReportRequiresReady(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)

	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); !errors.Is(err, ErrReportNotReady) {
		t.Errorf("ReleaseGeneratedReport on a pending report = %v, want ErrReportNotReady", err)
	}

	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	got, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, "")
	if err != nil {
		t.Fatalf("ReleaseGeneratedReport on a ready report: %v", err)
	}
	if got.ReleasedAt == nil {
		t.Error("ReleasedAt = nil, want it set")
	}
	if got.ReleasedBy == nil || *got.ReleasedBy != releaser {
		t.Errorf("ReleasedBy = %v, want a pointer to %q", got.ReleasedBy, releaser)
	}
}

// TestReleaseGeneratedReportRefusesKitFormat is domain.ReportFormat.Releasable's own required
// proof at the store layer: the manual assembly kit is a drafting aid for the pentester's own
// working copy (internal/report/labels.go's own doc comment on GenerateKit), never one of
// docs/prd.md section 12's three delivered formats, so it must never reach the portal regardless of
// how ready the row itself is.
func TestReleaseGeneratedReportRefusesKitFormat(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatKit, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("# kit"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	releaser := "releaser-1"
	insertRawUser(t, s, releaser)
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); !errors.Is(err, ErrReportFormatNotReleasable) {
		t.Errorf("ReleaseGeneratedReport on a ready kit report = %v, want ErrReportFormatNotReleasable", err)
	}
}

// TestReleaseGeneratedReportStoresReleaseNotes is the version-control table's own required proof
// (migrations/0012_report_release_notes.sql): the free-text note a pentester types when releasing a
// version round-trips through GetGeneratedReport, and an empty note (the common case, nothing to
// say) stores and reads back as empty rather than some placeholder.
func TestReleaseGeneratedReportStoresReleaseNotes(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)

	r1, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r1.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	got, err := s.ReleaseGeneratedReport(ctx, e.ID, r1.ID, &releaser, "Fixed the CVSS score on finding 01.")
	if err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}
	if got.ReleaseNotes != "Fixed the CVSS score on finding 01." {
		t.Errorf("ReleaseNotes = %q, want the note passed in", got.ReleaseNotes)
	}
	reread, err := s.GetGeneratedReport(ctx, e.ID, r1.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport: %v", err)
	}
	if reread.ReleaseNotes != "Fixed the CVSS score on finding 01." {
		t.Errorf("GetGeneratedReport ReleaseNotes = %q, want the note to survive a fresh read", reread.ReleaseNotes)
	}

	r2, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r2.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	got2, err := s.ReleaseGeneratedReport(ctx, e.ID, r2.ID, &releaser, "")
	if err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}
	if got2.ReleaseNotes != "" {
		t.Errorf("ReleaseNotes = %q, want empty when nothing was typed", got2.ReleaseNotes)
	}
}

// TestListReleasedReportVersionsOrdersOldestFirstAndExcludesUnreleased is the version-control
// table's own required proof: only released_at IS NOT NULL rows appear, in the order the table
// reads top to bottom (first release first), any profile or format mixed together, and the author
// name is already resolved rather than a bare user id.
func TestListReleasedReportVersionsOrdersOldestFirstAndExcludesUnreleased(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	alice, bob := "alice", "bob"
	insertRawUser(t, s, alice)
	insertRawUser(t, s, bob)

	r1, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r1.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r1.ID, &alice, "First release."); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	// Generated but never released: must not appear at all.
	r2, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatXLSX, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r2.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	r3, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatMarkdown, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r3.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r3.ID, &bob, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	versions, err := s.ListReleasedReportVersions(ctx, e.ID)
	if err != nil {
		t.Fatalf("ListReleasedReportVersions: %v", err)
	}
	if len(versions) != 2 {
		t.Fatalf("len(versions) = %d, want 2 (unreleased r2 excluded)", len(versions))
	}
	if versions[0].AuthorDisplayName != alice || versions[0].ReleaseNotes != "First release." {
		t.Errorf("versions[0] = %+v, want alice's first release", versions[0])
	}
	if versions[1].AuthorDisplayName != bob || versions[1].ReleaseNotes != "" {
		t.Errorf("versions[1] = %+v, want bob's second release with no notes", versions[1])
	}
}

func TestWithdrawGeneratedReportClearsReleaseAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	got, err := s.WithdrawGeneratedReport(ctx, e.ID, r.ID, nil)
	if err != nil {
		t.Fatalf("WithdrawGeneratedReport: %v", err)
	}
	if got.ReleasedAt != nil || got.ReleasedBy != nil {
		t.Errorf("ReleasedAt/ReleasedBy = %v/%v after withdrawal, want both nil", got.ReleasedAt, got.ReleasedBy)
	}
	if got.Status != domain.ReportStatusReady {
		t.Errorf("Status = %q after withdrawal, want it to stay %q: withdrawal is not deletion", got.Status, domain.ReportStatusReady)
	}

	// Idempotent: withdrawing an already-unreleased report is not an error.
	if _, err := s.WithdrawGeneratedReport(ctx, e.ID, r.ID, nil); err != nil {
		t.Errorf("second WithdrawGeneratedReport = %v, want nil", err)
	}
}

func TestReleaseOrWithdrawScopedToEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e1.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e1.ID, r.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)

	if _, err := s.ReleaseGeneratedReport(ctx, e2.ID, r.ID, &releaser, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("ReleaseGeneratedReport from a different engagement = %v, want ErrNotFound", err)
	}
	if _, err := s.WithdrawGeneratedReport(ctx, e2.ID, r.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("WithdrawGeneratedReport from a different engagement = %v, want ErrNotFound", err)
	}
}

// TestReleaseGeneratedReportFixesRemediationDueOnAtFirstRelease is task 16.7's own required proof:
// releasing the first report that includes a finding must fix remediation_due_on to that release's
// own released_at plus the finding's remediation_due_days -- domain.SeverityCritical's own default,
// since completeFindingInput never sets an override.
func TestReleaseGeneratedReportFixesRemediationDueOnAtFirstRelease(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	if f.RemediationDueOn != nil {
		t.Fatalf("RemediationDueOn right after creation = %v, want nil: nothing has been released yet", f.RemediationDueOn)
	}

	pub, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}

	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	releaser := "releaser-1"
	insertRawUser(t, s, releaser)
	released, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, "")
	if err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}
	if released.ReleasedAt == nil {
		t.Fatal("ReleasedAt = nil after release, want it set")
	}

	got, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if got.RemediationDueOn == nil {
		t.Fatal("RemediationDueOn = nil after release, want it fixed")
	}
	releasedAt, err := time.Parse(time.RFC3339, *released.ReleasedAt)
	if err != nil {
		t.Fatalf("parse ReleasedAt: %v", err)
	}
	want := releasedAt.AddDate(0, 0, domain.SeverityCritical.DefaultRemediationDueDays()).Format("2006-01-02")
	if *got.RemediationDueOn != want {
		t.Errorf("RemediationDueOn = %q, want %q (released_at + %d days)",
			*got.RemediationDueOn, want, domain.SeverityCritical.DefaultRemediationDueDays())
	}
}

// TestReleaseGeneratedReportNeverMovesAnAlreadyFixedDate is the other half of task 16.7's own
// confirmed design ("prazo fixo, só o status muda"): a second, later release that also happens to
// include the same finding must not recompute or move a remediation_due_on the first release already
// fixed.
func TestReleaseGeneratedReportNeverMovesAnAlreadyFixedDate(t *testing.T) {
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

	releaser := "releaser-1"
	insertRawUser(t, s, releaser)

	r1, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport (first): %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r1.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport (first): %v", err)
	}
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r1.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport (first): %v", err)
	}
	firstFixed, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding after first release: %v", err)
	}
	if firstFixed.RemediationDueOn == nil {
		t.Fatal("RemediationDueOn = nil after the first release, want it fixed")
	}

	r2, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport (second): %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r2.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport (second): %v", err)
	}
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r2.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport (second): %v", err)
	}

	secondFixed, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding after second release: %v", err)
	}
	if secondFixed.RemediationDueOn == nil || *secondFixed.RemediationDueOn != *firstFixed.RemediationDueOn {
		t.Errorf("RemediationDueOn after a second release = %v, want it unchanged at %v",
			secondFixed.RemediationDueOn, firstFixed.RemediationDueOn)
	}
}

// TestWithdrawGeneratedReportDoesNotRevertRemediationDueOn is task 16.7's own confirmed design:
// withdrawal does not undo delivery (WithdrawGeneratedReport's own doc comment), so it must not
// clear a remediation_due_on the release already fixed.
func TestWithdrawGeneratedReportDoesNotRevertRemediationDueOn(t *testing.T) {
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
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}
	fixed, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding after release: %v", err)
	}
	if fixed.RemediationDueOn == nil {
		t.Fatal("RemediationDueOn = nil after release, want it fixed")
	}

	if _, err := s.WithdrawGeneratedReport(ctx, e.ID, r.ID, nil); err != nil {
		t.Fatalf("WithdrawGeneratedReport: %v", err)
	}

	afterWithdraw, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding after withdrawal: %v", err)
	}
	if afterWithdraw.RemediationDueOn == nil || *afterWithdraw.RemediationDueOn != *fixed.RemediationDueOn {
		t.Errorf("RemediationDueOn after withdrawal = %v, want it unchanged at %v",
			afterWithdraw.RemediationDueOn, fixed.RemediationDueOn)
	}
}

// TestOnlyReleaseWritesRemediationDueOn mirrors retest_test.go's own TestOnlyRetestWritesVerificationStatus
// exactly, for the other derived, write-once column task 16.7 adds: proof, not assertion, that no
// function anywhere in this package other than fixRemediationDueOnForFirstRelease (in report.go)
// writes finding.remediation_due_on.
func TestOnlyReleaseWritesRemediationDueOn(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		lower := strings.ToLower(string(raw))

		if strings.Contains(lower, "set remediation_due_on") && name != "report.go" {
			t.Errorf("%s writes remediation_due_on via UPDATE; only report.go's fixRemediationDueOnForFirstRelease may", name)
		}

		for _, columns := range insertColumnLists(lower, "finding") {
			if strings.Contains(columns, "remediation_due_on") {
				t.Errorf("%s writes remediation_due_on via INSERT INTO finding; it must stay NULL at creation, "+
					"per insertFinding's own doc comment", name)
			}
		}
	}
}

// TestReleaseGeneratedReportFreezesComplianceControls is task COMPLIANCE-OVERRIDE-CHECKPOINT's own
// required proof of the release checkpoint's own freeze: a finding's own composed NIST controls at
// release time are written into generated_report_compliance_control, carrying the crosswalk's own
// provenance and the curated marker.
func TestReleaseGeneratedReportFreezesComplianceControls(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if _, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: "NIST-800-53", Control: "SC-8", Op: "add", Relation: "mitigates", Confidence: "high",
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride: %v", err)
	}

	pub, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	frozen, err := s.ListGeneratedReportComplianceControls(ctx, r.ID)
	if err != nil {
		t.Fatalf("ListGeneratedReportComplianceControls: %v", err)
	}
	if len(frozen) != 1 {
		t.Fatalf("frozen = %+v, want exactly one row", frozen)
	}
	row := frozen[0]
	if row.FindingID != f.ID || row.Framework != "NIST-800-53" || row.Control != "SC-8" {
		t.Errorf("frozen row = %+v, want finding %s, framework NIST-800-53, control SC-8", row, f.ID)
	}
	if !row.Curated {
		t.Error("frozen row Curated = false, want true: this control only exists because of the override")
	}
	if row.CrosswalkVersion == "" || row.NISTRevision == "" || row.CWEVersion == "" {
		t.Errorf("frozen row provenance = %q/%q/%q, want all three axes set",
			row.CrosswalkVersion, row.NISTRevision, row.CWEVersion)
	}
}

// TestReleaseGeneratedReportSkipsFreezingFrameworkWithNoDerivableNexus is task SELECTION-2-FREEZE's
// own required proof for the tx-level dispatch's tolerant default, still valid after task
// PRIVACY-CROSSWALK gave LGPD a real compositor: a finding with no linked technique has no CWEs at
// all, so composePrivacyArticles derives nothing for it regardless of framework -- releasing a report
// on an engagement with LGPD enabled must not error, and must freeze zero LGPD rows for this finding,
// while the engagement's own always-on NIST still freezes normally alongside it (also nothing here,
// same reason: no CWEs, no derivation, only the curated override). See
// TestReleaseGeneratedReportFreezesPrivacyArticlesPerFramework below for the positive case, a finding
// whose linked technique's own CWEs do derive something.
func TestReleaseGeneratedReportSkipsFreezingFrameworkWithNoDerivableNexus(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if err := s.SetEngagementComplianceFrameworks(ctx, e.ID, []string{compliance.FrameworkLGPD}); err != nil {
		t.Fatalf("SetEngagementComplianceFrameworks: %v", err)
	}
	if _, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: "NIST-800-53", Control: "SC-8", Op: "add", Relation: "mitigates", Confidence: "high",
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride: %v", err)
	}

	pub, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := "releaser-lgpd"
	insertRawUser(t, s, releaser)
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	frozen, err := s.ListGeneratedReportComplianceControls(ctx, r.ID)
	if err != nil {
		t.Fatalf("ListGeneratedReportComplianceControls: %v", err)
	}
	if len(frozen) != 1 || frozen[0].Framework != "NIST-800-53" {
		t.Fatalf("frozen = %+v, want exactly the one NIST-800-53 row, LGPD frozen nothing", frozen)
	}
}

// TestReleaseGeneratedReportFreezesPrivacyArticlesPerFramework is task PRIVACY-CROSSWALK's own
// required freeze-side proof: an engagement with LGPD enabled, releasing a report over a finding
// linked to TECH-CONF-001 (real CWEs the embedded privacy crosswalk derives three articles from, per
// TestComposedPrivacyArticlesDerivesFromLinkedTechniques), must freeze the LGPD rows alongside NIST's
// own, each with framework="LGPD", crosswalk_version/cwe_version from the privacy crosswalk (not
// NIST's), and nist_revision empty -- frozenProvenanceAxesForFramework's own privacy case. Also
// proves ComplianceProvenanceForReport resolves NIST and LGPD as two independent entries rather than
// collapsing into one document-level triple: reverting that function back to a single LIMIT 1 read
// would pick whichever framework SQLite happens to return first and misreport the other.
func TestReleaseGeneratedReportFreezesPrivacyArticlesPerFramework(t *testing.T) {
	ctx := context.Background()
	s := newMethodologyLibrary(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if err := s.SetEngagementComplianceFrameworks(ctx, e.ID, []string{compliance.FrameworkLGPD}); err != nil {
		t.Fatalf("SetEngagementComplianceFrameworks: %v", err)
	}
	stepID, techID := mustFindBundledTechnique(t, s, "TECH-CONF-001")
	if _, err := s.LinkTechnique(ctx, f.ID, techID, stepID); err != nil {
		t.Fatalf("LinkTechnique (TECH-CONF-001): %v", err)
	}

	pub, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := "releaser-lgpd-real"
	insertRawUser(t, s, releaser)
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	frozen, err := s.ListGeneratedReportComplianceControls(ctx, r.ID)
	if err != nil {
		t.Fatalf("ListGeneratedReportComplianceControls: %v", err)
	}
	var lgpdRows []GeneratedReportComplianceControl
	for _, row := range frozen {
		if row.Framework == compliance.FrameworkLGPD {
			lgpdRows = append(lgpdRows, row)
		}
	}
	if len(lgpdRows) != 3 {
		t.Fatalf("frozen LGPD rows = %+v, want exactly 3 (CONF, INCIDENT, SEC articles)", lgpdRows)
	}
	privacyCrosswalk, err := compliance.LoadPrivacyCrosswalk()
	if err != nil {
		t.Fatalf("LoadPrivacyCrosswalk: %v", err)
	}
	for _, row := range lgpdRows {
		if row.CrosswalkVersion != privacyCrosswalk.Version || row.CWEVersion != privacyCrosswalk.CWEVersion {
			t.Errorf("frozen LGPD row %+v, want crosswalk_version %q and cwe_version %q",
				row, privacyCrosswalk.Version, privacyCrosswalk.CWEVersion)
		}
		if row.NISTRevision != "" {
			t.Errorf("frozen LGPD row %+v, want nist_revision empty", row)
		}
	}

	provenance, released, err := s.ComplianceProvenanceForReport(ctx, e.ID, r.ID)
	if err != nil {
		t.Fatalf("ComplianceProvenanceForReport: %v", err)
	}
	if !released {
		t.Fatalf("released = false, want true")
	}
	lgpd, ok := provenance[compliance.FrameworkLGPD]
	if !ok || lgpd.CrosswalkVersion != privacyCrosswalk.Version ||
		lgpd.CWEVersion != privacyCrosswalk.CWEVersion || lgpd.NISTRevision != "" {
		t.Errorf("provenance[LGPD] = %+v ok=%v, want the privacy crosswalk's own axes, NISTRevision empty", lgpd, ok)
	}
}

// TestComplianceProvenanceForReport is store.ComplianceProvenanceForReport's own required proof
// (task SELECTION-2-FREEZE, replacing NISTProvenanceForReport's own single, document-level triple),
// the function internal/report/loader.go calls to decide whether a document's provenance line cites
// the live crosswalk or what a release already froze: a report never released reports released=false
// with nothing to cite (the caller falls back to live on its own); a released report with a frozen
// NIST control reports released=true with NIST-800-53's own three axes in the map; a released report
// whose own manifest derived zero controls across every finding (curated is never applied here, so
// this finding has nothing at all) reports released=true with an empty map -- the tudo-ou-nada case
// that must never be confused with "not released," since the caller branches on released alone,
// never on whether the map happens to be non-empty. A missing key resolves to FrameworkProvenance's
// own zero value (Go's own map semantics), which is exactly "nothing to cite for that framework,"
// the same meaning an explicit empty entry would carry.
func TestComplianceProvenanceForReport(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	t.Run("not released", func(t *testing.T) {
		f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
		if _, err := s.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
			t.Fatalf("Publish: %v", err)
		}
		r, err := s.CreateGeneratedReport(
			ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
		if err != nil {
			t.Fatalf("CreateGeneratedReport: %v", err)
		}
		provenance, released, err := s.ComplianceProvenanceForReport(ctx, e.ID, r.ID)
		if err != nil {
			t.Fatalf("ComplianceProvenanceForReport: %v", err)
		}
		if released || len(provenance) != 0 {
			t.Errorf("ComplianceProvenanceForReport (not released) = %+v released=%v, want empty, released=false",
				provenance, released)
		}
	})

	t.Run("released with a frozen control", func(t *testing.T) {
		f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
		if _, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
			Framework: "NIST-800-53", Control: "SC-8", Op: "add", Relation: "mitigates", Confidence: "high",
		}, nil); err != nil {
			t.Fatalf("UpsertComplianceControlOverride: %v", err)
		}
		pub, err := s.Publish(ctx, e.ID, f.ID, "", nil)
		if err != nil {
			t.Fatalf("Publish: %v", err)
		}
		r, err := s.CreateGeneratedReport(
			ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
		if err != nil {
			t.Fatalf("CreateGeneratedReport: %v", err)
		}
		if _, err := s.FinalizeGeneratedReport(
			ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir(),
		); err != nil {
			t.Fatalf("FinalizeGeneratedReport: %v", err)
		}
		releaser := "releaser-frozen"
		insertRawUser(t, s, releaser)
		if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
			t.Fatalf("ReleaseGeneratedReport: %v", err)
		}
		provenance, released, err := s.ComplianceProvenanceForReport(ctx, e.ID, r.ID)
		if err != nil {
			t.Fatalf("ComplianceProvenanceForReport: %v", err)
		}
		nist, ok := provenance["NIST-800-53"]
		if !released || !ok || nist.CrosswalkVersion == "" || nist.NISTRevision == "" || nist.CWEVersion == "" {
			t.Errorf("ComplianceProvenanceForReport (released, frozen) = %+v released=%v, want NIST all axes set",
				provenance, released)
		}
	})

	t.Run("released with zero derived controls", func(t *testing.T) {
		f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
		pub, err := s.Publish(ctx, e.ID, f.ID, "", nil)
		if err != nil {
			t.Fatalf("Publish: %v", err)
		}
		r, err := s.CreateGeneratedReport(
			ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
		if err != nil {
			t.Fatalf("CreateGeneratedReport: %v", err)
		}
		if _, err := s.FinalizeGeneratedReport(
			ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir(),
		); err != nil {
			t.Fatalf("FinalizeGeneratedReport: %v", err)
		}
		releaser := "releaser-empty"
		insertRawUser(t, s, releaser)
		if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
			t.Fatalf("ReleaseGeneratedReport: %v", err)
		}
		provenance, released, err := s.ComplianceProvenanceForReport(ctx, e.ID, r.ID)
		if err != nil {
			t.Fatalf("ComplianceProvenanceForReport: %v", err)
		}
		if !released || len(provenance) != 0 {
			t.Errorf(
				"ComplianceProvenanceForReport (released, nothing frozen) = %+v released=%v, want empty, released=true",
				provenance, released)
		}
	})
}

// TestComplianceProvenanceForReportResolvesEachFrameworkIndependently is the mutation the ticket
// itself names: reverting ComplianceProvenanceForReport back to a single, document-level LIMIT 1
// read (task COMPLIANCE-FROZEN-PROVENANCE's own original shape) must fail this test. No second
// compositor exists yet to freeze a real second framework (task PRIVACY-CROSSWALK), so a second
// framework's own frozen row is inserted directly, the same "raw SQL for otherwise-unreachable
// fixture state" this file's own TestLoadInputUsesFrozenNISTProvenanceForReleasedReport precedent
// (internal/report/loader_test.go) already establishes: NIST and a synthetic "GDPR" row, deliberately
// given distinct provenance triples, must each resolve to their own values, not one triple picked
// arbitrarily from whichever row a LIMIT 1 happened to return first.
func TestComplianceProvenanceForReportResolvesEachFrameworkIndependently(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if _, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: "NIST-800-53", Control: "SC-8", Op: "add", Relation: "mitigates", Confidence: "high",
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride: %v", err)
	}
	pub, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := "releaser-two-frameworks"
	insertRawUser(t, s, releaser)
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO generated_report_compliance_control
			(id, report_id, finding_id, framework, control, relation, confidence, condition,
			 curated, crosswalk_version, nist_revision, cwe_version)
		VALUES (?, ?, ?, 'GDPR', 'art-32', 'mitigates', 'high', '', 0, '2.0', '', '')`,
		s.ids.NewULID(time.Now().UTC()), r.ID, f.ID,
	); err != nil {
		t.Fatalf("insert synthetic GDPR frozen row: %v", err)
	}

	provenance, released, err := s.ComplianceProvenanceForReport(ctx, e.ID, r.ID)
	if err != nil {
		t.Fatalf("ComplianceProvenanceForReport: %v", err)
	}
	if !released {
		t.Fatal("released = false, want true")
	}
	nist, ok := provenance["NIST-800-53"]
	if !ok || nist.CrosswalkVersion != "1.0" || nist.NISTRevision != "5" || nist.CWEVersion != "4.20" {
		t.Errorf("NIST-800-53 provenance = %+v, want the real embedded crosswalk's own 1.0/5/4.20", nist)
	}
	gdpr, ok := provenance["GDPR"]
	if !ok || gdpr.CrosswalkVersion != "2.0" || gdpr.NISTRevision != "" || gdpr.CWEVersion != "" {
		t.Errorf("GDPR provenance = %+v, want CrosswalkVersion 2.0, NISTRevision/CWEVersion empty", gdpr)
	}
}

// TestReleasedReportComplianceControlsStayFrozenAfterOverrideChanges is task
// COMPLIANCE-OVERRIDE-CHECKPOINT's own central behavioral test: a curation change made after a report
// has already been released must not alter what that release already froze, even though the very same
// finding's own live, composed view (ComposedNISTControls) reflects the change immediately -- "o
// derivado fica vivo, a sobreposição curada congela" applied across a release boundary, not just
// across a catalogue edit.
func TestReleasedReportComplianceControlsStayFrozenAfterOverrideChanges(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	firstOverride, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: "NIST-800-53", Control: "SC-8", Op: "add", Relation: "mitigates", Confidence: "high",
	}, nil)
	if err != nil {
		t.Fatalf("UpsertComplianceControlOverride (SC-8): %v", err)
	}

	pub, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	// Curation changes after the release: SC-8's own override is removed entirely (reverting to
	// whatever DeriveNISTControls says on its own -- nothing, for this finding, since it has no
	// linked techniques) and a different control is curated in instead.
	if err := s.RemoveComplianceControlOverride(ctx, e.ID, f.ID, firstOverride.ID); err != nil {
		t.Fatalf("RemoveComplianceControlOverride: %v", err)
	}
	if _, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: "NIST-800-53", Control: "IA-2(8)", Op: "add", Relation: "supports", Confidence: "high",
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride (IA-2(8)): %v", err)
	}

	live, err := s.ComposedNISTControls(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("ComposedNISTControls: %v", err)
	}
	if len(live) != 1 || live[0].ControlID != "IA-2(8)" {
		t.Fatalf("ComposedNISTControls (live, after the curation change) = %+v, want exactly IA-2(8)", live)
	}

	frozen, err := s.ListGeneratedReportComplianceControls(ctx, r.ID)
	if err != nil {
		t.Fatalf("ListGeneratedReportComplianceControls: %v", err)
	}
	if len(frozen) != 1 || frozen[0].Control != "SC-8" {
		t.Fatalf(
			"ListGeneratedReportComplianceControls (frozen, after the curation change) = %+v, "+
				"want the original SC-8 row unchanged", frozen)
	}
}

// TestReleaseGeneratedReportDoesNotRefreezeOnRerelease is freezeComplianceControlsAtRelease's own
// idempotency guard, proven directly: withdrawing and releasing the same report a second time, after
// its compliance curation has changed, must not touch the rows the first release already froze --
// the same "only the first time" shape fixRemediationDueOnForFirstRelease already gives
// remediation_due_on.
func TestReleaseGeneratedReportDoesNotRefreezeOnRerelease(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if _, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: "NIST-800-53", Control: "SC-8", Op: "add", Relation: "mitigates", Confidence: "high",
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride: %v", err)
	}

	pub, err := s.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport (first): %v", err)
	}
	if _, err := s.WithdrawGeneratedReport(ctx, e.ID, r.ID, nil); err != nil {
		t.Fatalf("WithdrawGeneratedReport: %v", err)
	}

	if _, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: "NIST-800-53", Control: "IA-2(8)", Op: "add", Relation: "supports", Confidence: "high",
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride (IA-2(8)): %v", err)
	}
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport (second): %v", err)
	}

	frozen, err := s.ListGeneratedReportComplianceControls(ctx, r.ID)
	if err != nil {
		t.Fatalf("ListGeneratedReportComplianceControls: %v", err)
	}
	if len(frozen) != 1 || frozen[0].Control != "SC-8" {
		t.Fatalf("frozen after re-release = %+v, want only the original SC-8 row, never re-computed", frozen)
	}
}

// TestReleaseFreezesTheClassificationsControlsAndLeavesEarlierReleasesAlone is the frozen half of
// "compliance derives from the finding's classification".
//
// Two releases, one before excluding a CWE and one after. The second must freeze without the control
// that CWE derived; the first, re-read, must still carry it. That is what a frozen release is for --
// it holds what it derived on the day, and a later decision produces a new one rather than rewriting
// the old.
//
// A control that REMAINS is frozen alongside the one that leaves, on purpose. "The control is absent
// from the second release" is equally true of a freeze that derived nothing at all, so the assertion
// would be satisfied by the feature being broken outright.
func TestReleaseFreezesTheClassificationsControlsAndLeavesEarlierReleasesAlone(t *testing.T) {
	ctx := context.Background()
	s := newMethodologyLibrary(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	// CWE-79 from the technique derives SI-10(6); CWE-287 curated by hand derives IA-2.
	stepID, techID := mustFindBundledTechnique(t, s, "TECH-INPV-002")
	if _, err := s.LinkTechnique(ctx, f.ID, techID, stepID); err != nil {
		t.Fatalf("LinkTechnique: %v", err)
	}
	if _, err := s.SetFindingMappings(ctx, e.ID, f.ID, []domain.FindingMapping{
		{Taxonomy: "cwe", Code: "CWE-287", Label: "Improper Authentication"},
	}); err != nil {
		t.Fatalf("SetFindingMappings: %v", err)
	}

	release := func(name string) []GeneratedReportComplianceControl {
		t.Helper()
		pub, err := s.Publish(ctx, e.ID, f.ID, "", nil)
		if err != nil {
			t.Fatalf("%s: Publish: %v", name, err)
		}
		r, err := s.CreateGeneratedReport(
			ctx, e.ID, nil, name, domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
		if err != nil {
			t.Fatalf("%s: CreateGeneratedReport: %v", name, err)
		}
		if _, err := s.FinalizeGeneratedReport(
			ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir(),
		); err != nil {
			t.Fatalf("%s: FinalizeGeneratedReport: %v", name, err)
		}
		releaser := "releaser-" + name
		insertRawUser(t, s, releaser)
		if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
			t.Fatalf("%s: ReleaseGeneratedReport: %v", name, err)
		}
		frozen, err := s.ListGeneratedReportComplianceControls(ctx, r.ID)
		if err != nil {
			t.Fatalf("%s: ListGeneratedReportComplianceControls: %v", name, err)
		}
		t.Cleanup(func() {
			after, err := s.ListGeneratedReportComplianceControls(ctx, r.ID)
			if err != nil {
				t.Errorf("%s: re-reading the frozen rows: %v", name, err)
				return
			}
			if !reflect.DeepEqual(frozenControlIDs(after), frozenControlIDs(frozen)) {
				t.Errorf("%s: frozen rows changed from %v to %v during this test: a released report holds "+
					"what it derived on the day", name, frozenControlIDs(frozen), frozenControlIDs(after))
			}
		})
		return frozen
	}

	first := release("before")
	if !contains(frozenControlIDs(first), "SI-10(6)") || !contains(frozenControlIDs(first), "IA-2") {
		t.Fatalf("the first release froze %v, want both SI-10(6) and IA-2: without both there is nothing "+
			"to tell an exclusion from a derivation that failed", frozenControlIDs(first))
	}

	if _, err := s.SetFindingMappingExclusions(ctx, e.ID, f.ID, []MappingKey{
		{Taxonomy: "cwe", Code: "CWE-79"},
	}); err != nil {
		t.Fatalf("SetFindingMappingExclusions: %v", err)
	}

	second := release("after")
	if contains(frozenControlIDs(second), "SI-10(6)") {
		t.Errorf("the second release froze %v, want SI-10(6) gone: the exclusion was recorded before it",
			frozenControlIDs(second))
	}
	if !contains(frozenControlIDs(second), "IA-2") {
		t.Fatalf("the second release froze %v, want IA-2 still there -- a release with nothing in it "+
			"would satisfy the assertion above for the wrong reason", frozenControlIDs(second))
	}

	// The earlier release is re-read here as well as in the cleanup above, so the failure names the
	// right thing whichever way it breaks.
	if !contains(frozenControlIDs(first), "SI-10(6)") {
		t.Error("the already-released report lost SI-10(6): a frozen release must not be rewritten by a " +
			"later decision")
	}
}

// frozenControlIDs is the set of control ids a release froze.
func frozenControlIDs(rows []GeneratedReportComplianceControl) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Control)
	}
	sort.Strings(out)
	return out
}

// TestMarkReportFailedAuditsTheFailure is the other half of the report lifecycle in the trail. Only
// the success used to be recorded, so a reader of the audit saw documents become ready and never saw
// one fail -- an account of a system where report generation does not go wrong.
//
// The symmetry is the point, so it is asserted against the ready event rather than against literals:
// same surface, same actor kind, same actor label, same subject type. A failure recorded by a
// different actor would read as a different kind of thing having happened.
func TestMarkReportFailedAuditsTheFailure(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	ready, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, ready.ID, []byte("%PDF-1.4 ok"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	failed, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	const reason = "falha ao gerar o PDF"
	if err := s.MarkReportFailed(ctx, e.ID, failed.ID, reason); err != nil {
		t.Fatalf("MarkReportFailed: %v", err)
	}

	readyEvent := oneAuditEvent(t, s, "generated_report.ready")
	failedEvent := oneAuditEvent(t, s, "generated_report.failed")

	if failedEvent.SubjectID != failed.ID {
		t.Errorf("subject = %s, want the report that failed (%s)", failedEvent.SubjectID, failed.ID)
	}
	if failedEvent.SubjectType != readyEvent.SubjectType {
		t.Errorf("subject type = %q, want %q, the same as the ready event",
			failedEvent.SubjectType, readyEvent.SubjectType)
	}
	if failedEvent.ActorKind != readyEvent.ActorKind {
		t.Errorf("actor kind = %q, want %q, the same as the ready event",
			failedEvent.ActorKind, readyEvent.ActorKind)
	}
	if failedEvent.ActorLabel != readyEvent.ActorLabel {
		t.Errorf("actor label = %q, want %q, the same as the ready event",
			failedEvent.ActorLabel, readyEvent.ActorLabel)
	}
	if failedEvent.Surface != readyEvent.Surface {
		t.Errorf("surface = %q, want %q, the same as the ready event", failedEvent.Surface, readyEvent.Surface)
	}
}

// TestMarkReportFailedAuditReasonMatchesTheRow is the trail and the record telling one story: what the
// audit says the reason was is the reason the report itself carries. A detail the column does not have
// would be the audit knowing something the record denies.
func TestMarkReportFailedAuditReasonMatchesTheRow(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	const reason = "não foi possível carregar os dados do engajamento"
	if err := s.MarkReportFailed(ctx, e.ID, r.ID, reason); err != nil {
		t.Fatalf("MarkReportFailed: %v", err)
	}

	got, err := s.GetGeneratedReport(ctx, e.ID, r.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport: %v", err)
	}
	ev := oneAuditEvent(t, s, "generated_report.failed")
	detail, _ := ev.Detail["reason"].(string)
	if detail != got.Error {
		t.Errorf("audit reason = %q, report row error = %q, want them identical", detail, got.Error)
	}
	if detail != reason {
		t.Errorf("audit reason = %q, want %q", detail, reason)
	}
}

// oneAuditEvent returns the single event with this action, failing the test when there is any other
// number of them -- a second entry for one transition is as wrong as none.
func oneAuditEvent(t *testing.T, s *Store, action string) AuditEvent {
	t.Helper()
	events, err := s.ListAuditEvents(context.Background(), AuditEventFilter{Action: action}, "", 1000)
	if err != nil {
		t.Fatalf("ListAuditEvents(%s): %v", action, err)
	}
	if len(events) != 1 {
		t.Fatalf("%s audit events = %d, want 1", action, len(events))
	}
	return events[0]
}
