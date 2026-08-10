package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

func TestCreateGeneratedReportStartsPending(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	r, err := s.CreateGeneratedReport(ctx, e.ID, nil, "Cliente Padrão", domain.ReportFormatPDF, "pt-BR", nil)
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
	_, err := s.CreateGeneratedReport(context.Background(), "no-such-engagement", nil, "x", domain.ReportFormatPDF, "en", nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("CreateGeneratedReport for an unknown engagement = %v, want ErrNotFound", err)
	}
}

func TestFinalizeGeneratedReportWritesPlaintextAndManifest(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(ctx, e.ID, nil, "x", domain.ReportFormatPDF, "en", nil)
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
	r, err := s.CreateGeneratedReport(ctx, e.ID, nil, "x", domain.ReportFormatPDF, "en", nil)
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
	r, err := s.CreateGeneratedReport(ctx, e.ID, nil, "x", domain.ReportFormatPDF, "en", nil)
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
	r, err := s.CreateGeneratedReport(ctx, e1.ID, nil, "x", domain.ReportFormatPDF, "en", nil)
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
	r, err := s.CreateGeneratedReport(ctx, e.ID, nil, "x", domain.ReportFormatPDF, "en", nil)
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
	r, err := s.CreateGeneratedReport(ctx, e1.ID, nil, "x", domain.ReportFormatPDF, "en", nil)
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
	r, err := s.CreateGeneratedReport(ctx, e.ID, nil, "x", domain.ReportFormatPDF, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)

	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser); !errors.Is(err, ErrReportNotReady) {
		t.Errorf("ReleaseGeneratedReport on a pending report = %v, want ErrReportNotReady", err)
	}

	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	got, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser)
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

func TestWithdrawGeneratedReportClearsReleaseAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(ctx, e.ID, nil, "x", domain.ReportFormatPDF, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)
	if _, err := s.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	got, err := s.WithdrawGeneratedReport(ctx, e.ID, r.ID)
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
	if _, err := s.WithdrawGeneratedReport(ctx, e.ID, r.ID); err != nil {
		t.Errorf("second WithdrawGeneratedReport = %v, want nil", err)
	}
}

func TestReleaseOrWithdrawScopedToEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(ctx, e1.ID, nil, "x", domain.ReportFormatPDF, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e1.ID, r.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := "releaser-1"
	insertRawUser(t, s, releaser)

	if _, err := s.ReleaseGeneratedReport(ctx, e2.ID, r.ID, &releaser); !errors.Is(err, ErrNotFound) {
		t.Errorf("ReleaseGeneratedReport from a different engagement = %v, want ErrNotFound", err)
	}
	if _, err := s.WithdrawGeneratedReport(ctx, e2.ID, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("WithdrawGeneratedReport from a different engagement = %v, want ErrNotFound", err)
	}
}
