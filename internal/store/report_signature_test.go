// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// mustReleaseGeneratedReport is this file's own shared setup: a client, an engagement, a
// generated_report finalized and released, ready for ImportGeneratedReportSignature to be tried
// against. Every test below that needs a released report starts from this.
func mustReleaseGeneratedReport(t *testing.T, ctx context.Context, s *Store) (Engagement, GeneratedReport) {
	t.Helper()
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("%PDF-1.4 generated"), nil, t.TempDir()); err != nil {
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

func TestImportGeneratedReportSignatureSuccess(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	e, r := mustReleaseGeneratedReport(t, ctx, s)
	root := t.TempDir()
	plaintext := []byte("%PDF-1.4 pretend signed bytes, different from the generated ones")
	importedBy := "importer-" + r.ID
	insertRawUser(t, s, importedBy)

	sig, err := s.ImportGeneratedReportSignature(
		ctx, e.ID, r.ID, plaintext, "ICP-Brasil / DocuSign", "2026-09-01T12:00:00Z", "ref-123", &importedBy, root)
	if err != nil {
		t.Fatalf("ImportGeneratedReportSignature: %v", err)
	}
	if sig.GeneratedReportID != r.ID {
		t.Errorf("GeneratedReportID = %q, want %q", sig.GeneratedReportID, r.ID)
	}
	if sig.EncScheme != "none" {
		t.Errorf("EncScheme = %q, want %q", sig.EncScheme, "none")
	}
	wantSum := sha256.Sum256(plaintext)
	wantDigest := hex.EncodeToString(wantSum[:])
	if sig.SHA256 != wantDigest {
		t.Errorf("SHA256 = %q, want %q", sig.SHA256, wantDigest)
	}
	if sig.SHA256 == *r.SHA256 {
		t.Error("signature SHA256 equals the generated report's own SHA256; they must never be the same digest")
	}
	if sig.Provider != "ICP-Brasil / DocuSign" || sig.SignedAt != "2026-09-01T12:00:00Z" || sig.Reference != "ref-123" {
		t.Errorf("metadata = %+v, want provider/signed_at/reference to round-trip verbatim", sig)
	}

	onDisk, err := os.ReadFile(signatureFilePath(root, sig.StoragePath))
	if err != nil {
		t.Fatalf("read signature file: %v", err)
	}
	if string(onDisk) != string(plaintext) {
		t.Error("signature file on disk does not match the imported bytes verbatim")
	}

	events, err := s.ListAuditEvents(ctx, AuditEventFilter{Action: "generated_report.signature_imported"}, "", 1000)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("generated_report.signature_imported audit events = %d, want 1", len(events))
	}
	if got, _ := events[0].Detail["signature_sha256"].(string); got != wantDigest {
		t.Errorf("audit event detail signature_sha256 = %q, want %q", got, wantDigest)
	}
}

func TestImportGeneratedReportSignatureRefusedWhenNotReleased(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	r, err := s.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("%PDF-1.4"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}

	_, err = s.ImportGeneratedReportSignature(
		ctx, e.ID, r.ID, []byte("signed"), "provider", "2026-09-01T12:00:00Z", "", nil, t.TempDir())
	if !errors.Is(err, ErrReportNotReleased) {
		t.Errorf("err = %v, want ErrReportNotReleased", err)
	}
}

func TestImportGeneratedReportSignatureRefusedWhenAlreadyImported(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	e, r := mustReleaseGeneratedReport(t, ctx, s)
	root := t.TempDir()

	if _, err := s.ImportGeneratedReportSignature(
		ctx, e.ID, r.ID, []byte("first signed copy"), "provider", "2026-09-01T12:00:00Z", "", nil, root,
	); err != nil {
		t.Fatalf("first ImportGeneratedReportSignature: %v", err)
	}

	_, err := s.ImportGeneratedReportSignature(
		ctx, e.ID, r.ID, []byte("second signed copy"), "provider", "2026-09-02T12:00:00Z", "", nil, root)
	if !errors.Is(err, ErrSignatureAlreadyImported) {
		t.Errorf("err = %v, want ErrSignatureAlreadyImported", err)
	}
}

func TestGetGeneratedReportSignatureNotFoundBeforeImport(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	e, r := mustReleaseGeneratedReport(t, ctx, s)

	_, err := s.GetGeneratedReportSignature(ctx, e.ID, r.ID)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestGetGeneratedReportSignatureContentReadsBackImportedBytes(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	e, r := mustReleaseGeneratedReport(t, ctx, s)
	root := t.TempDir()
	plaintext := []byte("%PDF-1.4 pretend signed bytes")

	if _, err := s.ImportGeneratedReportSignature(
		ctx, e.ID, r.ID, plaintext, "provider", "2026-09-01T12:00:00Z", "", nil, root,
	); err != nil {
		t.Fatalf("ImportGeneratedReportSignature: %v", err)
	}

	got, err := s.GetGeneratedReportSignatureContent(ctx, e.ID, r.ID, root)
	if err != nil {
		t.Fatalf("GetGeneratedReportSignatureContent: %v", err)
	}
	if string(got) != string(plaintext) {
		t.Errorf("content = %q, want %q", got, plaintext)
	}
}
