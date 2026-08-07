package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/mentesan/peart/internal/crypto"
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
	if r.EncScheme != "age" {
		t.Errorf("EncScheme = %q, want %q", r.EncScheme, "age")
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

func TestFinalizeGeneratedReportEncryptsAndHashesPlaintext(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(ctx, e.ID, nil, "x", domain.ReportFormatPDF, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	master := mustGenerateMaster(t)
	root := t.TempDir()
	plaintext := []byte("%PDF-1.4 pretend report bytes")

	got, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, plaintext, master, root)
	if err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	if got.Status != domain.ReportStatusReady {
		t.Errorf("Status = %q, want %q", got.Status, domain.ReportStatusReady)
	}
	if got.SizeBytes == nil || *got.SizeBytes != int64(len(plaintext)) {
		t.Errorf("SizeBytes = %v, want %d (the plaintext length)", got.SizeBytes, len(plaintext))
	}
	wantSum := sha256.Sum256(plaintext)
	wantDigest := hex.EncodeToString(wantSum[:])
	if got.SHA256 == nil || *got.SHA256 != wantDigest {
		t.Errorf("SHA256 = %v, want %q (the plaintext digest, not the on-disk ciphertext's)", got.SHA256, wantDigest)
	}
	if got.StoragePath == nil {
		t.Fatal("StoragePath = nil, want it set")
	}

	onDisk, err := os.ReadFile(reportFilePath(root, *got.StoragePath))
	if err != nil {
		t.Fatalf("read report file: %v", err)
	}
	if bytes.Equal(onDisk, plaintext) {
		t.Error("report file on disk equals the plaintext byte for byte, want it encrypted")
	}

	var decrypted bytes.Buffer
	identity, err := crypto.UnwrapEngagementIdentity(master, mustEngagementDataKey(t, ctx, s, e.ID))
	if err != nil {
		t.Fatalf("UnwrapEngagementIdentity: %v", err)
	}
	if err := crypto.DecryptFile(&decrypted, identity, bytes.NewReader(onDisk)); err != nil {
		t.Fatalf("DecryptFile: %v", err)
	}
	if !bytes.Equal(decrypted.Bytes(), plaintext) {
		t.Errorf("decrypted report file = %q, want %q", decrypted.Bytes(), plaintext)
	}
}

func mustEngagementDataKey(t *testing.T, ctx context.Context, s *Store, engagementID string) []byte {
	t.Helper()
	var wrapped []byte
	if err := s.db.QueryRowContext(ctx, `SELECT data_key_enc FROM engagement WHERE id = ?`, engagementID).Scan(&wrapped); err != nil {
		t.Fatalf("read data_key_enc: %v", err)
	}
	return wrapped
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
	master := mustGenerateMaster(t)

	if _, err := s.FinalizeGeneratedReport(ctx, e2.ID, r.ID, []byte("x"), master, t.TempDir()); !errors.Is(err, ErrNotFound) {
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

func TestGetGeneratedReportUnknown(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	if _, err := s.GetGeneratedReport(ctx, e.ID, "no-such-report"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetGeneratedReport for an unknown id = %v, want ErrNotFound", err)
	}
}
